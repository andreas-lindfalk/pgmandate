package pgmandate_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/internal/standin"
	"github.com/andreas-lindfalk/pgmandate/internal/testfix"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/facts"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// StandInSuite tests the stand-in checker of `pgmandate checker`
// (docs/design-checker-standin.md) in front of the kernel: what a person
// trying rules on facts meets, with no code of their own.
type StandInSuite struct {
	IntegrationSuite
}

func TestStandInSuite(t *testing.T) {
	suite.Run(t, new(StandInSuite))
}

// standIn is a stand-in checker at an address, started once its actions
// are defined and their audiences known, as a person starts one.
type standIn struct {
	server *httptest.Server
	signer *sign.Signer
	public string
	file   string

	mu      sync.Mutex
	handler http.Handler
	events  []standin.Event
}

func (s *StandInSuite) newStandIn() *standIn {
	s.T().Helper()
	seed := make([]byte, 32)
	for i := range seed {
		seed[i] = byte(40 + i)
	}
	signer, err := sign.NewSigner(seed)
	s.Require().NoError(err)
	c := &standIn{signer: signer, public: testfix.Publish(signer), file: filepath.Join(s.T().TempDir(), "facts.json")}
	c.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		handler := c.handler
		c.mu.Unlock()
		if handler == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	s.T().Cleanup(c.server.Close)
	return c
}

// start starts it for a tenant and the audiences of its actions.
func (s *StandInSuite) start(c *standIn, tenant uuid.UUID, audiences ...string) {
	s.T().Helper()
	handler, err := standin.New(standin.Config{
		TenantId: tenant.String(), Audiences: audiences, Keys: testfix.Keys, Signer: c.signer, FactsFile: c.file, Now: s.W.Now,
		Report: func(e standin.Event) {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.events = append(c.events, e)
		},
	})
	s.Require().NoError(err)
	c.mu.Lock()
	c.handler = handler
	c.mu.Unlock()
}

func (c *standIn) last() standin.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.events) == 0 {
		return standin.Event{}
	}
	return c.events[len(c.events)-1]
}

func (s *StandInSuite) write(c *standIn, text string) {
	s.T().Helper()
	s.Require().NoError(os.WriteFile(c.file, []byte(text), 0o600))
}

const (
	standInPayloadSchema = `{"type":"object","required":["order_id"],"properties":{"order_id":{},"amount":{"type":"number"}}}`
	standInFactsSchema   = `{"type":"object","properties":{"amount_paid":{"type":"number"},"ledger_id":{"type":"integer"}}}`
)

// refunds defines an action checked by the stand-in, with the claim amount
// paired with the fact amount_paid.
func (s *StandInSuite) refunds(t testfix.Tenant, c *standIn, key string, mutate func(*actions.Input)) actions.Action {
	s.T().Helper()
	in := actions.Input{
		Key: key, Description: "refund", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorBuiltin,
		Schema: json.RawMessage(standInPayloadSchema), FactsSchema: json.RawMessage(standInFactsSchema), CheckUrl: c.server.URL,
		FactKeys: []string{c.public}, FactPairs: []mandates.Pair{{Claim: "amount", Fact: "amount_paid"}},
	}
	if mutate != nil {
		mutate(&in)
	}
	defined, err := s.W.Kernel.Actions.Define(t.Owner, in)
	s.Require().NoError(err)
	s.Require().NotEmpty(defined.CheckAudience)
	return defined
}

func (s *StandInSuite) grant(t testfix.Tenant, key, condition string) {
	s.T().Helper()
	_, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{
		AgentId: &t.AgentId, Actions: []string{key}, MaxRisk: mandates.RiskLow, BudgetCount: 100, PolicyRef: "P", Days: 30, Condition: condition,
	})
	s.Require().NoError(err)
}

func (s *StandInSuite) propose(agent context.Context, key, payload string, asOf *time.Time) proposals.Proposal {
	s.T().Helper()
	p, created, err := s.W.Kernel.Proposals.Propose(agent, proposals.Input{
		Action: key, Title: "Refund", Payload: json.RawMessage(payload), IdempotencyKey: uuid.NewString(), Rationale: "The order was lost.", AsOf: asOf,
	})
	s.Require().NoError(err)
	s.Require().True(created)
	return p
}

