package pgmandate_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate"
	"github.com/andreas-lindfalk/pgmandate/internal/testfix"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/facts"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/actor"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// FactsSuite tests facts a system attests, step 1 (docs/design-facts.md),
// through the kernel without a queue, as a host that calls CheckFacts
// before ExecuteProposal does: the check, the facts kept, the gate, and the
// database's own hold on an execution.
type FactsSuite struct {
	IntegrationSuite
}

func TestFactsSuite(t *testing.T) {
	suite.Run(t, new(FactsSuite))
}

const (
	refundPayloadSchema = `{"type":"object","required":["order"],"properties":{"order":{"type":"string"},"amount":{"type":"number"}}}`
	refundFactsSchema   = `{"type":"object","properties":{"amount_paid":{"type":"number"},"order_age_days":{"type":"integer"}}}`
)

// refunds defines test.low, whose code the fixture registers, with a
// checker and the claim amount paired with the fact amount_paid, and makes
// the checker trust its audience.
func (s *FactsSuite) refunds(t testfix.Tenant, c *testfix.Checker, mutate func(*actions.Input)) actions.Action {
	s.T().Helper()
	in := actions.Input{
		Key: "test.low", Description: "refund", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorBuiltin,
		Schema: json.RawMessage(refundPayloadSchema), FactsSchema: json.RawMessage(refundFactsSchema), CheckUrl: c.Server.URL,
		FactKeys: []string{c.Public}, FactPairs: []mandates.Pair{{Claim: "amount", Fact: "amount_paid"}},
	}
	if mutate != nil {
		mutate(&in)
	}
	defined, err := s.W.Kernel.Actions.Define(t.Owner, in)
	s.Require().NoError(err)
	if defined.CheckAudience != "" {
		c.Trust(s.T(), defined.CheckAudience, t.Id)
	}
	return defined
}

func (s *FactsSuite) grant(t testfix.Tenant, condition string) mandates.Mandate {
	s.T().Helper()
	m, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{
		AgentId: &t.AgentId, Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 100, PolicyRef: "P", Days: 30, Condition: condition,
	})
	s.Require().NoError(err)
	return m
}

func (s *FactsSuite) propose(agent context.Context, payload string, asOf *time.Time) proposals.Proposal {
	s.T().Helper()
	p, created, err := s.W.Kernel.Proposals.Propose(agent, proposals.Input{
		Action: "test.low", Title: "Refund", Payload: json.RawMessage(payload), IdempotencyKey: uuid.NewString(), Rationale: "The order was lost.", AsOf: asOf,
	})
	s.Require().NoError(err)
	s.Require().True(created)
	return p
}

// check asks for the proposal's facts now, as a host without a queue does.
func (s *FactsSuite) check(t testfix.Tenant, p proposals.Proposal) facts.Check {
	s.T().Helper()
	c, made, err := s.W.Kernel.CheckFacts(context.Background(), t.Id, p.Id)
	s.Require().NoError(err)
	s.Require().True(made, "a check was made")
	return c
}

// execute runs the execution and returns the proposal and why it waits.
func (s *FactsSuite) execute(t testfix.Tenant, p proposals.Proposal) (proposals.Proposal, string) {
	s.T().Helper()
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, p.Id))
	after, err := s.W.Kernel.Proposals.Get(t.Owner, p.Id)
	s.Require().NoError(err)
	reason, _, err := s.W.Kernel.Proposals.SkipReason(t.Owner, p.Id)
	s.Require().NoError(err)
	return after, reason
}

func (s *FactsSuite) Test_AMandateAllowsOnAttestedFactsAndTheBasisCitesThem() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.refunds(t, checker, nil)
	checker.Facts(map[string]any{"amount_paid": 40, "order_age_days": 12})
	m := s.grant(t, "payload.amount <= 50")
	p := s.propose(t.Agent, `{"order":"o-1","amount":40}`, nil)

	c := s.check(t, p)
	s.Require().Equal(facts.OutcomeAttested, c.Outcome)
	s.Require().Equal(sign.SourceSystemOfRecord, c.Source)
	s.Require().Equal(checker.Signer.KeyId(), c.KeyId)
	s.Require().JSONEq(`{"amount_paid":40,"order_age_days":12}`, string(c.Facts))
	payloadSha256, err := events.Digest(p.Payload)
	s.Require().NoError(err)
	s.Require().Equal(payloadSha256, c.PayloadSha256)
	// What the checker was asked: this proposal, its action and payload,
	// as of now.
	asked := checker.Last()
	s.Require().Equal(p.Id.String(), asked.ProposalId)
	s.Require().Equal("test.low", asked.Action)
	s.Require().JSONEq(string(p.Payload), string(asked.Payload))
	s.Require().Equal(payloadSha256, asked.PayloadSha256)
	s.Require().Nil(asked.AsOf)
	s.Require().Equal(c.CheckId.String(), asked.CheckId)
	// The signed bytes are kept, and verify without pgmandate.
	kid, signedAt, err := sign.VerifyFacts(sign.NewKeySet(checker.Signer.PublicKey()), c.Signature, c.SignedBody)
	s.Require().NoError(err)
	s.Require().Equal(c.KeyId, kid)
	s.Require().Equal(c.CheckedAt.Unix(), signedAt)

	executed, reason := s.execute(t, p)
	s.Require().Empty(reason)
	s.Require().Equal(proposals.StatusExecuted, executed.Status)
	s.Require().Contains(s.W.Applied(), p.Id)
	s.Require().Equal(m.Id, executed.ExecutionBasis.MandateId)
	s.Require().Equal(&proposals.FactsBasis{AttestationId: c.Id, Sha256: c.FactsSha256, KeyId: c.KeyId, CheckedAt: c.CheckedAt.UTC(), Source: sign.SourceSystemOfRecord},
		executed.ExecutionBasis.Facts, "the basis cites the facts it rested on")

	// The log names the check by its outcome and the facts by digest, never
	// by value, and the execution's basis cites them.
	s.Require().Equal([]string{"proposal.created", "proposal.checked", "proposal.executed"}, s.eventTypes(t.Owner, p.Id))
	var list []events.Stored
	s.Require().NoError(db.InTx(t.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
		var err error
		list, err = events.List(t.Owner, tx, &p.Id, 0)
		return err
	}))
	var checked map[string]any
	s.Require().NoError(json.Unmarshal(list[1].Payload, &checked))
	s.Require().Equal(facts.OutcomeAttested, checked["outcome"])
	s.Require().Equal(c.FactsSha256, checked["factsSha256"])
	s.Require().Equal(c.KeyId, checked["keyId"])
	s.Require().Equal(sign.SourceSystemOfRecord, checked["source"])
	s.Require().NotContains(string(list[1].Payload), "amount_paid", "never the facts' values")
	s.Require().Contains(string(list[2].Payload), c.FactsSha256)
}

