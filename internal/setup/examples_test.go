package setup_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/internal/setup"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
)

// ExamplesSuite tests what a setup file says of the examples a mandate
// carries (docs/design-try-second-round.md, 6): granted with the mandate,
// set in place on one that stays, judged in the plan against the actions as
// the file has them, and described back.
type ExamplesSuite struct {
	IntegrationSuite
}

func TestExamplesSuite(t *testing.T) {
	suite.Run(t, new(ExamplesSuite))
}

// refundAt is a setup with a refund action at the risk given, an agent,
// and its mandate up to low risk with the examples given.
func (s *ExamplesSuite) refundAt(risk, examples string) string {
	return `
version: 1
actions:
  - key: refunds.issue
    risk: ` + risk + `
    without_a_person: true
    url: https://billing.example/hooks/pgmandate
    schema:
      type: object
      required: [order_id, amount]
      properties:
        order_id: {type: string, pattern: "^O-[0-9]+$"}
        amount: {type: number}
        reason: {type: string}
agents:
  - {name: billing-bot, mode: live}
mandates:
  - agent: billing-bot
    actions: [refunds.issue]
    budget: 200
    condition: payload.amount <= 50 && payload.reason == "damaged"
    policy: AI-POLICY-1 §4
    until: ` + s.until(90) + `
` + examples
}

const threeExamples = `    examples:
      - name: the limit itself
        payload: {order_id: O-1, amount: 50, reason: damaged}
        expect: allow
      - name: a cent over
        payload: {order_id: O-2, amount: 50.01, reason: damaged}
        expect: wait
        because: condition_not_met
      - name: not damaged
        payload: {order_id: O-3, amount: 10, reason: late}
        expect: wait
`

// A mandate of the file is granted with its examples, each said in the
// plan with what it would do; applied again there is nothing to change;
// and the tenant described back writes them as the file does.
func (s *ExamplesSuite) Test_AMandateIsGrantedWithItsExamplesAndDescribedBack() {
	t := s.W.NewTenant(s.T(), "Acme")
	other := s.W.NewTenant(s.T(), "Other")
	file := s.parse(s.refundAt("low", threeExamples))

	plan := s.plan(t, file, setup.Options{})
	s.Require().Empty(plan.Problems, plan.Text())
	text := plan.Text()
	s.Require().Contains(text, `      example + the example "the limit itself" expects to be allowed, and would be allowed`+"\n")
	s.Require().Contains(text, `      example + the example "a cent over" expects to wait for condition_not_met, and would wait for condition_not_met (payload.amount <= 50`)
	s.Require().Contains(text, `      example + the example "not damaged" expects to wait, and would wait for condition_not_met`)

	s.apply(t, file)
	held, err := s.W.Kernel.Mandates.List(t.Owner, false)
	s.Require().NoError(err)
	s.Require().Len(held, 1)
	s.Require().Len(held[0].Examples, 3)
	s.Require().Equal("refunds.issue", held[0].Examples[0].Action, "filled in: the mandate covers one action")
	s.Require().JSONEq(`{"order_id":"O-2","amount":50.01,"reason":"damaged"}`, string(held[0].Examples[1].Payload))

	written := s.described(t)
	s.Require().Contains(written, "    examples:\n      - name: the limit itself\n        payload:\n")
	s.Require().Contains(written, "        expect: wait\n        because: condition_not_met\n")
	s.Require().NotContains(written, "action: refunds.issue", "left out, as the mandate covers one action")

	// Written in JSON, in another order, with the action named: the same.
	again := strings.Replace(s.refundAt("low", threeExamples), `      - name: the limit itself
        payload: {order_id: O-1, amount: 50, reason: damaged}
        expect: allow
`, "", 1) + `      - {"name": "the limit itself", "action": "refunds.issue", "payload": {"reason": "damaged", "amount": 50.0, "order_id": "O-1"}, "expect": "allow"}
`
	s.Require().Empty(s.plan(t, s.parse(again), setup.Options{}).Changes)

	theirs, err := s.W.Kernel.Mandates.List(other.Owner, false)
	s.Require().NoError(err)
	s.Require().Empty(theirs)
}

