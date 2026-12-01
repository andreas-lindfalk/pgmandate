package proposals_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/internal/testfix"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/testkit"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// A try is held to real executions: for generated actions, proposals and
// drafts, what the try allows is what a mandate of the same terms executes,
// and what it leaves carries the reason the execution records
// (docs/design-trying.md, "Tests").
type TryRandomSuite struct {
	IntegrationSuite
	url string
}

func TestTryRandomSuite(t *testing.T) {
	suite.Run(t, new(TryRandomSuite))
}

func (s *TryRandomSuite) SetupSuite() {
	s.IntegrationSuite.SetupSuite()
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(http.StatusOK) }))
	s.T().Cleanup(server.Close)
	s.url = server.URL
}

// defaultTryCases is how many tenants a normal run makes, each with its
// own actions, proposals and draft.
const defaultTryCases = 12

const refundSchema = `{"type":"object","properties":{"amount":{"type":"number"},"currency":{"type":"string"}}}`

type tryGenerator struct{ r *rand.Rand }

func (g tryGenerator) pick(options ...string) string { return options[g.r.IntN(len(options))] }

func (g tryGenerator) risk(high bool) string {
	if high && g.r.IntN(4) == 0 {
		return mandates.RiskHigh
	}
	return g.pick(mandates.RiskLow, mandates.RiskMedium)
}

func (g tryGenerator) payload() string {
	var fields []string
	switch g.r.IntN(5) {
	case 0:
	case 1:
		fields = append(fields, fmt.Sprintf(`"amount":%d.%d`, g.r.IntN(20), g.r.IntN(100)))
	default:
		fields = append(fields, fmt.Sprintf(`"amount":%d`, g.r.IntN(20)))
	}
	if g.r.IntN(3) > 0 {
		fields = append(fields, `"currency":"`+g.pick("EUR", "SEK", "USD")+`"`)
	}
	return "{" + strings.Join(fields, ",") + "}"
}

// condition writes a condition that fits refundSchema, nested up to depth.
func (g tryGenerator) condition(depth int) string {
	if depth > 0 && g.r.IntN(3) == 0 {
		switch g.r.IntN(3) {
		case 0:
			return "(" + g.condition(depth-1) + " && " + g.condition(depth-1) + ")"
		case 1:
			return "(" + g.condition(depth-1) + " || " + g.condition(depth-1) + ")"
		default:
			return "!(" + g.condition(depth-1) + ")"
		}
	}
	switch g.r.IntN(4) {
	case 0:
		return fmt.Sprintf("payload.amount %s %d", g.pick("<", "<=", ">", ">=", "==", "!="), g.r.IntN(20))
	case 1:
		return `payload.currency in ["EUR", "SEK"]`
	case 2:
		return `payload.currency ` + g.pick("==", "!=") + ` "` + g.pick("EUR", "USD") + `"`
	default:
		return "has(payload." + g.pick("amount", "currency") + ")"
	}
}

func (s *TryRandomSuite) define(t testfix.Tenant, key, risk, schema string, mayExecute bool) {
	s.T().Helper()
	_, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{
		Key: key, Risk: risk, MayExecute: mayExecute && risk != mandates.RiskHigh, Schema: json.RawMessage(schema), Connector: actions.ConnectorWebhook, Url: s.url,
	})
	s.Require().NoError(err)
}

func (s *TryRandomSuite) Test_TheTryAgreesWithRealExecutions() {
	cases, seed := testkit.RandomRun(s.T(), defaultTryCases)
	reached := map[string]int{}
	for i := range cases {
		g := tryGenerator{rand.New(rand.NewPCG(seed, uint64(i)))} //nolint:gosec // reproducible cases, not secrets
		// The try counts a budget by the month a proposal was made, and an
		// execution by the month it runs in: a case that crosses a UTC
		// month's end would compare two budgets, so it is run again.
		for !s.tryCase(g, i, seed, i%2 == 1, reached) {
			g = tryGenerator{rand.New(rand.NewPCG(seed, uint64(i)))} //nolint:gosec // the same case again
		}
	}
	names := make([]string, 0, len(reached))
	for name, n := range reached {
		names = append(names, fmt.Sprintf("%s %d", name, n))
	}
	sort.Strings(names)
	s.T().Logf("reached: %s", strings.Join(names, ", "))
	// A run that never reaches an answer has tested little of it. Held for
	// the fixed seed, which is known to reach every reason; a hunt from
	// another seed reaches the rarest, action_changed, in only some runs of
	// this length, so there it is only logged.
	if seed == 1 && cases >= defaultTryCases {
		for _, name := range []string{"allowed", mandates.SkipConditionUnmet, mandates.SkipRiskAbove, mandates.SkipBudgetSpent,
			proposals.SkipNotExecutable, proposals.SkipFlagged, proposals.SkipPayloadInvalid, proposals.SkipActionChanged,
			proposals.SkipFactsMissing, proposals.SkipFactsMismatch} {
			s.Require().Positive(reached[name], "no case reached %s", name)
		}
	}
}