// A claim that disagrees with the fact it is paired with leaves the
// proposal to a person, whatever a mandate would allow: a claim left out,
// a fact left out and a value that differs alike. Both left out agree.
func (s *FactsSuite) Test_AClaimThatDisagreesWithItsFactWaitsForAPerson() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.refunds(t, checker, nil)
	// The mandate allows a proposal that claims no amount, or one up to 50.
	s.grant(t, "!has(payload.amount) || payload.amount <= 50")

	for name, c := range map[string]struct {
		payload string
		facts   map[string]any
		reason  string
	}{
		"an amount that differs":         {`{"order":"o-1","amount":40}`, map[string]any{"amount_paid": 4000}, proposals.SkipFactsMismatch},
		"a claim left out":               {`{"order":"o-1"}`, map[string]any{"amount_paid": 4000}, proposals.SkipFactsMismatch},
		"a fact left out":                {`{"order":"o-1","amount":40}`, map[string]any{"order_age_days": 3}, proposals.SkipFactsMismatch},
		"the same amount, written apart": {`{"order":"o-1","amount":50}`, map[string]any{"amount_paid": 50.0}, ""},
		"both left out":                  {`{"order":"o-1"}`, map[string]any{"order_age_days": 3}, ""},
	} {
		checker.Facts(c.facts)
		p := s.propose(t.Agent, c.payload, nil)
		s.Require().Equal(facts.OutcomeAttested, s.check(t, p).Outcome, name)
		after, reason := s.execute(t, p)
		s.Require().Equal(c.reason, reason, name)
		if c.reason == "" {
			s.Require().Equal(proposals.StatusExecuted, after.Status, name)
		} else {
			s.Require().Equal(proposals.StatusPending, after.Status, name)
		}
	}
}

// Without facts attested for it, a proposal waits: no check yet, a
// checker's refusal, a check that failed, or an action with no checker.
func (s *FactsSuite) Test_WithoutAttestedFactsAProposalWaits() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.refunds(t, checker, nil)
	s.grant(t, "")

	p := s.propose(t.Agent, `{"order":"o-1"}`, nil)
	_, reason := s.execute(t, p)
	s.Require().Equal(proposals.SkipFactsMissing, reason, "not checked yet")

	checker.Answer(func(context.Context, sign.Check) (any, any, error) {
		return nil, map[string]any{"code": "no_such_order"}, nil
	})
	p = s.propose(t.Agent, `{"order":"o-404"}`, nil)
	refused := s.check(t, p)
	s.Require().Equal(facts.OutcomeRefused, refused.Outcome)
	s.Require().JSONEq(`{"code":"no_such_order"}`, string(refused.Refusal), "a refusal's reason is kept, for people")
	s.Require().Empty(refused.Facts)
	_, reason = s.execute(t, p)
	s.Require().Equal(proposals.SkipFactsMissing, reason, "refused")

	checker.Facts(map[string]any{"amount_paid": "forty"})
	p = s.propose(t.Agent, `{"order":"o-2"}`, nil)
	failed := s.check(t, p)
	s.Require().Equal(facts.OutcomeFailed, failed.Outcome)
	s.Require().Equal(facts.FailureSchema, failed.Failure)
	s.Require().Empty(failed.SignedBody, "a body that failed is never kept")
	s.Require().Empty(failed.Facts)
	history, err := s.W.Kernel.Facts.History(t.Owner, p.Id)
	s.Require().NoError(err)
	s.Require().Len(history, 1)
	s.Require().Empty(history[0].SignedBody)
	s.Require().Empty(history[0].Signature)
	_, reason = s.execute(t, p)
	s.Require().Equal(proposals.SkipFactsMissing, reason, "failed")

	// Facts declared without a checker: nothing is asked, and nothing is
	// ever allowed without a person.
	s.refunds(t, checker, func(in *actions.Input) { in.CheckUrl, in.FactKeys = "", nil })
	p = s.propose(t.Agent, `{"order":"o-3"}`, nil)
	_, made, err := s.W.Kernel.CheckFacts(context.Background(), t.Id, p.Id)
	s.Require().NoError(err)
	s.Require().False(made)
	_, reason = s.execute(t, p)
	s.Require().Equal(proposals.SkipFactsMissing, reason, "no checker")
}