func (s *StandInSuite) check(t testfix.Tenant, p proposals.Proposal) facts.Check {
	s.T().Helper()
	c, made, err := s.W.Kernel.CheckFacts(context.Background(), t.Id, p.Id)
	s.Require().NoError(err)
	s.Require().True(made, "a check was made")
	return c
}

func (s *StandInSuite) execute(t testfix.Tenant, p proposals.Proposal) (string, string) {
	s.T().Helper()
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, p.Id))
	after, err := s.W.Kernel.Proposals.Get(t.Owner, p.Id)
	s.Require().NoError(err)
	reason, _, err := s.W.Kernel.Proposals.SkipReason(t.Owner, p.Id)
	s.Require().NoError(err)
	return after.Status, reason
}

// A rule on facts, tried without code: the mandate allows on a record of
// the file, a claim that disagrees with it waits, and a payload that names
// no record waits. The record is attested as it is written, as a replica's.
func (s *StandInSuite) Test_ARuleOnFactsIsTriedFromAFileOfRecords() {
	t := s.W.NewTenant(s.T(), "Acme")
	c := s.newStandIn()
	defined := s.refunds(t, c, "test.low", nil)
	s.write(c, `{"test.low": {"by": "order_id", "records": {
	  "ORD-1": {"amount_paid": 40, "ledger_id": 12345678901234567890123},
	  "ORD-2": {"amount_paid": 240.0},
	  "1003":  {"amount_paid": 20}
	}}}`)
	s.start(c, t.Id, defined.CheckAudience)
	s.grant(t, "test.low", "facts.amount_paid <= 50")

	// The record agrees with the claim and meets the condition.
	p := s.propose(t.Agent, "test.low", `{"order_id":"ORD-1","amount":40}`, nil)
	got := s.check(t, p)
	s.Require().Equal(facts.OutcomeAttested, got.Outcome)
	s.Require().Equal(sign.SourceReplica, got.Source, "a file is never the system of record")
	s.Require().Equal(c.signer.KeyId(), got.KeyId)
	// Digit for digit: no float rounded the large number on its way.
	s.Require().Contains(string(got.Facts), `12345678901234567890123`)
	s.Require().JSONEq(`{"amount_paid":40,"ledger_id":12345678901234567890123}`, string(got.Facts))
	status, reason := s.execute(t, p)
	s.Require().Equal(proposals.StatusExecuted, status)
	s.Require().Empty(reason)
	said := c.last()
	s.Require().Equal(standin.Facts, said.Outcome)
	s.Require().Equal("order_id ORD-1", said.Detail)
	s.Require().Equal(p.Id.String(), said.Check.ProposalId)

	// A number that picks a record is matched as it is written.
	p = s.propose(t.Agent, "test.low", `{"order_id":1003,"amount":20}`, nil)
	s.Require().Equal(facts.OutcomeAttested, s.check(t, p).Outcome)
	status, _ = s.execute(t, p)
	s.Require().Equal(proposals.StatusExecuted, status)

	// 240 and 240.0 are the same amount, so the pair agrees; the condition
	// does not hold, so it waits for that.
	p = s.propose(t.Agent, "test.low", `{"order_id":"ORD-2","amount":240}`, nil)
	s.Require().Equal(facts.OutcomeAttested, s.check(t, p).Outcome)
	status, reason = s.execute(t, p)
	s.Require().Equal(proposals.StatusPending, status)
	s.Require().Equal(mandates.SkipConditionUnmet, reason)

	// The claim disagrees with the record.
	p = s.propose(t.Agent, "test.low", `{"order_id":"ORD-1","amount":35}`, nil)
	s.Require().Equal(facts.OutcomeAttested, s.check(t, p).Outcome)
	status, reason = s.execute(t, p)
	s.Require().Equal(proposals.StatusPending, status)
	s.Require().Equal(proposals.SkipFactsMismatch, reason)

	// No record, and a field that cannot pick one: refused, never filled
	// in from the claim.
	for name, payload := range map[string]string{
		"no record":             `{"order_id":"ORD-404","amount":40}`,
		"an object as the id":   `{"order_id":{"id":"ORD-1"},"amount":40}`,
		"an array as the id":    `{"order_id":["ORD-1"],"amount":40}`,
		"a number written else": `{"order_id":1003.0,"amount":20}`,
	} {
		p = s.propose(t.Agent, "test.low", payload, nil)
		refused := s.check(t, p)
		s.Require().Equal(facts.OutcomeRefused, refused.Outcome, name)
		s.Require().JSONEq(`{"code":"not_found"}`, string(refused.Refusal), name)
		s.Require().Empty(refused.Facts, name)
		status, reason = s.execute(t, p)
		s.Require().Equal(proposals.StatusPending, status, name)
		s.Require().Equal(proposals.SkipFactsMissing, reason, name)
		s.Require().Equal(standin.Refused, c.last().Outcome, name)
	}
}

