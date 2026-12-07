// Package mandates holds the mandates: standing permissions, as rows, that let an
// agent act without a person. A mandate names the agent (or all), the
// actions, the highest risk, a budget per calendar month, a reference to the
// policy document it rests on (recorded, not checked), and until when it holds, and it may narrow all that
// with a condition on the content of a proposal. An owner grants it,
// nothing changes it, and it is revoked once. High risk is never delegated.
package mandates

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/andreas-lindfalk/pgmandate/modules/mandates/internal/repo"
	"github.com/andreas-lindfalk/pgmandate/pkg/actor"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

const (
	RiskLow    = "low"
	RiskMedium = "medium"
	RiskHigh   = "high"

	maxDays        = 366
	maxBudgetCount = 1_000_000_000
)

// RiskRank orders the risk levels; -1 for an unknown one.
func RiskRank(risk string) int {
	switch risk {
	case RiskLow:
		return 0
	case RiskMedium:
		return 1
	case RiskHigh:
		return 2
	}
	return -1
}

type Mandate struct {
	Id          uuid.UUID
	AgentId     *uuid.UUID
	Actions     []string
	MaxRisk     string
	BudgetCount int64
	PolicyRef   string
	Department  string
	GrantedBy   *uuid.UUID
	ValidFrom   time.Time
	ValidUntil  time.Time
	RevokedAt   *time.Time
	RevokedBy   *uuid.UUID
	CreatedAt   time.Time
	// Condition is the CEL condition the mandate was granted with, or empty.
	Condition string
	// AtMost bounds its executions within windows other than the month, in
	// the order granted; none for most mandates.
	AtMost []AtMost
	// Examples are the payloads it must allow and must leave to a person
	// (docs/design-try-second-round.md, 6); none for most mandates.
	Examples []Example
	// plan is the condition compiled, as stored with the mandate.
	plan Plan
}

type Input struct {
	// AgentId nil means every agent of the tenant.
	AgentId *uuid.UUID
	// Actions are keys (tickets.create), prefixes (tickets.*) or *.
	Actions []string
	// MaxRisk is low or medium. High is never delegated.
	MaxRisk string
	// BudgetCount is how many executions it may allow per UTC calendar month.
	BudgetCount int64
	// PolicyRef names the policy document the mandate rests on. It is recorded
	// with every decision the mandate allows; the document itself is not
	// stored or checked.
	PolicyRef string
	// Days the mandate holds from now, at most 366.
	Days int
	// Department is an optional label.
	Department string
	// Condition optionally narrows the mandate by the content of a proposal,
	// such as payload.amount <= 500. See CompileCondition for what it may say.
	Condition string
	// AtMost optionally bounds its executions within rolling windows, up to
	// three: 20 in an hour, or a total over the mandate's life.
	AtMost []AtMost
	// Replaces optionally names a mandate in force that the grant replaces:
	// it is revoked in the grant's transaction.
	Replaces *uuid.UUID
	// Examples are payloads it must allow and payloads that must wait, up
	// to MaxExamples; the kernel judges them before the grant.
	Examples []Example
}

type Service struct {
	pool *pgxpool.Pool
	// builtin lists the actions an embedded host registered in code, by key,
	// with their payload schema or nil.
	builtin func() map[string]json.RawMessage
}

func NewService(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool}
}

// SetBuiltin tells the service which actions exist only as code, so a
// condition is checked against their schemas too. The kernel wires it.
func (s *Service) SetBuiltin(builtin func() map[string]json.RawMessage) {
	s.builtin = builtin
}

// Grant creates a mandate in the tenant in scope. Only an owner may, which
// the database enforces.
func (s *Service) Grant(ctx context.Context, input Input) (Mandate, error) {
	return s.GrantWith(ctx, input, nil)
}

// Hold is run in a transaction that writes a mandate's examples, before
// the mandate is locked or written: the kernel locks the actions the
// examples name there, in the order locks are taken, and judges them as
// those actions are, so no change of an action commits between the
// judgement and the write. Nil holds nothing.
type Hold func(ctx context.Context, tx pgx.Tx, examples []Example) error

