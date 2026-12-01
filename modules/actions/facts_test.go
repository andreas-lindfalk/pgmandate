package actions_test

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// What an owner declares about facts (docs/design-facts.md): a facts
// schema, a checker with its own audience, the keys whose facts are
// accepted, the pairs, and how long facts hold and a check may take.
type FactsSuite struct {
	IntegrationSuite
}

func TestFactsSuite(t *testing.T) {
	suite.Run(t, new(FactsSuite))
}

var refundFacts = json.RawMessage(`{"type":"object","required":["amount_paid"],"properties":{"amount_paid":{"type":"number"}}}`)

func publicKey(fill byte) (string, string) {
	seed := make([]byte, ed25519.SeedSize)
	for i := range seed {
		seed[i] = fill + byte(i)
	}
	public := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	return base64.StdEncoding.EncodeToString(public), sign.KeyId(public)
}

func checked(key string) actions.Input {
	in := webhook("orders.refund")
	in.FactsSchema = refundFacts
	in.CheckUrl = "https://orders.example/check"
	in.FactKeys = []string{key}
	in.FactPairs = []mandates.Pair{{Claim: "subject", Fact: "amount_paid"}}
	return in
}

func (s *FactsSuite) Test_AnOwnerDeclaresACheckerWithItsOwnAudience() {
	t := s.W.NewTenant(s.T(), "Acme")
	key, kid := publicKey(1)
	defined, err := s.W.Kernel.Actions.Define(t.Owner, checked(key))
	s.Require().NoError(err)
	s.Require().JSONEq(string(refundFacts), string(defined.FactsSchema))
	s.Require().Equal("https://orders.example/check", defined.CheckUrl)
	s.Require().Equal([]actions.FactKey{{Kid: kid, Public: key}}, defined.FactKeys, "the key's id is computed, never given")
	s.Require().Equal([]mandates.Pair{{Claim: "subject", Fact: "amount_paid"}}, defined.FactPairs)
	s.Require().Equal(actions.DefaultFactsValidFor, defined.FactsValidFor)
	s.Require().Equal(actions.DefaultCheckWithin, defined.CheckWithin)
	s.Require().Regexp(`^pgm:`+t.Id.String()+`:orders\.refund:[0-9a-f]{16}$`, defined.CheckAudience, "the database draws the check audience")
	s.Require().NotEqual(defined.ConnectorAudience, defined.CheckAudience, "apart from the connector's")

	// The log names the facts schema, the checker, the keys and the pairs
	// by digest, and the audience as it is.
	var logged []events.Stored
	s.Require().NoError(db.InTx(t.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
		var err error
		logged, err = events.List(t.Owner, tx, &defined.Id, 0)
		return err
	}))
	s.Require().Len(logged, 1)
	var fields map[string]any
	s.Require().NoError(json.Unmarshal(logged[0].Payload, &fields))
	for _, name := range []string{"factsSchemaSha256", "checkUrlSha256", "factKeysSha256", "factPairsSha256"} {
		s.Require().Regexp(`^[0-9a-f]{64}$`, fields[name], name)
	}
	s.Require().Equal(defined.CheckAudience, fields["checkAudience"])
	s.Require().InDelta(900, fields["factsValidSeconds"], 0)
	s.Require().InDelta(300, fields["checkWithinSeconds"], 0)
	s.Require().NotContains(string(logged[0].Payload), "orders.example", "the checker's address only by digest")

	// Defined again at the same address, the audience stays; moved, it is
	// drawn again; without a checker, there is none; with one again, it is
	// new; restored after removal, new again.
	again, err := s.W.Kernel.Actions.Define(t.Owner, checked(key))
	s.Require().NoError(err)
	s.Require().Equal(defined.CheckAudience, again.CheckAudience)
	moved := checked(key)
	moved.CheckUrl = "https://orders.example/check-elsewhere"
	movedAction, err := s.W.Kernel.Actions.Define(t.Owner, moved)
	s.Require().NoError(err)
	s.Require().NotEqual(defined.CheckAudience, movedAction.CheckAudience)
	s.Require().Equal(defined.ConnectorAudience, movedAction.ConnectorAudience, "moving the checker leaves the connector's audience")
	none := moved
	none.CheckUrl, none.FactKeys = "", nil
	noChecker, err := s.W.Kernel.Actions.Define(t.Owner, none)
	s.Require().NoError(err)
	s.Require().Empty(noChecker.CheckAudience)
	s.Require().JSONEq(string(refundFacts), string(noChecker.FactsSchema), "facts may be declared without a checker")
	back, err := s.W.Kernel.Actions.Define(t.Owner, moved)
	s.Require().NoError(err)
	s.Require().NotEqual(movedAction.CheckAudience, back.CheckAudience)
	s.Require().NoError(s.W.Kernel.Actions.Remove(t.Owner, "orders.refund"))
	restored, err := s.W.Kernel.Actions.Define(t.Owner, moved)
	s.Require().NoError(err)
	s.Require().NotEqual(back.CheckAudience, restored.CheckAudience, "restored after removal")

	// The caller never chooses the audience.
	s.Require().NoError(s.exec(t.Owner, `UPDATE mandate.actions SET check_audience = 'pgm:x' WHERE key = 'orders.refund'`))
	read, err := s.W.Kernel.Actions.Get(t.Owner, "orders.refund")
	s.Require().NoError(err)
	s.Require().Equal(restored.CheckAudience, read.CheckAudience)

	// An action not connected yet may have a checker: a check is read-only.
	unconnected := checked(key)
	unconnected.Key, unconnected.Connector, unconnected.Url, unconnected.MayExecute = "orders.unconnected", actions.ConnectorNone, "", false
	notYet, err := s.W.Kernel.Actions.Define(t.Owner, unconnected)
	s.Require().NoError(err)
	s.Require().NotEmpty(notYet.CheckAudience)
	s.Require().Empty(notYet.ConnectorAudience)
}

