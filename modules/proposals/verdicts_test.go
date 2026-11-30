package proposals_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/internal/testfix"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

// A person's verdict on a proposal: written by a live decision, and on a dry
// run what they would have done (docs/design-reviewing.md).
type VerdictsSuite struct {
	IntegrationSuite
}

func TestVerdictsSuite(t *testing.T) {
	suite.Run(t, new(VerdictsSuite))
}

func (s *VerdictsSuite) proposeAs(ctx context.Context, action string) proposals.Proposal {
	s.T().Helper()
	p, _, err := s.W.Kernel.Proposals.Propose(ctx, proposals.Input{Rationale: "Why.", IdempotencyKey: uuid.NewString(), Action: action, Title: "T", Payload: json.RawMessage(`{"amount":5}`)})
	s.Require().NoError(err)
	return p
}

func (s *VerdictsSuite) verdictOf(ctx context.Context, id uuid.UUID) (proposals.Verdict, bool) {
	s.T().Helper()
	verdicts, err := s.W.Kernel.Proposals.VerdictsOf(ctx, []uuid.UUID{id})
	s.Require().NoError(err)
	v, ok := verdicts[id]
	return v, ok
}

// lastEvent is the newest event of a type about a proposal.
func (s *VerdictsSuite) lastEvent(ctx context.Context, id uuid.UUID, eventType string) map[string]any {
	s.T().Helper()
	var found map[string]any
	s.Require().NoError(db.InTx(ctx, s.W.Pg.App, func(tx pgx.Tx) error {
		list, err := events.List(ctx, tx, &id, 0)
		for _, e := range list {
			if e.Type == eventType {
				found = map[string]any{}
				s.Require().NoError(json.Unmarshal(e.Payload, &found))
			}
		}
		return err
	}))
	s.Require().NotNil(found, "no %s about %s", eventType, id)
	return found
}

// decideAndJudge runs a decision and a verdict on it in one transaction, as
// the app role in the scope of ctx, past the service.
func (s *VerdictsSuite) decideAndJudge(ctx context.Context, decide, judge string, id uuid.UUID, verdict string, reason any) error {
	return db.InTx(ctx, s.W.Pg.App, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, decide, id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, judge, id, verdict, reason)
		return err
	})
}

// A dry run a mandate would have allowed.
func (s *VerdictsSuite) wouldAllow(t testfix.Tenant, dry testfix.DryRun) proposals.Proposal {
	s.T().Helper()
	_, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &dry.Id, Actions: []string{"test.*"}, MaxRisk: mandates.RiskLow, BudgetCount: 10, PolicyRef: "P", Days: 30})
	s.Require().NoError(err)
	p := s.proposeAs(dry.Agent, "test.low")
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, p.Id))
	after, err := s.W.Kernel.Proposals.Get(t.Owner, p.Id)
	s.Require().NoError(err)
	s.Require().Equal(proposals.StatusWouldAllow, after.Status)
	return after
}