// Each answer that does not verify is kept as its code, never its body,
// and leaves the facts missing.
func (s *FactsSuite) Test_AnAnswerThatDoesNotVerifyIsKeptAsItsCodeOnly() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	defined := s.refunds(t, checker, nil)
	s.grant(t, "")
	stranger := testfix.NewChecker(s.T(), 2)
	stranger.Trust(s.T(), defined.CheckAudience, t.Id)
	stranger.Facts(map[string]any{"amount_paid": 40})

	for name, c := range map[string]struct {
		respond func(w http.ResponseWriter, r *http.Request, inner http.Handler)
		failure string
	}{
		"a server error": {func(w http.ResponseWriter, _ *http.Request, _ http.Handler) { w.WriteHeader(http.StatusBadGateway) }, facts.FailureCheckerError},
		"another status": {func(w http.ResponseWriter, _ *http.Request, _ http.Handler) { w.WriteHeader(http.StatusNotFound) }, facts.FailureBadAnswer},
		"too large": {func(w http.ResponseWriter, _ *http.Request, _ http.Handler) {
			_, _ = w.Write([]byte(`{"x":"` + string(make([]byte, facts.MaxBody)) + `"}`))
		}, facts.FailureTooLarge},
		"no signature": {func(w http.ResponseWriter, r *http.Request, inner http.Handler) {
			rec := httptest.NewRecorder()
			inner.ServeHTTP(rec, r)
			w.WriteHeader(rec.Code)
			_, _ = w.Write(rec.Body.Bytes())
		}, facts.FailureBadSignature},
		"another checker's key": {func(w http.ResponseWriter, r *http.Request, _ http.Handler) { stranger.ServeHTTP(w, r) }, facts.FailureUnknownKey},
	} {
		checker.Override(c.respond)
		checker.Facts(map[string]any{"amount_paid": 40})
		p := s.propose(t.Agent, `{"order":"o-1"}`, nil)
		got := s.check(t, p)
		s.Require().Equal(facts.OutcomeFailed, got.Outcome, name)
		s.Require().Equal(c.failure, got.Failure, name)
		s.Require().Empty(got.SignedBody, name)
		_, reason := s.execute(t, p)
		s.Require().Equal(proposals.SkipFactsMissing, reason, name)
	}
	checker.Override(nil)
}

// The newest completed check decides: a refusal after an attestation
// leaves the proposal without facts, and a check that could not reach the
// checker leaves the earlier attestation in place.
func (s *FactsSuite) Test_TheNewestCompletedCheckDecides() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.refunds(t, checker, nil)
	s.grant(t, "")
	checker.Facts(map[string]any{"amount_paid": 40})

	p := s.propose(t.Agent, `{"order":"o-1","amount":40}`, nil)
	s.Require().True(s.check(t, p).Attested())
	checker.Answer(func(context.Context, sign.Check) (any, any, error) { return nil, map[string]any{"code": "gone"}, nil })
	s.Require().Equal(facts.OutcomeRefused, s.check(t, p).Outcome)
	_, reason := s.execute(t, p)
	s.Require().Equal(proposals.SkipFactsMissing, reason, "a checker that withdraws its answer is not outvoted by an older one")

	checker.Facts(map[string]any{"amount_paid": 40})
	p = s.propose(t.Agent, `{"order":"o-2","amount":40}`, nil)
	first := s.check(t, p)
	s.Require().True(first.Attested())
	checker.Override(func(w http.ResponseWriter, _ *http.Request, _ http.Handler) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	s.Require().Equal(facts.FailureCheckerError, s.check(t, p).Failure)
	checker.Override(func(w http.ResponseWriter, _ *http.Request, _ http.Handler) {
		// Dropped before any answer. The handler runs on the server's
		// goroutine, so it does not assert; the failure code below does.
		if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
			_ = conn.Close()
		}
	})
	s.Require().Equal(facts.FailureUnreachable, s.check(t, p).Failure)
	checker.Override(nil)
	// A checker that does not answer within the attempt, as the check job
	// would record it after waiting.
	s.Require().NoError(db.InTx(t.System, s.W.Pg.App, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.System, `INSERT INTO mandate.attestations (id, tenant_id, proposal_id, check_id, payload_sha256, requested_at, outcome, failure)
			VALUES (gen_random_uuid(), $1, $2, gen_random_uuid(), repeat('a', 64), now(), 'failed', 'timeout')`, t.Id, p.Id)
		return err
	}))
	executed, reason := s.execute(t, p)
	s.Require().Empty(reason)
	s.Require().Equal(first.Id, executed.ExecutionBasis.Facts.AttestationId, "a check the checker did not answer completed nothing")
}

