package mandates_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
	"github.com/andreas-lindfalk/pgmandate/pkg/testkit"
)

// Conditions over facts (docs/design-facts.md, step 2): the third root of
// a condition, evaluated by the service and the database alike, checked at
// the grant against the facts schemas of the actions covered, and held to
// facts only where an action says so.
type FactsConditionsSuite struct {
	IntegrationSuite
}

func TestFactsConditionsSuite(t *testing.T) {
	suite.Run(t, new(FactsConditionsSuite))
}

// sqlHoldsWith is mandate.condition_holds over facts, NULL for none.
func (s *FactsConditionsSuite) sqlHoldsWith(ctx context.Context, plans, payloads, facts []string) []string {
	s.T().Helper()
	actions := make([]string, len(plans))
	for i := range actions {
		actions[i] = "a.b"
	}
	var out []string
	s.Require().NoError(db.InTx(ctx, s.W.Pg.App, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT mandate.condition_holds(c.plan::jsonb, c.action, c.payload::jsonb, c.facts::jsonb), mandate.valid_condition_plan(c.plan::jsonb)
			FROM unnest($1::text[], $2::text[], $3::text[], $4::text[]) WITH ORDINALITY AS c(plan, action, payload, facts, i)
			ORDER BY c.i`, plans, actions, payloads, facts)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
			var holds, valid *bool
			if err := row.Scan(&holds, &valid); err != nil {
				return "", err
			}
			s.Require().True(valid != nil && *valid, "the database takes every plan over facts")
			if holds == nil {
				return "unknown", nil
			}
			return fmt.Sprint(*holds), nil
		})
		return err
	}))
	return out
}

func goHoldsWith(plan mandates.Plan, payload, facts string) string {
	var f json.RawMessage
	if facts != "" {
		f = json.RawMessage(facts)
	}
	value, known := plan.EvaluateWith("a.b", json.RawMessage(payload), f)
	if !known {
		return "unknown"
	}
	return fmt.Sprint(value)
}

func (s *FactsConditionsSuite) Test_GoAndPostgresAgreeOverFacts() {
	t := s.W.NewTenant(s.T(), "Acme")
	none := ""
	cases := []struct{ condition, payload, facts, want string }{
		{`facts.amount_paid <= 50`, `{}`, `{"amount_paid": 40}`, "true"},
		{`facts.amount_paid <= 50`, `{}`, `{"amount_paid": 50.0}`, "true"},
		{`facts.amount_paid <= 50`, `{}`, `{"amount_paid": 4000}`, "false"},
		{`facts.amount_paid <= 50`, `{}`, `{}`, "unknown"},
		{`facts.amount_paid <= 50`, `{}`, none, "unknown"},
		{`facts.amount_paid <= 50`, `{"amount_paid": 40}`, none, "unknown"},
		{`facts.order.age <= 30`, `{}`, `{"order": {"age": 12}}`, "true"},
		{`facts.order.age <= 30`, `{}`, `{"order": 12}`, "unknown"},
		{`facts.tier in ["gold", "silver"]`, `{}`, `{"tier": "gold"}`, "true"},
		{`facts.retired == false`, `{}`, `{"retired": false}`, "true"},
		{`has(facts.note)`, `{}`, `{"note": null}`, "true"},
		{`has(facts.note)`, `{}`, `{}`, "false"},
		{`has(facts.note)`, `{}`, none, "unknown"},
		{`has(facts.a.b)`, `{}`, `{"a": {}}`, "false"},
		{`!(facts.amount_paid > 50)`, `{}`, none, "unknown"},
		{`facts.amount_paid <= 50 && payload.category == "lost"`, `{"category": "lost"}`, `{"amount_paid": 40}`, "true"},
		{`facts.amount_paid <= 50 && payload.category == "lost"`, `{"category": "lost"}`, none, "unknown"},
		{`facts.amount_paid <= 50 || payload.category == "lost"`, `{"category": "lost"}`, none, "true"},
		{`facts.amount_paid <= 50 && payload.category == "lost"`, `{"category": "late"}`, none, "false"},
		{`facts["a-b"] == 1`, `{}`, `{"a-b": 1}`, "true"},
	}
	plans, payloads, facts := make([]string, len(cases)), make([]string, len(cases)), make([]string, len(cases))
	compiled := make([]mandates.Plan, len(cases))
	for i, c := range cases {
		plan, err := mandates.CompileCondition(c.condition)
		s.Require().NoError(err, c.condition)
		raw, err := json.Marshal(plan)
		s.Require().NoError(err)
		compiled[i], plans[i], payloads[i] = plan, string(raw), c.payload
		facts[i] = c.facts
		if c.facts == "" {
			facts[i] = "null"
		}
	}
	// NULL::jsonb from SQL null, as an execution without facts passes it.
	sqlFacts := make([]string, len(facts))
	copy(sqlFacts, facts)
	answers := s.sqlHoldsWithNull(t.Owner, plans, payloads, sqlFacts)
	for i, c := range cases {
		name := c.condition + " on " + c.payload + " with facts " + c.facts
		s.Require().Equal(c.want, goHoldsWith(compiled[i], c.payload, c.facts), "Go: "+name)
		s.Require().Equal(c.want, answers[i], "Postgres: "+name)
	}

	// The three-argument forms an older server calls are the same over no
	// facts.
	var three, four *bool
	s.Require().NoError(db.InTx(t.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
		return tx.QueryRow(t.Owner, `SELECT mandate.condition_holds($1::jsonb, 'a.b', '{"n": 1}'), mandate.condition_holds($1::jsonb, 'a.b', '{"n": 1}', NULL)`,
			`{"op":"==","path":["payload","n"],"value":1}`).Scan(&three, &four)
	}))
	s.Require().True(*three)
	s.Require().True(*four)

	for _, bad := range []string{`facts == 1`, `has(facts)`, `facts.a.b.c.d.e.f.g.h.i.j.k == 1`} {
		_, err := mandates.CompileCondition(bad)
		s.Require().Error(err, bad)
	}
}

// sqlHoldsWithNull passes "null" as SQL NULL, not as the JSON null.
func (s *FactsConditionsSuite) sqlHoldsWithNull(ctx context.Context, plans, payloads, facts []string) []string {
	s.T().Helper()
	withNull := make([]*string, len(facts))
	for i := range facts {
		if facts[i] != "null" {
			withNull[i] = &facts[i]
		}
	}
	var out []string
	s.Require().NoError(db.InTx(ctx, s.W.Pg.App, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT mandate.condition_holds(c.plan::jsonb, 'a.b', c.payload::jsonb, c.facts::jsonb)
			FROM unnest($1::text[], $2::text[], $3::text[]) WITH ORDINALITY AS c(plan, payload, facts, i)
			ORDER BY c.i`, plans, payloads, withNull)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
			var holds *bool
			if err := row.Scan(&holds); err != nil {
				return "", err
			}
			if holds == nil {
				return "unknown", nil
			}
			return fmt.Sprint(*holds), nil
		})
		return err
	}))
	return out
}

