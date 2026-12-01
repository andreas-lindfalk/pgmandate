package agentapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/suite"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/andreas-lindfalk/pgmandate/gen/go/mandate/agent/v1"
	"github.com/andreas-lindfalk/pgmandate/gen/go/mandate/agent/v1/agentv1connect"
	"github.com/andreas-lindfalk/pgmandate/internal/testfix"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/agentapi"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// What an agent sees of facts (docs/design-facts.md): it may ask for them
// as of a past time in a dry run, and reads whether its proposal's facts
// were attested, failed or are being checked, and that its claims
// disagree, never which, nor the facts themselves.
type FactsSuite struct {
	IntegrationSuite
}

func TestFactsSuite(t *testing.T) {
	suite.Run(t, new(FactsSuite))
}

func (s *FactsSuite) client(token string) agentv1connect.AgentServiceClient {
	return agentv1connect.NewAgentServiceClient(&http.Client{Transport: bearer{token: token}}, s.Http.URL, connect.WithProtoJSON())
}

func (s *FactsSuite) define(t testfix.Tenant) *testfix.Checker {
	s.T().Helper()
	checker := testfix.NewChecker(s.T(), 1)
	defined, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{
		Key: "test.low", Description: "refund", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorBuiltin,
		Schema: json.RawMessage(`{"type":"object","properties":{"amount":{"type":"number"}}}`), FactsSchema: json.RawMessage(`{"type":"object"}`),
		CheckUrl: checker.Server.URL, FactKeys: []string{checker.Public}, FactPairs: []mandates.Pair{{Claim: "amount", Fact: "amount_paid"}},
	})
	s.Require().NoError(err)
	checker.Trust(s.T(), defined.CheckAudience, t.Id)
	return checker
}

func (s *FactsSuite) propose(token, key, payload string, asOf *time.Time) (*agentv1.Proposal, error) {
	req := &agentv1.ProposeRequest{Action: "test.low", Title: "Refund", PayloadJson: payload, IdempotencyKey: key, Rationale: "Lost."}
	if asOf != nil {
		req.AsOf = timestamppb.New(*asOf)
	}
	resp, err := s.client(token).Propose(context.Background(), req)
	if err != nil {
		return nil, err
	}
	return resp.GetProposal(), nil
}

func (s *FactsSuite) get(token, id string) *agentv1.GetProposalResponse {
	s.T().Helper()
	resp, err := s.client(token).GetProposal(context.Background(), &agentv1.GetProposalRequest{ProposalId: id})
	s.Require().NoError(err)
	return resp
}

func (s *FactsSuite) Test_AnAgentReadsTheFactsStateNeverTheFacts() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := s.define(t)
	_, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &t.AgentId, Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 10, PolicyRef: "P", Days: 30})
	s.Require().NoError(err)

	p, err := s.propose(t.Token, "run:1", `{"amount":40}`, nil)
	s.Require().NoError(err)
	s.Require().Equal(agentapi.FactsChecking, p.GetFacts(), "without a queue, nothing has checked it yet")

	checker.Facts(map[string]any{"amount_paid": 4000})
	_, made, err := s.W.Kernel.CheckFacts(context.Background(), t.Id, uuidOf(s, p.GetProposalId()))
	s.Require().NoError(err)
	s.Require().True(made)
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, uuidOf(s, p.GetProposalId())))
	read := s.get(t.Token, p.GetProposalId())
	s.Require().Equal(agentapi.FactsAttested, read.GetProposal().GetFacts())
	s.Require().Equal(proposals.SkipFactsMismatch, read.GetProposal().GetSkipped())
	s.Require().Contains(read.GetProposal().GetOutcome(), "differs from what the system that holds the data says")
	// Neither the facts, nor which claim disagreed, reach the agent: not in
	// the proposal, not in its history.
	answer, err := protojson.Marshal(read)
	s.Require().NoError(err)
	s.Require().NotContains(string(answer), "amount_paid")
	s.Require().NotContains(string(answer), "4000")

	// A refusal reads as failed: the checker's reason is for people.
	checker.Answer(func(context.Context, sign.Check) (any, any, error) {
		return nil, map[string]any{"code": "no_such_order_secret"}, nil
	})
	refused, err := s.propose(t.Token, "run:2", `{"amount":40}`, nil)
	s.Require().NoError(err)
	_, _, err = s.W.Kernel.CheckFacts(context.Background(), t.Id, uuidOf(s, refused.GetProposalId()))
	s.Require().NoError(err)
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, uuidOf(s, refused.GetProposalId())))
	read = s.get(t.Token, refused.GetProposalId())
	s.Require().Equal(agentapi.FactsFailed, read.GetProposal().GetFacts())
	s.Require().Equal(proposals.SkipFactsMissing, read.GetProposal().GetSkipped())
	answer, err = protojson.Marshal(read)
	s.Require().NoError(err)
	s.Require().NotContains(string(answer), "no_such_order_secret")

	listed, err := s.client(t.Token).ListProposals(context.Background(), &agentv1.ListProposalsRequest{})
	s.Require().NoError(err)
	states := map[string]string{}
	for _, l := range listed.GetProposals() {
		states[l.GetProposalId()] = l.GetFacts()
	}
	s.Require().Equal(map[string]string{p.GetProposalId(): agentapi.FactsAttested, refused.GetProposalId(): agentapi.FactsFailed}, states, "a list says the same")

	// Never checked, and its check's time is up: failed, not checking.
	late, err := s.propose(t.Token, "run:4", `{"amount":40}`, nil)
	s.Require().NoError(err)
	s.Require().Equal(agentapi.FactsChecking, late.GetFacts())
	tx, err := s.W.Pg.Owner.Begin(context.Background())
	s.Require().NoError(err)
	_, err = tx.Exec(context.Background(), `SET LOCAL session_replication_role = replica`)
	s.Require().NoError(err)
	_, err = tx.Exec(context.Background(), `UPDATE mandate.proposals SET created_at = now() - interval '10 minutes' WHERE id = $1`, uuidOf(s, late.GetProposalId()))
	s.Require().NoError(err)
	s.Require().NoError(tx.Commit(context.Background()))
	s.Require().Equal(agentapi.FactsFailed, s.get(t.Token, late.GetProposalId()).GetProposal().GetFacts())

	// An action without a checker has no state.
	plain, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{Action: "test.medium", Title: "x", Payload: json.RawMessage(`{}`), IdempotencyKey: "run:3", Rationale: "x"})
	s.Require().NoError(err)
	s.Require().Empty(s.get(t.Token, plain.Id.String()).GetProposal().GetFacts())
}

