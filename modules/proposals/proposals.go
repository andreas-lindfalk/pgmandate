// Package proposals is the queue: the one way an agent changes anything.
// An agent proposes an action with a payload; a person approves, edits or
// rejects it; or the system executes it under a mandate. The database
// enforces the rules here a second time, so a bug in the service cannot
// record or allow what they refuse; docs/threat-model.md lists what only
// the service holds.
package proposals

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/andreas-lindfalk/pgmandate/modules/facts"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals/internal/repo"
	"github.com/andreas-lindfalk/pgmandate/pkg/actor"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
	"github.com/andreas-lindfalk/pgmandate/pkg/injection"
	"github.com/andreas-lindfalk/pgmandate/pkg/jsonkeys"
)

const (
	StatusPending  = "pending"
	StatusApproved = "approved"
	StatusRejected = "rejected"
	// StatusExecuted marks a proposal the system carried out under a
	// mandate, without a person.
	StatusExecuted = "executed"
	// StatusWithdrawn marks a proposal its agent took back before anyone
	// decided it.
	StatusWithdrawn = "withdrawn"
	// StatusExpired marks a proposal nobody decided before its deadline.
	// Nothing was done.
	StatusExpired = "expired"
	// StatusWouldAllow marks a dry run a mandate would have allowed. The
	// basis is recorded; nothing was done, and nothing counts against the
	// budget.
	StatusWouldAllow = "would_allow"
	// StatusDismissed marks a dry run a person set aside. A dry run is never
	// approved or rejected.
	StatusDismissed = "dismissed"

	// FlagSteeringText marks a proposal whose title, payload or account
	// holds text that tries to steer a model. Such a proposal is high risk and is never
	// executed without a person.
	FlagSteeringText = "steering_text"

	maxTitle     = 200
	maxNote      = 1000
	maxRationale = 8000
	maxEvidence  = 20
	MaxListLimit = 500

	// rapidApprovalLimit approvals within a minute by one person is written
	// to the chain: an auditor's red flag is rubber-stamping.
	rapidApprovalLimit = 10
)

// Action is what a proposal can do, as the owner defined it or the host
// registered it. The host owns the meaning; pgmandate owns the gate.
type Action struct {
	Key         string
	Description string
	// Risk is the default risk of the action: low, medium or high.
	Risk string
	// WaitLimit is how long a proposal for it waits for a decision before
	// it expires. Zero for an action that exists only as code, whose
	// proposals wait the default.
	WaitLimit time.Duration
	// MayExecute says whether the action may ever be carried out under a
	// mandate. False means a person always decides, whatever the mandates.
	MayExecute bool
	// Schema is the JSON schema of the payload, shown to agents.
	Schema json.RawMessage
	// Validate checks a payload and returns the payload to store. Set by
	// the kernel from Schema.
	Validate func(payload json.RawMessage) (json.RawMessage, error)
	// Assess may raise or lower the risk from the payload, such as a refund
	// above an amount. It can never lower a flagged proposal below high.
	Assess func(payload json.RawMessage) string
	// Apply carries a builtin action out, inside the transaction that
	// approves or executes the proposal. Write host rows that name the
	// proposal and guard them with mandate.may_write_for; queue a job for
	// anything that leaves the database.
	Apply func(ctx context.Context, tx pgx.Tx, proposal Proposal) error
	// Webhook is the connector of an action defined as data: the decision
	// is delivered to it by a job after it is committed.
	Webhook *Webhook
	// Department is an optional label from the action's definition.
	Department string
	// NotConnected marks an action defined before it is connected: only a
	// dry run proposes it, its dry runs are judged as any other, and
	// nothing of it is approved or carried out.
	NotConnected bool
	// Facts is what the action declares about facts a checker attests, or
	// nil when it declares none.
	Facts *FactsSpec
	// KeyField is the payload field that says whom or what a proposal is
	// for, and PerKey the action's cap: how many may be carried out for one
	// key within a window before the next waits for a person
	// (docs/design-limits-per-key.md). No cap without a key field.
	KeyField string
	PerKey   *mandates.AtMost
}

// Webhook is where a decided proposal is delivered.
type Webhook struct {
	Url string
	// Audience is who its deliveries are for; the receiver is configured
	// with it.
	Audience string
}

// Applicable says whether a decision on the action can be carried out
// here: by builtin code or by a delivery.
func (e Action) Applicable() bool {
	return e.Apply != nil || e.Webhook != nil
}

// Proposable says whether an agent may propose the action: one that can be
// carried out, or one not connected yet, which only a dry run proposes.
func (e Action) Proposable() bool {
	return e.Applicable() || e.NotConnected
}

// Actions finds actions for the tenant in scope. LookupIn runs inside the
// caller's transaction: a lookup that opened a second connection while a
// transaction holds one would exhaust the pool under load.
type Actions interface {
	Lookup(ctx context.Context, key string) (Action, bool, error)
	LookupIn(ctx context.Context, tx pgx.Tx, key string) (Action, bool, error)
}

// Deliver records a delivery of a decided proposal to its webhook, in the
// deciding transaction. The kernel provides it.
type Deliver func(ctx context.Context, tx pgx.Tx, proposal Proposal, action Action) error

type Proposal struct {
	// AgentOnlyProposes is set by Propose on a proposal it made: whether
	// its agent was set to only propose, read under the agent's lock, so a
	// dry run's answer says what holds for it. False everywhere else.
	AgentOnlyProposes bool

	// Rationale, Evidence and Provenance are the agent's account, as given.
	// A proposal made before rationales existed has none.
	Rationale  string
	Evidence   []Evidence
	Provenance Provenance

	Id      uuid.UUID
	AgentId uuid.UUID
	// DryRun says it was made while its agent was in dry run: it is never
	// carried out. The database sets it, and it never changes.
	DryRun bool
	// Kind is KindAction, or KindNoAction for a dry run's record that its
	// agent looked at a case and proposed nothing; NoActionReason is then
	// why, and Action the action it considered, or NoneFits.
	Kind           string
	NoActionReason string
	RunId          string
	// CaseRef is the agent's name for the case the proposal answers, the
	// same in every attempt at it; empty for none
	// (docs/design-try-second-round.md). Nothing that decides reads it.
	CaseRef string
	Action  string
	Risk    string
	Title   string
	Payload json.RawMessage
	// ProposedPayload is the payload as the agent proposed it, before any
	// edit.
	ProposedPayload json.RawMessage
	Flags           []string
	IdempotencyKey  string
	Status          string
	Edited          bool
	DecidedBy       *uuid.UUID
	DecidedAt       *string
	DecisionNote    string
	CreatedAt       string
	// created is CreatedAt to the microsecond, for where a page ends.
	created time.Time
	// ExpiresAt is when it stops waiting for a decision, and DeliverWithin
	// how long after a decision its delivery may be carried out. Both were
	// fixed when it was made.
	ExpiresAt     time.Time
	DeliverWithin time.Duration
	// PastDeadline is set on a proposal still pending whose deadline has
	// passed by the database's clock when it was read: nobody can decide
	// it any more, though the sweep has not yet expired it.
	PastDeadline bool
	// ExecutionBasis is set when the status is executed.
	ExecutionBasis *ExecutionBasis
	// AsOf is the time a dry run's proposal asks the facts as of, as the
	// agent stated it, or nil for now.
	AsOf *time.Time
	// KeyField is its action's key field when it was made, and KeyValue the
	// key its payload holds there, as JSON: a string, or a whole number.
	// Both are the database's to set; empty and nil when it has no key.
	KeyField string
	KeyValue json.RawMessage
}

// ExecutionBasis is what allowed a proposal to be executed without a
// person: the mandate, the policy it rests on, its risk limit, its
// condition and its budgets at the time. The database checks all of it
// against the mandate when the status changes.
type ExecutionBasis struct {
	MandateId uuid.UUID `json:"mandateId"`
	PolicyRef string    `json:"policyRef"`
	MaxRisk   string    `json:"maxRisk"`
	// Budgets are the mandate's budgets: the month's count first, then one
	// for each of its "at most", in the mandate's order.
	Budgets []Budget `json:"budgets"`
	// Condition is the mandate's condition, which held for the payload.
	Condition string `json:"condition,omitempty"`
	// Facts are the facts it rested on, for an action that declares them.
	Facts *FactsBasis `json:"facts,omitempty"`
	// PerKey is the action's cap per key as it was counted, for an action
	// that has one.
	PerKey *PerKeyBasis `json:"perKey,omitempty"`
}

// PerKeyBasis is an action's cap per key as an execution saw it: the key's
// field, the cap and its window, and how many had been carried out for the
// proposal's key within the window before this one. It names the field,
// never the key: that is in the payload.
type PerKeyBasis struct {
	Field         string `json:"field"`
	Limit         int64  `json:"limit"`
	WindowSeconds int64  `json:"windowSeconds"`
	Spent         int64  `json:"spent"`
}

// The kinds of budget: BudgetCount counts executions in the calendar month,
// BudgetWindow within a rolling window.
const (
	BudgetCount  = "count"
	BudgetWindow = "window"
)

// Budget is one of a mandate's budgets as an execution saw it: its kind,
// its limit, per calendar month or within its window, and what was spent
// before this execution.
type Budget struct {
	Kind  string `json:"kind"`
	Limit int64  `json:"limit"`
	Spent int64  `json:"spent"`
	// WindowSeconds is the window of a BudgetWindow.
	WindowSeconds int64 `json:"windowSeconds,omitempty"`
}

type Input struct {
	Action  string
	Title   string
	Payload json.RawMessage
	// IdempotencyKey names this one request and is required. The same key
	// from the same agent is the same proposal: a repeat returns the first
	// one, whatever has happened to it since, and the same key with another
	// action or payload is refused.
	IdempotencyKey string
	// Rationale is the agent's account of why it proposes this: what it
	// found and how it concluded. Required. It is not part of the request a
	// key names: a repeat with other words is still the same request.
	Rationale string
	// Evidence is what the agent looked at, at most 20 items.
	Evidence []Evidence
	// Provenance says who wrote the proposal.
	Provenance Provenance
	// AsOf asks the facts as of a past time, for a dry run that replays a
	// case: refused on a live proposal and after now. It is part of what
	// the idempotency key names.
	AsOf *time.Time
	// CaseRef names the case the proposal answers, such as a ticket's id,
	// the same in every attempt at it; empty for none. It has a run id's
	// form, and is part of what the idempotency key names.
	CaseRef string
}