// GrantWith is Grant with hold run first in its transaction, over the
// grant's examples as they are stored.
func (s *Service) GrantWith(ctx context.Context, input Input, hold Hold) (Mandate, error) {
	tenantId, ok := actor.TenantFrom(ctx)
	if !ok {
		return Mandate{}, fault.New(fault.InvalidArgument, "no tenant in scope")
	}
	input, draft, plan, planJson, err := input.validate()
	if err != nil {
		return Mandate{}, err
	}
	var condition *string
	if input.Condition != "" {
		condition = &input.Condition
	}
	atMost := input.AtMost
	if atMost == nil {
		atMost = []AtMost{}
	}
	atMostJson, err := json.Marshal(atMost)
	if err != nil {
		return Mandate{}, err
	}
	examplesStored, err := examplesJson(input.Examples)
	if err != nil {
		return Mandate{}, err
	}
	id := uuid.New()
	var result Mandate
	err = db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := repo.New(tx)
		if hold != nil {
			if err := hold(ctx, tx, input.Examples); err != nil {
				return err
			}
		}
		// The mandate it replaces is locked before anything is written to
		// the log: an execution under it holds its row and then takes the
		// log, and a grant that took them the other way round could
		// deadlock with it.
		if input.Replaces != nil {
			if _, err := q.LockMandate(ctx, *input.Replaces); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		if err := s.checkDraftIn(ctx, q, draft, plan); err != nil {
			return err
		}
		var department *string
		if input.Department != "" {
			department = &input.Department
		}
		if err := q.InsertMandate(ctx, repo.InsertMandateParams{
			Id: id, TenantId: tenantId, AgentId: input.AgentId, Actions: input.Actions, MaxRisk: input.MaxRisk,
			BudgetCount: input.BudgetCount, PolicyRef: input.PolicyRef, Department: department,
			// Days of 24 hours: a daylight saving change never makes 366
			// days an hour longer than the database's check allows.
			Lasts:     pgtype.Interval{Microseconds: (time.Duration(input.Days) * 24 * time.Hour).Microseconds(), Valid: true},
			Condition: condition, ConditionPlan: planJson, AtMost: atMostJson, Examples: examplesStored,
		}); err != nil {
			return err
		}
		row, err := q.GetMandate(ctx, id)
		if err != nil {
			return err
		}
		result = toMandate(row)
		granted := map[string]any{
			"agentId": input.AgentId, "actions": input.Actions, "maxRisk": input.MaxRisk, "budgetCount": input.BudgetCount,
			"policyRef": input.PolicyRef, "department": input.Department, "validUntil": result.ValidUntil.UTC().Format(time.RFC3339),
			"condition": input.Condition,
		}
		if len(atMost) > 0 {
			granted["atMost"] = atMost
		}
		// The examples by digest: an owner's text, which may name ids.
		if len(input.Examples) > 0 {
			granted["examples"] = len(input.Examples)
			if granted["examplesSha256"], err = events.Digest(json.RawMessage(examplesStored)); err != nil {
				return err
			}
		}
		if input.Replaces != nil {
			granted["replaces"] = *input.Replaces
		}
		if _, err = events.Append(ctx, tx, events.Event{Type: "mandate.granted", SubjectId: id, Payload: granted}); err != nil {
			return err
		}
		if input.Replaces == nil {
			return nil
		}
		return s.replaceIn(ctx, tx, q, *input.Replaces, id, result.CreatedAt)
	})
	return result, fault.FromDb(err)
}

// validate checks a grant's own terms, in the order Grant has always
// checked them (the department, the terms, the policy and the days, so a
// grant wrong in two ways is told the same), and compiles its condition.
func (input Input) validate() (Input, Draft, Plan, []byte, error) {
	input.PolicyRef = strings.TrimSpace(input.PolicyRef)
	input.Department = strings.TrimSpace(input.Department)
	input.Condition = strings.TrimSpace(input.Condition)
	draft := Draft{AgentId: input.AgentId, Actions: input.Actions, MaxRisk: input.MaxRisk, BudgetCount: input.BudgetCount, Condition: input.Condition, AtMost: input.AtMost}
	if utf8.RuneCountInString(input.Department) > 100 {
		return input, draft, Plan{}, nil, fault.New(fault.InvalidArgument, "the department can be at most 100 characters")
	}
	if err := draft.checkTerms(); err != nil {
		return input, draft, Plan{}, nil, err
	}
	switch {
	case input.PolicyRef == "" || utf8.RuneCountInString(input.PolicyRef) > 200:
		return input, draft, Plan{}, nil, fault.New(fault.InvalidArgument, "a mandate rests on a policy document: give its reference, 1 to 200 characters")
	case input.Days < 1 || input.Days > maxDays:
		return input, draft, Plan{}, nil, fault.New(fault.InvalidArgument, "a mandate holds for 1 to 366 days")
	}
	plan, planJson, err := draft.compile()
	if err != nil {
		return input, draft, plan, planJson, err
	}
	examples, err := CheckExamples(input.Actions, input.Examples)
	if err != nil {
		return input, draft, plan, planJson, err
	}
	input.Examples = examples
	return input, draft, plan, planJson, nil
}

// Checked is the input as a grant stores it, after its own checks: its
// texts trimmed and its examples each naming their action. It reads
// nothing; the kernel judges the examples on it.
func (input Input) Checked() (Input, error) {
	checked, _, _, _, err := input.validate()
	return checked, err
}

// errNoLongerInForce refuses examples for a mandate revoked or run out.
var errNoLongerInForce = fault.New(fault.FailedPrecondition, "the mandate is no longer in force: its examples are kept as they were")

