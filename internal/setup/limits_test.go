package setup_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/internal/setup"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
)

// LimitsSuite tests what a setup file says of limits per key
// (docs/design-limits-per-key.md): an action's key field and its cap per
// key, and a mandate's "at most", planned in words, applied through the
// services and described back.
type LimitsSuite struct {
	IntegrationSuite
}

func TestLimitsSuite(t *testing.T) {
	suite.Run(t, new(LimitsSuite))
}

const (
	capOf1In90d = "at most 1 in 90d is carried out for one customer_id without a person, whoever allowed the earlier ones: the next for it waits for a person"
	neverEdited = "A mandate is never edited: this one is revoked and a new one granted in its place; between the two, what it covers waits for a person"
	budgetAnew  = "The new one's budget counts from zero this month"
	atMostAnew  = `The new one's "at most" counts from zero too`
)

// refunds is a setup with one action, whose key field and cap are the
// lines given, an agent, and the mandates given.
func refunds(key, granted string) string {
	return `
version: 1
actions:
  - key: refunds.issue
    risk: low
    without_a_person: true
    url: https://billing.example/hooks/pgmandate
    schema:
      type: object
      required: [customer_id, account_id]
      properties:
        customer_id: {type: string, pattern: "^C-[0-9]+$"}
        account_id: {type: integer}
` + key + `agents:
  - {name: helpdesk-bot, mode: live}
mandates:
` + granted
}

// mandate is a mandate of helpdesk-bot for refunds, with the lines given.
func (s *LimitsSuite) mandate(extra string) string {
	return `  - agent: helpdesk-bot
    actions: [refunds.issue]
    budget: 200
    policy: AI-POLICY-1 §4
    until: ` + s.until(90) + "\n" + extra
}

// A file with a key field, a cap per key and "at most" sets the tenant up
// as it says, each said in the plan; applied again there is nothing to
// change; and the tenant described back is a file whose plan is empty,
// with every window in the largest unit that holds it whole.
func (s *LimitsSuite) Test_AKeyFieldACapAndAtMostAreAppliedAndThenAtRest() {
	t := s.W.NewTenant(s.T(), "Acme")
	other := s.W.NewTenant(s.T(), "Other")
	text := refunds("    key_field: customer_id\n    per_key: {at_most: 1, window: 90d}\n",
		s.mandate("    at_most:\n      - {count: 100, window: 24h}\n      - {count: 20, window: 60m}\n"))
	file := s.parse(text)

	plan := s.plan(t, file, setup.Options{})
	s.Require().Empty(plan.Problems)
	s.Require().Len(plan.Changes, 3, plan.Text())
	s.Require().Equal([]string{
		"defined; low risk; a mandate may allow it without a person; delivered to billing.example, which must be told its audience; a proposal is for its customer_id; " + capOf1In90d,
	}, plan.Changes[0].Lines)
	s.Require().Contains(plan.Text(), "helpdesk-bot may have refunds.issue carried out without a person, up to low risk, 200 a month, at most 20 in 1h and 100 in 1d, until ")
	// Nothing was changed by planning.
	defined, err := s.W.Kernel.Actions.List(t.Owner, false)
	s.Require().NoError(err)
	s.Require().Empty(defined)

	s.apply(t, file)
	refund, err := s.W.Kernel.Actions.Get(t.Owner, "refunds.issue")
	s.Require().NoError(err)
	s.Require().Equal("customer_id", refund.KeyField)
	s.Require().Equal(&mandates.AtMost{Count: 1, WindowSeconds: 90 * 24 * 3600}, refund.PerKey)
	held, err := s.W.Kernel.Mandates.List(t.Owner, false)
	s.Require().NoError(err)
	s.Require().Len(held, 1)
	s.Require().Equal([]mandates.AtMost{{Count: 100, WindowSeconds: 24 * 3600}, {Count: 20, WindowSeconds: 3600}}, held[0].AtMost, "as the file writes them")
	s.Require().EqualValues(200, held[0].BudgetCount)

	// The order "at most" are written in is not a term: the same mandate.
	swapped := s.parse(strings.Replace(text, "      - {count: 100, window: 24h}\n      - {count: 20, window: 60m}\n", "      - {count: 20, window: 1h}\n      - {count: 100, window: 1d}\n", 1))
	s.Require().Empty(s.plan(t, swapped, setup.Options{}).Changes)

	// Described back: the same setup, the windows as a person writes them.
	written := s.described(t)
	s.Require().Contains(written, "    key_field: customer_id\n    per_key:\n      at_most: 1\n      window: 90d\n")
	s.Require().Contains(written, "    budget: 200\n    at_most:\n      - count: 20\n        window: 1h\n      - count: 100\n        window: 1d\n")

	// Another tenant has none of it.
	theirs, err := s.W.Kernel.Actions.List(other.Owner, false)
	s.Require().NoError(err)
	s.Require().Empty(theirs)
	s.Require().NotContains(s.described(other), "key_field")
}