// Evidence is one thing the agent looked at: where, an id a person can
// follow, and what it showed. It is the agent's claim, for a person to
// check, never a fact the service has checked.
type Evidence struct {
	Source  string `json:"source"`
	Ref     string `json:"ref,omitempty"`
	Summary string `json:"summary"`
}

// Provenance says who wrote a proposal: the MCP client as it introduced
// itself, and the model and the agent's version as the agent states them.
// They are labels the agent chooses, kept as written in the log.
type Provenance struct {
	Client        string `json:"client,omitempty"`
	ClientVersion string `json:"clientVersion,omitempty"`
	Model         string `json:"model,omitempty"`
	AgentVersion  string `json:"agentVersion,omitempty"`
}

// ProvenancePattern is what a provenance label may be: a name or a
// version, never prose, so no spaces. The log keeps labels as written, and
// the database holds them to the same.
var ProvenancePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+()-]{0,99}$`)

// label is one provenance label: its name in the log, its name as an
// agent sends it over MCP, and its value.
type label struct{ logged, sent, value string }

func (p Provenance) labels() []label {
	return []label{
		{"client", "client", p.Client}, {"clientVersion", "client_version", p.ClientVersion},
		{"model", "model", p.Model}, {"agentVersion", "agent_version", p.AgentVersion},
	}
}

// checkAccount validates the agent's account of a proposal and returns it
// trimmed.
func checkAccount(input Input) (string, []Evidence, error) {
	rationale := strings.TrimSpace(input.Rationale)
	if rationale == "" || utf8.RuneCountInString(rationale) > maxRationale {
		return "", nil, fault.New(fault.InvalidArgument, fmt.Sprintf(
			"a rationale is required: up to %d characters on why you propose this, what you found and how you concluded, for the person who decides", maxRationale))
	}
	if len(input.Evidence) > maxEvidence {
		return "", nil, fault.New(fault.InvalidArgument, fmt.Sprintf("at most %d evidence items", maxEvidence))
	}
	evidence := make([]Evidence, 0, len(input.Evidence))
	for i, e := range input.Evidence {
		e = Evidence{Source: strings.TrimSpace(e.Source), Ref: strings.TrimSpace(e.Ref), Summary: strings.TrimSpace(e.Summary)}
		switch n := utf8.RuneCountInString; {
		case e.Source == "" || n(e.Source) > 100:
			return "", nil, fault.New(fault.InvalidArgument, fmt.Sprintf("evidence %d: source is 1 to 100 characters, where you looked", i+1))
		case e.Summary == "" || n(e.Summary) > 1000:
			return "", nil, fault.New(fault.InvalidArgument, fmt.Sprintf("evidence %d: summary is 1 to 1000 characters, what it showed", i+1))
		case n(e.Ref) > 500:
			return "", nil, fault.New(fault.InvalidArgument, fmt.Sprintf("evidence %d: ref is at most 500 characters", i+1))
		}
		evidence = append(evidence, e)
	}
	for _, l := range input.Provenance.labels() {
		if l.value != "" && !ProvenancePattern.MatchString(l.value) {
			return "", nil, fault.New(fault.InvalidArgument, l.sent+" is a name or a version of up to 100 characters: letters, digits and . _ : / @ + ( ) -, no spaces")
		}
	}
	return rationale, evidence, nil
}

type Decision struct {
	Title   string
	Payload json.RawMessage
	// Confirm must be true to approve a high risk proposal.
	Confirm bool
	Note    string
	// Reason is why a person rejected, or approved with an edit, from
	// Reasons; empty for none. An approval that changes nothing takes none.
	Reason string
}

type Filter struct {
	Status  string
	AgentId *uuid.UUID
	// Action keeps the proposals of one action.
	Action string
	// RunId keeps the proposals the agent made under one run id.
	RunId string
	// CaseRef keeps the proposals made for one case.
	CaseRef string
	// OldestFirst orders a queue as it is worked.
	OldestFirst bool
	// DryRun keeps only dry runs (true) or only live proposals (false);
	// nil keeps both.
	DryRun *bool
	// NoActions lists records of no action instead of proposals.
	NoActions bool
	// MandateId keeps what one mandate allowed.
	MandateId *uuid.UUID
	// Since keeps the proposals made from this time.
	Since *time.Time
	// Search keeps the proposals whose title or payload holds the text, in
	// any case. It reads every proposal in its window that it may match,
	// so it is held to one: Since, or the last SearchWindow.
	Search string
	// Delivery keeps the proposals whose delivery is follow_up (a person
	// must settle it or send it again), not_sent (past sending again),
	// refused or unknown.
	Delivery string
	// DecidedBy keeps what one person decided.
	DecidedBy *uuid.UUID
	// Check keeps the live proposals already decided whose newest check of
	// facts was refused, or failed in another way (refused or failed), as
	// the overview counts them.
	Check string
	// After is the last proposal of the page before, for the next page.
	After *Cursor
	Limit int
}

// Deliveries are the values Filter.Delivery takes; empty is any.
var Deliveries = []string{"follow_up", "not_sent", "refused", "unknown"}

func checkDelivery(delivery string) error {
	if delivery == "" || slices.Contains(Deliveries, delivery) {
		return nil
	}
	return fault.New(fault.InvalidArgument, "a delivery filter is one of "+strings.Join(Deliveries, ", ")+", or empty for any")
}

func checkCheck(check string) error {
	if check == "" || check == "refused" || check == "failed" {
		return nil
	}
	return fault.New(fault.InvalidArgument, "a check filter is refused or failed, or empty for any")
}

// SearchWindow is how far back a search reads when no Since is given.
const SearchWindow = 30 * 24 * time.Hour

// Cursor is where a page of proposals ended: the next page starts after
// it, in the order asked for, whatever arrived meanwhile.
type Cursor struct {
	CreatedAt time.Time
	Id        uuid.UUID
}

// CursorOf is where a page that ends with the proposal ends.
func CursorOf(p Proposal) Cursor {
	return Cursor{CreatedAt: p.created, Id: p.Id}
}

// likePattern is a search text as an ILIKE pattern that matches it
// anywhere, with the pattern's own characters taken as they are.
func likePattern(text string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(text) + "%"
}

// queryFilters are the filters List and CountBy share.
type queryFilters struct {
	status, runId, caseRef, action, kind, mandateId, search, delivery, check *string
	since                                                                    *time.Time
}

func (f Filter) query(now time.Time) queryFilters {
	var q queryFilters
	if f.Status != "" {
		q.status = &f.Status
	}
	if f.RunId != "" {
		q.runId = &f.RunId
	}
	if f.CaseRef != "" {
		q.caseRef = &f.CaseRef
	}
	if f.Action != "" {
		q.action = &f.Action
	}
	if f.NoActions {
		q.kind = new(KindNoAction)
	}
	if f.MandateId != nil {
		q.mandateId = new(f.MandateId.String())
	}
	if f.Delivery != "" {
		q.delivery = &f.Delivery
	}
	if f.Check != "" {
		q.check = &f.Check
	}
	q.since = f.Since
	if text := strings.TrimSpace(f.Search); text != "" {
		q.search = new(likePattern(text))
		if q.since == nil {
			q.since = new(now.Add(-SearchWindow))
		}
	}
	return q
}

// AfterStore runs in the transaction that stores a proposal that may be
// executed under a mandate. The kernel uses it to queue the execution, so
// the job exists if and only if the proposal does.
type AfterStore func(ctx context.Context, tx pgx.Tx, proposalId uuid.UUID) error

// BasisFor decides, inside the execution transaction, whether a mandate
// allows the proposal now, offered as the subject (its payload and the
// facts the gate judged): the basis to record, or the reason it does not.
type BasisFor func(ctx context.Context, tx pgx.Tx, proposal Proposal, subject mandates.Subject) (ExecutionBasis, string, error)

type Service struct {
	pool       *pgxpool.Pool
	actions    Actions
	facts      Facts
	checkFacts CheckFacts
	afterStore AfterStore
	deliver    Deliver
	onWaiting  AfterStore
	// tries holds a place for each try running on this server, so tries
	// never take more than a few of the pool's connections; trying names
	// the tenants with one running, so one tenant takes one place at most.
	tries   chan struct{}
	triesMu sync.Mutex
	trying  map[uuid.UUID]bool
}

func NewService(pool *pgxpool.Pool, actions Actions) *Service {
	return &Service{pool: pool, actions: actions, tries: make(chan struct{}, tryPlaces(pool)), trying: map[uuid.UUID]bool{}}
}

// SetOnWaiting is called, inside the transaction, whenever a proposal is
// left for a person: when it is stored and no mandate can allow it, and
// when an execution is skipped. The kernel connects the notifications.
func (s *Service) SetOnWaiting(hook AfterStore) {
	s.onWaiting = hook
}

func (s *Service) waiting(ctx context.Context, tx pgx.Tx, id uuid.UUID, dryRun bool) error {
	// A dry run waits for nobody: no chat is told about it.
	if s.onWaiting == nil || dryRun {
		return nil
	}
	return s.onWaiting(ctx, tx, id)
}

// tagged marks an event's fields as about a dry run, so the chain says so
// of every event of one.
func tagged(fields map[string]any, dryRun bool) map[string]any {
	if dryRun {
		fields["dryRun"] = true
	}
	return fields
}

// SetAfterStore connects the execution queue. Nil means nothing is ever
// executed and every proposal waits for a person.
func (s *Service) SetAfterStore(hook AfterStore) {
	s.afterStore = hook
}

// SetDeliver connects the deliveries. Nil means webhook actions cannot be
// decided here.
func (s *Service) SetDeliver(deliver Deliver) {
	s.deliver = deliver
}

// apply carries a decision out: builtin code inside the transaction, or a
// delivery recorded in it.
func (s *Service) apply(ctx context.Context, tx pgx.Tx, action Action, proposal Proposal) error {
	switch {
	case action.Apply != nil:
		return action.Apply(ctx, tx, proposal)
	case action.Webhook != nil && s.deliver != nil:
		return s.deliver(ctx, tx, proposal, action)
	}
	return fault.New(fault.InvalidArgument, "the action "+action.Key+" has no connector here")
}

// Propose stores a proposal as the agent in scope. The payload is held to
// the action's schema, and text that tries to steer a model flags the
// proposal and makes it high risk. Returns the proposal and whether it was
// new; a repeated idempotency key returns the first proposal.
func (s *Service) Propose(ctx context.Context, input Input) (Proposal, bool, error) {
	a, ok := actor.From(ctx)
	if !ok || a.Kind != actor.Agent {
		return Proposal{}, false, fault.New(fault.PermissionDenied, "only an agent proposes")
	}
	tenantId, ok := actor.TenantFrom(ctx)
	if !ok {
		return Proposal{}, false, fault.New(fault.InvalidArgument, "no tenant in scope")
	}
	if !mandates.ValidKey(input.Action) {
		return Proposal{}, false, fault.New(fault.InvalidArgument, "invalid action key")
	}
	switch {
	case strings.TrimSpace(input.IdempotencyKey) == "":
		return Proposal{}, false, fault.New(fault.InvalidArgument, "an idempotency key is required: it names this one request, so that sending it again returns the first proposal")
	case !keyPattern.MatchString(input.IdempotencyKey):
		return Proposal{}, false, fault.New(fault.InvalidArgument, "the idempotency key is 1 to 200 printable ASCII characters without spaces, such as run-9:step-3")
	}
	if err := checkCaseRef(input.CaseRef); err != nil {
		return Proposal{}, false, err
	}
	if err := checkNumbers(input.Payload); err != nil {
		return Proposal{}, false, err
	}
	hash, err := requestHash(input.Action, input.Payload, input.AsOf)
	if err != nil {
		return Proposal{}, false, fault.New(fault.InvalidArgument, "the payload must be a JSON object")
	}
	request := request{hash: hash, caseRef: input.CaseRef}
	// A repeat is answered before anything is checked against the action
	// as it is today: the action may have been removed or its schema
	// changed since, and the agent still has to learn that its request was
	// already taken, and what became of it.
	if first, found, err := s.repeated(ctx, a.Id, input.IdempotencyKey, request); err != nil || found {
		return first, false, err
	}
	action, ok, err := s.actions.Lookup(ctx, input.Action)
	if err != nil {
		return Proposal{}, false, err
	}
	if !ok {
		return Proposal{}, false, fault.New(fault.InvalidArgument, "unknown action: "+input.Action+"; call list_actions for the actions you may propose")
	}
	if !action.Proposable() {
		return Proposal{}, false, fault.New(fault.InvalidArgument, "the action "+action.Key+" has no connector here")
	}
	title := strings.TrimSpace(input.Title)
	if title == "" || utf8.RuneCountInString(title) > maxTitle {
		return Proposal{}, false, fault.New(fault.InvalidArgument, fmt.Sprintf("the title must be 1 to %d characters", maxTitle))
	}
	rationale, evidence, err := checkAccount(input)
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
	payload, object, err := checkPayload(action, input.Payload)
	if err != nil {
		return Proposal{}, false, err
	}
	flags := []string{}
	risk := action.Risk
	if action.Assess != nil {
		risk = action.Assess(payload)
	}
	if mandates.RiskRank(risk) < 0 {
		return Proposal{}, false, fmt.Errorf("action %s assessed an unknown risk %q", action.Key, risk)
	}
	// An agent may have been steered by what it read. The same text that
	// would steer a model is flagged here, and the flag makes the proposal
	// high risk: a person looks closer, and no mandate covers it.
	texts := append(stringsOf(object), title, rationale)
	for _, e := range evidence {
		texts = append(texts, e.Source, e.Ref, e.Summary)
	}
	for _, l := range input.Provenance.labels() {
		texts = append(texts, l.value)
	}
	if signals := injection.Signals(texts...); len(signals) > 0 {
		flags = append(flags, FlagSteeringText)
		risk = mandates.RiskHigh
	}

	var result Proposal
	created := false
	err = db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := repo.New(tx)
		// Locked so that a revocation, or a change of mode, waits for this
		// proposal to be stored, or this one for it. The insert's trigger
		// reads the agent after the lock and refuses a revoked one.
		if _, err := q.LockAgent(ctx, a.Id); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		settings, err := q.AgentSettings(ctx, a.Id)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if action.NotConnected && !settings.DryRun {
			// Nothing is stored: the request, not the key, has to change.
			return fault.New(fault.InvalidArgument, "the action "+action.Key+" is not connected yet: only an agent in dry run may propose it")
		}
		if input.AsOf != nil {
			// The database refuses both too; here they are said plainly.
			if !settings.DryRun {
				return fault.New(fault.InvalidArgument, "as_of is for a dry run that replays a past case: a live proposal is checked as of now")
			}
			now, err := dbNow(ctx, tx)
			if err != nil {
				return err
			}
			if input.AsOf.After(now) {
				return fault.New(fault.InvalidArgument, "as_of is a time in the past, the case's cutoff: it is after now")
			}
		}
		id, err := q.InsertProposal(ctx, repo.InsertProposalParams{
			Id: uuid.New(), TenantId: tenantId, AgentId: a.Id, Action: action.Key, Risk: risk, Title: title,
			Payload: payload, Flags: flags, IdempotencyKey: input.IdempotencyKey, RequestHash: request.hash,
			Rationale: rationale, Evidence: evidenceJson, Provenance: provenanceJson, Kind: KindAction, AsOf: input.AsOf,
			CaseRef: optional(input.CaseRef),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			// Another copy of the request got there first, between the
			// check above and this insert.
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
		result.AgentOnlyProposes = settings.OnlyProposes
		// The chain is permanent: the agent's title, payload and account stay
		// on the proposal row, never in the chain. The chain holds their
		// digests, so a change in the table later shows, and the provenance
		// labels and the version of the action's schema as they were.
		payloadDigest, err := events.Digest(result.Payload)
		if err != nil {
			return err
		}
		rationaleDigest, err := events.Digest(rationale)
		if err != nil {
			return err
		}
		evidenceDigest, err := events.Digest(evidence)
		if err != nil {
			return err
		}
		fields := map[string]any{
			"action": action.Key, "risk": risk, "flags": flags, "titleChars": utf8.RuneCountInString(title),
			"payloadSha256": payloadDigest, "requestSha256": hex.EncodeToString(request.hash),
			"rationaleSha256": rationaleDigest, "evidenceSha256": evidenceDigest, "evidenceItems": len(evidence),
		}
		provenance := map[string]any{}
		for _, l := range input.Provenance.labels() {
			if l.value != "" {
				provenance[l.logged] = l.value
			}
		}
		fields["provenance"] = provenance
		if result.AsOf != nil {
			fields["asOf"] = result.AsOf.UTC().Format(time.RFC3339Nano)
		}
		if err := logCaseRef(fields, result.CaseRef); err != nil {
			return err
		}
		tagged(fields, result.DryRun)
		if len(action.Schema) > 0 {
			if fields["actionSchemaSha256"], err = events.Digest(action.Schema); err != nil {
				return err
			}
		}
		if _, err := events.Append(ctx, tx, events.Event{Type: "proposal.created", SubjectId: id, Payload: fields}); err != nil {
			return err
		}
		// An action that declares facts is checked first, whatever its
		// mandates read and whether or not one could ever allow it: the
		// check queues the execution once it ends.
		if action.Facts != nil && s.checkFacts != nil {
			if err := s.checkFacts(ctx, tx, result, action); err != nil {
				return err
			}
			if Candidate(action, result) {
				return nil
			}
			return s.waiting(ctx, tx, id, result.DryRun)
		}
		if s.afterStore != nil && Candidate(action, result) {
			return s.afterStore(ctx, tx, id)
		}
		if err := s.waiting(ctx, tx, id, result.DryRun); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return Proposal{}, false, fault.FromDb(err)
	}
	return result, created, nil
}

// Candidate says whether a proposal, as stored, can be executed under a
// mandate at all: the action allows it, the risk is below high and nothing
// was flagged. The mandates decide the rest at execution time.
func Candidate(action Action, proposal Proposal) bool {
	return WhyNotCandidate(action, proposal) == ""
}

// WhyNotCandidate is the reason a proposal can never be executed, as the
// skip reasons name it, or empty when it is a candidate.
func WhyNotCandidate(action Action, proposal Proposal) string {
	switch {
	case proposal.Kind == KindNoAction:
		// Nothing to carry out. It waits only for a person's verdict.
		return SkipNotExecutable
	case action.NotConnected && !proposal.DryRun:
		// Only a waiting proposal made before the action was disconnected:
		// a person can only reject it, whatever else holds.
		return SkipNotConnected
	case !action.MayExecute:
		return SkipNotExecutable
	case !action.Applicable() && !action.NotConnected:
		return SkipNotExecutable
	case len(proposal.Flags) > 0:
		return SkipFlagged
	case proposal.Risk == mandates.RiskHigh:
		return mandates.SkipRiskAbove
	}
	return ""
}

// WaitReason is why a pending proposal with no recorded skip reason waits
// for a person: SkipActionRemoved when its action is no longer registered
// (found is false), otherwise what rules it out as a candidate, if anything.
func WaitReason(action Action, found bool, proposal Proposal) string {
	if !found {
		return SkipActionRemoved
	}
	return WhyNotCandidate(action, proposal)
}

func checkPayload(action Action, payload json.RawMessage) (json.RawMessage, map[string]any, error) {
	if key, ambiguous := ambiguousKey(payload); ambiguous {
		return nil, nil, fault.New(fault.InvalidArgument, fmt.Sprintf(
			"the payload has a key a receiver could read as another (%q): use each key once, in one spelling, with plain letters", key))
	}
	var object map[string]any
	if err := json.Unmarshal(payload, &object); err != nil || object == nil {
		return nil, nil, fault.New(fault.InvalidArgument, "the payload must be a JSON object")
	}
	if action.Validate != nil {
		cleaned, err := action.Validate(payload)
		if err != nil {
			return nil, nil, fault.New(fault.InvalidArgument, "the payload does not match the action's schema: "+err.Error())
		}
		payload = cleaned
		if err := json.Unmarshal(payload, &object); err != nil || object == nil {
			return nil, nil, fault.New(fault.InvalidArgument, "the payload must be a JSON object")
		}
	}
	return payload, object, nil
}

func (s *Service) Get(ctx context.Context, id uuid.UUID) (Proposal, error) {
	var proposal Proposal
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		row, err := repo.New(tx).GetProposal(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return fault.New(fault.NotFound, "proposal not found")
		}
		if err != nil {
			return err
		}
		now, err := dbNow(ctx, tx)
		proposal = toProposal(row)
		proposal.markPastDeadline(now)
		return err
	})
	return proposal, err
}

// GetIn reads a proposal inside the caller's transaction; false when there
// is none.
func (s *Service) GetIn(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Proposal, bool, error) {
	row, err := repo.New(tx).GetProposal(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Proposal{}, false, nil
	}
	if err != nil {
		return Proposal{}, false, err
	}
	return toProposal(row), true, nil
}

// ShownStatus is the status to show: expired for a proposal past its
// deadline that the sweep has not yet reached, since nobody can decide it.
func (p Proposal) ShownStatus() string {
	if p.PastDeadline {
		return StatusExpired
	}
	return p.Status
}

// ShownRisk is the risk to show. A record of no action that names none has
// no action to assess, and the low risk it is stored with is the floor the
// table needs, not an assessment, so it shows none. One flagged for
// steering text shows its high risk, which is.
func (p Proposal) ShownRisk() string {
	if p.Kind == KindNoAction && p.Action == NoneFits && len(p.Flags) == 0 {
		return ""
	}
	return p.Risk
}

func (p *Proposal) markPastDeadline(now time.Time) {
	p.PastDeadline = p.Status == StatusPending && !now.Before(p.ExpiresAt)
}

// dbNow is the database's clock as the update trigger reads it.
func dbNow(ctx context.Context, tx pgx.Tx) (time.Time, error) {
	var now time.Time
	err := tx.QueryRow(ctx, `SELECT now()`).Scan(&now)
	return now, err
}

// statuses are the values a proposal's status takes, in the order the
// refusal names them.
var statuses = []string{StatusPending, StatusApproved, StatusRejected, StatusExecuted, StatusWithdrawn, StatusExpired, StatusWouldAllow, StatusDismissed}

// checkStatus refuses a status filter that no proposal can have, so a typo
// is not mistaken for an empty queue. Empty means any status.
func checkStatus(status string) error {
	if status == "" || slices.Contains(statuses, status) {
		return nil
	}
	return fault.New(fault.InvalidArgument, "status is one of "+strings.Join(statuses, ", ")+", or empty for all")
}

func (s *Service) List(ctx context.Context, filter Filter) ([]Proposal, error) {
	list, _, err := s.list(ctx, filter, false)
	return list, err
}

// Page is List, and whether more proposals follow the page: it reads one
// more than the limit to know.
func (s *Service) Page(ctx context.Context, filter Filter) ([]Proposal, bool, error) {
	return s.list(ctx, filter, true)
}

func (s *Service) list(ctx context.Context, filter Filter, more bool) ([]Proposal, bool, error) {
	if err := checkStatus(filter.Status); err != nil {
		return nil, false, err
	}
	if err := checkDelivery(filter.Delivery); err != nil {
		return nil, false, err
	}
	if err := checkCheck(filter.Check); err != nil {
		return nil, false, err
	}
	if err := checkCaseFilter(filter.CaseRef); err != nil {
		return nil, false, err
	}
	limit := filter.Limit
	if limit <= 0 || limit > MaxListLimit {
		limit = MaxListLimit
	}
	rows := limit
	if more {
		rows++
	}
	var result []Proposal
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		now, err := dbNow(ctx, tx)
		if err != nil {
			return err
		}
		q := filter.query(now)
		params := repo.ListProposalsParams{
			MaxRows: int32(rows), AgentId: filter.AgentId, DryRun: filter.DryRun, //nolint:gosec // bounded above
			Status: q.status, RunId: q.runId, CaseRef: q.caseRef, Action: q.action, Kind: q.kind, MandateId: q.mandateId, Search: q.search,
			Since: q.since, Delivery: q.delivery, DecidedBy: filter.DecidedBy, CheckOutcome: q.check,
		}
		if filter.After != nil {
			params.AfterCreated, params.AfterId = &filter.After.CreatedAt, &filter.After.Id
		}
		var found []repo.MandateProposal
		if filter.OldestFirst {
			found, err = repo.New(tx).ListProposalsOldestFirst(ctx, repo.ListProposalsOldestFirstParams(params))
		} else {
			found, err = repo.New(tx).ListProposals(ctx, params)
		}
		if err != nil {
			return err
		}
		for _, row := range found {
			p := toProposal(row)
			p.markPastDeadline(now)
			result = append(result, p)
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	if len(result) > limit {
		return result[:limit], true, nil
	}
	return result, false, nil
}

// MaxCaseAttempts is how many of a case's proposals Attempts reads.
const MaxCaseAttempts = 50

// Attempt is a proposal, or a record of no action, made for a case, and
// whether it is an earlier attempt: the same agent made another for the
// case after it, in another attempt (docs/design-try-second-round.md).
type Attempt struct {
	Proposal       Proposal
	EarlierAttempt bool
}

// Attempts lists what one agent proposed, or recorded it would not, for
// one case, newest first: at most MaxCaseAttempts, and whether there were
// more. Each is a summary: what tells the attempts apart and what became of
// them, without payload, rationale, evidence or key.
func (s *Service) Attempts(ctx context.Context, agentId uuid.UUID, caseRef string) ([]Attempt, bool, error) {
	if caseRef == "" {
		return nil, false, fault.New(fault.InvalidArgument, "a case reference is required")
	}
	if err := checkCaseRef(caseRef); err != nil {
		return nil, false, err
	}
	var result []Attempt
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		now, err := dbNow(ctx, tx)
		if err != nil {
			return err
		}
		rows, err := repo.New(tx).CaseAttempts(ctx, repo.CaseAttemptsParams{AgentId: agentId, CaseRef: caseRef, MaxRows: MaxCaseAttempts + 1})
		if err != nil {
			return err
		}
		for _, row := range rows {
			p := Proposal{
				Id: row.Id, AgentId: row.AgentId, RunId: deref(row.RunId), Action: row.Action, Kind: row.Kind, Risk: row.Risk,
				Flags: slices.Clone(row.Flags), Title: row.Title, Status: row.Status, DryRun: row.DryRun, Edited: row.Edited,
				CreatedAt: row.CreatedAt.UTC().Format(time.RFC3339), created: row.CreatedAt, ExpiresAt: row.ExpiresAt, CaseRef: deref(row.CaseRef),
			}
			if p.Flags == nil {
				p.Flags = []string{}
			}
			if row.DecidedAt != nil {
				at := row.DecidedAt.UTC().Format(time.RFC3339)
				p.DecidedAt = &at
			}
			p.markPastDeadline(now)
			result = append(result, Attempt{Proposal: p, EarlierAttempt: row.EarlierAttempt})
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	if len(result) > MaxCaseAttempts {
		return result[:MaxCaseAttempts], true, nil
	}
	return result, false, nil
}

// EarlierAttempts says which of the proposals are earlier attempts at
// their case, over the whole record, each with the newest of its agent's
// proposals at the case, which is part of the latest attempt. Those
// without a case reference never are, and are not asked about.
func (s *Service) EarlierAttempts(ctx context.Context, list []Proposal) (map[uuid.UUID]uuid.UUID, error) {
	ids := make([]uuid.UUID, 0, len(list))
	for _, p := range list {
		if p.CaseRef != "" {
			ids = append(ids, p.Id)
		}
	}
	result := map[uuid.UUID]uuid.UUID{}
	if len(ids) == 0 {
		return result, nil
	}
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		earlier, err := repo.New(tx).EarlierAttempts(ctx, ids)
		for _, row := range earlier {
			result[row.Id] = row.LatestId
		}
		return err
	})
	return result, err
}

// Count is how many proposals of the tenant in scope have the status, or
// how many there are at all when the status is empty; dryRun, when set,
// counts only dry runs or only live proposals. noActions counts records of
// no action instead.
func (s *Service) Count(ctx context.Context, status string, dryRun *bool, noActions bool) (int64, error) {
	return s.CountBy(ctx, Filter{Status: status, DryRun: dryRun, NoActions: noActions})
}

// CountBy counts what List would list with the filter and no limit; the
// order and the page are not read.
func (s *Service) CountBy(ctx context.Context, f Filter) (int64, error) {
	if err := checkStatus(f.Status); err != nil {
		return 0, err
	}
	if err := checkDelivery(f.Delivery); err != nil {
		return 0, err
	}
	if err := checkCheck(f.Check); err != nil {
		return 0, err
	}
	if err := checkCaseFilter(f.CaseRef); err != nil {
		return 0, err
	}
	var count int64
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		now, err := dbNow(ctx, tx)
		if err != nil {
			return err
		}
		q := f.query(now)
		count, err = repo.New(tx).CountProposals(ctx, repo.CountProposalsParams{
			Status: q.status, AgentId: f.AgentId, RunId: q.runId, CaseRef: q.caseRef, Action: q.action, DryRun: f.DryRun, Kind: q.kind,
			MandateId: q.mandateId, Search: q.search, Since: q.since, Delivery: q.delivery, DecidedBy: f.DecidedBy, CheckOutcome: q.check,
		})
		return err
	})
	return count, err
}

// Decided lists every decided proposal, oldest decision first: the record
// of what people and mandates said, and the seed of an eval set. Dry runs
// are left out; ForExport can hold them.
func (s *Service) Decided(ctx context.Context) ([]Proposal, error) {
	return s.decided(ctx, DryRunsNone, false)
}

// DryRuns says which dry runs an export holds.
type DryRuns string

const (
	// DryRunsNone leaves dry runs out.
	DryRunsNone DryRuns = ""
	// DryRunsDecided holds those a mandate would have allowed or a person
	// gave a verdict on.
	DryRunsDecided DryRuns = "decided"
	// DryRunsAll holds every dry run, whatever became of it, so an
	// evaluation's set never shrinks unseen.
	DryRunsAll DryRuns = "all"
)

func (s *Service) decided(ctx context.Context, dryRuns DryRuns, noActions bool) ([]Proposal, error) {
	var result []Proposal
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := repo.New(tx).ListDecided(ctx, repo.ListDecidedParams{DryRuns: string(dryRuns), NoActions: noActions})
		if err != nil {
			return err
		}
		// A waiting one past its deadline reads as expired, as in Get and
		// List, whether or not the sweep has come.
		now, err := dbNow(ctx, tx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			p := toProposal(row)
			p.markPastDeadline(now)
			result = append(result, p)
		}
		return nil
	})
	return result, err
}

// History returns the events about a proposal, oldest first.
func (s *Service) History(ctx context.Context, id uuid.UUID) ([]events.Stored, error) {
	var result []events.Stored
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		result, err = events.List(ctx, tx, &id, 500)
		return err
	})
	return result, err
}

// SkipReasons is why the last attempt to execute each proposal left it for
// a person, in one query. A proposal never skipped has no entry.
func (s *Service) SkipReasons(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	result := map[uuid.UUID]string{}
	if len(ids) == 0 {
		return result, nil
	}
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := repo.New(tx).LastSkips(ctx, ids)
		for _, row := range rows {
			result[row.SubjectId] = row.Reason
		}
		return err
	})
	return result, err
}

// SkipReason is SkipReasons for one proposal, so the one and the list
// cannot disagree.
func (s *Service) SkipReason(ctx context.Context, id uuid.UUID) (string, bool, error) {
	reasons, err := s.SkipReasons(ctx, []uuid.UUID{id})
	if err != nil {
		return "", false, err
	}
	reason, found := reasons[id]
	return reason, found, nil
}

// Approve decides a proposal as approved, optionally with an edited title
// and payload, and lets the action apply it. Only a person may.
func (s *Service) Approve(ctx context.Context, id uuid.UUID, decision Decision) (Proposal, error) {
	return s.decide(ctx, id, StatusApproved, decision)
}

// Withdraw takes back a waiting proposal, as the agent that made it: one
// it proposes again with a correction, or no longer wants. The reason is
// kept as the proposal's note. A proposal already decided, or past its
// deadline, is a FailedPrecondition.
func (s *Service) Withdraw(ctx context.Context, id uuid.UUID, reason string) (Proposal, error) {
	a, ok := actor.From(ctx)
	if !ok || a.Kind != actor.Agent {
		return Proposal{}, fault.New(fault.PermissionDenied, "only the agent that proposed it withdraws a proposal")
	}
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) > maxNote {
		return Proposal{}, fault.New(fault.InvalidArgument, fmt.Sprintf("the reason can be at most %d characters", maxNote))
	}
	var note *string
	if reason != "" {
		note = &reason
	}
	var result Proposal
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := repo.New(tx)
		row, err := q.GetProposalForUpdate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && row.AgentId != a.Id) {
			return fault.New(fault.NotFound, "no proposal of yours with that id")
		}
		if err != nil {
			return err
		}
		if row.Status != StatusPending {
			return fault.New(fault.FailedPrecondition, "the proposal is already "+row.Status+": only a waiting proposal can be withdrawn")
		}
		if row.Kind == KindNoAction {
			// Withdrawing it would free nothing and lose a negative an
			// evaluation counts on; a proposal under a new key is fine.
			return fault.New(fault.FailedPrecondition, "a record of no action is not withdrawn: it stays for a person's verdict")
		}
		if err := pastDeadline(ctx, q, id); err != nil {
			return err
		}
		if _, err := q.WithdrawProposal(ctx, repo.WithdrawProposalParams{Id: id, Note: note}); err != nil {
			return err
		}
		withdrawn, err := q.GetProposal(ctx, id)
		if err != nil {
			return err
		}
		result = toProposal(withdrawn)
		_, err = events.Append(ctx, tx, events.Event{
			Type: "proposal.withdrawn", SubjectId: id, Payload: tagged(map[string]any{"reasonChars": utf8.RuneCountInString(reason)}, result.DryRun),
		})
		return err
	})
	if err != nil {
		return Proposal{}, fault.FromDb(err)
	}
	return result, nil
}

// Reject decides a proposal as rejected. Only a person may.
func (s *Service) Reject(ctx context.Context, id uuid.UUID, note string) (Proposal, error) {
	return s.decide(ctx, id, StatusRejected, Decision{Note: note})
}

// Dismiss sets a waiting dry run aside, as a person of the tenant, with an
// optional note. A dry run is never approved or rejected, so this is all a
// person does with one. A live proposal, or one no longer waiting, is a
// FailedPrecondition.
func (s *Service) Dismiss(ctx context.Context, id uuid.UUID, note string) (Proposal, error) {
	a, ok := actor.From(ctx)
	if !ok || a.Kind != actor.Person {
		return Proposal{}, fault.New(fault.PermissionDenied, "only a person dismisses a dry run")
	}
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > maxNote {
		return Proposal{}, fault.New(fault.InvalidArgument, fmt.Sprintf("the note can be at most %d characters", maxNote))
	}
	var notePtr *string
	if note != "" {
		notePtr = &note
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
			return fault.New(fault.FailedPrecondition, "only a dry run is dismissed; approve or reject this proposal")
		}
		if row.Status != StatusPending {
			return fault.New(fault.FailedPrecondition, "the dry run is already "+row.Status)
		}
		if err := pastDeadline(ctx, q, id); err != nil {
			return err
		}
		if _, err := q.DismissProposal(ctx, repo.DismissProposalParams{Id: id, Note: notePtr}); err != nil {
			return err
		}
		dismissed, err := q.GetProposal(ctx, id)
		if err != nil {
			return err
		}
		result = toProposal(dismissed)
		_, err = events.Append(ctx, tx, events.Event{
			Type: "proposal.dismissed", SubjectId: id, Payload: tagged(map[string]any{"action": row.Action, "noteChars": utf8.RuneCountInString(note)}, true),
		})
		return err
	})
	if err != nil {
		return Proposal{}, fault.FromDb(err)
	}
	return result, nil
}

func (s *Service) decide(ctx context.Context, id uuid.UUID, status string, decision Decision) (Proposal, error) {
	a, ok := actor.From(ctx)
	if !ok || a.Kind != actor.Person {
		return Proposal{}, fault.New(fault.PermissionDenied, "only a person decides a proposal")
	}
	if _, ok := actor.TenantFrom(ctx); !ok {
		return Proposal{}, fault.New(fault.InvalidArgument, "no tenant in scope")
	}
	if utf8.RuneCountInString(strings.TrimSpace(decision.Title)) > maxTitle {
		return Proposal{}, fault.New(fault.InvalidArgument, fmt.Sprintf("the title can be at most %d characters", maxTitle))
	}
	if utf8.RuneCountInString(strings.TrimSpace(decision.Note)) > maxNote {
		return Proposal{}, fault.New(fault.InvalidArgument, fmt.Sprintf("the note can be at most %d characters", maxNote))
	}
	if decision.Reason != "" && status == StatusApproved && decision.Payload == nil && strings.TrimSpace(decision.Title) == "" {
		return Proposal{}, fault.New(fault.InvalidArgument, "a reason goes with an edit or a rejection: this approval changes nothing")
	}
	if err := checkReason(decision.Reason); err != nil {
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
		if row.Status != StatusPending {
			return fault.New(fault.FailedPrecondition, "proposal is already decided")
		}
		if row.DryRun {
			return fault.New(fault.FailedPrecondition, "this is a dry run: nothing of it is carried out, so it is never approved or rejected; dismiss it")
		}
		if err := pastDeadline(ctx, q, id); err != nil {
			return err
		}
		// The action's definition is locked before it is read, as for an
		// execution: a change to it, or its removal, waits for this decision,
		// so the decision and the log name the definition it was made under.
		if err := q.LockAction(ctx, row.Action); err != nil {
			return err
		}
		action, ok, err := s.actions.LookupIn(ctx, tx, row.Action)
		if err != nil {
			return err
		}
		// A proposal for an action that has since been removed can still
		// be rejected; only an approval needs the action.
		if !ok && status == StatusApproved {
			return fault.New(fault.InvalidArgument, "the action "+row.Action+" is no longer defined; the proposal can only be rejected")
		}
		if ok && action.NotConnected && status == StatusApproved {
			return fault.New(fault.FailedPrecondition, "the action "+row.Action+" is not connected yet, so nothing could carry an approval out; reject it, or connect the action first")
		}
		title, payload, risk := row.Title, json.RawMessage(row.Payload), row.Risk
		if status == StatusApproved {
			// A rejection takes a note only. An approval may carry an edit,
			// held to the same schema as the agent's proposal, and assessed
			// again: an edit can raise the risk, never lower it.
			if strings.TrimSpace(decision.Title) != "" {
				title = strings.TrimSpace(decision.Title)
			}
			if decision.Payload != nil {
				if err := checkNumbers(decision.Payload); err != nil {
					return err
				}
				if payload, _, err = checkPayload(action, decision.Payload); err != nil {
					return err
				}
			}
			// The payload is assessed again under the action as it is now:
			// an edit, or an action made riskier since the agent proposed,
			// can raise the risk the person approves at, never lower it.
			if current := currentRisk(action, payload); mandates.RiskRank(current) > mandates.RiskRank(risk) {
				risk = current
			}
			if decision.Payload == nil {
				if _, _, err := checkPayload(action, payload); err != nil {
					// The action's schema may have changed since the agent
					// proposed. What is approved fits the schema as it is now,
					// so nothing reaches a connector in a shape it no longer
					// accepts.
					return fault.Wrap(fault.Conflict, "the action's schema has changed since this was proposed, and "+fault.Message(err)+"; edit the payload to fit, or reject the proposal", err)
				}
			}
			if risk == mandates.RiskHigh && !decision.Confirm {
				return fault.New(fault.InvalidArgument, "a high risk proposal must be confirmed explicitly")
			}
		}
		var note *string
		if n := strings.TrimSpace(decision.Note); n != "" {
			note = &n
		}
		if err := q.DecideProposal(ctx, repo.DecideProposalParams{Id: id, Status: status, Title: title, Payload: payload, Risk: risk, DecisionNote: note}); err != nil {
			return err
		}
		decided, err := q.GetProposal(ctx, id)
		if err != nil {
			return err
		}
		result = toProposal(decided)
		if status == StatusApproved && decision.Reason != "" && !result.Edited {
			// An edit that left everything as it was is no edit.
			return fault.New(fault.InvalidArgument, "a reason goes with an edit or a rejection: this approval changes nothing")
		}
		// The decision is logged before its consequences, so the chain
		// reads in causal order. It names the payload decided on.
		payloadDigest, err := events.Digest(result.Payload)
		if err != nil {
			return err
		}
		// The person's verdict is written with the decision, and the
		// database holds the two to agree.
		if err := writeVerdict(ctx, q, result, decision.Reason); err != nil {
			return err
		}
		decidedEvent := map[string]any{"action": result.Action, "edited": result.Edited, "note": result.DecisionNote, "risk": risk, "payloadSha256": payloadDigest}
		if status == StatusRejected || decision.Reason != "" {
			decidedEvent["reason"] = decision.Reason
		}
		// An approval names the connector it was made against, so a later
		// move of the action shows as a move, not as what was approved.
		if status == StatusApproved && action.Webhook != nil {
			decidedEvent["connectorUrlSha256"] = events.UrlDigest(action.Webhook.Url)
		}
		if _, err := events.Append(ctx, tx, events.Event{
			Type: "proposal." + status, SubjectId: id, Payload: decidedEvent,
		}); err != nil {
			return err
		}
		if status != StatusApproved {
			return nil
		}
		if err := s.apply(ctx, tx, action, result); err != nil {
			return fmt.Errorf("apply %s: %w", result.Action, err)
		}
		return flagRapidApprovals(ctx, tx, q, a.Id)
	})
	return result, fault.FromDb(err)
}

// Exported is one line of a decisions export: what was proposed and what
// was decided, by a person or by a mandate, or on a dry run what would
// have been. Hosts turn these into regression fixtures for the agents that
// propose.
type Exported struct {
	ProposalId uuid.UUID `json:"proposalId"`
	AgentId    uuid.UUID `json:"agentId"`
	RunId      string    `json:"runId,omitempty"`
	// CaseRef is the case the agent said it answered, and EarlierAttempt
	// says the same agent made another attempt at it later: the record of
	// a case is its latest attempt (docs/design-try-second-round.md).
	// LatestAttempt names the newest of the agent's proposals at the case,
	// part of that attempt, which an export narrowed by kind or dry run
	// may not hold.
	CaseRef        string          `json:"caseRef,omitempty"`
	EarlierAttempt bool            `json:"earlierAttempt,omitempty"`
	LatestAttempt  *uuid.UUID      `json:"latestAttempt,omitempty"`
	Action         string          `json:"action"`
	Risk           string          `json:"risk"`
	Flags          []string        `json:"flags"`
	Title          string          `json:"title"`
	Payload        json.RawMessage `json:"payload"`
	Outcome        string          `json:"outcome"`
	Edited         bool            `json:"edited"`
	DecisionNote   string          `json:"decisionNote,omitempty"`
	ExecutionBasis *ExecutionBasis `json:"executionBasis,omitempty"`
	// DecidedAt is left out for a dry run nobody decided.
	DecidedAt string `json:"decidedAt,omitempty"`
	// Who wrote it, as the agent states it: the client, the model and the
	// agent's version. They tell runs of two prompt versions apart.
	Client        string `json:"client,omitempty"`
	ClientVersion string `json:"clientVersion,omitempty"`
	Model         string `json:"model,omitempty"`
	AgentVersion  string `json:"agentVersion,omitempty"`
	// Skipped is why a waiting proposal waits, as a code: what the last
	// execution attempt recorded. Unmet is what in the payload stands in the
	// way of each condition of the agent's mandates as they are when the
	// export is made, as the agent is told; a mandate changed since the
	// attempt shows as it is now.
	Skipped string   `json:"skipped,omitempty"`
	Unmet   []string `json:"unmet,omitempty"`
	// Waited is why a dry run that ended waiting waited, as the last
	// execution attempt recorded it, whatever became of it after: set
	// aside with a verdict, withdrawn or expired. With it, Unmet says what
	// stood in the way, as for Skipped. A dry run a mandate would have
	// allowed did not wait, and has none.
	Waited string `json:"waited,omitempty"`
	// Rationale and Evidence are the agent's account, as it gave it, in an
	// export that asks for it.
	Rationale string     `json:"rationale,omitempty"`
	Evidence  []Evidence `json:"evidence,omitempty"`
	// ProposedAt is when the agent proposed it, and VerdictAt when the
	// person's verdict was recorded, if there is one.
	ProposedAt string `json:"proposedAt"`
	VerdictAt  string `json:"verdictAt,omitempty"`
	// DryRun marks a proposal nothing of which was carried out: Outcome is
	// would_allow or dismissed, and Verdict what a person would have done.
	DryRun bool `json:"dryRun,omitempty"`
	// Verdict is the person's view (approve, edit or reject), Reason why
	// they edited or rejected, and VerdictNote a dry run's note.
	Verdict     string `json:"verdict,omitempty"`
	Reason      string `json:"reason,omitempty"`
	VerdictNote string `json:"verdictNote,omitempty"`
	// VerdictPayload is what a person would have approved, on a dry run's
	// edit: the corrected payload, for an evaluation the label.
	VerdictPayload json.RawMessage `json:"verdictPayload,omitempty"`
	// Kind is action, or no_action for a dry run's record that the agent
	// looked at a case and proposed nothing. Such a record's Action is
	// empty, so a reader that ignores Kind never reads its verdict as about
	// an action: ConsideredAction is the action it considered, or none,
	// NoActionReason why it proposed nothing, and ExpectedAction, on a
	// rejection, the action it should have proposed, when a person said.
	Kind             string `json:"kind"`
	ConsideredAction string `json:"consideredAction,omitempty"`
	NoActionReason   string `json:"noActionReason,omitempty"`
	ExpectedAction   string `json:"expectedAction,omitempty"`
	// AsOf is the time a dry run asked the facts as of, as the agent stated
	// it, and Facts the proposal's facts, for an action that declares them.
	AsOf  string         `json:"asOf,omitempty"`
	Facts *ExportedFacts `json:"facts,omitempty"`
}

// NewExported is one line of an export: a proposal, its verdict when it has
// one, and the agent's account when asked for.
func NewExported(p Proposal, v Verdict, withAccount bool) Exported {
	e := Exported{
		ProposalId: p.Id, AgentId: p.AgentId, RunId: p.RunId, CaseRef: p.CaseRef, Action: p.Action, Risk: p.ShownRisk(), Flags: p.Flags, Title: p.Title,
		Payload: p.Payload, Outcome: p.ShownStatus(), Edited: p.Edited, DecisionNote: p.DecisionNote, ExecutionBasis: p.ExecutionBasis,
		Client: p.Provenance.Client, ClientVersion: p.Provenance.ClientVersion, Model: p.Provenance.Model, AgentVersion: p.Provenance.AgentVersion,
		ProposedAt: p.CreatedAt, DryRun: p.DryRun,
		Verdict: v.Verdict, Reason: v.Reason, VerdictNote: v.Note, VerdictPayload: v.Payload,
	}
	if p.DecidedAt != nil {
		e.DecidedAt = *p.DecidedAt
	}
	if v.Verdict != "" {
		e.VerdictAt = v.DecidedAt.UTC().Format(time.RFC3339)
	}
	if p.AsOf != nil {
		e.AsOf = p.AsOf.UTC().Format(time.RFC3339Nano)
	}
	if withAccount {
		e.Rationale, e.Evidence = p.Rationale, p.Evidence
	}
	e.Kind = p.Kind
	if p.Kind == KindNoAction {
		e.Action, e.ConsideredAction, e.NoActionReason, e.ExpectedAction = "", p.Action, p.NoActionReason, v.ExpectedAction
	}
	return e
}

// WriteExported writes an export as JSON lines.
func WriteExported(w io.Writer, list []Exported) error {
	encoder := json.NewEncoder(w)
	for _, e := range list {
		if err := encoder.Encode(e); err != nil {
			return err
		}
	}
	return nil
}

// Reasons an execution is skipped, besides what the mandates say.
const (
	SkipNotExecutable = "action_not_executable"
	// SkipNotConnected is why a live proposal of an action that is not
	// connected yet waits: nothing could carry it out, so a person can only
	// reject it.
	SkipNotConnected = "action_not_connected"
	// SkipPayloadInvalid is written when the payload no longer fits the
	// action's schema, which changed after the agent proposed.
	SkipPayloadInvalid = "payload_invalid"
	// SkipActionChanged is written when the action's risk was raised after
	// the agent proposed.
	SkipActionChanged = "action_changed"
	SkipFlagged       = "flagged"
	// SkipKeyLimitReached: the action caps what is carried out per key, and
	// that many were carried out for this proposal's key within the window.
	SkipKeyLimitReached = "key_limit_reached"
	// SkipKeyMissing: the action caps what is carried out per key, and the
	// proposal has no key: it was made before the action named its key
	// field, or under another one.
	SkipKeyMissing = "key_missing"
	// SkipAgentRevoked is written when the proposing agent is revoked, so its
	// proposals wait for a person whatever its mandates say.
	SkipAgentRevoked = "agent_revoked"
	// SkipActionFailed is written when the action itself failed under an
	// execution: at once when it refused with a coded error, and after the
	// job's last attempt otherwise.
	SkipActionFailed = "action_failed"
	// SkipExecutionFailed is written after the job's last attempt when the
	// execution itself kept failing before the action ran.
	SkipExecutionFailed = "execution_failed"
	// SkipActionRemoved is never written to the chain: it is the reason a
	// pending proposal waits when its action is no longer registered.
	SkipActionRemoved = "action_removed"
	// SkipRefused is the prefix of the reason written when the database
	// refused the execution on its own rules; the error code's name follows
	// it, as in refused_permission_denied.
	SkipRefused = "refused_"
)

// ErrActionFailed wraps an error from the action's Apply under an
// execution, so the caller can tell it from a refusal of the execution
// itself. The proposal is still pending.
var ErrActionFailed = errors.New("the action failed")

// Execute carries a pending proposal out as the system, under the mandate
// basisFor finds inside the same transaction, which also locks the mandate
// so that budgets are counted one execution at a time. The action is
// applied in that transaction; if it fails, nothing is recorded and the
// proposal stays pending. When no mandate allows it now, the reason is
// written to the chain (proposal.execution_skipped) and returned, and the
// proposal waits for a person. The database checks the same rules again
// when the status changes.
func (s *Service) Execute(ctx context.Context, id uuid.UUID, basisFor BasisFor) (Proposal, string, error) {
	a, ok := actor.From(ctx)
	if !ok || a.Kind != actor.System {
		return Proposal{}, "", fault.New(fault.PermissionDenied, "only the system executes a proposal")
	}
	if _, ok := actor.TenantFrom(ctx); !ok {
		return Proposal{}, "", fault.New(fault.InvalidArgument, "no tenant in scope")
	}
	var result Proposal
	skipped := ""
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('mandate.executing_proposal', $1, true)`, id.String()); err != nil {
			return err
		}
		q := repo.New(tx)
		row, err := q.GetProposalForUpdate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return fault.New(fault.NotFound, "proposal not found")
		}
		if err != nil {
			return err
		}
		if row.Status != StatusPending {
			return fault.New(fault.FailedPrecondition, "proposal is already decided")
		}
		if row.Kind == KindNoAction {
			// Nothing queues one; refused rather than skipped, so it never
			// gains a reason to wait.
			return fault.New(fault.FailedPrecondition, "a record of no action is never carried out")
		}
		if err := pastDeadline(ctx, q, id); err != nil {
			return err
		}
		proposal := toProposal(row)
		skip := func(reason string) error {
			skipped = reason
			return s.appendSkip(ctx, tx, id, proposal.Action, reason, proposal.DryRun)
		}
		// The action's definition and the agent are locked before they are
		// read, after the proposal and before the mandates: a revocation, or
		// a change to the action, waits for this execution, or this one for
		// it, so neither commits between the checks and the commit here.
		if err := q.LockAction(ctx, proposal.Action); err != nil {
			return err
		}
		live, err := q.LockAgent(ctx, proposal.AgentId)
		if err != nil {
			return err
		}
		if !live {
			return skip(SkipAgentRevoked)
		}
		action, ok, err := s.actions.LookupIn(ctx, tx, proposal.Action)
		if err != nil {
			return err
		}
		if reason := executionGate(action, ok, proposal); reason != "" {
			return skip(reason)
		}
		var check *facts.Check
		if action.Facts != nil {
			// The proposal's row is held FOR UPDATE above, and a check's
			// foreign key needs it, so no check commits between this read
			// and the database's own at the status change.
			if s.facts != nil {
				newest, found, err := s.facts.NewestIn(ctx, tx, id)
				if err != nil {
					return err
				}
				if found {
					check = &newest
				}
			}
			now, err := dbNow(ctx, tx)
			if err != nil {
				return err
			}
			if reason := factsReason(action, proposal, factsSeen{check: check, now: now}); reason != "" {
				return skip(reason)
			}
		}
		basis, reason, err := basisFor(ctx, tx, proposal, subjectOf(action, proposal, check))
		if err != nil {
			return err
		}
		if reason != "" {
			return skip(reason)
		}
		if check != nil {
			basis.Facts = basisFacts(*check)
		}
		// The action's cap per key is asked last, so its reason says that
		// everything else would have let the proposal through.
		perKey, reason, err := perKeyBasis(ctx, tx, q, action, proposal)
		if err != nil {
			return err
		}
		if reason != "" {
			return skip(reason)
		}
		basis.PerKey = perKey
		basisJson, err := json.Marshal(basis)
		if err != nil {
			return err
		}
		if err := q.ExecuteProposal(ctx, repo.ExecuteProposalParams{Id: id, Basis: basisJson}); err != nil {
			return err
		}
		executed, err := q.GetProposal(ctx, id)
		if err != nil {
			return err
		}
		result = toProposal(executed)
		payloadDigest, err := events.Digest(result.Payload)
		if err != nil {
			return err
		}
		eventType := "proposal.executed"
		if result.DryRun {
			eventType = "proposal.would_allow"
		}
		if _, err := events.Append(ctx, tx, events.Event{
			Type: eventType, SubjectId: id,
			Payload: tagged(map[string]any{"action": result.Action, "risk": result.Risk, "basis": basis, "payloadSha256": payloadDigest}, result.DryRun),
		}); err != nil {
			return err
		}
		// A dry run would have been allowed, and that is all: nothing is
		// applied and nothing is delivered.
		if result.DryRun {
			return nil
		}
		if err := s.apply(ctx, tx, action, result); err != nil {
			return fmt.Errorf("%w: apply %s: %w", ErrActionFailed, result.Action, err)
		}
		return nil
	})
	if err != nil {
		return Proposal{}, "", fault.FromDb(err)
	}
	return result, skipped, nil
}