// SetExamples changes the examples of a mandate in force, in place: they
// never widen what it allows, so its budget and its "at most" keep
// counting. Only an owner may, which the database enforces. hold is run
// first, as for GrantWith, over the examples as they are stored, and with
// the mandate as it is.
func (s *Service) SetExamples(ctx context.Context, id uuid.UUID, examples []Example, hold func(ctx context.Context, tx pgx.Tx, m Mandate, examples []Example) error) (Mandate, error) {
	var result Mandate
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := db.RequireOwner(ctx, tx); err != nil {
			return err
		}
		q := repo.New(tx)
		row, err := q.GetMandate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return fault.New(fault.NotFound, "mandate not found")
		} else if err != nil {
			return err
		}
		m := toMandate(row)
		// Said before the examples are judged, so that one that would not
		// hold is not what a revoked mandate is refused for. The update
		// below is what holds it, by the database's clock.
		if m.RevokedAt != nil || !m.ValidUntil.After(time.Now()) {
			return errNoLongerInForce
		}
		checked, err := CheckExamples(m.Actions, examples)
		if err != nil {
			return err
		}
		stored, err := examplesJson(checked)
		if err != nil {
			return err
		}
		// The actions first, then the mandate: the order locks are taken in.
		if hold != nil {
			if err := hold(ctx, tx, m, checked); err != nil {
				return err
			}
		}
		if _, err := q.LockMandate(ctx, id); err != nil {
			return err
		}
		changed, err := q.SetExamples(ctx, repo.SetExamplesParams{Id: id, Examples: stored})
		if err != nil {
			return err
		}
		if changed == 0 {
			return errNoLongerInForce
		}
		row, err = q.GetMandate(ctx, id)
		if err != nil {
			return err
		}
		result = toMandate(row)
		digest, err := events.Digest(json.RawMessage(stored))
		if err != nil {
			return err
		}
		_, err = events.Append(ctx, tx, events.Event{Type: "mandate.examples_set", SubjectId: id, Payload: map[string]any{
			"examples": len(checked), "examplesSha256": digest,
		}})
		return err
	})
	return result, fault.FromDb(err)
}

// LockActionsIn locks to share, in the caller's transaction, the tenant's
// definitions of the actions given, as an execution locks its action: a
// change of one waits for the transaction. Before any mandate is locked.
func (s *Service) LockActionsIn(ctx context.Context, tx pgx.Tx, keys []string) error {
	return repo.New(tx).LockActionsToShare(ctx, keys)
}

// LiveCoveringIn reads and locks to share, in the caller's transaction,
// the mandates in force, for any agent, that cover the action: those whose
// examples a change of the action is judged against. After the action.
func (s *Service) LiveCoveringIn(ctx context.Context, tx pgx.Tx, action string) ([]Mandate, error) {
	rows, err := repo.New(tx).LockLiveCovering(ctx, action)
	if err != nil {
		return nil, err
	}
	out := make([]Mandate, 0, len(rows))
	for _, row := range rows {
		out = append(out, toMandate(row))
	}
	return out, nil
}

// Validate checks a grant as Grant does, against the tables and the
// caller's role too, and writes nothing: so a caller that adds checks of its own (the kernel's
// CheckGrant) reports Grant's refusals first.
func (s *Service) Validate(ctx context.Context, input Input) error {
	_, draft, plan, _, err := input.validate()
	if err != nil {
		return err
	}
	return fault.FromDb(db.InReadTx(ctx, s.pool, func(tx pgx.Tx) error {
		// Only an owner grants: a reviewer is told that first.
		if err := db.RequireOwner(ctx, tx); err != nil {
			return err
		}
		q := repo.New(tx)
		if err := s.checkDraftIn(ctx, q, draft, plan); err != nil {
			return err
		}
		// What it replaces is checked here too, before the kernel's own
		// checks offer to grant anyway; Grant checks it again, locked.
		if input.Replaces != nil {
			return replaceable(ctx, q, *input.Replaces, time.Now())
		}
		return nil
	}))
}

// Draft is the terms of a grant that decide something, as tried against
// the record before a grant (docs/design-trying.md).
type Draft struct {
	// AgentId nil means every agent of the tenant.
	AgentId     *uuid.UUID
	Actions     []string
	MaxRisk     string
	BudgetCount int64
	Condition   string
	// AtMost bounds what it allows within rolling windows, as a grant's.
	AtMost []AtMost
}

func (d Draft) checkTerms() error {
	switch {
	case len(d.Actions) == 0 || len(d.Actions) > 50:
		return fault.New(fault.InvalidArgument, "a mandate names 1 to 50 actions")
	case !ValidPatterns(d.Actions):
		return fault.New(fault.InvalidArgument, "actions are keys like tickets.create, prefixes like tickets.*, or *")
	case d.MaxRisk != RiskLow && d.MaxRisk != RiskMedium:
		return fault.New(fault.InvalidArgument, "the risk limit is low or medium; high is never delegated")
	case d.BudgetCount < 1 || d.BudgetCount > maxBudgetCount:
		return fault.New(fault.InvalidArgument, "the budget is 1 to 1,000,000,000 executions a month")
	}
	if err := checkAtMost(d.AtMost); err != nil {
		return fault.New(fault.InvalidArgument, err.Error())
	}
	return nil
}

