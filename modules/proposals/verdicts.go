package proposals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/andreas-lindfalk/pgmandate/modules/proposals/internal/repo"
	"github.com/andreas-lindfalk/pgmandate/pkg/actor"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

// A verdict is a person's view of a proposal: what they decided, or on a
// dry run what they would have decided (docs/design-reviewing.md).
const (
	VerdictApprove = "approve"
	// VerdictEdit is an approval with changes.
	VerdictEdit   = "edit"
	VerdictReject = "reject"
)

// Reasons are why a person edited or rejected, from a short list a program
// can count. The note is for a person. A reason is added, never
// repurposed.
var Reasons = []string{"wrong_facts", "wrong_amount", "wrong_action", "against_policy", "needs_info", "duplicate", "other"}

// Verdict is a person's view of one proposal, never changed.
type Verdict struct {
	ProposalId uuid.UUID
	Verdict    string
	// Reason is empty for an approval, and may be for a live rejection.
	Reason string
	// Note is a dry run's note; a live decision's note is the proposal's.
	Note string
	// Payload is what a person would have approved, on a dry run's edit;
	// a live edit's is the proposal's own.
	Payload   json.RawMessage
	DecidedBy uuid.UUID
	DecidedAt time.Time
}

// VerdictInput is what a person would have done with a dry run.
type VerdictInput struct {
	Verdict string
	Reason  string
	Note    string
	// Payload is the payload a person would have approved, with an edit,
	// held to the action's schema. Optional.
	Payload json.RawMessage
}

// ValidReason says whether a reason is on the list.
func ValidReason(reason string) bool {
	return slices.Contains(Reasons, reason)
}

func checkReason(reason string) error {
	if reason != "" && !ValidReason(reason) {
		return fault.New(fault.InvalidArgument, "the reason is one of "+strings.Join(Reasons, ", "))
	}
	return nil
}

func optional(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

// RecordVerdict records what a person would have done with a dry run: one
// that waits, which the verdict then sets aside as dismissing does, or one
// a mandate would have allowed, which stays would_allow. An edit or a
// rejection needs a reason. Nothing is carried out. A live proposal's
// verdict is its decision, and a dry run has one verdict at most: both are
// a FailedPrecondition.
func (s *Service) RecordVerdict(ctx context.Context, id uuid.UUID, input VerdictInput) (Proposal, error) {
	a, ok := actor.From(ctx)
	if !ok || a.Kind != actor.Person {
		return Proposal{}, fault.New(fault.PermissionDenied, "only a person records a verdict")
	}
	note := strings.TrimSpace(input.Note)
	switch {
	case input.Verdict != VerdictApprove && input.Verdict != VerdictEdit && input.Verdict != VerdictReject:
		return Proposal{}, fault.New(fault.InvalidArgument, "the verdict is approve, edit or reject")
	case input.Verdict == VerdictApprove && input.Reason != "":
		return Proposal{}, fault.New(fault.InvalidArgument, "an approval takes no reason")
	case input.Verdict != VerdictApprove && input.Reason == "":
		return Proposal{}, fault.New(fault.InvalidArgument, "an edit or a rejection says why: a reason is one of "+strings.Join(Reasons, ", "))
	case utf8.RuneCountInString(note) > maxNote:
		return Proposal{}, fault.New(fault.InvalidArgument, fmt.Sprintf("the note can be at most %d characters", maxNote))
	case len(input.Payload) > 0 && input.Verdict != VerdictEdit:
		return Proposal{}, fault.New(fault.InvalidArgument, "a payload goes with an edit: it is what you would have approved")
	}
	if err := checkReason(input.Reason); err != nil {
		return Proposal{}, err
	}
	var result Proposal
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := repo.New(tx)
		row, err := q.GetProposalForUpdate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return fault.New(fault.NotFound, "proposal not found")
		}
		if err != nil {
			return err
		}
		if !row.DryRun {
			return fault.New(fault.FailedPrecondition, "a live proposal's verdict is its decision: approve or reject it")
		}
		has, err := q.HasVerdict(ctx, id)
		if err != nil {
			return err
		}
		if has {
			return fault.New(fault.FailedPrecondition, "the dry run already has a verdict")
		}
		switch row.Status {
		case StatusPending:
			if err := pastDeadline(ctx, q, id); err != nil {
				return err
			}
			// The verdict sets a waiting dry run aside: nobody needs to look
			// at it again.
			if _, err := q.DismissProposal(ctx, repo.DismissProposalParams{Id: id}); err != nil {
				return err
			}
			if _, err := events.Append(ctx, tx, events.Event{
				Type: "proposal.dismissed", SubjectId: id, Payload: tagged(map[string]any{"action": row.Action, "noteChars": 0}, true),
			}); err != nil {
				return err
			}
		case StatusWouldAllow:
		default:
			return fault.New(fault.FailedPrecondition, "the dry run is already "+row.Status)
		}
		// The edited payload is held to the action as it is now, as a live
		// edit is.
		var edited []byte
		if len(input.Payload) > 0 {
			// Locked before it is read, as for a decision, so a change to
			// the schema waits for this verdict or this verdict for it.
			if err := q.LockAction(ctx, row.Action); err != nil {
				return err
			}
			action, ok, err := s.actions.LookupIn(ctx, tx, row.Action)
			if err != nil {
				return err
			}
			if !ok {
				return fault.New(fault.InvalidArgument, "the action "+row.Action+" is no longer defined, so an edited payload cannot be checked; give the verdict without one")
			}
			if err := checkNumbers(input.Payload); err != nil {
				return err
			}
			if edited, _, err = checkPayload(action, input.Payload); err != nil {
				return err
			}
			// An edit that leaves the payload as proposed is an approval. The
			// database compares it, as its own check does: numbers by value.
			same, err := q.PayloadAsProposed(ctx, repo.PayloadAsProposedParams{Id: id, Edited: edited})
			if err != nil {
				return err
			}
			if same {
				return fault.New(fault.InvalidArgument, "the payload is as proposed: give the verdict approve")
			}
		}
		if err := q.InsertVerdict(ctx, repo.InsertVerdictParams{ProposalId: id, Verdict: input.Verdict, Reason: optional(input.Reason), Note: optional(note), Payload: edited}); err != nil {
			return err
		}
		logged := map[string]any{"action": row.Action, "verdict": input.Verdict, "reason": input.Reason, "noteChars": utf8.RuneCountInString(note)}
		if len(edited) > 0 {
			digest, err := events.Digest(json.RawMessage(edited))
			if err != nil {
				return err
			}
			logged["payloadSha256"] = digest
		}
		if _, err := events.Append(ctx, tx, events.Event{Type: "proposal.verdict", SubjectId: id, Payload: tagged(logged, true)}); err != nil {
			return err
		}
		current, err := q.GetProposal(ctx, id)
		if err != nil {
			return err
		}
		result = toProposal(current)
		return nil
	})
	if err != nil {
		return Proposal{}, fault.FromDb(err)
	}
	return result, nil
}