// KeyUse is what was carried out for a proposal's key under its action's
// cap, for the person who decides it.
type KeyUse struct {
	Field string
	// Key is the key as JSON: a string in quotes, or a whole number.
	Key json.RawMessage
	Cap mandates.AtMost
	// CarriedOut is how many of the action were executed or approved for
	// the key within the window that ends now.
	CarriedOut int64
	// RoomAt is when fewer than the cap will be within the window; nil
	// when there is room now.
	RoomAt *time.Time
}

// KeyUse reads, for a proposal with its action's key, how many of the
// action were carried out for that key within the cap's window, and when
// the window next has room. It decides nothing and takes no lock: the
// figure is for a person to read. Nil for an action without a cap, and for
// a proposal without the action's key.
func (s *Service) KeyUse(ctx context.Context, action Action, proposal Proposal) (*KeyUse, error) {
	if action.PerKey == nil || len(proposal.KeyValue) == 0 || proposal.KeyField != action.KeyField {
		return nil, nil
	}
	use := &KeyUse{Field: proposal.KeyField, Key: proposal.KeyValue, Cap: *action.PerKey}
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := repo.New(tx)
		var err error
		use.CarriedOut, err = q.KeyCount(ctx, repo.KeyCountParams{
			Action: proposal.Action, KeyField: proposal.KeyField, KeyValue: proposal.KeyValue, WindowSeconds: action.PerKey.WindowSeconds,
		})
		if err != nil || use.CarriedOut < action.PerKey.Count {
			return err
		}
		roomAt, err := q.KeyRoomAt(ctx, repo.KeyRoomAtParams{
			Action: proposal.Action, KeyField: proposal.KeyField, KeyValue: proposal.KeyValue,
			WindowSeconds: action.PerKey.WindowSeconds, Nth: action.PerKey.Count - 1,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		use.RoomAt = &roomAt
		return err
	})
	if err != nil {
		return nil, fault.FromDb(err)
	}
	return use, nil
}

