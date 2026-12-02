package pgmandate_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/internal/setup"
	"github.com/andreas-lindfalk/pgmandate/internal/testfix"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/agents"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

// SetupSuite tests a tenant's setup as a file (docs/design-apply-file.md):
// planned against the tenant, applied through the services as a person, and
// described back.
type SetupSuite struct {
	IntegrationSuite
}

func TestSetupSuite(t *testing.T) {
	suite.Run(t, new(SetupSuite))
}

// dbNow is the database's time, which a mandate's dates are worked out from.
func (s *SetupSuite) dbNow() time.Time {
	s.T().Helper()
	var now time.Time
	s.Require().NoError(s.W.Pg.Owner.QueryRow(context.Background(), `SELECT now()`).Scan(&now))
	return now
}

// until is a date some days from the database's today, as a file writes it.
func (s *SetupSuite) until(days int) string {
	return setup.DateOf(s.dbNow().AddDate(0, 0, days)).String()
}

func (s *SetupSuite) parse(text string) setup.File {
	s.T().Helper()
	file, err := setup.Parse([]byte(text))
	s.Require().NoError(err)
	return file
}

// plan builds the plan as anyone who may read the tenant, without a person.
func (s *SetupSuite) plan(t testfix.Tenant, file setup.File, opts setup.Options) setup.Plan {
	s.T().Helper()
	plan, err := setup.Build(t.System, s.W.Kernel, file, s.dbNow(), opts)
	s.Require().NoError(err)
	return plan
}

func (s *SetupSuite) apply(t testfix.Tenant, file setup.File, opts setup.Options) setup.Result {
	s.T().Helper()
	plan := s.plan(t, file, opts)
	s.Require().Empty(plan.Problems)
	result, err := setup.Apply(t.Owner, s.W.Kernel, plan, "owner@test.example")
	s.Require().NoError(err)
	return result
}

const checkerKey = "Pm8fzQ4TzE3X3a9xT1nV4Yd3JmY8l2Qp7Zr6Kc5Ws0E="

// refundsFile is a whole setup: an action checked on facts, one not
// connected yet, an agent, and two mandates.
func (s *SetupSuite) refundsFile() string {
	return `
version: 1
actions:
  - key: refunds.issue
    description: Refund an order
    risk: low
    without_a_person: true
    url: https://billing.example/hooks/pgmandate
    schema:
      type: object
      required: [order_id, amount_paid]
      properties:
        order_id: {type: string, maxLength: 40}
        amount_paid: {type: number, multipleOf: 0.50, maximum: 1e4}
    fields:
      - {path: order_id, label: Order, link: "https://shop.example/orders/{value}"}
    facts:
      schema: {type: object, properties: {amount_paid: {type: number}}}
      check_url: https://billing.example/check
      keys: ["` + checkerKey + `"]
      pairs: [{claim: amount_paid, fact: amount_paid}]
  - key: tickets.close
    risk: medium
    wait: 48h
agents:
  - name: billing-bot
    mode: live
    limits: {per_minute: 20, per_hour: 200}
mandates:
  - agent: billing-bot
    actions: [refunds.issue]
    budget: 200
    condition: facts.amount_paid <= 50
    policy: AI-POLICY-1 §4
    until: ` + s.until(90) + `
  - actions: [refunds.*]
    budget: 5
    policy: AI-POLICY-1 §5
    until: ` + s.until(30) + `
`
}