func (s *VerdictsSuite) Test_ALiveDecisionWritesItsVerdict() {
	t := s.W.NewTenant(s.T(), "Acme")

	approved := s.proposeAs(t.Agent, "test.manual")
	_, err := s.W.Kernel.Proposals.Approve(t.Reviewer, approved.Id, proposals.Decision{})
	s.Require().NoError(err)
	v, ok := s.verdictOf(t.Owner, approved.Id)
	s.Require().True(ok)
	s.Require().Equal(proposals.VerdictApprove, v.Verdict)
	s.Require().Empty(v.Reason)
	s.Require().Equal(t.ReviewerId, v.DecidedBy, "the database names who")

	edited := s.proposeAs(t.Agent, "test.manual")
	_, err = s.W.Kernel.Proposals.Approve(t.Reviewer, edited.Id, proposals.Decision{Payload: json.RawMessage(`{"amount":4}`)})
	s.Require().NoError(err)
	v, _ = s.verdictOf(t.Owner, edited.Id)
	s.Require().Equal(proposals.VerdictEdit, v.Verdict)

	rejected := s.proposeAs(t.Agent, "test.manual")
	_, err = s.W.Kernel.Proposals.RejectWith(t.Reviewer, rejected.Id, "the amount is off", "wrong_amount")
	s.Require().NoError(err)
	v, _ = s.verdictOf(t.Owner, rejected.Id)
	s.Require().Equal(proposals.Verdict{ProposalId: rejected.Id, Verdict: proposals.VerdictReject, Reason: "wrong_amount", DecidedBy: t.ReviewerId, DecidedAt: v.DecidedAt}, v)
	s.Require().Equal("wrong_amount", s.lastEvent(t.Owner, rejected.Id, "proposal.rejected")["reason"])

	plain := s.proposeAs(t.Agent, "test.manual")
	_, err = s.W.Kernel.Proposals.Reject(t.Reviewer, plain.Id, "no")
	s.Require().NoError(err)
	v, _ = s.verdictOf(t.Owner, plain.Id)
	s.Require().Equal(proposals.VerdictReject, v.Verdict)
	s.Require().Empty(v.Reason, "a live rejection may give no reason")

	// An approval with an edit may say why; one that changes nothing may
	// not, even when the "edit" is the payload as it was.
	cut := s.proposeAs(t.Agent, "test.manual")
	_, err = s.W.Kernel.Proposals.Approve(t.Reviewer, cut.Id, proposals.Decision{Payload: json.RawMessage(`{"amount":3}`), Reason: "wrong_amount"})
	s.Require().NoError(err)
	v, _ = s.verdictOf(t.Owner, cut.Id)
	s.Require().Equal(proposals.VerdictEdit, v.Verdict)
	s.Require().Equal("wrong_amount", v.Reason)
	s.Require().Equal("wrong_amount", s.lastEvent(t.Owner, cut.Id, "proposal.approved")["reason"])

	// What a decision is refused for, nothing is written for.
	other := s.proposeAs(t.Agent, "test.manual")
	_, err = s.W.Kernel.Proposals.RejectWith(t.Reviewer, other.Id, "", "because")
	s.code(err, fault.InvalidArgument)
	_, err = s.W.Kernel.Proposals.Approve(t.Reviewer, other.Id, proposals.Decision{Reason: "wrong_amount"})
	s.code(err, fault.InvalidArgument)
	_, err = s.W.Kernel.Proposals.Approve(t.Reviewer, other.Id, proposals.Decision{Payload: json.RawMessage(`{"amount":5}`), Reason: "wrong_amount"})
	s.code(err, fault.InvalidArgument)
	_, err = s.W.Kernel.Proposals.Approve(t.Reviewer, other.Id, proposals.Decision{Payload: json.RawMessage(`{"amount":4}`), Reason: "rude"})
	s.code(err, fault.InvalidArgument)
	still, err := s.W.Kernel.Proposals.Get(t.Owner, other.Id)
	s.Require().NoError(err)
	s.Require().Equal(proposals.StatusPending, still.Status, "a refused approval leaves it waiting")
	_, ok = s.verdictOf(t.Owner, other.Id)
	s.Require().False(ok)

	// A mandate's execution is nobody's view.
	_, err = s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &t.AgentId, Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 5, PolicyRef: "P", Days: 30})
	s.Require().NoError(err)
	executed := s.proposeAs(t.Agent, "test.low")
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, executed.Id))
	_, ok = s.verdictOf(t.Owner, executed.Id)
	s.Require().False(ok)

	// A live proposal's verdict is its decision, never a second one.
	_, err = s.W.Kernel.Proposals.RecordVerdict(t.Reviewer, approved.Id, proposals.VerdictInput{Verdict: proposals.VerdictApprove})
	s.code(err, fault.FailedPrecondition)
	s.verifyChain(t.Owner)
}