// perKeyBasis holds a proposal to its action's cap per key, inside the
// execution's transaction: nil and no reason for an action without one. It
// takes the tenant's log lock before it counts, which every decision that
// counts takes before its status changes (mandate.proposals_per_key), so
// the count is of everything carried out for the key before this one. The
// database counts again, and holds the basis to its own figure.
func perKeyBasis(ctx context.Context, tx pgx.Tx, q *repo.Queries, action Action, proposal Proposal) (*PerKeyBasis, string, error) {
	if action.PerKey == nil {
		return nil, "", nil
	}
	if len(proposal.KeyValue) == 0 || proposal.KeyField != action.KeyField {
		return nil, SkipKeyMissing, nil
	}
	if err := events.Lock(ctx, tx); err != nil {
		return nil, "", err
	}
	spent, err := q.KeyCount(ctx, repo.KeyCountParams{
		Action: proposal.Action, KeyField: proposal.KeyField, KeyValue: proposal.KeyValue, WindowSeconds: action.PerKey.WindowSeconds,
	})
	if err != nil {
		return nil, "", err
	}
	if spent >= action.PerKey.Count {
		return nil, SkipKeyLimitReached, nil
	}
	return &PerKeyBasis{Field: action.KeyField, Limit: action.PerKey.Count, WindowSeconds: action.PerKey.WindowSeconds, Spent: spent}, "", nil
}

