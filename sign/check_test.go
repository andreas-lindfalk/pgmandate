package sign

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const testAudience = "pgm:11111111-1111-1111-1111-111111111111:orders.refund:0123456789abcdef"

func checkBody(t *testing.T, mutate func(*Check)) []byte {
	t.Helper()
	c := Check{
		Version: CheckVersion, Kind: KindCheck, Audience: testAudience, TenantId: "tenant-1", CheckId: "check-1",
		ProposalId: "proposal-1", Action: "orders.refund", Payload: json.RawMessage(`{"order":"o-1"}`),
		PayloadSha256: strings.Repeat("a", 64), NotAfter: time.Now().Add(time.Minute),
	}
	if mutate != nil {
		mutate(&c)
	}
	body, err := json.Marshal(c)
	require.NoError(t, err)
	return body
}

// A check verifies only for its own audience, under the check prefix: a
// delivery's verifier refuses it, and a check's verifier refuses a
// delivery, whatever the bodies say.
func TestACheckIsNeverADelivery(t *testing.T) {
	signer, err := NewSigner(seed(1))
	require.NoError(t, err)
	keys := NewKeySet(signer.PublicKey())
	now := time.Now()
	body := checkBody(t, nil)
	header := signer.SignCheck(testAudience, now.Unix(), body)
	ts := strconv.FormatInt(now.Unix(), 10)

	require.NoError(t, VerifyCheck(keys, testAudience, ts, header, body, now))
	require.ErrorIs(t, VerifyCheck(keys, testAudience+"x", ts, header, body, now), ErrInvalid, "another audience")
	require.ErrorIs(t, VerifyCheck(keys, "", ts, header, body, now), ErrInvalid, "a checker with no audience accepts nothing")
	require.ErrorIs(t, Verify(keys, ts, header, body, now), ErrInvalid, "a delivery's verifier refuses a check")
	v2 := strings.Replace(header, "check-v1", "v2", 1)
	require.ErrorIs(t, Verify(keys, ts, v2, body, now), ErrInvalid, "even with the delivery's header version: the prefix differs")

	delivery := signer.Sign(now.Unix(), body)
	require.ErrorIs(t, VerifyCheck(keys, testAudience, ts, delivery, body, now), ErrInvalid, "a check's verifier refuses a delivery")
	asCheck := strings.Replace(delivery, "v2", "check-v1", 1)
	require.ErrorIs(t, VerifyCheck(keys, testAudience, ts, asCheck, body, now), ErrInvalid)

	require.ErrorIs(t, VerifyCheck(keys, testAudience, strconv.FormatInt(now.Add(-6*time.Minute).Unix(), 10), header, body, now), ErrInvalid, "an old timestamp")
	other, err := NewSigner(seed(2))
	require.NoError(t, err)
	require.ErrorIs(t, VerifyCheck(NewKeySet(other.PublicKey()), testAudience, ts, header, body, now), ErrUnknownKey)
	tampered := append([]byte{}, body...)
	tampered[len(tampered)-2] ^= 1
	require.ErrorIs(t, VerifyCheck(keys, testAudience, ts, header, tampered, now), ErrInvalid)
}

