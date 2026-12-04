package proposals_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate"
	"github.com/andreas-lindfalk/pgmandate/internal/testfix"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

// PerKeySuite tests an action's cap per key and a mandate's "at most"
// (docs/design-limits-per-key.md), through the kernel and past it.
type PerKeySuite struct {
	IntegrationSuite
}

func TestPerKeySuite(t *testing.T) {
	suite.Run(t, new(PerKeySuite))
}

const ninetyDays = 90 * 24 * 60 * 60

const customerSchema = `{"type":"object","required":["customer_id"],"properties":{"customer_id":{"type":"string","pattern":"^C-[0-9]+$"},"note":{"type":"string"}}}`

// capped defines test.low for the tenant with customer_id as its key field
// and a cap of count per key in 90 days; count 0 defines the key field
// without a cap.
func (s *PerKeySuite) capped(t testfix.Tenant, count int64) actions.Action {
	s.T().Helper()
	input := actions.Input{
		Key: "test.low", Description: "low risk, per customer", Risk: mandates.RiskLow, MayExecute: true,
		Connector: actions.ConnectorBuiltin, Schema: json.RawMessage(customerSchema), KeyField: "customer_id",
	}
	if count > 0 {
		input.PerKey = &mandates.AtMost{Count: count, WindowSeconds: ninetyDays}
	}
	action, err := s.W.Kernel.Actions.Define(t.Owner, input)
	s.Require().NoError(err)
	return action
}

func (s *PerKeySuite) grant(t testfix.Tenant, input mandates.Input) mandates.Mandate {
	s.T().Helper()
	if input.Actions == nil {
		input.Actions = []string{"test.*"}
	}
	if input.BudgetCount == 0 {
		input.BudgetCount = 100
	}
	input.MaxRisk, input.PolicyRef, input.Days = mandates.RiskLow, "POLICY-1", 30
	m, err := s.W.Kernel.Mandates.Grant(t.Owner, input)
	s.Require().NoError(err)
	return m
}

func (s *PerKeySuite) propose(ctx context.Context, customer string) proposals.Proposal {
	s.T().Helper()
	p, created, err := s.W.Kernel.Proposals.Propose(ctx, proposals.Input{
		Rationale: "Test rationale.", IdempotencyKey: uuid.NewString(), Action: "test.low", Title: "For " + customer,
		Payload: json.RawMessage(`{"customer_id":"` + customer + `"}`),
	})
	s.Require().NoError(err)
	s.Require().True(created)
	return p
}

// run executes the proposal as the kernel's job does, and returns it with
// the reason it was left to a person, if it was.
func (s *PerKeySuite) run(t testfix.Tenant, id uuid.UUID) (proposals.Proposal, string) {
	s.T().Helper()
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, id))
	p, err := s.W.Kernel.Proposals.Get(t.Owner, id)
	s.Require().NoError(err)
	reason, _, err := s.W.Kernel.Proposals.SkipReason(t.Owner, id)
	s.Require().NoError(err)
	return p, reason
}

// setBack moves a decision back in time, as the test's owner connection:
// the triggers that fix decided_at are off for the statement.
func (s *PerKeySuite) setBack(id uuid.UUID, by string) {
	s.T().Helper()
	_, err := s.W.Pg.Owner.Exec(context.Background(), `
		BEGIN;
		SET LOCAL session_replication_role = replica;
		UPDATE mandate.proposals SET decided_at = decided_at - interval '`+by+`' WHERE id = '`+id.String()+`';
		COMMIT;`)
	s.Require().NoError(err)
}

func (s *PerKeySuite) Test_TheNextForAKeyWaitsForAPersonUntilTheWindowHasPassed() {
	t := s.W.NewTenant(s.T(), "Acme")
	s.capped(t, 1)
	m := s.grant(t, mandates.Input{})

	first := s.propose(t.Agent, "C-1")
	s.Require().Equal("customer_id", first.KeyField)
	s.Require().JSONEq(`"C-1"`, string(first.KeyValue))
	done, reason := s.run(t, first.Id)
	s.Require().Equal(proposals.StatusExecuted, done.Status, reason)
	s.Require().Equal(&proposals.PerKeyBasis{Field: "customer_id", Limit: 1, WindowSeconds: ninetyDays, Spent: 0}, done.ExecutionBasis.PerKey)
	s.Require().Equal(m.Id, done.ExecutionBasis.MandateId)
	// The log names the field and the figures, never the key.
	event := s.lastEvent(t.Owner, first.Id, "proposal.executed")
	raw, err := json.Marshal(event)
	s.Require().NoError(err)
	s.Require().NotContains(string(raw), "C-1")
	s.Require().Equal("customer_id", event["basis"].(map[string]any)["perKey"].(map[string]any)["field"])

	// The second for the same customer waits, with the reason; one for
	// another customer runs.
	second := s.propose(t.Agent, "C-1")
	waiting, reason := s.run(t, second.Id)
	s.Require().Equal(proposals.StatusPending, waiting.Status)
	s.Require().Equal(proposals.SkipKeyLimitReached, reason)
	s.Require().Equal(proposals.FamilyBudgetSpent, proposals.ReasonOf(reason).Family)
	other := s.propose(t.Agent, "C-2")
	done, reason = s.run(t, other.Id)
	s.Require().Equal(proposals.StatusExecuted, done.Status, reason)

	// 89 days on it still waits; 91 days on the window has passed.
	s.setBack(first.Id, "89 days")
	third := s.propose(t.Agent, "C-1")
	waiting, reason = s.run(t, third.Id)
	s.Require().Equal(proposals.StatusPending, waiting.Status)
	s.Require().Equal(proposals.SkipKeyLimitReached, reason)
	s.setBack(first.Id, "2 days")
	fourth := s.propose(t.Agent, "C-1")
	done, reason = s.run(t, fourth.Id)
	s.Require().Equal(proposals.StatusExecuted, done.Status, reason)
	s.Require().Equal(int64(0), done.ExecutionBasis.PerKey.Spent)
	s.verifyChain(t.Owner)
}