// compile compiles the condition, with its plan as stored; nil for none.
func (d Draft) compile() (Plan, []byte, error) {
	if d.Condition == "" {
		return Plan{}, nil, nil
	}
	plan, err := CompileCondition(d.Condition)
	if err != nil {
		return Plan{}, nil, err
	}
	planJson, err := json.Marshal(plan)
	return plan, planJson, err
}

// checkDraftIn checks, inside the caller's transaction, what a grant checks
// against the tables: the agent is the tenant's and live, and the condition
// fits the schemas of the actions it covers.
func (s *Service) checkDraftIn(ctx context.Context, q *repo.Queries, d Draft, plan Plan) error {
	if d.AgentId != nil {
		live, err := q.AgentState(ctx, *d.AgentId)
		if errors.Is(err, pgx.ErrNoRows) {
			return fault.New(fault.NotFound, "no such agent in this tenant")
		}
		if err != nil {
			return err
		}
		if !live {
			return fault.New(fault.InvalidArgument, "the agent is revoked")
		}
	}
	if d.Condition == "" {
		return nil
	}
	covered, err := s.coveredSchemas(ctx, q, d.Actions)
	if err != nil {
		return err
	}
	return checkCondition(d, plan, covered)
}

// checkCondition checks a draft's condition against the actions it covers:
// it fits their schemas, and reads only what an action held to facts only
// lets a condition read.
func checkCondition(d Draft, plan Plan, covered covered) error {
	if err := plan.CheckAgainstSchemasWithFacts(d.Actions, covered.payload, covered.facts); err != nil {
		return err
	}
	// An action held to facts only takes no condition that reads a claim
	// outside its claim fields.
	for _, key := range slices.Sorted(maps.Keys(covered.claimFields)) {
		if claims := covered.claimFields[key]; !plan.ReadsOnly(claims) {
			allowed := "none"
			if len(claims) > 0 {
				allowed = strings.Join(claims, ", ")
			}
			return conditionError("the action %s is held to facts only: a condition may read facts.*, the action and the payload fields %s, and this one reads others", key, allowed)
		}
	}
	return nil
}

// Covered is an action as a grant's condition is checked against it: its
// schemas, and what it lets a condition read.
type Covered struct {
	Key         string
	Schema      json.RawMessage
	FactsSchema json.RawMessage
	FactsOnly   bool
	ClaimFields []string
}

// CheckOver checks a grant's own terms, and its condition against the
// actions given, exactly as Grant checks them against the tenant's: for a
// plan of a setup whose actions are not defined yet
// (docs/design-apply-file.md). It reads nothing and writes nothing; the
// agent, and the caller's role, are Grant's to check.
func (input Input) CheckOver(actions []Covered) error {
	_, draft, plan, _, err := input.validate()
	if err != nil || draft.Condition == "" {
		return err
	}
	over := covered{claimFields: map[string][]string{}}
	for _, a := range actions {
		if !Covers(draft.Actions, a.Key) {
			continue
		}
		over.payload = append(over.payload, a.Schema)
		if len(a.FactsSchema) > 0 {
			over.facts = append(over.facts, a.FactsSchema)
		}
		if a.FactsOnly {
			over.claimFields[a.Key] = append([]string{}, a.ClaimFields...)
		}
	}
	return checkCondition(draft, plan, over)
}

// CheckDraft checks a draft as Grant checks a grant, and returns its
// condition compiled, nil when it has none. It writes nothing.
func (s *Service) CheckDraft(ctx context.Context, d Draft) (json.RawMessage, error) {
	var planJson json.RawMessage
	err := db.InReadTx(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		planJson, err = s.CheckDraftIn(ctx, tx, d)
		return err
	})
	if err != nil {
		return nil, fault.FromDb(err)
	}
	return planJson, nil
}

// CheckDraftIn is CheckDraft inside the caller's transaction, so that a try
// checks the draft against the snapshot it reads the record from.
func (s *Service) CheckDraftIn(ctx context.Context, tx pgx.Tx, d Draft) (json.RawMessage, error) {
	d.Condition = strings.TrimSpace(d.Condition)
	if err := d.checkTerms(); err != nil {
		return nil, err
	}
	plan, planJson, err := d.compile()
	if err != nil {
		return nil, err
	}
	if err := s.checkDraftIn(ctx, repo.New(tx), d, plan); err != nil {
		return nil, err
	}
	return planJson, nil
}

// coveredSchemas returns the payload schema of every action the patterns
// cover now, defined or builtin, with nil for one that has none. A tenant's
// definition takes precedence over the code, and a removed one hides it.
// covered is what a grant checks a condition against: the payload schemas
// and the facts schemas of the actions it covers, and the claim fields of
// those held to facts only.
type covered struct {
	payload, facts []json.RawMessage
	claimFields    map[string][]string
}

