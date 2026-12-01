package mandates_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/testkit"
)

// A claim is compared with the fact it is paired with twice: by the service
// (mandates.Disagreeing), which decides whether an execution is left to a
// person, and by the database (mandate.fact_pairs_agree), which refuses an
// execution that disagrees. This suite holds the two to the same answer,
// on cases written by hand and on cases generated from a fixed seed.
type PairsSuite struct {
	IntegrationSuite
}

func TestPairsSuite(t *testing.T) {
	suite.Run(t, new(PairsSuite))
}

type pairCase struct {
	name    string
	pairs   []mandates.Pair
	payload string
	facts   string
	agree   bool
}

func (c pairCase) String() string {
	pairs, _ := json.Marshal(c.pairs)
	return fmt.Sprintf("%s\npairs:   %s\npayload: %s\nfacts:   %s", c.name, pairs, c.payload, c.facts)
}

func pair(claim, fact string) []mandates.Pair { return []mandates.Pair{{Claim: claim, Fact: fact}} }

var pairCases = []pairCase{
	{"equal numbers", pair("amount", "paid"), `{"amount": 50}`, `{"paid": 50}`, true},
	{"numbers equal by value", pair("amount", "paid"), `{"amount": 50}`, `{"paid": 50.0}`, true},
	{"numbers with exponents", pair("amount", "paid"), `{"amount": 1e2}`, `{"paid": 100}`, true},
	{"zero and minus zero", pair("amount", "paid"), `{"amount": 0}`, `{"paid": -0.0}`, true},
	{"different numbers", pair("amount", "paid"), `{"amount": 40}`, `{"paid": 4000}`, false},
	{"a number and its string", pair("amount", "paid"), `{"amount": 50}`, `{"paid": "50"}`, false},
	{"strings by their bytes", pair("tier", "tier"), `{"tier": "gold"}`, `{"tier": "Gold"}`, false},
	{"equal strings", pair("tier", "tier"), `{"tier": "gold"}`, `{"tier": "gold"}`, true},
	{"a claim left out", pair("amount", "paid"), `{}`, `{"paid": 50}`, false},
	{"a fact left out", pair("amount", "paid"), `{"amount": 50}`, `{}`, false},
	{"both left out", pair("amount", "paid"), `{"other": 1}`, `{"other": 2}`, true},
	{"null and missing", pair("amount", "paid"), `{"amount": null}`, `{}`, false},
	{"null and null", pair("amount", "paid"), `{"amount": null}`, `{"paid": null}`, true},
	{"nested paths", pair("order.amount", "order.paid"), `{"order": {"amount": 7}}`, `{"order": {"paid": 7.00}}`, true},
	{"a path through a number", pair("order.amount", "paid"), `{"order": 7}`, `{"paid": 7}`, false},
	{"a path through an array", pair("items.first", "first"), `{"items": [1]}`, `{}`, true},
	{"objects whole", pair("who", "who"), `{"who": {"a": 1, "b": [1, 2]}}`, `{"who": {"b": [1.0, 2], "a": 1}}`, true},
	{"arrays in order", pair("list", "list"), `{"list": [1, 2]}`, `{"list": [2, 1]}`, false},
	{"booleans", pair("retired", "retired"), `{"retired": false}`, `{"retired": false}`, true},
	{"one of two pairs disagrees", []mandates.Pair{{Claim: "a", Fact: "a"}, {Claim: "b", Fact: "b"}}, `{"a": 1, "b": 2}`, `{"a": 1, "b": 3}`, false},
	{"no pairs", nil, `{"a": 1}`, `{"a": 2}`, true},
}

