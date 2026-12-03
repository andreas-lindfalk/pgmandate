package facts

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptrace"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/riverqueue/river"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/facts/internal/repo"
	"github.com/andreas-lindfalk/pgmandate/pkg/actor"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/egress"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
	"github.com/andreas-lindfalk/pgmandate/pkg/health"
	"github.com/andreas-lindfalk/pgmandate/pkg/jobs"
	"github.com/andreas-lindfalk/pgmandate/pkg/jsonkeys"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// CheckArgs is the job that checks one proposal's facts. One runs per
// proposal at a time: the tenant and the proposal make it unique.
type CheckArgs struct {
	TenantId   uuid.UUID `json:"tenantId" river:"unique"`
	ProposalId uuid.UUID `json:"proposalId" river:"unique"`
	// NotAfter is when the check must be done, retries included: the
	// action's check_within after it was queued.
	NotAfter time.Time `json:"notAfter"`
}

func (CheckArgs) Kind() string { return "mandate.check_facts" }

// Enqueue queues a check of a proposal of the action in the caller's
// transaction, which stores the proposal: the check exists if and only if
// the proposal does. Without a queue it does nothing; the host then calls
// Check itself.
func (s *Service) Enqueue(ctx context.Context, tx pgx.Tx, proposalId uuid.UUID, actionKey string) error {
	if s.queue == nil {
		return nil
	}
	tenantId, ok := actor.TenantFrom(ctx)
	if !ok {
		return errors.New("facts: no tenant in context")
	}
	notAfter, err := repo.New(tx).CheckDeadline(ctx, actionKey)
	if err != nil {
		return err
	}
	return s.queue.InsertTx(ctx, tx, CheckArgs{TenantId: tenantId, ProposalId: proposalId, NotAfter: notAfter},
		&river.InsertOpts{Queue: jobs.QueueChecks, MaxAttempts: MaxAttempts, UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: jobs.InFlight}})
}

type worker struct {
	river.WorkerDefaults[CheckArgs]
	service *Service
}

// Timeout bounds a job's attempt: the longest wait for an answer, and time
// to store it.
func (w *worker) Timeout(*river.Job[CheckArgs]) time.Duration {
	return MaxAttemptTimeout + 15*time.Second
}

// NextRetry backs off as River does, never past NotAfter: a retry that
// lands there finds the time up, and ends the check. When NotAfter has
// itself just passed, the retry is a moment ahead (jobs.RetryAt), not
// River's backoff, which would leave the check open for minutes.
func (w *worker) NextRetry(job *river.Job[CheckArgs]) time.Time {
	next := (&river.DefaultClientRetryPolicy{}).NextRetry(job.JobRow)
	if job.Args.NotAfter.IsZero() || next.Before(job.Args.NotAfter) {
		return next
	}
	return jobs.RetryAt(job.Args.NotAfter)
}

func (w *worker) Work(ctx context.Context, job *river.Job[CheckArgs]) error {
	_, _, err := w.service.attempt(ctx, job.Args.TenantId, job.Args.ProposalId, job.Args.NotAfter, job.Attempt >= job.MaxAttempts)
	return err
}

// errRetry asks the job to try again: the attempt failed in a way a retry
// may pass, and there is time left.
var errRetry = errors.New("facts: the checker did not answer; the check is tried again")

// Check makes one attempt at checking a proposal's facts now, as the
// system, and ends the check whatever comes of it: for a host that runs
// the kernel without a queue, before it executes the proposal. It returns
// the check stored, and false when none was made: the proposal no longer
// waits, its action declares no checker, or no key signs checks here.
func (s *Service) Check(ctx context.Context, tenantId, proposalId uuid.UUID) (Check, bool, error) {
	return s.attempt(ctx, tenantId, proposalId, time.Time{}, true)
}

