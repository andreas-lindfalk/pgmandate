package pgmandate_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate"
	"github.com/andreas-lindfalk/pgmandate/internal/testfix"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// Conditions over facts, step 2 of docs/design-facts.md, through the
// kernel and straight at the database: a mandate decides on what the system
// holds, an action may be held to facts only, and a live allowance may
// require facts from the system of record.
type FactsConditionsSuite struct {
	IntegrationSuite
}

func TestFactsConditionsSuite(t *testing.T) {
	suite.Run(t, new(FactsConditionsSuite))
}

// orders defines test.low, whose code the fixture registers, as an action
// that carries only an order id, with a checker.
func (s *FactsConditionsSuite) orders(t testfix.Tenant, c *testfix.Checker, mutate func(*actions.Input)) {
	s.T().Helper()
	in := actions.Input{
		Key: "test.low", Description: "refund", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorBuiltin,
		Schema:      json.RawMessage(`{"type":"object","required":["order"],"properties":{"order":{"type":"string"},"category":{"type":"string"}}}`),
		FactsSchema: json.RawMessage(`{"type":"object","properties":{"amount_paid":{"type":"number"},"order_age_days":{"type":"integer"}}}`),
		CheckUrl:    c.Server.URL, FactKeys: []string{c.Public},
	}
	if mutate != nil {
		mutate(&in)
	}
	defined, err := s.W.Kernel.Actions.Define(t.Owner, in)
	s.Require().NoError(err)
	c.Trust(s.T(), defined.CheckAudience, t.Id)
}

func (s *FactsConditionsSuite) grant(t testfix.Tenant, agentId uuid.UUID, condition string) mandates.Mandate {
	s.T().Helper()
	m, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &agentId, Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 100, PolicyRef: "P", Days: 30, Condition: condition})
	s.Require().NoError(err)
	return m
}

// proposeChecked proposes, checks and executes, and returns the proposal
// and why it waits.
func (s *FactsConditionsSuite) proposeChecked(t testfix.Tenant, agent context.Context, payload string) (proposals.Proposal, string) {
	s.T().Helper()
	p, _, err := s.W.Kernel.Proposals.Propose(agent, proposals.Input{Action: "test.low", Title: "Refund", Payload: json.RawMessage(payload), IdempotencyKey: uuid.NewString(), Rationale: "Lost."})
	s.Require().NoError(err)
	_, made, err := s.W.Kernel.CheckFacts(context.Background(), t.Id, p.Id)
	s.Require().NoError(err)
	s.Require().True(made)
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, p.Id))
	after, err := s.W.Kernel.Proposals.Get(t.Owner, p.Id)
	s.Require().NoError(err)
	reason, _, err := s.W.Kernel.Proposals.SkipReason(t.Owner, p.Id)
	s.Require().NoError(err)
	return after, reason
}

// A payload of ids only, and a mandate that decides on the facts.
func (s *FactsConditionsSuite) Test_AMandateDecidesOnFactsWhenThePayloadCarriesOnlyIds() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.orders(t, checker, nil)
	s.grant(t, t.AgentId, `facts.amount_paid <= 50 && facts.order_age_days <= 30`)

	checker.Facts(map[string]any{"amount_paid": 40, "order_age_days": 12})
	executed, reason := s.proposeChecked(t, t.Agent, `{"order":"o-1"}`)
	s.Require().Empty(reason)
	s.Require().Equal(proposals.StatusExecuted, executed.Status)

	checker.Facts(map[string]any{"amount_paid": 4000, "order_age_days": 12})
	left, reason := s.proposeChecked(t, t.Agent, `{"order":"o-2"}`)
	s.Require().Equal(mandates.SkipConditionUnmet, reason)
	// The agent is told which term, never what the system holds; a person
	// sees the value.
	toAgent, err := s.W.Kernel.Unmet(t.Agent, left)
	s.Require().NoError(err)
	s.Require().Len(toAgent, 1)
	s.Require().Contains(toAgent[0], "facts.amount_paid <= 50 (a fact the system holds does not meet it)")
	s.Require().NotContains(strings.Join(toAgent, " "), "4000")
	toPerson, err := s.W.Kernel.UnmetOf(t.Reviewer, left, true)
	s.Require().NoError(err)
	s.Require().Contains(toPerson[0], "facts.amount_paid is 4000")

	// Facts that leave the term out, or none at all, never allow.
	checker.Facts(map[string]any{"order_age_days": 12})
	_, reason = s.proposeChecked(t, t.Agent, `{"order":"o-3"}`)
	s.Require().Equal(mandates.SkipConditionUnmet, reason)
}

