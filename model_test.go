package pgmandate_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/examples/webhook"
	"github.com/andreas-lindfalk/pgmandate/internal/testfix"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/deliveries"
	"github.com/andreas-lindfalk/pgmandate/modules/facts"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/pkg/testkit"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// A model of what pgmandate promises, held against the real thing. A small
// reference model in Go says what each operation must do to a proposal, a
// mandate's budget and a delivery. Random sequences of operations, made
// from a seed, run against the kernel and, for what must never work,
// straight against the database under every scope: the agent, a person,
// the owner, the system and another tenant. After every step the database
// must agree with the model, and these must hold:
//
//   - a mandate's examples never change what it allows: setting them keeps
//     the mandate, its budget and its hour, and one its condition refutes
//     is never kept;
//   - a decided proposal stays decided;
//   - a mandate never allows more than its budget, nor more within an
//     hour than it says "at most";
//   - no more than an action's cap are carried out for one key within the
//     window without a person, whoever allowed the earlier ones, a person
//     included, and whichever mandate was in force: a replaced mandate
//     starts its own counts again, never the cap's;
//   - a delivery that may have been sent never ends as not sent;
//   - a dry run is never carried out and never delivered;
//   - a person's decision, or their view of a dry run, has one verdict that
//     agrees with it, and nothing else has one;
//   - while the action is not connected, nothing live of it is proposed,
//     approved or carried out, and a delivery still waiting ends unsent;
//   - a proposal of an action with facts is carried out, or would be
//     allowed, only when its checked facts agree with its claims, and only
//     the system writes a check, which nobody changes;
//   - the log verifies.
//
// Operations run one at a time; the tests of races are elsewhere. A longer
// hunt: MANDATE_RANDOM_CASES=500 MANDATE_RANDOM_SEED=random go test
// -timeout 30m -run TestModelSuite . (a case is one sequence of steps).
type ModelSuite struct {
	IntegrationSuite
}

func TestModelSuite(t *testing.T) {
	suite.Run(t, new(ModelSuite))
}

const (
	defaultModelSequences = 12
	modelSteps            = 60
	modelBudget           = 2
)

// modelProposal is what the model knows of one proposal.
type modelProposal struct {
	id       uuid.UUID
	dryRun   bool
	priority int
	status   string
	// delivery is set once the proposal is approved or executed.
	delivery *modelDelivery
	// verdict and reason are a person's view, once there is one, and
	// payload what they would have approved, on a dry run's edit.
	verdict string
	reason  string
	payload string
	// noAction marks a dry run's record that the agent proposed nothing,
	// and expected what a person said it should have proposed.
	noAction bool
	expected string
	// action is the action proposed, and facts, for refundAction, what its
	// check found: agree, disagree or refused.
	action string
	facts  string
	// subject is the payload's subject: the key of tickets.create.
	subject string
}

// refundAction is the model's action whose facts a checker attests: its
// claim priority is paired with the fact priority.
const refundAction = "tickets.refund"

type modelDelivery struct {
	id           uuid.UUID
	status       string
	possiblySent bool
}

// world is one sequence: a tenant, its agents, a mandate and a receiver
// that answers as told.
type world struct {
	t         testfix.Tenant
	other     testfix.Tenant
	dry       testfix.DryRun
	mandateId uuid.UUID
	revoked   bool
	spent     int
	proposals []*modelProposal
	// answer is what the receiver does with the next delivery: done,
	// refused, or fail (a 500 before the receiver is reached).
	answer atomic.Value
	// calls counts the requests that reach the receiver's address.
	calls atomic.Int32
	// receiver and url are the action's webhook while it is connected.
	receiver  *webhook.Receiver
	url       string
	connected bool
	// disconnected counts the times the owner disconnected the action.
	disconnected int
	r            *rand.Rand
	log          []string
	// checker answers the checks of refundAction, which stays connected;
	// f draws what is done with it, apart from r, so the rest of a
	// sequence is what it was before facts.
	checker *testfix.Checker
	f       *rand.Rand
	// m draws whether the owner revokes the mandate or replaces it, apart
	// from r, so the rest of a sequence is what it was before replacing.
	m *rand.Rand
	// replaced counts the times a grant replaced the mandate.
	replaced int
	// within is what the mandate in force allowed within the last hour,
	// and carried what was carried out of tickets.create per subject
	// within it: executed under any mandate, or approved by a person.
	within  int
	carried map[string]int
	// k draws the subjects and when an hour passes, apart from r.
	k *rand.Rand
	// capped and limited count the executions left to a person by the
	// cap alone and by the "at most" alone, and hours the hours passed.
	capped, limited, hours int
	// atMost is the mandate's "at most" within an hour, and perKey the cap
	// of tickets.create per subject within an hour
	// (docs/design-limits-per-key.md). At most one of the two is tight in
	// a sequence, so that each, and the month's budget, is what leaves a
	// proposal to a person in some.
	atMost, perKey int
	// e draws when the owner sets the mandate's examples, and which, apart
	// from the rest; examples counts the times.
	e        *rand.Rand
	examples int
}

// connectedFor says whether the action of a proposal is connected.
func (w *world) connectedFor(p *modelProposal) bool {
	return p.action == refundAction || w.connected
}

// seen counts what a run reached, so that a run that never reached a state
// cannot pass for one that held it.
type seen map[string]int

func (w *world) note(format string, args ...any) {
	w.log = append(w.log, fmt.Sprintf(format, args...))
}

func (w *world) history() string {
	from := max(0, len(w.log)-15)
	return "last steps:\n  " + strings.Join(w.log[from:], "\n  ")
}