// attempt makes one attempt, and stores what it learned as a check of its
// own, with a new check id, so a checker that keeps the ids it answered
// never refuses a retry whose first answer was lost. A check that
// completed, or that ends because it is the last attempt or the time is
// up, is followed by onChecked in the transaction that stores it. A zero
// notAfter is the action's check_within from now.
func (s *Service) attempt(ctx context.Context, tenantId, proposalId uuid.UUID, notAfter time.Time, last bool) (Check, bool, error) {
	ctx = actor.AsSystem(ctx, tenantId)
	var (
		target repo.CheckTargetRow
		done   bool
	)
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		row, err := repo.New(tx).CheckTarget(ctx, proposalId)
		if errors.Is(err, pgx.ErrNoRows) {
			done = true
			return nil
		}
		if err != nil {
			return err
		}
		target = row
		if notAfter.IsZero() {
			notAfter = row.Now.Add(time.Duration(row.CheckWithinSeconds) * time.Second)
		}
		switch {
		case row.Status != "pending" || row.Kind != "action":
			// Decided, or nothing to check: nobody waits on its facts.
			done = true
			return nil
		case row.FactsSchema == nil || row.CheckUrl == nil || row.CheckAudience == nil || s.signer == nil || !row.Now.Before(notAfter):
			// Nothing can be asked, or the time is up: the check ends, and
			// the execution that follows finds the facts missing.
			if s.signer == nil && row.CheckUrl != nil {
				slog.ErrorContext(ctx, "no signing key, so no check is sent", "proposal", proposalId)
			}
			done = true
			return s.ended(ctx, tx, proposalId)
		}
		return nil
	})
	if err != nil || done {
		return Check{}, false, fault.FromDb(err)
	}

	checkId := uuid.New()
	payloadSha256, err := events.Digest(json.RawMessage(target.ProposedPayload))
	if err != nil {
		return Check{}, false, err
	}
	request := sign.Check{
		Version: sign.CheckVersion, Kind: sign.KindCheck, Audience: *target.CheckAudience, TenantId: tenantId.String(),
		CheckId: checkId.String(), ProposalId: proposalId.String(), Action: target.Action,
		Payload: json.RawMessage(target.ProposedPayload), PayloadSha256: payloadSha256, AsOf: utc(target.AsOf), NotAfter: notAfter.UTC(),
	}
	body, err := json.Marshal(request)
	if err != nil {
		return Check{}, false, err
	}
	// The call leaves the database, so it happens outside any transaction.
	// Its timestamp is the database's clock, read just before.
	requestedAt := target.Now
	deadline := attemptDeadline(target.CheckWithinSeconds, requestedAt, notAfter)
	got := s.post(ctx, *target.CheckUrl, checkId, body, requestedAt.Unix(), s.signer.SignCheck(*target.CheckAudience, requestedAt.Unix(), body), deadline)

	var (
		stored Check
		retry  bool
		// failure is what the stored check failed with, or refused.
		failure string
		// refused is set when the database would not keep what verified:
		// the answer is then kept as bad_answer, never asked again.
		refused bool
	)
	store := func(tx pgx.Tx) error {
		q := repo.New(tx)
		now, err := dbNow(ctx, tx)
		if err != nil {
			return err
		}
		keys := sign.KeySet{}
		var factKeys []actions.FactKey
		if err := json.Unmarshal(target.FactKeys, &factKeys); err != nil {
			return err
		}
		for _, k := range factKeys {
			if public, err := sign.ParsePublicKey(k.Public); err == nil {
				keys[k.Kid] = public
			}
		}
		schema, err := actions.Compile(target.FactsSchema)
		if err != nil {
			return err
		}
		v := verify(got, expectation{
			checkId: checkId.String(), audience: *target.CheckAudience, tenantId: tenantId.String(), proposalId: proposalId.String(),
			action: target.Action, payloadSha256: payloadSha256, asOf: target.AsOf, keys: keys, schema: schema,
			validFor: time.Duration(target.FactsValidSeconds) * time.Second, now: now,
		})
		if refused {
			v = failed(FailureBadAnswer)
		}
		params := repo.InsertAttestationParams{
			Id: uuid.New(), TenantId: tenantId, ProposalId: proposalId, CheckId: checkId, PayloadSha256: payloadSha256,
			AsOf: target.AsOf, RequestedAt: requestedAt, Outcome: v.outcome,
		}
		if v.outcome == OutcomeFailed {
			params.Failure = &v.failure
		} else {
			// Only what verified is kept: the signed bytes, the header, the
			// key and the checker's time.
			params.KeyId, params.CheckedAt, params.SignedBody, params.Signature = &v.keyId, &v.checkedAt, got.body, &got.signature
		}
		switch v.outcome {
		case OutcomeAttested:
			params.Source, params.Facts, params.FactsSha256 = &v.source, []byte(v.facts), &v.factsSha256
		case OutcomeRefused:
			params.Refusal = []byte(v.refusal)
		}
		answeredAt, err := q.InsertAttestation(ctx, params)
		if err != nil {
			return err
		}
		stored = Check{
			Id: params.Id, ProposalId: proposalId, CheckId: checkId, PayloadSha256: payloadSha256, AsOf: target.AsOf, Source: v.source,
			RequestedAt: requestedAt, AnsweredAt: answeredAt, Outcome: v.outcome, Failure: v.failure, Refusal: v.refusal,
			Facts: v.facts, FactsSha256: v.factsSha256, KeyId: v.keyId,
		}
		if v.outcome != OutcomeFailed {
			at := v.checkedAt
			stored.CheckedAt, stored.SignedBody, stored.Signature = &at, got.body, got.signature
		}
		if _, err := events.Append(ctx, tx, checkedEvent(stored, target.DryRun)); err != nil {
			return err
		}
		if v.outcome != OutcomeAttested {
			// What a person may be paged on, with the tenant and the action;
			// counted once it is stored, below.
			failure = cmp.Or(v.failure, v.outcome)
		}
		if !Completed(v.outcome, v.failure) && !last && now.Before(notAfter) {
			retry = true
			return nil
		}
		return s.ended(ctx, tx, proposalId)
	}
	err = db.InTx(ctx, s.pool, store)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && (strings.HasPrefix(pgErr.Code, "22") || pgErr.Code == "23514") {
		// A value the checks above let through and the database does not
		// keep: the answer is kept as not one, so the check ends rather
		// than asks again under a new id until its time runs out.
		slog.WarnContext(ctx, "a checker's answer verified but could not be stored", "proposal", proposalId, "code", pgErr.Code)
		refused = true
		err = db.InTx(ctx, s.pool, store)
	}
	if err != nil {
		return Check{}, false, fault.FromDb(err)
	}
	if failure != "" {
		health.Count(health.CheckFailures, failure)
		slog.WarnContext(ctx, "a check of facts did not attest them", "tenant", tenantId, "action", target.Action, "proposal", proposalId, "failure", failure, "tried again", retry)
	}
	if retry {
		return stored, true, errRetry
	}
	return stored, true, nil
}

