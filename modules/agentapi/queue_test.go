package agentapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/suite"
	"google.golang.org/protobuf/encoding/protojson"

	agentv1 "github.com/andreas-lindfalk/pgmandate/gen/go/mandate/agent/v1"
	"github.com/andreas-lindfalk/pgmandate/gen/go/mandate/agent/v1/agentv1connect"
	"github.com/andreas-lindfalk/pgmandate/internal/testfix"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/agentapi"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// QueueSuite is the agent contract on a kernel whose queue runs, as on a
// server: checks and executions happen on their own while an agent waits.
// It holds what a read with wait_seconds ends on, and what list_actions
// says can be carried out without a person.
type QueueSuite struct {
	IntegrationSuite
}

func TestQueueSuite(t *testing.T) {
	suite.Run(t, &QueueSuite{IntegrationSuite: IntegrationSuite{WithJobs: true}})
}

const (
	// held is how long a test's checker holds its answer after a read
	// began, and longWait the wait_seconds of that read: a read that ends
	// when the answer comes takes about held, never near longWait.
	held     = 500 * time.Millisecond
	longWait = 50
	// soon bounds "well before the wait is up", with room for a loaded
	// machine's queue.
	soon = 20 * time.Second
	// atOnce bounds a read that has nothing to wait for.
	atOnce = 5 * time.Second
)

func (s *QueueSuite) client(token string) agentv1connect.AgentServiceClient {
	return agentv1connect.NewAgentServiceClient(&http.Client{Transport: bearer{token: token}}, s.Http.URL, connect.WithProtoJSON())
}

// checked defines key for the tenant with a checker that holds every
// answer until release is called, and then answers with the facts. The
// payload's amount is paired with the fact amount_paid, so facts that
// differ leave a proposal with facts_mismatch.
func (s *QueueSuite) checked(t testfix.Tenant, key, risk string, facts map[string]any) (checker *testfix.Checker, release func()) {
	s.T().Helper()
	checker = testfix.NewChecker(s.T(), 1)
	defined, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{
		Key: key, Description: "refund", Risk: risk, MayExecute: true, Connector: actions.ConnectorBuiltin,
		Schema: json.RawMessage(`{"type":"object","properties":{"amount":{"type":"number"}}}`), FactsSchema: json.RawMessage(`{"type":"object"}`),
		CheckUrl: checker.Server.URL, FactKeys: []string{checker.Public}, FactPairs: []mandates.Pair{{Claim: "amount", Fact: "amount_paid"}},
	})
	s.Require().NoError(err)
	checker.Trust(s.T(), defined.CheckAudience, t.Id)
	gate := make(chan struct{})
	checker.Answer(func(ctx context.Context, _ sign.Check) (any, any, error) {
		select {
		case <-gate:
			return facts, nil, nil
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	})
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	// Before the checker's server closes, which waits for its requests.
	s.T().Cleanup(release)
	return checker, release
}

// proposeHeld proposes the action as the agent in ctx and returns once the
// checker holds its check: nothing has said yet why the proposal waits.
func (s *QueueSuite) proposeHeld(ctx context.Context, checker *testfix.Checker, action string) uuid.UUID {
	s.T().Helper()
	p, _, err := s.W.Kernel.Proposals.Propose(ctx, proposals.Input{
		Action: action, Title: "Refund", Payload: json.RawMessage(`{"amount":40}`), IdempotencyKey: uuid.NewString(), Rationale: "Lost.",
	})
	s.Require().NoError(err)
	s.Require().Eventually(func() bool { return checker.Calls.Load() >= 1 }, soon, 20*time.Millisecond, "the check reaches the checker")
	return p.Id
}

// read is get_proposal with wait_seconds, and how long it took.
func (s *QueueSuite) read(token string, id uuid.UUID, waitSeconds int32) (*agentv1.Proposal, time.Duration) {
	s.T().Helper()
	started := time.Now()
	resp, err := s.client(token).GetProposal(context.Background(), &agentv1.GetProposalRequest{ProposalId: id.String(), WaitSeconds: waitSeconds})
	s.Require().NoError(err)
	return resp.GetProposal(), time.Since(started)
}