// executionGate is what an execution checks of a proposal before it asks
// the mandates, with the action as it is now (found is false when it is no
// longer registered): the reason it leaves the proposal to a person, or
// empty. Trying a draft mandate runs the same checks.
func executionGate(action Action, found bool, proposal Proposal) string {
	// The same gate the proposal was queued under. A removed action is
	// recorded as not executable: action_removed is never written.
	if !found {
		return SkipNotExecutable
	}
	if reason := WhyNotCandidate(action, proposal); reason != "" {
		return reason
	}
	if _, _, err := checkPayload(action, proposal.Payload); err != nil {
		return SkipPayloadInvalid
	}
	// The action as it is now: a risk raised above the proposal's is for a
	// person to look at.
	if mandates.RiskRank(currentRisk(action, proposal.Payload)) > mandates.RiskRank(proposal.Risk) {
		return SkipActionChanged
	}
	return ""
}

// ExpireDue decides as expired every waiting proposal of the tenant in
// scope whose deadline has passed, one transaction each, and returns how
// many it expired. Only the system may. A proposal that another
// transaction holds, such as a person deciding it at that moment, is left
// for the next sweep; the database decides which of the two comes first.
func (s *Service) ExpireDue(ctx context.Context) (int, error) {
	a, ok := actor.From(ctx)
	if !ok || a.Kind != actor.System {
		return 0, fault.New(fault.PermissionDenied, "only the system expires proposals")
	}
	expired := 0
	for {
		done := false
		err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
			q := repo.New(tx)
			ids, err := q.ListDueForExpiry(ctx, 1)
			if err != nil || len(ids) == 0 {
				done = true
				return err
			}
			row, err := q.GetProposal(ctx, ids[0])
			if err != nil {
				return err
			}
			if _, err := q.ExpireProposal(ctx, ids[0]); err != nil {
				return err
			}
			_, err = events.Append(ctx, tx, events.Event{
				Type: "proposal.expired", SubjectId: ids[0],
				Payload: tagged(map[string]any{"action": row.Action, "expiresAt": row.ExpiresAt.UTC().Format(time.RFC3339)}, row.DryRun),
			})
			return err
		})
		if err != nil {
			return expired, fault.FromDb(err)
		}
		if done {
			return expired, nil
		}
		expired++
	}
}

