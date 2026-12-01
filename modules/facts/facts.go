// Package facts asks an action's checker for the facts behind a proposal,
// before any mandate decides, and keeps what it answered
// (docs/design-facts.md). A check is a signed request to the checker; its
// answer is signed with a key the action's owner set, verified, and kept
// with the exact bytes signed, one row per check, failures included. The
// proposals module reads a proposal's facts from here, and the gate leaves
// a proposal to a person when they are missing, stale, signed by a key
// since removed, or disagree with a claim paired with them.
package facts

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/andreas-lindfalk/pgmandate/modules/facts/internal/repo"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/egress"
	"github.com/andreas-lindfalk/pgmandate/pkg/jobs"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// Outcomes of a check.
const (
	OutcomeAttested = "attested"
	OutcomeRefused  = "refused"
	OutcomeFailed   = "failed"
)

// Why a check failed. Three failures may pass on a retry: unreachable,
// timeout and checker_error. They complete nothing (Completed): the check
// is tried again while its time lasts, and an earlier attestation stays in
// place. Every other failure completes the check, with no facts.
const (
	// FailureUnreachable: no connection, or one lost before an answer.
	FailureUnreachable = "unreachable"
	// FailureTimeout: the checker took the request and did not answer
	// within the attempt (AttemptTimeout).
	FailureTimeout = "timeout"
	// FailureCheckerError: a 5xx, or a 408, 425 or 429, as a checker or a
	// gateway in front of it answers "not now".
	FailureCheckerError = "checker_error"
	// FailureBadAnswer: an answer that is not one: another status, not a
	// JSON object, a key that reads two ways, or not of the contract.
	FailureBadAnswer = "bad_answer"
	// FailureBadSignature: no signature, one that does not hold, or a
	// signed time unequal to checkedAt.
	FailureBadSignature = "bad_signature"
	// FailureUnknownKey: signed by a key the action does not trust.
	FailureUnknownKey = "unknown_key"
	// FailureWrongCheck: signed facts of another check, audience, tenant,
	// proposal, action, payload or as-of time.
	FailureWrongCheck = "wrong_check"
	// FailureStale: checked too long ago, or ahead of the database's clock.
	FailureStale = "stale"
	// FailureTooLarge: a body over MaxBody, counted while it was read.
	FailureTooLarge = "too_large"
	// FailureSchema: facts that do not fit the action's facts schema.
	FailureSchema = "schema"
)

// Limits on a checker's answer.
const (
	// MaxBody is the most of an answer that is read.
	MaxBody = 16384
	// MaxReason is the largest refusal reason kept.
	MaxReason = 4096
	// MinAttemptTimeout and MaxAttemptTimeout bound how long one attempt
	// waits for its answer (AttemptTimeout).
	MinAttemptTimeout = 15 * time.Second
	MaxAttemptTimeout = 60 * time.Second
	// RequestTimeout is the shortest wait for an answer.
	//
	// Deprecated: an attempt waits AttemptTimeout of the action's
	// check_within.
	RequestTimeout = MinAttemptTimeout
	// MaxAttempts bounds a check's attempts; check_within, enforced by
	// NextRetry and at every attempt, ends it sooner.
	MaxAttempts = 25
	// aheadAllowance is how far a checker's clock may run ahead of the
	// database's.
	aheadAllowance = time.Minute
)

// AttemptTimeout is how long one attempt of a check waits for its answer,
// for an action that gives a check checkWithin: a third of it, so that a
// checker that is slow once is tried again in time, and never under
// MinAttemptTimeout nor over MaxAttemptTimeout. An attempt also ends at the
// check's deadline. A checker slower than that should finish after the
// hang-up and answer the retry from what it kept (docs/receivers.md).
func AttemptTimeout(checkWithin time.Duration) time.Duration {
	return min(max(checkWithin/3, MinAttemptTimeout), MaxAttemptTimeout)
}

// retried are the failures a retry may pass, which complete nothing. The
// database's twin is mandate.check_completed.
var retried = []string{FailureUnreachable, FailureTimeout, FailureCheckerError}

// Failures is every failure code, as the database's check on attestations
// lists them.
var Failures = []string{
	FailureUnreachable, FailureTimeout, FailureCheckerError, FailureBadAnswer, FailureBadSignature,
	FailureUnknownKey, FailureWrongCheck, FailureStale, FailureTooLarge, FailureSchema,
}

// Completed says whether a check of the outcome and failure completed:
// any but a failure a retry may pass. A proposal's facts are those of its
// newest completed check. mandate.check_completed says the same in the
// database.
func Completed(outcome, failure string) bool {
	return outcome != OutcomeFailed || !slices.Contains(retried, failure)
}

// Check is one check of a proposal and what came of it.
type Check struct {
	Id            uuid.UUID
	ProposalId    uuid.UUID
	CheckId       uuid.UUID
	PayloadSha256 string
	// AsOf is the time the facts were asked as of, for a replay, or nil.
	AsOf *time.Time
	// Source is where the checker read them: sign.SourceSystemOfRecord or
	// sign.SourceReplica.
	Source      string
	RequestedAt time.Time
	AnsweredAt  time.Time
	// CheckedAt is the checker's time, as it signed it.
	CheckedAt *time.Time
	Outcome   string
	Failure   string
	// Refusal is a checker's refusal reason: shown to people, never to the
	// agent.
	Refusal     json.RawMessage
	Facts       json.RawMessage
	FactsSha256 string
	KeyId       string
	// SignedBody and Signature are the exact bytes the checker signed and
	// its header, so anyone can verify the facts later.
	SignedBody []byte
	Signature  string
}