func (s *VerdictsSuite) Test_APersonSaysWhatTheyWouldHaveDoneWithADryRun() {
	t := s.W.NewTenant(s.T(), "Acme")
	dry := s.W.DryRunAgent(s.T(), t)

	// One that waits: the verdict sets it aside.
	waiting := s.proposeAs(dry.Agent, "test.manual")
	after, err := s.W.Kernel.Proposals.RecordVerdict(t.Reviewer, waiting.Id, proposals.VerdictInput{Verdict: proposals.VerdictReject, Reason: "wrong_amount", Note: " 4, not 5 "})
	s.Require().NoError(err)
	s.Require().Equal(proposals.StatusDismissed, after.Status)
	s.Require().Empty(after.DecisionNote, "the note is the verdict's")
	v, ok := s.verdictOf(t.Owner, waiting.Id)
	s.Require().True(ok)
	s.Require().Equal(proposals.Verdict{ProposalId: waiting.Id, Verdict: proposals.VerdictReject, Reason: "wrong_amount", Note: "4, not 5", DecidedBy: t.ReviewerId, DecidedAt: v.DecidedAt}, v)
	types := s.eventTypes(t.Owner, waiting.Id)
	s.Require().Equal([]string{"proposal.created", "proposal.dismissed", "proposal.verdict"}, types[len(types)-3:])
	logged := s.lastEvent(t.Owner, waiting.Id, "proposal.verdict")
	s.Require().Equal(map[string]any{"action": "test.manual", "verdict": "reject", "reason": "wrong_amount", "noteChars": float64(8), "dryRun": true}, logged,
		"the log holds the verdict and the note's length, not the note")
	s.Require().NotContains(s.W.Applied(), waiting.Id, "nothing is carried out")

	// One a mandate would have allowed: it stays so, with the verdict.
	allowed := s.wouldAllow(t, dry)
	after, err = s.W.Kernel.Proposals.RecordVerdict(t.Owner, allowed.Id, proposals.VerdictInput{Verdict: proposals.VerdictApprove})
	s.Require().NoError(err)
	s.Require().Equal(proposals.StatusWouldAllow, after.Status)
	v, _ = s.verdictOf(t.Owner, allowed.Id)
	s.Require().Equal(proposals.VerdictApprove, v.Verdict)
	s.Require().Equal(t.OwnerId, v.DecidedBy)
	spent, err := s.W.Kernel.Mandates.Spent(t.Owner, allowed.ExecutionBasis.MandateId)
	s.Require().NoError(err)
	s.Require().Zero(spent, "a verdict spends nothing")
	s.Require().NotContains(s.W.Applied(), allowed.Id, "nothing is carried out")

	// One verdict each.
	_, err = s.W.Kernel.Proposals.RecordVerdict(t.Reviewer, allowed.Id, proposals.VerdictInput{Verdict: proposals.VerdictReject, Reason: "other"})
	s.code(err, fault.FailedPrecondition)
	_, err = s.W.Kernel.Proposals.RecordVerdict(t.Reviewer, waiting.Id, proposals.VerdictInput{Verdict: proposals.VerdictApprove})
	s.code(err, fault.FailedPrecondition)

	// A dry run set aside without a verdict, or withdrawn, takes none.
	dismissed := s.proposeAs(dry.Agent, "test.manual")
	_, err = s.W.Kernel.Proposals.Dismiss(t.Reviewer, dismissed.Id, "seen")
	s.Require().NoError(err)
	_, err = s.W.Kernel.Proposals.RecordVerdict(t.Reviewer, dismissed.Id, proposals.VerdictInput{Verdict: proposals.VerdictApprove})
	s.code(err, fault.FailedPrecondition)
	withdrawn := s.proposeAs(dry.Agent, "test.manual")
	_, err = s.W.Kernel.Proposals.Withdraw(dry.Agent, withdrawn.Id, "not needed")
	s.Require().NoError(err)
	_, err = s.W.Kernel.Proposals.RecordVerdict(t.Reviewer, withdrawn.Id, proposals.VerdictInput{Verdict: proposals.VerdictApprove})
	s.code(err, fault.FailedPrecondition)
	s.verifyChain(t.Owner)
}