// What completed nothing is said twice, in the service and in the
// database, and the two agree on every failure the database keeps; it
// keeps no other.
func (s *FactsSuite) Test_TheServiceAndTheDatabaseAgreeOnWhatCompletedNothing() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.refunds(t, checker, nil)
	p := s.propose(t.Agent, `{"order":"o-1"}`, nil)
	insert := func(failure string) error {
		return db.InTx(t.System, s.W.Pg.App, func(tx pgx.Tx) error {
			_, err := tx.Exec(t.System, `INSERT INTO mandate.attestations (id, tenant_id, proposal_id, check_id, payload_sha256, requested_at, outcome, failure)
				VALUES (gen_random_uuid(), $1, $2, gen_random_uuid(), repeat('a', 64), now(), 'failed', $3)`, t.Id, p.Id, failure)
			return err
		})
	}
	completed := func(outcome, failure string) bool {
		var got bool
		s.Require().NoError(db.InTx(t.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
			return tx.QueryRow(t.Owner, `SELECT mandate.check_completed($1, nullif($2, ''))`, outcome, failure).Scan(&got)
		}))
		return got
	}
	for _, failure := range facts.Failures {
		s.Require().NoError(insert(failure), "the database keeps %s", failure)
		s.Require().Equal(facts.Completed(facts.OutcomeFailed, failure), completed(facts.OutcomeFailed, failure), failure)
	}
	s.Require().ErrorContains(insert("other"), "attestations_failure_check", "and no other failure")
	for _, outcome := range []string{facts.OutcomeAttested, facts.OutcomeRefused} {
		s.Require().True(completed(outcome, ""), outcome)
		s.Require().True(facts.Completed(outcome, ""), outcome)
	}
}

// Every attempt is a check of its own, with a new id: a checker that keeps
// the ids it answered answers a retry whose first answer was lost.
func (s *FactsSuite) Test_ARetryWhoseFirstAnswerWasLostIsAnswered() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.refunds(t, checker, nil)
	checker.Facts(map[string]any{"amount_paid": 40})
	lost := true
	checker.Override(func(w http.ResponseWriter, r *http.Request, inner http.Handler) {
		if lost {
			lost = false
			inner.ServeHTTP(httptest.NewRecorder(), r) // answered, and the answer lost on the way
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		inner.ServeHTTP(w, r)
	})
	p := s.propose(t.Agent, `{"order":"o-1"}`, nil)
	first := s.check(t, p)
	s.Require().Equal(facts.FailureCheckerError, first.Failure)
	second := s.check(t, p)
	s.Require().True(second.Attested(), "the checker answers the retry: it is a check it has not answered")
	s.Require().NotEqual(first.CheckId, second.CheckId)
	s.Require().EqualValues(2, checker.Calls.Load())
	history, err := s.W.Kernel.Facts.History(t.Owner, p.Id)
	s.Require().NoError(err)
	s.Require().Len(history, 2, "one row per attempt")
	s.Require().Equal(second.Id, history[0].Id, "newest first")
}

// Facts older than the action lets them hold, or signed by a key the owner
// has removed since, leave the proposal to a person.
func (s *FactsSuite) Test_StaleFactsAndARemovedKeyLeaveItToAPerson() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.refunds(t, checker, nil)
	s.grant(t, "")
	checker.Facts(map[string]any{"amount_paid": 40})

	// Checked four minutes ago by the checker's clock, and fresh then; the
	// owner then lets facts hold three minutes.
	checker.Clock(func() time.Time { return time.Now().Add(-4 * time.Minute) })
	stale := s.propose(t.Agent, `{"order":"o-1"}`, nil)
	s.Require().True(s.check(t, stale).Attested())
	checker.Clock(nil)
	s.refunds(t, checker, func(in *actions.Input) { in.FactsValidFor, in.CheckWithin = 3*time.Minute, time.Minute })
	_, reason := s.execute(t, stale)
	s.Require().Equal(proposals.SkipFactsStale, reason)

	removed := s.propose(t.Agent, `{"order":"o-2"}`, nil)
	s.Require().True(s.check(t, removed).Attested())
	rotated := testfix.NewChecker(s.T(), 2)
	s.refunds(t, checker, func(in *actions.Input) { in.FactKeys = []string{rotated.Public} })
	_, reason = s.execute(t, removed)
	s.Require().Equal(proposals.SkipFactsKeyRemoved, reason, "removing a leaked key stops its facts at once")
}