// An action held to facts only, after a mandate that reads a claim was
// granted: the mandate is passed over, and a mandate that reads facts only
// still allows.
func (s *FactsConditionsSuite) Test_FactsOnlySetAfterTheGrantPassesOverAMandateThatReadsClaims() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.orders(t, checker, nil)
	s.grant(t, t.AgentId, `facts.amount_paid <= 50 && payload.category == "lost"`)
	checker.Facts(map[string]any{"amount_paid": 40})
	s.orders(t, checker, func(in *actions.Input) { in.FactsOnly = true })

	_, reason := s.proposeChecked(t, t.Agent, `{"order":"o-1","category":"lost"}`)
	s.Require().Equal(mandates.SkipConditionReadsClaims, reason)
	lines, err := s.W.Kernel.UnmetOf(t.Reviewer, proposals.Proposal{AgentId: t.AgentId, Action: "test.low", Risk: mandates.RiskLow, Payload: json.RawMessage(`{"order":"o-1","category":"lost"}`)}, true)
	s.Require().NoError(err)
	s.Require().Contains(strings.Join(lines, "\n"), "held to facts only")

	// Category as a claim field lets the mandate allow again.
	s.orders(t, checker, func(in *actions.Input) { in.FactsOnly, in.ClaimFields = true, []string{"category"} })
	executed, reason := s.proposeChecked(t, t.Agent, `{"order":"o-2","category":"lost"}`)
	s.Require().Empty(reason)
	s.Require().Equal(proposals.StatusExecuted, executed.Status)
}

// Facts from a replica are enough for a dry run, never for a live
// allowance, when the action requires the system of record.
func (s *FactsConditionsSuite) Test_FactsFromRecordForALiveAllowance() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	checker.Source(sign.SourceReplica)
	s.orders(t, checker, func(in *actions.Input) { in.FactsFromRecord = true })
	trial := s.W.DryRunAgent(s.T(), t)
	s.grant(t, t.AgentId, `facts.amount_paid <= 50`)
	s.grant(t, trial.Id, `facts.amount_paid <= 50`)
	checker.Facts(map[string]any{"amount_paid": 40})

	left, reason := s.proposeChecked(t, t.Agent, `{"order":"o-1"}`)
	s.Require().Equal(proposals.SkipFactsNotFromRecord, reason)
	s.Require().Equal(proposals.StatusPending, left.Status)
	dry, reason := s.proposeChecked(t, trial.Agent, `{"order":"o-2"}`)
	s.Require().Empty(reason)
	s.Require().Equal(proposals.StatusWouldAllow, dry.Status, "a dry run may rest on a replica's facts")

	// The try judges each as its execution did, and counts the dry run on a
	// replica's facts apart: live, it would have waited.
	result, err := s.W.Kernel.TryMandate(t.Reviewer, mandates.Draft{Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 10,
		Condition: `facts.amount_paid <= 50`}, pgmandate.TryWindow{})
	s.Require().NoError(err)
	s.Require().EqualValues(2, result.Judged)
	s.Require().EqualValues(1, result.Allowed)
	s.Require().Equal(map[string]int64{proposals.SkipFactsNotFromRecord: 1}, result.LeftByReason)
	s.Require().EqualValues(1, result.ReplicaJudged)
	s.Require().EqualValues(1, result.ReplicaAllowed)
}

