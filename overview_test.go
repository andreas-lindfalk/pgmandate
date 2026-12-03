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
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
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
		{Family: proposals.FamilyBudgetSpent, Label: "Limit reached", Count: 1},
	}, o.Waiting)

	// What a person must follow up: the delivery never sent, which may still
	// be sent again. The checks on proposals that wait are the inbox's: they
	// are counted in their family above, not listed again.
	s.Require().Len(o.Attention, 1)
	s.Require().EqualValues(1, o.AttentionTotal)
	notSent := o.Attention[0]
	s.Require().Equal(executed[0].Id, notSent.ProposalId)
	s.Require().Equal("delivery_not_sent", notSent.Kind)
	s.Require().Equal("send_again", notSent.NextStep)
	s.Require().Equal("127.0.0.1:1", notSent.Host)
	s.Require().WithinDuration(d.NotAfter.Add(-deliveries.RequestTimeout), notSent.Until, time.Millisecond, "sent again until the delivery's last moment")
	s.Require().Contains(notSent.Text, "never reached 127.0.0.1:1")
	s.Require().Equal([]pgmandate.AttentionGroup{
		{Kind: "delivery_not_sent", NextStep: "send_again", Action: "tickets.create", Host: "127.0.0.1:1", Count: 1, Ready: 1, Oldest: o.Groups[0].Oldest, Newest: o.Groups[0].Newest,
			Detail: d.LastError},
	}, o.Groups)
	s.Require().NotEmpty(d.LastError, "the group carries the newest failure, here that the receiver could not be reached")

	s.Require().Len(o.Budgets, 1)
	s.Require().Equal(m.Id, o.Budgets[0].Mandate.Id)
	s.Require().EqualValues(2, o.Budgets[0].Used)

	// History lists what one person decided, and the proposals whose check
	// of facts was refused, as the overview's links ask.
	ids := func(f proposals.Filter) []uuid.UUID {
		list, err := s.W.Kernel.Proposals.List(t.Reviewer, f)
		s.Require().NoError(err)
		var out []uuid.UUID
		for _, p := range list {
			out = append(out, p.Id)
		}
		return out
	}
	s.Require().ElementsMatch([]uuid.UUID{approved.Id, rejected.Id}, ids(proposals.Filter{DecidedBy: &t.ReviewerId}))
	s.Require().Empty(ids(proposals.Filter{Check: "refused"}), "the refused check's proposal still waits: it is in Needs you, not with what went wrong")
	s.Require().Empty(ids(proposals.Filter{Check: "failed"}), "attested and refused are not failed")
	_, err = s.W.Kernel.Proposals.List(t.Reviewer, proposals.Filter{Check: "broken"})
	s.Require().Equal(fault.InvalidArgument, fault.CodeOf(err))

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

	// Once a person decides it, the refused check goes with what went wrong,
	// in the overview and in the list its link opens.
	_, err = s.W.Kernel.Proposals.RejectWith(t.Reviewer, refund.Id, "No order o-9.", "wrong_facts")
	s.Require().NoError(err)
	s.Require().Equal([]uuid.UUID{refund.Id}, ids(proposals.Filter{Check: "refused"}))
	o, err = s.W.Kernel.Overview(t.Owner, now.Add(-time.Hour), now.Add(time.Hour))
	s.Require().NoError(err)
	var refusedChecks int64
	for _, g := range o.Groups {
		if g.Kind == "check_refused" && g.NextStep == "" && g.Action == "test.low" {
			refusedChecks = g.Count
		}
	}
	s.Require().EqualValues(1, refusedChecks)
}

