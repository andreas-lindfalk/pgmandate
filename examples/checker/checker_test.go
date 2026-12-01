package checker_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate/examples/checker"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

const (
	tenant       = "11111111-1111-1111-1111-111111111111"
	refundAud    = "pgm:" + tenant + ":orders.refund:0123456789abcdef"
	creditAud    = "pgm:" + tenant + ":orders.credit:fedcba9876543210"
	elsewhereAud = "pgm:" + tenant + ":orders.other:00000000000000aa"
)

func signer(t *testing.T, fill byte) *sign.Signer {
	t.Helper()
	seed := make([]byte, 32)
	for i := range seed {
		seed[i] = fill + byte(i)
	}
	s, err := sign.NewSigner(seed)
	require.NoError(t, err)
	return s
}

// post sends a check for an action, signed by pgmandate for an audience,
// and returns the status and the answer.
func post(t *testing.T, h http.Handler, pgmandate *sign.Signer, audience, action, checkId string) (int, sign.Answer) {
	t.Helper()
	now := time.Now()
	body, err := json.Marshal(sign.Check{
		Version: sign.CheckVersion, Kind: sign.KindCheck, Audience: audience, TenantId: tenant, CheckId: checkId,
		ProposalId: "p-1", Action: action, Payload: json.RawMessage(`{"order":"o-1"}`), PayloadSha256: strings.Repeat("a", 64),
		NotAfter: now.Add(time.Minute),
	})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/check", bytes.NewReader(body))
	req.Header.Set(sign.HeaderCheckId, checkId)
	req.Header.Set(sign.HeaderTimestamp, strconv.FormatInt(now.Unix(), 10))
	req.Header.Set(sign.HeaderSignature, pgmandate.SignCheck(audience, now.Unix(), body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var answer sign.Answer
	if rec.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &answer))
	}
	return rec.Code, answer
}

// One checker answers for several actions, each under its own audience,
// and only for the action that audience is for.
func TestOneCheckerAnswersForSeveralActions(t *testing.T) {
	pgmandate, own := signer(t, 1), signer(t, 2)
	var asked []string
	c, err := checker.New(checker.Config{
		Audiences: map[string]string{"orders.refund": refundAud, "orders.credit": creditAud}, TenantId: tenant,
		Keys: sign.NewKeySet(pgmandate.PublicKey()), Signer: own, Source: sign.SourceReplica,
		Facts: func(_ context.Context, check sign.Check) (any, any, error) {
			asked = append(asked, check.Action)
			return map[string]any{"amount_paid": 40}, nil, nil
		},
	})
	require.NoError(t, err)

	status, answer := post(t, c, pgmandate, refundAud, "orders.refund", "c-1")
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, "orders.refund", answer.Action)
	require.Equal(t, sign.SourceReplica, answer.Source)
	status, answer = post(t, c, pgmandate, creditAud, "orders.credit", "c-2")
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, creditAud, answer.Audience)

	status, _ = post(t, c, pgmandate, refundAud, "orders.credit", "c-3")
	require.Equal(t, http.StatusForbidden, status, "an audience answers only for its own action")
	status, _ = post(t, c, pgmandate, elsewhereAud, "orders.other", "c-4")
	require.Equal(t, http.StatusUnauthorized, status, "an audience it was not given, such as one drawn anew")
	status, _ = post(t, c, signer(t, 3), refundAud, "orders.refund", "c-5")
	require.Equal(t, http.StatusUnauthorized, status, "signed by another key than pgmandate's")
	status, _ = post(t, c, pgmandate, refundAud, "orders.refund", "c-1")
	require.Equal(t, http.StatusConflict, status, "a check id answered before")
	require.Equal(t, []string{"orders.refund", "orders.credit"}, asked, "facts are read only for checks that passed")
}

// Facts that return nothing, neither facts nor a refusal, answer 500: an
// adopter's mistake is not signed as an answer.
func TestNothingFromFactsIsNotAnAnswer(t *testing.T) {
	pgmandate := signer(t, 1)
	c, err := checker.New(checker.Config{
		Audiences: map[string]string{"orders.refund": refundAud}, TenantId: tenant, Keys: sign.NewKeySet(pgmandate.PublicKey()),
		Signer: signer(t, 2), Source: sign.SourceSystemOfRecord,
		Facts: func(context.Context, sign.Check) (any, any, error) { return nil, nil, nil },
	})
	require.NoError(t, err)
	status, _ := post(t, c, pgmandate, refundAud, "orders.refund", "c-1")
	require.Equal(t, http.StatusInternalServerError, status)
}

func TestAConfigWithoutAudiencesIsRefused(t *testing.T) {
	base := checker.Config{TenantId: tenant, Keys: sign.NewKeySet(signer(t, 1).PublicKey()), Signer: signer(t, 2), Source: sign.SourceSystemOfRecord,
		Facts: func(context.Context, sign.Check) (any, any, error) { return nil, nil, nil }}
	_, err := checker.New(base)
	require.Error(t, err)
	base.Audiences = map[string]string{"orders.refund": ""}
	_, err = checker.New(base)
	require.Error(t, err)
}