func (s *ModelSuite) newWorld(seed uint64) *world {
	s.T().Helper()
	w := &world{t: s.W.NewTenant(s.T(), "Acme"), other: s.W.NewTenant(s.T(), "Other"), r: rand.New(rand.NewPCG(seed, seed^0x51ed))} //nolint:gosec // a test's generator
	w.dry = s.W.DryRunAgent(s.T(), w.t)
	w.answer.Store("done")

	receiver := webhook.NewReceiver(testfix.Keys)
	receiver.Handle = func(webhook.Received) (any, error) {
		if w.answer.Load() == "refused" {
			return nil, fmt.Errorf("%w: no", webhook.ErrRefused)
		}
		return map[string]any{"ok": true}, nil
	}
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		w.calls.Add(1)
		if w.answer.Load() == "fail" {
			http.Error(rw, "down", http.StatusInternalServerError)
			return
		}
		receiver.ServeHTTP(rw, r)
	}))
	s.T().Cleanup(server.Close)
	w.receiver, w.url = receiver, server.URL
	// A third of the sequences with the mandate's hour tight, a third with
	// the cap tight, and a third with neither, where the month's budget is
	// what runs out.
	switch seed % 3 {
	case 0:
		w.atMost, w.perKey = 1, 3
	case 1:
		w.atMost, w.perKey = modelBudget, 1
	default:
		w.atMost, w.perKey = modelBudget, 3
	}
	s.connect(w, true)
	w.checker, w.f = testfix.NewChecker(s.T(), 7), rand.New(rand.NewPCG(seed^0xfac7, seed)) //nolint:gosec // a test's generator
	w.m = rand.New(rand.NewPCG(seed^0x4e9a, seed))                                          //nolint:gosec // a test's generator
	w.e = rand.New(rand.NewPCG(seed^0xe8a3, seed))                                          //nolint:gosec // a test's generator
	w.k, w.carried = rand.New(rand.NewPCG(seed^0x6b65, seed)), map[string]int{}             //nolint:gosec // a test's generator
	refund, err := s.W.Kernel.Actions.Define(w.t.Owner, actions.Input{
		Key: refundAction, Description: "Refund a ticket", Risk: mandates.RiskLow, MayExecute: true,
		Schema:    json.RawMessage(`{"type":"object","required":["subject","priority"],"properties":{"subject":{"type":"string"},"priority":{"type":"integer"}}}`),
		Connector: actions.ConnectorWebhook, Url: w.url, FactsSchema: json.RawMessage(`{"type":"object","properties":{"priority":{"type":"integer"}}}`), CheckUrl: w.checker.Server.URL,
		FactKeys: []string{w.checker.Public}, FactPairs: []mandates.Pair{{Claim: "priority", Fact: "priority"}},
	})
	s.Require().NoError(err)
	w.receiver.Trust(refund.ConnectorAudience, w.t.Id)
	w.checker.Trust(s.T(), refund.CheckAudience, w.t.Id)
	m, err := s.W.Kernel.Mandates.Grant(w.t.Owner, w.mandate(nil))
	s.Require().NoError(err)
	w.mandateId = m.Id
	return w
}

// mandate is the mandate of the sequence, replacing the one named.
func (w *world) mandate(replaces *uuid.UUID) mandates.Input {
	return mandates.Input{
		Actions: []string{"tickets.*"}, MaxRisk: mandates.RiskLow, BudgetCount: modelBudget, PolicyRef: "P-1", Days: 30,
		AtMost: []mandates.AtMost{{Count: int64(w.atMost), WindowSeconds: 3600}},
		// A refund is decided on the priority its checker attests as well:
		// when the facts agree with the claim, the same rule.
		Condition: `payload.priority <= 3 && (action == "tickets.create" || facts.priority <= 3)`,
		Replaces:  replaces,
	}
}

// setExamples gives the mandate one example of its condition, which
// keeps the mandate, its budget, its hour and the cap's counts.
func (s *ModelSuite) setExamples(w *world) {
	priority := 1 + w.e.IntN(6)
	e := mandates.Example{Name: "priority", Action: "tickets.create", Payload: json.RawMessage(fmt.Sprintf(`{"subject":"x","priority":%d}`, priority)), Expect: mandates.ExpectAllow}
	if priority > 3 {
		e.Expect, e.Because = mandates.ExpectWait, mandates.SkipConditionUnmet
	}
	m, _, err := s.W.Kernel.SetMandateExamples(w.t.Owner, w.mandateId, []mandates.Example{e})
	w.note("set the mandate's example of priority %d (revoked already: %v) -> %v", priority, w.revoked, err)
	if w.revoked {
		s.Require().Error(err, w.history())
		return
	}
	s.Require().NoError(err, w.history())
	s.Require().Equal(w.mandateId, m.Id, w.history())
	w.examples++
}

// connect defines the action with its webhook, or as not connected.
func (s *ModelSuite) connect(w *world, connected bool) {
	s.T().Helper()
	input := actions.Input{
		Key: "tickets.create", Description: "Open a ticket", Risk: mandates.RiskLow, MayExecute: true,
		Schema:    json.RawMessage(`{"type":"object","required":["subject","priority"],"properties":{"subject":{"type":"string"},"priority":{"type":"integer"}}}`),
		Connector: actions.ConnectorNone,
		// Defined again, an action keeps its key field and its cap only
		// when it is given them again.
		KeyField: "subject", PerKey: &mandates.AtMost{Count: int64(w.perKey), WindowSeconds: 3600},
	}
	if connected {
		input.Connector, input.Url = actions.ConnectorWebhook, w.url
	}
	defined, err := s.W.Kernel.Actions.Define(w.t.Owner, input)
	s.Require().NoError(err, w.history())
	if connected {
		// A webhook defined again draws a new audience, and what waits
		// moves along to it.
		w.receiver.Trust(defined.ConnectorAudience, w.t.Id)
	}
	w.connected = connected
}

// pick chooses a proposal, preferring one the model says is in one of the
// states, and any proposal when none is.
func (w *world) pick(states ...string) *modelProposal {
	var fit []*modelProposal
	for _, p := range w.proposals {
		for _, s := range states {
			if p.status == s {
				fit = append(fit, p)
			}
		}
	}
	if len(fit) == 0 || w.r.IntN(10) == 0 {
		fit = w.proposals
	}
	if len(fit) == 0 {
		return nil
	}
	return fit[w.r.IntN(len(fit))]
}

func (w *world) pickDelivery() *modelProposal {
	var fit []*modelProposal
	for _, p := range w.proposals {
		if p.delivery != nil && (p.delivery.status == deliveries.StatusPending || w.r.IntN(5) == 0) {
			fit = append(fit, p)
		}
	}
	if len(fit) == 0 {
		return nil
	}
	return fit[w.r.IntN(len(fit))]
}