// The database holds the facts at an execution, whatever the service did:
// a basis must cite the proposal's newest completed check, attested for
// its payload, by a key the action trusts, fresh, with no claim that
// disagrees.
func (s *FactsSuite) Test_TheDatabaseHoldsTheFactsAtAnExecution() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.refunds(t, checker, nil)
	m := s.grant(t, "")
	checker.Facts(map[string]any{"amount_paid": 40})

	other := s.propose(t.Agent, `{"order":"o-0","amount":40}`, nil)
	otherCheck := s.check(t, other)
	p := s.propose(t.Agent, `{"order":"o-1","amount":40}`, nil)
	c := s.check(t, p)
	good := proposals.FactsBasis{AttestationId: c.Id, Sha256: c.FactsSha256, KeyId: c.KeyId, CheckedAt: *c.CheckedAt, Source: c.Source}

	forge := func(target proposals.Proposal, factsBasis *proposals.FactsBasis) error {
		basis := proposals.ExecutionBasis{MandateId: m.Id, PolicyRef: "P", MaxRisk: mandates.RiskLow,
			Budgets: []proposals.Budget{{Kind: proposals.BudgetCount, Limit: 100, Spent: 0}}, Facts: factsBasis}
		raw, err := json.Marshal(basis)
		s.Require().NoError(err)
		return db.InTx(t.System, s.W.Pg.App, func(tx pgx.Tx) error {
			if _, err := tx.Exec(t.System, `SELECT set_config('mandate.executing_proposal', $1, true)`, target.Id.String()); err != nil {
				return err
			}
			_, err := tx.Exec(t.System, `UPDATE mandate.proposals SET status = 'executed', execution_basis = $2 WHERE id = $1`, target.Id, raw)
			return err
		})
	}
	wrongDigest, wrongKey, anotherProposals := good, good, good
	wrongDigest.Sha256 = strings.Repeat("0", 64)
	wrongKey.KeyId = "0123456789abcdef"
	anotherProposals.AttestationId = otherCheck.Id
	for name, basis := range map[string]*proposals.FactsBasis{
		"no facts":                   nil,
		"another proposal's facts":   &anotherProposals,
		"another digest":             &wrongDigest,
		"another key than it signed": &wrongKey,
	} {
		s.Require().ErrorContains(forge(p, basis), "only on its newest check's facts", name)
	}

	// A claim that disagrees, cited correctly, is refused all the same.
	checker.Facts(map[string]any{"amount_paid": 4000})
	mismatch := s.propose(t.Agent, `{"order":"o-2","amount":40}`, nil)
	mc := s.check(t, mismatch)
	s.Require().ErrorContains(forge(mismatch, &proposals.FactsBasis{AttestationId: mc.Id, Sha256: mc.FactsSha256, KeyId: mc.KeyId, CheckedAt: *mc.CheckedAt, Source: mc.Source}),
		"only on its newest check's facts")

	// An attestation outdone by a newer refusal is no basis.
	checker.Answer(func(context.Context, sign.Check) (any, any, error) { return nil, map[string]any{"code": "gone"}, nil })
	s.check(t, other)
	s.Require().ErrorContains(forge(other, &proposals.FactsBasis{AttestationId: otherCheck.Id, Sha256: otherCheck.FactsSha256, KeyId: otherCheck.KeyId, CheckedAt: *otherCheck.CheckedAt, Source: otherCheck.Source}),
		"only on its newest check's facts")

	// The basis the service writes passes.
	s.Require().NoError(forge(p, &good))
}

// A dry run that replays a past case asks the facts as of the case's
// cutoff: refused on a live proposal and after now, part of what the key
// names, carried in the check, and never stale.
func (s *FactsSuite) Test_ADryRunAsksTheFactsAsOfATime() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.refunds(t, checker, func(in *actions.Input) { in.FactsValidFor, in.CheckWithin = time.Minute, 30*time.Second })
	trial := s.W.DryRunAgent(s.T(), t)
	_, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &trial.Id, Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 10, PolicyRef: "P", Days: 30})
	s.Require().NoError(err)
	cutoff := time.Now().Add(-30 * 24 * time.Hour).UTC().Truncate(time.Second)
	future := time.Now().Add(time.Hour)

	in := proposals.Input{Action: "test.low", Title: "Refund", Payload: json.RawMessage(`{"order":"o-1","amount":40}`), IdempotencyKey: "case-1", Rationale: "Replay.", AsOf: &cutoff}
	_, _, err = s.W.Kernel.Proposals.Propose(t.Agent, in)
	s.Require().ErrorContains(err, "as_of is for a dry run")
	s.Require().Equal(fault.InvalidArgument, fault.CodeOf(err))
	tooLate := in
	tooLate.AsOf, tooLate.IdempotencyKey = &future, "case-0"
	_, _, err = s.W.Kernel.Proposals.Propose(trial.Agent, tooLate)
	s.Require().ErrorContains(err, "after now")

	p, created, err := s.W.Kernel.Proposals.Propose(trial.Agent, in)
	s.Require().NoError(err)
	s.Require().True(created)
	s.Require().True(cutoff.Equal(*p.AsOf))
	again, created, err := s.W.Kernel.Proposals.Propose(trial.Agent, in)
	s.Require().NoError(err)
	s.Require().False(created, "the same key, payload and time is a repeat")
	s.Require().Equal(p.Id, again.Id)
	other := in
	otherCutoff := cutoff.Add(-time.Hour)
	other.AsOf = &otherCutoff
	_, _, err = s.W.Kernel.Proposals.Propose(trial.Agent, other)
	s.Require().Equal(fault.Conflict, fault.CodeOf(err), "the same key with another time is a conflict, not a repeat")
	other.AsOf = nil
	_, _, err = s.W.Kernel.Proposals.Propose(trial.Agent, other)
	s.Require().Equal(fault.Conflict, fault.CodeOf(err), "and so is the same key without one")

	// The check carries the time, and facts as of it are not stale,
	// however long ago they were checked.
	checker.Facts(map[string]any{"amount_paid": 40})
	checker.Clock(func() time.Time { return time.Now().Add(-4 * time.Minute) })
	c := s.check(t, p)
	checker.Clock(nil)
	s.Require().True(c.Attested())
	s.Require().True(cutoff.Equal(*checker.Last().AsOf))
	s.Require().True(cutoff.Equal(*c.AsOf))
	allowed, reason := s.execute(t, p)
	s.Require().Empty(reason)
	s.Require().Equal(proposals.StatusWouldAllow, allowed.Status)
	s.Require().True(cutoff.Equal(*allowed.ExecutionBasis.Facts.AsOf))

	// A checker that cannot answer for the past refuses.
	checker.Answer(func(context.Context, sign.Check) (any, any, error) {
		return nil, map[string]any{"code": "no_as_of"}, nil
	})
	in.IdempotencyKey = "case-2"
	p2, _, err := s.W.Kernel.Proposals.Propose(trial.Agent, in)
	s.Require().NoError(err)
	s.Require().Equal(facts.OutcomeRefused, s.check(t, p2).Outcome)
	_, reason = s.execute(t, p2)
	s.Require().Equal(proposals.SkipFactsMissing, reason)

	// A try counts apart what it judged on facts as of a time the agent
	// chose, and what had no facts.
	result, err := s.W.Kernel.TryMandate(t.Reviewer, mandates.Draft{AgentId: &trial.Id, Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 10}, pgmandate.TryWindow{})
	s.Require().NoError(err)
	s.Require().EqualValues(2, result.Judged)
	s.Require().EqualValues(1, result.AsOfJudged)
	s.Require().EqualValues(1, result.AsOfAllowed)
	s.Require().EqualValues(1, result.WithoutFacts, "the refused one")

	// The database holds the time: only a dry run's, never after it was
	// made, never changed.
	insert := `INSERT INTO mandate.proposals (id, tenant_id, agent_id, action, risk, title, payload, idempotency_key, request_hash, rationale, as_of)
		VALUES ($1, $2, $3, 'test.low', 'low', 'x', '{"order":"o"}', $4, decode(repeat('ab', 32), 'hex'), 'Why.', $5)`
	err = db.InTx(t.Agent, s.W.Pg.App, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Agent, insert, uuid.New(), t.Id, t.AgentId, uuid.NewString(), cutoff)
		return err
	})
	s.Require().ErrorContains(err, "only a dry run's proposal is as of a time")
	err = db.InTx(trial.Agent, s.W.Pg.App, func(tx pgx.Tx) error {
		_, err := tx.Exec(trial.Agent, insert, uuid.New(), t.Id, trial.Id, uuid.NewString(), future)
		return err
	})
	s.Require().ErrorContains(err, "never after")
	err = db.InTx(t.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Owner, `UPDATE mandate.proposals SET as_of = as_of - interval '1 day' WHERE id = $1`, p2.Id)
		return err
	})
	s.Require().ErrorContains(err, "never changes")
}

