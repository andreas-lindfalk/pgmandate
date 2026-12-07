package proposals_test

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/andreas-lindfalk/pgmandate"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/actor"
)

// The try's second round (docs/design-try-second-round.md, 2 to 4): the
// latest attempt at each case, the comparisons that stood in the way, and
// the records of no action in context.

// attempt proposes as an agent in a run, for a case; run or case empty
// for none.
func (s *TrySuite) attempt(ctx context.Context, run, caseRef, action, payload string) proposals.Proposal {
	s.T().Helper()
	if run != "" {
		ctx = actor.WithRun(ctx, run)
	}
	p, created, err := s.W.Kernel.Proposals.Propose(ctx, proposals.Input{
		Rationale: "The order shows it.", IdempotencyKey: uuid.NewString(), Action: action, Title: "Do " + action,
		Payload: json.RawMessage(payload), CaseRef: caseRef,
	})
	s.Require().NoError(err)
	s.Require().True(created)
	return p
}

func (s *TrySuite) verdict(ctx context.Context, id uuid.UUID, input proposals.VerdictInput) {
	s.T().Helper()
	_, err := s.W.Kernel.Proposals.RecordVerdict(ctx, id, input)
	s.Require().NoError(err)
}

func (s *TrySuite) Test_TheLatestAttemptAtEachCaseIsJudged() {
	t := s.W.NewTenant(s.T(), "Acme")
	dry := s.W.DryRunAgent(s.T(), t)
	low := `{"amount":5}`

	// The first replay: three cases.
	r1c1 := s.attempt(dry.Agent, "r1", "c1", "test.low", low)
	r1c2 := s.attempt(dry.Agent, "r1", "c2", "test.low", low)
	r1c3 := s.attempt(dry.Agent, "r1", "c3", "test.low", low)
	// A case first answered with no action, which a person rejected naming
	// test.low, then proposed in the second replay.
	noFirst, _, err := s.W.Kernel.Proposals.RecordNoAction(actor.WithRun(dry.Agent, "r1"), withCase(noAction("r1:c6", "test.low", "no_change_needed"), "c6"))
	s.Require().NoError(err)
	s.verdict(t.Reviewer, noFirst.Id, proposals.VerdictInput{Verdict: proposals.VerdictReject, Reason: "wrong_action", ExpectedAction: "test.low"})
	// A record a person rejected naming test.low, which a later run only
	// records again: a miss the later attempt did not correct.
	missFirst, _, err := s.W.Kernel.Proposals.RecordNoAction(actor.WithRun(dry.Agent, "r1"), withCase(noAction("r1:c8", "test.low", "no_change_needed"), "c8"))
	s.Require().NoError(err)
	s.verdict(t.Reviewer, missFirst.Id, proposals.VerdictInput{Verdict: proposals.VerdictReject, Reason: "wrong_action", ExpectedAction: "test.low"})
	// A case answered with test.low, then with an action the draft does not cover.
	r1c7 := s.attempt(dry.Agent, "r1", "c7", "test.low", low)
	// Without a run id, each proposal is an attempt of its own.
	c5a := s.attempt(dry.Agent, "", "c5", "test.low", low)
	s.verdict(t.Reviewer, r1c1.Id, proposals.VerdictInput{Verdict: proposals.VerdictReject, Reason: "wrong_amount"})
	s.verdict(t.Reviewer, r1c2.Id, proposals.VerdictInput{Verdict: proposals.VerdictEdit, Reason: "wrong_amount"})

	// The second replay: two of the cases again, a case that needs two
	// proposals in one run, and c6.
	r2c1 := s.attempt(dry.Agent, "r2", "c1", "test.low", low)
	r2c2 := s.attempt(dry.Agent, "r2", "c2", "test.low", low)
	r2c4a := s.attempt(dry.Agent, "r2", "c4", "test.low", low)
	r2c4b := s.attempt(dry.Agent, "r2", "c4", "test.low", `{"amount":6}`)
	r2c6 := s.attempt(dry.Agent, "r2", "c6", "test.low", low)
	r2c7 := s.attempt(dry.Agent, "r2", "c7", "test.manual", low)
	noCase := s.attempt(dry.Agent, "r2", "", "test.low", low)
	_, _, err = s.W.Kernel.Proposals.RecordNoAction(actor.WithRun(dry.Agent, "r2"), withCase(noAction("r2:c8", "test.low", "no_change_needed"), "c8"))
	s.Require().NoError(err)
	c5b := s.attempt(dry.Agent, "", "c5", "test.low", low)
	// The third: c3 needs nothing, and a person agrees.
	noLast, _, err := s.W.Kernel.Proposals.RecordNoAction(actor.WithRun(dry.Agent, "r3"), withCase(noAction("r3:c3", "test.low", "already_done"), "c3"))
	s.Require().NoError(err)
	s.verdict(t.Reviewer, noLast.Id, proposals.VerdictInput{Verdict: proposals.VerdictApprove})
	// Another agent answers c1 after them all: its work, not an attempt of
	// the first agent's.
	other := s.attempt(t.Agent, "o1", "c1", "test.low", low)

	draft := mandates.Draft{Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 100}
	_, order := s.each(t.Owner, draft, pgmandate.TryWindow{})
	s.Require().Equal([]uuid.UUID{r2c1.Id, r2c2.Id, r2c4a.Id, r2c4b.Id, r2c6.Id, noCase.Id, c5b.Id, other.Id}, order,
		"the latest attempt at each case: both proposals of c4's one run, the case without a reference, the other agent's")
	result := s.try(t.Owner, draft, pgmandate.TryWindow{})
	s.Require().Equal(int64(8), result.Judged)
	s.Require().Equal(int64(5), result.EarlierAttempts, "r1's c1, c2, c3 and c7, and the first c5")
	s.Require().Equal(int64(2), result.EarlierObjected, "the rejection and the edit set aside stay in sight")
	s.Require().Equal(proposals.TryNoActions{Records: 2, Considered: 2, Agreed: 1}, result.NoActions, "c3's, and c8's second; the rest are earlier attempts")
	s.Require().Zero(result.Missed, "the agent proposed c6 since, and recorded c8 again")
	s.Require().Equal(int64(2), result.EarlierMissed, "the misses set aside stay in sight, corrected (c6) or not (c8)")

	all, order := s.each(t.Owner, draft, pgmandate.TryWindow{EveryAttempt: true})
	s.Require().Equal([]uuid.UUID{r1c1.Id, r1c2.Id, r1c3.Id, r1c7.Id, c5a.Id, r2c1.Id, r2c2.Id, r2c4a.Id, r2c4b.Id, r2c6.Id, noCase.Id, c5b.Id, other.Id}, order)
	every := s.try(t.Owner, draft, pgmandate.TryWindow{EveryAttempt: true})
	s.Require().Equal(int64(13), every.Judged)
	s.Require().Zero(every.EarlierAttempts)
	s.Require().Zero(every.EarlierObjected)
	s.Require().Equal(proposals.TryNoActions{Records: 4, Considered: 4, Agreed: 1, Rejected: 2}, every.NoActions)
	s.Require().Equal(int64(2), every.Missed)
	s.Require().Zero(every.EarlierMissed)

	// The budget counts what is judged: retries no longer spend it twice.
	draft.BudgetCount = 8
	s.Require().Zero(s.try(t.Owner, draft, pgmandate.TryWindow{}).LeftByReason[mandates.SkipBudgetSpent])
	s.Require().Equal(int64(5), s.try(t.Owner, draft, pgmandate.TryWindow{EveryAttempt: true}).LeftByReason[mandates.SkipBudgetSpent])
	draft.BudgetCount = 100

	// Latest within the window: a window over the first replay tries it,
	// and the second does not set it aside.
	until := all[r2c1.Id].ProposedAt
	_, order = s.each(t.Owner, draft, pgmandate.TryWindow{Until: &until})
	s.Require().Equal([]uuid.UUID{r1c1.Id, r1c2.Id, r1c3.Id, r1c7.Id, c5a.Id}, order)
	first := s.try(t.Owner, draft, pgmandate.TryWindow{Until: &until})
	s.Require().Zero(first.EarlierAttempts)
	s.Require().Equal(proposals.TryNoActions{Records: 2, Considered: 2, Rejected: 2}, first.NoActions)
	s.Require().Equal(int64(2), first.Missed)
	s.Require().Zero(first.EarlierMissed)
	since := all[r2c1.Id].ProposedAt
	_, order = s.each(t.Owner, draft, pgmandate.TryWindow{Since: &since})
	s.Require().Equal([]uuid.UUID{r2c1.Id, r2c2.Id, r2c4a.Id, r2c4b.Id, r2c6.Id, noCase.Id, c5b.Id, other.Id}, order)

	// One agent named: the other's proposal is not in the record, and it
	// set nothing of the first agent's aside.
	draft.AgentId = &dry.Id
	mine := s.try(t.Owner, draft, pgmandate.TryWindow{})
	s.Require().Equal(int64(7), mine.Judged)
	s.Require().Equal(int64(5), mine.EarlierAttempts)
	draft.AgentId = &t.AgentId
	theirs := s.try(t.Owner, draft, pgmandate.TryWindow{})
	s.Require().Equal(int64(1), theirs.Judged)
	s.Require().Zero(theirs.EarlierAttempts)
	s.Require().Zero(theirs.NoActions.Records)

	// The case is on what the try lists.
	judged, _ := s.each(t.Owner, mandates.Draft{Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 100}, pgmandate.TryWindow{})
	s.Require().Equal("c4", judged[r2c4b.Id].CaseRef)
	s.Require().Empty(judged[noCase.Id].CaseRef)
	_ = r2c7
}