// RejectWith rejects a proposal, as Reject does, with a reason from the
// list; an empty reason gives none. An approval with an edit takes its
// reason in Decision.
func (s *Service) RejectWith(ctx context.Context, id uuid.UUID, note, reason string) (Proposal, error) {
	if err := checkReason(reason); err != nil {
		return Proposal{}, err
	}
	return s.decide(ctx, id, StatusRejected, Decision{Note: note, Reason: reason})
}

// writeVerdict records a live decision's verdict, in its transaction.
func writeVerdict(ctx context.Context, q *repo.Queries, decided Proposal, reason string) error {
	verdict := VerdictReject
	if decided.Status == StatusApproved {
		verdict = VerdictApprove
		if decided.Edited {
			verdict = VerdictEdit
		}
	}
	return q.InsertVerdict(ctx, repo.InsertVerdictParams{ProposalId: decided.Id, Verdict: verdict, Reason: optional(reason)})
}

// ForExport is Decided with the dry runs asked for, marked as dry runs so a
// reader knows to read them apart, and the verdicts of all of them.
func (s *Service) ForExport(ctx context.Context, dryRuns DryRuns) ([]Proposal, map[uuid.UUID]Verdict, error) {
	switch dryRuns {
	case DryRunsNone, DryRunsDecided, DryRunsAll:
	default:
		return nil, nil, fault.New(fault.InvalidArgument, "the dry runs to export are none, decided or all")
	}
	list, err := s.decided(ctx, dryRuns)
	if err != nil {
		return nil, nil, err
	}
	ids := make([]uuid.UUID, 0, len(list))
	for _, p := range list {
		ids = append(ids, p.Id)
	}
	verdicts, err := s.VerdictsOf(ctx, ids)
	return list, verdicts, err
}

// VerdictsOf returns the verdicts of the proposals that have one, in one
// read.
func (s *Service) VerdictsOf(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]Verdict, error) {
	out := map[uuid.UUID]Verdict{}
	if len(ids) == 0 {
		return out, nil
	}
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := repo.New(tx).VerdictsByProposals(ctx, ids)
		if err != nil {
			return err
		}
		for _, r := range rows {
			v := Verdict{ProposalId: r.ProposalId, Verdict: r.Verdict, DecidedBy: r.DecidedBy, DecidedAt: r.DecidedAt}
			if r.Reason != nil {
				v.Reason = *r.Reason
			}
			if r.Note != nil {
				v.Note = *r.Note
			}
			if len(r.Payload) > 0 {
				v.Payload = json.RawMessage(r.Payload)
			}
			out[r.ProposalId] = v
		}
		return nil
	})
	return out, err
}