func (s *PerKeySuite) Test_WhatAPersonApprovedCountsAndAPersonIsNotHeldToTheCap() {
	t := s.W.NewTenant(s.T(), "Acme")
	s.capped(t, 1)

	// No mandate yet: a person approves the first for the customer.
	first := s.propose(t.Agent, "C-7")
	_, err := s.W.Kernel.Proposals.Approve(t.Reviewer, first.Id, proposals.Decision{})
	s.Require().NoError(err)

	// A mandate granted after it still steps aside for that customer.
	s.grant(t, mandates.Input{})
	second := s.propose(t.Agent, "C-7")
	waiting, reason := s.run(t, second.Id)
	s.Require().Equal(proposals.StatusPending, waiting.Status)
	s.Require().Equal(proposals.SkipKeyLimitReached, reason)

	// The person may approve it all the same.
	approved, err := s.W.Kernel.Proposals.Approve(t.Reviewer, second.Id, proposals.Decision{})
	s.Require().NoError(err)
	s.Require().Equal(proposals.StatusApproved, approved.Status)

	// What a person rejected does not count.
	rejected := s.propose(t.Agent, "C-8")
	_, err = s.W.Kernel.Proposals.Reject(t.Reviewer, rejected.Id, "no")
	s.Require().NoError(err)
	next := s.propose(t.Agent, "C-8")
	done, reason := s.run(t, next.Id)
	s.Require().Equal(proposals.StatusExecuted, done.Status, reason)
}

func (s *PerKeySuite) Test_TheCapBindsEveryMandateAndOutlivesAReplacedOne() {
	t := s.W.NewTenant(s.T(), "Acme")
	s.capped(t, 1)
	own := s.grant(t, mandates.Input{AgentId: &t.AgentId})
	everyAgent := s.grant(t, mandates.Input{Actions: []string{"*"}})

	first := s.propose(t.Agent, "C-1")
	done, reason := s.run(t, first.Id)
	s.Require().Equal(proposals.StatusExecuted, done.Status, reason)
	allowedBy := done.ExecutionBasis.MandateId

	// The other mandate, which has allowed nothing, does not let the
	// second through: the cap is the action's.
	second := s.propose(t.Agent, "C-1")
	waiting, reason := s.run(t, second.Id)
	s.Require().Equal(proposals.StatusPending, waiting.Status)
	s.Require().Equal(proposals.SkipKeyLimitReached, reason)
	s.Require().Contains([]uuid.UUID{own.Id, everyAgent.Id}, allowedBy)

	// Both replaced by new mandates: the count is not theirs, and stays.
	s.grant(t, mandates.Input{AgentId: &t.AgentId, Replaces: &own.Id})
	s.grant(t, mandates.Input{Actions: []string{"*"}, Replaces: &everyAgent.Id})
	third := s.propose(t.Agent, "C-1")
	waiting, reason = s.run(t, third.Id)
	s.Require().Equal(proposals.StatusPending, waiting.Status)
	s.Require().Equal(proposals.SkipKeyLimitReached, reason)
}

func (s *PerKeySuite) Test_AnEditThatChangesTheKeyChangesWhatIsCounted() {
	t := s.W.NewTenant(s.T(), "Acme")
	s.capped(t, 1)
	p := s.propose(t.Agent, "C-4")
	approved, err := s.W.Kernel.Proposals.Approve(t.Reviewer, p.Id, proposals.Decision{
		Title: p.Title, Payload: json.RawMessage(`{"customer_id":"C-5"}`), Reason: "wrong_facts",
	})
	s.Require().NoError(err)
	s.Require().True(approved.Edited)
	s.Require().Equal("customer_id", approved.KeyField, "the field is fixed")
	s.Require().JSONEq(`"C-5"`, string(approved.KeyValue), "the key follows what is carried out")

	s.grant(t, mandates.Input{})
	forOld := s.propose(t.Agent, "C-4")
	done, reason := s.run(t, forOld.Id)
	s.Require().Equal(proposals.StatusExecuted, done.Status, reason)
	forNew := s.propose(t.Agent, "C-5")
	waiting, reason := s.run(t, forNew.Id)
	s.Require().Equal(proposals.StatusPending, waiting.Status)
	s.Require().Equal(proposals.SkipKeyLimitReached, reason)

	// Nobody but the database sets a proposal's key.
	s.Require().NoError(s.exec(t.System, `UPDATE mandate.proposals SET key_field = key_field WHERE false`))
	last := s.propose(t.Agent, "C-6")
	_ = s.exec(t.Reviewer, `UPDATE mandate.proposals SET status = 'approved', key_value = '"C-1"', key_field = 'note' WHERE id = $1`, last.Id)
	after, err := s.W.Kernel.Proposals.Get(t.Owner, last.Id)
	s.Require().NoError(err)
	s.Require().Equal("customer_id", after.KeyField)
	s.Require().JSONEq(`"C-6"`, string(after.KeyValue))
}