// What was carried out counts under an action's cap for its key, even
// when a later attempt at the case sets it aside: it happened. A person's
// approval, and a mandate's execution, which a live execution of the later
// attempt counts as well.
func (s *TrySuite) Test_ACarriedOutEarlierAttemptStillCountsForItsKey() {
	t := s.W.NewTenant(s.T(), "Acme")
	perKey := mandates.AtMost{Count: 1, WindowSeconds: 3600}
	_, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{
		Key: "orders.credit", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorWebhook, Url: s.url,
		Schema:   json.RawMessage(`{"type":"object","required":["customer"],"properties":{"customer":{"type":"string"}}}`),
		KeyField: "customer", PerKey: &perKey,
	})
	s.Require().NoError(err)
	first := s.attempt(t.Agent, "r1", "c1", "orders.credit", `{"customer":"C-1"}`)
	_, err = s.W.Kernel.Proposals.Approve(t.Reviewer, first.Id, proposals.Decision{})
	s.Require().NoError(err)
	again := s.attempt(t.Agent, "r2", "c1", "orders.credit", `{"customer":"C-1"}`)

	draft := mandates.Draft{AgentId: &t.AgentId, Actions: []string{"orders.credit"}, MaxRisk: mandates.RiskLow, BudgetCount: 100}
	judged, order := s.each(t.Owner, draft, pgmandate.TryWindow{})
	s.Require().Equal([]uuid.UUID{again.Id}, order)
	s.Require().Equal(proposals.SkipKeyLimitReached, judged[again.Id].Reason, "the approval of the earlier attempt was carried out")

	// A mandate carries out the first attempt at another case; the second,
	// live, is left for the cap, and the try says the same.
	_, err = s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{
		AgentId: &t.AgentId, Actions: []string{"orders.credit"}, MaxRisk: mandates.RiskLow, BudgetCount: 100, PolicyRef: "P-1", Days: 30,
	})
	s.Require().NoError(err)
	executed := s.attempt(t.Agent, "r1", "c2", "orders.credit", `{"customer":"C-2"}`)
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, executed.Id))
	later := s.attempt(t.Agent, "r2", "c2", "orders.credit", `{"customer":"C-2"}`)
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, later.Id))
	for id, want := range map[uuid.UUID]string{executed.Id: proposals.StatusExecuted, later.Id: proposals.StatusPending} {
		p, err := s.W.Kernel.Proposals.Get(t.Owner, id)
		s.Require().NoError(err)
		s.Require().Equal(want, p.Status)
	}
	skips, err := s.W.Kernel.Proposals.SkipReasons(t.Owner, []uuid.UUID{later.Id})
	s.Require().NoError(err)
	s.Require().Equal(proposals.SkipKeyLimitReached, skips[later.Id], "live, the execution of the earlier attempt counts")

	judged, order = s.each(t.Owner, draft, pgmandate.TryWindow{})
	s.Require().Equal([]uuid.UUID{again.Id, later.Id}, order)
	s.Require().Equal(proposals.SkipKeyLimitReached, judged[later.Id].Reason, "the try counts it too")

	// Judged on every attempt, the first is allowed and counts as allowed.
	judged, _ = s.each(t.Owner, draft, pgmandate.TryWindow{EveryAttempt: true})
	s.Require().True(judged[executed.Id].Allowed)
	s.Require().Equal(proposals.SkipKeyLimitReached, judged[later.Id].Reason)
}