// Cases nobody wrote: generated conditions, with some of their terms moved
// from the payload to the facts, evaluated over a payload and facts, or no
// facts, by both. A longer hunt: MANDATE_RANDOM_CASES and
// MANDATE_RANDOM_SEED, as for the other differential tests.
func (s *FactsConditionsSuite) Test_GeneratedConditionsOverFactsAgree() {
	cases, seed := testkit.RandomRun(s.T(), 5000)
	g := newGenerator(seed ^ 0xfac75)
	t := s.W.NewTenant(s.T(), "Acme")
	var plans, payloads, facts []string
	var compiled []mandates.Plan
	reached := map[string]int{}
	flush := func() {
		answers := s.sqlHoldsWith(t.Owner, plans, payloads, facts)
		for i := range plans {
			f := facts[i]
			if f == "null" {
				f = ""
			}
			want := goHoldsWith(compiled[i], payloads[i], f)
			s.Require().Equal(want, answers[i], "seed %d\nplan:    %s\npayload: %s\nfacts:   %s", seed, plans[i], payloads[i], facts[i])
			reached[want]++
		}
		plans, payloads, facts, compiled = plans[:0], payloads[:0], facts[:0], compiled[:0]
	}
	for made := 0; made < cases; {
		doc := g.payload()
		plan, err := mandates.CompileCondition(g.condition(3))
		if err != nil {
			continue
		}
		made++
		other := g.payload()
		moved := moveToFacts(plan, func() bool { return g.chance(60) })
		raw, err := json.Marshal(moved)
		s.Require().NoError(err)
		// The facts are the document the condition aimed at, or another,
		// or none; the payload is the other document.
		f := doc
		switch g.r.IntN(5) {
		case 0:
			f = "null"
		case 1:
			f = other
		}
		plans, payloads, facts, compiled = append(plans, string(raw)), append(payloads, other), append(facts, f), append(compiled, moved)
		if len(plans) == randomBatch {
			flush()
		}
	}
	if len(plans) > 0 {
		flush()
	}
	if cases >= 5000 {
		for _, answer := range []string{"true", "false", "unknown"} {
			s.Require().Positive(reached[answer], "no case answered %s", answer)
		}
	}
}