// The database evaluates a condition over the facts the basis cites, and
// holds facts only and facts from the system of record, whatever the
// service did.
func (s *FactsConditionsSuite) Test_TheDatabaseEvaluatesConditionsOverTheCitedFacts() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.orders(t, checker, nil)
	m := s.grant(t, t.AgentId, `facts.amount_paid <= 50`)

	propose := func(amount int) (proposals.Proposal, *proposals.FactsBasis) {
		checker.Facts(map[string]any{"amount_paid": amount})
		p, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{Action: "test.low", Title: "Refund", Payload: json.RawMessage(`{"order":"o"}`), IdempotencyKey: uuid.NewString(), Rationale: "Lost."})
		s.Require().NoError(err)
		c, _, err := s.W.Kernel.CheckFacts(context.Background(), t.Id, p.Id)
		s.Require().NoError(err)
		return p, &proposals.FactsBasis{AttestationId: c.Id, Sha256: c.FactsSha256, KeyId: c.KeyId, CheckedAt: *c.CheckedAt, Source: c.Source}
	}
	forge := func(p proposals.Proposal, mandate mandates.Mandate, f *proposals.FactsBasis) error {
		basis := proposals.ExecutionBasis{MandateId: mandate.Id, PolicyRef: "P", MaxRisk: mandate.MaxRisk, Condition: mandate.Condition,
			Budgets: []proposals.Budget{{Kind: proposals.BudgetCount, Limit: 100, Spent: 0}}, Facts: f}
		raw, err := json.Marshal(basis)
		s.Require().NoError(err)
		return db.InTx(t.System, s.W.Pg.App, func(tx pgx.Tx) error {
			if _, err := tx.Exec(t.System, `SELECT set_config('mandate.executing_proposal', $1, true)`, p.Id.String()); err != nil {
				return err
			}
			_, err := tx.Exec(t.System, `UPDATE mandate.proposals SET status = 'executed', execution_basis = $2 WHERE id = $1`, p.Id, raw)
			return err
		})
	}

	over, overFacts := propose(4000)
	s.Require().ErrorContains(forge(over, m, overFacts), "is executed only by the system", "the condition is false over the cited facts")

	// Facts held to facts only: a mandate that reads a claim is refused.
	claims, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &t.AgentId, Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 100, PolicyRef: "P", Days: 30,
		Condition: `facts.amount_paid <= 50 && payload.order == "o"`})
	s.Require().NoError(err)
	before, beforeFacts := propose(40)
	s.Require().NoError(forge(before, claims, beforeFacts), "the same forged basis passes while the action is not held to facts only")
	s.orders(t, checker, func(in *actions.Input) { in.FactsOnly = true })
	held, heldFacts := propose(40)
	s.Require().ErrorContains(forge(held, claims, heldFacts), "is executed only by the system", "a condition reading a claim, on an action held to facts only")

	// From the system of record, where the action requires it.
	checker.Source(sign.SourceReplica)
	replica := testfix.NewChecker(s.T(), 1)
	replica.Source(sign.SourceReplica)
	s.orders(t, replica, func(in *actions.Input) { in.FactsFromRecord = true })
	fromCopy, copyFacts := func() (proposals.Proposal, *proposals.FactsBasis) {
		replica.Facts(map[string]any{"amount_paid": 40})
		p, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{Action: "test.low", Title: "Refund", Payload: json.RawMessage(`{"order":"o"}`), IdempotencyKey: uuid.NewString(), Rationale: "Lost."})
		s.Require().NoError(err)
		c, _, err := s.W.Kernel.CheckFacts(context.Background(), t.Id, p.Id)
		s.Require().NoError(err)
		return p, &proposals.FactsBasis{AttestationId: c.Id, Sha256: c.FactsSha256, KeyId: c.KeyId, CheckedAt: *c.CheckedAt, Source: c.Source}
	}()
	s.Require().ErrorContains(forge(fromCopy, m, copyFacts), "from the system of record where the action requires it")

	// Facts cited for an action that declares none, so a condition is never
	// evaluated over another proposal's facts.
	s.orders(t, replica, nil)
	_, err = s.W.Kernel.Actions.Define(t.Owner, actions.Input{Key: "test.medium", Risk: mandates.RiskMedium, MayExecute: true, Connector: actions.ConnectorBuiltin})
	s.Require().NoError(err)
	other, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{Action: "test.medium", Title: "x", Payload: json.RawMessage(`{}`), IdempotencyKey: uuid.NewString(), Rationale: "x"})
	s.Require().NoError(err)
	medium, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &t.AgentId, Actions: []string{"test.medium"}, MaxRisk: mandates.RiskMedium, BudgetCount: 100, PolicyRef: "P", Days: 30})
	s.Require().NoError(err)
	s.Require().ErrorContains(forge(other, medium, copyFacts), "cites facts only for an action that declares them")
	s.Require().NoError(forge(other, medium, nil), "and the same basis without facts passes")
}