func (s *Service) coveredSchemas(ctx context.Context, q *repo.Queries, patterns []string) (covered, error) {
	rows, err := q.CoveredActions(ctx, patterns)
	if err != nil {
		return covered{}, err
	}
	defined := map[string]bool{}
	out := covered{claimFields: map[string][]string{}}
	for _, row := range rows {
		defined[row.Key] = true
		if row.Removed {
			continue
		}
		out.payload = append(out.payload, row.Schema)
		if len(row.FactsSchema) > 0 {
			out.facts = append(out.facts, row.FactsSchema)
		}
		if row.FactsOnly {
			claims := []string{}
			if err := json.Unmarshal(row.ClaimFields, &claims); err != nil {
				return covered{}, err
			}
			out.claimFields[row.Key] = claims
		}
	}
	if s.builtin != nil {
		for key, schema := range s.builtin() {
			if !defined[key] && Covers(patterns, key) {
				out.payload = append(out.payload, schema)
			}
		}
	}
	return out, nil
}

// replaceable says whether a grant may replace the mandate: it is the
// tenant's, as row security sees it, and in force at now.
func replaceable(ctx context.Context, q *repo.Queries, id uuid.UUID, now time.Time) error {
	row, err := q.GetMandate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return fault.New(fault.NotFound, "the mandate it replaces was not found")
	} else if err != nil {
		return err
	}
	if m := toMandate(row); m.RevokedAt != nil || !m.ValidUntil.After(now) {
		return fault.New(fault.FailedPrecondition, errReplacedEnded)
	}
	return nil
}

// errReplacedEnded is the refusal of a replacement of a mandate no longer
// in force, as clients match it.
const errReplacedEnded = "the mandate it replaces is no longer in force: grant it as a new mandate instead"

// replaceIn revokes, in a grant's transaction, the mandate in force that
// the new one replaces, and records which replaced it. Only an owner does,
// as only an owner revokes; one that has ended or is revoked is not.
func (s *Service) replaceIn(ctx context.Context, tx pgx.Tx, q *repo.Queries, old, replacement uuid.UUID, now time.Time) error {
	if err := db.RequireOwner(ctx, tx); err != nil {
		return err
	}
	if err := replaceable(ctx, q, old, now); err != nil {
		return err
	}
	changed, err := q.RevokeMandate(ctx, old)
	if err != nil {
		return err
	}
	if changed == 0 {
		return fault.New(fault.FailedPrecondition, errReplacedEnded)
	}
	_, err = events.Append(ctx, tx, events.Event{Type: "mandate.revoked", SubjectId: old, Payload: map[string]any{"replacedBy": replacement}})
	return err
}

// Revoke ends a mandate for good. Only an owner may; a mandate revoked
// already is a Conflict.
func (s *Service) Revoke(ctx context.Context, id uuid.UUID) error {
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := db.RequireOwner(ctx, tx); err != nil {
			return err
		}
		q := repo.New(tx)
		if _, err := q.GetMandate(ctx, id); errors.Is(err, pgx.ErrNoRows) {
			return fault.New(fault.NotFound, "mandate not found")
		} else if err != nil {
			return err
		}
		changed, err := q.RevokeMandate(ctx, id)
		if err != nil {
			return err
		}
		if changed == 0 {
			return fault.New(fault.Conflict, "the mandate is already revoked")
		}
		_, err = events.Append(ctx, tx, events.Event{Type: "mandate.revoked", SubjectId: id, Payload: map[string]any{}})
		return err
	})
	return fault.FromDb(err)
}

func (s *Service) Get(ctx context.Context, id uuid.UUID) (Mandate, error) {
	var result Mandate
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		row, err := repo.New(tx).GetMandate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return fault.New(fault.NotFound, "mandate not found")
		}
		result = toMandate(row)
		return err
	})
	return result, err
}

// List returns the mandates that hold now, or all of them.
func (s *Service) List(ctx context.Context, includeEnded bool) ([]Mandate, error) {
	var result []Mandate
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := repo.New(tx).ListMandates(ctx, includeEnded)
		for _, row := range rows {
			result = append(result, toMandate(row))
		}
		return err
	})
	return result, err
}

// Covers says whether the mandate admits the action.
func (m Mandate) Covers(action string) bool {
	return Covers(m.Actions, action)
}

// ConditionHolds says whether the mandate's condition, if it has one, is
// true for the action and payload. A condition that cannot be evaluated
// does not hold.
func (m Mandate) ConditionHolds(action string, payload json.RawMessage) bool {
	return m.Condition == "" || m.plan.Holds(action, payload)
}

// Subject is what a proposal offers a mandate (docs/design-facts.md): its
// action, risk and payload, the facts a checker attested for it (nil for
// none), and, for an action held to facts only, the payload fields a
// condition may still read.
type Subject struct {
	Action      string
	Risk        string
	Payload     json.RawMessage
	Facts       json.RawMessage
	FactsOnly   bool
	ClaimFields []string
}

// readsClaims says whether the mandate's condition reads a payload field
// the subject's action does not let a condition read.
func (m Mandate) readsClaims(subject Subject) bool {
	return subject.FactsOnly && m.Condition != "" && !m.plan.ReadsOnly(subject.ClaimFields)
}

// WithCondition returns the mandate with its condition compiled, as one
// read from the database has it: for working out what a mandate would do
// without storing it.
func (m Mandate) WithCondition(condition string) (Mandate, error) {
	plan, err := CompileCondition(condition)
	if err != nil {
		return m, err
	}
	m.Condition, m.plan = condition, plan
	return m, nil
}

