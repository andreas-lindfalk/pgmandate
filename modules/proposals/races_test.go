package proposals_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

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

// Decisions that race: a person's approval with a change to its action, an
// execution with a mandate's revocation, and a withdrawal with a decision.
type RacesSuite struct {
	IntegrationSuite
}

func TestRacesSuite(t *testing.T) {
	suite.Run(t, new(RacesSuite))
}

// heldAction registers a builtin action whose Apply stays open until
// released, so a test can hold a decision's or an execution's transaction
// open. entered closes when Apply has begun.
func (s *RacesSuite) heldAction(t testfix.Tenant, key string, mayExecute bool) (entered, release chan struct{}) {
	s.T().Helper()
	entered, release = make(chan struct{}), make(chan struct{})
	var once sync.Once
	s.Require().NoError(s.W.Kernel.Register(proposals.Action{
		Key: key, Description: "holds its transaction open", Risk: mandates.RiskLow, MayExecute: true,
		Apply: func(ctx context.Context, _ pgx.Tx, _ proposals.Proposal) error {
			once.Do(func() { close(entered) })
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	}))
	_, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{Key: key, Risk: mandates.RiskLow, MayExecute: mayExecute, Connector: actions.ConnectorBuiltin})
	s.Require().NoError(err)
	return entered, release
}

func (s *RacesSuite) proposeTo(ctx context.Context, action string) proposals.Proposal {
	s.T().Helper()
	p, _, err := s.W.Kernel.Proposals.Propose(ctx, proposals.Input{Rationale: "Test rationale.", IdempotencyKey: uuid.NewString(), Action: action, Title: "held", Payload: json.RawMessage(`{}`)})
	s.Require().NoError(err)
	return p
}

func (s *RacesSuite) chain(t testfix.Tenant) []events.Stored {
	s.T().Helper()
	var chain []events.Stored
	s.Require().NoError(db.InTx(t.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
		var err error
		chain, err = events.List(t.Owner, tx, nil, 0)
		return err
	}))
	return chain
}

func about(e events.Stored, id uuid.UUID) bool {
	return e.SubjectId != nil && *e.SubjectId == id
}

// A person's approval holds the action's definition until it commits, as an
// execution does. An owner's change to the action, such as raising its
// risk, waits for the approval and cannot commit in its middle: the person
// approved under the definition the log shows before the change.
func (s *RacesSuite) Test_AnApprovalHoldsItsActionUntilItCommits() {
	t := s.W.NewTenant(s.T(), "Acme")
	entered, release := s.heldAction(t, "test.held_approval", false)
	p := s.proposeTo(t.Agent, "test.held_approval")

	approved := make(chan struct{})
	var approveErr error
	go func() {
		defer close(approved)
		_, approveErr = s.W.Kernel.Proposals.Approve(t.Reviewer, p.Id, proposals.Decision{Note: "ok"})
	}()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
		<-approved
	}()
	s.within(entered, "the approval to apply the action")

	s.held(s.changeAtOnce(t.Owner, `UPDATE mandate.actions SET risk = 'high' WHERE key = $1`, "test.held_approval"),
		"the action's risk does not change under an approval in flight")
	s.held(s.changeAtOnce(t.Owner, `UPDATE mandate.actions SET removed_at = now() WHERE key = $1`, "test.held_approval"),
		"the action is not removed under an approval in flight")

	changed := make(chan struct{})
	var changeErr error
	go func() {
		defer close(changed)
		_, changeErr = s.W.Kernel.Actions.Define(t.Owner, actions.Input{Key: "test.held_approval", Risk: mandates.RiskHigh, Connector: actions.ConnectorBuiltin})
	}()
	s.waitingOnALock("mandate.actions", "the change to the action")
	close(release)
	s.within(approved, "the approval to commit")
	s.within(changed, "the change to commit after it")
	s.Require().NoError(approveErr)
	s.Require().NoError(changeErr)

	var order []string
	for _, e := range s.chain(t) {
		if (e.Type == "proposal.approved" && about(e, p.Id)) || e.Type == "action.defined" || e.Type == "action.changed" {
			order = append(order, e.Type)
		}
	}
	s.Require().Equal([]string{"action.defined", "proposal.approved", "action.changed"}, order, "the approval comes between the definition and the change, never inside the change")
}

