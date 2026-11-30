package pgmandate_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

// The export an evaluation reads: every dry run when asked, who wrote each
// proposal, why a waiting one waits and what stood in the way, the agent's
// account when asked, and a dry run's edited payload.
type ExportSuite struct {
	IntegrationSuite
}

func TestExportSuite(t *testing.T) {
	suite.Run(t, new(ExportSuite))
}

func (s *ExportSuite) Test_TheExportHoldsWhatAnEvaluationReads() {
	ctx := context.Background()
	t := s.W.NewTenant(s.T(), "Acme")
	_, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{Key: "items.refund", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorNone,
		Schema: json.RawMessage(`{"type":"object","required":["amount"],"properties":{"amount":{"type":"number"}}}`)})
	s.Require().NoError(err)
	dry := s.W.DryRunAgent(s.T(), t)
	_, err = s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &dry.Id, Actions: []string{"items.*"}, MaxRisk: mandates.RiskLow, BudgetCount: 9, PolicyRef: "P", Days: 30,
		Condition: `payload.amount <= 10`})
	s.Require().NoError(err)
	propose := func(amount string) proposals.Proposal {
		p, _, err := s.W.Kernel.Proposals.Propose(dry.Agent, proposals.Input{
			Rationale: "The order shows it.", Evidence: []proposals.Evidence{{Source: "orders", Ref: "A-1", Summary: "paid 50"}},
			Provenance:     proposals.Provenance{Client: "evaluator", ClientVersion: "1", Model: "model-a", AgentVersion: "prompt-3"},
			IdempotencyKey: uuid.NewString(), Action: "items.refund", Title: "Refund", Payload: json.RawMessage(`{"amount":` + amount + `}`),
		})
		s.Require().NoError(err)
		s.Require().NoError(s.W.Kernel.ExecuteProposal(ctx, t.Id, p.Id))
		return p
	}
	allowed := propose("5")
	waiting := propose("50")
	edited := propose("40")
	_, err = s.W.Kernel.Proposals.RecordVerdict(t.Reviewer, edited.Id, proposals.VerdictInput{Verdict: proposals.VerdictEdit, Reason: "wrong_amount", Payload: json.RawMessage(`{"amount":4}`)})
	s.Require().NoError(err)
	setAside := propose("60")
	_, err = s.W.Kernel.Proposals.Dismiss(t.Reviewer, setAside.Id, "")
	s.Require().NoError(err)
	withdrawn := propose("70")
	_, err = s.W.Kernel.Proposals.Withdraw(dry.Agent, withdrawn.Id, "not needed")
	s.Require().NoError(err)
	live, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{Rationale: "Why.", IdempotencyKey: uuid.NewString(), Action: "test.manual", Title: "T", Payload: json.RawMessage(`{}`)})
	s.Require().NoError(err)
	_, err = s.W.Kernel.Proposals.RejectWith(t.Reviewer, live.Id, "no", "duplicate")
	s.Require().NoError(err)

	ids := func(list []proposals.Exported) []uuid.UUID {
		out := make([]uuid.UUID, 0, len(list))
		for _, e := range list {
			out = append(out, e.ProposalId)
		}
		return out
	}
	none, err := s.W.Kernel.ExportDecisions(t.Owner, pgmandate.ExportOptions{})
	s.Require().NoError(err)
	s.Require().Equal([]uuid.UUID{live.Id}, ids(none), "dry runs only when asked for")
	decided, err := s.W.Kernel.ExportDecisions(t.Owner, pgmandate.ExportOptions{DryRuns: proposals.DryRunsDecided})
	s.Require().NoError(err)
	s.Require().ElementsMatch([]uuid.UUID{live.Id, allowed.Id, edited.Id}, ids(decided), "would allow, or judged")
	all, err := s.W.Kernel.ExportDecisions(t.Owner, pgmandate.ExportOptions{DryRuns: proposals.DryRunsAll})
	s.Require().NoError(err)
	s.Require().ElementsMatch([]uuid.UUID{live.Id, allowed.Id, waiting.Id, edited.Id, setAside.Id, withdrawn.Id}, ids(all), "every dry run, whatever became of it")

	byId := map[uuid.UUID]proposals.Exported{}
	for _, e := range all {
		byId[e.ProposalId] = e
	}
	w := byId[waiting.Id]
	s.Require().Equal(proposals.StatusPending, w.Outcome)
	s.Require().Empty(w.Verdict)
	s.Require().Empty(w.DecidedAt, "nobody decided it")
	s.Require().Equal(mandates.SkipConditionUnmet, w.Skipped)
	s.Require().NotEmpty(w.Unmet, "which comparison failed")
	s.Require().Contains(strings.Join(w.Unmet, " "), "amount")
	s.Require().Equal("model-a", w.Model)
	s.Require().Equal("prompt-3", w.AgentVersion)
	s.Require().Equal("evaluator", w.Client)
	s.Require().Equal("1", w.ClientVersion)
	s.Require().Empty(w.Rationale, "the agent's prose only when asked for")
	s.Require().Empty(w.Evidence)
	s.Require().Empty(byId[allowed.Id].Skipped, "a decided one has no wait reason")
	s.Require().Equal(proposals.StatusWithdrawn, byId[withdrawn.Id].Outcome)
	s.Require().Equal(proposals.StatusDismissed, byId[setAside.Id].Outcome)
	s.Require().Empty(byId[setAside.Id].Verdict)
	s.Require().JSONEq(`{"amount":4}`, string(byId[edited.Id].VerdictPayload))
	s.Require().Equal("wrong_amount", byId[edited.Id].Reason)

	withAccount, err := s.W.Kernel.ExportDecisions(t.Owner, pgmandate.ExportOptions{DryRuns: proposals.DryRunsAll, WithAccount: true})
	s.Require().NoError(err)
	for _, e := range withAccount {
		if e.ProposalId == waiting.Id {
			s.Require().Equal("The order shows it.", e.Rationale)
			s.Require().Equal([]proposals.Evidence{{Source: "orders", Ref: "A-1", Summary: "paid 50"}}, e.Evidence)
		}
	}

	// As JSON lines, as the command line and the API write them.
	var out bytes.Buffer
	s.Require().NoError(proposals.WriteExported(&out, all))
	s.Require().Equal(len(all), strings.Count(out.String(), "\n"))
	s.Require().Contains(out.String(), `"verdictPayload":{"amount":4}`)
	s.Require().Contains(out.String(), `"skipped":"condition_not_met"`)

	_, err = s.W.Kernel.ExportDecisions(t.Owner, pgmandate.ExportOptions{DryRuns: "some"})
	s.Require().Equal(fault.InvalidArgument, fault.CodeOf(err))
}

