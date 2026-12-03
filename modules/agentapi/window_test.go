package agentapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	agentv1 "github.com/andreas-lindfalk/pgmandate/gen/go/mandate/agent/v1"
	"github.com/andreas-lindfalk/pgmandate/gen/go/mandate/agent/v1/agentv1connect"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
)

// WindowSuite runs with jobs, so that executions run, as on a server: what
// list_actions says while a mandate's window is full, and what an agent
// reads of an execution under a cap (docs/design-limits-per-key.md).
type WindowSuite struct {
	IntegrationSuite
}

func TestWindowSuite(t *testing.T) {
	suite.Run(t, &WindowSuite{IntegrationSuite{WithJobs: true}})
}

// A mandate whose window is full is not said to run, though its month has
// room; and the history an agent reads of an execution under a cap does
// not say how many were carried out for the key, which the log does.
func (s *WindowSuite) Test_AFullWindowIsSaidAndTheCountPerKeyIsNot() {
	t := s.W.NewTenant(s.T(), "Acme")
	client := agentv1connect.NewAgentServiceClient(&http.Client{Transport: bearer{token: t.Token}}, s.Http.URL, connect.WithProtoJSON())
	_, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{
		Key: "test.low", Description: "refund", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorBuiltin,
		Schema:   json.RawMessage(`{"type":"object","required":["customer_id"],"properties":{"customer_id":{"type":"string","pattern":"^C-[0-9]+$"}}}`),
		KeyField: "customer_id", PerKey: &mandates.AtMost{Count: 5, WindowSeconds: 90 * 86400},
	})
	s.Require().NoError(err)
	_, err = s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &t.AgentId, Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow,
		BudgetCount: 10, PolicyRef: "P-1", Days: 30, AtMost: []mandates.AtMost{{Count: 2, WindowSeconds: 3600}}})
	s.Require().NoError(err)
	said := func(remaining int) string {
		listed, err := client.ListActions(context.Background(), &agentv1.ListActionsRequest{})
		s.Require().NoError(err)
		for _, a := range listed.GetActions() {
			if a.GetKey() == "test.low" {
				s.Require().EqualValues(remaining, a.GetMandates()[0].GetRemaining(), "the month's budget is said as it is")
				s.Require().Equal([]string{"2 in 1h"}, a.GetMandates()[0].GetAtMost())
				return a.GetAutonomy()
			}
		}
		s.FailNow("test.low is not listed")
		return ""
	}
	carry := func() uuid.UUID {
		p, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{
			Action: "test.low", Title: "Refund", Payload: json.RawMessage(`{"customer_id":"C-1"}`), IdempotencyKey: uuid.NewString(), Rationale: "Lost.",
		})
		s.Require().NoError(err)
		s.Require().Eventually(func() bool {
			got, err := s.W.Kernel.Proposals.Get(t.Owner, p.Id)
			return err == nil && got.Status == proposals.StatusExecuted
		}, 10*time.Second, 20*time.Millisecond, "carried out under the mandate")
		return p.Id
	}
	s.Require().Contains(said(10), "carried out without a person")
	s.Require().NotContains(said(10), "a person decides until")

	first := carry()
	s.Require().NotContains(said(9), "a person decides until", "one of two within the hour")
	second := carry()
	full := said(8)
	s.Require().Contains(full, "has allowed as many as it may within a window of time, so a person decides until the window has room again")
	s.Require().NotContains(full, "spent this month", "eight are left in the month")

	// The second was the second for C-1: the log says so, and the agent's
	// view of the log does not.
	inLog, err := s.W.Kernel.Proposals.History(t.Owner, second)
	s.Require().NoError(err)
	logged := false
	for _, e := range inLog {
		if e.Type == "proposal.executed" {
			logged = true
			s.Require().Contains(string(e.Payload), `"perKey"`)
		}
	}
	s.Require().True(logged)
	for _, id := range []uuid.UUID{first, second} {
		got, err := client.GetProposal(context.Background(), &agentv1.GetProposalRequest{ProposalId: id.String()})
		s.Require().NoError(err)
		s.Require().Equal("executed", got.GetProposal().GetStatus())
		seen := false
		for _, e := range got.GetHistory() {
			s.Require().NotContains(e.GetPayloadJson(), "perKey", e.GetType())
			if e.GetType() == "proposal.executed" {
				seen = true
				s.Require().Contains(e.GetPayloadJson(), `"budgets"`, "the rest of the basis is there")
			}
		}
		s.Require().True(seen)
	}
}