// moveToFacts moves the terms move picks from the payload to the facts.
func moveToFacts(p mandates.Plan, move func() bool) mandates.Plan {
	if len(p.Args) > 0 {
		args := make([]mandates.Plan, len(p.Args))
		for i, a := range p.Args {
			args[i] = moveToFacts(a, move)
		}
		p.Args = args
		return p
	}
	if len(p.Path) > 1 && p.Path[0] == "payload" && move() {
		p.Path = append([]string{"facts"}, p.Path[1:]...)
	}
	return p
}

func (s *FactsConditionsSuite) refunds(owner context.Context, mutate func(*actions.Input)) {
	s.T().Helper()
	in := actions.Input{
		Key: "orders.refund", Risk: RiskLow(), MayExecute: true, Connector: actions.ConnectorNone,
		Schema:      json.RawMessage(`{"type":"object","properties":{"order":{"type":"string"},"category":{"type":"string"},"amount":{"type":"number"}}}`),
		FactsSchema: json.RawMessage(`{"type":"object","properties":{"amount_paid":{"type":"number"},"tier":{"type":"string"}}}`),
	}
	if mutate != nil {
		mutate(&in)
	}
	_, err := s.W.Kernel.Actions.Define(owner, in)
	s.Require().NoError(err)
}

func RiskLow() string { return mandates.RiskLow }

// At the grant, a fact is held to the facts schemas of the actions the
// mandate covers, as a payload field is to their schemas; and an action
// held to facts only takes no condition that reads a claim outside its
// claim fields.
func (s *FactsConditionsSuite) Test_TheGrantChecksFactsAndFactsOnly() {
	t := s.W.NewTenant(s.T(), "Acme")
	s.refunds(t.Owner, nil)
	grant := func(actions []string, condition string) error {
		_, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{Actions: actions, MaxRisk: mandates.RiskLow, BudgetCount: 5, PolicyRef: "P", Days: 30, Condition: condition})
		return err
	}
	s.Require().NoError(grant([]string{"orders.refund"}, `facts.amount_paid <= 50 && payload.category == "lost"`))
	for condition, says := range map[string]string{
		`facts.amount_payd <= 50`: "declares in its facts schema",
		`facts.tier <= 50`:        "never is",
	} {
		err := grant([]string{"orders.refund"}, condition)
		s.Require().Equal(fault.InvalidArgument, fault.CodeOf(err), condition)
		s.Require().ErrorContains(err, says, condition)
	}
	err := grant([]string{"test.low"}, `facts.amount_paid <= 50`)
	s.Require().ErrorContains(err, "no action the mandate covers declares facts")
	s.Require().NoError(grant([]string{"orders.*", "test.low"}, `facts.amount_paid <= 50`), "one covered action declaring the fact is enough")

	// Held to facts only, with category the one claim a condition may read.
	s.refunds(t.Owner, func(in *actions.Input) { in.FactsOnly, in.ClaimFields = true, []string{"category"} })
	s.Require().NoError(grant([]string{"orders.refund"}, `facts.amount_paid <= 50 && payload.category == "lost"`))
	err = grant([]string{"orders.refund"}, `facts.amount_paid <= 50 && payload.amount <= 50`)
	s.Require().ErrorContains(err, "held to facts only")
	err = grant([]string{"orders.*"}, `has(payload.order)`)
	s.Require().ErrorContains(err, "held to facts only", "has() reads a claim too")
	s.Require().NoError(grant([]string{"orders.refund"}, `action == "orders.refund"`), "the action is not a claim")

	// The database holds the claim fields' shape, and facts only to a facts schema.
	err = db.InTx(t.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Owner, `UPDATE mandate.actions SET claim_fields = '["1a"]' WHERE key = 'orders.refund'`)
		return err
	})
	s.Require().Error(err)
	_, err = s.W.Kernel.Actions.Define(t.Owner, actions.Input{Key: "orders.note", Risk: mandates.RiskLow, Connector: actions.ConnectorNone, FactsOnly: true})
	s.Require().Equal(fault.InvalidArgument, fault.CodeOf(err))
	_, err = s.W.Kernel.Actions.Define(t.Owner, actions.Input{Key: "orders.note", Risk: mandates.RiskLow, Connector: actions.ConnectorNone,
		FactsSchema: json.RawMessage(`{"type":"object"}`), ClaimFields: []string{"a"}})
	s.Require().ErrorContains(err, "claim fields")
}