// A file applied to a tenant gives the setup it says, each change through
// the service a person uses; applied again there is nothing to change; and
// the tenant described back is a file whose plan is empty too.
func (s *SetupSuite) Test_AFileSetsUpATenantAndIsThenAtRest() {
	t := s.W.NewTenant(s.T(), "Acme")
	other := s.W.NewTenant(s.T(), "Other")
	file := s.parse(s.refundsFile())

	plan := s.plan(t, file, setup.Options{})
	s.Require().Empty(plan.Problems)
	s.Require().Len(plan.Changes, 5, plan.Text())
	text := plan.Text()
	s.Require().Contains(text, "  + refunds.issue\n      defined; low risk; a mandate may allow it without a person; delivered to billing.example, which must be told its audience; facts checked at billing.example, which must be told its audience")
	s.Require().Contains(text, "  + tickets.close\n      defined; medium risk; a person always decides it; not connected yet: only dry runs propose it")
	s.Require().Contains(text, "  + billing-bot\n      registered, live. It gets no token here: pgmandate agent token issues one")
	s.Require().Contains(text, "billing-bot may have refunds.issue carried out without a person, up to low risk, 200 a month, only when facts.amount_paid <= 50, until ")
	s.Require().Contains(text, "every agent may have refunds.* carried out without a person, up to low risk, 5 a month, until ")
	s.Require().Contains(text, "note: it covers every agent of the tenant, and they share its budget")
	s.Require().Contains(text, "not in the file, left as they are\n  agent   bot\n", "the tenant's own agent is left")
	// Nothing was changed by planning.
	defined, err := s.W.Kernel.Actions.List(t.Owner, false)
	s.Require().NoError(err)
	s.Require().Empty(defined)

	result, err := setup.Apply(t.Owner, s.W.Kernel, plan, "owner@test.example")
	s.Require().NoError(err)
	s.Require().Len(result.Done, 5)
	s.Require().Nil(result.Failed)
	notes := strings.Join(result.Notes, "\n")
	s.Require().Regexp(`refunds\.issue: tell the receiver at billing\.example its audience pgm:`+t.Id.String()+`:refunds\.issue:`, notes)
	s.Require().Regexp(`refunds\.issue: tell the checker at billing\.example its audience pgm:`, notes)
	s.Require().Regexp(`agent billing-bot is [0-9a-f-]{36}; issue its token: pgmandate agent token -as owner@test\.example -agent billing-bot`, notes, "a command that runs as it is printed")
	s.Require().Regexp(`to try it: pgmandate receiver -tenant `+t.Id.String()+` -audience pgm:`+t.Id.String()+`:refunds\.issue:`, notes)
	s.Require().Regexp(`to try it: pgmandate checker -tenant `+t.Id.String()+` -audience pgm:\S+ -facts facts\.json`, notes)

	// The setup the file says.
	refund, err := s.W.Kernel.Actions.Get(t.Owner, "refunds.issue")
	s.Require().NoError(err)
	s.Require().Equal(actions.ConnectorWebhook, refund.ConnectorKind)
	s.Require().True(refund.MayExecute)
	s.Require().Equal(actions.DefaultWaitLimit, refund.WaitLimit)
	s.Require().Len(refund.Fields, 1)
	s.Require().Len(refund.FactKeys, 1)
	s.Require().Equal([]mandates.Pair{{Claim: "amount_paid", Fact: "amount_paid"}}, refund.FactPairs)
	closing, err := s.W.Kernel.Actions.Get(t.Owner, "tickets.close")
	s.Require().NoError(err)
	s.Require().Equal(48*time.Hour, closing.WaitLimit)
	s.Require().Equal(actions.ConnectorNone, closing.ConnectorKind)
	all, err := s.W.Kernel.Agents.List(t.Owner)
	s.Require().NoError(err)
	var bot agents.Agent
	for _, a := range all {
		if a.Name == "billing-bot" {
			bot = a
		}
	}
	s.Require().Equal(agents.ModeLive, bot.Mode)
	s.Require().Equal(20, bot.MaxPerMinute)
	s.Require().Equal(200, bot.MaxPerHour)
	tokens, err := s.W.Kernel.Agents.ListTokens(t.Owner, bot.Id)
	s.Require().NoError(err)
	s.Require().Empty(tokens, "apply hands out no token")
	held, err := s.W.Kernel.Mandates.List(t.Owner, false)
	s.Require().NoError(err)
	s.Require().Len(held, 2)
	for _, m := range held {
		if m.AgentId != nil {
			s.Require().Equal(bot.Id, *m.AgentId)
			s.Require().Equal("facts.amount_paid <= 50", m.Condition)
			s.Require().Equal(s.until(90), setup.DateOf(m.ValidUntil).String(), "it holds until the date the file says")
			s.Require().Equal(t.OwnerId, *m.GrantedBy, "granted by the person who applied")
			s.Require().Contains(s.eventTypes(t.Owner, m.Id), "mandate.granted", "with the event a grant by hand writes")
		}
	}

	// At rest: applying again changes nothing, and the tenant described
	// back plans as nothing to change either.
	again := s.plan(t, file, setup.Options{})
	s.Require().Empty(again.Changes, again.Text())
	s.Require().Empty(again.Problems)
	described, unnamed, err := setup.Describe(t.System, s.W.Kernel)
	s.Require().NoError(err)
	s.Require().Empty(unnamed)
	written, err := described.Marshal()
	s.Require().NoError(err)
	s.Require().Contains(string(written), "version: 1\n")
	s.Require().Contains(string(written), "until: "+s.until(90)+"\n", "a date as a person writes it")
	s.Require().NotContains(string(written), "wait: 168h", "what Define fills in by itself is left out")
	s.Require().Contains(string(written), "wait: 48h")
	back := s.plan(t, s.parse(string(written)), setup.Options{Prune: true})
	s.Require().Empty(back.Changes, "the file a tenant is described as changes nothing in it, even pruned: %s\n%s", back.Text(), written)
	s.Require().Empty(back.Problems)
	s.Require().Empty(back.Left)

	// Another tenant has none of it.
	theirs, err := s.W.Kernel.Actions.List(other.Owner, false)
	s.Require().NoError(err)
	s.Require().Empty(theirs)
}