// attemptDeadline is how long an attempt sent at requestedAt waits for its
// answer: AttemptTimeout of the action's check_within, never past notAfter.
func attemptDeadline(checkWithinSeconds int64, requestedAt, notAfter time.Time) time.Duration {
	return min(AttemptTimeout(time.Duration(checkWithinSeconds)*time.Second), notAfter.Sub(requestedAt))
}

// ended runs what follows a check that ends.
func (s *Service) ended(ctx context.Context, tx pgx.Tx, proposalId uuid.UUID) error {
	if s.onChecked == nil {
		return nil
	}
	return s.onChecked(ctx, tx, proposalId)
}

// checkedEvent is what the log says of a check: its outcome and, for facts
// that verified, their digest, key, time and source, never their values;
// a refusal's reason is not logged either.
func checkedEvent(c Check, dryRun bool) events.Event {
	fields := map[string]any{"checkId": c.CheckId, "outcome": c.Outcome, "payloadSha256": c.PayloadSha256}
	if c.Failure != "" {
		fields["failure"] = c.Failure
	}
	if c.KeyId != "" {
		fields["keyId"] = c.KeyId
		fields["checkedAt"] = c.CheckedAt.UTC().Format(time.RFC3339Nano)
	}
	if c.Attested() {
		fields["factsSha256"], fields["source"] = c.FactsSha256, c.Source
	}
	if c.AsOf != nil {
		fields["asOf"] = c.AsOf.UTC().Format(time.RFC3339Nano)
	}
	if dryRun {
		fields["dryRun"] = true
	}
	return events.Event{Type: "proposal.checked", SubjectId: c.ProposalId, Payload: fields}
}