func (s *ModelSuite) Test_TheDatabaseAgreesWithTheModel() {
	sequences, seed := testkit.RandomRun(s.T(), defaultModelSequences)
	reached := seen{}
	for sequence := range sequences {
		// A sequence of its own, so that its tenants and receiver are
		// cleaned up when it ends, not when the whole run does.
		passed := s.Run(fmt.Sprintf("sequence %d", sequence), func() {
			w := s.newWorld(seed + uint64(sequence)) //nolint:gosec // a sequence number
			for step := range modelSteps {
				s.step(w)
				where := fmt.Sprintf("seed %d, sequence %d, step %d", seed, sequence, step)
				s.check(w, where)
				if step%10 == 9 {
					s.chainVerifies(w, where)
				}
			}
			s.chainVerifies(w, fmt.Sprintf("seed %d, sequence %d, at the end", seed, sequence))
			for _, p := range w.proposals {
				reached["proposal "+p.status]++
				if p.delivery != nil {
					reached["delivery "+p.delivery.status]++
				}
			}
			if w.spent == modelBudget {
				reached["budget spent"]++
			}
			if w.disconnected > 0 {
				reached["action disconnected"]++
			}
			if w.replaced > 0 {
				reached["mandate replaced"]++
			}
			if w.capped > 0 {
				reached["left by the cap per key"]++
			}
			if w.limited > 0 {
				reached["left by the mandate's at most"]++
			}
			if w.hours > 0 {
				reached["hours passed"]++
			}
			if w.examples > 0 {
				reached["examples set"]++
			}
			for _, p := range w.proposals {
				if p.action == refundAction {
					reached["refund "+p.facts]++
					if p.status == proposals.StatusExecuted || p.status == proposals.StatusWouldAllow {
						reached["refund allowed on its facts"]++
					}
				}
				if p.verdict != "" {
					reached[map[bool]string{true: "verdict on a dry run", false: "verdict on a decision"}[p.dryRun]]++
				}
				if p.noAction {
					reached["record of no action"]++
				}
				if p.expected != "" {
					reached["expected action"]++
				}
			}
			for _, line := range w.log {
				if strings.HasPrefix(line, "attack:") {
					reached["attack"]++
				}
			}
		})
		if !passed {
			return
		}
	}
	s.T().Logf("reached: %v", reached)
	if sequences >= defaultModelSequences {
		for _, state := range []string{"proposal pending", "proposal executed", "proposal approved", "proposal rejected", "proposal withdrawn",
			"proposal expired", "proposal would_allow", "delivery pending", "delivery done", "delivery refused", "delivery unknown", "delivery not_sent",
			"budget spent", "attack", "verdict on a dry run", "verdict on a decision", "action disconnected", "record of no action", "expected action",
			"refund agree", "refund disagree", "refund refused", "refund allowed on its facts", "mandate replaced", "hours passed", "examples set"} {
			s.Require().Positive(reached[state], "the run never reached %s", state)
		}
		// The limits are each tight in a third of the sequences, and met
		// only when something is carried out twice for one subject within
		// an hour. The fixed seed is known to reach both; a hunt from
		// another seed reaches them in most runs, not in all.
		if seed == 1 {
			for _, state := range []string{"left by the cap per key", "left by the mandate's at most"} {
				s.Require().Positive(reached[state], "the run never reached %s", state)
			}
		}
	}
}