// Only the system writes an attestation, for a proposal of its own tenant,
// nobody changes or removes one, and another tenant reads none.
func (s *FactsSuite) Test_AttestationsAreTheSystemsAndOnlyItsTenantsReadThem() {
	t := s.W.NewTenant(s.T(), "Acme")
	other := s.W.NewTenant(s.T(), "Other")
	checker := testfix.NewChecker(s.T(), 1)
	s.refunds(t, checker, nil)
	checker.Facts(map[string]any{"amount_paid": 40})
	p := s.propose(t.Agent, `{"order":"o-1"}`, nil)
	c := s.check(t, p)

	insert := func(ctx context.Context) error {
		return db.InTx(ctx, s.W.Pg.App, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO mandate.attestations (id, tenant_id, proposal_id, check_id, payload_sha256, requested_at, outcome, failure)
				VALUES ($1, $2, $3, $4, repeat('a', 64), now(), 'failed', 'unreachable')`, uuid.New(), t.Id, p.Id, uuid.New())
			return err
		})
	}
	s.Require().ErrorContains(insert(t.Agent), "only the system records a check")
	s.Require().ErrorContains(insert(t.Owner), "only the system records a check")
	s.Require().Error(insert(other.System), "the system of another tenant writes nothing here")
	s.Require().Error(insert(actor.AsSystem(context.Background(), other.Id)))
	s.Require().NoError(insert(t.System), "the system of the tenant does")

	for name, statement := range map[string]string{
		"an update": `UPDATE mandate.attestations SET facts = '{"amount_paid": 1}' WHERE id = $1`,
		"a delete":  `DELETE FROM mandate.attestations WHERE id = $1`,
	} {
		for _, ctx := range []context.Context{t.System, t.Owner} {
			err := db.InTx(ctx, s.W.Pg.App, func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, statement, c.Id)
				return err
			})
			s.Require().Error(err, name)
		}
	}

	var seen int
	s.Require().NoError(db.InTx(other.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
		return tx.QueryRow(other.Owner, `SELECT count(*) FROM mandate.attestations WHERE id = $1`, c.Id).Scan(&seen)
	}))
	s.Require().Zero(seen, "another tenant reads none")
	history, err := s.W.Kernel.Facts.History(other.Owner, p.Id)
	s.Require().NoError(err)
	s.Require().Empty(history)
	kept, err := s.W.Kernel.Facts.History(t.Owner, p.Id)
	s.Require().NoError(err)
	s.Require().JSONEq(`{"amount_paid":40}`, string(kept[len(kept)-1].Facts), "unchanged")
}

// A host without a queue that never calls CheckFacts never has a proposal
// of an action with facts carried out without a person.
func (s *FactsSuite) Test_AHostThatNeverChecksNeverExecutesOnFacts() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.refunds(t, checker, nil)
	s.grant(t, "")
	p := s.propose(t.Agent, `{"order":"o-1"}`, nil)
	after, reason := s.execute(t, p)
	s.Require().Equal(proposals.SkipFactsMissing, reason)
	s.Require().Equal(proposals.StatusPending, after.Status)
	s.Require().Zero(checker.Calls.Load(), "nothing asks the checker without a queue")
}

// A try judges each proposal on the facts of its first completed check,
// the one its execution followed: never stale, and a key removed since is
// counted apart, not a reason. Proposals without facts are counted apart
// as not measured, and an edit's answer is unknown, since the payload a
// person approved was never checked.
func (s *FactsSuite) Test_TheTryJudgesOnTheFactsTheExecutionFollowed() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.refunds(t, checker, nil)

	checker.Facts(map[string]any{"amount_paid": 40})
	agreeing := s.propose(t.Agent, `{"order":"o-1","amount":40}`, nil)
	s.check(t, agreeing)
	// Its check was first; a later refusal does not change what an
	// execution at the time would have done.
	checker.Answer(func(context.Context, sign.Check) (any, any, error) { return nil, map[string]any{"code": "gone"}, nil })
	s.check(t, agreeing)
	checker.Facts(map[string]any{"amount_paid": 4000})
	disagreeing := s.propose(t.Agent, `{"order":"o-2","amount":40}`, nil)
	s.check(t, disagreeing)
	s.propose(t.Agent, `{"order":"o-3","amount":40}`, nil) // never checked
	checker.Facts(map[string]any{"amount_paid": 40})
	checker.Clock(func() time.Time { return time.Now().Add(-4 * time.Minute) })
	old := s.propose(t.Agent, `{"order":"o-4","amount":40}`, nil)
	s.check(t, old)
	checker.Clock(nil)
	edited := s.propose(t.Agent, `{"order":"o-5","amount":40}`, nil)
	s.check(t, edited)
	_, err := s.W.Kernel.Proposals.Approve(t.Reviewer, edited.Id, proposals.Decision{Payload: json.RawMessage(`{"order":"o-5","amount":30}`), Reason: "wrong_amount"})
	s.Require().NoError(err)

	// Facts now hold three minutes, and the checker's key has been rotated.
	rotated := testfix.NewChecker(s.T(), 2)
	s.refunds(t, checker, func(in *actions.Input) {
		in.FactKeys, in.FactsValidFor, in.CheckWithin = []string{rotated.Public}, 3*time.Minute, time.Minute
	})

	result, err := s.W.Kernel.TryMandate(t.Reviewer, mandates.Draft{AgentId: &t.AgentId, Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 100}, pgmandate.TryWindow{})
	s.Require().NoError(err)
	s.Require().EqualValues(5, result.Judged)
	s.Require().EqualValues(3, result.Allowed, "the agreeing, the old and the edited, each on its first check")
	s.Require().Equal(map[string]int64{proposals.SkipFactsMismatch: 1, proposals.SkipFactsMissing: 1}, result.LeftByReason)
	s.Require().EqualValues(1, result.WithoutFacts, "not measured")
	s.Require().EqualValues(4, result.FactsKeyRemoved, "judged on facts signed by a key since removed, and counted apart, the disagreeing one too")
	s.Require().Len(result.Objected.Proposals, 1)
	s.Require().Equal(edited.Id, result.Objected.Proposals[0].Id)
	s.Require().Nil(result.Objected.Proposals[0].EditAllowed, "the payload a person approved was never checked: unknown")
}

// The export gives each proposal of an action with facts its newest
// completed check, whatever else held it: the facts, their digest, key,
// time and source, the pairs that disagree, and with signatures the bytes
// the checker signed.
func (s *FactsSuite) Test_TheExportCarriesTheFacts() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.refunds(t, checker, func(in *actions.Input) { in.FactsValidFor, in.CheckWithin = time.Minute, 30*time.Second })
	trial := s.W.DryRunAgent(s.T(), t)
	cutoff := time.Now().Add(-48 * time.Hour).UTC().Truncate(time.Second)

	checker.Facts(map[string]any{"amount_paid": 4000})
	mismatch := s.propose(trial.Agent, `{"order":"o-1","amount":40}`, &cutoff)
	mc := s.check(t, mismatch)
	checker.Facts(map[string]any{"amount_paid": "x"})
	failed := s.propose(trial.Agent, `{"order":"o-2","amount":40}`, nil)
	s.check(t, failed)
	unchecked := s.propose(trial.Agent, `{"order":"o-3","amount":40}`, nil)

	list, err := s.W.Kernel.ExportDecisions(t.Reviewer, pgmandate.ExportOptions{DryRuns: proposals.DryRunsAll})
	s.Require().NoError(err)
	byId := map[uuid.UUID]proposals.Exported{}
	for _, e := range list {
		byId[e.ProposalId] = e
	}
	e := byId[mismatch.Id]
	s.Require().Equal(cutoff.Format(time.RFC3339Nano), e.AsOf)
	s.Require().NotNil(e.Facts)
	s.Require().Equal(facts.OutcomeAttested, e.Facts.Outcome)
	s.Require().JSONEq(`{"amount_paid":4000}`, string(e.Facts.Values))
	s.Require().Equal(mc.FactsSha256, e.Facts.Sha256)
	s.Require().Equal(mc.KeyId, e.Facts.KeyId)
	s.Require().Equal(sign.SourceSystemOfRecord, e.Facts.Source)
	s.Require().Equal(cutoff.Format(time.RFC3339Nano), e.Facts.AsOf)
	s.Require().Equal([]mandates.Pair{{Claim: "amount", Fact: "amount_paid"}}, e.Facts.Disagreeing)
	s.Require().Empty(e.Facts.SignedBody, "the signed bytes only when asked for")
	s.Require().Equal(facts.FailureSchema, byId[failed.Id].Facts.Failure)
	s.Require().Empty(byId[failed.Id].Facts.Values)
	s.Require().Nil(byId[unchecked.Id].Facts, "never checked")

	list, err = s.W.Kernel.ExportDecisions(t.Reviewer, pgmandate.ExportOptions{DryRuns: proposals.DryRunsAll, WithSignatures: true})
	s.Require().NoError(err)
	for _, e := range list {
		if e.ProposalId != mismatch.Id {
			continue
		}
		body, err := base64.StdEncoding.DecodeString(e.Facts.SignedBody)
		s.Require().NoError(err)
		_, _, err = sign.VerifyFacts(sign.NewKeySet(checker.Signer.PublicKey()), e.Facts.Signature, body)
		s.Require().NoError(err, "the export's facts verify without pgmandate")
	}
}

// An answer that verifies but holds what the database does not keep (a
// lone surrogate, which jsonb refuses and Go replaces) is kept as
// bad_answer, once: the check ends rather than asks again under a new id
// until its time runs out.
func (s *FactsSuite) Test_AnAnswerTheDatabaseRefusesEndsTheCheck() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.refunds(t, checker, nil)
	checker.Override(func(w http.ResponseWriter, r *http.Request, _ http.Handler) {
		var check sign.Check
		s.Require().NoError(json.NewDecoder(r.Body).Decode(&check))
		answer := sign.AnswerTo(check, sign.KindFacts, time.Now().UTC().Truncate(time.Second))
		answer.Source, answer.Facts = sign.SourceSystemOfRecord, json.RawMessage(`{"amount_paid":40,"note":"\ud800"}`)
		body, err := json.Marshal(answer)
		s.Require().NoError(err)
		s.Require().Contains(string(body), `\ud800`)
		w.Header().Set(sign.HeaderFactsSignature, checker.Signer.SignFacts(answer.CheckedAt, body))
		_, _ = w.Write(body)
	})
	p := s.propose(t.Agent, `{"order":"o-1","amount":40}`, nil)
	c := s.check(t, p)
	s.Require().Equal(facts.OutcomeFailed, c.Outcome)
	s.Require().Equal(facts.FailureBadAnswer, c.Failure)
	history, err := s.W.Kernel.Facts.History(t.Owner, p.Id)
	s.Require().NoError(err)
	s.Require().Len(history, 1)
	s.Require().Empty(history[0].SignedBody, "what the database refused is not kept")
}

// A check that commits while an execution of its proposal runs waits for
// it: the execution holds the proposal's row, and the check's foreign key
// needs it. The execution therefore judges, and the database checks, the
// same newest check.
func (s *FactsSuite) Test_ACheckWaitsForAnExecutionOfItsProposal() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.refunds(t, checker, nil)
	checker.Facts(map[string]any{"amount_paid": 40})
	p := s.propose(t.Agent, `{"order":"o-1","amount":40}`, nil)
	var made bool
	err := s.W.CommitUnder(s.T(), t.System, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.System, `SELECT 1 FROM mandate.proposals WHERE id = $1 FOR UPDATE`, p.Id)
		return err
	}, "mandate.attestations", func() error {
		var err error
		_, made, err = s.W.Kernel.CheckFacts(context.Background(), t.Id, p.Id)
		return err
	})
	s.Require().NoError(err)
	s.Require().True(made)
}

// A proposal a mandate allowed is tried on the check its basis cited, not
// on an earlier one: a host without a queue may check again before it
// executes.
func (s *FactsSuite) Test_TheTryUsesTheCheckAnExecutionCited() {
	t := s.W.NewTenant(s.T(), "Acme")
	checker := testfix.NewChecker(s.T(), 1)
	s.refunds(t, checker, nil)
	s.grant(t, "")
	checker.Facts(map[string]any{"amount_paid": 40})
	p := s.propose(t.Agent, `{"order":"o-1","amount":40}`, nil)
	// The first check completes as stale (the checker's clock ahead), the
	// second attests, and the execution rests on that one.
	checker.Clock(func() time.Time { return time.Now().Add(3 * time.Minute) })
	s.Require().Equal(facts.FailureStale, s.check(t, p).Failure)
	checker.Clock(nil)
	second := s.check(t, p)
	executed, reason := s.execute(t, p)
	s.Require().Empty(reason)
	s.Require().Equal(second.Id, executed.ExecutionBasis.Facts.AttestationId)

	result, err := s.W.Kernel.TryMandate(t.Reviewer, mandates.Draft{AgentId: &t.AgentId, Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 100}, pgmandate.TryWindow{})
	s.Require().NoError(err)
	s.Require().EqualValues(1, result.Allowed, "judged on the check the execution cited")
	s.Require().Zero(result.WithoutFacts)
}