// RecordSkip writes a skip reason to the chain outside the execution's
// transaction, and tells whoever waits for the proposal (nobody for a dry
// run), when the execution was refused or failed: for an action that
// refused on its own rules, the database's own refusal, and the job's last
// failed attempt. It runs after the execution's own transaction,
// so it holds the proposal and writes nothing when the proposal is gone, or
// when a person decided it, or it expired, in between: the chain explains
// only proposals that still wait.
func (s *Service) RecordSkip(ctx context.Context, id uuid.UUID, reason string) error {
	return db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		row, err := repo.New(tx).GetProposalForUpdate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			// Gone, as with its tenant: nothing left to explain.
			return nil
		}
		if err != nil {
			return err
		}
		if row.Status != StatusPending {
			return nil
		}
		return s.appendSkip(ctx, tx, id, row.Action, reason, row.DryRun)
	})
}

// eventExecutionSkipped is the chain event that says why an execution left
// a proposal for a person. The LastSkips query names it too.
const eventExecutionSkipped = "proposal.execution_skipped"

// appendSkip writes the one shape of a skip, from inside the execution and
// after it alike, and tells whoever waits for the proposal.
func (s *Service) appendSkip(ctx context.Context, tx pgx.Tx, id uuid.UUID, action, reason string, dryRun bool) error {
	if _, err := events.Append(ctx, tx, events.Event{
		Type: eventExecutionSkipped, SubjectId: id, Payload: tagged(map[string]any{"reason": reason, "action": action}, dryRun),
	}); err != nil {
		return err
	}
	return s.waiting(ctx, tx, id, dryRun)
}