func (s *TrySuite) Test_TheComparisonsInTheWayAreCounted() {
	t := s.W.NewTenant(s.T(), "Acme")
	dry := s.W.DryRunAgent(s.T(), t)
	alone := s.attempt(dry.Agent, "", "", "test.low", `{"amount":30,"reason":"damaged"}`)
	both := s.attempt(dry.Agent, "", "", "test.low", `{"amount":30,"reason":"late"}`)
	missing := s.attempt(dry.Agent, "", "", "test.low", `{"reason":"damaged"}`)
	allowed := s.attempt(dry.Agent, "", "", "test.low", `{"amount":10,"reason":"damaged"}`)
	s.verdict(t.Reviewer, alone.Id, proposals.VerdictInput{Verdict: proposals.VerdictApprove})
	s.verdict(t.Reviewer, both.Id, proposals.VerdictInput{Verdict: proposals.VerdictReject, Reason: "against_policy"})

	draft := mandates.Draft{
		Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 100,
		Condition: `payload.amount <= 20 && payload.reason == "damaged"`,
	}
	judged, _ := s.each(t.Owner, draft, pgmandate.TryWindow{})
	s.Require().True(judged[allowed.Id].Allowed)
	s.Require().Empty(judged[allowed.Id].Unmet)
	s.Require().Equal([]mandates.UnmetTerm{{Text: "payload.amount <= 20"}, {Text: `payload.reason == "damaged"`}}, judged[both.Id].Unmet)
	s.Require().Equal([]mandates.UnmetTerm{{Text: "payload.amount <= 20", Unknown: true, Alone: true}}, judged[missing.Id].Unmet)

	result := s.try(t.Owner, draft, pgmandate.TryWindow{})
	s.Require().Equal(int64(3), result.LeftByReason[mandates.SkipConditionUnmet])
	s.Require().Equal([]proposals.TryTerm{
		{Text: "payload.amount <= 20", Failed: 3, Alone: 2, Unknown: 1, Approved: 1},
		{Text: `payload.reason == "damaged"`, Failed: 1},
	}, result.Terms, "the values are not counted, only the comparisons")
	s.Require().Zero(result.ConditionWhole)

	// No condition, nothing in its way.
	draft.Condition = ""
	result = s.try(t.Owner, draft, pgmandate.TryWindow{})
	s.Require().Empty(result.Terms)
	s.Require().Zero(result.ConditionWhole)
}

func withCase(input proposals.NoActionInput, caseRef string) proposals.NoActionInput {
	input.CaseRef = caseRef
	return input
}
