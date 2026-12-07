package api_test

import (
	"encoding/json"

	"connectrpc.com/connect"

	mandatev1 "github.com/andreas-lindfalk/pgmandate/gen/go/mandate/v1"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/actor"
)

// A proposal's page names its case and lists the agent's attempts at it,
// each marked when a later one exists; the list filters by case
// (docs/design-try-second-round.md, 1).
func (s *ApiSuite) Test_AProposalsPageListsTheAttemptsAtItsCase() {
	t := s.W.NewTenant(s.T(), "Acme")
	dry := s.W.DryRunAgent(s.T(), t)
	reviewer := as(s.login("reviewer-"+t.Id.String()[:8]+"@test.example"), t.Id.String())
	propose := func(run, key, caseRef string) proposals.Proposal {
		s.T().Helper()
		p, _, err := s.W.Kernel.Proposals.Propose(actor.WithRun(dry.Agent, run), proposals.Input{
			Action: "test.low", Title: "Refund", Payload: json.RawMessage(`{"order":"O-1"}`), IdempotencyKey: key,
			Rationale: "Damaged.", CaseRef: caseRef,
		})
		s.Require().NoError(err)
		return p
	}
	first := propose("run-1", "run-1:1", "ticket:7")
	none, _, err := s.W.Kernel.Proposals.RecordNoAction(actor.WithRun(dry.Agent, "run-2"), proposals.NoActionInput{
		IdempotencyKey: "run-2:1", Action: "test.low", Reason: "already_done", Title: "Done", Rationale: "Refunded.", CaseRef: "ticket:7",
	})
	s.Require().NoError(err)
	other := propose("run-1", "run-1:2", "ticket:8")
	plain := propose("run-1", "run-1:3", "")

	page, err := s.props.GetProposal(reviewer, &mandatev1.GetProposalRequest{Id: first.Id.String()})
	s.Require().NoError(err)
	s.Require().Equal("ticket:7", page.GetProposal().GetCaseRef())
	s.Require().True(page.GetProposal().GetEarlierAttempt(), "the record of no action came after it, in another run")
	s.Require().False(page.GetMoreCaseAttempts())
	var ids []string
	var earlier []bool
	for _, a := range page.GetCaseAttempts() {
		ids = append(ids, a.GetId())
		earlier = append(earlier, a.GetEarlierAttempt())
		s.Require().Equal("trial-bot", a.GetAgentName(), "each read as a proposal in a list is")
	}
	s.Require().Equal([]string{none.Id.String(), first.Id.String()}, ids, "newest first, the page's own included, both kinds")
	s.Require().Equal([]bool{false, true}, earlier)
	s.Require().Equal("no_action", page.GetCaseAttempts()[0].GetKind())
	// A summary: what tells the attempts apart, not what each says, which
	// its own page has. The page is read again every few seconds.
	summary := page.GetCaseAttempts()[1]
	s.Require().Equal(first.Id.String(), summary.GetId())
	s.Require().Equal("test.low", summary.GetAction())
	s.Require().Equal("action", summary.GetKind())
	s.Require().Equal("run-1", summary.GetRunId())
	s.Require().Equal("ticket:7", summary.GetCaseRef())
	s.Require().Equal(page.GetProposal().GetStatus(), summary.GetStatus())
	s.Require().Equal(page.GetProposal().GetCreatedAt(), summary.GetCreatedAt())
	s.Require().True(summary.GetDryRun())
	s.Require().Empty(summary.GetPayloadJson())
	s.Require().Empty(summary.GetRationale())
	s.Require().Empty(summary.GetSkipReason())
	s.Require().NotEmpty(page.GetProposal().GetPayloadJson(), "the page's own proposal is whole")
	// A verdict is part of what became of it, without the payload an edit
	// would have approved.
	_, err = s.W.Kernel.Proposals.RecordVerdict(t.Reviewer, first.Id, proposals.VerdictInput{
		Verdict: proposals.VerdictEdit, Reason: "wrong_amount", Payload: json.RawMessage(`{"order":"O-2"}`),
	})
	s.Require().NoError(err)
	page, err = s.props.GetProposal(reviewer, &mandatev1.GetProposalRequest{Id: none.Id.String()})
	s.Require().NoError(err)
	summary = page.GetCaseAttempts()[1]
	s.Require().Equal(first.Id.String(), summary.GetId())
	s.Require().Equal("edit", summary.GetVerdict().GetVerdict())
	s.Require().Equal("wrong_amount", summary.GetVerdict().GetReason())
	s.Require().Empty(summary.GetVerdict().GetPayloadJson())

	page, err = s.props.GetProposal(reviewer, &mandatev1.GetProposalRequest{Id: none.Id.String()})
	s.Require().NoError(err)
	s.Require().False(page.GetProposal().GetEarlierAttempt())
	s.Require().Len(page.GetCaseAttempts(), 2)

	page, err = s.props.GetProposal(reviewer, &mandatev1.GetProposalRequest{Id: other.Id.String()})
	s.Require().NoError(err)
	s.Require().Len(page.GetCaseAttempts(), 1, "a case of one")
	s.Require().False(page.GetProposal().GetEarlierAttempt())

	page, err = s.props.GetProposal(reviewer, &mandatev1.GetProposalRequest{Id: plain.Id.String()})
	s.Require().NoError(err)
	s.Require().Empty(page.GetProposal().GetCaseRef())
	s.Require().Empty(page.GetCaseAttempts(), "no case, no attempts")

	// The list by case: proposals, or records of no action, and the total.
	listed, err := s.props.ListProposals(reviewer, &mandatev1.ListProposalsRequest{CaseRef: "ticket:7"})
	s.Require().NoError(err)
	s.Require().Len(listed.GetProposals(), 1)
	s.Require().Equal(first.Id.String(), listed.GetProposals()[0].GetId())
	s.Require().EqualValues(1, listed.GetTotal())
	listed, err = s.props.ListProposals(reviewer, &mandatev1.ListProposalsRequest{CaseRef: "ticket:7", NoActions: true})
	s.Require().NoError(err)
	s.Require().Len(listed.GetProposals(), 1)
	s.Require().Equal(none.Id.String(), listed.GetProposals()[0].GetId())
	listed, err = s.props.ListProposals(reviewer, &mandatev1.ListProposalsRequest{CaseRef: "ticket:7", AgentId: t.AgentId.String()})
	s.Require().NoError(err)
	s.Require().Empty(listed.GetProposals(), "another agent's")
	_, err = s.props.ListProposals(reviewer, &mandatev1.ListProposalsRequest{CaseRef: "ticket 7"})
	s.code(err, connect.CodeInvalidArgument)

	// Another tenant's people see none of it.
	elsewhere := s.W.NewTenant(s.T(), "Other")
	outsider := as(s.login("owner-"+elsewhere.Id.String()[:8]+"@test.example"), elsewhere.Id.String())
	_, err = s.props.GetProposal(outsider, &mandatev1.GetProposalRequest{Id: first.Id.String()})
	s.code(err, connect.CodeNotFound)
	listed, err = s.props.ListProposals(outsider, &mandatev1.ListProposalsRequest{CaseRef: "ticket:7"})
	s.Require().NoError(err)
	s.Require().Empty(listed.GetProposals())
}

