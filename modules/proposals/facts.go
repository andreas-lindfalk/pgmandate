package proposals

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/andreas-lindfalk/pgmandate/modules/facts"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// FactsSpec is what an action declares about facts (docs/design-facts.md):
// the facts schema, the checker and its audience, the ids of the keys whose
// facts are accepted, the claims paired with facts, how long facts hold
// and how long a check may take. An action without one is never checked.
type FactsSpec struct {
	Schema      json.RawMessage
	CheckUrl    string
	Audience    string
	KeyIds      []string
	Pairs       []mandates.Pair
	ValidFor    time.Duration
	CheckWithin time.Duration
	// FactsOnly holds the conditions of mandates covering the action to
	// facts, the action and ClaimFields; FromRecord allows a live proposal
	// only on facts from the system of record.
	FactsOnly   bool
	ClaimFields []string
	FromRecord  bool
}

// Facts reads a proposal's facts: the newest completed check, inside the
// caller's transaction. The facts module provides it.
type Facts interface {
	NewestIn(ctx context.Context, tx pgx.Tx, proposalId uuid.UUID) (facts.Check, bool, error)
}

// CheckFacts queues a check of a proposal of an action that declares
// facts, in the transaction that stores it, in place of the execution: the
// facts module queues the execution once the check ends.
type CheckFacts func(ctx context.Context, tx pgx.Tx, proposal Proposal, action Action) error

// Why the facts leave a proposal to a person.
const (
	// SkipFactsMissing: no facts were attested for this payload: the check
	// failed, was refused, has not answered, or the action has no checker.
	SkipFactsMissing = "facts_missing"
	// SkipFactsStale: the newest facts are older than the action lets
	// them hold.
	SkipFactsStale = "facts_stale"
	// SkipFactsKeyRemoved: the key that signed them is no longer one the
	// action trusts.
	SkipFactsKeyRemoved = "facts_key_removed"
	// SkipFactsMismatch: a claim in the payload differs from the fact it
	// is paired with.
	SkipFactsMismatch = "facts_mismatch"
	// SkipFactsNotFromRecord: the action requires facts from the system of
	// record for a live allowance, and these were read from a replica.
	SkipFactsNotFromRecord = "facts_not_from_record"
	// SkipConditionReadsClaims: the action is held to facts only, and the
	// mandates that would allow it read a claim outside its claim fields.
	SkipConditionReadsClaims = mandates.SkipConditionReadsClaims
)

// FactsBasis is the facts an execution, or a dry run's would_allow, rested
// on: the check that attested them, their digest, the key that signed them,
// the checker's time and where it read them. The log names them by digest.
type FactsBasis struct {
	AttestationId uuid.UUID  `json:"attestationId"`
	Sha256        string     `json:"sha256"`
	KeyId         string     `json:"keyId"`
	CheckedAt     time.Time  `json:"checkedAt"`
	Source        string     `json:"source"`
	AsOf          *time.Time `json:"asOf,omitempty"`
}

// SetFacts connects where a proposal's facts are read, and SetCheckFacts
// what queues a check. Without facts, a proposal of an action that declares
// facts always waits with facts_missing.
func (s *Service) SetFacts(f Facts) { s.facts = f }

func (s *Service) SetCheckFacts(hook CheckFacts) { s.checkFacts = hook }

// factsSeen is a proposal's facts as the gate judges them.
type factsSeen struct {
	// check is the check whose facts are judged, or nil for none.
	check *facts.Check
	// now is the database's clock, which freshness is counted by.
	now time.Time
	// forTry judges facts as the execution that followed the check did:
	// fresh, and with the key it trusted then. A try counts a key removed
	// since apart.
	forTry bool
}

