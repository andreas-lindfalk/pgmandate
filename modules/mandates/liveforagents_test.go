package mandates_test

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/modules/agents"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
)

// The live mandates of many agents, read in one query for an export: a
// mandate for every agent counts for each, one for an agent only for it,
// and what is revoked for none.
type LiveForAgentsSuite struct {
	IntegrationSuite
}

func TestLiveForAgentsSuite(t *testing.T) {
	suite.Run(t, new(LiveForAgentsSuite))
}

func (s *LiveForAgentsSuite) Test_EachAgentGetsItsOwnAndTheSharedMandates() {
	t := s.W.NewTenant(s.T(), "Acme")
	other, err := s.W.Kernel.Agents.Create(t.Owner, "other-bot", "", agents.ModeLive)
	s.Require().NoError(err)
	grant := func(agentId *uuid.UUID, condition string) mandates.Mandate {
		m, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: agentId, Actions: []string{"test.*"}, MaxRisk: mandates.RiskLow, BudgetCount: 5, PolicyRef: "P", Days: 30, Condition: condition})
		s.Require().NoError(err)
		return m
	}
	shared := grant(nil, `payload.amount <= 10`)
	mine := grant(&t.AgentId, `payload.amount <= 20`)
	theirs := grant(&other.Id, `payload.amount <= 30`)
	revoked := grant(&t.AgentId, `payload.amount <= 40`)
	s.Require().NoError(s.W.Kernel.Mandates.Revoke(t.Owner, revoked.Id))

	ids := func(list []mandates.Mandate) []uuid.UUID {
		out := []uuid.UUID{}
		for _, m := range list {
			out = append(out, m.Id)
		}
		return out
	}
	live, err := s.W.Kernel.Mandates.LiveForAgents(t.Owner, []uuid.UUID{t.AgentId, other.Id, t.AgentId})
	s.Require().NoError(err)
	s.Require().Len(live, 2)
	s.Require().ElementsMatch([]uuid.UUID{shared.Id, mine.Id}, ids(live[t.AgentId]))
	s.Require().ElementsMatch([]uuid.UUID{shared.Id, theirs.Id}, ids(live[other.Id]))

	// The same answer as asking for one agent at a time.
	payload := json.RawMessage(`{"amount":50}`)
	for _, agentId := range []uuid.UUID{t.AgentId, other.Id} {
		one, err := s.W.Kernel.Mandates.Unmet(t.Owner, agentId, "test.low", mandates.RiskLow, payload)
		s.Require().NoError(err)
		s.Require().ElementsMatch(one, mandates.UnmetIn(live[agentId], "test.low", mandates.RiskLow, payload))
		s.Require().Len(one, 2)
	}

	none, err := s.W.Kernel.Mandates.LiveForAgents(t.Owner, nil)
	s.Require().NoError(err)
	s.Require().Empty(none)
}