func (s *PerKeySuite) Test_AProposalWithoutItsActionsKeyWaits() {
	t := s.W.NewTenant(s.T(), "Acme")
	s.grant(t, mandates.Input{})

	// Made while the action exists only as code: no key.
	before, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{
		Rationale: "Test rationale.", IdempotencyKey: uuid.NewString(), Action: "test.low", Title: "Before", Payload: json.RawMessage(`{"customer_id":"C-1"}`),
	})
	s.Require().NoError(err)
	s.Require().Empty(before.KeyField)
	s.Require().Empty(before.KeyValue)

	// With a key field and no cap, it runs as before.
	s.capped(t, 0)
	early := s.propose(t.Agent, "C-1")
	s.Require().Equal("customer_id", early.KeyField)
	done, reason := s.run(t, early.Id)
	s.Require().Equal(proposals.StatusExecuted, done.Status, reason)
	s.Require().Nil(done.ExecutionBasis.PerKey, "no cap, nothing cited")

	// With a cap, the one without a key waits, and says why.
	s.capped(t, 5)
	waiting, reason := s.run(t, before.Id)
	s.Require().Equal(proposals.StatusPending, waiting.Status)
	s.Require().Equal(proposals.SkipKeyMissing, reason)
	s.Require().Equal(proposals.FamilyPersonDecides, proposals.ReasonOf(reason).Family)
	// What ran before the cap, with its key, is counted from the start.
	next := s.propose(t.Agent, "C-1")
	done, reason = s.run(t, next.Id)
	s.Require().Equal(proposals.StatusExecuted, done.Status, reason)
	s.Require().Equal(int64(1), done.ExecutionBasis.PerKey.Spent)

	// The key field changed on the action: what was made under the old
	// one waits, and the counts start again.
	kept, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{
		Rationale: "Test rationale.", IdempotencyKey: uuid.NewString(), Action: "test.low", Title: "x", Payload: json.RawMessage(`{"customer_id":"C-3","note":"n-3"}`),
	})
	s.Require().NoError(err)
	s.Require().Equal("customer_id", kept.KeyField)
	_, err = s.W.Kernel.Actions.Define(t.Owner, actions.Input{
		Key: "test.low", Description: "per note", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorBuiltin,
		Schema:   json.RawMessage(`{"type":"object","required":["customer_id","note"],"properties":{"customer_id":{"type":"string"},"note":{"type":"string"}}}`),
		KeyField: "note", PerKey: &mandates.AtMost{Count: 1, WindowSeconds: ninetyDays},
	})
	s.Require().NoError(err)
	// A proposal without the new key is refused when it is made, by the
	// schema; one with it is counted under the new field, from nothing.
	_, _, err = s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{
		Rationale: "Test rationale.", IdempotencyKey: uuid.NewString(), Action: "test.low", Title: "x", Payload: json.RawMessage(`{"customer_id":"C-1"}`),
	})
	s.code(err, fault.InvalidArgument)
	withNote, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{
		Rationale: "Test rationale.", IdempotencyKey: uuid.NewString(), Action: "test.low", Title: "x", Payload: json.RawMessage(`{"customer_id":"C-1","note":"n-1"}`),
	})
	s.Require().NoError(err)
	s.Require().Equal("note", withNote.KeyField)
	s.Require().JSONEq(`"n-1"`, string(withNote.KeyValue))
	done, reason = s.run(t, withNote.Id)
	s.Require().Equal(proposals.StatusExecuted, done.Status, reason)
	s.Require().Equal(int64(0), done.ExecutionBasis.PerKey.Spent, "what ran for C-1 under the old field is named by it")
	// What was made under the old field keeps it, and waits.
	waiting, reason = s.run(t, kept.Id)
	s.Require().Equal(proposals.StatusPending, waiting.Status)
	s.Require().Equal("customer_id", waiting.KeyField)
	s.Require().Equal(proposals.SkipKeyMissing, reason)
}