// Each kind of change plans as one line that says what it means, and
// applies as the call a person would make. A mandate is exact: one changed
// is replaced in one step, and one the file does not have is revoked.
func (s *SetupSuite) Test_AChangedFilePlansAndAppliesEachChange() {
	t := s.W.NewTenant(s.T(), "Acme")
	s.apply(t, s.parse(s.refundsFile()), setup.Options{})
	before, err := s.W.Kernel.Mandates.List(t.Owner, false)
	s.Require().NoError(err)
	refund, err := s.W.Kernel.Actions.Get(t.Owner, "refunds.issue")
	s.Require().NoError(err)

	changed := s.refundsFile()
	for old, new := range map[string]string{
		"url: https://billing.example/hooks/pgmandate": "url: https://ledger.example/hooks/pgmandate",
		"risk: medium\n    wait: 48h":                  "risk: low\n    wait: 48h\n    without_a_person: true",
		"mode: live":                                   "mode: dry_run",
		"per_minute: 20":                               "per_minute: 30",
		"budget: 200":                                  "budget: 300",
	} {
		s.Require().Contains(changed, old)
		changed = strings.Replace(changed, old, new, 1)
	}
	// The mandate for every agent is left out of the file.
	changed = changed[:strings.Index(changed, "  - actions: [refunds.*]")]

	plan := s.plan(t, s.parse(changed), setup.Options{})
	s.Require().Empty(plan.Problems)
	text := plan.Text()
	s.Require().Len(plan.Changes, 5, text)
	s.Require().Contains(text, "  ~ refunds.issue\n      delivered to https://billing.example/hooks/pgmandate → https://ledger.example/hooks/pgmandate: a new audience, which the receiver there must be told; the old receiver accepts nothing more\n")
	s.Require().Contains(text, "  ~ tickets.close\n      risk medium → low\n      a mandate may allow it without a person from now on\n")
	s.Require().Contains(text, "  ~ AI-POLICY-1 §4\n      budget 200 → 300 a month\n      A mandate is never edited: this one is revoked and a new one granted in its place; between the two, what it covers waits for a person\n      The new one's budget counts from zero this month\n      note: the agent is in dry run: nothing it proposes is carried out until it is live\n      The old one has allowed 0 of 200 this month\n")
	s.Require().Contains(text, "  - AI-POLICY-1 §5\n      in force, not in the file: revoked. Every agent may have refunds.* carried out")
	s.Require().Contains(text, "      It has allowed 0 of 5 this month\n")
	// The limit is raised, so it goes with the agent's other changes; the
	// agent leaves live mode first, before any action changes.
	s.Require().Contains(text, "  ~ billing-bot\n      live → dry run: nothing it proposes is carried out\n      proposals: 20 a minute and 200 an hour → 30 and 200\n")

	result, err := setup.Apply(t.Owner, s.W.Kernel, plan, "owner@test.example")
	s.Require().NoError(err)
	s.Require().Len(result.Done, 5)
	// The order: the revoke first; the changed mandate is done last, when
	// its new one is granted, its old one having been revoked first too.
	s.Require().Equal(setup.Remove, result.Done[0].Op)
	s.Require().Equal(setup.KindMandate, result.Done[0].Kind)
	s.Require().Equal(setup.KindMandate, result.Done[4].Kind)
	s.Require().Equal(setup.Alter, result.Done[4].Op)
	s.Require().Regexp(`refunds\.issue: tell the receiver at ledger\.example its audience pgm:`, strings.Join(result.Notes, "\n"))

	moved, err := s.W.Kernel.Actions.Get(t.Owner, "refunds.issue")
	s.Require().NoError(err)
	s.Require().Equal([]string{"action.defined", "action.changed"}, s.eventTypes(t.Owner, moved.Id), "the change is in the log as one made by hand is")
	s.Require().NotEqual(refund.ConnectorAudience, moved.ConnectorAudience, "a new address draws a new audience")
	s.Require().Equal(refund.CheckAudience, moved.CheckAudience, "the checker did not move")
	after, err := s.W.Kernel.Mandates.List(t.Owner, false)
	s.Require().NoError(err)
	s.Require().Len(after, 1)
	s.Require().EqualValues(300, after[0].BudgetCount)
	for _, m := range before {
		s.Require().NotEqual(m.Id, after[0].Id, "a changed mandate is a new one")
		was, err := s.W.Kernel.Mandates.Get(t.Owner, m.Id)
		s.Require().NoError(err)
		s.Require().NotNil(was.RevokedAt)
		s.Require().Contains(s.eventTypes(t.Owner, m.Id), "mandate.revoked")
	}
	s.Require().Empty(s.plan(t, s.parse(changed), setup.Options{}).Changes)
}