// A try of a draft that reads facts judges each proposal on the facts of
// the check it judges by.
func (s *FactsConditionsSuite) Test_ATryOfADraftOverFacts() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.orders(t, checker, nil)
	for _, amount := range []int{40, 4000} {
		checker.Facts(map[string]any{"amount_paid": amount})
		p, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{Action: "test.low", Title: "Refund", Payload: json.RawMessage(`{"order":"o"}`), IdempotencyKey: uuid.NewString(), Rationale: "Lost."})
		s.Require().NoError(err)
		_, _, err = s.W.Kernel.CheckFacts(context.Background(), t.Id, p.Id)
		s.Require().NoError(err)
	}
	result, err := s.W.Kernel.TryMandate(t.Reviewer, mandates.Draft{AgentId: &t.AgentId, Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 10,
		Condition: `facts.amount_paid <= 50`}, pgmandate.TryWindow{})
	s.Require().NoError(err)
	s.Require().EqualValues(2, result.Judged)
	s.Require().EqualValues(1, result.Allowed)
	s.Require().Equal(map[string]int64{mandates.SkipConditionUnmet: 1}, result.LeftByReason)

	// A draft that reads a claim, on an action held to facts only, is
	// refused as a grant is.
	s.orders(t, checker, func(in *actions.Input) { in.FactsOnly = true })
	_, err = s.W.Kernel.TryMandate(t.Reviewer, mandates.Draft{AgentId: &t.AgentId, Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 10,
		Condition: `payload.order == "o"`}, pgmandate.TryWindow{})
	s.Require().ErrorContains(err, "held to facts only")
}

// A try reads a proposal's facts only while its action declares them, as
// an execution does: an action redefined without facts leaves its old
// checks unread.
func (s *FactsConditionsSuite) Test_ATryReadsFactsOnlyWhileTheActionDeclaresThem() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.orders(t, checker, nil)
	checker.Facts(map[string]any{"amount_paid": 40})
	p, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{Action: "test.low", Title: "Refund", Payload: json.RawMessage(`{"order":"o"}`), IdempotencyKey: uuid.NewString(), Rationale: "Lost."})
	s.Require().NoError(err)
	_, _, err = s.W.Kernel.CheckFacts(context.Background(), t.Id, p.Id)
	s.Require().NoError(err)
	// test.low no longer declares facts; test.medium does, so a draft over
	// facts that covers both is still one a grant takes.
	_, err = s.W.Kernel.Actions.Define(t.Owner, actions.Input{Key: "test.low", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorBuiltin})
	s.Require().NoError(err)
	_, err = s.W.Kernel.Actions.Define(t.Owner, actions.Input{Key: "test.medium", Risk: mandates.RiskMedium, MayExecute: true, Connector: actions.ConnectorBuiltin,
		FactsSchema: json.RawMessage(`{"type":"object","properties":{"amount_paid":{"type":"number"}}}`)})
	s.Require().NoError(err)
	result, err := s.W.Kernel.TryMandate(t.Reviewer, mandates.Draft{AgentId: &t.AgentId, Actions: []string{"test.*"}, MaxRisk: mandates.RiskLow, BudgetCount: 10,
		Condition: `facts.amount_paid <= 50`}, pgmandate.TryWindow{})
	s.Require().NoError(err)
	s.Require().EqualValues(1, result.Judged)
	s.Require().Zero(result.Allowed, "the old facts are not read")
	s.Require().Equal(map[string]int64{mandates.SkipConditionUnmet: 1}, result.LeftByReason)
}

// A proposal left because the mandates that would allow it read claims is
// explained like one whose condition did not hold: each mandate, and what
// stood in its way.
func (s *FactsConditionsSuite) Test_ConditionReadsClaimsIsExplained() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.orders(t, checker, nil)
	s.grant(t, t.AgentId, `facts.amount_paid <= 50 && payload.category == "lost"`)
	s.grant(t, t.AgentId, `facts.amount_paid <= 50`)
	s.orders(t, checker, func(in *actions.Input) { in.FactsOnly = true })
	checker.Facts(map[string]any{"amount_paid": 4000})
	left, reason := s.proposeChecked(t, t.Agent, `{"order":"o-1","category":"lost"}`)
	s.Require().Equal(mandates.SkipConditionReadsClaims, reason)
	lines, err := s.W.Kernel.UnmetOf(t.Reviewer, left, true)
	s.Require().NoError(err)
	text := strings.Join(lines, "\n")
	s.Require().Contains(text, "held to facts only")
	s.Require().Contains(text, "facts.amount_paid is 4000", "and the other mandate's term, with its value, for a person")
	toAgent, err := s.W.Kernel.Unmet(t.Agent, left)
	s.Require().NoError(err)
	s.Require().NotContains(strings.Join(toAgent, " "), "4000")
	s.Require().Len(toAgent, 2)

	list, err := s.W.Kernel.ExportDecisions(t.Reviewer, pgmandate.ExportOptions{})
	s.Require().NoError(err)
	s.Require().Empty(list, "a waiting live proposal is not in the export")
}