func (s *PerKeySuite) Test_TheDatabaseHoldsTheBasisToItsOwnCount() {
	t := s.W.NewTenant(s.T(), "Acme")
	s.capped(t, 2)
	m := s.grant(t, mandates.Input{})
	first := s.propose(t.Agent, "C-1")
	done, reason := s.run(t, first.Id)
	s.Require().Equal(proposals.StatusExecuted, done.Status, reason)

	p := s.propose(t.Agent, "C-1")
	direct := func(id uuid.UUID, perKey any) error {
		// The mandate's part of the basis is right, so what is refused is
		// refused for the cap.
		spent, err := s.W.Kernel.Mandates.Spent(t.Owner, m.Id)
		s.Require().NoError(err)
		basis := map[string]any{"mandateId": m.Id, "policyRef": m.PolicyRef, "maxRisk": m.MaxRisk,
			"budgets": []map[string]any{{"kind": "count", "limit": m.BudgetCount, "spent": spent}}}
		if perKey != nil {
			basis["perKey"] = perKey
		}
		raw, err := json.Marshal(basis)
		s.Require().NoError(err)
		return db.InTx(t.System, s.W.Pg.App, func(tx pgx.Tx) error {
			if _, err := tx.Exec(t.System, `SELECT set_config('mandate.executing_proposal', $1, true)`, id.String()); err != nil {
				return err
			}
			_, err := tx.Exec(t.System, `UPDATE mandate.proposals SET status = 'executed', execution_basis = $1 WHERE id = $2`, raw, id)
			return err
		})
	}
	right := map[string]any{"field": "customer_id", "limit": 2, "windowSeconds": ninetyDays, "spent": 1}
	for name, perKey := range map[string]any{
		"no cap cited":       nil,
		"another count":      map[string]any{"field": "customer_id", "limit": 2, "windowSeconds": ninetyDays, "spent": 0},
		"another cap":        map[string]any{"field": "customer_id", "limit": 3, "windowSeconds": ninetyDays, "spent": 1},
		"another window":     map[string]any{"field": "customer_id", "limit": 2, "windowSeconds": 60, "spent": 1},
		"another field":      map[string]any{"field": "note", "limit": 2, "windowSeconds": ninetyDays, "spent": 1},
		"a count as text":    map[string]any{"field": "customer_id", "limit": 2, "windowSeconds": ninetyDays, "spent": "1"},
		"not an object":      "customer_id",
		"a field left out":   map[string]any{"field": "customer_id", "limit": 2, "spent": 1},
		"a window as a text": map[string]any{"field": "customer_id", "limit": 2, "windowSeconds": "7776000", "spent": 1},
	} {
		err := direct(p.Id, perKey)
		s.Require().Error(err, name)
		s.Require().Equal(fault.PermissionDenied, fault.CodeOf(fault.FromDb(err)), "%s: %v", name, err)
	}
	s.Require().NoError(direct(p.Id, right))

	// At the cap the database refuses whatever the basis says.
	over := s.propose(t.Agent, "C-1")
	for _, spent := range []int{0, 1, 2} {
		err := direct(over.Id, map[string]any{"field": "customer_id", "limit": 2, "windowSeconds": ninetyDays, "spent": spent})
		s.Require().Equal(fault.PermissionDenied, fault.CodeOf(fault.FromDb(err)), "claiming %d: %v", spent, err)
	}

	// An action without a cap takes no basis that cites one.
	s.capped(t, 0)
	err := direct(over.Id, right)
	s.Require().Equal(fault.PermissionDenied, fault.CodeOf(fault.FromDb(err)), "%v", err)
	s.Require().NoError(direct(over.Id, nil))
}

func (s *PerKeySuite) Test_WhatIsAKey() {
	ctx := context.Background()
	key := func(path, payload string) *string {
		var out *string
		s.Require().NoError(s.W.Pg.Owner.QueryRow(ctx, `SELECT mandate.key_of($1, $2::jsonb)::text`, path, payload).Scan(&out))
		return out
	}
	for name, c := range map[string]struct{ path, payload, want string }{
		"a string as written":      {"customer_id", `{"customer_id":"C-1"}`, `"C-1"`},
		"its case kept":            {"customer_id", `{"customer_id":"c-1"}`, `"c-1"`},
		"its spaces kept":          {"customer_id", `{"customer_id":" C-1"}`, `" C-1"`},
		"a whole number":           {"account", `{"account":42}`, `42`},
		"the same with a fraction": {"account", `{"account":42.0}`, `42`},
		"and as an exponent":       {"account", `{"account":4.2e1}`, `42`},
		"nineteen digits whole":    {"account", `{"account":9007199254740993123}`, `9007199254740993123`},
		"a negative id":            {"account", `{"account":-7}`, `-7`},
		"a nested field":           {"order.customer", `{"order":{"customer":"C-9"}}`, `"C-9"`},
		"200 characters":           {"k", `{"k":"` + strings.Repeat("x", 200) + `"}`, `"` + strings.Repeat("x", 200) + `"`},
	} {
		got := key(c.path, c.payload)
		s.Require().NotNil(got, name)
		s.Require().Equal(c.want, *got, name)
	}
	for name, c := range map[string]struct{ path, payload string }{
		"no such field":          {"customer_id", `{}`},
		"null":                   {"customer_id", `{"customer_id":null}`},
		"an empty string":        {"customer_id", `{"customer_id":""}`},
		"201 characters":         {"k", `{"k":"` + strings.Repeat("x", 201) + `"}`},
		"a fraction":             {"account", `{"account":42.5}`},
		"true":                   {"account", `{"account":true}`},
		"an object":              {"account", `{"account":{"id":1}}`},
		"a list":                 {"account", `{"account":[1]}`},
		"a list on the way":      {"order.customer", `{"order":[{"customer":"C-9"}]}`},
		"a path that is not one": {"0", `{"0":"x"}`},
		"a number beyond any id": {"account", `{"account":1e41}`},
		"no path":                {"", `{"":"x"}`},
	} {
		s.Require().Nil(key(c.path, c.payload), name)
	}
	// A string and a number are never one key, and 42 and 42.0 are.
	var same, apart bool
	s.Require().NoError(s.W.Pg.Owner.QueryRow(ctx, `SELECT mandate.key_of('a', '{"a":42}') = mandate.key_of('a', '{"a":42.0}'),
		mandate.key_of('a', '{"a":42}') <> mandate.key_of('a', '{"a":"42"}')`).Scan(&same, &apart))
	s.Require().True(same)
	s.Require().True(apart)
}

