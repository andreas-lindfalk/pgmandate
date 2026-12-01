package facts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

func testSigner(t *testing.T, fill byte) *sign.Signer {
	t.Helper()
	seed := make([]byte, 32)
	for i := range seed {
		seed[i] = fill + byte(i)
	}
	s, err := sign.NewSigner(seed)
	require.NoError(t, err)
	return s
}

// signedAnswer is a checker's answer to the expectation's check, changed by
// mutate, signed by signer, and its header.
func signedAnswer(t *testing.T, signer *sign.Signer, e expectation, mutate func(*sign.Answer)) answer {
	t.Helper()
	a := sign.Answer{
		Version: sign.CheckVersion, Kind: sign.KindFacts, CheckId: e.checkId, Audience: e.audience, TenantId: e.tenantId,
		ProposalId: e.proposalId, Action: e.action, PayloadSha256: e.payloadSha256, AsOf: e.asOf, Source: sign.SourceSystemOfRecord,
		Facts: json.RawMessage(`{"amount_paid":40}`), CheckedAt: e.now.Truncate(time.Second),
	}
	if mutate != nil {
		mutate(&a)
	}
	body, err := json.Marshal(a)
	require.NoError(t, err)
	return answer{status: http.StatusOK, body: body, signature: signer.SignFacts(a.CheckedAt, body)}
}

func testExpectation(t *testing.T, signer *sign.Signer) expectation {
	t.Helper()
	schema, err := actions.Compile(json.RawMessage(`{"type":"object","required":["amount_paid"],"properties":{"amount_paid":{"type":"number"}}}`))
	require.NoError(t, err)
	return expectation{
		checkId: "c-1", audience: "pgm:a", tenantId: "t-1", proposalId: "p-1", action: "orders.refund",
		payloadSha256: strings.Repeat("a", 64), keys: sign.NewKeySet(signer.PublicKey()), schema: schema,
		validFor: 15 * time.Minute, now: time.Now(),
	}
}

func TestAnAnswerIsAcceptedOnlyWhenItIsThisChecksSignedAndFresh(t *testing.T) {
	signer := testSigner(t, 1)
	e := testExpectation(t, signer)

	v := verify(signedAnswer(t, signer, e, nil), e)
	require.Equal(t, OutcomeAttested, v.outcome)
	require.Equal(t, signer.KeyId(), v.keyId)
	require.Equal(t, sign.SourceSystemOfRecord, v.source)
	require.JSONEq(t, `{"amount_paid":40}`, string(v.facts))
	require.Regexp(t, `^[0-9a-f]{64}$`, v.factsSha256)

	refused := verify(signedAnswer(t, signer, e, func(a *sign.Answer) {
		a.Kind, a.Facts, a.Source, a.Reason = sign.KindRefused, nil, "", json.RawMessage(`{"code":"no_such_order"}`)
	}), e)
	require.Equal(t, OutcomeRefused, refused.outcome)
	require.JSONEq(t, `{"code":"no_such_order"}`, string(refused.refusal))
	require.Equal(t, signer.KeyId(), refused.keyId, "a refusal is signed too")

	other := testSigner(t, 2)
	asOf := e.now.Add(-30 * 24 * time.Hour)
	for name, c := range map[string]struct {
		got  answer
		want string
	}{
		"no answer":          {answer{err: errors.New("refused")}, FailureUnreachable},
		"no answer in time":  {answer{err: context.DeadlineExceeded, timedOut: true}, FailureTimeout},
		"a 503":              {answer{status: 503}, FailureCheckerError},
		"a 404":              {answer{status: 404, body: []byte(`{}`)}, FailureBadAnswer},
		"over the limit":     {answer{status: 200, tooLarge: true}, FailureTooLarge},
		"not json":           {answer{status: 200, body: []byte(`<html>`)}, FailureBadAnswer},
		"an array":           {answer{status: 200, body: []byte(`[1]`)}, FailureBadAnswer},
		"a key twice":        {answer{status: 200, body: []byte(`{"kind":"facts","kind":"refused"}`), signature: "t=1,kid=x,sig=y"}, FailureBadAnswer},
		"a key in two cases": {answer{status: 200, body: []byte(`{"facts":{"amount":1,"Amount":2}}`), signature: "t=1,kid=x,sig=y"}, FailureBadAnswer},
		"no signature":       {func() answer { a := signedAnswer(t, signer, e, nil); a.signature = ""; return a }(), FailureBadSignature},
		"a broken signature": {func() answer {
			a := signedAnswer(t, signer, e, nil)
			a.body = []byte(strings.Replace(string(a.body), "40", "41", 1))
			return a
		}(), FailureBadSignature},
		"an unknown key":               {signedAnswer(t, other, e, nil), FailureUnknownKey},
		"another version":              {signedAnswer(t, signer, e, func(a *sign.Answer) { a.Version = 2 }), FailureBadAnswer},
		"another kind":                 {signedAnswer(t, signer, e, func(a *sign.Answer) { a.Kind = sign.KindDelivery }), FailureBadAnswer},
		"another check":                {signedAnswer(t, signer, e, func(a *sign.Answer) { a.CheckId = "c-2" }), FailureWrongCheck},
		"another audience":             {signedAnswer(t, signer, e, func(a *sign.Answer) { a.Audience = "pgm:b" }), FailureWrongCheck},
		"another tenant":               {signedAnswer(t, signer, e, func(a *sign.Answer) { a.TenantId = "t-2" }), FailureWrongCheck},
		"another proposal":             {signedAnswer(t, signer, e, func(a *sign.Answer) { a.ProposalId = "p-2" }), FailureWrongCheck},
		"another action":               {signedAnswer(t, signer, e, func(a *sign.Answer) { a.Action = "orders.other" }), FailureWrongCheck},
		"another payload":              {signedAnswer(t, signer, e, func(a *sign.Answer) { a.PayloadSha256 = strings.Repeat("b", 64) }), FailureWrongCheck},
		"as of another time":           {signedAnswer(t, signer, e, func(a *sign.Answer) { a.AsOf = &asOf }), FailureWrongCheck},
		"checked too long ago":         {signedAnswer(t, signer, e, func(a *sign.Answer) { a.CheckedAt = e.now.Add(-16 * time.Minute).Truncate(time.Second) }), FailureStale},
		"checked ahead":                {signedAnswer(t, signer, e, func(a *sign.Answer) { a.CheckedAt = e.now.Add(2 * time.Minute).Truncate(time.Second) }), FailureStale},
		"no source":                    {signedAnswer(t, signer, e, func(a *sign.Answer) { a.Source = "" }), FailureBadAnswer},
		"facts that do not fit":        {signedAnswer(t, signer, e, func(a *sign.Answer) { a.Facts = json.RawMessage(`{"amount_paid":"forty"}`) }), FailureSchema},
		"facts that are not an object": {signedAnswer(t, signer, e, func(a *sign.Answer) { a.Facts = json.RawMessage(`[40]`) }), FailureSchema},
		"a refusal without a reason":   {signedAnswer(t, signer, e, func(a *sign.Answer) { a.Kind, a.Facts = sign.KindRefused, nil }), FailureBadAnswer},
		"a refusal's reason too long": {signedAnswer(t, signer, e, func(a *sign.Answer) {
			a.Kind, a.Facts, a.Reason = sign.KindRefused, nil, json.RawMessage(`{"x":"`+strings.Repeat("a", MaxReason)+`"}`)
		}), FailureBadAnswer},
	} {
		v := verify(c.got, e)
		require.Equal(t, OutcomeFailed, v.outcome, name)
		require.Equal(t, c.want, v.failure, name)
		require.Empty(t, v.facts, name)
	}

	// The signed time must be checkedAt: a signature over another time is
	// not one over these facts.
	a := signedAnswer(t, signer, e, nil)
	var parsed sign.Answer
	require.NoError(t, json.Unmarshal(a.body, &parsed))
	a.signature = signer.SignFacts(parsed.CheckedAt.Add(time.Second), a.body)
	require.Equal(t, FailureBadSignature, verify(a, e).failure)
}