// Attested says whether the check attested facts.
func (c Check) Attested() bool { return c.Outcome == OutcomeAttested }

// Completed says whether the check completed (Completed).
func (c Check) Completed() bool { return Completed(c.Outcome, c.Failure) }

// FreshUntil is when attested facts stop holding for a mandate's decision:
// validFor after the earlier of the checker's time and pgmandate's.
func (c Check) FreshUntil(validFor time.Duration) time.Time {
	from := c.AnsweredAt
	if c.CheckedAt != nil && c.CheckedAt.Before(from) {
		from = *c.CheckedAt
	}
	return from.Add(validFor)
}

// OnChecked runs in the transaction that stores a check that completed, or
// that ends one: the kernel queues the execution there, for a proposal
// that is a candidate.
type OnChecked func(ctx context.Context, tx pgx.Tx, proposalId uuid.UUID) error

// Options tune the checks.
type Options struct {
	// AllowPrivate lets checkers live on loopback and private addresses,
	// as for connectors.
	AllowPrivate bool
	// Signer signs every check. Without one, nothing is asked, and every
	// proposal of an action with facts waits with facts_missing.
	Signer *sign.Signer
}

type Service struct {
	pool         *pgxpool.Pool
	queue        *jobs.Queue
	client       *http.Client
	allowPrivate bool
	signer       *sign.Signer
	onChecked    OnChecked
	now          func() time.Time
}

// New wires the service and, with a queue, its worker.
func New(pool *pgxpool.Pool, queue *jobs.Queue, opts Options) *Service {
	s := &Service{
		pool: pool, queue: queue, client: egress.NewClient(opts.AllowPrivate, MaxAttemptTimeout),
		allowPrivate: opts.AllowPrivate, signer: opts.Signer, now: time.Now,
	}
	if queue != nil {
		river.AddWorker(queue.Workers(), &worker{service: s})
	}
	return s
}

// SetOnChecked connects what follows a check.
func (s *Service) SetOnChecked(hook OnChecked) {
	s.onChecked = hook
}

// NewestIn is a proposal's newest completed check, inside the caller's
// transaction: the one its facts are, if it attested them. False when no
// check completed.
func (s *Service) NewestIn(ctx context.Context, tx pgx.Tx, proposalId uuid.UUID) (Check, bool, error) {
	rows, err := repo.New(tx).NewestCompleted(ctx, []uuid.UUID{proposalId})
	if err != nil || len(rows) == 0 {
		return Check{}, false, err
	}
	return toCheck(rows[0]), true, nil
}

// Newest is NewestIn for many proposals, in one read.
func (s *Service) Newest(ctx context.Context, proposalIds []uuid.UUID) (map[uuid.UUID]Check, error) {
	result := map[uuid.UUID]Check{}
	if len(proposalIds) == 0 {
		return result, nil
	}
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := repo.New(tx).NewestCompleted(ctx, proposalIds)
		for _, row := range rows {
			result[row.ProposalId] = toCheck(row)
		}
		return err
	})
	return result, err
}

// Checked lists which of the proposals have had a check of any outcome.
func (s *Service) Checked(ctx context.Context, proposalIds []uuid.UUID) (map[uuid.UUID]bool, error) {
	result := map[uuid.UUID]bool{}
	if len(proposalIds) == 0 {
		return result, nil
	}
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		ids, err := repo.New(tx).CheckedProposals(ctx, proposalIds)
		for _, id := range ids {
			result[id] = true
		}
		return err
	})
	return result, err
}

// History is every check of a proposal, newest first.
func (s *Service) History(ctx context.Context, proposalId uuid.UUID) ([]Check, error) {
	var result []Check
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := repo.New(tx).ChecksOf(ctx, proposalId)
		for _, row := range rows {
			result = append(result, toCheck(row))
		}
		return err
	})
	return result, err
}

func toCheck(row repo.MandateAttestation) Check {
	c := Check{
		Id: row.Id, ProposalId: row.ProposalId, CheckId: row.CheckId, PayloadSha256: row.PayloadSha256, AsOf: row.AsOf,
		RequestedAt: row.RequestedAt, AnsweredAt: row.AnsweredAt, CheckedAt: row.CheckedAt, Outcome: row.Outcome,
		SignedBody: row.SignedBody,
	}
	c.Source = deref(row.Source)
	c.Failure = deref(row.Failure)
	c.FactsSha256 = deref(row.FactsSha256)
	c.KeyId = deref(row.KeyId)
	c.Signature = deref(row.Signature)
	if len(row.Refusal) > 0 {
		c.Refusal = json.RawMessage(row.Refusal)
	}
	if len(row.Facts) > 0 {
		c.Facts = json.RawMessage(row.Facts)
	}
	return c
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