func (s *PerKeySuite) Test_AKeyFieldIsOneTheSchemaRequires() {
	t := s.W.NewTenant(s.T(), "Acme")
	base := actions.Input{Key: "refunds.issue", Risk: mandates.RiskLow, MayExecute: true, Connector: actions.ConnectorNone}
	for name, c := range map[string]struct {
		schema, field string
		perKey        *mandates.AtMost
		says          string
	}{
		"no schema":            {"", "customer_id", nil, "needs a payload schema"},
		"not required":         {`{"type":"object","properties":{"customer_id":{"type":"string"}}}`, "customer_id", nil, "must require the key field"},
		"not a property":       {`{"type":"object","required":["customer_id"]}`, "customer_id", nil, "must require the key field"},
		"a number":             {`{"type":"object","required":["customer_id"],"properties":{"customer_id":{"type":"number"}}}`, "customer_id", nil, "string or an integer"},
		"a string or null":     {`{"type":"object","required":["customer_id"],"properties":{"customer_id":{"type":["string","null"]}}}`, "customer_id", nil, "string or an integer"},
		"its parent optional":  {`{"type":"object","properties":{"order":{"type":"object","required":["customer"],"properties":{"customer":{"type":"string"}}}}}`, "order.customer", nil, "must require the key field"},
		"not a path":           {customerSchema, "customer-id", nil, "payload path"},
		"a cap without a key":  {customerSchema, "", &mandates.AtMost{Count: 1, WindowSeconds: 3600}, "needs a key field"},
		"a cap of none":        {customerSchema, "customer_id", &mandates.AtMost{Count: 0, WindowSeconds: 3600}, "the count is 1 to"},
		"a window of a second": {customerSchema, "customer_id", &mandates.AtMost{Count: 1, WindowSeconds: 1}, "from 1 minute to 366 days"},
		"a window of 367 days": {customerSchema, "customer_id", &mandates.AtMost{Count: 1, WindowSeconds: 367 * 86400}, "from 1 minute to 366 days"},
	} {
		input := base
		input.Schema, input.KeyField, input.PerKey = json.RawMessage(c.schema), c.field, c.perKey
		_, err := s.W.Kernel.Actions.Define(t.Owner, input)
		s.code(err, fault.InvalidArgument)
		s.Require().Contains(err.Error(), c.says, name)
	}
	// The database says the same, past the service.
	s.invalid(t.Owner, `INSERT INTO mandate.actions (id, tenant_id, key, description, risk, connector_kind, key_field) VALUES ($1, $2, 'a.b', '', 'low', 'builtin', 'customer_id')`, uuid.New(), t.Id)
	s.invalid(t.Owner, `INSERT INTO mandate.actions (id, tenant_id, key, description, risk, connector_kind, schema, per_key_count, per_key_window_seconds) VALUES ($1, $2, 'a.b', '', 'low', 'builtin', '{}', 1, 3600)`, uuid.New(), t.Id)
	s.invalid(t.Owner, `INSERT INTO mandate.actions (id, tenant_id, key, description, risk, connector_kind, schema, key_field, per_key_count) VALUES ($1, $2, 'a.b', '', 'low', 'builtin', '{}', 'c', 1)`, uuid.New(), t.Id)
	s.invalid(t.Owner, `INSERT INTO mandate.actions (id, tenant_id, key, description, risk, connector_kind, schema, key_field, per_key_count, per_key_window_seconds) VALUES ($1, $2, 'a.b', '', 'low', 'builtin', '{}', 'c', 1, 59)`, uuid.New(), t.Id)

	// A nested integer key, required all the way, is taken, and comes back.
	input := base
	input.Schema = json.RawMessage(`{"type":"object","required":["order"],"properties":{"order":{"type":"object","required":["customer"],"properties":{"customer":{"type":"integer"}}}}}`)
	input.KeyField, input.PerKey = "order.customer", &mandates.AtMost{Count: 3, WindowSeconds: 86400}
	defined, err := s.W.Kernel.Actions.Define(t.Owner, input)
	s.Require().NoError(err)
	s.Require().Equal("order.customer", defined.KeyField)
	s.Require().Equal(&mandates.AtMost{Count: 3, WindowSeconds: 86400}, defined.PerKey)
	s.Require().Empty(defined.KeyNotes(), "an integer key has one form, and the action has no facts")
	event := s.lastEvent(t.Owner, defined.Id, "action.defined")
	s.Require().Equal("order.customer", event["keyField"])
	s.Require().EqualValues(3, event["perKeyCount"])
	s.Require().EqualValues(86400, event["perKeyWindowSeconds"])

	// Defined again without them, both are gone.
	input.KeyField, input.PerKey = "", nil
	defined, err = s.W.Kernel.Actions.Define(t.Owner, input)
	s.Require().NoError(err)
	s.Require().Empty(defined.KeyField)
	s.Require().Nil(defined.PerKey)

	// A text key with no pattern, and one not paired with a fact, are noted.
	input.Schema = json.RawMessage(`{"type":"object","required":["customer_id"],"properties":{"customer_id":{"type":"string"}}}`)
	input.KeyField = "customer_id"
	loose, err := input.AsDefined()
	s.Require().NoError(err)
	s.Require().Len(loose.KeyNotes(), 1)
	s.Require().Contains(loose.KeyNotes()[0], "no pattern")
	input.Schema = json.RawMessage(customerSchema)
	input.FactsSchema = json.RawMessage(`{"type":"object","properties":{"customer_id":{"type":"string"}}}`)
	unpaired, err := input.AsDefined()
	s.Require().NoError(err)
	s.Require().Len(unpaired.KeyNotes(), 1)
	s.Require().Contains(unpaired.KeyNotes()[0], "not paired with a fact")
	input.FactPairs = []mandates.Pair{{Claim: "customer_id", Fact: "customer_id"}}
	paired, err := input.AsDefined()
	s.Require().NoError(err)
	s.Require().Empty(paired.KeyNotes())
}