// Facts as of a past time do not go stale, however long ago they were
// checked: they describe the past.
func TestFactsAsOfATimeDoNotGoStale(t *testing.T) {
	signer := testSigner(t, 1)
	e := testExpectation(t, signer)
	asOf := e.now.Add(-30 * 24 * time.Hour)
	e.asOf = &asOf
	v := verify(signedAnswer(t, signer, e, func(a *sign.Answer) { a.CheckedAt = e.now.Add(-time.Hour).Truncate(time.Second) }), e)
	require.Equal(t, OutcomeAttested, v.outcome)
	require.Equal(t, FailureStale, verify(signedAnswer(t, signer, e, func(a *sign.Answer) { a.CheckedAt = e.now.Add(time.Hour).Truncate(time.Second) }), e).failure,
		"but never ahead of the clock")
}

func TestFreshUntilCountsFromTheEarlierClock(t *testing.T) {
	answered := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	early := answered.Add(-time.Minute)
	late := answered.Add(30 * time.Second)
	require.Equal(t, early.Add(time.Hour), Check{AnsweredAt: answered, CheckedAt: &early}.FreshUntil(time.Hour))
	require.Equal(t, answered.Add(time.Hour), Check{AnsweredAt: answered, CheckedAt: &late}.FreshUntil(time.Hour), "a checker's clock ahead does not extend the facts")
	require.Equal(t, answered.Add(time.Hour), Check{AnsweredAt: answered}.FreshUntil(time.Hour))
}

// A status that says "not now", as a gateway in front of a checker answers
// one, is a checker error, tried again, as a 5xx is; another status is not
// an answer.
func TestNotNowIsTriedAgain(t *testing.T) {
	signer := testSigner(t, 1)
	e := testExpectation(t, signer)
	for _, status := range []int{408, 425, 429, 500, 503} {
		require.Equal(t, FailureCheckerError, verify(answer{status: status}, e).failure, status)
	}
	for _, status := range []int{401, 404, 409} {
		require.Equal(t, FailureBadAnswer, verify(answer{status: status}, e).failure, status)
	}
}

// What the database would not keep is not an answer: a NUL in a string,
// which jsonb refuses, or a number too long to keep, as for a payload.
func TestAnAnswerTheDatabaseCannotKeepIsNotOne(t *testing.T) {
	signer := testSigner(t, 1)
	e := testExpectation(t, signer)
	for name, mutate := range map[string]func(*sign.Answer){
		"a NUL in the facts": func(a *sign.Answer) { a.Facts = json.RawMessage(`{"amount_paid":40,"note":"a\u0000b"}`) },
		"a number too long":  func(a *sign.Answer) { a.Facts = json.RawMessage(`{"amount_paid":1e999999}`) },
		"a NUL in a refusal": func(a *sign.Answer) {
			a.Kind, a.Facts, a.Source, a.Reason = sign.KindRefused, nil, "", json.RawMessage(`{"code":"x\u0000"}`)
		},
	} {
		v := verify(signedAnswer(t, signer, e, mutate), e)
		require.Equal(t, OutcomeFailed, v.outcome, name)
		require.Equal(t, FailureBadAnswer, v.failure, name)
	}
	require.True(t, storable([]byte(`{"a":[1,2.5,"x",{"b":null}],"c":true}`)))
}