// The service and the database agree on which payload paths a plan reads,
// against the claim fields.
func (s *FactsConditionsSuite) Test_ReadsOnlyAgreesInBoth() {
	t := s.W.NewTenant(s.T(), "Acme")
	for condition, claims := range map[string][]string{
		`facts.a == 1`:            nil,
		`payload.category == "x"`: {"category"},
		`payload.category == "x" && payload.order.id == "o"`: {"category", "order.id"},
		`payload.category == "x" || payload.amount > 1`:      {"category"},
		`payload["a.b"] == 1`:                                {"a.b"},
		`has(payload.order.id)`:                              {"order"},
		`action == "x.y" && facts.b == 2`:                    {},
	} {
		plan, err := mandates.CompileCondition(condition)
		s.Require().NoError(err)
		raw, err := json.Marshal(plan)
		s.Require().NoError(err)
		list := claims
		if list == nil {
			list = []string{}
		}
		claimsJson, err := json.Marshal(list)
		s.Require().NoError(err)
		var sql bool
		s.Require().NoError(db.InTx(t.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
			return tx.QueryRow(t.Owner, `SELECT mandate.plan_reads_only($1::jsonb, $2::jsonb)`, string(raw), string(claimsJson)).Scan(&sql)
		}))
		s.Require().Equal(plan.ReadsOnly(claims), sql, condition)
	}
	plan, err := mandates.CompileCondition(`payload.category == "x" && payload.order.id == "o"`)
	s.Require().NoError(err)
	s.Require().True(plan.ReadsOnly([]string{"category", "order.id"}))
	s.Require().False(plan.ReadsOnly([]string{"category"}))
	key, err := mandates.CompileCondition(`payload["a.b"] == 1`)
	s.Require().NoError(err)
	s.Require().False(key.ReadsOnly([]string{"a.b"}), "a key with a dot is not the path a.b: read as a claim, it is refused")
}

// What stands in the way names a term over facts; for an agent never with
// the value the system holds, and for a person with it.
func (s *FactsConditionsSuite) Test_UnmetNamesAFactWithoutItsValueForTheAgent() {
	plan, err := mandates.CompileCondition(`facts.amount_paid <= 50 && payload.category == "lost"`)
	s.Require().NoError(err)
	payload, facts := json.RawMessage(`{"category": "lost"}`), json.RawMessage(`{"amount_paid": 4000}`)
	s.Require().Equal([]string{"facts.amount_paid <= 50 (a fact the system holds does not meet it)"}, plan.UnmetWith("a.b", payload, facts, false))
	s.Require().Equal([]string{"facts.amount_paid <= 50 (facts.amount_paid is 4000)"}, plan.UnmetWith("a.b", payload, facts, true))
	s.Require().Equal([]string{"facts.amount_paid <= 50 (no facts were attested)"}, plan.UnmetWith("a.b", payload, nil, false))

	// Facts that cannot be read are none: the payload's terms still count.
	onPayload, err := mandates.CompileCondition(`payload.category == "lost"`)
	s.Require().NoError(err)
	s.Require().True(onPayload.HoldsWith("a.b", payload, json.RawMessage(`{not json`)))
	s.Require().Equal([]string{"facts.amount_paid <= 50 (no facts were attested)"}, plan.UnmetWith("a.b", payload, json.RawMessage(`{not json`), true))
}