func (s *PerKeySuite) Test_ADryRunIsHeldToTheCapAndSpendsNothing() {
	t := s.W.NewTenant(s.T(), "Acme")
	s.capped(t, 1)
	s.grant(t, mandates.Input{})
	dry := s.W.DryRunAgent(s.T(), t)

	// Any number of dry runs for a customer would each be allowed.
	for range 3 {
		p := s.propose(dry.Agent, "C-1")
		done, reason := s.run(t, p.Id)
		s.Require().Equal(proposals.StatusWouldAllow, done.Status, reason)
		s.Require().Equal(int64(0), done.ExecutionBasis.PerKey.Spent)
	}
	// And they are nothing to a live one.
	live := s.propose(t.Agent, "C-1")
	done, reason := s.run(t, live.Id)
	s.Require().Equal(proposals.StatusExecuted, done.Status, reason)
	// After it, a dry run for that customer waits as a live one would.
	p := s.propose(dry.Agent, "C-1")
	waiting, reason := s.run(t, p.Id)
	s.Require().Equal(proposals.StatusPending, waiting.Status)
	s.Require().Equal(proposals.SkipKeyLimitReached, reason)
}

func (s *PerKeySuite) Test_AMandateAllowsAtMostSoManyWithinAWindow() {
	t := s.W.NewTenant(s.T(), "Acme")
	hour := mandates.AtMost{Count: 2, WindowSeconds: 3600}
	total := mandates.AtMost{Count: 4, WindowSeconds: 30 * 86400}
	m := s.grant(t, mandates.Input{Actions: []string{"test.low"}, BudgetCount: 50, AtMost: []mandates.AtMost{hour, total}})
	s.Require().Equal([]mandates.AtMost{hour, total}, m.AtMost)
	stored, err := s.W.Kernel.Mandates.Get(t.Owner, m.Id)
	s.Require().NoError(err)
	s.Require().Equal([]mandates.AtMost{hour, total}, stored.AtMost)
	granted := s.lastEvent(t.Owner, m.Id, "mandate.granted")
	s.Require().Len(granted["atMost"], 2)

	plain := func() proposals.Proposal {
		p, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{
			Rationale: "Test rationale.", IdempotencyKey: uuid.NewString(), Action: "test.low", Title: "x", Payload: json.RawMessage(`{}`),
		})
		s.Require().NoError(err)
		return p
	}
	var ran []uuid.UUID
	for i := range 2 {
		done, reason := s.run(t, plain().Id)
		s.Require().Equal(proposals.StatusExecuted, done.Status, reason)
		s.Require().Equal([]proposals.Budget{
			{Kind: proposals.BudgetCount, Limit: 50, Spent: int64(i)},
			{Kind: proposals.BudgetWindow, Limit: 2, Spent: int64(i), WindowSeconds: 3600},
			{Kind: proposals.BudgetWindow, Limit: 4, Spent: int64(i), WindowSeconds: 30 * 86400},
		}, done.ExecutionBasis.Budgets)
		ran = append(ran, done.Id)
	}
	third := plain()
	waiting, reason := s.run(t, third.Id)
	s.Require().Equal(proposals.StatusPending, waiting.Status)
	s.Require().Equal(mandates.SkipLimitReached, reason)
	s.Require().Equal(proposals.FamilyBudgetSpent, proposals.ReasonOf(reason).Family)

	// Past the service, a basis that leaves a window out, or misstates
	// one, is refused; so is one that claims room where there is none.
	forge := func(id uuid.UUID, budgets []proposals.Budget) error {
		_, _, err := s.W.Kernel.Proposals.Execute(t.System, id, func(context.Context, pgx.Tx, proposals.Proposal, mandates.Subject) (proposals.ExecutionBasis, string, error) {
			return proposals.ExecutionBasis{MandateId: m.Id, PolicyRef: m.PolicyRef, MaxRisk: m.MaxRisk, Budgets: budgets}, "", nil
		})
		return err
	}
	month := proposals.Budget{Kind: proposals.BudgetCount, Limit: 50, Spent: 2}
	for name, budgets := range map[string][]proposals.Budget{
		"the month alone":    {month},
		"one window":         {month, {Kind: proposals.BudgetWindow, Limit: 4, Spent: 2, WindowSeconds: 30 * 86400}},
		"room claimed":       {month, {Kind: proposals.BudgetWindow, Limit: 2, Spent: 1, WindowSeconds: 3600}, {Kind: proposals.BudgetWindow, Limit: 4, Spent: 2, WindowSeconds: 30 * 86400}},
		"the count as it is": {month, {Kind: proposals.BudgetWindow, Limit: 2, Spent: 2, WindowSeconds: 3600}, {Kind: proposals.BudgetWindow, Limit: 4, Spent: 2, WindowSeconds: 30 * 86400}},
		"a wider limit":      {month, {Kind: proposals.BudgetWindow, Limit: 9, Spent: 2, WindowSeconds: 3600}, {Kind: proposals.BudgetWindow, Limit: 4, Spent: 2, WindowSeconds: 30 * 86400}},
		"the wrong order":    {month, {Kind: proposals.BudgetWindow, Limit: 4, Spent: 2, WindowSeconds: 30 * 86400}, {Kind: proposals.BudgetWindow, Limit: 2, Spent: 2, WindowSeconds: 3600}},
		"the month's kind":   {month, {Kind: proposals.BudgetCount, Limit: 2, Spent: 2, WindowSeconds: 3600}, {Kind: proposals.BudgetWindow, Limit: 4, Spent: 2, WindowSeconds: 30 * 86400}},
	} {
		s.code(forge(third.Id, budgets), fault.PermissionDenied)
		s.T().Log(name, "refused by the database")
	}

	// Two hours on, the hour has room again, and the longer window counts on.
	for _, id := range ran {
		s.setBack(id, "2 hours")
	}
	for i := range 2 {
		done, reason := s.run(t, plain().Id)
		s.Require().Equal(proposals.StatusExecuted, done.Status, reason)
		s.Require().Equal(int64(0), done.ExecutionBasis.Budgets[1].Spent, "each is set back at once, so the hour is empty")
		s.Require().Equal(int64(2+i), done.ExecutionBasis.Budgets[2].Spent)
		s.setBack(done.Id, "2 hours")
	}
	waiting, reason = s.run(t, plain().Id)
	s.Require().Equal(proposals.StatusPending, waiting.Status)
	s.Require().Equal(mandates.SkipLimitReached, reason, "four in thirty days")

	// A second mandate with room takes what the first leaves, as with a
	// spent budget: an "at most" bounds its own mandate.
	other := s.grant(t, mandates.Input{Actions: []string{"test.low"}})
	done, reason := s.run(t, plain().Id)
	s.Require().Equal(proposals.StatusExecuted, done.Status, reason)
	s.Require().Equal(other.Id, done.ExecutionBasis.MandateId)

	// What a grant refuses, and the database past it.
	for name, atMost := range map[string][]mandates.AtMost{
		"four":            {hour, hour, hour, hour},
		"a count of none": {{Count: 0, WindowSeconds: 3600}},
		"under a minute":  {{Count: 1, WindowSeconds: 59}},
		"beyond 366 days": {{Count: 1, WindowSeconds: 366*86400 + 1}},
	} {
		_, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 1, PolicyRef: "P", Days: 1, AtMost: atMost})
		s.code(err, fault.InvalidArgument)
		s.T().Log(name, err)
	}
	for _, atMost := range []string{`{}`, `[{}]`, `[{"count":1}]`, `[{"count":1,"windowSeconds":3600,"per":"x"}]`, `[{"count":1.5,"windowSeconds":3600}]`,
		`[{"count":"1","windowSeconds":3600}]`, `[{"count":1,"windowSeconds":59}]`, `[1]`, `null`,
		// A whole number written with a fraction or an exponent would pass a
		// check of its value and then fail every reader that casts its text.
		`[{"count":20,"windowSeconds":3600.0}]`, `[{"count":20.0,"windowSeconds":3600}]`,
		// Two keys, one of them misnamed: neither plainly right nor wrong.
		`[{"count":5,"window":3600}]`, `[{"count":5,"Count":"x"}]`, `[{"windowSeconds":3600,"window":1}]`,
		`[{"count":1,"windowSeconds":60},{"count":1,"windowSeconds":60},{"count":1,"windowSeconds":60},{"count":1,"windowSeconds":60}]`} {
		s.invalid(t.Owner, `INSERT INTO mandate.mandates (id, tenant_id, actions, max_risk, budget_count, policy_ref, valid_until, at_most)
			VALUES ($1, $2, '{test.low}', 'low', 1, 'P', now() + interval '1 day', $3::jsonb)`, uuid.New(), t.Id, atMost)
	}
	// A mandate's "at most" never changes.
	s.Require().Error(s.exec(t.Owner, `UPDATE mandate.mandates SET at_most = '[]' WHERE id = $1`, m.Id))
}