// PassedOver says whether a proposal of an action held to facts only, with
// these claim fields, passes the mandate over: its condition reads a
// payload field the action does not let a condition read.
func (m Mandate) PassedOver(factsOnly bool, claimFields []string) bool {
	return m.readsClaims(Subject{FactsOnly: factsOnly, ClaimFields: claimFields})
}

// NeedsFacts says whether the mandate's condition can never hold without
// facts (Plan.NeedsFacts).
func (m Mandate) NeedsFacts() bool {
	return m.Condition != "" && m.plan.NeedsFacts()
}

// Allows says whether the mandate admits the risk.
func (m Mandate) Allows(risk string) bool {
	rank := RiskRank(risk)
	return rank >= 0 && rank <= RiskRank(m.MaxRisk)
}

// Covers mirrors mandate.covers in the database.
func Covers(patterns []string, action string) bool {
	for _, p := range patterns {
		if p == "*" || p == action {
			return true
		}
		if strings.HasSuffix(p, ".*") && strings.HasPrefix(action, p[:len(p)-1]) {
			return true
		}
	}
	return false
}

// ValidPatterns mirrors mandate.valid_action_patterns in the database.
func ValidPatterns(patterns []string) bool {
	for _, p := range patterns {
		if p == "*" || ValidKey(p) || (strings.HasSuffix(p, ".*") && ValidKey(p[:len(p)-2])) {
			continue
		}
		return false
	}
	return len(patterns) > 0
}

// ValidKey mirrors mandate.valid_action_key in the database.
func ValidKey(key string) bool {
	if key == "" || len(key) > 100 {
		return false
	}
	for _, part := range strings.Split(key, ".") {
		if part == "" || part[0] < 'a' || part[0] > 'z' {
			return false
		}
		for _, r := range part {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
				return false
			}
		}
	}
	return true
}

// Period is the budget period that holds the instant: the UTC calendar
// month. The database counts the spend with its own clock
// (mandate.spent_count); this is the same rule, for callers that reason
// about it in Go.
func Period(at time.Time) (start, end time.Time) {
	year, month, _ := at.UTC().Date()
	start = time.Date(year, month, 1, 0, 0, 0, 0, time.UTC)
	return start, start.AddDate(0, 1, 0)
}

// Resolution is what the mandates say about executing a proposal now: the
// mandate that allows it with its spend so far, or the reason none does.
type Resolution struct {
	Mandate *Mandate
	// Spent is how many executions the chosen mandate has allowed this period.
	Spent int64
	// Within is how many it has allowed within the window of each of its
	// AtMost, in their order.
	Within []int64
	// Reason is empty when a mandate allows it, else one of the Skip reasons.
	Reason string
	// GrantedSince says, when none allows it, that a mandate covering the
	// action was granted after the caller's transaction began: the answer
	// may be another in a transaction that begins now.
	GrantedSince bool
}

// Reasons a resolution says no.
const (
	SkipNoMandate   = "no_mandate"
	SkipRiskAbove   = "risk_above_mandate"
	SkipBudgetSpent = "budget_spent"
	// SkipLimitReached: the mandates that would allow it have room in the
	// month's budget, and each has allowed its number within the window of
	// one of its "at most".
	SkipLimitReached = "limit_reached"
	// SkipConditionUnmet: mandates cover the action at the risk, but the
	// condition of each is false or cannot be evaluated for the payload.
	SkipConditionUnmet = "condition_not_met"
	// SkipConditionReadsClaims: the action is held to facts only, and the
	// mandates that would allow it read a payload field outside its claim
	// fields: granted before the action was held to facts, they are passed
	// over.
	SkipConditionReadsClaims = "condition_reads_claims"
)

// Resolve finds, inside the caller's transaction, a live mandate for the
// agent that covers the action at the risk, whose condition holds for the
// payload, and that still has room in its budget. The live mandates that
// cover the action are locked, so two executions under one mandate count the
// budget one after the other. The most permissive mandate with
// room is chosen. The spend is what the database counts, so the basis
// recorded here is exactly what the execution trigger will check.
func (s *Service) Resolve(ctx context.Context, tx pgx.Tx, agentId uuid.UUID, action, risk string, payload json.RawMessage) (Resolution, error) {
	return s.ResolveFor(ctx, tx, agentId, Subject{Action: action, Risk: risk, Payload: payload})
}