// A key field and a cap added, changed and removed each plan as a line
// that says what it means, apply as the one definition a person would
// make, and leave a tenant that is described as it is. When the key field
// changes or goes on an action that has or had a cap, the plan says the
// counts per key start again.
func (s *LimitsSuite) Test_EachChangeOfAKeyFieldAndACapIsSaidAndMade() {
	t := s.W.NewTenant(s.T(), "Acme")
	s.apply(t, s.parse(refunds("", "")))
	s.Require().NotContains(s.described(t), "key_field")

	changes := 0
	step := func(key, field string, perKey *mandates.AtMost, lines ...string) {
		s.T().Helper()
		file := s.parse(refunds(key, ""))
		plan := s.plan(t, file, setup.Options{})
		s.Require().Empty(plan.Problems)
		s.Require().Len(plan.Changes, 1, plan.Text())
		s.Require().Equal(setup.KindAction, plan.Changes[0].Kind)
		s.Require().Equal(setup.Alter, plan.Changes[0].Op)
		s.Require().Equal(lines, plan.Changes[0].Lines)
		for _, line := range lines {
			s.Require().Contains(plan.Text(), "      "+line+"\n")
		}
		result := s.apply(t, file)
		s.Require().Len(result.Done, 1)
		changes++
		stored, err := s.W.Kernel.Actions.Get(t.Owner, "refunds.issue")
		s.Require().NoError(err)
		s.Require().Equal(field, stored.KeyField)
		s.Require().Equal(perKey, stored.PerKey)
		s.described(t)
	}

	step("    key_field: customer_id\n", "customer_id", nil,
		"key field customer_id: a proposal made from now on is for its customer_id; one made before has no key")
	step("    key_field: customer_id\n    per_key: {at_most: 1, window: 90d}\n", "customer_id", &mandates.AtMost{Count: 1, WindowSeconds: 90 * 24 * 3600},
		"cap per key: "+capOf1In90d+", and so does a proposal without a key")
	step("    key_field: customer_id\n    per_key: {at_most: 3, window: 36h}\n", "customer_id", &mandates.AtMost{Count: 3, WindowSeconds: 36 * 3600},
		"cap per key: at most 1 in 90d → 3 in 36h")
	// Another key field under a cap: the counts are of the old field's values.
	step("    key_field: account_id\n    per_key: {at_most: 3, window: 36h}\n", "account_id", &mandates.AtMost{Count: 3, WindowSeconds: 36 * 3600},
		"key field customer_id → account_id: a proposal made from now on is for its account_id",
		"What was carried out before is named by customer_id, so the counts per key start again")
	step("    key_field: account_id\n", "account_id", nil,
		"cap per key removed: at most 3 in 36h no longer holds, and a mandate may allow any number for one key within its own limits")
	// Without a cap on either side there are no counts to start again.
	step("    key_field: customer_id\n", "customer_id", nil,
		"key field account_id → customer_id: a proposal made from now on is for its customer_id")
	step("", "", nil,
		"key field customer_id removed: a proposal made from now on has no key")
	// Both at once, each with its line.
	step("    key_field: customer_id\n    per_key: {at_most: 2, window: 30m}\n", "customer_id", &mandates.AtMost{Count: 2, WindowSeconds: 1800},
		"key field customer_id: a proposal made from now on is for its customer_id; one made before has no key",
		"cap per key: at most 2 in 30m is carried out for one customer_id without a person, whoever allowed the earlier ones: the next for it waits for a person, and so does a proposal without a key")
	// The key field changes and the cap goes: the action had one.
	step("    key_field: account_id\n", "account_id", nil,
		"key field customer_id → account_id: a proposal made from now on is for its account_id",
		"cap per key removed: at most 2 in 30m no longer holds, and a mandate may allow any number for one key within its own limits",
		"What was carried out before is named by customer_id, so the counts per key start again")
	step("    key_field: account_id\n    per_key: {at_most: 1, window: 1d}\n", "account_id", &mandates.AtMost{Count: 1, WindowSeconds: 24 * 3600},
		"cap per key: at most 1 in 1d is carried out for one account_id without a person, whoever allowed the earlier ones: the next for it waits for a person, and so does a proposal without a key")
	// Both go.
	step("", "", nil,
		"key field account_id removed: a proposal made from now on has no key",
		"cap per key removed: at most 1 in 1d no longer holds, and a mandate may allow any number for one key within its own limits",
		"What was carried out before is named by account_id, so the counts per key start again")

	// Each was the change a person makes by hand, with its event.
	stored, err := s.W.Kernel.Actions.Get(t.Owner, "refunds.issue")
	s.Require().NoError(err)
	types := s.eventTypes(t.Owner, stored.Id)
	s.Require().Len(types, 1+changes)
	s.Require().Equal("action.defined", types[0])
	for _, changed := range types[1:] {
		s.Require().Equal("action.changed", changed)
	}
}

