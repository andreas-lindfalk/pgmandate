package pgmandate_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate"
	"github.com/andreas-lindfalk/pgmandate/internal/testfix"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/deliveries"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// OverviewSuite runs the chain by hand, as a host without a queue does, so
// each outcome is made where the test says.
type OverviewSuite struct {
	IntegrationSuite
}

func TestOverviewSuite(t *testing.T) {
	suite.Run(t, new(OverviewSuite))
}

func (s *OverviewSuite) propose(agent context.Context, action, payload string) proposals.Proposal {
	s.T().Helper()
	p, _, err := s.W.Kernel.Proposals.Propose(agent, proposals.Input{Action: action, Title: "About " + action, Payload: json.RawMessage(payload), IdempotencyKey: uuid.NewString(), Rationale: "Why."})
	s.Require().NoError(err)
	return p
}

func rowOf(rows []pgmandate.OverviewRow, key string) pgmandate.OverviewRow {
	for _, r := range rows {
		if r.Key == key {
			return r
		}
	}
	return pgmandate.OverviewRow{}
}

// What happened in a window, in one place: per action and agent, what waits
// and why, what needs a person, and which budgets are nearly spent.
func (s *OverviewSuite) Test_WhatHappenedInOnePlace() {
	t := s.W.NewTenant(s.T(), "Acme")
	ctx := context.Background()
	// A webhook action whose receiver cannot be reached, under a mandate of two.
	_, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{Key: "tickets.create", Description: "ticket", Risk: mandates.RiskLow, MayExecute: true,
		Connector: actions.ConnectorWebhook, Url: "http://127.0.0.1:1/hooks", Schema: json.RawMessage(`{"type":"object"}`)})
	s.Require().NoError(err)
	m, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &t.AgentId, Actions: []string{"tickets.*"}, MaxRisk: mandates.RiskLow, BudgetCount: 2, PolicyRef: "P", Days: 30})
	s.Require().NoError(err)
	var executed []proposals.Proposal
	for range 3 {
		p := s.propose(t.Agent, "tickets.create", `{}`)
		s.Require().NoError(s.W.Kernel.ExecuteProposal(ctx, t.Id, p.Id))
		executed = append(executed, p)
	}
	d, _, err := s.W.Kernel.Deliveries.Get(t.Owner, executed[0].Id)
	s.Require().NoError(err)
	s.Require().NoError(s.W.Kernel.Deliveries.Deliver(ctx, t.Id, d.Id, true))
	d, _, err = s.W.Kernel.Deliveries.Get(t.Owner, executed[0].Id)
	s.Require().NoError(err)
	s.Require().Equal(deliveries.StatusNotSent, d.Status)

	// A person decides two.
	approved := s.propose(t.Agent, "test.manual", `{}`)
	_, err = s.W.Kernel.Proposals.Approve(t.Reviewer, approved.Id, proposals.Decision{})
	s.Require().NoError(err)
	rejected := s.propose(t.Agent, "test.manual", `{}`)
	_, err = s.W.Kernel.Proposals.RejectWith(t.Reviewer, rejected.Id, "no", "")
	s.Require().NoError(err)

	// An action decided on facts, whose checker refuses the check.
	checker := testfix.NewChecker(s.T(), 1)
	defined, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{Key: "test.low", Description: "refund", Risk: mandates.RiskLow, MayExecute: true,
		Connector: actions.ConnectorBuiltin, Schema: json.RawMessage(refundPayloadSchema), FactsSchema: json.RawMessage(refundFactsSchema),
		CheckUrl: checker.Server.URL, FactKeys: []string{checker.Public}, FactPairs: []mandates.Pair{{Claim: "amount", Fact: "amount_paid"}}})
	s.Require().NoError(err)
	checker.Trust(s.T(), defined.CheckAudience, t.Id)
	checker.Answer(func(_ context.Context, c sign.Check) (any, any, error) {
		if strings.Contains(string(c.Payload), "o-9") {
			return nil, map[string]any{"code": "not_found"}, nil
		}
		return map[string]any{"amount_paid": 30}, nil, nil
	})
	refund := s.propose(t.Agent, "test.low", `{"order":"o-9"}`)
	_, _, err = s.W.Kernel.CheckFacts(ctx, t.Id, refund.Id)
	s.Require().NoError(err)
	s.Require().NoError(s.W.Kernel.ExecuteProposal(ctx, t.Id, refund.Id))
	// And one whose claim disagrees with what the system holds.
	disagrees := s.propose(t.Agent, "test.low", `{"order":"o-1","amount":40}`)
	_, _, err = s.W.Kernel.CheckFacts(ctx, t.Id, disagrees.Id)
	s.Require().NoError(err)
	s.Require().NoError(s.W.Kernel.ExecuteProposal(ctx, t.Id, disagrees.Id))

	// A dry run, counted apart.
	dry := s.W.DryRunAgent(s.T(), t)
	s.propose(dry.Agent, "test.manual", `{}`)

	now := time.Now()
	o, err := s.W.Kernel.Overview(t.Owner, now.Add(-time.Hour), now.Add(time.Hour))
	s.Require().NoError(err)

	tickets := rowOf(o.Actions, "tickets.create")
	s.Require().Equal(pgmandate.OverviewRow{Key: "tickets.create", Proposed: 3, Automatic: 2, Waiting: 1, FailedDeliveries: 1, LastSeen: tickets.LastSeen}, tickets)
	manual := rowOf(o.Actions, "test.manual")
	s.Require().EqualValues(2, manual.Proposed)
	s.Require().EqualValues(1, manual.Approved)
	s.Require().EqualValues(1, manual.Rejected)
	s.Require().EqualValues(1, manual.DryRuns, "a dry run is counted apart from what was proposed live")
	bot := rowOf(o.Agents, t.AgentId.String())
	s.Require().Equal("bot", bot.Name)
	s.Require().EqualValues(7, bot.Proposed)
	s.Require().EqualValues(2, bot.Automatic)
	s.Require().EqualValues(3, bot.Waiting)
	s.Require().False(bot.LastSeen.IsZero())

	s.Require().EqualValues(3, o.WaitingTotal)
	s.Require().Equal([]pgmandate.WaitingFamily{
		{Family: proposals.FamilyFacts, Label: "Facts not confirmed", Count: 2},
		{Family: proposals.FamilyBudgetSpent, Label: "Budget spent", Count: 1},
	}, o.Waiting)

	s.Require().Len(o.Attention, 3, "the check refused is listed once, not again as a waiting proposal")
	s.Require().EqualValues(3, o.AttentionTotal, "counted, not taken from a list cut short")
	kinds := map[string]pgmandate.Attention{}
	for _, a := range o.Attention {
		kinds[a.Kind] = a
	}
	notSent := kinds["delivery_not_sent"]
	s.Require().Equal(executed[0].Id, notSent.ProposalId)
	s.Require().True(notSent.Stuck, "decided and never delivered: a person must act")
	s.Require().Contains(notSent.Text, "Decided, and never delivered")
	refused := kinds["check_refused"]
	s.Require().Equal(refund.Id, refused.ProposalId)
	s.Require().False(refused.Stuck)
	s.Require().Equal("bot", refused.Agent)

	mismatch := kinds["facts"]
	s.Require().Equal(disagrees.Id, mismatch.ProposalId, "a claim that disagrees with the facts needs attention")
	s.Require().Equal("What the agent claimed differs from what the system holds.", mismatch.Text)

	s.Require().Len(o.Budgets, 1)
	s.Require().Equal(m.Id, o.Budgets[0].Mandate.Id)
	s.Require().EqualValues(2, o.Budgets[0].Used)

	// A window before any of it holds none of it, and another tenant sees none.
	before, err := s.W.Kernel.Overview(t.Owner, now.Add(-48*time.Hour), now.Add(-24*time.Hour))
	s.Require().NoError(err)
	s.Require().Empty(before.Actions)
	s.Require().EqualValues(3, before.WaitingTotal, "what waits now is now, whatever the window")
	other := s.W.NewTenant(s.T(), "Other")
	theirs, err := s.W.Kernel.Overview(other.Owner, now.Add(-time.Hour), now.Add(time.Hour))
	s.Require().NoError(err)
	s.Require().Empty(theirs.Actions)
	s.Require().Empty(theirs.Attention)
	s.Require().Zero(theirs.WaitingTotal)
}