// ResolveFor is Resolve over a subject: each condition is evaluated over
// the payload and the facts, and under facts only a mandate whose condition
// reads a claim outside the claim fields is passed over.
func (s *Service) ResolveFor(ctx context.Context, tx pgx.Tx, agentId uuid.UUID, subject Subject) (Resolution, error) {
	resolution, err := s.resolveOnce(ctx, tx, agentId, subject)
	if err != nil || resolution.Mandate != nil {
		return resolution, err
	}
	// No mandate allows it, as first read. A grant that replaces a mandate
	// can leave an execution under way with that answer in two ways.
	//
	// The read waited for the grant, which held the old mandate's row: it
	// then no longer finds the one revoked, and cannot see the replacement,
	// which committed after its statement began. A second read, a statement
	// of its own, sees it.
	if resolution, err = s.resolveOnce(ctx, tx, agentId, subject); err != nil || resolution.Mandate != nil {
		return resolution, err
	}
	// Or the grant began after this transaction did. Its mandate is then
	// not in force here at all: the database's now() is the transaction's
	// start, and a mandate holds from its grant's. The caller is told, and
	// runs the execution again in a transaction that begins after it.
	resolution.GrantedSince, err = repo.New(tx).GrantedSince(ctx, repo.GrantedSinceParams{AgentId: agentId, Action: subject.Action})
	return resolution, err
}

// resolveOnce reads and locks the mandates in force once, and resolves the
// subject among them.
func (s *Service) resolveOnce(ctx context.Context, tx pgx.Tx, agentId uuid.UUID, subject Subject) (Resolution, error) {
	action, risk := subject.Action, subject.Risk
	// Only the mandates that cover the action are read, and so locked: an
	// execution of another action, by this agent or another, never waits.
	rows, err := repo.New(tx).ListLiveForAgent(ctx, repo.ListLiveForAgentParams{AgentId: agentId, Action: action})
	if err != nil {
		return Resolution{}, err
	}
	var covering, atRisk, allowing []Mandate
	passedOver := false
	for _, row := range rows {
		m := toMandate(row)
		if !m.Covers(action) {
			continue
		}
		covering = append(covering, m)
		if !m.Allows(risk) {
			continue
		}
		atRisk = append(atRisk, m)
		if m.readsClaims(subject) {
			passedOver = true
			continue
		}
		if m.Condition == "" || m.plan.HoldsWith(action, subject.Payload, subject.Facts) {
			allowing = append(allowing, m)
		}
	}
	switch {
	case len(covering) == 0:
		return Resolution{Reason: SkipNoMandate}, nil
	case len(atRisk) == 0:
		return Resolution{Reason: SkipRiskAbove}, nil
	case len(allowing) == 0 && passedOver:
		return Resolution{Reason: SkipConditionReadsClaims}, nil
	case len(allowing) == 0:
		return Resolution{Reason: SkipConditionUnmet}, nil
	}
	// The first, in that order, with room in its month's budget and within
	// each of its windows. Counted after the rows' locks, as the budget is.
	reason := SkipBudgetSpent
	for _, m := range allowing {
		spent, err := repo.New(tx).SpentCount(ctx, m.Id)
		if err != nil {
			return Resolution{}, err
		}
		if spent >= m.BudgetCount {
			continue
		}
		within, room, err := spentWithin(ctx, repo.New(tx), m)
		if err != nil {
			return Resolution{}, err
		}
		if !room {
			// Room in the month, none in a window: the more exact reason.
			reason = SkipLimitReached
			continue
		}
		m := m
		return Resolution{Mandate: &m, Spent: spent, Within: within}, nil
	}
	return Resolution{Reason: reason}, nil
}

// spentWithin counts a mandate's executions within the window of each of
// its "at most", and says whether every one has room for one more.
func spentWithin(ctx context.Context, q *repo.Queries, m Mandate) ([]int64, bool, error) {
	within := make([]int64, 0, len(m.AtMost))
	room := true
	for _, a := range m.AtMost {
		spent, err := q.SpentWithin(ctx, repo.SpentWithinParams{MandateId: m.Id, WindowSeconds: a.WindowSeconds})
		if err != nil {
			return nil, false, err
		}
		within = append(within, spent)
		room = room && spent < a.Count
	}
	return within, room, nil
}

// Live lists the mandates that hold now for the agent, by the database's
// clock: its own and those for every agent of the tenant.
func (s *Service) Live(ctx context.Context, agentId uuid.UUID) ([]Mandate, error) {
	var out []Mandate
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := repo.New(tx).ListLiveForAgentToRead(ctx, agentId)
		for _, row := range rows {
			out = append(out, toMandate(row))
		}
		return err
	})
	// Newest first, as the list of mandates shows them.
	slices.SortStableFunc(out, func(a, b Mandate) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return out, err
}

// Unmet explains a proposal left for a person because no mandate's
// condition held: for each live mandate with a condition that covers the
// agent, the action and the risk, what in the payload stood in the way.
// It reads the mandates live now by the database's clock, as Resolve does,
// which may differ from when the proposal was tried.
func (s *Service) Unmet(ctx context.Context, agentId uuid.UUID, action, risk string, payload json.RawMessage) ([]string, error) {
	live, err := s.LiveForAgents(ctx, []uuid.UUID{agentId})
	if err != nil {
		return nil, err
	}
	return UnmetIn(live[agentId], action, risk, payload), nil
}