// readWhile is read, with then run once the read has been under way for
// held: the read began before whatever then brings about.
func (s *QueueSuite) readWhile(token string, id uuid.UUID, then func()) (*agentv1.Proposal, time.Duration) {
	s.T().Helper()
	timer := time.AfterFunc(held, then)
	defer timer.Stop()
	p, took := s.read(token, id, longWait)
	// The timer was set a moment before the read began.
	s.Require().GreaterOrEqual(took, held/2, "the read waited: it did not answer at once")
	s.Require().Less(took, soon, "it ended when the answer came, well before the %d seconds it was given", longWait)
	return p, took
}

// A read that starts before anything has said why the proposal waits ends
// when the reason is recorded, here once the checker has answered and the
// execution found the facts to differ. A read that starts after that waits
// for a decision, as it always has.
func (s *QueueSuite) Test_AReadEndsWhenTheReasonIsRecordedAndTheNextWaitsForADecision() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker, release := s.checked(t, "test.low", mandates.RiskLow, map[string]any{"amount_paid": 4000})
	_, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &t.AgentId, Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 10, PolicyRef: "P", Days: 30})
	s.Require().NoError(err)
	id := s.proposeHeld(t.Agent, checker, "test.low")

	before, _ := s.read(t.Token, id, 0)
	s.Require().Equal(proposals.StatusPending, before.GetStatus())
	s.Require().Empty(before.GetSkipped(), "nothing says yet why it waits")
	s.Require().Equal(agentapi.FactsChecking, before.GetFacts())
	s.Require().Contains(before.GetNext(), "while it is not yet known why it waits, as when facts says checking, it answers as soon as that is known")

	told, _ := s.readWhile(t.Token, id, release)
	s.Require().Equal(proposals.StatusPending, told.GetStatus())
	s.Require().Equal(proposals.SkipFactsMismatch, told.GetSkipped(), "the read ended on the reason")
	s.Require().Equal(agentapi.FactsAttested, told.GetFacts())
	s.Require().Contains(told.GetOutcome(), "differs from what the system that holds the data says")

	// With the reason known, a read waits for a decision: its whole wait
	// when none comes, and until the decision when one does.
	still, took := s.read(t.Token, id, 1)
	s.Require().Equal(proposals.StatusPending, still.GetStatus())
	s.Require().GreaterOrEqual(took, time.Second, "it waited for a decision that did not come")
	rejected := make(chan error, 1)
	decided, _ := s.readWhile(t.Token, id, func() {
		_, err := s.W.Kernel.Proposals.RejectWith(t.Owner, id, "not today", "needs_info")
		rejected <- err
	})
	s.Require().NoError(<-rejected)
	s.Require().Equal(proposals.StatusRejected, decided.GetStatus(), "the read ended on the decision")
}

// A read that starts before the answer ends at a decision too: a mandate
// allowing the proposal once its facts are in.
func (s *QueueSuite) Test_AReadEndsWhenAMandateAllowsIt() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker, release := s.checked(t, "test.low", mandates.RiskLow, map[string]any{"amount_paid": 40})
	_, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &t.AgentId, Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 10, PolicyRef: "P", Days: 30})
	s.Require().NoError(err)
	id := s.proposeHeld(t.Agent, checker, "test.low")

	allowed, _ := s.readWhile(t.Token, id, release)
	s.Require().Equal(proposals.StatusExecuted, allowed.GetStatus())
	s.Require().Equal(agentapi.FactsAttested, allowed.GetFacts())
}

// A proposal no mandate could allow is never tried, so no reason is ever
// recorded for it: what rules it out is known at once. A read that starts
// while its facts are checked ends when the check does; one that starts
// after waits for a decision.
func (s *QueueSuite) Test_AReadOfAProposalNoMandateCouldAllowEndsWhenItsFactsAreIn() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker, release := s.checked(t, "test.high", mandates.RiskHigh, map[string]any{"amount_paid": 40})
	id := s.proposeHeld(t.Agent, checker, "test.high")

	before, _ := s.read(t.Token, id, 0)
	s.Require().Equal(mandates.SkipRiskAbove, before.GetSkipped(), "why it waits is known from the action")
	s.Require().Equal(agentapi.FactsChecking, before.GetFacts())

	told, _ := s.readWhile(t.Token, id, release)
	s.Require().Equal(proposals.StatusPending, told.GetStatus())
	s.Require().Equal(mandates.SkipRiskAbove, told.GetSkipped())
	s.Require().Equal(agentapi.FactsAttested, told.GetFacts(), "the read ended when the facts were in")

	still, took := s.read(t.Token, id, 1)
	s.Require().Equal(proposals.StatusPending, still.GetStatus())
	s.Require().GreaterOrEqual(took, time.Second, "with nothing more to come, it waits for a decision")
}