func (s *VerdictsSuite) Test_AVerdictThatBreaksTheRulesIsRefused() {
	t := s.W.NewTenant(s.T(), "Acme")
	dry := s.W.DryRunAgent(s.T(), t)
	p := s.proposeAs(dry.Agent, "test.manual")
	for name, test := range map[string]struct {
		input proposals.VerdictInput
		code  fault.Code
	}{
		"no verdict":               {proposals.VerdictInput{}, fault.InvalidArgument},
		"an unknown verdict":       {proposals.VerdictInput{Verdict: "maybe"}, fault.InvalidArgument},
		"an approval with reason":  {proposals.VerdictInput{Verdict: proposals.VerdictApprove, Reason: "other"}, fault.InvalidArgument},
		"a rejection with none":    {proposals.VerdictInput{Verdict: proposals.VerdictReject}, fault.InvalidArgument},
		"an edit with none":        {proposals.VerdictInput{Verdict: proposals.VerdictEdit}, fault.InvalidArgument},
		"a reason not on the list": {proposals.VerdictInput{Verdict: proposals.VerdictReject, Reason: "rude"}, fault.InvalidArgument},
		"a note too long":          {proposals.VerdictInput{Verdict: proposals.VerdictApprove, Note: strings.Repeat("x", 1001)}, fault.InvalidArgument},
	} {
		_, err := s.W.Kernel.Proposals.RecordVerdict(t.Reviewer, p.Id, test.input)
		s.code(err, test.code)
		s.Require().NotEmpty(name)
	}
	_, err := s.W.Kernel.Proposals.RecordVerdict(dry.Agent, p.Id, proposals.VerdictInput{Verdict: proposals.VerdictApprove})
	s.code(err, fault.PermissionDenied)
	_, err = s.W.Kernel.Proposals.RecordVerdict(t.Reviewer, uuid.New(), proposals.VerdictInput{Verdict: proposals.VerdictApprove})
	s.code(err, fault.NotFound)
	other := s.W.NewTenant(s.T(), "Other")
	_, err = s.W.Kernel.Proposals.RecordVerdict(other.Reviewer, p.Id, proposals.VerdictInput{Verdict: proposals.VerdictApprove})
	s.code(err, fault.NotFound)
	still, err := s.W.Kernel.Proposals.Get(t.Owner, p.Id)
	s.Require().NoError(err)
	s.Require().Equal(proposals.StatusPending, still.Status)
	_, ok := s.verdictOf(t.Owner, p.Id)
	s.Require().False(ok)
}