func (s *PairsSuite) sqlAgree(ctx context.Context, cases []pairCase) []bool {
	s.T().Helper()
	pairs, payloads, facts := make([]string, len(cases)), make([]string, len(cases)), make([]string, len(cases))
	for i, c := range cases {
		list := c.pairs
		if list == nil {
			list = []mandates.Pair{}
		}
		raw, err := json.Marshal(list)
		s.Require().NoError(err)
		pairs[i], payloads[i], facts[i] = string(raw), c.payload, c.facts
	}
	var answers []bool
	s.Require().NoError(db.InTx(ctx, s.W.Pg.App, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT mandate.fact_pairs_agree(c.pairs::jsonb, c.payload::jsonb, c.facts::jsonb), mandate.valid_fact_pairs(c.pairs::jsonb)
			FROM unnest($1::text[], $2::text[], $3::text[]) WITH ORDINALITY AS c(pairs, payload, facts, i)
			ORDER BY c.i`, pairs, payloads, facts)
		if err != nil {
			return err
		}
		answers, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (bool, error) {
			var agree, valid *bool
			if err := row.Scan(&agree, &valid); err != nil {
				return false, err
			}
			s.Require().NotNil(agree, "the database answers yes or no")
			s.Require().NotNil(valid)
			s.Require().True(*valid, "the pairs are ones an action may declare")
			return *agree, nil
		})
		return err
	}))
	return answers
}

func (s *PairsSuite) Test_HandWrittenCasesAgreeInBoth() {
	answers := s.sqlAgree(context.Background(), pairCases)
	for i, c := range pairCases {
		s.Require().Equal(c.agree, len(mandates.Disagreeing(c.pairs, json.RawMessage(c.payload), json.RawMessage(c.facts))) == 0, "the service: %s", c)
		s.Require().Equal(c.agree, answers[i], "the database: %s", c)
	}
}

// The service names which pairs disagree, in the order the action lists
// them, for the reviewer and the export.
func (s *PairsSuite) Test_TheServiceNamesThePairsThatDisagree() {
	pairs := []mandates.Pair{{Claim: "a", Fact: "x"}, {Claim: "b", Fact: "y"}, {Claim: "c", Fact: "z"}}
	got := mandates.Disagreeing(pairs, json.RawMessage(`{"a": 1, "b": 2}`), json.RawMessage(`{"x": 1, "y": 3, "z": 4}`))
	s.Require().Equal([]mandates.Pair{{Claim: "b", Fact: "y"}, {Claim: "c", Fact: "z"}}, got)
	s.Require().Equal(pairs, mandates.Disagreeing(pairs, json.RawMessage(`not json`), json.RawMessage(`{}`)), "a payload that is not JSON disagrees with every pair")
}

// Cases nobody wrote: values in many spellings at a few paths, compared by
// both. A failure prints the case; add it to pairCases with its fix. A
// longer hunt: MANDATE_RANDOM_CASES=1000000 MANDATE_RANDOM_SEED=random.
func (s *PairsSuite) Test_GeneratedCasesAgreeInBoth() {
	total, seed := testkit.RandomRun(s.T(), 5000)
	r := rand.New(rand.NewPCG(seed, 14)) //nolint:gosec // reproducible cases, not secrets
	values := []string{`1`, `1.0`, `1e0`, `10e-1`, `2`, `0`, `-0`, `0.0`, `"1"`, `"a"`, `"A"`, `"é"`, `"é"`, `true`, `false`, `null`,
		`[1]`, `[1.0]`, `[1, 2]`, `[]`, `{}`, `{"a": 1}`, `{"a": 1.0}`, `{"b": 1}`}
	keys := []string{"a", "b", "c"}
	object := func() string {
		out := map[string]json.RawMessage{}
		for _, key := range keys {
			switch r.IntN(4) {
			case 0:
			case 1:
				inner := map[string]json.RawMessage{}
				for _, k := range keys {
					if r.IntN(2) == 0 {
						inner[k] = json.RawMessage(values[r.IntN(len(values))])
					}
				}
				raw, _ := json.Marshal(inner)
				out[key] = raw
			default:
				out[key] = json.RawMessage(values[r.IntN(len(values))])
			}
		}
		raw, err := json.Marshal(out)
		s.Require().NoError(err)
		return string(raw)
	}
	paths := []string{"a", "b", "c", "a.a", "a.b", "b.c", "c.a"}
	agreed, compared := 0, 0
	for done := 0; done < total; done += randomBatch {
		cases := make([]pairCase, 0, randomBatch)
		for range min(randomBatch, total-done) {
			claims := map[string]bool{}
			var list []mandates.Pair
			for range 1 + r.IntN(3) {
				claim := paths[r.IntN(len(paths))]
				if claims[claim] {
					continue
				}
				claims[claim] = true
				list = append(list, mandates.Pair{Claim: claim, Fact: paths[r.IntN(len(paths))]})
			}
			cases = append(cases, pairCase{name: fmt.Sprintf("seed %d case %d", seed, done+len(cases)), pairs: list, payload: object(), facts: object()})
		}
		answers := s.sqlAgree(context.Background(), cases)
		for i, c := range cases {
			service := len(mandates.Disagreeing(c.pairs, json.RawMessage(c.payload), json.RawMessage(c.facts))) == 0
			s.Require().Equal(answers[i], service, "the service and the database differ: %s", c)
			compared++
			if service {
				agreed++
			}
		}
	}
	s.Require().Greater(agreed, compared/25, "the cases include agreements, not only disagreements")
	s.Require().Less(agreed, compared-compared/25, "and disagreements")
}