func dbNow(ctx context.Context, tx pgx.Tx) (time.Time, error) {
	var now time.Time
	err := tx.QueryRow(ctx, `SELECT now()`).Scan(&now)
	return now, err
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// answer is what one call brought back.
type answer struct {
	status    int
	body      []byte
	signature string
	tooLarge  bool
	err       error
	// timedOut: the request was sent, and the attempt's time ran out
	// before the whole answer came back. status is kept when its line came
	// in time.
	timedOut bool
}

// post sends the signed check and reads at most MaxBody of the answer,
// counted while it is read.
func (s *Service) post(ctx context.Context, url string, checkId uuid.UUID, body []byte, timestamp int64, signature string, deadline time.Duration) answer {
	if err := egress.CheckScheme(url, s.allowPrivate); err != nil {
		return answer{err: err}
	}
	ctx, cancel := context.WithTimeout(ctx, max(deadline, time.Second))
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return answer{err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "pgmandate")
	req.Header.Set(sign.HeaderCheckId, checkId.String())
	req.Header.Set(sign.HeaderTimestamp, strconv.FormatInt(timestamp, 10))
	req.Header.Set(sign.HeaderSignature, signature)
	// Whether the request went out tells a checker that took it and did not
	// answer in time from one that could not be reached.
	var sent atomic.Bool
	req = req.WithContext(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		WroteRequest: func(info httptrace.WroteRequestInfo) { sent.Store(info.Err == nil) },
	}))
	lost := func(err error) answer { return answer{err: err, timedOut: sent.Load() && isTimeout(err)} }
	resp, err := s.client.Do(req)
	if err != nil {
		return lost(err)
	}
	defer resp.Body.Close() //nolint:errcheck
	read, err := io.ReadAll(io.LimitReader(resp.Body, MaxBody+1))
	if err != nil {
		got := lost(err)
		got.status = resp.StatusCode
		return got
	}
	if len(read) > MaxBody {
		return answer{status: resp.StatusCode, tooLarge: true}
	}
	return answer{status: resp.StatusCode, body: read, signature: resp.Header.Get(sign.HeaderFactsSignature)}
}

// isTimeout says whether an error is a deadline that passed.
func isTimeout(err error) bool {
	var timeout interface{ Timeout() bool }
	return errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout())
}

// expectation is what an answer must say to be this check's.
type expectation struct {
	checkId, audience, tenantId, proposalId, action, payloadSha256 string
	asOf                                                           *time.Time
	keys                                                           sign.KeySet
	schema                                                         *jsonschema.Schema
	validFor                                                       time.Duration
	now                                                            time.Time
}

// verdict is what came of an answer.
type verdict struct {
	outcome, failure string
	keyId            string
	checkedAt        time.Time
	source           string
	facts            json.RawMessage
	factsSha256      string
	refusal          json.RawMessage
}

func failed(code string) verdict { return verdict{outcome: OutcomeFailed, failure: code} }

// transient are the statuses below 500 that say "not now", as a proxy or a
// gateway in front of a checker answers them: checker_error, tried again,
// as a 5xx is.
var transient = map[int]bool{http.StatusRequestTimeout: true, http.StatusTooEarly: true, http.StatusTooManyRequests: true}

// storable says whether every number and string in a JSON text is one the
// database keeps: no number longer than 1000 digits spelled out (as for a
// payload), and no string with a NUL, which jsonb refuses.
func storable(raw []byte) bool {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return true
		}
		if err != nil {
			return false
		}
		switch v := token.(type) {
		case json.Number:
			if n := events.PlainLength(string(v)); n < 0 || n > maxNumberLength {
				return false
			}
		case string:
			if strings.ContainsRune(v, 0) {
				return false
			}
		}
	}
}

// maxNumberLength is the longest number kept, spelled out without an
// exponent, as for a payload.
const maxNumberLength = 1000