// Examples changed on a mandate that stays are set in place: the same
// mandate, whose budget keeps counting, and what is gained, changed and
// lost is said.
func (s *ExamplesSuite) Test_ChangedExamplesKeepTheMandateAndItsBudget() {
	t := s.W.NewTenant(s.T(), "Acme")
	lowFile := func(examples string) setup.File {
		return s.parse(`
version: 1
mandates:
  - agent: bot
    actions: [test.low]
    budget: 5
    condition: payload.n <= 3
    policy: P-1
    until: ` + s.until(30) + `
` + examples)
	}
	s.apply(t, lowFile(`    examples:
      - {name: three, payload: {n: 3}, expect: allow}
      - {name: four, payload: {n: 4}, expect: wait}
`))
	held, err := s.W.Kernel.Mandates.List(t.Owner, false)
	s.Require().NoError(err)
	s.Require().Len(held, 1)
	id := held[0].Id
	p, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{Rationale: "Why.", IdempotencyKey: uuid.NewString(), Action: "test.low", Title: "T", Payload: json.RawMessage(`{"n":1}`)})
	s.Require().NoError(err)
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, p.Id))

	changed := lowFile(`    examples:
      - {name: four, payload: {n: 4}, expect: wait, because: condition_not_met}
      - {name: two, payload: {n: 2}, expect: allow}
`)
	plan := s.plan(t, changed, setup.Options{})
	s.Require().Empty(plan.Problems, plan.Text())
	s.Require().Len(plan.Changes, 1, plan.Text())
	s.Require().Equal(setup.Alter, plan.Changes[0].Op)
	s.Require().Equal([]string{
		`Its examples are set in place: it stays in force, and its budget and "at most" keep counting`,
		`example ~ the example "four" expects to wait for condition_not_met, and would wait for condition_not_met (payload.n <= 3 (payload.n is 4))`,
		`example + the example "two" expects to be allowed, and would be allowed`,
		`example - the example "three"`,
	}, plan.Changes[0].Lines)
	s.Require().NotContains(plan.Text(), "revoked")

	s.apply(t, changed)
	after, err := s.W.Kernel.Mandates.List(t.Owner, false)
	s.Require().NoError(err)
	s.Require().Len(after, 1)
	s.Require().Equal(id, after[0].Id, "the same mandate")
	s.Require().Equal([]string{"four", "two"}, []string{after[0].Examples[0].Name, after[0].Examples[1].Name})
	spent, err := s.W.Kernel.Mandates.Spent(t.Owner, id)
	s.Require().NoError(err)
	s.Require().EqualValues(1, spent, "its budget keeps counting")
	s.Require().Contains(s.eventTypes(t.Owner, id), "mandate.examples_set")

	// None in the file: they are all dropped, in place.
	s.apply(t, lowFile(""))
	after, err = s.W.Kernel.Mandates.List(t.Owner, false)
	s.Require().NoError(err)
	s.Require().Equal(id, after[0].Id)
	s.Require().Empty(after[0].Examples)
	s.Require().NotContains(s.described(t), "examples:")
}

// A file that loosens an action together with the example that said it
// must not goes through: the example is dropped before the action
// changes, and the file's set after. Loosened alone, the plan refuses it,
// as defining the action would be refused.
func (s *ExamplesSuite) Test_AFileThatChangesAnActionAndItsExamplesTogetherApplies() {
	t := s.W.NewTenant(s.T(), "Acme")
	// Medium, the mandate allows nothing, which is what the example says.
	mustWait := `    anyway: true
    examples:
      - name: medium waits
        payload: {order_id: O-1, amount: 5, reason: damaged}
        expect: wait
        because: risk_above_mandate
`
	s.apply(t, s.parse(s.refundAt("medium", mustWait)))

	// Lowered alone, the example would be allowed.
	alone := s.plan(t, s.parse(s.refundAt("low", mustWait)), setup.Options{})
	s.Require().Len(alone.Problems, 1, alone.Text())
	s.Require().Contains(alone.Problems[0], `mandate AI-POLICY-1 §4: the example "medium waits" expects to wait for risk_above_mandate, and would be allowed, so defining refunds.issue as the file does would be refused`)

	together := s.parse(s.refundAt("low", `    examples:
      - name: low is allowed
        payload: {order_id: O-1, amount: 5, reason: damaged}
        expect: allow
`))
	plan := s.plan(t, together, setup.Options{})
	s.Require().Empty(plan.Problems, plan.Text())
	s.Require().Len(plan.Changes, 2, plan.Text())
	result := s.apply(t, together)
	s.Require().Len(result.Done, 2)
	s.Require().Equal(setup.KindAction, result.Done[0].Kind, "the action changes before its examples are set: %v", result.Done)
	refund, err := s.W.Kernel.Actions.Get(t.Owner, "refunds.issue")
	s.Require().NoError(err)
	s.Require().Equal(mandates.RiskLow, refund.Risk)
	held, err := s.W.Kernel.Mandates.List(t.Owner, false)
	s.Require().NoError(err)
	s.Require().Len(held, 1)
	s.Require().Equal("low is allowed", held[0].Examples[0].Name)

	// Made stricter with the example left as it is: made, and said.
	stricter := s.parse(s.refundAt("medium", `    examples:
      - name: low is allowed
        payload: {order_id: O-1, amount: 5, reason: damaged}
        expect: allow
`))
	plan = s.plan(t, stricter, setup.Options{})
	s.Require().Empty(plan.Problems, plan.Text())
	s.Require().Contains(plan.Notes, `mandate AI-POLICY-1 §4 stays in force with an example that will no longer hold: the example "low is allowed" expects to be allowed, and would wait for risk_above_mandate`)
	s.apply(t, stricter)
}