// A mandate's "at most" is one of its terms, as its budget is: a mandate
// whose "at most" differs is revoked and granted anew, and the plan says
// what differs and that the counts start again. One the file does not have
// is revoked with its "at most" said.
func (s *LimitsSuite) Test_AMandateWhoseAtMostDiffersIsReplaced() {
	t := s.W.NewTenant(s.T(), "Acme")
	s.apply(t, s.parse(refunds("", s.mandate("    at_most: [{count: 20, window: 1h}]\n"))))

	replaced := 0
	step := func(extra string, want []mandates.AtMost, lines ...string) {
		s.T().Helper()
		before, err := s.W.Kernel.Mandates.List(t.Owner, false)
		s.Require().NoError(err)
		s.Require().Len(before, 1)
		file := s.parse(refunds("", s.mandate(extra)))
		plan := s.plan(t, file, setup.Options{})
		s.Require().Empty(plan.Problems)
		s.Require().Len(plan.Changes, 1, plan.Text())
		change := plan.Changes[0]
		s.Require().Equal(setup.KindMandate, change.Kind)
		s.Require().Equal(setup.Alter, change.Op)
		s.Require().Equal("AI-POLICY-1 §4", change.Name)
		s.Require().Equal(lines, change.Lines)
		s.Require().Len(change.Counts, 1)
		s.Require().Regexp(`^The old one has allowed 0 of \d+ this month$`, change.Counts[0])
		for _, line := range lines {
			s.Require().Contains(plan.Text(), "      "+line+"\n")
		}

		result := s.apply(t, file)
		s.Require().Len(result.Done, 1)
		replaced++
		after, err := s.W.Kernel.Mandates.List(t.Owner, false)
		s.Require().NoError(err)
		s.Require().Len(after, 1)
		s.Require().NotEqual(before[0].Id, after[0].Id, "a mandate with another \"at most\" is a new one")
		s.Require().ElementsMatch(want, after[0].AtMost)
		was, err := s.W.Kernel.Mandates.Get(t.Owner, before[0].Id)
		s.Require().NoError(err)
		s.Require().NotNil(was.RevokedAt)
		s.Require().Contains(s.eventTypes(t.Owner, before[0].Id), "mandate.revoked")
		s.Require().Contains(s.eventTypes(t.Owner, after[0].Id), "mandate.granted")
		s.described(t)
	}

	step("    at_most: [{count: 30, window: 1h}]\n", []mandates.AtMost{{Count: 30, WindowSeconds: 3600}},
		"at most 20 in 1h → 30 in 1h", neverEdited, budgetAnew, atMostAnew)
	step("    at_most: [{count: 100, window: 1d}, {count: 30, window: 1h}]\n", []mandates.AtMost{{Count: 30, WindowSeconds: 3600}, {Count: 100, WindowSeconds: 24 * 3600}},
		"at most 30 in 1h → 30 in 1h and 100 in 1d", neverEdited, budgetAnew, atMostAnew)
	// Without one, the new mandate is held to its budget alone, and nothing
	// is said of counts it does not have.
	step("", nil,
		"at most 30 in 1h and 100 in 1d → none", neverEdited, budgetAnew)
	step("    at_most: [{count: 5, window: 1m}]\n", []mandates.AtMost{{Count: 5, WindowSeconds: 60}},
		"at most none → 5 in 1m", neverEdited, budgetAnew, atMostAnew)
	// With its budget, each term on its line.
	file := strings.Replace(refunds("", s.mandate("    at_most: [{count: 5, window: 2m}]\n")), "budget: 200", "budget: 300", 1)
	plan := s.plan(t, s.parse(file), setup.Options{})
	s.Require().Len(plan.Changes, 1, plan.Text())
	s.Require().Equal([]string{"budget 200 → 300 a month", "at most 5 in 1m → 5 in 2m", neverEdited, budgetAnew, atMostAnew}, plan.Changes[0].Lines)
	s.Require().Equal(4, replaced)

	// Left out of the file, it is revoked, and the plan says what goes.
	gone := s.plan(t, s.parse(refunds("", "")), setup.Options{})
	s.Require().Len(gone.Changes, 1, gone.Text())
	s.Require().Equal(setup.Remove, gone.Changes[0].Op)
	s.Require().Len(gone.Changes[0].Lines, 1)
	s.Require().Contains(gone.Changes[0].Lines[0], "in force, not in the file: revoked. Helpdesk-bot may have refunds.issue carried out without a person, up to low risk, 200 a month, at most 5 in 1m, until ")
}