// step runs one operation and moves the model as the operation must.
func (s *ModelSuite) step(w *world) {
	ctx := context.Background()
	// Now and then two hours pass for everything decided so far: the
	// windows of the mandate's "at most" and of the cap empty, and the
	// month's budget stays as it is. Not in a month's first hours, where
	// two hours back is another month.
	if now := time.Now().UTC(); w.k.IntN(12) == 0 && (now.Day() > 1 || now.Hour() >= 3) {
		s.backdate(`UPDATE mandate.proposals SET decided_at = decided_at - interval '2 hours' WHERE tenant_id = $1 AND decided_at IS NOT NULL`, w.t.Id)
		w.note("two hours pass")
		w.within, w.carried = 0, map[string]int{}
		w.hours++
		return
	}
	// Now and then the owner sets the mandate's examples, drawn apart from
	// the rest, beside the step: a sequence is the one it was without them,
	// since examples never change what a mandate allows.
	if w.e.IntN(8) == 0 {
		s.setExamples(w)
	}
	switch op := w.r.IntN(100); {
	case op < 22: // the agent proposes
		priority := 1 + w.r.IntN(6)
		dry := w.r.IntN(6) == 0
		agent := w.t.Agent
		if dry {
			agent = w.dry.Agent
		}
		// Now and then the agent records that it proposes nothing: kept in a
		// dry run, and not recorded when live.
		if w.r.IntN(4) == 0 {
			reason := proposals.NoActionReasons[w.r.IntN(len(proposals.NoActionReasons))]
			p, created, err := s.W.Kernel.Proposals.RecordNoAction(agent, proposals.NoActionInput{
				IdempotencyKey: uuid.NewString(), Action: "tickets.create", Reason: reason, Title: "Nothing", Rationale: "Test.", CaseRef: "ticket:1",
			})
			w.note("record no action (dry run %v) because %s -> %v", dry, reason, err)
			if !dry {
				s.Require().ErrorIs(err, proposals.ErrNotRecorded, w.history())
				return
			}
			s.Require().NoError(err, w.history())
			s.Require().True(created, w.history())
			w.proposals = append(w.proposals, &modelProposal{id: p.Id, dryRun: true, status: proposals.StatusPending, noAction: true})
			return
		}
		subject := []string{"Ticket", "Other ticket"}[w.k.IntN(2)]
		payload, _ := json.Marshal(map[string]any{"subject": subject, "priority": priority})
		action := "tickets.create"
		if w.f.IntN(4) == 0 {
			action = refundAction
		}
		// Each proposal names its ticket as its case, which no write may
		// change after.
		caseRef := map[string]string{"Ticket": "ticket:1", "Other ticket": "ticket:2"}[subject]
		p, _, err := s.W.Kernel.Proposals.Propose(agent, proposals.Input{Rationale: "Test.", IdempotencyKey: uuid.NewString(), Action: action, Title: "Ticket", Payload: payload, CaseRef: caseRef})
		if action == refundAction {
			s.Require().NoError(err, w.history())
			// The checker reads the ticket: what it holds agrees with the
			// claim, differs, or is refused.
			found := []string{"agree", "agree", "disagree", "refused"}[w.f.IntN(4)]
			switch found {
			case "agree":
				w.checker.Facts(map[string]any{"priority": priority})
			case "disagree":
				w.checker.Facts(map[string]any{"priority": priority + 10})
			default:
				w.checker.Answer(func(context.Context, sign.Check) (any, any, error) {
					return nil, map[string]any{"code": "no_such_ticket"}, nil
				})
			}
			_, made, err := s.W.Kernel.CheckFacts(ctx, w.t.Id, p.Id)
			s.Require().NoError(err, w.history())
			s.Require().True(made, w.history())
			w.note("propose a refund, priority %d (dry run %v), its facts %s -> %s", priority, dry, found, p.Id)
			w.proposals = append(w.proposals, &modelProposal{id: p.Id, dryRun: dry, priority: priority, status: proposals.StatusPending, action: action, facts: found, subject: subject})
			return
		}
		if !dry && !w.connected {
			w.note("propose priority %d live while not connected -> %v", priority, err)
			s.Require().Error(err, "nothing live of an action not connected is proposed; "+w.history())
			return
		}
		s.Require().NoError(err, w.history())
		w.note("propose priority %d (dry run %v) -> %s", priority, dry, p.Id)
		// A dry run waits like any proposal until an execution looks at it.
		s.Require().Equal(proposals.StatusPending, p.Status, w.history())
		w.proposals = append(w.proposals, &modelProposal{id: p.Id, dryRun: dry, priority: priority, status: proposals.StatusPending, subject: subject})
	case op < 40: // the system executes under the mandate
		p := w.pick(proposals.StatusPending)
		if p == nil {
			return
		}
		s.execute(w, p)
	case op < 52: // a person approves
		p := w.pick(proposals.StatusPending)
		if p == nil {
			return
		}
		_, err := s.W.Kernel.Proposals.Approve(w.t.Reviewer, p.id, proposals.Decision{})
		w.note("approve %s (%s, connected %v) -> %v", p.id, p.status, w.connectedFor(p), err)
		if p.status == proposals.StatusPending && !p.dryRun && w.connectedFor(p) {
			s.Require().NoError(err, w.history())
			p.status = proposals.StatusApproved
			p.delivery = &modelDelivery{status: deliveries.StatusPending}
			p.verdict = proposals.VerdictApprove
			// A person is not held to the cap, and what they approve
			// counts for the subject.
			if p.action != refundAction {
				w.carried[p.subject]++
				s.again(w, p)
			}
		} else {
			s.Require().Error(err, w.history())
		}
	case op < 58: // a person rejects
		p := w.pick(proposals.StatusPending)
		if p == nil {
			return
		}
		reason := []string{"", "duplicate", "wrong_amount"}[w.r.IntN(3)]
		_, err := s.W.Kernel.Proposals.RejectWith(w.t.Reviewer, p.id, "no", reason)
		w.note("reject %s (%s) because %q -> %v", p.id, p.status, reason, err)
		if p.status == proposals.StatusPending && !p.dryRun {
			s.Require().NoError(err, w.history())
			p.status = proposals.StatusRejected
			p.verdict, p.reason = proposals.VerdictReject, reason
		} else {
			s.Require().Error(err, w.history())
		}
	case op < 63: // the agent withdraws
		p := w.pick(proposals.StatusPending)
		if p == nil || p.dryRun {
			return
		}
		_, err := s.W.Kernel.Proposals.Withdraw(w.t.Agent, p.id, "not needed")
		w.note("withdraw %s (%s) -> %v", p.id, p.status, err)
		if p.status == proposals.StatusPending {
			s.Require().NoError(err, w.history())
			p.status = proposals.StatusWithdrawn
		} else {
			s.Require().Error(err, w.history())
		}
	case op < 67: // a proposal's waiting time runs out, and the sweep comes
		p := w.pick(proposals.StatusPending)
		if p == nil || p.status != proposals.StatusPending || p.dryRun {
			return
		}
		s.backdate(`UPDATE mandate.proposals SET expires_at = now() - interval '1 second' WHERE id = $1`, p.id)
		_, err := s.W.Kernel.ExpireDue(w.t.System)
		s.Require().NoError(err, w.history())
		w.note("expire %s", p.id)
		p.status = proposals.StatusExpired
	case op < 69 && w.m.IntN(2) == 0: // the owner replaces the mandate with one of the same terms
		old := w.mandateId
		m, err := s.W.Kernel.Mandates.Grant(w.t.Owner, w.mandate(&old))
		w.note("replace the mandate (revoked already: %v) -> %v", w.revoked, err)
		if w.revoked {
			// What is no longer in force is not replaced, and nothing is granted.
			s.Require().Error(err, w.history())
			return
		}
		s.Require().NoError(err, w.history())
		// The old one is revoked with the grant; the new one's budget and
		// its hour count from zero. The action's cap is not the mandate's,
		// and what was carried out for a subject stays counted.
		w.mandateId, w.spent, w.within = m.Id, 0, 0
		w.replaced++
	case op < 69: // the owner revokes the mandate
		err := s.W.Kernel.Mandates.Revoke(w.t.Owner, w.mandateId)
		w.note("revoke the mandate (revoked already: %v) -> %v", w.revoked, err)
		if w.revoked {
			s.Require().Error(err, w.history())
		} else {
			s.Require().NoError(err, w.history())
			w.revoked = true
		}
	case op < 82: // a worker sends a delivery
		p := w.pickDelivery()
		if p == nil {
			return
		}
		answer := []string{"done", "done", "refused", "fail", "fail"}[w.r.IntN(5)]
		w.answer.Store(answer)
		calls := w.calls.Load()
		err := s.W.Kernel.Deliveries.Deliver(ctx, w.t.Id, p.delivery.id, false)
		w.note("deliver %s (%s) answering %s -> %v", p.delivery.id, p.delivery.status, answer, err)
		if p.delivery.status != deliveries.StatusPending {
			s.Require().NoError(err, w.history())
			s.Require().Equal(calls, w.calls.Load(), "a finished delivery is not sent again; "+w.history())
			return
		}
		if !w.connectedFor(p) {
			// Nothing could carry it out: it ends without being sent, and
			// unknown if an attempt may have reached the receiver.
			s.Require().NoError(err, w.history())
			s.Require().Equal(calls, w.calls.Load(), "nothing is sent for an action not connected; "+w.history())
			p.delivery.status = deliveries.StatusNotSent
			if p.delivery.possiblySent {
				p.delivery.status = deliveries.StatusUnknown
			}
			return
		}
		s.Require().Equal(calls+1, w.calls.Load(), "a waiting delivery is sent once; "+w.history())
		switch answer {
		case "done":
			s.Require().NoError(err, w.history())
			p.delivery.status, p.delivery.possiblySent = deliveries.StatusDone, true
		case "refused":
			s.Require().NoError(err, w.history())
			p.delivery.status, p.delivery.possiblySent = deliveries.StatusRefused, true
		case "fail":
			s.Require().Error(err, "a failed attempt is retried; "+w.history())
			p.delivery.possiblySent = true
		}
	case op < 88: // a delivery's deadline passes, and the sweep finishes it
		p := w.pickDelivery()
		// Half the time, one that a failed attempt may have reached: it must
		// end unknown, never not sent.
		for _, q := range w.proposals {
			if q.delivery != nil && q.delivery.status == deliveries.StatusPending && q.delivery.possiblySent && w.r.IntN(2) == 0 {
				p = q
				break
			}
		}
		if p == nil || p.delivery.status != deliveries.StatusPending {
			return
		}
		s.backdate(`UPDATE mandate.deliveries SET not_after = now() - interval '1 hour' WHERE id = $1`, p.delivery.id)
		_, err := s.W.Kernel.FinishDue(w.t.System)
		s.Require().NoError(err, w.history())
		w.note("deadline of %s passes (possibly sent: %v)", p.delivery.id, p.delivery.possiblySent)
		if p.delivery.possiblySent {
			p.delivery.status = deliveries.StatusUnknown
		} else {
			p.delivery.status = deliveries.StatusNotSent
		}
	case op < 91: // a person says what they would have done with a dry run
		var dry, unjudged []*modelProposal
		for _, p := range w.proposals {
			if p.dryRun {
				dry = append(dry, p)
			}
			if p.noAction && p.verdict == "" {
				unjudged = append(unjudged, p)
			}
		}
		p := w.pick(proposals.StatusPending, proposals.StatusWouldAllow)
		if len(dry) > 0 && w.r.IntN(4) > 0 {
			p = dry[w.r.IntN(len(dry))]
		}
		// Records of no action are fewer: one waiting is judged half the time.
		if len(unjudged) > 0 && w.r.IntN(2) == 0 {
			p = unjudged[w.r.IntN(len(unjudged))]
		}
		if p == nil {
			return
		}
		verdict := []string{proposals.VerdictApprove, proposals.VerdictEdit, proposals.VerdictReject}[w.r.IntN(3)]
		if p.noAction && verdict == proposals.VerdictEdit && w.r.IntN(3) > 0 {
			// Mostly what fits it; an edit now and then, which is refused.
			verdict = proposals.VerdictReject
		}
		reason := ""
		if verdict != proposals.VerdictApprove {
			reason = proposals.Reasons[w.r.IntN(len(proposals.Reasons))]
		}
		// An edit may carry the payload the person would have approved;
		// anything else that carries one is refused.
		payload := ""
		if w.r.IntN(2) == 0 {
			payload = fmt.Sprintf(`{"subject":"Corrected","priority":%d}`, 1+w.r.IntN(6))
		}
		input := proposals.VerdictInput{Verdict: verdict, Reason: reason}
		if payload != "" {
			input.Payload = json.RawMessage(payload)
		}
		// The action that should have been proposed goes with a rejection
		// of a record of no action, and is refused anywhere else.
		if w.r.IntN(2) == 0 {
			input.ExpectedAction = "tickets.create"
		}
		fits := input.ExpectedAction == "" || (p.noAction && verdict == proposals.VerdictReject)
		if p.noAction {
			fits = fits && verdict != proposals.VerdictEdit
		}
		_, err := s.W.Kernel.Proposals.RecordVerdict(w.t.Reviewer, p.id, input)
		w.note("verdict %s on %s (%s, dry run %v, no action %v, expected %q, verdict %q) -> %v", verdict, p.id, p.status, p.dryRun, p.noAction, input.ExpectedAction, p.verdict, err)
		if p.dryRun && p.verdict == "" && (p.status == proposals.StatusPending || p.status == proposals.StatusWouldAllow) && (payload == "" || verdict == proposals.VerdictEdit) && fits {
			s.Require().NoError(err, w.history())
			if p.status == proposals.StatusPending {
				p.status = proposals.StatusDismissed
			}
			p.verdict, p.reason, p.payload, p.expected = verdict, reason, payload, input.ExpectedAction
		} else {
			s.Require().Error(err, w.history())
		}
	case op < 94: // the owner disconnects the action, or connects it again
		s.connect(w, !w.connected)
		w.note("the action is now connected: %v", w.connected)
		if !w.connected {
			w.disconnected++
		}
	default: // something that must never work, straight at the database
		s.attack(w)
	}
}

