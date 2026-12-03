package pgmandate_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

// ExplainSuite runs with jobs, so that executions run, as on a server.
type ExplainSuite struct {
	IntegrationSuite
}

func TestExplainSuite(t *testing.T) {
	suite.Run(t, &ExplainSuite{IntegrationSuite{WithJobs: true}})
}

func find(list []pgmandate.ExplainedAction, key string) pgmandate.ExplainedAction {
	for _, x := range list {
		if x.Action == key {
			return x
		}
	}
	return pgmandate.ExplainedAction{}
}

// What an agent may do without a person, action by action: the same answer
// the agent's list_actions gives, for the owner, with the mandates that
// cover each action and the budget left.
func (s *ExplainSuite) Test_WhatAnAgentMayDoWithoutAPerson() {
	t := s.W.NewTenant(s.T(), "Acme")
	trial := s.W.DryRunAgent(s.T(), t)
	m, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &t.AgentId, Actions: []string{"test.*"}, MaxRisk: mandates.RiskLow,
		BudgetCount: 1, PolicyRef: "P-1", Days: 30})
	s.Require().NoError(err)
	_, err = s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &t.AgentId, Actions: []string{"test.medium"}, MaxRisk: mandates.RiskMedium,
		BudgetCount: 5, PolicyRef: "P-2", Days: 30, Condition: `payload.amount <= 10`})
	s.Require().NoError(err)

	all, err := s.W.Kernel.Explain(t.Owner, nil)
	s.Require().NoError(err)
	s.Require().Len(all, 2, "both agents, live and in dry run")
	explained, err := s.W.Kernel.Explain(t.Owner, &t.AgentId)
	s.Require().NoError(err)
	s.Require().Len(explained, 1)
	e := explained[0]
	s.Require().Equal(t.AgentId, e.Agent.Id)
	s.Require().False(e.DryRun)

	low := find(e.Actions, "test.low")
	s.Require().True(low.Autonomy.Autonomous)
	s.Require().False(low.Autonomy.Conditional)
	s.Require().Equal("Runs without a person, up to low risk, within the mandate's budget.", low.Text)
	s.Require().Len(low.Mandates, 1)
	s.Require().Equal(m.Id, low.Mandates[0].Mandate.Id)
	s.Require().EqualValues(1, low.Mandates[0].Remaining)

	medium := find(e.Actions, "test.medium")
	s.Require().True(medium.Autonomy.Autonomous)
	s.Require().True(medium.Autonomy.Conditional, "only the mandate with a condition allows medium risk")
	s.Require().Contains(medium.Text, "Only when the payload meets a mandate's condition")
	s.Require().Len(medium.Mandates, 2)

	s.Require().Equal("A person always decides it.", find(e.Actions, "test.manual").Text)
	s.Require().Equal(proposals.FamilyPersonDecides, find(e.Actions, "test.high").Autonomy.Family)
	none := find(e.Actions, "tickets.create")
	s.Require().Equal(mandates.SkipNoMandate, none.Autonomy.Why)
	s.Require().Equal("A person decides: no mandate covers it for this agent.", none.Text)

	// Once the budget is spent, it says so.
	p, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{Rationale: "Why.", IdempotencyKey: uuid.NewString(), Action: "test.low", Title: "Low", Payload: json.RawMessage(`{}`)})
	s.Require().NoError(err)
	s.Require().Eventually(func() bool {
		got, err := s.W.Kernel.Proposals.Get(t.Owner, p.Id)
		return err == nil && got.Status == proposals.StatusExecuted
	}, 10*time.Second, 20*time.Millisecond, "carried out under the mandate")
	explained, err = s.W.Kernel.Explain(t.Owner, &t.AgentId)
	s.Require().NoError(err)
	low = find(explained[0].Actions, "test.low")
	s.Require().True(low.BudgetSpent)
	s.Require().Zero(low.Mandates[0].Remaining)
	s.Require().Contains(low.Text, "The budget is spent this month")

	s.Require().Empty(explained[0].NotJudged, "this process has the code of every builtin action")
	_, err = s.W.Kernel.Actions.Define(t.Owner, actions.Input{Key: "host.only", Description: "code in the host", Risk: mandates.RiskLow, MayExecute: true,
		Connector: actions.ConnectorBuiltin})
	s.Require().NoError(err)
	explained, err = s.W.Kernel.Explain(t.Owner, &t.AgentId)
	s.Require().NoError(err)
	s.Require().Equal([]string{"host.only"}, explained[0].NotJudged, "a builtin action whose code this process lacks is named, not judged")

	// The agent in dry run carries nothing out, whatever its actions say.
	dry, err := s.W.Kernel.Explain(t.Owner, &trial.Id)
	s.Require().NoError(err)
	s.Require().True(dry[0].DryRun)

	// A revoked agent, or one that is not there, is said to be so.
	s.Require().NoError(s.W.Kernel.Agents.Revoke(t.Owner, trial.Id))
	_, err = s.W.Kernel.Explain(t.Owner, &trial.Id)
	s.Require().Equal(fault.FailedPrecondition, fault.CodeOf(err))
	s.Require().ErrorContains(err, "the agent is revoked")
	all, err = s.W.Kernel.Explain(t.Owner, nil)
	s.Require().NoError(err)
	s.Require().Len(all, 1, "every agent means every agent not revoked")

	// Another tenant's agent is not there.
	other := s.W.NewTenant(s.T(), "Other")
	_, err = s.W.Kernel.Explain(other.Owner, &t.AgentId)
	s.Require().Equal(fault.NotFound, fault.CodeOf(err))
}