// Nobody decides a dry run, so its read waits only for its answer: that a
// mandate would allow it, or the reason a person would have decided it. A
// read that starts before the answer ends when it comes; one that starts
// after returns at once, whatever wait it was given.
func (s *QueueSuite) Test_ADryRunsReadWaitsForItsAnswer() {
	t := s.W.NewTenant(s.T(), "Acme")
	trial := s.W.DryRunAgent(s.T(), t)
	_, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &trial.Id, Actions: []string{"test.low", "test.medium"}, MaxRisk: mandates.RiskMedium, BudgetCount: 10, PolicyRef: "P", Days: 30})
	s.Require().NoError(err)

	// Would allow.
	checker, release := s.checked(t, "test.low", mandates.RiskLow, map[string]any{"amount_paid": 40})
	id := s.proposeHeld(trial.Agent, checker, "test.low")
	before, took := s.read(trial.Token, id, 0)
	s.Require().Less(took, atOnce)
	s.Require().Equal(proposals.StatusPending, before.GetStatus())
	s.Require().Empty(before.GetSkipped())
	allowed, _ := s.readWhile(trial.Token, id, release)
	s.Require().Equal(proposals.StatusWouldAllow, allowed.GetStatus(), "the read ended on the answer")
	s.Require().True(allowed.GetDryRun())
	again, took := s.read(trial.Token, id, longWait)
	s.Require().Equal(proposals.StatusWouldAllow, again.GetStatus())
	s.Require().Less(took, atOnce, "it has its answer")

	// A recorded reason. Another action, so that its checker is another.
	mismatching, releaseMismatch := s.checked(t, "test.medium", mandates.RiskMedium, map[string]any{"amount_paid": 4000})
	id = s.proposeHeld(trial.Agent, mismatching, "test.medium")
	waits, _ := s.readWhile(trial.Token, id, releaseMismatch)
	s.Require().Equal(proposals.StatusPending, waits.GetStatus())
	s.Require().Equal(proposals.SkipFactsMismatch, waits.GetSkipped(), "the read ended on the reason")
	s.Require().Contains(waits.GetOutcome(), "dry run: a person would have decided it")
	s.Require().NotContains(waits.GetNext(), "Do it yourself", "a read never tells a dry run's agent to act")
	again, took = s.read(trial.Token, id, longWait)
	s.Require().Equal(proposals.SkipFactsMismatch, again.GetSkipped())
	s.Require().Less(took, atOnce, "it has its answer, and nobody decides a dry run")

	// One no mandate could allow, without facts: nothing is to come.
	manual, _, err := s.W.Kernel.Proposals.Propose(trial.Agent, proposals.Input{Action: "test.manual", Title: "T", Payload: json.RawMessage(`{}`), IdempotencyKey: uuid.NewString(), Rationale: "Why."})
	s.Require().NoError(err)
	never, took := s.read(trial.Token, manual.Id, longWait)
	s.Require().Equal(proposals.SkipNotExecutable, never.GetSkipped())
	s.Require().Less(took, atOnce, "its answer is known from the action")
}

// The tool says what its wait ends on, where a model reads it.
func (s *QueueSuite) Test_TheToolSaysWhatTheWaitEndsOn() {
	t := s.W.NewTenant(s.T(), "Acme")
	client := sdk.NewClient(&sdk.Implementation{Name: "test agent", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), &sdk.StreamableClientTransport{
		Endpoint: s.Mcp.URL, HTTPClient: &http.Client{Transport: bearer{token: t.Token}}, MaxRetries: -1,
	}, nil)
	s.Require().NoError(err)
	defer session.Close() //nolint:errcheck
	tools, err := session.ListTools(context.Background(), nil)
	s.Require().NoError(err)
	found := false
	for _, tool := range tools.Tools {
		if tool.Name != "get_proposal" {
			continue
		}
		found = true
		s.Require().Contains(tool.Description, "With wait_seconds it waits once to be told why the proposal waits for a person, while that is not known yet, and after that for a decision.")
		schema, err := json.Marshal(tool.InputSchema)
		s.Require().NoError(err)
		s.Require().Contains(string(schema), "A call made while it is not yet known why the proposal waits, as while its facts are checked, answers when that is known or the proposal is decided, whichever comes first.")
		s.Require().Contains(string(schema), "A call made after that waits for a decision and its delivery.")
		s.Require().Contains(string(schema), "A dry run is never decided: a call for one waits only until a mandate would allow it or the reason is known, and answers at once after that")
	}
	s.Require().True(found)
	instructions := session.InitializeResult().Instructions
	s.Require().Contains(instructions, `read it once with get_proposal and wait_seconds: it answers as soon as the proposal is allowed or the reason is known`)
	s.Require().Contains(instructions, "A proposal that waits because a limit is reached (key_limit_reached, limit_reached or budget_spent) is for the person to decide: do not propose the same thing again under a new key to get it through.")
}