// An execution under a mandate holds the mandate until it commits. Its
// revocation waits, and lands after the execution in the log, never before
// an execution it would have stopped.
func (s *RacesSuite) Test_AnExecutionHoldsItsMandateUntilItCommits() {
	t := s.W.NewTenant(s.T(), "Acme")
	entered, release := s.heldAction(t, "test.held_execution", true)
	m, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{Actions: []string{"test.*"}, MaxRisk: mandates.RiskLow, BudgetCount: 10, PolicyRef: "P", Days: 30})
	s.Require().NoError(err)
	p := s.proposeTo(t.Agent, "test.held_execution")

	executed := make(chan struct{})
	var executeErr error
	go func() {
		defer close(executed)
		executeErr = s.W.Kernel.ExecuteProposal(context.Background(), t.Id, p.Id)
	}()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
		<-executed
	}()
	s.within(entered, "the execution to apply the action")

	s.held(s.changeAtOnce(t.Owner, `UPDATE mandate.mandates SET revoked_at = now() WHERE id = $1`, m.Id),
		"the mandate is not revoked under an execution in flight")

	revoked := make(chan struct{})
	var revokeErr error
	go func() {
		defer close(revoked)
		revokeErr = s.W.Kernel.Mandates.Revoke(t.Owner, m.Id)
	}()
	s.waitingOnALock("mandate.mandates", "the revocation")
	close(release)
	s.within(executed, "the execution to commit")
	s.within(revoked, "the revocation to commit after it")
	s.Require().NoError(executeErr)
	s.Require().NoError(revokeErr)
	done, err := s.W.Kernel.Proposals.Get(t.Owner, p.Id)
	s.Require().NoError(err)
	s.Require().Equal(proposals.StatusExecuted, done.Status)

	var order []string
	for _, e := range s.chain(t) {
		if (e.Type == "proposal.executed" && about(e, p.Id)) || (e.Type == "mandate.revoked" && about(e, m.Id)) {
			order = append(order, e.Type)
		}
	}
	s.Require().Equal([]string{"proposal.executed", "mandate.revoked"}, order)

	// After the revocation, the mandate allows nothing more.
	next := s.proposeTo(t.Agent, "test.held_execution")
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, next.Id))
	after, err := s.W.Kernel.Proposals.Get(t.Owner, next.Id)
	s.Require().NoError(err)
	s.Require().Equal(proposals.StatusPending, after.Status, "a revoked mandate allows nothing")
}

// The agent withdraws a proposal at the moment a person approves it and a
// mandate executes it: exactly one of them wins, the others are told it is
// already decided, and the log names exactly one outcome.
func (s *RacesSuite) Test_AWithdrawalAndADecisionHaveOneWinner() {
	s.Require().NoError(s.W.Kernel.Register(proposals.Action{
		Key: "test.racing", Description: "does nothing", Risk: mandates.RiskLow, MayExecute: true,
		Apply: func(context.Context, pgx.Tx, proposals.Proposal) error { return nil },
	}))
	for round := range 10 {
		t := s.W.NewTenant(s.T(), "Acme")
		_, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{Key: "test.racing", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorBuiltin})
		s.Require().NoError(err)
		_, err = s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{Actions: []string{"test.*"}, MaxRisk: mandates.RiskLow, BudgetCount: 50, PolicyRef: "P", Days: 30})
		s.Require().NoError(err)
		p := s.proposeTo(t.Agent, "test.racing")

		var wg sync.WaitGroup
		start := make(chan struct{})
		var withdrawErr, approveErr, executeErr error
		wg.Go(func() {
			<-start
			_, withdrawErr = s.W.Kernel.Proposals.Withdraw(t.Agent, p.Id, "no longer needed")
		})
		wg.Go(func() {
			<-start
			_, approveErr = s.W.Kernel.Proposals.Approve(t.Reviewer, p.Id, proposals.Decision{})
		})
		wg.Go(func() {
			<-start
			executeErr = s.W.Kernel.ExecuteProposal(context.Background(), t.Id, p.Id)
		})
		close(start)
		wg.Wait()

		final, err := s.W.Kernel.Proposals.Get(t.Owner, p.Id)
		s.Require().NoError(err)
		outcomes := map[string]bool{"proposal.withdrawn": false, "proposal.approved": false, "proposal.executed": false}
		count := 0
		for _, e := range s.eventTypes(t.Owner, p.Id) {
			if _, ok := outcomes[e]; ok {
				outcomes[e] = true
				count++
			}
		}
		s.Require().Equal(1, count, "round %d: one outcome in the log", round)
		s.Require().True(outcomes["proposal."+final.Status], "round %d: the log names the status the proposal has (%s)", round, final.Status)
		switch final.Status {
		case proposals.StatusWithdrawn:
			s.code(approveErr, fault.FailedPrecondition)
			s.Require().NoError(withdrawErr)
		case proposals.StatusApproved:
			s.Require().NoError(approveErr)
			s.code(withdrawErr, fault.FailedPrecondition)
		case proposals.StatusExecuted:
			s.code(approveErr, fault.FailedPrecondition)
			s.code(withdrawErr, fault.FailedPrecondition)
		default:
			s.Require().Failf("an unexpected status", "round %d: %s", round, final.Status)
		}
		// An execution that finds the proposal decided by someone else is
		// no error: it has nothing to do.
		s.Require().NoError(executeErr, "round %d", round)
	}
}