// A dry run that replays a past case gives its cutoff, over HTTP and over
// MCP; a live agent may not.
func (s *FactsSuite) Test_ADryRunGivesTheTimeItReplays() {
	t := s.W.NewTenant(s.T(), "Acme")
	s.define(t)
	trial := s.W.DryRunAgent(s.T(), t)
	cutoff := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)

	_, err := s.propose(t.Token, "live:1", `{"amount":40}`, &cutoff)
	s.Require().Error(err)
	s.Require().Equal(connect.CodeInvalidArgument, connect.CodeOf(err))
	s.Require().Contains(err.Error(), "as_of is for a dry run")

	p, err := s.propose(trial.Token, "case:1", `{"amount":40}`, &cutoff)
	s.Require().NoError(err)
	s.Require().True(cutoff.Equal(p.GetAsOf().AsTime()))
	s.Require().Equal(agentapi.FactsChecking, p.GetFacts())

	client := sdk.NewClient(&sdk.Implementation{Name: "test agent", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), &sdk.StreamableClientTransport{
		Endpoint: s.Mcp.URL, HTTPClient: &http.Client{Transport: bearer{token: trial.Token}}, MaxRetries: -1,
	}, nil)
	s.Require().NoError(err)
	defer session.Close() //nolint:errcheck
	result, err := session.CallTool(context.Background(), &sdk.CallToolParams{Name: "propose", Arguments: map[string]any{
		"action": "test.low", "title": "Refund", "payload": map[string]any{"amount": 40}, "idempotency_key": "case:2", "rationale": "Replay.",
		"as_of": "2026-11-01T09:00:00Z",
	}})
	s.Require().NoError(err)
	s.Require().False(result.IsError, "%v", result.Content)
	text := result.Content[0].(*sdk.TextContent).Text
	s.Require().Contains(text, `"asOf":"2026-11-01T09:00:00Z"`)
	result, err = session.CallTool(context.Background(), &sdk.CallToolParams{Name: "propose", Arguments: map[string]any{
		"action": "test.low", "title": "Refund", "payload": map[string]any{"amount": 40}, "idempotency_key": "case:3", "rationale": "Replay.",
		"as_of": "the first of November",
	}})
	s.Require().NoError(err)
	s.Require().True(result.IsError, "%v", result.Content[0].(*sdk.TextContent).Text)
	s.Require().Contains(result.Content[0].(*sdk.TextContent).Text, "RFC 3339")
}

func uuidOf(s *FactsSuite, id string) uuid.UUID {
	s.T().Helper()
	parsed, err := uuid.Parse(id)
	s.Require().NoError(err)
	return parsed
}
