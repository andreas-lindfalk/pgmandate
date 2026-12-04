package pgmandate

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/actor"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

// Skip reasons, as written to the chain when an execution leaves the
// proposal for a person. They are the modules' own, under one name here.
const (
	SkipNotExecutable   = proposals.SkipNotExecutable
	SkipNotConnected    = proposals.SkipNotConnected
	SkipPayloadInvalid  = proposals.SkipPayloadInvalid
	SkipActionChanged   = proposals.SkipActionChanged
	SkipFlagged         = proposals.SkipFlagged
	SkipNoMandate       = mandates.SkipNoMandate
	SkipRiskAbove       = mandates.SkipRiskAbove
	SkipBudgetSpent     = mandates.SkipBudgetSpent
	SkipConditionUnmet  = mandates.SkipConditionUnmet
	SkipAgentRevoked    = proposals.SkipAgentRevoked
	SkipActionFailed    = proposals.SkipActionFailed
	SkipExecutionFailed = proposals.SkipExecutionFailed
	SkipFactsMissing    = proposals.SkipFactsMissing
	SkipFactsStale      = proposals.SkipFactsStale
	SkipFactsKeyRemoved = proposals.SkipFactsKeyRemoved
	SkipFactsMismatch   = proposals.SkipFactsMismatch
	// SkipFactsNotFromRecord and SkipConditionReadsClaims are step 2's
	// (docs/design-facts.md).
	SkipFactsNotFromRecord   = proposals.SkipFactsNotFromRecord
	SkipConditionReadsClaims = proposals.SkipConditionReadsClaims
	// SkipLimitReached, SkipKeyLimitReached and SkipKeyMissing are the
	// limits' (docs/design-limits-per-key.md): a mandate's "at most" within
	// a window, and an action's cap per key.
	SkipLimitReached    = mandates.SkipLimitReached
	SkipKeyLimitReached = proposals.SkipKeyLimitReached
	SkipKeyMissing      = proposals.SkipKeyMissing
	// SkipActionRemoved is not written to the chain; it is the reason the
	// API gives for a pending proposal whose action is no longer registered.
	SkipActionRemoved = proposals.SkipActionRemoved
	// SkipRefused is the prefix when the database refused the execution on
	// its own rules, such as a mandate revoked between the check and the
	// write.
	SkipRefused = proposals.SkipRefused
)

// ExecuteProposal carries a proposal out as the system when a mandate
// allows it now, in one transaction: the mandates are locked and read, the
// budget is counted, the status changes under the database's own checks,
// and the action is applied. Anything that does not hold leaves the proposal
// for a person and says why in the chain (proposal.execution_skipped). A
// decided proposal is left alone.
func (k *Kernel) ExecuteProposal(ctx context.Context, tenantId, proposalId uuid.UUID) error {
	ctx = actor.AsSystem(ctx, tenantId)
	// Execute checks under its own locks that the proposal is there and
	// pending, and records a revoked agent as agent_revoked.
	done, skipped, err := k.Proposals.Execute(ctx, proposalId, k.basisFor)
	// A mandate granted while the execution ran, as when an owner replaces
	// one, is in force only for a transaction that begins after it: the
	// execution is run again, at once. It wrote nothing the first time.
	for attempt := 1; errors.Is(err, ErrGrantedSince) && attempt < executionAttempts; attempt++ {
		done, skipped, err = k.Proposals.Execute(ctx, proposalId, k.basisFor)
	}
	switch {
	case err == nil && skipped != "":
		slog.InfoContext(ctx, "execution skipped", "tenant", tenantId, "proposal", proposalId, "reason", skipped)
		return nil
	case err == nil && done.DryRun:
		slog.InfoContext(ctx, "a mandate would allow the dry run; nothing was done", "tenant", tenantId, "proposal", proposalId)
		return nil
	case err == nil:
		slog.InfoContext(ctx, "proposal executed under a mandate", "tenant", tenantId, "proposal", proposalId)
		return nil
	}
	if errors.Is(err, proposals.ErrActionFailed) {
		if fault.CodeOf(err) == fault.Internal {
			// The action hit something transient, as far as anyone knows:
			// the job retries, and the last attempt records the failure.
			return fmt.Errorf("execute proposal %s: %w", proposalId, err)
		}
		// The action refused on its own rules (a closed ticket, a missing
		// row): retrying would only hit the same rule. A person decides.
		slog.WarnContext(ctx, "the action refused the execution", "proposal", proposalId, "error", err)
		return k.Proposals.RecordSkip(ctx, proposalId, SkipActionFailed)
	}
	switch code := fault.CodeOf(err); code {
	case fault.Internal:
		// A database or action failure: the job retries. The proposal is
		// still pending either way.
		return fmt.Errorf("execute proposal %s: %w", proposalId, err)
	case fault.FailedPrecondition, fault.NotFound:
		// A person decided it meanwhile, or its deadline passed: nothing to
		// explain, and nobody to tell that it waits.
		slog.InfoContext(ctx, "proposal was decided or expired before its execution", "proposal", proposalId)
		return nil
	default:
		// The database refused on its own rules. Not a job failure, and the
		// reason in the chain is a code, never the error text.
		slog.WarnContext(ctx, "the database left the proposal for a person", "proposal", proposalId, "error", err)
		return k.Proposals.RecordSkip(ctx, proposalId, SkipRefused+fault.Name(code))
	}
}

// ErrGrantedSince is basisFor's answer when no mandate in force allows a
// proposal and one that covers its action was granted after the execution's
// transaction began. executionAttempts is how many times an execution is
// run before that is left to the job's own retry: mandates granted faster
// than executions run are no tenant's. ExecuteProposal returns it, wrapped,
// when every attempt met a newer grant; the proposal still waits, and the
// job runs it again later.
var ErrGrantedSince = errors.New("a mandate that covers the action was granted after this execution began")

const executionAttempts = 4

// basisFor asks the mandates, inside the execution transaction, whether one
// allows the proposal now, over its payload and the facts the gate judged.
func (k *Kernel) basisFor(ctx context.Context, tx pgx.Tx, proposal Proposal, subject mandates.Subject) (ExecutionBasis, string, error) {
	resolution, err := k.Mandates.ResolveFor(ctx, tx, proposal.AgentId, subject)
	if err != nil {
		return ExecutionBasis{}, "", err
	}
	if resolution.Reason != "" && resolution.GrantedSince {
		return ExecutionBasis{}, "", ErrGrantedSince
	}
	if resolution.Reason != "" {
		return ExecutionBasis{}, resolution.Reason, nil
	}
	m := resolution.Mandate
	budgets := []proposals.Budget{{Kind: proposals.BudgetCount, Limit: m.BudgetCount, Spent: resolution.Spent}}
	for i, a := range m.AtMost {
		budgets = append(budgets, proposals.Budget{Kind: proposals.BudgetWindow, Limit: a.Count, Spent: resolution.Within[i], WindowSeconds: a.WindowSeconds})
	}
	return ExecutionBasis{
		MandateId: m.Id, PolicyRef: m.PolicyRef, MaxRisk: m.MaxRisk, Budgets: budgets, Condition: m.Condition,
	}, "", nil
}