func flagRapidApprovals(ctx context.Context, tx pgx.Tx, q *repo.Queries, personId uuid.UUID) error {
	// Written once, when the limit is reached: a red flag that repeats on
	// every further approval would only be noise.
	count, err := q.CountRecentApprovals(ctx, &personId)
	if err != nil || count != rapidApprovalLimit {
		return err
	}
	slog.WarnContext(ctx, "rapid approvals", "person", personId, "lastMinute", count)
	_, err = events.Append(ctx, tx, events.Event{
		Type: "proposal.rapid_approvals", SubjectId: personId, Payload: map[string]any{"lastMinute": count},
	})
	return err
}

// RiskAtApproval is the risk an approval of the proposal, unedited, runs
// at under the action as it is now: the proposal's own, or the action's
// current one if that is higher.
func RiskAtApproval(action Action, proposal Proposal) string {
	if current := currentRisk(action, proposal.Payload); mandates.RiskRank(current) > mandates.RiskRank(proposal.Risk) {
		return current
	}
	return proposal.Risk
}

// currentRisk is the risk of a payload under the action as it is now.
func currentRisk(action Action, payload json.RawMessage) string {
	if action.Assess != nil {
		return action.Assess(payload)
	}
	return action.Risk
}

// keyPattern is what an idempotency key looks like: printable ASCII
// without spaces. The table holds the same pattern.
var keyPattern = regexp.MustCompile(`^[!-~]{1,200}$`)