// list_actions names the key field, the cap and a mandate's "at most",
// over HTTP and over MCP, and says the cap in the action's autonomy.
func (s *QueueSuite) Test_ListActionsNamesTheKeyTheCapAndAMandatesAtMost() {
	t := s.W.NewTenant(s.T(), "Acme")
	_, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{
		Key: "test.low", Description: "refund", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorBuiltin,
		Schema: json.RawMessage(customerSchema), KeyField: "customer_id", PerKey: &mandates.AtMost{Count: 1, WindowSeconds: ninetyDays},
	})
	s.Require().NoError(err)
	_, err = s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{
		AgentId: &t.AgentId, Actions: []string{"test.low", "test.medium"}, MaxRisk: mandates.RiskMedium, BudgetCount: 200, PolicyRef: "P", Days: 30,
		AtMost: []mandates.AtMost{{Count: 20, WindowSeconds: 3600}, {Count: 100, WindowSeconds: 86400}},
	})
	s.Require().NoError(err)

	overHttp, err := s.client(t.Token).ListActions(context.Background(), &agentv1.ListActionsRequest{})
	s.Require().NoError(err)

	client := sdk.NewClient(&sdk.Implementation{Name: "test agent", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), &sdk.StreamableClientTransport{
		Endpoint: s.Mcp.URL, HTTPClient: &http.Client{Transport: bearer{token: t.Token}}, MaxRetries: -1,
	}, nil)
	s.Require().NoError(err)
	defer session.Close() //nolint:errcheck
	result, err := session.CallTool(context.Background(), &sdk.CallToolParams{Name: "list_actions", Arguments: map[string]any{}})
	s.Require().NoError(err)
	s.Require().False(result.IsError, "%v", result.Content)
	// Over MCP an action's schema is an object under "schema", which the
	// contract's own reader passes over; the rest reads as over HTTP.
	var overMcp agentv1.ListActionsResponse
	s.Require().NoError(protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal([]byte(result.Content[0].(*sdk.TextContent).Text), &overMcp))

	for door, listed := range map[string]*agentv1.ListActionsResponse{"http": overHttp, "mcp": &overMcp} {
		byKey := map[string]*agentv1.Action{}
		for _, a := range listed.GetActions() {
			byKey[a.GetKey()] = a
		}
		low := byKey["test.low"]
		s.Require().NotNil(low, door)
		s.Require().Equal("customer_id", low.GetKeyField(), door)
		s.Require().EqualValues(1, low.GetPerKeyCount(), door)
		s.Require().EqualValues(ninetyDays, low.GetPerKeyWindowSeconds(), door)
		s.Require().Equal("carried out without a person, within the mandate's budget (risk up to medium); at most 1 per customer_id is carried out without a person within 90d, whoever allowed the earlier ones: the next for the same customer_id waits for a person",
			low.GetAutonomy(), door)
		s.Require().Len(low.GetMandates(), 1, door)
		s.Require().Equal([]string{"20 in 1h", "100 in 1d"}, low.GetMandates()[0].GetAtMost(), door)

		// An action without a key field names none, and no cap.
		medium := byKey["test.medium"]
		s.Require().NotNil(medium, door)
		s.Require().Empty(medium.GetKeyField(), door)
		s.Require().Zero(medium.GetPerKeyCount(), door)
		s.Require().Zero(medium.GetPerKeyWindowSeconds(), door)
		s.Require().Equal("carried out without a person, within the mandate's budget (risk up to medium)", medium.GetAutonomy(), door)
		s.Require().Equal([]string{"20 in 1h", "100 in 1d"}, medium.GetMandates()[0].GetAtMost(), door)
	}
}