// What the services refuse of a key field, a cap and an "at most" is said
// in the plan, and nothing is applied; what they only warn of is a note on
// the change.
func (s *LimitsSuite) Test_APlanSaysWhatAKeyFieldACapAndAtMostCannotBe() {
	t := s.W.NewTenant(s.T(), "Acme")
	action := func(schema, rest string) string {
		return "version: 1\nactions:\n  - key: refunds.issue\n    risk: low\n    without_a_person: true\n    url: https://billing.example/hook\n" + schema + rest
	}
	keyed := "    schema: {type: object, required: [customer_id], properties: {customer_id: {type: string}}}\n"
	for text, want := range map[string]string{
		"version: 1\nactions:\n  - {key: tickets.note, risk: low, key_field: customer_id}\n":                              "action tickets.note: a key field needs a payload schema that requires it, so that no proposal is made without its key",
		action("    schema: {type: object, properties: {customer_id: {type: string}}}\n", "    key_field: customer_id\n"): "action refunds.issue: the payload schema must require the key field customer_id, as a string or an integer",
		action(keyed, "    key_field: customer id\n"):                                                                     "action refunds.issue: the key field is a payload path of dotted names",
		action(keyed, "    key_field: customer_id\n    per_key: {at_most: 1000000001, window: 1d}\n"):                     "action refunds.issue: the cap per key: the count is 1 to 1,000,000,000",
	} {
		plan := s.plan(t, s.parse(text), setup.Options{})
		s.Require().Len(plan.Problems, 1, "%s: %v", text, plan.Problems)
		s.Require().Contains(plan.Problems[0], want)
		_, err := setup.Apply(t.Owner, s.W.Kernel, plan, "owner@test.example")
		s.Require().ErrorIs(err, setup.ErrProblems)
	}
	// A window past 366 days is not a window: the file is refused when it
	// is read, with its line, before any plan.
	for _, text := range []string{
		action(keyed, "    key_field: customer_id\n    per_key: {at_most: 1, window: 367d}\n"),
		action(keyed, "mandates:\n  - {actions: [refunds.issue], budget: 5, policy: P, until: "+s.until(30)+", at_most: [{count: 20, window: 367d}]}\n"),
		action(keyed, "    key_field: customer_id\n    per_key: {at_most: 1, window: 213504d}\n"),
	} {
		_, err := setup.Parse([]byte(text))
		s.Require().ErrorContains(err, "is not a window: a window is from 1 minute to 366 days", text)
		s.Require().ErrorContains(err, "line ", text)
	}
	defined, err := s.W.Kernel.Actions.List(t.Owner, false)
	s.Require().NoError(err)
	s.Require().Empty(defined, "a plan with a problem applies nothing")

	// A text key with no pattern is more than one key when it is written
	// in more than one way; with facts, a key not paired with one is the
	// agent's claim. Defining says both, so the plan does, once.
	loose := action(keyed, "    facts: {schema: {type: object, properties: {customer_id: {type: string}}}}\n")
	plan := s.plan(t, s.parse(loose), setup.Options{})
	s.Require().Len(plan.Changes, 1)
	s.Require().Len(plan.Changes[0].Lines, 1, "no key field, nothing to note")
	s.apply(t, s.parse(loose))
	plan = s.plan(t, s.parse(loose+"    key_field: customer_id\n"), setup.Options{})
	s.Require().Empty(plan.Problems)
	s.Require().Len(plan.Changes, 1, plan.Text())
	s.Require().Equal([]string{
		"key field customer_id: a proposal made from now on is for its customer_id; one made before has no key",
		"note: keys are compared exactly, and the schema gives customer_id no pattern: C-1, c-1 and \" C-1\" would be three keys. Give it a pattern, and have the receiver refuse an id in any other form",
		"note: the key field customer_id is not paired with a fact: it is then the agent's claim, unless it is the id the receiver acts on",
	}, plan.Changes[0].Lines)
	s.apply(t, s.parse(loose+"    key_field: customer_id\n"))
	// What was said when the key field came is not said again of a change
	// that leaves it as it is.
	plan = s.plan(t, s.parse(loose+"    key_field: customer_id\n    per_key: {at_most: 1, window: 90d}\n"), setup.Options{})
	s.Require().Len(plan.Changes, 1, plan.Text())
	s.Require().Equal([]string{"cap per key: " + capOf1In90d + ", and so does a proposal without a key"}, plan.Changes[0].Lines)
	// A new action is told it with its definition.
	fresh := s.W.NewTenant(s.T(), "Fresh")
	plan = s.plan(fresh, s.parse(loose+"    key_field: customer_id\n"), setup.Options{})
	s.Require().Len(plan.Changes, 1, plan.Text())
	s.Require().Len(plan.Changes[0].Lines, 3)
	s.Require().Contains(plan.Changes[0].Lines[0], "; a proposal is for its customer_id")
	s.Require().Contains(plan.Changes[0].Lines[1], "note: keys are compared exactly")
	s.Require().Contains(plan.Changes[0].Lines[2], "note: the key field customer_id is not paired with a fact")
}

