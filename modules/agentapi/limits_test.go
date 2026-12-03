package agentapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"
	"google.golang.org/protobuf/encoding/protojson"

	agentv1 "github.com/andreas-lindfalk/pgmandate/gen/go/mandate/agent/v1"
	"github.com/andreas-lindfalk/pgmandate/gen/go/mandate/agent/v1/agentv1connect"
	"github.com/andreas-lindfalk/pgmandate/internal/testfix"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
)

// What an agent is told of a proposal that waits on a limit
// (docs/design-limits-per-key.md): the reason, and not to propose it again,
// never when there is room again. What list_actions says of the limits is
// in queue_test.go, where executions run.
type LimitsSuite struct {
	IntegrationSuite
}

func TestLimitsSuite(t *testing.T) {
	suite.Run(t, new(LimitsSuite))
}

const (
	ninetyDays     = 90 * 24 * 60 * 60
	customerSchema = `{"type":"object","required":["customer_id"],"properties":{"customer_id":{"type":"string","pattern":"^C-[0-9]+$"}}}`
)

func (s *LimitsSuite) client(token string) agentv1connect.AgentServiceClient {
	return agentv1connect.NewAgentServiceClient(&http.Client{Transport: bearer{token: token}}, s.Http.URL, connect.WithProtoJSON())
}

// capped defines key for the tenant with customer_id as its key field and
// a cap of one per customer in 90 days.
func (s *LimitsSuite) capped(t testfix.Tenant, key, risk string) {
	s.T().Helper()
	_, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{
		Key: key, Description: "refund", Risk: risk, MayExecute: true, Connector: actions.ConnectorBuiltin,
		Schema: json.RawMessage(customerSchema), KeyField: "customer_id", PerKey: &mandates.AtMost{Count: 1, WindowSeconds: ninetyDays},
	})
	s.Require().NoError(err)
}

// carry proposes the action for a customer and runs its execution, as the
// queue would.
func (s *LimitsSuite) carry(t testfix.Tenant, action, customer string) uuid.UUID {
	s.T().Helper()
	p, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{
		Action: action, Title: "Refund", Payload: json.RawMessage(`{"customer_id":"` + customer + `"}`), IdempotencyKey: uuid.NewString(), Rationale: "Lost.",
	})
	s.Require().NoError(err)
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, p.Id))
	return p.Id
}

// read is a proposal as get_proposal and as list_proposals give it; the
// two must say the same of why it waits. answer is everything both said.
func (s *LimitsSuite) read(t testfix.Tenant, id uuid.UUID) (one *agentv1.Proposal, answer string) {
	s.T().Helper()
	got, err := s.client(t.Token).GetProposal(context.Background(), &agentv1.GetProposalRequest{ProposalId: id.String()})
	s.Require().NoError(err)
	listed, err := s.client(t.Token).ListProposals(context.Background(), &agentv1.ListProposalsRequest{Limit: 100})
	s.Require().NoError(err)
	found := false
	for _, inList := range listed.GetProposals() {
		if inList.GetProposalId() != id.String() {
			continue
		}
		found = true
		s.Require().Equal(got.GetProposal().GetStatus(), inList.GetStatus())
		s.Require().Equal(got.GetProposal().GetSkipped(), inList.GetSkipped())
		s.Require().Equal(got.GetProposal().GetOutcome(), inList.GetOutcome())
		s.Require().Equal(got.GetProposal().GetNext(), inList.GetNext())
	}
	s.Require().True(found, "the list holds it")
	first, err := protojson.Marshal(got)
	s.Require().NoError(err)
	second, err := protojson.Marshal(listed)
	s.Require().NoError(err)
	return got.GetProposal(), string(first) + string(second)
}