func (s *FactsSuite) Test_WhatAnOwnerDeclaresIsCheckedAsTheDatabaseHoldsIt() {
	t := s.W.NewTenant(s.T(), "Acme")
	key, _ := publicKey(1)
	other, _ := publicKey(2)
	for name, mutate := range map[string]func(*actions.Input){
		"a checker without a facts schema": func(in *actions.Input) { in.FactsSchema, in.FactPairs = nil, nil },
		"a checker without a key":          func(in *actions.Input) { in.FactKeys = nil },
		"a key that is not one":            func(in *actions.Input) { in.FactKeys = []string{"AAAA"} },
		"the same key twice":               func(in *actions.Input) { in.FactKeys = []string{key, key} },
		"eleven keys": func(in *actions.Input) {
			in.FactKeys = nil
			for i := range 11 {
				k, _ := publicKey(byte(10 + i))
				in.FactKeys = append(in.FactKeys, k)
			}
		},
		"a checker that is not a URL":    func(in *actions.Input) { in.CheckUrl = "ftp://orders.example" },
		"a facts schema that is not one": func(in *actions.Input) { in.FactsSchema = json.RawMessage(`{"type": 5}`) },
		"a facts schema that refers out": func(in *actions.Input) { in.FactsSchema = json.RawMessage(`{"$ref": "https://evil.example/s.json"}`) },
		"pairs without facts":            func(in *actions.Input) { in.FactsSchema, in.CheckUrl, in.FactKeys = nil, "", nil },
		"a pair that is not a path":      func(in *actions.Input) { in.FactPairs = []mandates.Pair{{Claim: "a b", Fact: "x"}} },
		"a claim paired twice": func(in *actions.Input) {
			in.FactPairs = []mandates.Pair{{Claim: "a", Fact: "x"}, {Claim: "a", Fact: "y"}}
		},
		"facts that hold under a minute": func(in *actions.Input) { in.FactsValidFor = 30 * time.Second; in.CheckWithin = 15 * time.Second },
		"facts that hold over a day":     func(in *actions.Input) { in.FactsValidFor = 25 * time.Hour },
		"a check under 15 seconds":       func(in *actions.Input) { in.CheckWithin = 10 * time.Second },
		"a check over an hour":           func(in *actions.Input) { in.FactsValidFor = 2 * time.Hour; in.CheckWithin = 61 * time.Minute },
		"a check longer than facts hold": func(in *actions.Input) { in.FactsValidFor = 2 * time.Minute; in.CheckWithin = 3 * time.Minute },
		"a check in parts of a second":   func(in *actions.Input) { in.CheckWithin = 20*time.Second + time.Millisecond },
	} {
		in := checked(key)
		mutate(&in)
		_, err := s.W.Kernel.Actions.Define(t.Owner, in)
		s.code(err, fault.InvalidArgument)
		s.Require().NotEmpty(err.Error(), name)
	}

	// A short validity takes a check window that fits it by default; two
	// keys at once, for a rotation.
	short := checked(key)
	short.FactsValidFor = 2 * time.Minute
	short.FactKeys = []string{key, other}
	defined, err := s.W.Kernel.Actions.Define(t.Owner, short)
	s.Require().NoError(err)
	s.Require().Equal(2*time.Minute, defined.CheckWithin)
	s.Require().Len(defined.FactKeys, 2)

	// The database holds the same, whatever the service let through.
	for name, statement := range map[string]string{
		"a checker without keys":         `UPDATE mandate.actions SET fact_keys = '[]' WHERE key = 'orders.refund'`,
		"a key with another field":       `UPDATE mandate.actions SET fact_keys = '[{"kid":"0123456789abcdef","public":"` + key + `","x":1}]' WHERE key = 'orders.refund'`,
		"a key id that is not one":       `UPDATE mandate.actions SET fact_keys = '[{"kid":"ABC","public":"` + key + `"}]' WHERE key = 'orders.refund'`,
		"a check longer than facts hold": `UPDATE mandate.actions SET check_within = '10 minutes' WHERE key = 'orders.refund'`,
		"a checker without facts":        `UPDATE mandate.actions SET facts_schema = NULL, fact_pairs = '[]' WHERE key = 'orders.refund'`,
		"pairs without facts":            `UPDATE mandate.actions SET check_url = NULL, facts_schema = NULL WHERE key = 'orders.refund'`,
		"a pair that is not a path":      `UPDATE mandate.actions SET fact_pairs = '[{"claim":"1a","fact":"b"}]' WHERE key = 'orders.refund'`,
	} {
		err := s.exec(t.Owner, statement)
		s.Require().Error(err, name)
	}
	_, err = s.W.Kernel.Actions.Define(s.W.NewTenant(s.T(), "Other").Owner, checked(key))
	s.Require().NoError(err, "another tenant may trust the same checker key")
}

// Only an owner declares a checker, as only an owner defines an action.
func (s *FactsSuite) Test_OnlyAnOwnerDeclaresAChecker() {
	t := s.W.NewTenant(s.T(), "Acme")
	key, _ := publicKey(1)
	_, err := s.W.Kernel.Actions.Define(t.Reviewer, checked(key))
	s.code(err, fault.PermissionDenied)
	_, err = s.W.Kernel.Actions.Define(t.Owner, checked(key))
	s.Require().NoError(err)
	other, _ := publicKey(2)
	s.Require().Error(s.exec(t.Reviewer, `UPDATE mandate.actions SET fact_keys = jsonb_build_array(jsonb_build_object('kid', '0123456789abcdef', 'public', $1::text)) WHERE key = 'orders.refund'`, other))
	s.Require().Error(s.exec(context.WithoutCancel(t.Agent), `UPDATE mandate.actions SET check_url = 'https://evil.example' WHERE key = 'orders.refund'`))
}