// The database holds a verdict to its proposal, whatever writes it.
func (s *VerdictsSuite) Test_TheDatabaseHoldsAVerdictToItsProposal() {
	t := s.W.NewTenant(s.T(), "Acme")
	dry := s.W.DryRunAgent(s.T(), t)
	insert := `INSERT INTO mandate.verdicts (tenant_id, proposal_id, verdict, reason, decided_by) VALUES (mandate.current_tenant(), $1, $2, $3, mandate.current_actor())`

	waitingLive := s.proposeAs(t.Agent, "test.manual")
	s.refused(t.Agent, insert, waitingLive.Id, "approve", nil)
	s.refused(t.Reviewer, insert, waitingLive.Id, "approve", nil)

	// A live decision made by another person, or in another transaction,
	// or of another kind, is not this verdict's.
	decided := s.proposeAs(t.Agent, "test.manual")
	_, err := s.W.Kernel.Proposals.Approve(t.Owner, decided.Id, proposals.Decision{})
	s.Require().NoError(err)
	s.refused(t.Reviewer, insert, decided.Id, "approve", nil)
	// A decision without its verdict does not commit.
	bare := s.proposeAs(t.Agent, "test.manual")
	s.refused(t.Reviewer, `UPDATE mandate.proposals SET status = 'approved' WHERE id = $1`, bare.Id)
	s.refused(t.Reviewer, `UPDATE mandate.proposals SET status = 'rejected' WHERE id = $1`, bare.Id)
	after, err := s.W.Kernel.Proposals.Get(t.Owner, bare.Id)
	s.Require().NoError(err)
	s.Require().Equal(proposals.StatusPending, after.Status)
	// One decided past every rule, by whoever owns the database, gets no
	// verdict later from a person.
	earlier := s.proposeAs(t.Agent, "test.manual")
	s.Require().NoError(s.W.Pg.Tamper(context.Background(), `UPDATE mandate.proposals SET status = 'approved', decided_by = $2, decided_at = now() - interval '1 minute' WHERE id = $1`, earlier.Id, t.ReviewerId))
	s.refused(t.Reviewer, insert, earlier.Id, "approve", nil)
	mismatch := s.proposeAs(t.Agent, "test.manual")
	err = s.decideAndJudge(t.Reviewer, `UPDATE mandate.proposals SET status = 'approved' WHERE id = $1`, insert, mismatch.Id, "reject", nil)
	s.Require().Equal(fault.Name(fault.PermissionDenied), fault.Name(fault.CodeOf(fault.FromDb(err))), "an approval judged a rejection: %v", err)
	s.Require().NoError(s.decideAndJudge(t.Reviewer, `UPDATE mandate.proposals SET status = 'rejected' WHERE id = $1`, insert, mismatch.Id, "reject", "duplicate"),
		"a rejection and its verdict, in one transaction, by the person who made it")

	// A dry run: only one a mandate would have allowed, or one set aside
	// in the same transaction, and an edit or a rejection says why.
	waitingDry := s.proposeAs(dry.Agent, "test.manual")
	s.refused(t.Reviewer, insert, waitingDry.Id, "approve", nil)
	_, err = s.W.Kernel.Proposals.Dismiss(t.Reviewer, waitingDry.Id, "")
	s.Require().NoError(err)
	s.refused(t.Reviewer, insert, waitingDry.Id, "approve", nil)
	allowed := s.wouldAllow(t, dry)
	s.invalid(t.Reviewer, insert, allowed.Id, "reject", nil)
	s.invalid(t.Reviewer, insert, allowed.Id, "approve", "other")
	s.invalid(t.Reviewer, insert, allowed.Id, "approve", "because")
	s.Require().NoError(s.exec(t.Reviewer, insert, allowed.Id, "edit", "needs_info"))

	// The database sets who and when, never the caller.
	v, ok := s.verdictOf(t.Owner, allowed.Id)
	s.Require().True(ok)
	s.Require().Equal(t.ReviewerId, v.DecidedBy)
	other := s.proposeAs(dry.Agent, "test.low")
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, other.Id))
	s.Require().NoError(s.exec(t.Reviewer, `INSERT INTO mandate.verdicts (tenant_id, proposal_id, verdict, decided_by, decided_at) VALUES (mandate.current_tenant(), $1, 'approve', $2, now() - interval '1 year')`, other.Id, t.OwnerId))
	v, _ = s.verdictOf(t.Owner, other.Id)
	s.Require().Equal(t.ReviewerId, v.DecidedBy)
	s.Require().WithinDuration(time.Now(), v.DecidedAt, time.Minute)

	// Never changed or removed.
	s.refused(t.Owner, `UPDATE mandate.verdicts SET verdict = 'reject', reason = 'other' WHERE proposal_id = $1`, allowed.Id)
	s.refused(t.Owner, `DELETE FROM mandate.verdicts WHERE proposal_id = $1`, allowed.Id)

	// Another tenant sees none of it, and writes nothing to it.
	stranger := s.W.NewTenant(s.T(), "Other")
	var seen int
	s.Require().NoError(db.InTx(stranger.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
		return tx.QueryRow(stranger.Owner, `SELECT count(*) FROM mandate.verdicts`).Scan(&seen)
	}))
	s.Require().Zero(seen, "another tenant reads no verdict")
	strangerDry := s.W.DryRunAgent(s.T(), stranger)
	_, err = s.W.Kernel.Mandates.Grant(stranger.Owner, mandates.Input{AgentId: &strangerDry.Id, Actions: []string{"test.*"}, MaxRisk: mandates.RiskLow, BudgetCount: 10, PolicyRef: "P", Days: 30})
	s.Require().NoError(err)
	s.Require().Error(s.exec(stranger.Reviewer, `INSERT INTO mandate.verdicts (tenant_id, proposal_id, verdict, decided_by) VALUES ($1, $2, 'approve', mandate.current_actor())`, t.Id, other.Id),
		"nor writes one into another tenant")
	s.refused(stranger.Reviewer, insert, other.Id, "approve", nil)
}