// The second proposal for a customer within the cap's window waits with
// key_limit_reached. The agent is told that, and not to propose it again;
// it is never told when the window has room, which a person is: that time
// says when something was last carried out for the key, by anyone.
func (s *LimitsSuite) Test_ACapPerKeyReachedSaysSoAndNotWhenItHasRoom() {
	t := s.W.NewTenant(s.T(), "Acme")
	s.capped(t, "test.low", mandates.RiskLow)
	_, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: nil, Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 10, PolicyRef: "P", Days: 30})
	s.Require().NoError(err)

	first, _ := s.read(t, s.carry(t, "test.low", "C-1"))
	s.Require().Equal(proposals.StatusExecuted, first.GetStatus())
	id := s.carry(t, "test.low", "C-1")
	second, answer := s.read(t, id)
	s.Require().Equal(proposals.StatusPending, second.GetStatus())
	s.Require().Equal(proposals.SkipKeyLimitReached, second.GetSkipped())
	s.Require().Equal("waits for a person: as many as this action allows without a person were already carried out for this proposal's key, the one its key field names, so a person must decide this one. Do not propose it again",
		second.GetOutcome(), "the reason, and nothing of a shared mandate: the cap is no mandate's count")
	s.Require().Contains(second.GetNext(), "Do not propose it again")
	s.Require().Empty(second.GetUnmet())

	// A person reads when the window next has room; no answer to the agent
	// holds that day, in the proposal, its history, the list or the actions.
	action, found, err := s.W.Kernel.Lookup(t.Owner, "test.low")
	s.Require().NoError(err)
	s.Require().True(found)
	stored, err := s.W.Kernel.Proposals.Get(t.Owner, id)
	s.Require().NoError(err)
	use, err := s.W.Kernel.Proposals.KeyUse(t.Owner, action, stored)
	s.Require().NoError(err)
	s.Require().NotNil(use)
	s.Require().EqualValues(1, use.CarriedOut)
	s.Require().NotNil(use.RoomAt, "a person is shown when the window has room")
	actionsListed, err := s.client(t.Token).ListActions(context.Background(), &agentv1.ListActionsRequest{})
	s.Require().NoError(err)
	listed, err := protojson.Marshal(actionsListed)
	s.Require().NoError(err)
	for _, day := range []string{use.RoomAt.UTC().Format("2006-01-02"), use.RoomAt.UTC().AddDate(0, 0, -1).Format("2006-01-02"), use.RoomAt.UTC().AddDate(0, 0, 1).Format("2006-01-02")} {
		s.Require().NotContains(answer+string(listed), day, "the agent is not told when the key's window has room")
	}
	s.Require().NotContains(answer+string(listed), "roomAt")
	s.Require().NotContains(answer+string(listed), "carriedOut")

	// Another customer's is carried out: the count is per key.
	other, _ := s.read(t, s.carry(t, "test.low", "C-2"))
	s.Require().Equal(proposals.StatusExecuted, other.GetStatus())
}

// A mandate's "at most" reached leaves the next proposal with
// limit_reached; a mandate every agent shares says that others count too.
func (s *LimitsSuite) Test_AMandatesAtMostReachedSaysSo() {
	t := s.W.NewTenant(s.T(), "Acme")
	_, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{
		Key: "test.low", Description: "refund", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorBuiltin, Schema: json.RawMessage(customerSchema),
	})
	s.Require().NoError(err)
	_, err = s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{
		Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 10, PolicyRef: "P", Days: 30,
		AtMost: []mandates.AtMost{{Count: 1, WindowSeconds: 3600}},
	})
	s.Require().NoError(err)

	first, _ := s.read(t, s.carry(t, "test.low", "C-1"))
	s.Require().Equal(proposals.StatusExecuted, first.GetStatus())
	second, _ := s.read(t, s.carry(t, "test.low", "C-2"))
	s.Require().Equal(proposals.StatusPending, second.GetStatus())
	s.Require().Equal(mandates.SkipLimitReached, second.GetSkipped())
	s.Require().Equal("waits for a person: your mandate has allowed as many as it may within a window of time, so a person must decide this one; it is a mandate every agent of the tenant shares, so their executions count too",
		second.GetOutcome())
	s.Require().Contains(second.GetNext(), "Do not propose it again")
}

// A proposal made before its action named a key field has no key, and
// waits with key_missing once the action caps what is carried out per key.
func (s *LimitsSuite) Test_AProposalWithoutAKeyUnderACapSaysSo() {
	t := s.W.NewTenant(s.T(), "Acme")
	_, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &t.AgentId, Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 10, PolicyRef: "P", Days: 30})
	s.Require().NoError(err)
	p, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{
		Action: "test.low", Title: "Refund", Payload: json.RawMessage(`{"customer_id":"C-1"}`), IdempotencyKey: uuid.NewString(), Rationale: "Lost.",
	})
	s.Require().NoError(err)
	s.capped(t, "test.low", mandates.RiskLow)
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, p.Id))

	waiting, _ := s.read(t, p.Id)
	s.Require().Equal(proposals.StatusPending, waiting.GetStatus())
	s.Require().Equal(proposals.SkipKeyMissing, waiting.GetSkipped())
	s.Require().Equal("waits for a person: this action counts what is carried out per key, and this proposal has no key it can count by, so a person must decide it", waiting.GetOutcome())
	s.Require().Contains(waiting.GetNext(), "Do not propose it again")
}