// An example that does not hold stops the plan, for a mandate granted and
// for one whose examples are set, and anyway does not pass it. One an
// agent could not propose is refused whatever it expects.
func (s *ExamplesSuite) Test_AFailingExampleIsAProblemAnywayDoesNotPass() {
	t := s.W.NewTenant(s.T(), "Acme")
	failing := `    anyway: true
    examples:
      - name: the limit itself
        payload: {order_id: O-1, amount: 50, reason: damaged}
        expect: wait
`
	plan := s.plan(t, s.parse(s.refundAt("low", failing)), setup.Options{})
	s.Require().Len(plan.Problems, 1, plan.Text())
	s.Require().Equal(`mandate AI-POLICY-1 §4: the example "the limit itself" expects to wait, and would be allowed; an example is not granted anyway: change the condition or the example`, plan.Problems[0])
	_, err := setup.Apply(t.Owner, s.W.Kernel, plan, "owner@test.example")
	s.Require().ErrorIs(err, setup.ErrProblems)

	malformed := s.plan(t, s.parse(s.refundAt("low", `    examples:
      - {name: no order, payload: {order_id: X, amount: 5}, expect: wait}
`)), setup.Options{})
	s.Require().Len(malformed.Problems, 1, malformed.Text())
	s.Require().Contains(malformed.Problems[0], `the example "no order"`)

	// On a mandate that stays, a set that does not hold is refused too,
	// and the mandate keeps the examples it has.
	s.apply(t, s.parse(s.refundAt("low", threeExamples)))
	wrong := s.parse(s.refundAt("low", strings.Replace(threeExamples, "amount: 50.01", "amount: 49", 1)))
	plan = s.plan(t, wrong, setup.Options{})
	s.Require().Len(plan.Problems, 1, plan.Text())
	s.Require().Contains(plan.Problems[0], `mandate AI-POLICY-1 §4: the example "a cent over" expects to wait for condition_not_met, and would be allowed; an example is not set anyway`)
	held, err := s.W.Kernel.Mandates.List(t.Owner, false)
	s.Require().NoError(err)
	s.Require().JSONEq(`{"order_id":"O-2","amount":50.01,"reason":"damaged"}`, string(held[0].Examples[1].Payload))

	// A shape the service refuses is said as a problem of the mandate.
	unknown := s.plan(t, s.parse(s.refundAt("low", `    examples:
      - {name: a, action: tickets.close, payload: {}, expect: allow}
`)), setup.Options{})
	s.Require().Len(unknown.Problems, 1, unknown.Text())
	s.Require().Contains(unknown.Problems[0], "the mandate does not cover tickets.close")
}

// The examples of a file are read as strictly as the rest of it, and what
// their payloads and facts hold is theirs: a null or a field named count is
// a value like any other.
func TestExamplesAreReadStrictly(t *testing.T) {
	file, err := setup.Parse([]byte(`
version: 1
mandates:
  - actions: [refunds.issue]
    budget: 1
    policy: P
    until: 2027-03-01
    examples:
      - name: a null and a count
        payload: {note: null, count: 1.5, only: yes, when: 2026-01-01}
        facts: {amount_paid: 12345678901234567890}
        expect: wait
`))
	require.NoError(t, err)
	example := file.Mandates[0].Examples[0]
	require.Equal(t, map[string]any{"note": nil, "count": 1.5, "only": "yes", "when": "2026-01-01"}, example.Payload.Value)

	for name, text := range map[string]string{
		"an unknown key":       "      - {name: a, payload: {}, expect: allow, expected: wait}\n",
		"a because left empty": "      - name: a\n        payload: {}\n        expect: wait\n        because:\n",
		"a payload left empty": "      - name: a\n        payload:\n        expect: wait\n",
		"an empty entry":       "      -\n",
	} {
		_, err := setup.Parse([]byte("version: 1\nmandates:\n  - actions: [a.b]\n    budget: 1\n    policy: P\n    until: 2027-03-01\n    examples:\n" + text))
		require.Error(t, err, name)
	}

	list, err := setup.ParseExamples([]byte(`[{"name": "a", "payload": {"n": null}, "facts": {"x": 1}, "expect": "wait", "because": "condition_not_met"}]`))
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.JSONEq(t, `{"n":null}`, string(list[0].Payload))
	require.JSONEq(t, `{"x":1}`, string(list[0].Facts))
	require.Equal(t, mandates.SkipConditionUnmet, list[0].Because)

	list, err = setup.ParseExamples([]byte("[]\n"))
	require.NoError(t, err)
	require.NotNil(t, list, "an empty list clears the examples")
	require.Empty(t, list)
	for name, text := range map[string]string{
		"empty":          "",
		"not a list":     "name: a\n",
		"an unknown key": "- {name: a, payload: {}, expect: allow, colour: red}\n",
		"a tag":          "- {name: a, payload: {reason: !late}, expect: wait}\n",
		"two documents":  "[]\n---\n[]\n",
	} {
		_, err := setup.ParseExamples([]byte(text))
		require.Error(t, err, name)
	}
}
