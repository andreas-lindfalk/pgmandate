package standin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate/sign"
)

func write(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "facts.json")
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
	return path
}

// The facts file is records per action, each picked by one payload field;
// a record is kept as it is written.
func TestTheFactsFileIsReadAsWritten(t *testing.T) {
	file, err := Read(write(t, `{
	  "refunds.issue": {"by": "order_id", "records": {
	    "ORD-1": {"amount_paid": 240.0, "big": 12345678901234567890123},
	    "1002": {"amount_paid": 35}
	  }},
	  "trials.extend": {"by": "account.id", "records": {}}
	}`))
	require.NoError(t, err)
	require.Equal(t, []string{"refunds.issue", "trials.extend"}, file.Actions())
	require.Equal(t, "order_id", file["refunds.issue"].By)
	// The bytes of the file: no float has rounded the large number, and
	// 240.0 stays 240.0.
	require.Equal(t, `{"amount_paid": 240.0, "big": 12345678901234567890123}`, string(file["refunds.issue"].Records["ORD-1"]))
}

// A file that is not what the stand-in reads is an error that says what is
// wrong, never part of a file.
func TestAFactsFileThatIsWrongSaysWhy(t *testing.T) {
	for text, why := range map[string]string{
		``:                         "is not what the stand-in reads",
		`{"refunds.issue": {"by":`: "is not what the stand-in reads",
		`[]`:                       "is not what the stand-in reads",
		`{"a.b": {"records": {}}}`: `a.b needs "by"`,
		`{"a.b": {"by": "order id", "records": {}}}`:                 `a.b needs "by"`,
		`{"a.b": {"by": "id", "records": {"1": 5}}}`:                 "the record 1 of a.b is not an object of facts",
		`{"a.b": {"by": "id", "records": {"1": [1]}}}`:               "the record 1 of a.b is not an object of facts",
		`{"a.b": {"by": "id", "record": {"1": {}}}}`:                 "unknown field",
		`{"a.b": {"by": "id", "records": {}}} {"again": true}`:       "something after its end",
		`{"a.b": {"by": "id", "records": {"1": {"x": 1}}}} trailing`: "something after its end",
		`{"a.b": {"by": "id", "records": {}}}}`:                      "something after its end",
		`{"a.b": {"by": "id", "records": {}}} ]`:                     "something after its end",
		// A key written twice would be answered as one of the two.
		`{"a.b": {"by": "id", "records": {"1": {"x": 400}, "2": {"x": 1}, "1": {"x": 40}}}}`: `has "1" twice in one object`,
		`{"a.b": {"by": "id", "records": {}}, "a.b": {"by": "id", "records": {}}}`:           `has "a.b" twice in one object`,
		`{"a.b": {"by": "id", "records": {"1": {"x": 1, "x": 2}}}}`:                          `has "x" twice in one object`,
		`{"a.b": {"by": "id", "by": "other", "records": {}}}`:                                `has "by" twice in one object`,
	} {
		_, err := Read(write(t, text))
		require.Error(t, err, text)
		require.Contains(t, err.Error(), why, text)
	}
	_, err := Read(filepath.Join(t.TempDir(), "missing.json"))
	require.ErrorContains(t, err, "the facts file")
}

// The same key in two different objects, or as a value, is not a repeat.
func TestTheSameKeyInTwoObjectsIsNotARepeat(t *testing.T) {
	for _, text := range []string{
		`{"a.b": {"by": "id", "records": {"1": {"x": 1}, "2": {"x": 1}}}, "c.d": {"by": "id", "records": {"1": {"x": "x"}}}}`,
		`{"a.b": {"by": "id", "records": {"id": {"id": "id", "list": [{"id": 1}, {"id": 2}, "id"], "by": "by"}}}}`,
	} {
		_, err := Read(write(t, text))
		require.NoError(t, err, text)
	}
}

// The payload says where to look: a string as it is, a number as it is
// written, through objects only. Anything else names no record.
func TestThePayloadFieldThatPicksARecord(t *testing.T) {
	for _, c := range []struct {
		payload, path, key string
		found              bool
	}{
		{`{"order_id":"ORD-1"}`, "order_id", "ORD-1", true},
		{`{"order_id":1002}`, "order_id", "1002", true},
		{`{"order_id":12345678901234567890123}`, "order_id", "12345678901234567890123", true},
		{`{"order_id":10.50}`, "order_id", "10.50", true},
		{`{"order":{"id":"ORD-2"}}`, "order.id", "ORD-2", true},
		{`{"order":{"id":"ORD-2"}}`, "order", "", false},
		{`{"order_id":["ORD-1"]}`, "order_id", "", false},
		{`{"order_id":null}`, "order_id", "", false},
		{`{"order_id":true}`, "order_id", "", false},
		{`{"order_id":""}`, "order_id", "", false},
		{`{"other":"x"}`, "order_id", "", false},
		{`{"order":"x"}`, "order.id", "", false},
		{`["ORD-1"]`, "order_id", "", false},
		{`not json`, "order_id", "", false},
	} {
		key, found := locate(json.RawMessage(c.payload), c.path)
		require.Equal(t, c.found, found, "%s at %s", c.payload, c.path)
		require.Equal(t, c.key, key, "%s at %s", c.payload, c.path)
	}
}

// An audience names its tenant and its action; the stand-in is started
// only with audiences of its own tenant, one an action.
func TestTheAudiencesTheStandInIsStartedWith(t *testing.T) {
	tenant, action, err := ActionOf("pgm:0d93:refunds.issue:9f2a")
	require.NoError(t, err)
	require.Equal(t, "0d93", tenant)
	require.Equal(t, "refunds.issue", action)
	for _, bad := range []string{"", "refunds.issue", "pgm:0d93:refunds.issue", "pgm::refunds.issue:9f", "aud:0d93:refunds.issue:9f", "pgm:0d93:refunds.issue:9f:more"} {
		_, _, err := ActionOf(bad)
		require.ErrorContains(t, err, "is not a check audience", bad)
	}

	signer, err := sign.NewSigner(make([]byte, 32))
	require.NoError(t, err)
	cfg := Config{TenantId: "0d93", Keys: sign.NewKeySet(signer.PublicKey()), Signer: signer, FactsFile: "facts.json"}
	start := func(audiences ...string) error {
		cfg.Audiences = audiences
		_, err := New(cfg)
		return err
	}
	require.NoError(t, start("pgm:0d93:refunds.issue:9f2a", "pgm:0d93:trials.extend:11aa"))
	require.ErrorContains(t, start("pgm:ffff:refunds.issue:9f2a"), "of another tenant")
	require.ErrorContains(t, start("pgm:0d93:refunds.issue:9f2a", "pgm:0d93:refunds.issue:0000"), "two audiences name the action refunds.issue")
	require.ErrorContains(t, start("nonsense"), "is not a check audience")
	require.Error(t, start(), "at least one audience")
	cfg.FactsFile = ""
	require.ErrorContains(t, start("pgm:0d93:refunds.issue:9f2a"), "needs a facts file")
}