// A checker reads a verified check only when it is meant for it, now.
func TestReadCheck(t *testing.T) {
	now := time.Now()
	c, err := ReadCheck(checkBody(t, nil), "check-1", testAudience, "tenant-1", now)
	require.NoError(t, err)
	require.Equal(t, "proposal-1", c.ProposalId)
	require.JSONEq(t, `{"order":"o-1"}`, string(c.Payload))

	past := now.Add(-time.Hour)
	future := now.Add(time.Hour)
	for name, body := range map[string][]byte{
		"a delivery":         checkBody(t, func(c *Check) { c.Kind = KindDelivery }),
		"another version":    checkBody(t, func(c *Check) { c.Version = 2 }),
		"another audience":   checkBody(t, func(c *Check) { c.Audience = "pgm:other" }),
		"another tenant":     checkBody(t, func(c *Check) { c.TenantId = "tenant-2" }),
		"another check id":   checkBody(t, func(c *Check) { c.CheckId = "check-2" }),
		"no proposal":        checkBody(t, func(c *Check) { c.ProposalId = "" }),
		"past its notAfter":  checkBody(t, func(c *Check) { c.NotAfter = past }),
		"asOf in the future": checkBody(t, func(c *Check) { c.AsOf = &future }),
		"not json":           []byte(`{"kind":`),
	} {
		_, err := ReadCheck(body, "check-1", testAudience, "tenant-1", now)
		require.ErrorIs(t, err, ErrNotForChecker, name)
	}
	_, err = ReadCheck(checkBody(t, nil), "check-1", "", "tenant-1", now)
	require.ErrorIs(t, err, ErrNotForChecker, "a checker configured without an audience")
	c, err = ReadCheck(checkBody(t, func(c *Check) { c.AsOf = &past }), "check-1", testAudience, "tenant-1", now)
	require.NoError(t, err, "a time in the past is what a replay asks for")
	require.True(t, c.AsOf.Equal(past))
}

// Facts verify under the checker's key, over the facts prefix: a
// signature over the same bytes as a delivery or a check never verifies.
func TestFactsSignature(t *testing.T) {
	checker, err := NewSigner(seed(3))
	require.NoError(t, err)
	keys := NewKeySet(checker.PublicKey())
	checkedAt := time.Unix(1764590403, 0)
	body := []byte(`{"version":1,"kind":"facts","facts":{"amount_paid":40}}`)
	header := checker.SignFacts(checkedAt, body)

	kid, ts, err := VerifyFacts(keys, header, body)
	require.NoError(t, err)
	require.Equal(t, checker.KeyId(), kid)
	require.Equal(t, checkedAt.Unix(), ts)

	_, _, err = VerifyFacts(keys, header, append(body, ' '))
	require.ErrorIs(t, err, ErrInvalid, "a byte more")
	_, _, err = VerifyFacts(keys, strings.Replace(header, "t=1764590403", "t=1764590404", 1), body)
	require.ErrorIs(t, err, ErrInvalid, "the time is signed")
	other, err := NewSigner(seed(4))
	require.NoError(t, err)
	kid, _, err = VerifyFacts(NewKeySet(other.PublicKey()), header, body)
	require.ErrorIs(t, err, ErrUnknownKey)
	require.Equal(t, checker.KeyId(), kid, "the unknown key is named, for the failure's code")
	for _, bad := range []string{"", "t=1,kid=x", "kid=x,t=1,sig=y", "t=01,kid=" + checker.KeyId() + ",sig=x"} {
		_, _, err = VerifyFacts(keys, bad, body)
		require.ErrorIs(t, err, ErrInvalid, bad)
	}

	// The same key signing a delivery or a check of the same bytes never
	// makes facts.
	delivery := checker.Sign(checkedAt.Unix(), body)
	sig := delivery[strings.Index(delivery, "sig=")+4:]
	_, _, err = VerifyFacts(keys, "t=1764590403,kid="+checker.KeyId()+",sig="+sig, body)
	require.ErrorIs(t, err, ErrInvalid)
	check := checker.SignCheck(testAudience, checkedAt.Unix(), body)
	sig = check[strings.Index(check, "sig=")+4:]
	_, _, err = VerifyFacts(keys, "t=1764590403,kid="+checker.KeyId()+",sig="+sig, body)
	require.ErrorIs(t, err, ErrInvalid)
}

func TestAnswerToEchoesTheCheck(t *testing.T) {
	asOf := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	c := Check{CheckId: "c", Audience: "a", TenantId: "t", ProposalId: "p", Action: "x.y", PayloadSha256: "d", AsOf: &asOf}
	at := time.Now()
	a := AnswerTo(c, KindFacts, at)
	require.Equal(t, Answer{Version: CheckVersion, Kind: KindFacts, CheckId: "c", Audience: "a", TenantId: "t", ProposalId: "p",
		Action: "x.y", PayloadSha256: "d", AsOf: &asOf, CheckedAt: at}, a)
}