// What the file does not have is left, and said; with prune the actions
// are removed and the agents revoked. A mandate that names an agent the
// file does not register stops a prune.
func (s *SetupSuite) Test_WhatTheFileDoesNotHaveIsLeftUnlessPruned() {
	t := s.W.NewTenant(s.T(), "Acme")
	s.apply(t, s.parse(s.refundsFile()), setup.Options{})
	less := s.parse(`
version: 1
actions:
  - key: tickets.close
    risk: medium
    wait: 48h
mandates:
  - agent: bot
    actions: [tickets.*]
    max_risk: medium
    budget: 5
    policy: P-9
    until: ` + s.until(10) + `
`)
	plan := s.plan(t, less, setup.Options{})
	s.Require().Empty(plan.Problems)
	s.Require().Equal([]string{"action  refunds.issue", "agent   billing-bot", "agent   bot"}, plan.Left)
	s.Require().Contains(plan.Text(), "note: tickets.close is not connected yet: the mandate judges its dry runs now, and allows it once it is connected", "what the grant would note is said in the plan")

	pruned := s.plan(t, less, setup.Options{Prune: true})
	s.Require().Len(pruned.Problems, 1)
	s.Require().Contains(pruned.Problems[0], "agent bot: a mandate in the file names it, and -prune would revoke it")
	_, err := setup.Apply(t.Owner, s.W.Kernel, pruned, "owner@test.example")
	s.Require().ErrorIs(err, setup.ErrProblems)

	withBot := less
	withBot.Agents = []setup.Agent{{Name: "bot", Mode: agents.ModeLive}}
	result := s.apply(t, withBot, setup.Options{Prune: true})
	s.Require().NotEmpty(result.Done)
	gone, err := s.W.Kernel.Actions.Get(t.Owner, "refunds.issue")
	s.Require().NoError(err)
	s.Require().NotNil(gone.RemovedAt, "removed")
	all, err := s.W.Kernel.Agents.List(t.Owner)
	s.Require().NoError(err)
	for _, a := range all {
		s.Require().Equal(a.Name != "bot", a.RevokedAt != nil, a.Name)
	}
	rest := s.plan(t, withBot, setup.Options{Prune: true})
	s.Require().Empty(rest.Changes, rest.Text())
	s.Require().Empty(rest.Left)
}

// What cannot be applied as written is said in the plan, and nothing is
// applied: a mandate that would allow nothing, a condition the actions'
// schemas do not fit, an agent nobody registers, a date that has passed,
// two agents of one name.
func (s *SetupSuite) Test_APlanSaysWhatCannotBeApplied() {
	t := s.W.NewTenant(s.T(), "Acme")
	_, err := s.W.Kernel.Agents.Create(t.Owner, "twin", "", agents.ModeDryRun)
	s.Require().NoError(err)
	_, err = s.W.Kernel.Agents.Create(t.Owner, "twin", "", agents.ModeDryRun)
	s.Require().NoError(err)
	_, err = s.W.Kernel.Agents.Create(t.Owner, "sales-bot", "sales", agents.ModeDryRun)
	s.Require().NoError(err)

	problems := func(body string) []string {
		return s.plan(t, s.parse("version: 1\n"+body), setup.Options{}).Problems
	}
	one := func(body, want string) {
		s.T().Helper()
		got := problems(body)
		s.Require().Len(got, 1, "%s: %v", body, got)
		s.Require().Contains(got[0], want)
	}
	action := `
actions:
  - key: refunds.issue
    risk: low
    without_a_person: true
    url: https://billing.example/hook
    schema: {type: object, properties: {amount: {type: number}}}
`
	mandate := func(rest string) string {
		return action + "mandates:\n  - " + strings.ReplaceAll(strings.TrimSpace(rest), "\n", "\n    ") + "\n"
	}
	s.Require().Empty(problems(mandate("actions: [refunds.issue]\nbudget: 5\npolicy: P\nuntil: "+s.until(30)+"\ncondition: payload.amount <= 5")), "checked against the schema of an action the same file defines")
	one(mandate("actions: [refunds.issue]\nbudget: 5\npolicy: P\nuntil: "+s.until(30)+"\ncondition: payload.amout <= 5"), "mandate P: the condition names payload.amout, which no action")
	one(mandate("actions: [refunds.issue]\nbudget: 5\npolicy: P\nuntil: "+s.until(30)+"\ncondition: facts.paid <= 5"), "mandate P: the condition names facts.paid, but no action the mandate covers declares facts")
	// A mandate that would allow nothing as written is a problem, as at the
	// grant, unless the file says anyway; then the problem is still said.
	manual := "actions:\n  - {key: tickets.reply, risk: medium, without_a_person: true, url: 'https://x.example/', schema: {type: object}}\nmandates:\n  - actions: [tickets.reply]\n    budget: 5\n    policy: P\n    until: " + s.until(30) + "\n"
	one(manual, "mandate P: it can allow none of the actions it covers: tickets.reply (medium risk, above the mandate's low) (anyway: true grants it as written)")
	anyway := s.plan(t, s.parse("version: 1\n"+manual+"    anyway: true\n"), setup.Options{})
	s.Require().Empty(anyway.Problems)
	s.Require().Contains(anyway.Text(), "note: it can allow none of the actions it covers: tickets.reply (medium risk, above the mandate's low)")
	one(mandate("actions: [orders.*]\nbudget: 5\npolicy: P\nuntil: "+s.until(30)), "mandate P: orders.* names no action of this tenant")
	one(mandate("actions: [refunds.issue]\nbudget: 0\npolicy: P\nuntil: "+s.until(30)), "mandate P: the budget is 1 to 1,000,000,000 executions a month")
	one(mandate("actions: [refunds.issue]\nbudget: 5\npolicy: P\nuntil: "+s.until(0)), "is today or has passed")
	one(mandate("actions: [refunds.issue]\nbudget: 5\npolicy: P\nuntil: "+s.until(400)), "is more than 366 days off")
	one(mandate("agent: nobody\nactions: [refunds.issue]\nbudget: 5\npolicy: P\nuntil: "+s.until(30)), "it names the agent nobody, which the file does not register and the tenant does not have")
	one(mandate("agent: twin\nactions: [refunds.issue]\nbudget: 5\npolicy: P\nuntil: "+s.until(30)), "the tenant has 2 agents named twin that are not revoked")
	one("agents:\n  - {name: twin, mode: live}\n", "agent twin: the tenant has 2 agents of that name")
	one("agents:\n  - {name: sales-bot, mode: dry_run, department: support}\n", `its department is "sales" and the file says "support"`)
	one("actions:\n  - {key: Refunds, risk: low}\n", "action Refunds: the key is dotted lower case")
	one("actions:\n  - {key: a.b, risk: low, url: 'https://x.example/', without_a_person: true}\n", "action a.b: a webhook action needs a payload schema")
	one("actions:\n  - {key: a.b, risk: high, url: 'https://x.example/', schema: {type: object}, without_a_person: true}\n", "a high risk action is always decided by a person")

	// A plan with a problem applies nothing at all.
	plan := s.plan(t, s.parse("version: 1\n"+mandate("actions: [orders.*]\nbudget: 5\npolicy: P\nuntil: "+s.until(30))), setup.Options{})
	s.Require().NotEmpty(plan.Changes)
	_, err = setup.Apply(t.Owner, s.W.Kernel, plan, "owner@test.example")
	s.Require().ErrorIs(err, setup.ErrProblems)
	defined, err := s.W.Kernel.Actions.List(t.Owner, false)
	s.Require().NoError(err)
	s.Require().Empty(defined)
}