// factsReason is why a proposal's facts leave it to a person, or empty:
// none attested for its payload and as-of time, stale, signed by a key
// since removed, or a claim that disagrees with its fact. An action that
// declares no facts has no reason. The database holds the same at an
// execution (mandate.proposals_facts_hold).
func factsReason(action Action, p Proposal, seen factsSeen) string {
	spec := action.Facts
	if spec == nil {
		return ""
	}
	c := seen.check
	if c == nil || !c.Attested() || !sameAsOf(c.AsOf, p.AsOf) || (c.AsOf != nil && !p.DryRun) {
		return SkipFactsMissing
	}
	if digest, err := events.Digest(p.Payload); err != nil || digest != c.PayloadSha256 {
		return SkipFactsMissing
	}
	if !seen.forTry && c.AsOf == nil && !seen.now.Before(c.FreshUntil(spec.ValidFor)) {
		return SkipFactsStale
	}
	if !seen.forTry && !slices.Contains(spec.KeyIds, c.KeyId) {
		return SkipFactsKeyRemoved
	}
	if spec.FromRecord && !p.DryRun && c.Source != sign.SourceSystemOfRecord {
		return SkipFactsNotFromRecord
	}
	if len(mandates.Disagreeing(spec.Pairs, p.Payload, c.Facts)) > 0 {
		return SkipFactsMismatch
	}
	return ""
}

func sameAsOf(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

// subjectOf is what a proposal offers the mandates: its action, risk and
// payload, the facts the gate judged (attested, or none), and the rule of
// an action held to facts only.
func subjectOf(action Action, p Proposal, check *facts.Check) mandates.Subject {
	subject := mandates.Subject{Action: p.Action, Risk: p.Risk, Payload: p.Payload}
	if action.Facts != nil {
		subject.FactsOnly, subject.ClaimFields = action.Facts.FactsOnly, action.Facts.ClaimFields
		if check != nil && check.Attested() {
			subject.Facts = check.Facts
		}
	}
	return subject
}

func basisFacts(c facts.Check) *FactsBasis {
	b := &FactsBasis{AttestationId: c.Id, Sha256: c.FactsSha256, KeyId: c.KeyId, Source: c.Source, AsOf: c.AsOf}
	if c.CheckedAt != nil {
		b.CheckedAt = c.CheckedAt.UTC()
	}
	return b
}

// ExportedFacts is a proposal's facts in an export: its newest completed
// check, whatever else held the proposal, so the share of proposals whose
// claims disagree counts high-risk and flagged ones too.
type ExportedFacts struct {
	// Outcome is attested, refused or failed, Failure a failure's code and
	// Refusal a checker's reason for refusing.
	Outcome string          `json:"outcome"`
	Failure string          `json:"failure,omitempty"`
	Refusal json.RawMessage `json:"refusal,omitempty"`
	// Values are the facts, Sha256 the digest of their canonical form,
	// KeyId the key that signed them, CheckedAt the checker's time, Source
	// where it read them, and AsOf the time they are as of, for a replay.
	Values    json.RawMessage `json:"values,omitempty"`
	Sha256    string          `json:"sha256,omitempty"`
	KeyId     string          `json:"keyId,omitempty"`
	CheckedAt string          `json:"checkedAt,omitempty"`
	Source    string          `json:"source,omitempty"`
	AsOf      string          `json:"asOf,omitempty"`
	// Disagreeing are the pairs, as the action declares them now, whose
	// claim in the payload as proposed disagrees with the fact.
	Disagreeing []mandates.Pair `json:"disagreeing,omitempty"`
	// SignedBody, in standard base64, and Signature are the exact bytes
	// the checker signed and its header, in an export that asks for them.
	SignedBody string `json:"signedBody,omitempty"`
	Signature  string `json:"signature,omitempty"`
}

// NewExportedFacts is a check as an export shows it, with the pairs of the
// action as it is now.
func NewExportedFacts(c facts.Check, p Proposal, pairs []mandates.Pair, withSignatures bool) *ExportedFacts {
	e := &ExportedFacts{Outcome: c.Outcome, Failure: c.Failure, Refusal: c.Refusal, Values: c.Facts, Sha256: c.FactsSha256, KeyId: c.KeyId, Source: c.Source}
	if c.CheckedAt != nil {
		e.CheckedAt = c.CheckedAt.UTC().Format(time.RFC3339Nano)
	}
	if c.AsOf != nil {
		e.AsOf = c.AsOf.UTC().Format(time.RFC3339Nano)
	}
	if c.Attested() {
		e.Disagreeing = mandates.Disagreeing(pairs, p.ProposedPayload, c.Facts)
	}
	if withSignatures && len(c.SignedBody) > 0 {
		e.SignedBody, e.Signature = base64.StdEncoding.EncodeToString(c.SignedBody), c.Signature
	}
	return e
}