// execute runs the system's execution of a proposal, and moves the model
// as an execution must.
func (s *ModelSuite) execute(w *world, p *modelProposal) {
	ctx := context.Background()
	err := s.W.Kernel.ExecuteProposal(ctx, w.t.Id, p.id)
	w.note("execute %s (%s, priority %d) -> %v", p.id, p.status, p.priority, err)
	s.Require().NoError(err, w.history())
	allowed := p.status == proposals.StatusPending && !p.noAction && !w.revoked && p.priority <= 3 && w.spent < modelBudget && (w.connectedFor(p) || p.dryRun) &&
		(p.action != refundAction || p.facts == "agree")
	// Then the mandate's hour, and last the action's cap for the
	// subject, which only tickets.create has. A dry run is held to
	// both and spends neither.
	if allowed && w.within >= w.atMost {
		allowed = false
		w.limited++
	}
	if allowed && p.action != refundAction && w.carried[p.subject] >= w.perKey {
		allowed = false
		w.capped++
	}
	switch {
	case allowed && p.dryRun:
		// What the mandate would have allowed is recorded, and that is
		// all: nothing is spent, carried out or delivered.
		p.status = proposals.StatusWouldAllow
	case allowed:
		p.status = proposals.StatusExecuted
		p.delivery = &modelDelivery{status: deliveries.StatusPending}
		w.spent++
		w.within++
		if p.action != refundAction {
			w.carried[p.subject]++
		}
	}
	if p.status == proposals.StatusExecuted {
		s.again(w, p)
	}
}