func (s *PerKeySuite) Test_AKeysLastPlaceIsTakenOnce() {
	t := s.W.NewTenant(s.T(), "Acme")
	s.capped(t, 3)
	// Two mandates, the first with room for two: the three places are
	// shared between them, and never more than three are taken.
	s.grant(t, mandates.Input{AgentId: &t.AgentId, BudgetCount: 2})
	s.grant(t, mandates.Input{Actions: []string{"*"}})

	const n = 12
	ids := make([]uuid.UUID, n)
	for i := range ids {
		ids[i] = s.propose(t.Agent, "C-1").Id
	}
	// A person approves one of them while the executions run.
	approveErr := make(chan error, 1)
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i, id := range ids[1:] {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = s.W.Kernel.ExecuteProposal(context.Background(), t.Id, id)
		}()
	}
	go func() {
		_, err := s.W.Kernel.Proposals.Approve(t.Reviewer, ids[0], proposals.Decision{})
		approveErr <- err
	}()
	wg.Wait()
	s.Require().NoError(<-approveErr)
	for _, err := range errs {
		s.Require().NoError(err)
	}

	// In the order of the log, which is the order of the lock: each
	// execution was the first, second or third carried out for the key,
	// and its basis says how many came before it.
	carried := 0
	executed := 0
	for _, e := range s.chainOf(t) {
		switch e.Type {
		case "proposal.approved":
			carried++
		case "proposal.executed":
			var payload struct {
				Basis proposals.ExecutionBasis `json:"basis"`
			}
			s.Require().NoError(json.Unmarshal(e.Payload, &payload))
			s.Require().Equal(int64(carried), payload.Basis.PerKey.Spent, "what the execution counted is what was carried out before it")
			s.Require().Less(carried, 3, "no execution after the cap's number was carried out")
			carried++
			executed++
		}
	}
	s.Require().GreaterOrEqual(carried, 3, "the places were taken")
	s.Require().LessOrEqual(executed, 3)
	s.Require().LessOrEqual(carried, 4, "at most the cap, and the person's one more")
	s.verifyChain(t.Owner)
}