// Two people give the same dry run a verdict at once: one is recorded, the
// other is told it has one, and the log names one.
func (s *VerdictsSuite) Test_TwoVerdictsAtOnceHaveOneWinner() {
	for round := range 5 {
		t := s.W.NewTenant(s.T(), "Acme")
		dry := s.W.DryRunAgent(s.T(), t)
		allowed := s.wouldAllow(t, dry)
		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make([]error, 2)
		for i, person := range []context.Context{t.Owner, t.Reviewer} {
			wg.Go(func() {
				<-start
				_, errs[i] = s.W.Kernel.Proposals.RecordVerdict(person, allowed.Id, proposals.VerdictInput{Verdict: proposals.VerdictReject, Reason: "duplicate"})
			})
		}
		close(start)
		wg.Wait()
		won := 0
		for _, err := range errs {
			if err == nil {
				won++
				continue
			}
			s.code(err, fault.FailedPrecondition)
		}
		s.Require().Equal(1, won, "round %d: %v", round, errs)
		count := 0
		for _, e := range s.eventTypes(t.Owner, allowed.Id) {
			if e == "proposal.verdict" {
				count++
			}
		}
		s.Require().Equal(1, count, "round %d", round)
	}
}

// A dry run's edit keeps the payload the person would have approved, held to
// the action's schema; nothing else carries one.
func (s *VerdictsSuite) Test_ADryRunsEditKeepsThePayloadItWouldHaveApproved() {
	t := s.W.NewTenant(s.T(), "Acme")
	_, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{Key: "items.refund", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorNone,
		Schema: json.RawMessage(`{"type":"object","required":["amount"],"properties":{"amount":{"type":"number"}},"additionalProperties":false}`)})
	s.Require().NoError(err)
	dry := s.W.DryRunAgent(s.T(), t)
	propose := func() proposals.Proposal {
		p, _, err := s.W.Kernel.Proposals.Propose(dry.Agent, proposals.Input{Rationale: "Why.", IdempotencyKey: uuid.NewString(), Action: "items.refund", Title: "T", Payload: json.RawMessage(`{"amount":50}`)})
		s.Require().NoError(err)
		return p
	}

	p := propose()
	_, err = s.W.Kernel.Proposals.RecordVerdict(t.Reviewer, p.Id, proposals.VerdictInput{Verdict: proposals.VerdictEdit, Reason: "wrong_amount", Payload: json.RawMessage(`{"amount": 5}`)})
	s.Require().NoError(err)
	v, _ := s.verdictOf(t.Owner, p.Id)
	s.Require().JSONEq(`{"amount":5}`, string(v.Payload))
	digest, err := events.Digest(json.RawMessage(`{"amount":5}`))
	s.Require().NoError(err)
	s.Require().Equal(digest, s.lastEvent(t.Owner, p.Id, "proposal.verdict")["payloadSha256"], "the log holds it by digest")

	// Without a payload an edit is still taken; with anything but an edit,
	// or off the schema, the verdict is refused and nothing is written.
	q := propose()
	_, err = s.W.Kernel.Proposals.RecordVerdict(t.Reviewer, q.Id, proposals.VerdictInput{Verdict: proposals.VerdictReject, Reason: "other", Payload: json.RawMessage(`{"amount":5}`)})
	s.code(err, fault.InvalidArgument)
	_, err = s.W.Kernel.Proposals.RecordVerdict(t.Reviewer, q.Id, proposals.VerdictInput{Verdict: proposals.VerdictEdit, Reason: "wrong_amount", Payload: json.RawMessage(`{"amount":"five"}`)})
	s.code(err, fault.InvalidArgument)
	_, err = s.W.Kernel.Proposals.RecordVerdict(t.Reviewer, q.Id, proposals.VerdictInput{Verdict: proposals.VerdictEdit, Reason: "wrong_amount", Payload: json.RawMessage(`[1]`)})
	s.code(err, fault.InvalidArgument)
	_, err = s.W.Kernel.Proposals.RecordVerdict(t.Reviewer, q.Id, proposals.VerdictInput{Verdict: proposals.VerdictEdit, Reason: "wrong_amount", Payload: json.RawMessage(`{ "amount" : 50.0 }`)})
	s.code(err, fault.InvalidArgument)
	s.Require().ErrorContains(err, "as proposed: give the verdict approve", "an edit that changes nothing is an approval, however it is spelled")
	_, ok := s.verdictOf(t.Owner, q.Id)
	s.Require().False(ok)
	_, err = s.W.Kernel.Proposals.RecordVerdict(t.Reviewer, q.Id, proposals.VerdictInput{Verdict: proposals.VerdictEdit, Reason: "wrong_amount"})
	s.Require().NoError(err)
	v, _ = s.verdictOf(t.Owner, q.Id)
	s.Require().Empty(v.Payload)

	// Past the service: only an edit of a dry run carries one, it is an
	// object with keys a receiver reads one way, and it is not the payload
	// as proposed. Each is tried on a dry run a mandate would allow, which
	// takes a verdict at any time, so only these rules can refuse it.
	_, err = s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &dry.Id, Actions: []string{"items.*"}, MaxRisk: mandates.RiskLow, BudgetCount: 50, PolicyRef: "P", Days: 30})
	s.Require().NoError(err)
	allowedDryRun := func() uuid.UUID {
		r := propose()
		s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, r.Id))
		after, err := s.W.Kernel.Proposals.Get(t.Owner, r.Id)
		s.Require().NoError(err)
		s.Require().Equal(proposals.StatusWouldAllow, after.Status)
		return r.Id
	}
	insert := `INSERT INTO mandate.verdicts (tenant_id, proposal_id, verdict, reason, payload, decided_by) VALUES (mandate.current_tenant(), $1, $2, $3, $4::jsonb, mandate.current_actor())`
	for _, bad := range []struct {
		verdict, reason, payload string
	}{
		{"approve", "", `{"amount":5}`}, {"reject", "other", `{"amount":5}`}, {"edit", "other", `[1]`}, {"edit", "other", `{"Amount":1,"amount":2}`},
		{"edit", "other", `{"amount":50}`}, {"edit", "other", `{"amount":50.0}`},
	} {
		var reason any
		if bad.reason != "" {
			reason = bad.reason
		}
		s.invalid(t.Reviewer, insert, allowedDryRun(), bad.verdict, reason, bad.payload)
	}
	s.Require().NoError(s.exec(t.Reviewer, insert, allowedDryRun(), "edit", "other", `{"amount":5}`), "the same statement takes a real edit")
	live := s.proposeAs(t.Agent, "test.manual")
	err = s.decideAndJudge(t.Reviewer, `UPDATE mandate.proposals SET status = 'rejected' WHERE id = $1`,
		strings.Replace(insert, "$3, $4::jsonb", "$3, '{\"amount\":5}'::jsonb", 1), live.Id, "reject", "other")
	s.Require().Error(err, "a live verdict never carries a payload: a live edit keeps its own on the proposal")
}