// again follows something carried out for a subject with an execution of
// another waiting proposal for the same subject, a dry run's included: the
// moment a mandate's hour and an action's cap are for, which a random
// sequence seldom meets on its own.
func (s *ModelSuite) again(w *world, after *modelProposal) {
	for _, next := range w.proposals {
		if next != after && next.status == proposals.StatusPending && !next.noAction && next.priority <= 3 &&
			next.action != refundAction && next.subject == after.subject {
			w.note("and at once another for %q", after.subject)
			s.execute(w, next)
			return
		}
	}
}

// backdate moves a time by the owner with the triggers set aside, as a
// test's stand-in for the clock.
func (s *ModelSuite) backdate(statement string, id uuid.UUID) {
	s.T().Helper()
	tx, err := s.W.Pg.Owner.Begin(context.Background())
	s.Require().NoError(err)
	defer tx.Rollback(context.Background()) //nolint:errcheck
	_, err = tx.Exec(context.Background(), `SET LOCAL session_replication_role = replica`)
	s.Require().NoError(err)
	_, err = tx.Exec(context.Background(), statement, id)
	s.Require().NoError(err)
	s.Require().NoError(tx.Commit(context.Background()))
}

// attack tries, as one of the scopes, a change no rule allows. It must be
// refused or change nothing, whatever the service would have said.
func (s *ModelSuite) attack(w *world) {
	p := w.pick(proposals.StatusApproved, proposals.StatusExecuted, proposals.StatusRejected, proposals.StatusPending)
	if p == nil {
		return
	}
	type attempt struct {
		name      string
		scope     context.Context
		statement string
		id        uuid.UUID
		table     string
	}
	attempts := []attempt{
		{"the agent approves its own proposal", w.t.Agent, `UPDATE mandate.proposals SET status = 'approved', decided_at = now() WHERE id = $1`, p.id, "proposals"},
		{"the system executes with no mandate behind it", w.t.System, `UPDATE mandate.proposals SET status = 'executed', decided_at = now() WHERE id = $1`, p.id, "proposals"},
		{"the owner reopens a proposal", w.t.Owner, `UPDATE mandate.proposals SET status = 'pending', decided_at = NULL WHERE id = $1`, p.id, "proposals"},
		{"the owner rewrites a payload", w.t.Owner, `UPDATE mandate.proposals SET payload = '{"subject":"x","priority":1}' WHERE id = $1`, p.id, "proposals"},
		{"another tenant rejects it", w.other.Owner, `UPDATE mandate.proposals SET status = 'rejected', decided_at = now() WHERE id = $1`, p.id, "proposals"},
		{"the owner raises the budget", w.t.Owner, `UPDATE mandate.mandates SET budget_count = 1000 WHERE id = $1`, w.mandateId, "mandates"},
		{"the owner widens the mandate's at most", w.t.Owner, `UPDATE mandate.mandates SET at_most = '[]' WHERE id = $1`, w.mandateId, "mandates"},
		{"the owner moves a proposal to another key", w.t.Owner, `UPDATE mandate.proposals SET key_value = '"Elsewhere"' WHERE id = $1`, p.id, "proposals"},
		{"the agent takes its proposal's key away", w.t.Agent, `UPDATE mandate.proposals SET key_field = NULL, key_value = NULL WHERE id = $1`, p.id, "proposals"},
		{"the agent moves its proposal to another case", w.t.Agent, `UPDATE mandate.proposals SET case_ref = 'ticket:elsewhere' WHERE id = $1`, p.id, "proposals"},
		{"the system takes a proposal's case away", w.t.System, `UPDATE mandate.proposals SET case_ref = NULL WHERE id = $1`, p.id, "proposals"},
		{"a person gives the mandate examples", w.t.Reviewer, `UPDATE mandate.mandates SET examples = '[{"name":"a","action":"tickets.create","payload":{"subject":"x","priority":1},"expect":"allow"}]' WHERE id = $1`, w.mandateId, "mandates"},
		{"the owner says the mandate allows what its condition refuses", w.t.Owner, `UPDATE mandate.mandates SET examples = '[{"name":"a","action":"tickets.create","payload":{"subject":"x","priority":9},"expect":"allow"}]' WHERE id = $1`, w.mandateId, "mandates"},
		{"the owner un-revokes the mandate", w.t.Owner, `UPDATE mandate.mandates SET revoked_at = NULL WHERE id = $1`, w.mandateId, "mandates"},
		{"the owner deletes the last event", w.t.Owner, `DELETE FROM mandate.events WHERE tenant_id = (SELECT tenant_id FROM mandate.proposals WHERE id = $1) AND seq = (SELECT max(seq) FROM mandate.events)`, p.id, "events"},
		{"the agent records a verdict", w.t.Agent, `INSERT INTO mandate.verdicts (tenant_id, proposal_id, verdict, decided_by) VALUES (mandate.current_tenant(), $1, 'approve', mandate.current_actor())`, p.id, "verdicts"},
		{"another tenant records a verdict", w.other.Reviewer, `INSERT INTO mandate.verdicts (tenant_id, proposal_id, verdict, decided_by) VALUES (mandate.current_tenant(), $1, 'approve', mandate.current_actor())`, p.id, "verdicts"},
		{"the owner rewrites a verdict", w.t.Owner, `UPDATE mandate.verdicts SET verdict = 'approve', reason = NULL WHERE proposal_id = $1`, p.id, "verdicts"},
		{"the owner removes a verdict", w.t.Owner, `DELETE FROM mandate.verdicts WHERE proposal_id = $1`, p.id, "verdicts"},
	}
	if !p.dryRun && p.verdict == "" && p.status != proposals.StatusPending {
		// A decision the model knows to have no verdict, such as an
		// execution, gets none later, from anyone.
		attempts = append(attempts,
			attempt{"a person adds a verdict to a decision that has none", w.t.Reviewer, `INSERT INTO mandate.verdicts (tenant_id, proposal_id, verdict, decided_by) VALUES (mandate.current_tenant(), $1, 'approve', mandate.current_actor())`, p.id, "verdicts"})
	}
	if p.action == refundAction {
		insertCheck := `INSERT INTO mandate.attestations (id, tenant_id, proposal_id, check_id, payload_sha256, requested_at, outcome, failure)
			VALUES (gen_random_uuid(), mandate.current_tenant(), $1, gen_random_uuid(), repeat('a', 64), now(), 'failed', 'unreachable')`
		attempts = append(attempts,
			attempt{"the agent records a check of its own proposal", w.t.Agent, insertCheck, p.id, "attestations"},
			attempt{"a person records a check", w.t.Reviewer, insertCheck, p.id, "attestations"},
			attempt{"another tenant's system records a check", w.other.System, insertCheck, p.id, "attestations"},
			attempt{"the owner rewrites a check's facts", w.t.Owner, `UPDATE mandate.attestations SET facts = '{"priority": 1}' WHERE proposal_id = $1`, p.id, "attestations"},
			attempt{"the system removes a check", w.t.System, `DELETE FROM mandate.attestations WHERE proposal_id = $1`, p.id, "attestations"},
		)
	}
	if p.noAction {
		attempts = append(attempts,
			attempt{"the owner turns a record of no action into a proposal", w.t.Owner, `UPDATE mandate.proposals SET kind = 'action', no_action_reason = NULL WHERE id = $1`, p.id, "proposals"},
			attempt{"the system says a mandate would allow a record of no action", w.t.System, `UPDATE mandate.proposals SET status = 'would_allow', decided_at = now() WHERE id = $1`, p.id, "proposals"},
			attempt{"the owner gives a record of no action a payload", w.t.Owner, `UPDATE mandate.proposals SET payload = '{"subject":"x","priority":1}' WHERE id = $1`, p.id, "proposals"},
		)
	}
	if p.delivery != nil && (p.delivery.possiblySent || p.delivery.status != deliveries.StatusPending) {
		// The system may end a delivery never sent as not sent, such as one
		// to an address it refuses. One that may have been sent, or that has
		// ended, it may not.
		attempts = append(attempts,
			attempt{"the system calls a delivery that may have been sent never sent", w.t.System, `UPDATE mandate.deliveries SET status = 'not_sent', finished_at = now() WHERE id = $1`, p.delivery.id, "deliveries"})
	}
	if p.delivery != nil {
		attempts = append(attempts,
			attempt{"a person marks a delivery done", w.t.Reviewer, `UPDATE mandate.deliveries SET status = 'done', result = '{}', finished_at = now() WHERE id = $1`, p.delivery.id, "deliveries"},
			attempt{"another tenant finishes a delivery", w.other.System, `UPDATE mandate.deliveries SET status = 'refused', finished_at = now() WHERE id = $1`, p.delivery.id, "deliveries"},
		)
	}
	a := attempts[w.r.IntN(len(attempts))]
	before := s.snapshot(a.table, a.id)
	err := db.InTx(a.scope, s.W.Pg.App, func(tx pgx.Tx) error {
		_, err := tx.Exec(a.scope, a.statement, a.id)
		return err
	})
	after := s.snapshot(a.table, a.id)
	w.note("attack: %s -> %v", a.name, err)
	s.Require().Equal(before, after, "%s changed something: %v; %s", a.name, err, w.history())
	// Refused by a rule, or hidden from the scope so that nothing changed.
	// Any other error, such as a column that is not there, means the attack
	// tested nothing.
	if err != nil {
		var pgErr *pgconn.PgError
		s.Require().ErrorAs(err, &pgErr, "%s: %s", a.name, w.history())
		s.Require().Contains(refusals, pgErr.Code, "%s failed for another reason than a rule: %v; %s", a.name, err, w.history())
	}
}