// The file is read on every check: an edit changes the next answer. A file
// that cannot be read whole, as one caught half way through a save, is not
// a refusal: nothing is answered, and the same proposal is confirmed once
// the file is whole again. So is an action the file does not name.
func (s *StandInSuite) Test_TheFactsFileIsReadOnEveryCheck() {
	t := s.W.NewTenant(s.T(), "Acme")
	c := s.newStandIn()
	defined := s.refunds(t, c, "test.low", nil)
	s.start(c, t.Id, defined.CheckAudience)
	s.grant(t, "test.low", "facts.amount_paid <= 50")

	s.write(c, `{"test.low": {"by": "order_id", "records": {"ORD-1": {"amount_paid": 400}}}}`)
	p := s.propose(t.Agent, "test.low", `{"order_id":"ORD-1","amount":40}`, nil)
	s.Require().JSONEq(`{"amount_paid":400}`, string(s.check(t, p).Facts))
	_, reason := s.execute(t, p)
	s.Require().Equal(proposals.SkipFactsMismatch, reason)

	for name, text := range map[string]string{
		"half a file":           `{"test.low": {"by": "order_id", "records": {"ORD-1": {"amount`,
		"another action's file": `{"test.medium": {"by": "order_id", "records": {"ORD-1": {"amount_paid": 40}}}}`,
	} {
		s.write(c, text)
		failed := s.check(t, p)
		s.Require().Equal(facts.OutcomeFailed, failed.Outcome, name)
		s.Require().Equal(facts.FailureCheckerError, failed.Failure, "%s: tried again, not final", name)
		s.Require().Equal(standin.Failed, c.last().Outcome, name)
		s.Require().NotEmpty(c.last().Detail, name)
	}

	// The file is whole again, with the record corrected: the same
	// proposal is confirmed and allowed.
	s.write(c, `{"test.low": {"by": "order_id", "records": {"ORD-1": {"amount_paid": 40}}}}`)
	fixed := s.check(t, p)
	s.Require().Equal(facts.OutcomeAttested, fixed.Outcome)
	s.Require().JSONEq(`{"amount_paid":40}`, string(fixed.Facts))
	// (Why it waited before stays on its record; the status says it ran.)
	status, _ := s.execute(t, p)
	s.Require().Equal(proposals.StatusExecuted, status)
}