// What is stuck is what a person can and must act on: an unknown outcome,
// settled once the receiver can no longer carry it out, and one never sent
// while it may still be sent again. One never sent past that is final, as a
// refusal is, and goes with what went wrong; so does a failed check on a
// proposal already decided.
func (s *OverviewSuite) Test_OnlyWhatAPersonCanActOnIsToFollowUp() {
	t := s.W.NewTenant(s.T(), "Acme")
	ctx := context.Background()
	// A receiver address with a user and password in it: never shown.
	_, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{Key: "tickets.create", Description: "ticket", Risk: mandates.RiskLow, MayExecute: true,
		Connector: actions.ConnectorWebhook, Url: "http://svc:s3cret@127.0.0.1:1/hooks", Schema: json.RawMessage(`{"type":"object"}`)})
	s.Require().NoError(err)
	_, err = s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &t.AgentId, Actions: []string{"tickets.*"}, MaxRisk: mandates.RiskLow, BudgetCount: 10, PolicyRef: "P", Days: 30})
	s.Require().NoError(err)
	never := func() deliveries.Delivery {
		p := s.propose(t.Agent, "tickets.create", `{}`)
		s.Require().NoError(s.W.Kernel.ExecuteProposal(ctx, t.Id, p.Id))
		d, _, err := s.W.Kernel.Deliveries.Get(t.Owner, p.Id)
		s.Require().NoError(err)
		s.Require().NoError(s.W.Kernel.Deliveries.Deliver(ctx, t.Id, d.Id, true))
		return d
	}
	sendable, late, unknown := never(), never(), never()
	backdate := func(id uuid.UUID, set string) {
		_, err := s.W.Pg.Owner.Exec(ctx, `BEGIN; SET LOCAL session_replication_role = replica;
			UPDATE mandate.deliveries SET `+set+` WHERE id = '`+id.String()+`'; COMMIT;`)
		s.Require().NoError(err)
	}
	// Past sending again by a second: final.
	backdate(late.Id, `not_after = now() + interval '14 seconds'`)
	// An outcome unknown, not yet to be settled.
	backdate(unknown.Id, `status = 'unknown', not_after = now() + interval '1 minute'`)

	now := time.Now()
	o, err := s.W.Kernel.Overview(t.Owner, now.Add(-time.Hour), now.Add(time.Hour))
	s.Require().NoError(err)
	var ids []uuid.UUID
	for _, a := range o.Attention {
		ids = append(ids, a.ProposalId)
	}
	s.Require().ElementsMatch([]uuid.UUID{sendable.ProposalId, unknown.ProposalId}, ids, "the one past sending again is not to follow up")
	s.Require().EqualValues(2, o.AttentionTotal)
	groups := map[string]pgmandate.AttentionGroup{}
	for _, g := range o.Groups {
		groups[g.Kind+"/"+g.NextStep] = g
	}
	s.Require().EqualValues(1, groups["delivery_not_sent/send_again"].Count)
	for _, g := range o.Groups {
		s.Require().Equal("127.0.0.1:1", g.Host, "the host only, never the user and password in the address")
	}
	for _, a := range o.Attention {
		s.Require().Equal("127.0.0.1:1", a.Host)
		s.Require().NotContains(a.Text, "s3cret")
	}
	s.Require().EqualValues(1, groups["delivery_not_sent/"].Count, "past sending again: what went wrong, nothing left to do")
	s.Require().EqualValues(1, groups["delivery_unknown/settle"].Count)
	s.Require().Zero(groups["delivery_unknown/settle"].Ready, "not yet: the receiver may still carry it out")
	for _, a := range o.Attention {
		if a.Kind == "delivery_unknown" {
			s.Require().Equal("settle", a.NextStep)
			s.Require().True(a.Until.After(time.Now()), "it says from when it may be settled")
		}
	}

	// Once the receiver can no longer carry it out, it may be settled now.
	backdate(unknown.Id, `not_after = now() - interval '6 minutes'`)
	o, err = s.W.Kernel.Overview(t.Owner, now.Add(-time.Hour), now.Add(time.Hour))
	s.Require().NoError(err)
	for _, g := range o.Groups {
		if g.Kind == "delivery_unknown" {
			s.Require().EqualValues(1, g.Ready)
		}
	}

	// The inbox's Follow up lists the same, and History can show the rest.
	listed := func(delivery string) []uuid.UUID {
		list, err := s.W.Kernel.Proposals.List(t.Reviewer, proposals.Filter{Delivery: delivery})
		s.Require().NoError(err)
		var out []uuid.UUID
		for _, p := range list {
			out = append(out, p.Id)
		}
		return out
	}
	s.Require().ElementsMatch([]uuid.UUID{sendable.ProposalId, unknown.ProposalId}, listed("follow_up"))
	s.Require().Equal([]uuid.UUID{late.ProposalId}, listed("not_sent"), "never sent and past sending again")
	s.Require().Equal([]uuid.UUID{unknown.ProposalId}, listed("unknown"))
	s.Require().Empty(listed("refused"))
	_, err = s.W.Kernel.Proposals.List(t.Reviewer, proposals.Filter{Delivery: "stuck"})
	s.Require().Equal(fault.InvalidArgument, fault.CodeOf(err))

	// The alert counts the same: the unknown outcome and the one that may be
	// sent again, not the one past it.
	var stuck float64
	s.Require().NoError(s.W.Pg.App.QueryRow(ctx, `SELECT coalesce(sum(value), 0) FROM mandate.health_counts()
		WHERE metric = 'deliveries_stuck' AND tenant_id = $1`, t.Id).Scan(&stuck))
	s.Require().EqualValues(2, stuck)
}
