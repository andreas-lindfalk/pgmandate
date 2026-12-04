package proposals

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals/internal/repo"
	"github.com/andreas-lindfalk/pgmandate/pkg/actor"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
	"github.com/andreas-lindfalk/pgmandate/pkg/injection"
)

// A proposal's kinds (docs/design-reviewing.md, "A decision not to act").
const (
	KindAction = "action"
	// KindNoAction is a dry run's record that the agent looked at a case
	// and proposed nothing, for a person to judge.
	KindNoAction = "no_action"
	// NoneFits is the action a record of no action names when no action
	// fits. No tenant defines it.
	NoneFits = actions.ReservedNone
)

// NoActionReasons are why an agent proposed nothing, from a short list a
// program can count. A reason is added, never repurposed.
var NoActionReasons = []string{"no_change_needed", "already_done", "no_action_fits", "needs_info", "against_policy", "other"}

// NoActionInput is an agent's record that it proposes nothing for a case.
type NoActionInput struct {
	// IdempotencyKey names this one record, as for a proposal: one key,
	// whether the agent proposes or records that it does not.
	IdempotencyKey string
	// CaseRef names the case, as on a proposal: the same in every attempt
	// at it, whether an attempt proposes or records that it does not.
	CaseRef string
	// Action is the action the agent considered, one it may propose, or
	// NoneFits.
	Action     string
	Reason     string
	Title      string
	Rationale  string
	Evidence   []Evidence
	Provenance Provenance
}

// ErrNotRecorded is what RecordNoAction returns for an agent that is not in
// dry run: nothing is stored, and nothing is wrong. In live use nobody
// reviews such records.
var ErrNotRecorded = errors.New("a decision not to act is recorded only in a dry run")