// One stand-in answers for several actions, each from its own records, and
// for nothing else: a check for another tenant's action, sent to its
// address and trusting its key, is turned away without facts.
func (s *StandInSuite) Test_OneStandInAnswersForItsActionsOnly() {
	t := s.W.NewTenant(s.T(), "Acme")
	other := s.W.NewTenant(s.T(), "Other")
	c := s.newStandIn()
	low := s.refunds(t, c, "test.low", nil)
	medium := s.refunds(t, c, "test.medium", nil)
	theirs := s.refunds(other, c, "test.low", nil)
	s.write(c, `{
	  "test.low":    {"by": "order_id", "records": {"ORD-1": {"amount_paid": 10}}},
	  "test.medium": {"by": "order_id", "records": {"ORD-1": {"amount_paid": 20}}}
	}`)
	s.start(c, t.Id, low.CheckAudience, medium.CheckAudience)

	s.Require().JSONEq(`{"amount_paid":10}`, string(s.check(t, s.propose(t.Agent, "test.low", `{"order_id":"ORD-1"}`, nil)).Facts))
	s.Require().JSONEq(`{"amount_paid":20}`, string(s.check(t, s.propose(t.Agent, "test.medium", `{"order_id":"ORD-1"}`, nil)).Facts))

	failed := s.check(other, s.propose(other.Agent, "test.low", `{"order_id":"ORD-1"}`, nil))
	s.Require().Equal(facts.OutcomeFailed, failed.Outcome)
	s.Require().Empty(failed.Facts)
	s.Require().Equal(standin.Rejected, c.last().Outcome)
	s.Require().Contains(c.last().Detail, "not signed by pgmandate's keys for an audience this checker was given")
	// It is never started with another tenant's audience.
	_, err := standin.New(standin.Config{TenantId: t.Id.String(), Audiences: []string{theirs.CheckAudience}, Keys: testfix.Keys, Signer: c.signer, FactsFile: c.file})
	s.Require().ErrorContains(err, "of another tenant")
}

// What the stand-in cannot do is said, not guessed: it has no history, so
// a check as of a time is refused; and a record that does not fit the
// action's facts schema is refused by pgmandate, with the reason kept.
func (s *StandInSuite) Test_NoHistoryAndARecordOffTheSchema() {
	t := s.W.NewTenant(s.T(), "Acme")
	dry := s.W.DryRunAgent(s.T(), t)
	c := s.newStandIn()
	defined := s.refunds(t, c, "test.low", nil)
	s.write(c, `{"test.low": {"by": "order_id", "records": {
	  "ORD-1": {"amount_paid": 40},
	  "ORD-2": {"amount_paid": "forty"}
	}}}`)
	s.start(c, t.Id, defined.CheckAudience)
	s.grant(t, "test.low", "")

	asOf := s.W.Now().Add(-48 * time.Hour)
	p := s.propose(dry.Agent, "test.low", `{"order_id":"ORD-1","amount":40}`, &asOf)
	refused := s.check(t, p)
	s.Require().Equal(facts.OutcomeRefused, refused.Outcome)
	s.Require().JSONEq(`{"code":"no_as_of"}`, string(refused.Refusal))
	s.Require().Contains(c.last().Detail, "no history")

	p = s.propose(t.Agent, "test.low", `{"order_id":"ORD-2","amount":40}`, nil)
	failed := s.check(t, p)
	s.Require().Equal(facts.OutcomeFailed, failed.Outcome)
	s.Require().Equal(facts.FailureSchema, failed.Failure, "the record does not fit the facts schema")
	status, reason := s.execute(t, p)
	s.Require().Equal(proposals.StatusPending, status)
	s.Require().Equal(proposals.SkipFactsMissing, reason)
}

// An action held to facts from the system of record is never allowed,
// live, on a file: the stand-in answers as a replica.
func (s *StandInSuite) Test_AnActionHeldToTheRecordIsNotAllowedOnAFile() {
	t := s.W.NewTenant(s.T(), "Acme")
	c := s.newStandIn()
	defined := s.refunds(t, c, "test.low", func(in *actions.Input) { in.FactsFromRecord = true })
	s.write(c, `{"test.low": {"by": "order_id", "records": {"ORD-1": {"amount_paid": 40}}}}`)
	s.start(c, t.Id, defined.CheckAudience)
	s.grant(t, "test.low", "facts.amount_paid <= 50")

	p := s.propose(t.Agent, "test.low", `{"order_id":"ORD-1","amount":40}`, nil)
	got := s.check(t, p)
	s.Require().Equal(facts.OutcomeAttested, got.Outcome)
	s.Require().Equal(sign.SourceReplica, got.Source)
	status, reason := s.execute(t, p)
	s.Require().Equal(proposals.StatusPending, status)
	s.Require().Equal(proposals.SkipFactsNotFromRecord, reason)
}