// Only an owner applies; and when a change fails half way, what ran is
// the revokes and the changes before it, never a grant the file does not
// have, and a second apply completes it.
func (s *SetupSuite) Test_OnlyAnOwnerAppliesAndAStopHalfWayLeavesLessRunning() {
	t := s.W.NewTenant(s.T(), "Acme")
	file := s.parse(s.refundsFile())
	plan := s.plan(t, file, setup.Options{})
	result, err := setup.Apply(t.Reviewer, s.W.Kernel, plan, "reviewer@test.example")
	s.Require().Equal(fault.PermissionDenied, fault.CodeOf(err), "%v", err)
	s.Require().Empty(result.Done, "a reviewer changes nothing")
	defined, err := s.W.Kernel.Actions.List(t.Owner, false)
	s.Require().NoError(err)
	s.Require().Empty(defined)

	s.apply(t, file, setup.Options{})
	// A file that revokes one mandate, changes an action and grants a new
	// mandate for billing-bot; before it is applied, billing-bot is revoked.
	next := strings.Replace(s.refundsFile(), "risk: medium", "risk: low", 1)
	next = strings.Replace(next, "budget: 200", "budget: 300", 1)
	next = next[:strings.Index(next, "  - actions: [refunds.*]")] + `  - agent: billing-bot
    actions: [tickets.close]
    max_risk: low
    budget: 9
    policy: AI-POLICY-1 §6
    until: ` + s.until(20) + `
    anyway: true
`
	plan = s.plan(t, s.parse(next), setup.Options{})
	s.Require().Empty(plan.Problems)
	s.Require().Len(plan.Changes, 4, plan.Text())
	all, err := s.W.Kernel.Agents.List(t.Owner)
	s.Require().NoError(err)
	for _, a := range all {
		if a.Name == "billing-bot" {
			s.Require().NoError(s.W.Kernel.Agents.Revoke(t.Owner, a.Id))
		}
	}
	result, err = setup.Apply(t.Owner, s.W.Kernel, plan, "owner@test.example")
	s.Require().Error(err)
	s.Require().NotNil(result.Failed)
	s.Require().Equal(setup.KindMandate, result.Failed.Kind)
	s.Require().Len(result.Done, 2, "the revoke and the action's change ran")
	// Every mandate that goes or changes was revoked before the action
	// changed, and none was granted: the changed mandate's old terms never
	// met the action as the file leaves it.
	closing, err := s.W.Kernel.Actions.Get(t.Owner, "tickets.close")
	s.Require().NoError(err)
	s.Require().Equal(mandates.RiskLow, closing.Risk, "the action is as the file says")
	held, err := s.W.Kernel.Mandates.List(t.Owner, false)
	s.Require().NoError(err)
	s.Require().Empty(held, "no mandate is in force that the file and the tenant before it do not both have")

	// The plan built again shows what is left: the agent, registered anew
	// since the file has it, and the two mandates. Applied, it completes.
	left := s.plan(t, s.parse(next), setup.Options{})
	s.Require().Len(left.Changes, 3, left.Text())
	done := s.apply(t, s.parse(next), setup.Options{})
	s.Require().Len(done.Done, 3)
	s.Require().Empty(s.plan(t, s.parse(next), setup.Options{}).Changes)
}