// verify accepts an answer only when it is this check's, signed by a key
// the action trusts, fresh, and of the declared shape
// (docs/design-facts.md, "pgmandate accepts the facts only when").
func verify(got answer, e expectation) verdict {
	switch {
	case got.status >= 500 || transient[got.status]:
		// An error status that came in time is the checker's answer, even
		// when its body did not.
		return failed(FailureCheckerError)
	case got.timedOut:
		return failed(FailureTimeout)
	case got.err != nil:
		return failed(FailureUnreachable)
	case got.tooLarge:
		return failed(FailureTooLarge)
	case got.status != http.StatusOK:
		return failed(FailureBadAnswer)
	}
	body := bytes.TrimSpace(got.body)
	if len(body) == 0 || body[0] != '{' || !json.Valid(body) {
		return failed(FailureBadAnswer)
	}
	if _, ambiguous := jsonkeys.Ambiguous(body); ambiguous {
		return failed(FailureBadAnswer)
	}
	if got.signature == "" {
		return failed(FailureBadSignature)
	}
	kid, signedAt, err := sign.VerifyFacts(e.keys, got.signature, got.body)
	switch {
	case errors.Is(err, sign.ErrUnknownKey):
		return failed(FailureUnknownKey)
	case err != nil:
		return failed(FailureBadSignature)
	}
	var a sign.Answer
	if err := json.Unmarshal(got.body, &a); err != nil || a.Version != sign.CheckVersion || (a.Kind != sign.KindFacts && a.Kind != sign.KindRefused) || a.CheckedAt.IsZero() {
		return failed(FailureBadAnswer)
	}
	if a.CheckId != e.checkId || a.Audience != e.audience || a.TenantId != e.tenantId || a.ProposalId != e.proposalId ||
		a.Action != e.action || a.PayloadSha256 != e.payloadSha256 || !sameTime(a.AsOf, e.asOf) {
		return failed(FailureWrongCheck)
	}
	if a.CheckedAt.Unix() != signedAt {
		return failed(FailureBadSignature)
	}
	if a.CheckedAt.After(e.now.Add(aheadAllowance)) || (e.asOf == nil && a.CheckedAt.Before(e.now.Add(-e.validFor))) {
		return failed(FailureStale)
	}
	v := verdict{keyId: kid, checkedAt: a.CheckedAt}
	if a.Kind == sign.KindRefused {
		reason := bytes.TrimSpace(a.Reason)
		if len(reason) == 0 || reason[0] != '{' || len(reason) > MaxReason || !storable(reason) {
			return failed(FailureBadAnswer)
		}
		v.outcome, v.refusal = OutcomeRefused, json.RawMessage(reason)
		return v
	}
	if !slices.Contains([]string{sign.SourceSystemOfRecord, sign.SourceReplica}, a.Source) {
		return failed(FailureBadAnswer)
	}
	factsJson := bytes.TrimSpace(a.Facts)
	if len(factsJson) == 0 || factsJson[0] != '{' {
		return failed(FailureSchema)
	}
	if !storable(factsJson) {
		return failed(FailureBadAnswer)
	}
	value, err := jsonschema.UnmarshalJSON(bytes.NewReader(factsJson))
	if err != nil || e.schema.Validate(value) != nil {
		return failed(FailureSchema)
	}
	digest, err := events.Digest(json.RawMessage(factsJson))
	if err != nil {
		return failed(FailureSchema)
	}
	v.outcome, v.source, v.facts, v.factsSha256 = OutcomeAttested, a.Source, json.RawMessage(factsJson), digest
	return v
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

// Describe says what a failure code means, for the reviewer.
func Describe(failure string) string {
	switch failure {
	case FailureUnreachable:
		return "the checker could not be reached"
	case FailureTimeout:
		return "the checker did not answer in time"
	case FailureCheckerError:
		return "the checker answered with an error, or asked to be tried later"
	case FailureBadAnswer:
		return "the checker's answer was not a valid one"
	case FailureBadSignature:
		return "the facts' signature did not verify"
	case FailureUnknownKey:
		return "the facts were signed by a key this action does not trust"
	case FailureWrongCheck:
		return "the facts were for another check"
	case FailureStale:
		return "the facts were checked too long ago, or ahead of this server's clock"
	case FailureTooLarge:
		return fmt.Sprintf("the answer was over %d bytes", MaxBody)
	case FailureSchema:
		return "the facts did not fit the action's facts schema"
	}
	return failure
}