// A mandate written past the service to hold from a time still ahead is
// not in force, and is not one granted while an execution ran: the proposal
// is left to a person with its reason, not run again and again.
func (s *PerKeySuite) Test_AMandateThatHoldsFromLaterLeavesTheProposalWithItsReason() {
	t := s.W.NewTenant(s.T(), "Acme")
	s.Require().NoError(s.exec(t.Owner, `INSERT INTO mandate.mandates (id, tenant_id, actions, max_risk, budget_count, policy_ref, valid_from, valid_until)
		VALUES ($1, $2, '{test.low}', 'low', 10, 'P-LATER', now() + interval '1 hour', now() + interval '2 days')`, uuid.New(), t.Id))
	p, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{
		Rationale: "Test rationale.", IdempotencyKey: uuid.NewString(), Action: "test.low", Title: "x", Payload: json.RawMessage(`{}`),
	})
	s.Require().NoError(err)
	waiting, reason := s.run(t, p.Id)
	s.Require().Equal(proposals.StatusPending, waiting.Status)
	s.Require().Equal(mandates.SkipNoMandate, reason)
}

func (s *PerKeySuite) Test_ReplacingAMandateUnderExecutionsDoesNotDeadlock() {
	t := s.W.NewTenant(s.T(), "Acme")
	current := s.grant(t, mandates.Input{Actions: []string{"test.low"}, BudgetCount: 1000})
	const rounds = 25
	ids := make([]uuid.UUID, rounds*4)
	for i := range ids {
		p, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{
			Rationale: "Test rationale.", IdempotencyKey: uuid.NewString(), Action: "test.low", Title: "x", Payload: json.RawMessage(`{}`),
		})
		s.Require().NoError(err)
		ids[i] = p.Id
		if i%25 == 24 {
			// Stay under the agent's proposals a minute.
			_, err := s.W.Pg.Owner.Exec(context.Background(), `BEGIN; SET LOCAL session_replication_role = replica;
				UPDATE mandate.proposals SET created_at = created_at - interval '2 hours' WHERE agent_id = '`+t.AgentId.String()+`'; COMMIT;`)
			s.Require().NoError(err)
		}
	}
	var wg sync.WaitGroup
	executeErrs := make([]error, len(ids))
	var reruns atomic.Int64
	for w := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := w; i < len(ids); i += 4 {
				// An execution that met a newer grant on every attempt is
				// left to its job, which runs it again later: so does this
				// worker, after a pause, as long as the replacements go on.
				// Nothing else may fail.
				for range 20 {
					executeErrs[i] = s.W.Kernel.ExecuteProposal(context.Background(), t.Id, ids[i])
					if !errors.Is(executeErrs[i], pgmandate.ErrGrantedSince) {
						break
					}
					reruns.Add(1)
					time.Sleep(time.Duration(5+i%7) * time.Millisecond)
				}
			}
		}()
	}
	var replaceErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range rounds {
			next, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{
				Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 1000, PolicyRef: "POLICY-1", Days: 30, Replaces: &current.Id,
			})
			if err != nil {
				replaceErr = err
				return
			}
			current = next
			// An owner does not replace a mandate in a tight loop; a few
			// milliseconds apart is already faster than any does.
			time.Sleep(10 * time.Millisecond)
		}
	}()
	wg.Wait()
	s.Require().NoError(replaceErr, "a replacement locks the mandate it replaces before it writes to the log")
	for _, err := range executeErrs {
		s.Require().NoError(err)
	}
	s.T().Logf("%d executions met a newer grant on every attempt and ran again", reruns.Load())
	// A mandate was in force the whole time, so every proposal ran: one
	// whose execution waited for a replacement is carried out under the
	// new mandate, not left to a person with no mandate.
	for _, id := range ids {
		p, err := s.W.Kernel.Proposals.Get(t.Owner, id)
		s.Require().NoError(err)
		reason, _, err := s.W.Kernel.Proposals.SkipReason(t.Owner, id)
		s.Require().NoError(err)
		s.Require().Equal(proposals.StatusExecuted, p.Status, "left with %s while a mandate was being replaced", reason)
	}
	s.verifyChain(t.Owner)
}

// chainOf is the tenant's log in order.
func (s *PerKeySuite) chainOf(t testfix.Tenant) []events.Stored {
	s.T().Helper()
	var chain []events.Stored
	s.Require().NoError(db.InTx(t.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
		var err error
		chain, err = events.List(t.Owner, tx, nil, 0)
		return err
	}))
	return chain
}
