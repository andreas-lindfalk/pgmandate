package pgmandate_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/internal/testfix"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/facts"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/jobs"
)

// FactsJobsSuite runs checks on the job queue, as the server does: a
// proposal of an action that declares facts is checked first, on a queue
// of its own, and executed once the check ends.
type FactsJobsSuite struct {
	IntegrationSuite
}

func TestFactsJobsSuite(t *testing.T) {
	suite.Run(t, &FactsJobsSuite{IntegrationSuite: IntegrationSuite{WithJobs: true}})
}

func (s *FactsJobsSuite) define(t testfix.Tenant, c *testfix.Checker, key, risk string, mayExecute bool) {
	s.T().Helper()
	defined, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{
		Key: key, Description: "refund", Risk: risk, MayExecute: mayExecute, Connector: actions.ConnectorBuiltin,
		Schema: json.RawMessage(refundPayloadSchema), FactsSchema: json.RawMessage(refundFactsSchema), CheckUrl: c.Server.URL,
		FactKeys: []string{c.Public}, FactPairs: []mandates.Pair{{Claim: "amount", Fact: "amount_paid"}},
	})
	s.Require().NoError(err)
	c.Trust(s.T(), defined.CheckAudience, t.Id)
}

func (s *FactsJobsSuite) propose(t testfix.Tenant, key, payload string) proposals.Proposal {
	s.T().Helper()
	p, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{
		Action: key, Title: "Refund", Payload: json.RawMessage(payload), IdempotencyKey: uuid.NewString(), Rationale: "Lost.",
	})
	s.Require().NoError(err)
	return p
}

func (s *FactsJobsSuite) waitFor(t testfix.Tenant, id uuid.UUID, done func(p proposals.Proposal, reason string) bool) (proposals.Proposal, string) {
	s.T().Helper()
	var (
		last   proposals.Proposal
		reason string
	)
	s.Require().Eventually(func() bool {
		var err error
		last, err = s.W.Kernel.Proposals.Get(t.Owner, id)
		s.Require().NoError(err)
		reason, _, err = s.W.Kernel.Proposals.SkipReason(t.Owner, id)
		s.Require().NoError(err)
		return done(last, reason)
	}, 30*time.Second, 50*time.Millisecond)
	return last, reason
}

func (s *FactsJobsSuite) Test_AProposalIsCheckedThenExecutedOnItsFacts() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.define(t, checker, "test.low", mandates.RiskLow, true)
	checker.Facts(map[string]any{"amount_paid": 40})
	_, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &t.AgentId, Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 10, PolicyRef: "P", Days: 30})
	s.Require().NoError(err)

	p := s.propose(t, "test.low", `{"order":"o-1","amount":40}`)
	executed, _ := s.waitFor(t, p.Id, func(p proposals.Proposal, _ string) bool { return p.Status == proposals.StatusExecuted })
	s.Require().NotNil(executed.ExecutionBasis.Facts)
	s.Require().EqualValues(1, checker.Calls.Load(), "checked once")

	mismatch := s.propose(t, "test.low", `{"order":"o-2","amount":4000}`)
	_, reason := s.waitFor(t, mismatch.Id, func(_ proposals.Proposal, reason string) bool { return reason != "" })
	s.Require().Equal(proposals.SkipFactsMismatch, reason)
}

// Every proposal of an action that declares facts is checked, whether or
// not a mandate could ever allow it: a reviewer needs the facts most on a
// high-risk one.
func (s *FactsJobsSuite) Test_AProposalNoMandateCouldAllowIsCheckedToo() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.define(t, checker, "test.high", mandates.RiskHigh, true)
	checker.Facts(map[string]any{"amount_paid": 40})
	p := s.propose(t, "test.high", `{"order":"o-1","amount":40}`)
	// Under load an attempt may not reach the checker in time and be tried
	// again; what matters is that the proposal gets its facts.
	s.Require().Eventually(func() bool {
		history, err := s.W.Kernel.Facts.History(t.Owner, p.Id)
		s.Require().NoError(err)
		return len(history) > 0 && history[0].Attested()
	}, 30*time.Second, 50*time.Millisecond)
	after, err := s.W.Kernel.Proposals.Get(t.Owner, p.Id)
	s.Require().NoError(err)
	s.Require().Equal(proposals.StatusPending, after.Status, "it waits for a person, with its facts")
}

// A checker that cannot be reached is tried again until the action's
// check_within runs out; the execution that follows finds the facts
// missing. One check per proposal runs at a time.
func (s *FactsJobsSuite) Test_AChecksTimeRunsOutAndTheFactsAreMissing() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	defined, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{
		Key: "test.low", Description: "refund", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorBuiltin,
		Schema: json.RawMessage(refundPayloadSchema), FactsSchema: json.RawMessage(refundFactsSchema), CheckUrl: checker.Server.URL,
		FactKeys: []string{checker.Public}, FactsValidFor: time.Minute, CheckWithin: actions.MinCheckWithin,
	})
	s.Require().NoError(err)
	checker.Trust(s.T(), defined.CheckAudience, t.Id)
	_, err = s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &t.AgentId, Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 10, PolicyRef: "P", Days: 30})
	s.Require().NoError(err)
	checker.Override(func(w http.ResponseWriter, _ *http.Request, _ http.Handler) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})

	started := time.Now()
	p := s.propose(t, "test.low", `{"order":"o-1","amount":40}`)
	s.Require().Eventually(func() bool { return checker.Calls.Load() >= 1 }, 10*time.Second, 20*time.Millisecond)
	// The same check queued again while the first is in flight, with
	// another deadline, is the same job.
	s.Require().NoError(s.W.Queue.Insert(context.Background(), facts.CheckArgs{TenantId: t.Id, ProposalId: p.Id, NotAfter: time.Now().Add(time.Hour)},
		&river.InsertOpts{Queue: jobs.QueueChecks, UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: jobs.InFlight}}))
	var queued int
	s.Require().NoError(s.W.Pg.Owner.QueryRow(context.Background(),
		`SELECT count(*) FROM `+jobs.Schema+`.river_job WHERE kind = 'mandate.check_facts' AND args->>'proposalId' = $1`, p.Id.String()).Scan(&queued))
	s.Require().Equal(1, queued, "one check per proposal at a time")

	_, reason := s.waitFor(t, p.Id, func(_ proposals.Proposal, reason string) bool { return reason != "" })
	s.Require().Equal(proposals.SkipFactsMissing, reason)
	s.Require().GreaterOrEqual(time.Since(started), actions.MinCheckWithin-time.Second, "not before its time ran out")
	history, err := s.W.Kernel.Facts.History(t.Owner, p.Id)
	s.Require().NoError(err)
	s.Require().GreaterOrEqual(len(history), 2, "tried again in the meantime")
	for _, c := range history {
		s.Require().Equal(facts.FailureCheckerError, c.Failure)
	}
}