// The services take a window in whole minutes, as a file says it, and the
// database any number of seconds from sixty. A tenant with a window of odd
// seconds, written past the services, is never described as a file that
// does not read: an action's cap stops the description with what to do,
// and a mandate is named apart, as every mandate a file cannot say is.
func (s *LimitsSuite) Test_AWindowAFileCannotWriteIsNotWritten() {
	t := s.W.NewTenant(s.T(), "Acme")
	schema := []byte(`{"type":"object","required":["customer_id"],"properties":{"customer_id":{"type":"integer"}}}`)
	define := func(windowSeconds int64) {
		s.T().Helper()
		_, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{
			Key: "refunds.issue", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorNone, Schema: schema,
			KeyField: "customer_id", PerKey: &mandates.AtMost{Count: 2, WindowSeconds: windowSeconds},
		})
		s.Require().NoError(err)
	}
	// The service refuses seconds that are no whole minutes; such a
	// window is written straight to the database, as its owner.
	direct := func(statement string, args ...any) {
		s.T().Helper()
		tx, err := s.W.Pg.Owner.Begin(context.Background())
		s.Require().NoError(err)
		defer tx.Rollback(context.Background()) //nolint:errcheck
		_, err = tx.Exec(context.Background(), `SET LOCAL session_replication_role = replica`)
		s.Require().NoError(err)
		_, err = tx.Exec(context.Background(), statement, args...)
		s.Require().NoError(err)
		s.Require().NoError(tx.Commit(context.Background()))
	}
	define(120)
	_, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{
		Key: "refunds.issue", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorNone, Schema: schema,
		KeyField: "customer_id", PerKey: &mandates.AtMost{Count: 2, WindowSeconds: 90},
	})
	s.Require().ErrorContains(err, "the window is in whole minutes")
	direct(`UPDATE mandate.actions SET per_key_window_seconds = 90 WHERE tenant_id = $1 AND key = 'refunds.issue'`, t.Id)
	_, _, err = setup.Describe(t.System, s.W.Kernel)
	s.Require().ErrorContains(err, "action refunds.issue: its cap per key has a window of 90s, and a file writes a window in whole minutes, hours or days")
	define(120)
	s.Require().Contains(s.described(t), "    key_field: customer_id\n    per_key:\n      at_most: 2\n      window: 2m\n")

	odd := mandates.Input{AgentId: &t.AgentId, Actions: []string{"refunds.issue"}, MaxRisk: mandates.RiskLow, BudgetCount: 5, PolicyRef: "P-1", Days: 30,
		AtMost: []mandates.AtMost{{Count: 3, WindowSeconds: 3600}, {Count: 1, WindowSeconds: 61}}}
	_, err = s.W.Kernel.Mandates.Grant(t.Owner, odd)
	s.Require().ErrorContains(err, "the window is in whole minutes")
	odd.AtMost[1].WindowSeconds = 60
	granted, err := s.W.Kernel.Mandates.Grant(t.Owner, odd)
	s.Require().NoError(err)
	direct(`UPDATE mandate.mandates SET at_most = '[{"count":3,"windowSeconds":3600},{"count":1,"windowSeconds":61}]' WHERE id = $1`, granted.Id)
	file, unnamed, err := setup.Describe(t.System, s.W.Kernel)
	s.Require().NoError(err)
	s.Require().Empty(file.Mandates)
	s.Require().Len(unnamed, 1)
	s.Require().Contains(unnamed[0], "Bot may have refunds.issue carried out without a person, up to low risk, 5 a month, at most 1 in 61s and 3 in 1h, until ")
	written, err := file.Marshal()
	s.Require().NoError(err)
	// The file reads, and applying it revokes the mandate it cannot say.
	plan := s.plan(t, s.parse(string(written)), setup.Options{})
	s.Require().Empty(plan.Problems)
	s.Require().Len(plan.Changes, 1, plan.Text())
	s.Require().Equal(setup.Remove, plan.Changes[0].Op)
	s.Require().Equal(setup.KindMandate, plan.Changes[0].Kind)
}