// An action's cap per key is said with what runs, and a mandate whose
// window is full is told apart from one whose month is spent
// (docs/design-limits-per-key.md).
func (s *ExplainSuite) Test_ItSaysTheCapAndAFullWindow() {
	t := s.W.NewTenant(s.T(), "Acme")
	_, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{
		Key: "test.low", Description: "low risk, per customer", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorBuiltin,
		Schema:   json.RawMessage(`{"type":"object","required":["customer_id"],"properties":{"customer_id":{"type":"integer"}}}`),
		KeyField: "customer_id", PerKey: &mandates.AtMost{Count: 2, WindowSeconds: 90 * 86400},
	})
	s.Require().NoError(err)
	m, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &t.AgentId, Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow,
		BudgetCount: 10, PolicyRef: "P-1", Days: 30, AtMost: []mandates.AtMost{{Count: 1, WindowSeconds: 3600}}})
	s.Require().NoError(err)

	explained, err := s.W.Kernel.Explain(t.Owner, &t.AgentId)
	s.Require().NoError(err)
	low := find(explained[0].Actions, "test.low")
	s.Require().Equal("Runs without a person, up to low risk, within the mandate's budget. At most 2 for one customer_id within 90d; past that, the next for it waits for a person.", low.Text)
	s.Require().Equal("customer_id", low.KeyField)
	s.Require().Equal(&mandates.AtMost{Count: 2, WindowSeconds: 90 * 86400}, low.PerKey)
	s.Require().False(low.BudgetSpent)
	s.Require().False(low.WindowFull)
	s.Require().Equal([]int64{0}, low.Mandates[0].Within)
	s.Require().Nil(find(explained[0].Actions, "test.medium").PerKey, "another action has no cap")

	p, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{Rationale: "Why.", IdempotencyKey: uuid.NewString(), Action: "test.low", Title: "Low", Payload: json.RawMessage(`{"customer_id":7}`)})
	s.Require().NoError(err)
	s.Require().Eventually(func() bool {
		got, err := s.W.Kernel.Proposals.Get(t.Owner, p.Id)
		return err == nil && got.Status == proposals.StatusExecuted
	}, 10*time.Second, 20*time.Millisecond, "carried out under the mandate")
	explained, err = s.W.Kernel.Explain(t.Owner, &t.AgentId)
	s.Require().NoError(err)
	low = find(explained[0].Actions, "test.low")
	s.Require().True(low.BudgetSpent, "nothing of it runs now")
	s.Require().True(low.WindowFull, "and the month is not why")
	s.Require().EqualValues(9, low.Mandates[0].Remaining)
	s.Require().Equal(m.Id, low.Mandates[0].Mandate.Id)
	s.Require().Equal([]int64{1}, low.Mandates[0].Within)
	s.Require().Contains(low.Text, "A mandate has allowed as many as it may within its window, so a person decides until the window has room again.")
	s.Require().NotContains(low.Text, "The budget is spent this month")
}