// RecordNoAction records, as the agent in scope, that it looked at a case
// and proposes nothing. Only an agent in dry run records one; for another
// it is ErrNotRecorded. It is stored as a proposal of KindNoAction, with no
// payload, the considered action's risk, and no deadline, and never carried
// out. The same key again returns the first record, or the proposal made
// under it.
func (s *Service) RecordNoAction(ctx context.Context, input NoActionInput) (Proposal, bool, error) {
	a, ok := actor.From(ctx)
	if !ok || a.Kind != actor.Agent {
		return Proposal{}, false, fault.New(fault.PermissionDenied, "only an agent records a decision not to act")
	}
	tenantId, ok := actor.TenantFrom(ctx)
	if !ok {
		return Proposal{}, false, fault.New(fault.InvalidArgument, "no tenant in scope")
	}
	if !slices.Contains(NoActionReasons, input.Reason) {
		return Proposal{}, false, fault.New(fault.InvalidArgument, "the reason is one of "+strings.Join(NoActionReasons, ", "))
	}
	switch {
	case strings.TrimSpace(input.IdempotencyKey) == "":
		return Proposal{}, false, fault.New(fault.InvalidArgument, "an idempotency key is required: it names the case, so that sending it again returns the first record")
	case !keyPattern.MatchString(input.IdempotencyKey):
		return Proposal{}, false, fault.New(fault.InvalidArgument, "the idempotency key is 1 to 200 printable ASCII characters without spaces, such as run-9:case-3")
	}
	if input.Action != NoneFits && !mandates.ValidKey(input.Action) {
		return Proposal{}, false, fault.New(fault.InvalidArgument, "the action is one you may propose, or none when none fits")
	}
	if err := checkCaseRef(input.CaseRef); err != nil {
		return Proposal{}, false, err
	}
	request, err := newRequest(input.CaseRef, func(caseRef string) ([]byte, error) {
		return noActionHash(input.Action, input.Reason, caseRef)
	})
	if err != nil {
		return Proposal{}, false, err
	}
	if first, found, err := s.repeated(ctx, a.Id, input.IdempotencyKey, request); err != nil || found {
		return first, false, err
	}
	risk := "low"
	if input.Action != NoneFits {
		action, found, err := s.actions.Lookup(ctx, input.Action)
		if err != nil {
			return Proposal{}, false, err
		}
		if !found || !action.Proposable() {
			return Proposal{}, false, fault.New(fault.InvalidArgument, "unknown action: "+input.Action+"; name one from list_actions, or none when none fits")
		}
		// The considered action's risk, which the database holds a dry
		// run of it to: never below it.
		risk = action.Risk
	}
	title := strings.TrimSpace(input.Title)
	if title == "" || utf8.RuneCountInString(title) > maxTitle {
		return Proposal{}, false, fault.New(fault.InvalidArgument, fmt.Sprintf("the title must be 1 to %d characters", maxTitle))
	}
	rationale, evidence, err := checkAccount(Input{Rationale: input.Rationale, Evidence: input.Evidence, Provenance: input.Provenance})
	if err != nil {
		return Proposal{}, false, err
	}
	evidenceJson, err := json.Marshal(evidence)
	if err != nil {
		return Proposal{}, false, err
	}
	provenanceJson, err := json.Marshal(input.Provenance)
	if err != nil {
		return Proposal{}, false, err
	}
	flags := []string{}
	texts := []string{title, rationale}
	for _, e := range evidence {
		texts = append(texts, e.Source, e.Ref, e.Summary)
	}
	for _, l := range input.Provenance.labels() {
		texts = append(texts, l.value)
	}
	// As on a proposal: a person looks closer at a decision that text
	// tried to steer, not to act being one such text would ask for.
	if len(injection.Signals(texts...)) > 0 {
		flags = append(flags, FlagSteeringText)
		risk = mandates.RiskHigh
	}
	reason := input.Reason

	var result Proposal
	created := false
	err = db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := repo.New(tx)
		live, err := q.LockAgent(ctx, a.Id)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if !live {
			// Refused before the mode is read: a revoked agent is never told
			// that nothing is wrong.
			return fault.New(fault.PermissionDenied, "the agent is revoked")
		}
		settings, err := q.AgentSettings(ctx, a.Id)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if !settings.DryRun {
			return ErrNotRecorded
		}
		id, err := q.InsertProposal(ctx, repo.InsertProposalParams{
			Id: uuid.New(), TenantId: tenantId, AgentId: a.Id, Action: input.Action, Risk: risk, Title: title,
			Payload: []byte(`{}`), Flags: flags, IdempotencyKey: input.IdempotencyKey, RequestHash: request.hash,
			Rationale: rationale, Evidence: evidenceJson, Provenance: provenanceJson, Kind: KindNoAction, NoActionReason: &reason,
			CaseRef: optional(input.CaseRef),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			row, err := q.GetByIdempotencyKey(ctx, repo.GetByIdempotencyKeyParams{AgentId: a.Id, IdempotencyKey: input.IdempotencyKey})
			if err != nil {
				return err
			}
			result, err = sameRequest(row, request)
			return err
		}
		if err != nil {
			return err
		}
		created = true
		row, err := q.GetProposal(ctx, id)
		if err != nil {
			return err
		}
		result = toProposal(row)
		rationaleDigest, err := events.Digest(rationale)
		if err != nil {
			return err
		}
		evidenceDigest, err := events.Digest(evidence)
		if err != nil {
			return err
		}
		provenance := map[string]any{}
		for _, l := range input.Provenance.labels() {
			if l.value != "" {
				provenance[l.logged] = l.value
			}
		}
		// The log shows the risk as it is shown everywhere else: none for a
		// record that names none and is not flagged.
		logged := Proposal{Kind: KindNoAction, Action: input.Action, Risk: risk, Flags: flags}
		fields := map[string]any{
			"action": input.Action, "risk": logged.ShownRisk(), "reason": reason, "flags": flags, "titleChars": utf8.RuneCountInString(title),
			"requestSha256": hex.EncodeToString(request.hash), "rationaleSha256": rationaleDigest, "evidenceSha256": evidenceDigest,
			"evidenceItems": len(evidence), "provenance": provenance,
		}
		if err := logCaseRef(fields, result.CaseRef); err != nil {
			return err
		}
		_, err = events.Append(ctx, tx, events.Event{Type: "proposal.no_action", SubjectId: id, Payload: tagged(fields, true)})
		return err
	})
	if errors.Is(err, ErrNotRecorded) {
		return Proposal{}, false, ErrNotRecorded
	}
	if err != nil {
		return Proposal{}, false, fault.FromDb(err)
	}
	return result, created, nil
}

// noActionHash identifies a record of no action as its request: the kind,
// the action considered, the reason, and the case, if it names one. The
// kind keeps it apart from any proposal of the action it names, whose hash
// has no kind. Without a case, the hash is what it was before cases.
func noActionHash(action, reason, caseRef string) ([]byte, error) {
	fields := map[string]any{"kind": KindNoAction, "action": action, "reason": reason}
	if caseRef != "" {
		fields["caseRef"] = caseRef
	}
	canonical, err := events.Canonical(fields)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(canonical)
	return sum[:], nil
}