// A try over the API judges the latest attempt at each case, or every
// attempt when asked, and lists the case of what it judged.
func (s *ApiSuite) Test_ATryJudgesTheLatestAttemptAtEachCase() {
	t := s.W.NewTenant(s.T(), "Acme")
	dry := s.W.DryRunAgent(s.T(), t)
	reviewer := as(s.login("reviewer-"+t.Id.String()[:8]+"@test.example"), t.Id.String())
	propose := func(run, caseRef string) proposals.Proposal {
		s.T().Helper()
		p, _, err := s.W.Kernel.Proposals.Propose(actor.WithRun(dry.Agent, run), proposals.Input{
			Action: "test.low", Title: "Refund", Payload: json.RawMessage(`{"order":"O-1"}`), IdempotencyKey: run + ":" + caseRef,
			Rationale: "Damaged.", CaseRef: caseRef,
		})
		s.Require().NoError(err)
		return p
	}
	first := propose("run-1", "ticket:7")
	_, err := s.W.Kernel.Proposals.RecordVerdict(t.Reviewer, first.Id, proposals.VerdictInput{Verdict: proposals.VerdictReject, Reason: "wrong_amount"})
	s.Require().NoError(err)
	again := propose("run-2", "ticket:7")
	none, _, err := s.W.Kernel.Proposals.RecordNoAction(actor.WithRun(dry.Agent, "run-2"), proposals.NoActionInput{
		IdempotencyKey: "run-2:none", Action: "test.low", Reason: "already_done", Title: "Done", Rationale: "Refunded.", CaseRef: "ticket:8",
	})
	s.Require().NoError(err)
	_, err = s.W.Kernel.Proposals.RecordVerdict(t.Reviewer, none.Id, proposals.VerdictInput{Verdict: proposals.VerdictApprove})
	s.Require().NoError(err)

	request := &mandatev1.TryMandateRequest{AgentId: dry.Id.String(), Actions: []string{"test.low"}, MaxRisk: "low", BudgetCount: 10}
	got, err := s.mandates.TryMandate(reviewer, request)
	s.Require().NoError(err)
	s.Require().EqualValues(1, got.GetJudged())
	s.Require().EqualValues(1, got.GetEarlierAttempts())
	s.Require().EqualValues(1, got.GetEarlierObjected(), "the rejection set aside")
	s.Require().EqualValues(1, got.GetNoActions().GetRecords())
	s.Require().EqualValues(1, got.GetNoActions().GetConsidered())
	s.Require().EqualValues(1, got.GetNoActions().GetAgreed())
	s.Require().Zero(got.GetNoActions().GetRejected())

	request.EveryAttempt = true
	got, err = s.mandates.TryMandate(reviewer, request)
	s.Require().NoError(err)
	s.Require().EqualValues(2, got.GetJudged())
	s.Require().Zero(got.GetEarlierAttempts())
	s.Require().EqualValues(1, got.GetObjectedCount())
	s.Require().Equal(first.Id.String(), got.GetObjected()[0].GetId())
	s.Require().Equal("ticket:7", got.GetObjected()[0].GetCaseRef(), "what a try lists names its case")
	_ = again
}