// attest has the checker answer a proposal's check, as f draws it, and
// says how.
func (s *TryRandomSuite) attest(f tryGenerator, checker *testfix.Checker, t testfix.Tenant, p proposals.Proposal) string {
	s.T().Helper()
	var claim struct {
		Amount *json.Number `json:"amount"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(p.Payload)))
	decoder.UseNumber()
	s.Require().NoError(decoder.Decode(&claim))
	how := f.pick("unchecked", "refused", "without the fact", "disagreeing", "agreeing", "agreeing")
	switch how {
	case "unchecked":
		return " facts unchecked"
	case "refused":
		checker.Answer(func(context.Context, sign.Check) (any, any, error) {
			return nil, map[string]any{"code": "no_such_order"}, nil
		})
	case "without the fact":
		checker.Facts(map[string]any{})
	case "disagreeing":
		checker.Facts(map[string]any{"amount_paid": 1000})
	default:
		if claim.Amount == nil {
			checker.Facts(map[string]any{})
		} else {
			checker.Facts(map[string]any{"amount_paid": *claim.Amount})
		}
	}
	_, made, err := s.W.Kernel.CheckFacts(context.Background(), t.Id, p.Id)
	s.Require().NoError(err)
	s.Require().True(made)
	return " facts " + how
}

// tryCase makes one tenant's record, tries a draft on it, then grants the
// draft and executes every proposal in the order made. In a dry run the
// budget is too large to fill, since a dry run spends nothing when it is
// executed but does in a try.
func (s *TryRandomSuite) tryCase(g tryGenerator, i int, seed uint64, dryRun bool, reached map[string]int) bool {
	ctx := context.Background()
	month, _ := mandates.Period(time.Now().UTC())
	t := s.W.NewTenant(s.T(), fmt.Sprintf("Case %d", i))
	agentId, agentCtx := t.AgentId, t.Agent
	if dryRun {
		dry := s.W.DryRunAgent(s.T(), t)
		agentId, agentCtx = dry.Id, dry.Agent
	}
	// In half the cases the refunds declare facts, which a checker attests
	// for each proposal: agreeing with its claim, disagreeing, without the
	// fact, refused, or never checked. Drawn apart, so the rest of a case is
	// what it was before facts.
	f := tryGenerator{rand.New(rand.NewPCG(seed^0xfac75, uint64(i)))} //nolint:gosec // reproducible cases, not secrets
	refundRisk, refundExecutes := g.risk(false), g.r.IntN(5) > 0
	var checker *testfix.Checker
	if f.r.IntN(2) == 0 {
		checker = testfix.NewChecker(s.T(), byte(i))
		defined, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{
			Key: "orders.refund", Risk: refundRisk, MayExecute: refundExecutes && refundRisk != mandates.RiskHigh, Schema: json.RawMessage(refundSchema),
			Connector: actions.ConnectorWebhook, Url: s.url, FactsSchema: json.RawMessage(`{"type":"object","properties":{"amount_paid":{"type":"number"}}}`), CheckUrl: checker.Server.URL,
			FactKeys: []string{checker.Public}, FactPairs: []mandates.Pair{{Claim: "amount", Fact: "amount_paid"}},
		})
		s.Require().NoError(err)
		checker.Trust(s.T(), defined.CheckAudience, t.Id)
	} else {
		s.define(t, "orders.refund", refundRisk, refundSchema, refundExecutes)
	}
	s.define(t, "orders.note", g.risk(true), `{"type":"object"}`, g.r.IntN(5) > 0)

	var made []uuid.UUID
	var history []string
	for range 8 + g.r.IntN(8) {
		action := g.pick("test.low", "test.medium", "test.high", "test.manual", "orders.refund", "orders.refund", "orders.note")
		payload := g.payload()
		rationale := "The order shows it."
		if g.r.IntN(8) == 0 {
			rationale = steering
		}
		p, _, err := s.W.Kernel.Proposals.Propose(agentCtx, proposals.Input{
			Rationale: rationale, IdempotencyKey: uuid.NewString(), Action: action, Title: "Do " + action, Payload: json.RawMessage(payload),
		})
		s.Require().NoError(err, "seed %d case %d: %s %s", seed, i, action, payload)
		made = append(made, p.Id)
		checked := ""
		if checker != nil && action == "orders.refund" {
			checked = s.attest(f, checker, t, p)
		}
		history = append(history, fmt.Sprintf("%s %s %s flags=%v%s", p.Id.String()[:8], action, payload, p.Flags, checked))
	}
	// The actions change after the proposals were made.
	if g.r.IntN(3) == 0 {
		s.define(t, "orders.refund", mandates.RiskLow,
			`{"type":"object","required":["currency"],"properties":{"amount":{"type":"number"},"currency":{"type":"string"}}}`, true)
		history = append(history, "orders.refund now needs a currency, and declares no facts")
		checker = nil
	}
	switch g.r.IntN(5) {
	case 0:
		s.define(t, "orders.note", mandates.RiskMedium, `{"type":"object"}`, true)
		history = append(history, "orders.note now medium risk")
	case 1:
		s.Require().NoError(s.W.Kernel.Actions.Remove(t.Owner, "orders.note"))
		history = append(history, "orders.note removed")
	}

	draft := mandates.Draft{
		AgentId: &agentId,
		Actions: [][]string{{"*"}, {"test.*"}, {"orders.*"}, {"test.low", "orders.refund"}, {"orders.refund"}}[g.r.IntN(5)],
		MaxRisk: g.pick(mandates.RiskLow, mandates.RiskMedium), BudgetCount: int64(1 + g.r.IntN(len(made))),
	}
	if dryRun {
		draft.BudgetCount = 1_000_000
	}
	if g.r.IntN(4) > 0 {
		draft.Condition = g.condition(2)
	}
	// Where the refunds declare facts, a draft may read them too.
	if checker != nil && mandates.Covers(draft.Actions, "orders.refund") && f.r.IntN(2) == 0 {
		term := fmt.Sprintf("facts.amount_paid %s %d", f.pick("<", "<=", ">", ">="), f.r.IntN(20))
		if draft.Condition == "" {
			draft.Condition = term
		} else {
			draft.Condition = "(" + draft.Condition + ") " + f.pick("&&", "||") + " " + term
		}
	}
	about := fmt.Sprintf("seed %d case %d dry run %v: draft %+v condition %q\n%s", seed, i, dryRun, draft, draft.Condition, strings.Join(history, "\n"))
	plan, err := s.W.Kernel.Mandates.CheckDraft(t.Owner, draft)
	s.Require().NoError(err, about)
	judged := map[uuid.UUID]proposals.TriedProposal{}
	_, err = s.W.Kernel.Proposals.TryEach(t.Owner, proposals.TryInput{
		AgentId: draft.AgentId, Actions: draft.Actions, MaxRisk: draft.MaxRisk, BudgetCount: draft.BudgetCount, Plan: plan,
	}, func(p proposals.TriedProposal) error {
		judged[p.Id] = p
		return nil
	})
	s.Require().NoError(err, about)

	_, err = s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{
		AgentId: draft.AgentId, Actions: draft.Actions, MaxRisk: draft.MaxRisk, BudgetCount: draft.BudgetCount, Condition: draft.Condition,
		PolicyRef: "P-1", Days: 30,
	})
	s.Require().NoError(err, about)
	for _, id := range made {
		s.Require().NoError(s.W.Kernel.ExecuteProposal(ctx, t.Id, id), about)
	}
	if now, _ := mandates.Period(time.Now().UTC()); !now.Equal(month) {
		s.T().Logf("case %d crossed a month's end, and is run again", i)
		return false
	}
	skips, err := s.W.Kernel.Proposals.SkipReasons(t.Owner, made)
	s.Require().NoError(err)
	executed := proposals.StatusExecuted
	if dryRun {
		executed = proposals.StatusWouldAllow
	}
	for _, id := range made {
		p, err := s.W.Kernel.Proposals.Get(t.Owner, id)
		s.Require().NoError(err)
		tried, ok := judged[id]
		if !ok {
			// Outside the draft: no mandate covers it, or the gate stopped it
			// first.
			s.Require().NotEqual(executed, p.Status, "executed though the try did not judge it: %s\n%s", id, about)
			continue
		}
		if tried.Allowed {
			reached["allowed"]++
			s.Require().Equal(executed, p.Status, "the try allowed %s and the execution did not (%s)\n%s", id.String()[:8], skips[id], about)
			continue
		}
		reached[tried.Reason]++
		s.Require().Equal(proposals.StatusPending, p.Status, "the try left %s for %s and the execution carried it out\n%s", id.String()[:8], tried.Reason, about)
		s.Require().Equal(skips[id], tried.Reason, "the try and the execution give %s different reasons\n%s", id.String()[:8], about)
	}
	return true
}