// LiveForAgents reads the live mandates of each agent, in one query, for
// working out Unmet for many proposals. A mandate for every agent counts
// for each; each list keeps the order ListLiveForAgentToRead gives.
func (s *Service) LiveForAgents(ctx context.Context, agentIds []uuid.UUID) (map[uuid.UUID][]Mandate, error) {
	out := map[uuid.UUID][]Mandate{}
	if len(agentIds) == 0 {
		return out, nil
	}
	for _, agentId := range agentIds {
		out[agentId] = []Mandate{}
	}
	var rows []repo.MandateMandate
	if err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		rows, err = repo.New(tx).ListLiveForAgentsToRead(ctx, agentIds)
		return err
	}); err != nil {
		return nil, err
	}
	for _, row := range rows {
		m := toMandate(row)
		if row.AgentId == nil {
			for agentId := range out {
				out[agentId] = append(out[agentId], m)
			}
			continue
		}
		if _, wanted := out[*row.AgentId]; wanted {
			out[*row.AgentId] = append(out[*row.AgentId], m)
		}
	}
	return out, nil
}

// Explained says whether a skip reason is one Unmet explains: a condition
// that did not hold, or one passed over for reading claims.
func Explained(reason string) bool {
	return reason == SkipConditionUnmet || reason == SkipConditionReadsClaims
}

// UnmetIn is Unmet over mandates already read.
func UnmetIn(live []Mandate, action, risk string, payload json.RawMessage) []string {
	return UnmetFor(live, Subject{Action: action, Risk: risk, Payload: payload}, true)
}

// UnmetFor is Unmet over a subject, its facts included. With showFacts
// false, as for an agent, a term over facts never shows the value the
// system holds.
func UnmetFor(live []Mandate, subject Subject, showFacts bool) []string {
	var out []string
	for _, m := range live {
		if m.Condition == "" || !m.Covers(subject.Action) || !m.Allows(subject.Risk) {
			continue
		}
		if m.readsClaims(subject) {
			out = append(out, "mandate "+m.Id.String()[:8]+": reads a payload field the action no longer lets a condition read: it is held to facts only")
			continue
		}
		for _, line := range m.plan.UnmetWith(subject.Action, subject.Payload, subject.Facts, showFacts) {
			out = append(out, "mandate "+m.Id.String()[:8]+": "+line)
		}
	}
	return out
}

// SpentFor is Spent for many mandates in one query.
func (s *Service) SpentFor(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]int64, error) {
	result := map[uuid.UUID]int64{}
	if len(ids) == 0 {
		return result, nil
	}
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := repo.New(tx).SpentCountFor(ctx, ids)
		for _, row := range rows {
			result[row.Id] = row.Spent
		}
		return err
	})
	return result, err
}

// Spent is how many executions a mandate has allowed in the current period.
func (s *Service) Spent(ctx context.Context, mandateId uuid.UUID) (int64, error) {
	var spent int64
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		spent, err = repo.New(tx).SpentCount(ctx, mandateId)
		return err
	})
	return spent, err
}

// WithinFor is, for each of the mandates that has an "at most", how many
// executions it has allowed within each of their windows now, in the
// mandate's order: what SpentFor is for the month.
func (s *Service) WithinFor(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID][]int64, error) {
	within := map[uuid.UUID][]int64{}
	if len(ids) == 0 {
		return within, nil
	}
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := repo.New(tx).SpentWithinFor(ctx, ids)
		if err != nil {
			return err
		}
		for _, row := range rows {
			within[row.Id] = append(within[row.Id], row.Spent)
		}
		return nil
	})
	return within, fault.FromDb(err)
}

func toMandate(row repo.MandateMandate) Mandate {
	m := Mandate{
		Id: row.Id, AgentId: row.AgentId, Actions: slices.Clone(row.Actions), MaxRisk: row.MaxRisk, BudgetCount: row.BudgetCount,
		PolicyRef: row.PolicyRef, GrantedBy: row.GrantedBy, ValidFrom: row.ValidFrom, ValidUntil: row.ValidUntil,
		RevokedAt: row.RevokedAt, RevokedBy: row.RevokedBy, CreatedAt: row.CreatedAt,
	}
	if row.Department != nil {
		m.Department = *row.Department
	}
	// The database holds the shape. One that does not read is said, and
	// the mandate is left with a bound nothing passes: it must not allow
	// more for being unreadable.
	if err := json.Unmarshal(row.AtMost, &m.AtMost); err != nil {
		slog.Error("a mandate's at most does not read", "mandate", row.Id, "error", err)
		m.AtMost = []AtMost{{Count: 0, WindowSeconds: int64(MaxWindow / time.Second)}}
	}
	// Examples never widen what a mandate allows: one that does not read
	// is said, and left without them.
	if err := json.Unmarshal(row.Examples, &m.Examples); err != nil {
		slog.Error("a mandate's examples do not read", "mandate", row.Id, "error", err)
		m.Examples = nil
	}
	if row.Condition != nil {
		m.Condition = *row.Condition
		// A plan that does not read is left as the zero Plan, which never
		// holds. Decoding into the mandate's own plan could leave part of it.
		var plan Plan
		if err := json.Unmarshal(row.ConditionPlan, &plan); err != nil {
			slog.Error("a mandate's condition plan does not read", "mandate", row.Id, "error", err)
		} else {
			m.plan = plan
		}
	}
	return m
}