// A waiting dry run past its deadline reads as expired in the export, as
// everywhere, before the sweep has come; unmet follows the mandates as they
// are when the export is made; and a line nobody decided has no decidedAt.
func (s *ExportSuite) Test_TheExportReadsAsTheRestOfPgmandateDoes() {
	ctx := context.Background()
	t := s.W.NewTenant(s.T(), "Acme")
	_, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{Key: "items.refund", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorNone,
		Schema: json.RawMessage(`{"type":"object"}`)})
	s.Require().NoError(err)
	dry := s.W.DryRunAgent(s.T(), t)
	m, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &dry.Id, Actions: []string{"items.*"}, MaxRisk: mandates.RiskLow, BudgetCount: 9, PolicyRef: "P", Days: 30,
		Condition: `payload.amount <= 10`})
	s.Require().NoError(err)
	propose := func() proposals.Proposal {
		p, _, err := s.W.Kernel.Proposals.Propose(dry.Agent, proposals.Input{Rationale: "Why.", IdempotencyKey: uuid.NewString(), Action: "items.refund", Title: "Refund", Payload: json.RawMessage(`{"amount":50}`)})
		s.Require().NoError(err)
		s.Require().NoError(s.W.Kernel.ExecuteProposal(ctx, t.Id, p.Id))
		return p
	}
	late, waiting := propose(), propose()
	s.Require().NoError(s.W.Pg.Tamper(ctx, `UPDATE mandate.proposals SET expires_at = now() - interval '1 second' WHERE id = $1`, late.Id))

	export := func() map[uuid.UUID]proposals.Exported {
		list, err := s.W.Kernel.ExportDecisions(t.Owner, pgmandate.ExportOptions{DryRuns: proposals.DryRunsAll})
		s.Require().NoError(err)
		out := map[uuid.UUID]proposals.Exported{}
		for _, e := range list {
			out[e.ProposalId] = e
		}
		return out
	}
	lines := export()
	s.Require().Equal(proposals.StatusExpired, lines[late.Id].Outcome, "past its deadline, before the sweep")
	s.Require().Empty(lines[late.Id].Skipped, "nobody can decide it, so it waits for nothing")
	s.Require().Equal(mandates.SkipConditionUnmet, lines[late.Id].Waited, "but it says why it waited")
	s.Require().NotEmpty(lines[late.Id].Unmet)
	s.Require().Equal(mandates.SkipConditionUnmet, lines[waiting.Id].Skipped)
	s.Require().NotEmpty(lines[waiting.Id].Unmet)

	var out bytes.Buffer
	s.Require().NoError(proposals.WriteExported(&out, []proposals.Exported{lines[waiting.Id]}))
	s.Require().NotContains(out.String(), `"decidedAt"`, "left out, not an empty time")

	// The mandate revoked: skipped stays what was recorded, unmet is as now.
	s.Require().NoError(s.W.Kernel.Mandates.Revoke(t.Owner, m.Id))
	lines = export()
	s.Require().Equal(mandates.SkipConditionUnmet, lines[waiting.Id].Skipped)
	s.Require().Empty(lines[waiting.Id].Unmet, "no mandate now, so nothing stands in its way")
}