// What registering or limiting an agent would refuse is said in the plan,
// not half way through an apply; and whether an agent only proposes is
// about its dry run, so a live agent that kept the setting plans as
// nothing to change.
func (s *SetupSuite) Test_AnAgentIsCheckedInThePlan() {
	t := s.W.NewTenant(s.T(), "Acme")
	for body, want := range map[string]string{
		"agents:\n  - {name: new-bot, mode: live, limits: {per_minute: 30}}\n":                     "agent new-bot: the limit per hour is at least the limit per minute",
		"agents:\n  - {name: bot, mode: live, limits: {per_minute: 30}}\n":                         "agent bot: the limit per hour is at least the limit per minute",
		"agents:\n  - {name: new-bot, mode: live, limits: {per_minute: 0, per_hour: 5}}\n":         "agent new-bot: the limit per minute is 1 to 10000",
		"agents:\n  - {name: " + strings.Repeat("n", 81) + ", mode: live}\n":                       "the name must be 1 to 80 characters",
		"agents:\n  - {name: new-bot, mode: live, department: " + strings.Repeat("d", 101) + "}\n": "agent new-bot: the department can be at most 100 characters",
	} {
		plan := s.plan(t, s.parse("version: 1\n"+body), setup.Options{})
		s.Require().Len(plan.Problems, 1, body)
		s.Require().Contains(plan.Problems[0], want)
		s.Require().Empty(plan.Changes, "what cannot be done is not planned: %s", body)
	}

	only := true
	created, err := s.W.Kernel.Agents.CreateWith(t.Owner, agents.NewAgent{Name: "eval-bot", Mode: agents.ModeDryRun, OnlyProposes: true})
	s.Require().NoError(err)
	_, err = s.W.Kernel.Agents.SetModeWith(t.Owner, created.Id, agents.ModeLive, nil)
	s.Require().NoError(err)
	described, _, err := setup.Describe(t.System, s.W.Kernel)
	s.Require().NoError(err)
	written, err := described.Marshal()
	s.Require().NoError(err)
	at := s.plan(t, s.parse(string(written)), setup.Options{Prune: true})
	s.Require().Empty(at.Changes, at.Text())
	// Back in a dry run, the file's word on it is taken.
	back := s.apply(t, s.parse("version: 1\nagents:\n  - {name: eval-bot, mode: dry_run}\n"), setup.Options{})
	s.Require().Len(back.Done, 1)
	after, err := s.W.Kernel.Agents.Get(t.Owner, created.Id)
	s.Require().NoError(err)
	s.Require().Equal(agents.ModeDryRun, after.Mode)
	s.Require().False(after.OnlyProposes, "the file says it acts itself, and was %v before", only)
}

// What restricts goes first and what loosens last, so an agent is never
// live under a limit above the file's: a lowered limit is set before the
// agent becomes live, and stands even when a later change fails.
func (s *SetupSuite) Test_ALoweredLimitIsSetBeforeAnAgentGoesLive() {
	t := s.W.NewTenant(s.T(), "Acme")
	created, err := s.W.Kernel.Agents.CreateWith(t.Owner, agents.NewAgent{Name: "eval-bot", Mode: agents.ModeDryRun, OnlyProposes: true})
	s.Require().NoError(err)
	_, err = s.W.Kernel.Agents.SetLimits(t.Owner, created.Id, 1000, 2000)
	s.Require().NoError(err)
	file := s.parse(`
version: 1
agents:
  - name: eval-bot
    mode: live
    limits: {per_minute: 5, per_hour: 5000}
`)
	plan := s.plan(t, file, setup.Options{})
	s.Require().Empty(plan.Problems)
	s.Require().Len(plan.Changes, 1)
	s.Require().Contains(plan.Text(), "dry run → live: what it proposes is carried out once a person or a mandate allows it\n      proposals: 1000 a minute and 2000 an hour → 5 and 5000\n")
	result, err := setup.Apply(t.Owner, s.W.Kernel, plan, "owner@test.example")
	s.Require().NoError(err)
	s.Require().Len(result.Done, 1)
	after, err := s.W.Kernel.Agents.Get(t.Owner, created.Id)
	s.Require().NoError(err)
	s.Require().Equal(agents.ModeLive, after.Mode)
	s.Require().Equal(5, after.MaxPerMinute)
	s.Require().Equal(5000, after.MaxPerHour)
	// The order it was done in, from the log: the lowered limit, then live,
	// then the raised one.
	s.Require().Equal([]string{"agent.limits_set", "agent.mode_changed", "agent.limits_set"}, lastOf(s.eventTypes(t.Owner, created.Id), 3))

	// Back to a dry run that acts itself: the plan says both.
	back := s.plan(t, s.parse("version: 1\nagents:\n  - {name: eval-bot, mode: dry_run}\n"), setup.Options{})
	s.Require().Contains(back.Text(), "live → dry run: nothing it proposes is carried out\n      in its dry run it acts itself\n")
}