// casePattern is a case reference's form, a run id's, as the database
// holds it (0023).
var casePattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,100}$`)

// caseForm says the form in words, for a refusal.
const caseForm = "1 to 100 letters, digits and . _ : -, such as ticket:48211"

// checkCaseRef refuses a case reference the database would: empty is none.
func checkCaseRef(caseRef string) error {
	if caseRef == "" || casePattern.MatchString(caseRef) {
		return nil
	}
	return fault.New(fault.InvalidArgument, "a case reference is "+caseForm)
}

// checkCaseFilter refuses a filter by a case reference no proposal can
// have, so a typo is not mistaken for a case with nothing in it.
func checkCaseFilter(caseRef string) error {
	if caseRef == "" || casePattern.MatchString(caseRef) {
		return nil
	}
	return fault.New(fault.InvalidArgument, "a case filter is "+caseForm+", or empty for any")
}

// logCaseRef puts a case reference in a log event's fields, by digest: it
// names someone else's request, and stays off the permanent record as a
// payload does.
func logCaseRef(fields map[string]any, caseRef string) error {
	if caseRef == "" {
		return nil
	}
	digest, err := events.Digest(caseRef)
	if err != nil {
		return err
	}
	fields["caseRefSha256"] = digest
	return nil
}

// repeated finds the proposal an agent already made under a key. A key
// that was used for something else is a conflict.
func (s *Service) repeated(ctx context.Context, agentId uuid.UUID, key string, request request) (Proposal, bool, error) {
	var first Proposal
	found := false
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		row, err := repo.New(tx).GetByIdempotencyKey(ctx, repo.GetByIdempotencyKeyParams{AgentId: agentId, IdempotencyKey: key})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		first, err = sameRequest(row, request)
		return err
	})
	if err != nil {
		return Proposal{}, false, fault.FromDb(err)
	}
	return first, found, nil
}

// request is what an agent asked for: its hash, and the case it names,
// "" for none. The case is not in the hash, which is what a server older
// than case references computes too, so that during a deploy a server of
// either release recognises a repeat made through the other.
type request struct {
	hash    []byte
	caseRef string
}

// sameRequest returns the proposal when it was made from this request.
// The key names one request: the same key with something else in it is a
// mistake the agent should hear about, not an old answer to a new
// question. The comparison is with what was asked for, so a repeat is
// recognised after a person has edited the proposal.
//
// The key names the case too: a proposal made with a case is never the
// answer to a request with another case or none. A request that names a
// case is the request of a proposal made without one, with all else the
// same: a server older than case references stored it so, as one does
// during a deploy, and the agent's retry must still get the first answer.
// Nothing is done twice; the proposal keeps no case.
func sameRequest(row repo.MandateProposal, request request) (Proposal, error) {
	stored := deref(row.CaseRef)
	if !bytes.Equal(row.RequestHash, request.hash) || (stored != "" && stored != request.caseRef) {
		return Proposal{}, fault.New(fault.Conflict, fmt.Sprintf(
			"this idempotency key was already used, at %s, for proposal %s (%s) with another action, payload, as_of or case_ref, another reason not to act, or as the other of a proposal and a record of no action. If you meant to retry that request, read it with get_proposal and its proposal_id instead of proposing again; if this is a new request, use a new key that includes your run id",
			row.CreatedAt.UTC().Format(time.RFC3339), row.Id, row.Action))
	}
	return toProposal(row), nil
}

// Bounds on the numbers in a payload, once spelled out without exponents
// as the canonical form writes them: no number may be longer than
// maxNumberLength, and all of them together no longer than
// maxNumbersLength. Real payloads are far below both.
const (
	maxNumberLength  = 1000
	maxNumbersLength = 1 << 20
)

// checkNumbers refuses a payload whose numbers would take more to spell
// out than the payload itself suggests, such as 1e-999999999, or thousands
// of 1e-16383, before anything spells them out: the payload is the
// agent's, and it must not decide how much memory its numbers take.
func checkNumbers(payload json.RawMessage) error {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	total := 0
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fault.New(fault.InvalidArgument, "the payload must be a JSON object")
		}
		number, ok := token.(json.Number)
		if !ok {
			continue
		}
		length := events.PlainLength(string(number))
		if length < 0 || length > maxNumberLength {
			return fault.New(fault.InvalidArgument, "the payload holds a number too large or too precise to keep: "+truncate(string(number), 40))
		}
		if total += length; total > maxNumbersLength {
			return fault.New(fault.InvalidArgument, "the payload's numbers are too many or too long")
		}
	}
}

func truncate(text string, max int) string {
	if len(text) <= max {
		return text
	}
	return text[:max] + "…"
}

// requestHash identifies what an agent asked for: the action and the
// payload as it sent them, whatever the order of the fields or the
// spacing, and the time it asks the facts as of, if any. Numbers keep
// every digit, so two payloads that differ only far down a long number are
// two requests. Without a time, the hash is what it was before one could
// be asked for. The case is compared beside it (sameRequest).
func requestHash(action string, payload json.RawMessage, asOf *time.Time) ([]byte, error) {
	if !json.Valid(payload) {
		return nil, errors.New("proposals: the payload is not JSON")
	}
	fields := map[string]any{"action": action, "payload": payload}
	if asOf != nil {
		fields["asOf"] = asOf.UTC().Format(time.RFC3339Nano)
	}
	canonical, err := events.Canonical(fields)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(canonical)
	return sum[:], nil
}

// stringsOf collects every string in a JSON value, keys included.
func stringsOf(value any) []string {
	switch v := value.(type) {
	case string:
		return []string{v}
	case []any:
		var out []string
		for _, item := range v {
			out = append(out, stringsOf(item)...)
		}
		return out
	case map[string]any:
		var out []string
		for key, item := range v {
			out = append(out, key)
			out = append(out, stringsOf(item)...)
		}
		return out
	}
	return nil
}

func toProposal(row repo.MandateProposal) Proposal {
	result := Proposal{
		Id: row.Id, AgentId: row.AgentId, RunId: deref(row.RunId), Action: row.Action, Risk: row.Risk, Title: row.Title,
		Payload: json.RawMessage(row.Payload), ProposedPayload: json.RawMessage(row.ProposedPayload), Flags: slices.Clone(row.Flags),
		IdempotencyKey: row.IdempotencyKey, Status: row.Status, Edited: row.Edited, DecidedBy: row.DecidedBy,
		DecisionNote: deref(row.DecisionNote), CreatedAt: row.CreatedAt.UTC().Format(time.RFC3339), created: row.CreatedAt,
		ExpiresAt: row.ExpiresAt, DeliverWithin: intervalDuration(row.DeliverWithin), DryRun: row.DryRun,
		Kind: row.Kind, NoActionReason: deref(row.NoActionReason), AsOf: row.AsOf,
		KeyField: deref(row.KeyField), CaseRef: deref(row.CaseRef),
	}
	if len(row.KeyValue) > 0 {
		result.KeyValue = json.RawMessage(row.KeyValue)
	}
	if result.Flags == nil {
		result.Flags = []string{}
	}
	result.Rationale = deref(row.Rationale)
	result.Evidence = []Evidence{}
	if err := json.Unmarshal(row.Evidence, &result.Evidence); err != nil && len(row.Evidence) > 0 {
		slog.Error("proposal has unreadable evidence", "proposal", row.Id, "error", err)
	}
	if err := json.Unmarshal(row.Provenance, &result.Provenance); err != nil && len(row.Provenance) > 0 {
		slog.Error("proposal has an unreadable provenance", "proposal", row.Id, "error", err)
	}
	if row.DecidedAt != nil {
		at := row.DecidedAt.UTC().Format(time.RFC3339)
		result.DecidedAt = &at
	}
	if len(row.ExecutionBasis) > 0 {
		var basis ExecutionBasis
		if err := json.Unmarshal(row.ExecutionBasis, &basis); err != nil {
			slog.Error("proposal has an unreadable execution basis", "proposal", row.Id, "error", err)
		} else {
			result.ExecutionBasis = &basis
		}
	}
	return result
}

// pastDeadline refuses, with a readable error, a change to a proposal whose
// deadline has passed by the database's clock. The trigger refuses it too.
func pastDeadline(ctx context.Context, q *repo.Queries, id uuid.UUID) error {
	past, err := q.PastDeadline(ctx, id)
	if err != nil {
		return err
	}
	if past {
		return fault.New(fault.FailedPrecondition, "the proposal has expired: nobody decided it in time, and nothing was done")
	}
	return nil
}

// intervalDuration reads an interval the schema bounds to days and less.
func intervalDuration(i pgtype.Interval) time.Duration {
	return time.Duration(i.Microseconds)*time.Microsecond + time.Duration(i.Days)*24*time.Hour + time.Duration(i.Months)*30*24*time.Hour
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// ambiguousKey finds a key a receiver could take for another in the same
// object (pkg/jsonkeys).
func ambiguousKey(raw json.RawMessage) (string, bool) {
	return jsonkeys.Ambiguous(raw)
}