// A dry run a person judged keeps why it waited: the rows a rule is set
// against are exactly the ones a verdict set aside.
func (s *ExportSuite) Test_AJudgedDryRunKeepsWhyItWaited() {
	ctx := context.Background()
	t := s.W.NewTenant(s.T(), "Acme")
	_, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{Key: "items.refund", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorNone,
		Schema: json.RawMessage(`{"type":"object"}`)})
	s.Require().NoError(err)
	dry := s.W.DryRunAgent(s.T(), t)
	_, err = s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &dry.Id, Actions: []string{"items.*"}, MaxRisk: mandates.RiskLow, BudgetCount: 9, PolicyRef: "P", Days: 30,
		Condition: `payload.amount <= 10`})
	s.Require().NoError(err)
	propose := func(amount string) proposals.Proposal {
		p, _, err := s.W.Kernel.Proposals.Propose(dry.Agent, proposals.Input{Rationale: "Why.", IdempotencyKey: uuid.NewString(), Action: "items.refund", Title: "Refund", Payload: json.RawMessage(`{"amount":` + amount + `}`)})
		s.Require().NoError(err)
		s.Require().NoError(s.W.Kernel.ExecuteProposal(ctx, t.Id, p.Id))
		return p
	}
	judged, withdrawn, allowed := propose("50"), propose("60"), propose("5")
	_, err = s.W.Kernel.Proposals.RecordVerdict(t.Reviewer, judged.Id, proposals.VerdictInput{Verdict: proposals.VerdictApprove})
	s.Require().NoError(err)
	_, err = s.W.Kernel.Proposals.Withdraw(dry.Agent, withdrawn.Id, "not needed")
	s.Require().NoError(err)

	list, err := s.W.Kernel.ExportDecisions(t.Owner, pgmandate.ExportOptions{DryRuns: proposals.DryRunsAll})
	s.Require().NoError(err)
	byId := map[uuid.UUID]proposals.Exported{}
	for _, e := range list {
		byId[e.ProposalId] = e
	}
	j := byId[judged.Id]
	s.Require().Equal(proposals.StatusDismissed, j.Outcome)
	s.Require().Equal(proposals.VerdictApprove, j.Verdict)
	s.Require().Empty(j.Skipped, "it no longer waits")
	s.Require().Equal(mandates.SkipConditionUnmet, j.Waited, "a person would have approved what the rule held back")
	s.Require().NotEmpty(j.Unmet)
	s.Require().Equal(mandates.SkipConditionUnmet, byId[withdrawn.Id].Waited)
	s.Require().Empty(byId[allowed.Id].Waited, "a mandate would have allowed it: it did not wait")
	s.Require().Empty(byId[allowed.Id].Unmet)
}