// lastOf is the last n of a list.
func lastOf(list []string, n int) []string {
	if len(list) <= n {
		return list
	}
	return list[len(list)-n:]
}

// A mandate that stays as it is still hears what a grant would say of it
// once the file is applied: an action the same file changes may leave it
// allowing nothing. And what the plan says of facts taken away is true.
func (s *SetupSuite) Test_AKeptMandateHearsWhatTheFileDoesToIt() {
	t := s.W.NewTenant(s.T(), "Acme")
	s.apply(t, s.parse(s.refundsFile()), setup.Options{})
	without := s.refundsFile()
	from, to := strings.Index(without, "    facts:\n"), strings.Index(without, "  - key: tickets.close")
	without = without[:from] + without[to:]

	plan := s.plan(t, s.parse(without), setup.Options{})
	s.Require().Empty(plan.Problems)
	s.Require().Len(plan.Changes, 1, plan.Text())
	text := plan.Text()
	s.Require().Contains(text, "it is no longer decided on facts: conditions that read facts no longer hold for it")
	s.Require().Contains(text, "the checker at https://billing.example/check is removed: nothing confirms its facts any more")
	s.Require().Contains(text, "the checker's keys are removed: no facts are accepted for it")
	s.Require().NotContains(text, "a new audience, which the checker there must be told")
	s.Require().Len(plan.Notes, 1, text)
	s.Require().Contains(plan.Notes[0], "mandate AI-POLICY-1 §4 stays in force, and a grant of it would be refused as things will be: the condition names facts.amount_paid")
	s.Require().Contains(text, "to know\n  mandate AI-POLICY-1 §4 stays in force")
}

// A tenant set up by hand in every way a file can say reads back as a file
// that changes nothing in it: facts settings that are not the defaults,
// departments, a builtin connector, and a condition with quotes and "!".
func (s *SetupSuite) Test_ARichTenantIsDescribedAsItIs() {
	t := s.W.NewTenant(s.T(), "Acme")
	_, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{
		Key: "refunds.issue", Description: "Refund: an order's \"paid\" amount", Risk: mandates.RiskMedium, MayExecute: true, Department: "billing",
		Connector: actions.ConnectorWebhook, Url: "https://billing.example/hooks?x=1&y=2", WaitLimit: 36 * time.Hour, DeliverWithin: 10 * time.Minute,
		Schema:      []byte(`{"type":"object","properties":{"order_id":{"type":"string","pattern":"^ORD-[0-9]+$"},"amount":{"type":"number","multipleOf":0.50},"note":{"type":"string"}}}`),
		Fields:      []actions.Field{{Path: "order_id", Label: "Order: id", Link: "https://shop.example/orders/{value}"}, {Path: "amount", Label: "Amount, as claimed"}},
		FactsSchema: []byte(`{"type":"object","properties":{"amount_paid":{"type":"number"},"order_id":{"type":"string"}}}`),
		CheckUrl:    "https://billing.example/check", FactKeys: []string{checkerKey},
		FactPairs:     []mandates.Pair{{Claim: "amount", Fact: "amount_paid"}},
		FactsValidFor: 30 * time.Minute, CheckWithin: 45 * time.Second, FactsOnly: true, ClaimFields: []string{"note"}, FactsFromRecord: true,
	})
	s.Require().NoError(err)
	_, err = s.W.Kernel.Actions.Define(t.Owner, actions.Input{Key: "test.low", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorBuiltin})
	s.Require().NoError(err)
	_, err = s.W.Kernel.Actions.Define(t.Owner, actions.Input{Key: "tickets.note", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorNone,
		Schema: []byte(`{"type":"object","properties":{"kind":{"type":"string"},"text":{"type":"string"}}}`)})
	s.Require().NoError(err)
	sales, err := s.W.Kernel.Agents.CreateWith(t.Owner, agents.NewAgent{Name: "sales: bot #1", Department: "sales & support", Mode: agents.ModeDryRun, OnlyProposes: true})
	s.Require().NoError(err)
	for _, in := range []mandates.Input{
		{AgentId: &sales.Id, Actions: []string{"tickets.note"}, MaxRisk: mandates.RiskLow, BudgetCount: 7, PolicyRef: `P: "notes" #1`, Days: 20, Department: "sales",
			Condition: `!(payload.kind in ["a", "b: c"]) && payload.text != "x # y"`},
		{Actions: []string{"refunds.*", "test.low"}, MaxRisk: mandates.RiskMedium, BudgetCount: 3, PolicyRef: "P-2", Days: 366, Condition: `facts.amount_paid <= 50 || action == "test.low"`},
	} {
		_, _, err := s.W.Kernel.GrantChecked(t.Owner, in, true)
		s.Require().NoError(err)
	}

	described, unnamed, err := setup.Describe(t.System, s.W.Kernel)
	s.Require().NoError(err)
	s.Require().Empty(unnamed)
	written, err := described.Marshal()
	s.Require().NoError(err)
	file, err := setup.Parse(written)
	s.Require().NoError(err, string(written))
	plan := s.plan(t, file, setup.Options{Prune: true})
	s.Require().Empty(plan.Problems, string(written))
	s.Require().Empty(plan.Changes, "%s\n%s", plan.Text(), written)
	s.Require().Empty(plan.Left)
	for _, want := range []string{"valid_for: 30m", "check_within: 45s", "only: true", "from_record: true", "claim_fields:", "connector: builtin", "department: billing", "only_proposes: true"} {
		s.Require().Contains(string(written), want)
	}
}