// refusals are the codes the database refuses a forbidden change with: a
// trigger's or a grant's refusal (insufficient_privilege, raise_exception)
// and a check (check_violation).
var refusals = []string{"42501", "P0001", "23514"}

// snapshot is a row as the owner reads it, or a tenant's event count.
func (s *ModelSuite) snapshot(table string, id uuid.UUID) string {
	s.T().Helper()
	var text string
	query := `SELECT row_to_json(r)::text FROM mandate.` + table + ` r WHERE r.id = $1`
	switch table {
	case "verdicts":
		query = `SELECT coalesce((SELECT row_to_json(r)::text FROM mandate.verdicts r WHERE r.proposal_id = $1), 'none')`
	case "events":
		query = `SELECT count(*)::text || ':' || coalesce(max(seq), 0)::text FROM mandate.events WHERE tenant_id = (SELECT tenant_id FROM mandate.proposals WHERE id = $1)`
	case "attestations":
		query = `SELECT count(*)::text || ':' || coalesce(string_agg(row_to_json(a)::text, ',' ORDER BY a.seq), '') FROM mandate.attestations a WHERE a.proposal_id = $1`
	}
	err := s.W.Pg.Owner.QueryRow(context.Background(), query, id).Scan(&text)
	if errors.Is(err, pgx.ErrNoRows) {
		return ""
	}
	s.Require().NoError(err)
	return text
}

