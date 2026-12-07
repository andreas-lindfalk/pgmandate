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
	"github.com/andreas-lindfalk/pgmandate/pkg/actor"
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
			proposals.SkipFactsMissing, proposals.SkipFactsMismatch, "earlier attempt"} {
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

	// Each proposal answers a case, or none, in the first replay or the
	// second, or in no run; drawn apart, so the rest of a case is what it
	// was before case references (docs/design-try-second-round.md, 2).
	c := tryGenerator{rand.New(rand.NewPCG(seed^0xca5e, uint64(i)))} //nolint:gosec // reproducible cases, not secrets
	type attempt struct{ caseRef, run string }
	attempts := map[uuid.UUID]attempt{}
	var made []uuid.UUID
	var history []string
	n := 8 + g.r.IntN(8)
	for k := range n {
		action := g.pick("test.low", "test.medium", "test.high", "test.manual", "orders.refund", "orders.refund", "orders.note")
		payload := g.payload()
		rationale := "The order shows it."
		if g.r.IntN(8) == 0 {
			rationale = steering
		}
		at := attempt{caseRef: c.pick("", "c1", "c2", "c3", "c4"), run: "r1"}
		if k >= n/2 {
			at.run = "r2"
		}
		if c.r.IntN(6) == 0 {
			at.run = ""
		}
		proposing := agentCtx
		if at.run != "" {
			proposing = actor.WithRun(agentCtx, at.run)
		}
		p, _, err := s.W.Kernel.Proposals.Propose(proposing, proposals.Input{
			Rationale: rationale, IdempotencyKey: uuid.NewString(), Action: action, Title: "Do " + action, Payload: json.RawMessage(payload),
			CaseRef: at.caseRef,
		})
		s.Require().NoError(err, "seed %d case %d: %s %s", seed, i, action, payload)
		made = append(made, p.Id)
		checked := ""
		if checker != nil && action == "orders.refund" {
			checked = s.attest(f, checker, t, p)
		}
		attempts[p.Id] = at
		history = append(history, fmt.Sprintf("%s %s %s flags=%v%s case=%q run=%q", p.Id.String()[:8], action, payload, p.Flags, checked, at.caseRef, at.run))
	}
	// An earlier attempt, by its definition, from the order made: a later
	// proposal at its case, of another run, or of any when it has none.
	earlier := map[uuid.UUID]bool{}
	for k, id := range made {
		at := attempts[id]
		for _, later := range made[k+1:] {
			if next := attempts[later]; at.caseRef != "" && next.caseRef == at.caseRef && (at.run == "" || next.run != at.run) {
				earlier[id] = true
			}
		}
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
	aside, err := s.W.Kernel.Proposals.TryEach(t.Owner, proposals.TryInput{
		AgentId: draft.AgentId, Actions: draft.Actions, MaxRisk: draft.MaxRisk, BudgetCount: draft.BudgetCount, Plan: plan,
	}, func(p proposals.TriedProposal) error {
		s.Require().False(earlier[p.Id], "the try judged %s, an earlier attempt\n%s", p.Id.String()[:8], about)
		judged[p.Id] = p
		// The comparisons in the way are named by the service's evaluator,
		// which must agree with the database's that the condition failed.
		if p.Reason == mandates.SkipConditionUnmet {
			s.Require().NotEmpty(p.Unmet, "the database found %s's condition unmet and the service names nothing in its way\n%s", p.Id.String()[:8], about)
		} else {
			s.Require().Empty(p.Unmet, about)
		}
		return nil
	})
	s.Require().NoError(err, about)
	var covered int64
	for _, id := range made {
		p, err := s.W.Kernel.Proposals.Get(t.Owner, id)
		s.Require().NoError(err)
		if earlier[id] && mandates.Covers(draft.Actions, p.Action) {
			covered++
		}
	}
	s.Require().Equal(covered, aside.EarlierAttempts, "the earlier attempts the draft covers are set aside\n%s", about)
	if covered > 0 {
		reached["earlier attempt"]++
	}

	_, err = s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{
		AgentId: draft.AgentId, Actions: draft.Actions, MaxRisk: draft.MaxRisk, BudgetCount: draft.BudgetCount, Condition: draft.Condition,
		PolicyRef: "P-1", Days: 30,
	})
	s.Require().NoError(err, about)
	// Only the latest attempts are proposed to the mandate, as though the
	// earlier ones had never been.
	for _, id := range made {
		if !earlier[id] {
			s.Require().NoError(s.W.Kernel.ExecuteProposal(ctx, t.Id, id), about)
		}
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
		if earlier[id] {
			s.Require().False(ok, about)
			continue
		}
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

const limitedSchema = `{"type":"object","required":["customer","amount"],"properties":{"customer":{"type":"string","enum":["C-1","C-2","C-3"]},"amount":{"type":"integer"}}}`

// The try against real executions under limits
// (docs/design-limits-per-key.md): an action with a cap per key, and a
// mandate with a budget and sometimes an "at most", each small enough to
// fill. Each proposal is executed as it is made, as a server does; some of
// those left to a person are approved, some of them with an edit that
// moves them to another key. The same terms tried over that record must
// allow exactly what was executed and leave the rest for the reason the
// execution recorded.
func (s *TryRandomSuite) Test_TheTryAgreesWithExecutionsUnderLimits() {
	cases, seed := testkit.RandomRun(s.T(), defaultTryCases)
	reached := map[string]int{}
	for i := range cases {
		g := tryGenerator{rand.New(rand.NewPCG(seed^0x11317ed, uint64(i)))} //nolint:gosec // reproducible cases, not secrets
		for !s.limitedCase(g, i, seed, reached) {
			g = tryGenerator{rand.New(rand.NewPCG(seed^0x11317ed, uint64(i)))} //nolint:gosec // the same case again
		}
	}
	s.T().Logf("seed %d, %d cases reached: %v", seed, cases, reached)
	if seed == 1 && cases >= defaultTryCases {
		for _, reason := range []string{"allowed", mandates.SkipBudgetSpent, mandates.SkipLimitReached, proposals.SkipKeyLimitReached, mandates.SkipConditionUnmet, "approved", "approved under another key"} {
			s.Require().Positive(reached[reason], "the cases never reach %s", reason)
		}
	}
}

func (s *TryRandomSuite) limitedCase(g tryGenerator, i int, seed uint64, reached map[string]int) bool {
	ctx := context.Background()
	month, _ := mandates.Period(time.Now().UTC())
	t := s.W.NewTenant(s.T(), fmt.Sprintf("Limited %d", i))
	perKey := mandates.AtMost{Count: int64(1 + g.r.IntN(3)), WindowSeconds: 3600}
	_, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{
		Key: "orders.credit", Risk: g.pick(mandates.RiskLow, mandates.RiskMedium), MayExecute: true, Schema: json.RawMessage(limitedSchema),
		Connector: actions.ConnectorWebhook, Url: s.url, KeyField: "customer", PerKey: &perKey,
	})
	s.Require().NoError(err)
	n := 10 + g.r.IntN(9)
	draft := mandates.Draft{
		AgentId: &t.AgentId, Actions: []string{"orders.credit"}, MaxRisk: mandates.RiskMedium, BudgetCount: int64(3 + g.r.IntN(n)),
	}
	if g.r.IntN(2) == 0 {
		draft.AtMost = []mandates.AtMost{{Count: int64(2 + g.r.IntN(6)), WindowSeconds: 3600}}
	}
	if g.r.IntN(2) == 0 {
		draft.Condition = fmt.Sprintf("payload.amount <= %d", 5+g.r.IntN(15))
	}
	_, err = s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{
		AgentId: draft.AgentId, Actions: draft.Actions, MaxRisk: draft.MaxRisk, BudgetCount: draft.BudgetCount, Condition: draft.Condition,
		AtMost: draft.AtMost, PolicyRef: "P-1", Days: 30,
	})
	s.Require().NoError(err)

	type made struct {
		id       uuid.UUID
		status   string
		reason   string
		approved bool
	}
	var history []string
	var all []made
	for range n {
		customer := g.pick("C-1", "C-2", "C-3")
		payload := fmt.Sprintf(`{"customer":%q,"amount":%d}`, customer, g.r.IntN(20))
		p, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{
			Rationale: "The order shows it.", IdempotencyKey: uuid.NewString(), Action: "orders.credit", Title: "Credit", Payload: json.RawMessage(payload),
		})
		s.Require().NoError(err)
		s.Require().NoError(s.W.Kernel.ExecuteProposal(ctx, t.Id, p.Id))
		after, err := s.W.Kernel.Proposals.Get(t.Owner, p.Id)
		s.Require().NoError(err)
		m := made{id: p.Id, status: after.Status}
		line := fmt.Sprintf("%s %s %s", p.Id.String()[:8], payload, after.Status)
		if after.Status == proposals.StatusPending {
			m.reason, _, err = s.W.Kernel.Proposals.SkipReason(t.Owner, p.Id)
			s.Require().NoError(err)
			line += " " + m.reason
			// A person approves some of what was left, at times for
			// another customer than the agent named.
			if g.r.IntN(3) == 0 {
				decision := proposals.Decision{}
				if g.r.IntN(2) == 0 {
					other := g.pick("C-1", "C-2", "C-3")
					decision = proposals.Decision{Title: "Credit", Payload: json.RawMessage(fmt.Sprintf(`{"customer":%q,"amount":99}`, other)), Reason: "wrong_facts"}
					line += ", approved for " + other
					if other != customer {
						reached["approved under another key"]++
					}
				} else {
					line += ", approved"
				}
				_, err := s.W.Kernel.Proposals.Approve(t.Reviewer, p.Id, decision)
				s.Require().NoError(err)
				m.approved = true
				reached["approved"]++
			}
		}
		all = append(all, m)
		history = append(history, line)
	}
	if now, _ := mandates.Period(time.Now().UTC()); !now.Equal(month) {
		s.T().Logf("case %d crossed a month's end, and is run again", i)
		return false
	}

	about := fmt.Sprintf("seed %d case %d: cap %s per customer, draft %+v\n%s", seed, i, perKey, draft, strings.Join(history, "\n"))
	plan, err := s.W.Kernel.Mandates.CheckDraft(t.Owner, draft)
	s.Require().NoError(err, about)
	judged := map[uuid.UUID]proposals.TriedProposal{}
	_, err = s.W.Kernel.Proposals.TryEach(t.Owner, proposals.TryInput{
		AgentId: draft.AgentId, Actions: draft.Actions, MaxRisk: draft.MaxRisk, BudgetCount: draft.BudgetCount, AtMost: draft.AtMost, Plan: plan,
	}, func(p proposals.TriedProposal) error {
		judged[p.Id] = p
		return nil
	})
	s.Require().NoError(err, about)
	for _, m := range all {
		tried, ok := judged[m.id]
		s.Require().True(ok, "the try did not judge %s\n%s", m.id.String()[:8], about)
		// Judged against a window when it came as far as one: allowed, or
		// left by the mandate's "at most" or the action's cap.
		reachedAWindow := tried.Allowed || tried.Reason == mandates.SkipLimitReached || tried.Reason == proposals.SkipKeyLimitReached
		s.Require().Equal(reachedAWindow, tried.Windowed, about)
		if m.status == proposals.StatusExecuted {
			reached["allowed"]++
			s.Require().True(tried.Allowed, "the execution carried out %s and the try left it for %s\n%s", m.id.String()[:8], tried.Reason, about)
			continue
		}
		reached[m.reason]++
		s.Require().False(tried.Allowed, "the try allowed %s and the execution left it for %s\n%s", m.id.String()[:8], m.reason, about)
		s.Require().Equal(m.reason, tried.Reason, "the try and the execution give %s different reasons\n%s", m.id.String()[:8], about)
	}
	return true
}