// Two mandates with the very same terms may be in force, granted by hand. A
// file cannot say both, so the tenant is described with one, the other is
// named apart, and applying the file revokes it. And an agent of the file
// whose name a revoked agent had is said to be a new one.
func (s *SetupSuite) Test_TwoMandatesAlikeAndARevokedAgentsName() {
	t := s.W.NewTenant(s.T(), "Acme")
	_, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{Key: "tickets.note", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorNone})
	s.Require().NoError(err)
	twice := mandates.Input{AgentId: &t.AgentId, Actions: []string{"tickets.note"}, MaxRisk: mandates.RiskLow, BudgetCount: 5, PolicyRef: "P-1", Days: 30}
	for range 2 {
		_, err := s.W.Kernel.Mandates.Grant(t.Owner, twice)
		s.Require().NoError(err)
	}
	described, unnamed, err := setup.Describe(t.System, s.W.Kernel)
	s.Require().NoError(err)
	s.Require().Len(described.Mandates, 1)
	s.Require().Len(unnamed, 1)
	s.Require().Contains(unnamed[0], "Bot may have tickets.note carried out without a person, up to low risk, 5 a month")
	written, err := described.Marshal()
	s.Require().NoError(err)
	file, err := setup.Parse(written)
	s.Require().NoError(err, "the file a tenant is described as is one the plan reads: %s", written)
	plan := s.plan(t, file, setup.Options{})
	s.Require().Len(plan.Changes, 1, plan.Text())
	s.Require().Equal(setup.Remove, plan.Changes[0].Op)
	s.apply(t, file, setup.Options{})
	held, err := s.W.Kernel.Mandates.List(t.Owner, false)
	s.Require().NoError(err)
	s.Require().Len(held, 1, "one of the two is kept")

	gone, err := s.W.Kernel.Agents.Create(t.Owner, "old-bot", "", agents.ModeDryRun)
	s.Require().NoError(err)
	s.Require().NoError(s.W.Kernel.Agents.Revoke(t.Owner, gone.Id))
	again := s.plan(t, s.parse("version: 1\nagents:\n  - {name: old-bot, mode: dry_run}\nmandates:\n"+string(written[strings.Index(string(written), "mandates:")+len("mandates:\n"):])), setup.Options{})
	s.Require().Empty(again.Problems)
	s.Require().Contains(again.Text(), "  + old-bot\n      registered, in dry run. It gets no token here: pgmandate agent token issues one\n      An agent of that name was revoked before: this is a new one, with a new id and none of its mandates\n")
}

// One apply of a tenant at a time: a second is refused while the first
// holds it, so two cannot each grant the same mandate. Another tenant is
// not held.
func (s *SetupSuite) Test_OneApplyOfATenantAtATime() {
	ctx := context.Background()
	t := s.W.NewTenant(s.T(), "Acme")
	other := s.W.NewTenant(s.T(), "Other")
	// held is how many sessions hold the tenant's lock, as the database
	// itself lists them.
	held := func() int {
		var n int
		s.Require().NoError(s.W.Pg.Owner.QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND granted
			AND ((classid::bigint << 32) | objid::bigint) = hashtextextended('pgmandate.apply:' || $1::text, 0)`, t.Id).Scan(&n))
		return n
	}
	release, err := setup.Lock(ctx, s.W.Kernel, t.Id)
	s.Require().NoError(err)
	s.Require().Equal(1, held())
	_, err = setup.Lock(ctx, s.W.Kernel, t.Id)
	s.Require().ErrorIs(err, setup.ErrBusy)
	elsewhere, err := setup.Lock(ctx, s.W.Kernel, other.Id)
	s.Require().NoError(err, "another tenant is not held")
	elsewhere(ctx)
	release(ctx)
	s.Require().Zero(held())
	again, err := setup.Lock(ctx, s.W.Kernel, t.Id)
	s.Require().NoError(err, "given back")

	// When giving it back fails, as with a context that has ended, the
	// connection is closed and not handed back holding the lock: no session
	// holds it, and the next apply is not refused.
	ended, cancel := context.WithCancel(ctx)
	cancel()
	again(ended)
	s.Require().Eventually(func() bool { return held() == 0 }, 5*time.Second, 50*time.Millisecond, "a session still holds the tenant's lock")
	for range 20 {
		// Whichever connection the pool hands out.
		next, err := setup.Lock(ctx, s.W.Kernel, t.Id)
		s.Require().NoError(err)
		next(ctx)
	}
}