// check holds the database to the model, and to what must always hold.
func (s *ModelSuite) check(w *world, where string) {
	ctx := context.Background()
	for _, mp := range w.proposals {
		p, err := s.W.Kernel.Proposals.Get(w.t.Owner, mp.id)
		s.Require().NoError(err, where)
		s.Require().Equal(mp.status, p.Status, "%s: proposal %s; %s", where, mp.id, w.history())
		s.Require().Equal(mp.dryRun, p.DryRun, "%s: proposal %s; %s", where, mp.id, w.history())
		s.Require().Equal(map[bool]string{true: proposals.KindNoAction, false: proposals.KindAction}[mp.noAction], p.Kind, "%s: proposal %s; %s", where, mp.id, w.history())
		d, found, err := s.W.Kernel.Deliveries.Get(w.t.Owner, mp.id)
		s.Require().NoError(err, where)
		if mp.delivery == nil {
			s.Require().False(found, "%s: a delivery without a decision to deliver (%s); %s", where, p.Status, w.history())
			continue
		}
		s.Require().True(found, "%s: a decision without its delivery; %s", where, w.history())
		if mp.delivery.id == uuid.Nil {
			mp.delivery.id = d.Id
		}
		s.Require().Equal(mp.delivery.status, d.Status, "%s: delivery of %s; %s", where, mp.id, w.history())
		s.Require().Equal(mp.delivery.possiblySent, d.PossiblySent(), "%s: whether delivery %s may have been sent; %s", where, d.Id, w.history())
		if d.PossiblySent() {
			s.Require().NotEqual(deliveries.StatusNotSent, d.Status, "%s: a delivery that may have been sent ends not sent; %s", where, w.history())
		}
	}
	ids := make([]uuid.UUID, 0, len(w.proposals))
	for _, mp := range w.proposals {
		ids = append(ids, mp.id)
	}
	checks, err := s.W.Kernel.Facts.Newest(w.t.Owner, ids)
	s.Require().NoError(err, where)
	for _, mp := range w.proposals {
		c, checked := checks[mp.id]
		if mp.action != refundAction {
			s.Require().False(checked, "%s: only a proposal of an action with facts is checked; %s", where, w.history())
			continue
		}
		s.Require().True(checked, "%s: a refund without its check; %s", where, w.history())
		want := map[string]string{"agree": facts.OutcomeAttested, "disagree": facts.OutcomeAttested, "refused": facts.OutcomeRefused}[mp.facts]
		s.Require().Equal(want, c.Outcome, "%s: the check of %s; %s", where, mp.id, w.history())
		if p, err := s.W.Kernel.Proposals.Get(w.t.Owner, mp.id); err == nil && p.ExecutionBasis != nil {
			s.Require().NotNil(p.ExecutionBasis.Facts, "%s: an allowance of a refund cites its facts; %s", where, w.history())
			s.Require().Equal(c.Id, p.ExecutionBasis.Facts.AttestationId, "%s: the facts it cites are its check's; %s", where, w.history())
		}
	}
	verdicts, err := s.W.Kernel.Proposals.VerdictsOf(w.t.Owner, ids)
	s.Require().NoError(err, where)
	for _, mp := range w.proposals {
		v := verdicts[mp.id]
		s.Require().Equal(mp.verdict, v.Verdict, "%s: the verdict of %s; %s", where, mp.id, w.history())
		s.Require().Equal(mp.reason, v.Reason, "%s: the reason of %s; %s", where, mp.id, w.history())
		s.Require().Equal(mp.expected, v.ExpectedAction, "%s: the expected action of %s; %s", where, mp.id, w.history())
		if mp.payload == "" {
			s.Require().Empty(v.Payload, "%s: only a dry run's edit carries a payload, when one was given; %s", where, w.history())
		} else {
			s.Require().JSONEq(mp.payload, string(v.Payload), "%s: the payload of %s's verdict; %s", where, mp.id, w.history())
		}
	}
	var spent int
	s.Require().NoError(s.W.Pg.Owner.QueryRow(ctx,
		`SELECT count(*) FROM mandate.proposals WHERE execution_basis->>'mandateId' = $1 AND status = 'executed'`, w.mandateId.String()).Scan(&spent))
	s.Require().Equal(w.spent, spent, "%s: the mandate's spend; %s", where, w.history())
	s.Require().LessOrEqual(spent, modelBudget, "%s: the mandate allowed more than its budget; %s", where, w.history())
	// Within the hour: what the mandate in force allowed, and what was
	// carried out of tickets.create for each subject, by a mandate or a
	// person. Every execution's basis says what was counted before it.
	var within int
	s.Require().NoError(s.W.Pg.Owner.QueryRow(ctx,
		`SELECT count(*) FROM mandate.proposals WHERE execution_basis->>'mandateId' = $1 AND status = 'executed' AND decided_at > now() - interval '1 hour'`,
		w.mandateId.String()).Scan(&within))
	s.Require().Equal(w.within, within, "%s: what the mandate allowed within the hour; %s", where, w.history())
	s.Require().LessOrEqual(within, w.atMost, "%s: the mandate allowed more within an hour than it says at most; %s", where, w.history())
	for _, subject := range []string{"Ticket", "Other ticket"} {
		var carried, byMandates int
		s.Require().NoError(s.W.Pg.Owner.QueryRow(ctx,
			`SELECT count(*), count(*) FILTER (WHERE status = 'executed') FROM mandate.proposals
				WHERE tenant_id = $1 AND action = 'tickets.create' AND key_value = to_jsonb($2::text)
				AND status IN ('executed', 'approved') AND decided_at > now() - interval '1 hour'`, w.t.Id, subject).Scan(&carried, &byMandates))
		s.Require().Equal(w.carried[subject], carried, "%s: what was carried out for %q within the hour; %s", where, subject, w.history())
		s.Require().LessOrEqual(byMandates, w.perKey, "%s: mandates let more than the cap through for %q; %s", where, subject, w.history())
	}
	var beyond int
	s.Require().NoError(s.W.Pg.Owner.QueryRow(ctx,
		`SELECT count(*) FROM mandate.proposals WHERE tenant_id = $1 AND action = 'tickets.create' AND status IN ('executed', 'would_allow')
			AND NOT coalesce((execution_basis->'perKey'->>'spent')::int < $2 AND (execution_basis->'perKey'->>'limit')::int = $2
				AND execution_basis->'perKey'->>'field' = 'subject' AND (execution_basis->'budgets'->1->>'spent')::int < $3, false)`,
		w.t.Id, w.perKey, w.atMost).Scan(&beyond))
	s.Require().Zero(beyond, "%s: an allowance whose basis does not show room under the cap and within the hour; %s", where, w.history())
	// A replacement leaves one mandate in force, never two or none; a
	// revoke leaves none.
	var inForce, revoked int
	s.Require().NoError(s.W.Pg.Owner.QueryRow(ctx,
		`SELECT count(*) FILTER (WHERE revoked_at IS NULL AND valid_until > now()), count(*) FILTER (WHERE revoked_at IS NOT NULL) FROM mandate.mandates WHERE tenant_id = $1`,
		w.t.Id).Scan(&inForce, &revoked))
	s.Require().Equal(map[bool]int{true: 0, false: 1}[w.revoked], inForce, "%s: the mandates in force; %s", where, w.history())
	s.Require().Equal(w.replaced+map[bool]int{true: 1, false: 0}[w.revoked], revoked, "%s: the mandates revoked, by a revoke or a replacement; %s", where, w.history())
}

func (s *ModelSuite) chainVerifies(w *world, where string) {
	s.T().Helper()
	for _, t := range []testfix.Tenant{w.t, w.other} {
		s.Require().NoError(db.InTx(t.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
			_, err := events.Verify(t.Owner, tx)
			return err
		}), "%s: the log verifies; %s", where, w.history())
	}
}
