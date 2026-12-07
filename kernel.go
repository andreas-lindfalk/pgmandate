// Package pgmandate is the kernel: agents propose; a person, or a person's
// standing permission, decides.
//
// Owners define actions as data: what an agent may propose, with a schema,
// a risk, how long a proposal for it may wait, and a connector, usually a
// signed webhook. People grant
// mandates: which agent's proposals for which actions may be carried out
// without them, up to which risk, within which monthly budget, under which
// policy reference and until when. Everything else waits for a person. A
// decided proposal is delivered to its connector, and every decision,
// delivery and refusal is a row in a hash linked log.
//
// The pgmandate binary serves all of this. A host that shares the database
// can instead embed the kernel and register builtin actions, which are
// carried out by its own code inside the deciding transaction.
package pgmandate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/andreas-lindfalk/pgmandate/mcp"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/agentapi"
	"github.com/andreas-lindfalk/pgmandate/modules/agents"
	"github.com/andreas-lindfalk/pgmandate/modules/deliveries"
	"github.com/andreas-lindfalk/pgmandate/modules/facts"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/notifications"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/modules/tenants"
	"github.com/andreas-lindfalk/pgmandate/pkg/actor"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
	"github.com/andreas-lindfalk/pgmandate/pkg/jobs"
	"github.com/andreas-lindfalk/pgmandate/schema"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// Migrations is mandate's schema, to apply before the host's own.
var Migrations = schema.Migrations

type (
	Action         = proposals.Action
	Proposal       = proposals.Proposal
	ExecutionBasis = proposals.ExecutionBasis
	Mandate        = mandates.Mandate
	Grant          = agents.Grant
)

const (
	RiskLow    = mandates.RiskLow
	RiskMedium = mandates.RiskMedium
	RiskHigh   = mandates.RiskHigh
)

// Options tune a kernel.
type Options struct {
	// Queue runs executions, deliveries, notifications and the sweep as
	// durable jobs. Nil means nothing is executed without a person and no
	// chat is notified; proposals still queue, and decisions on webhook
	// actions are recorded but not sent. The host then calls
	// Deliveries.Deliver for each delivery, and ExpireDue and FinishDue on
	// a schedule.
	Queue *jobs.Queue
	// Now replaces the clock that new agent tokens are stamped with (their
	// creation and expiry), for tests. Every other time, deadlines, budgets
	// and expiry checks included, is the database's.
	Now func() time.Time
	// AllowPrivateConnectors lets webhook connectors live on loopback and
	// private addresses: for local development and for an on-premise
	// install whose connectors are internal.
	AllowPrivateConnectors bool
	// PublicUrl is where people open the web app, for links in
	// notifications.
	PublicUrl string
	// NotifyClient replaces the HTTP client of notifications, for tests.
	NotifyClient *http.Client
	// Signer signs deliveries and checks: an Ed25519 key kept outside the
	// database. Without one, decisions are recorded but nothing is
	// delivered, and no checker is asked for facts.
	Signer *sign.Signer
}

type Kernel struct {
	pool  *pgxpool.Pool
	queue *jobs.Queue

	Tenants    *tenants.Service
	Agents     *agents.Service
	Mandates   *mandates.Service
	Proposals  *proposals.Service
	Actions    *actions.Service
	Deliveries *deliveries.Service
	// Facts asks an action's checker for the facts behind a proposal before
	// a mandate decides, and keeps what it answered.
	Facts         *facts.Service
	Notifications *notifications.Service
	// AgentApi is the agent contract, mandate.agent.v1, served over MCP
	// (Handler) and over HTTP (AgentHandler).
	AgentApi *agentapi.Service

	mu       sync.RWMutex
	builtin  map[string]Action
	compiled sync.Map // action id -> compiledSchema
}

// compiledSchema is a validator for one version of an action's schema.
type compiledSchema struct {
	updatedAt time.Time
	validate  func(json.RawMessage) (json.RawMessage, error)
}

// New wires a kernel over the pool, which must connect as the app role.
// An embedded host registers its builtin actions before serving; with a
// queue, call queue.Init and Start after New.
func New(pool *pgxpool.Pool, opts Options) *Kernel {
	k := &Kernel{pool: pool, queue: opts.Queue, builtin: map[string]Action{}}
	k.Tenants = tenants.NewService(pool)
	k.Agents = agents.NewService(pool)
	k.Mandates = mandates.NewService(pool)
	k.Mandates.SetBuiltin(k.builtinSchemas)
	k.Actions = actions.NewService(pool)
	k.Proposals = proposals.NewService(pool, k)
	k.Deliveries = deliveries.New(pool, opts.Queue, k.Proposals, deliveries.Options{AllowPrivate: opts.AllowPrivateConnectors, Signer: opts.Signer})
	k.Proposals.SetDeliver(func(ctx context.Context, tx pgx.Tx, proposal Proposal, action Action) error {
		return k.Deliveries.Enqueue(ctx, tx, proposal, action.Webhook.Url, action.Webhook.Audience)
	})
	k.Actions.SetOnMoved(k.Deliveries.Retarget)
	k.Actions.SetOnDefined(k.onActionDefined)
	k.Facts = facts.New(pool, opts.Queue, facts.Options{AllowPrivate: opts.AllowPrivateConnectors, Signer: opts.Signer})
	k.Facts.SetOnChecked(k.afterCheck)
	k.Proposals.SetFacts(k.Facts)
	k.Notifications = notifications.New(pool, opts.Queue, notifications.Options{PublicUrl: opts.PublicUrl, Client: opts.NotifyClient})
	k.Notifications.SetDescribe(k.describeWaiting)
	k.Proposals.SetOnWaiting(k.Notifications.Enqueue)
	if opts.Now != nil {
		k.Agents.SetNow(opts.Now)
	}
	if opts.Queue != nil {
		river.AddWorker(opts.Queue.Workers(), &executeWorker{kernel: k})
		river.AddWorker(opts.Queue.Workers(), &sweepWorker{kernel: k})
		river.AddWorker(opts.Queue.Workers(), &sweepTenantWorker{kernel: k})
		opts.Queue.AddPeriodic(river.NewPeriodicJob(river.PeriodicInterval(SweepInterval),
			func() (river.JobArgs, *river.InsertOpts) { return SweepArgs{}, nil }, &river.PeriodicJobOpts{RunOnStart: true}))
		k.Proposals.SetAfterStore(k.enqueueExecution)
		k.Proposals.SetCheckFacts(k.checkFacts)
	}
	k.AgentApi = agentapi.New(k)
	return k
}

// Register adds a builtin action: one an embedded host carries out with Go
// code inside the deciding transaction. The key must be dotted lower case,
// the risk one of low, medium or high, and Apply set. The schema, when
// given, is compiled and payloads are validated against it. A tenant's own
// definition of the same key (connector builtin) overrides the description,
// risk, waiting time, schema and whether it may execute, and keeps the code.
func (k *Kernel) Register(action Action) error {
	switch {
	case !mandates.ValidKey(action.Key):
		return fmt.Errorf("action key %q: use dotted lower case such as tickets.create", action.Key)
	case action.Key == proposals.NoneFits:
		return fmt.Errorf("action key %q is reserved: a record of no action names it when no action fits", action.Key)
	case mandates.RiskRank(action.Risk) < 0:
		return fmt.Errorf("action %s: risk must be low, medium or high", action.Key)
	case action.Apply == nil:
		return fmt.Errorf("action %s: Apply is required", action.Key)
	case action.WaitLimit != 0:
		// The database gives an action that exists only as code the
		// default waiting time; a tenant's definition can set another.
		return fmt.Errorf("action %s: a waiting time is set by defining the action, not in code", action.Key)
	}
	if len(action.Schema) > 0 {
		compiled, err := actions.Compile(action.Schema)
		if err != nil {
			return fmt.Errorf("action %s: schema: %w", action.Key, err)
		}
		action.Validate = validator(compiled)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if _, exists := k.builtin[action.Key]; exists {
		return fmt.Errorf("action %s is already registered", action.Key)
	}
	k.builtin[action.Key] = action
	return nil
}

func validator(compiled *jsonschema.Schema) func(json.RawMessage) (json.RawMessage, error) {
	return func(payload json.RawMessage) (json.RawMessage, error) {
		value, err := jsonschema.UnmarshalJSON(bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		if err := compiled.Validate(value); err != nil {
			return nil, err
		}
		return payload, nil
	}
}

// Pool is the connection pool the kernel runs on, for handlers that read
// the chain directly.
func (k *Kernel) Pool() *pgxpool.Pool {
	return k.pool
}

// Builtin lists the actions registered in code, sorted by key.
func (k *Kernel) Builtin() []Action {
	k.mu.RLock()
	defer k.mu.RUnlock()
	result := make([]Action, 0, len(k.builtin))
	for _, action := range k.builtin {
		result = append(result, action)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Key < result[j].Key })
	return result
}

// builtinSchemas lists the builtin actions by key with their schemas, for
// checking a mandate's condition at the grant.
func (k *Kernel) builtinSchemas() map[string]json.RawMessage {
	k.mu.RLock()
	defer k.mu.RUnlock()
	result := make(map[string]json.RawMessage, len(k.builtin))
	for key, action := range k.builtin {
		result[key] = action.Schema
	}
	return result
}

// Lookup implements proposals.Actions: the tenant's own definition first,
// the builtin registry as the fallback. A removed definition hides the key.
func (k *Kernel) Lookup(ctx context.Context, key string) (Action, bool, error) {
	defined, err := k.Actions.Get(ctx, key)
	return k.resolve(key, defined, err)
}

// LookupIn is Lookup inside the caller's transaction.
func (k *Kernel) LookupIn(ctx context.Context, tx pgx.Tx, key string) (Action, bool, error) {
	defined, err := k.Actions.GetIn(ctx, tx, key)
	return k.resolve(key, defined, err)
}

func (k *Kernel) resolve(key string, defined actions.Action, err error) (Action, bool, error) {
	k.mu.RLock()
	code, hasCode := k.builtin[key]
	k.mu.RUnlock()
	if err != nil {
		if fault.CodeOf(err) == fault.NotFound {
			return code, hasCode, nil
		}
		return Action{}, false, err
	}
	if defined.RemovedAt != nil {
		return Action{}, false, nil
	}
	return k.merge(defined, code, hasCode)
}

// merge turns a definition into an action, with the builtin code when the
// definition says so and the registry has it.
func (k *Kernel) merge(defined actions.Action, code Action, hasCode bool) (Action, bool, error) {
	action := Action{
		Key: defined.Key, Description: defined.Description, Risk: defined.Risk, WaitLimit: defined.WaitLimit,
		MayExecute: defined.MayExecute, Schema: defined.Schema, Department: defined.Department,
	}
	if len(defined.Schema) > 0 {
		// One entry per action, replaced when the definition changes.
		cached, ok := k.compiled.Load(defined.Id)
		entry, fresh := cached.(compiledSchema)
		if !ok || !fresh || !entry.updatedAt.Equal(defined.UpdatedAt) {
			compiled, err := actions.Compile(defined.Schema)
			if err != nil {
				return Action{}, false, fmt.Errorf("action %s: schema: %w", defined.Key, err)
			}
			entry = compiledSchema{updatedAt: defined.UpdatedAt, validate: validator(compiled)}
			k.compiled.Store(defined.Id, entry)
		}
		action.Validate = entry.validate
	}
	switch defined.ConnectorKind {
	case actions.ConnectorWebhook:
		action.Webhook = &proposals.Webhook{Url: defined.ConnectorUrl, Audience: defined.ConnectorAudience}
	case actions.ConnectorBuiltin:
		if hasCode {
			action.Apply, action.Assess = code.Apply, code.Assess
		}
	case actions.ConnectorNone:
		action.NotConnected = true
	}
	action.KeyField, action.PerKey = defined.KeyField, defined.PerKey
	if len(defined.FactsSchema) > 0 {
		action.Facts = &proposals.FactsSpec{
			Schema: defined.FactsSchema, CheckUrl: defined.CheckUrl, Audience: defined.CheckAudience, KeyIds: defined.KeyIds(),
			Pairs: defined.FactPairs, ValidFor: defined.FactsValidFor, CheckWithin: defined.CheckWithin,
			FactsOnly: defined.FactsOnly, ClaimFields: defined.ClaimFields, FromRecord: defined.FactsFromRecord,
		}
	}
	return action, true, nil
}

// ListActions lists the actions an agent of the tenant in ctx may propose:
// the tenant's definitions that can be carried out here, and the builtin
// ones it has not defined. A builtin definition without code in this
// binary is left out, since proposing it would only be refused, and so is
// a builtin whose definition the tenant has removed: as in Lookup, a
// removed definition hides the key.
func (k *Kernel) ListActions(ctx context.Context) ([]Action, error) {
	defined, err := k.Actions.List(ctx, true)
	if err != nil {
		return nil, err
	}
	return k.actionsFrom(defined)
}

// actionsFrom is ListActions over the definitions given, removed ones
// included.
func (k *Kernel) actionsFrom(defined []actions.Action) ([]Action, error) {
	seen := map[string]bool{}
	var result []Action
	for _, d := range defined {
		seen[d.Key] = true
		// An action named none from before it was reserved is never
		// proposed: the name means that no action fits.
		if d.RemovedAt != nil || d.Key == proposals.NoneFits {
			continue
		}
		k.mu.RLock()
		code, hasCode := k.builtin[d.Key]
		k.mu.RUnlock()
		action, _, err := k.merge(d, code, hasCode)
		if err != nil {
			return nil, err
		}
		if action.Proposable() {
			result = append(result, action)
		}
	}
	for _, code := range k.Builtin() {
		if !seen[code.Key] {
			result = append(result, code)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Key < result[j].Key })
	return result, nil
}

// Handler serves the agent contract over MCP. Mount it where agents
// connect, such as /mcp.
func (k *Kernel) Handler() http.Handler {
	return mcp.NewHandler(k.AgentApi)
}

// AgentHandler serves the agent contract as JSON over HTTP (Connect), at
// the path it returns: /mandate.agent.v1.AgentService/.
func (k *Kernel) AgentHandler() (string, http.Handler) {
	return k.AgentApi.Handler()
}

// Unmet implements agentapi.Host: what in a proposal's payload and facts
// no mandate's condition took, never the value of a fact.
func (k *Kernel) Unmet(ctx context.Context, p Proposal) ([]string, error) {
	return k.UnmetOf(ctx, p, false)
}

// UnmetOf is what in a proposal's payload and facts stands in the way of
// each condition of its agent's live mandates, over its newest completed
// check. With showFacts, as for a person, a term over facts shows the value
// the system holds.
func (k *Kernel) UnmetOf(ctx context.Context, p Proposal, showFacts bool) ([]string, error) {
	live, err := k.Mandates.LiveForAgents(ctx, []uuid.UUID{p.AgentId})
	if err != nil {
		return nil, err
	}
	subject, err := k.subjectOf(ctx, p, nil, nil)
	if err != nil {
		return nil, err
	}
	return mandates.UnmetFor(live[p.AgentId], subject, showFacts), nil
}

// subjectOf is what a proposal offers the mandates outside an execution:
// its payload, the facts of its newest completed check if they were
// attested (read here unless checks has it), and its action's facts-only
// rule. Actions found are kept in known, when given, for the next call.
func (k *Kernel) subjectOf(ctx context.Context, p Proposal, checks map[uuid.UUID]facts.Check, known map[string]*Action) (mandates.Subject, error) {
	subject := mandates.Subject{Action: p.Action, Risk: p.Risk, Payload: p.Payload}
	cached, read := known[p.Action]
	if !read {
		action, found, err := k.Lookup(ctx, p.Action)
		if err != nil {
			return subject, err
		}
		if found {
			cached = &action
		}
		if known != nil {
			known[p.Action] = cached
		}
	}
	if cached == nil || cached.Facts == nil {
		return subject, nil
	}
	action := *cached
	var err error
	subject.FactsOnly, subject.ClaimFields = action.Facts.FactsOnly, action.Facts.ClaimFields
	if checks == nil {
		if checks, err = k.Facts.Newest(ctx, []uuid.UUID{p.Id}); err != nil {
			return subject, err
		}
	}
	if c, ok := checks[p.Id]; ok && c.Attested() {
		subject.Facts = c.Facts
	}
	return subject, nil
}

// LiveMandates implements agentapi.Host: the mandates that hold now for an agent.
func (k *Kernel) LiveMandates(ctx context.Context) ([]Mandate, error) {
	a, ok := actor.From(ctx)
	if !ok || a.Kind != actor.Agent {
		return nil, errors.New("live mandates: not an agent")
	}
	return k.Mandates.Live(ctx, a.Id)
}

// SpentCount, DeliveryOf and DeliveriesOf implement agentapi.Host.
func (k *Kernel) SpentCount(ctx context.Context, mandateIds []uuid.UUID) (map[uuid.UUID]int64, error) {
	return k.Mandates.SpentFor(ctx, mandateIds)
}

// WithinCount implements agentapi.Host.
func (k *Kernel) WithinCount(ctx context.Context, mandateIds []uuid.UUID) (map[uuid.UUID][]int64, error) {
	return k.Mandates.WithinFor(ctx, mandateIds)
}

func (k *Kernel) DeliveryOf(ctx context.Context, proposalId uuid.UUID) (deliveries.Delivery, bool, error) {
	return k.Deliveries.Get(ctx, proposalId)
}

func (k *Kernel) DeliveriesOf(ctx context.Context, proposalIds []uuid.UUID) (map[uuid.UUID]deliveries.Delivery, error) {
	return k.Deliveries.ByProposals(ctx, proposalIds)
}

// FactsOf implements agentapi.Host: for each proposal of an action with a
// checker, or that was checked, its newest completed check, if any. The
// checks come in two reads, and each action is looked up once.
func (k *Kernel) FactsOf(ctx context.Context, list []Proposal) (map[uuid.UUID]agentapi.Checked, error) {
	ids := make([]uuid.UUID, 0, len(list))
	for _, p := range list {
		if p.Kind == proposals.KindAction {
			ids = append(ids, p.Id)
		}
	}
	newest, err := k.Facts.Newest(ctx, ids)
	if err != nil {
		return nil, err
	}
	checked, err := k.Facts.Checked(ctx, ids)
	if err != nil {
		return nil, err
	}
	// The action's check window, for an action with a checker; zero for
	// one without.
	window := map[string]time.Duration{}
	out := map[uuid.UUID]agentapi.Checked{}
	for _, p := range list {
		if p.Kind != proposals.KindAction {
			continue
		}
		if c, ok := newest[p.Id]; ok {
			out[p.Id] = agentapi.Checked{Newest: &c}
			continue
		}
		within, read := window[p.Action]
		if !read {
			action, found, err := k.Lookup(ctx, p.Action)
			if err != nil {
				return nil, err
			}
			if found && action.Facts != nil && action.Facts.CheckUrl != "" {
				within = action.Facts.CheckWithin
			}
			window[p.Action] = within
		}
		if checked[p.Id] || within > 0 {
			out[p.Id] = agentapi.Checked{CheckingUntil: CheckingUntil(p, within)}
		}
	}
	return out, nil
}

// checkLatency is how long after a check's window it may still be under
// way: the queue's own delay in running its last attempt, and that attempt.
const checkLatency = time.Minute

// CheckingUntil is until when a check of a proposal may still be under way:
// the action's check window from when the proposal was made, and the
// queue's latency. After it, a proposal with no check completed has none
// to come.
func CheckingUntil(p Proposal, within time.Duration) time.Time {
	created, err := time.Parse(time.RFC3339Nano, p.CreatedAt)
	if err != nil || within <= 0 {
		return time.Time{}
	}
	return created.Add(within + checkLatency)
}

// AgentsService, ProposalsService, ActionsOf and Executes implement agentapi.Host.
func (k *Kernel) AgentsService() *agents.Service                  { return k.Agents }
func (k *Kernel) ProposalsService() *proposals.Service            { return k.Proposals }
func (k *Kernel) ActionsOf(ctx context.Context) ([]Action, error) { return k.ListActions(ctx) }
func (k *Kernel) Executes() bool                                  { return k.queue != nil }

// ExecuteArgs is the job that executes a proposal under a mandate.
type ExecuteArgs struct {
	TenantId   uuid.UUID `json:"tenantId"`
	ProposalId uuid.UUID `json:"proposalId"`
}

func (ExecuteArgs) Kind() string { return "mandate.execute_proposal" }

type executeWorker struct {
	river.WorkerDefaults[ExecuteArgs]
	kernel *Kernel
}

func (w *executeWorker) Work(ctx context.Context, job *river.Job[ExecuteArgs]) error {
	return w.kernel.ExecuteJob(ctx, job)
}

// ExecuteJob runs the execution for a job. When the last attempt fails too,
// the failure is written to the chain, so a proposal whose action keeps
// failing is never left pending without a reason.
func (k *Kernel) ExecuteJob(ctx context.Context, job *river.Job[ExecuteArgs]) error {
	err := k.ExecuteProposal(ctx, job.Args.TenantId, job.Args.ProposalId)
	if err != nil && job.Attempt >= job.MaxAttempts {
		slog.ErrorContext(ctx, "execution failed on its last attempt", "proposal", job.Args.ProposalId, "error", err)
		reason := SkipExecutionFailed
		if errors.Is(err, proposals.ErrActionFailed) {
			reason = SkipActionFailed
		}
		// Recorded even when the job's own context has run out. The bound
		// keeps a stuck database from holding the job.
		recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		scoped := actor.AsSystem(recordCtx, job.Args.TenantId)
		if recordErr := k.Proposals.RecordSkip(scoped, job.Args.ProposalId, reason); recordErr != nil {
			return errors.Join(err, recordErr)
		}
	}
	return err
}

// describeWaiting says what a notification about a proposal says: the
// action, its risk, the agent's registered name and why it waits. Nothing
// the agent wrote. False when the proposal no longer waits.
func (k *Kernel) describeWaiting(ctx context.Context, proposalId uuid.UUID) (notifications.Message, bool, error) {
	p, err := k.Proposals.Get(ctx, proposalId)
	if fault.CodeOf(err) == fault.NotFound {
		return notifications.Message{}, false, nil
	}
	// A dry run waits for nobody, and neither does a proposal past its
	// deadline that the sweep has not expired yet: nobody can decide it.
	if err != nil || p.Status != proposals.StatusPending || p.PastDeadline || p.DryRun {
		return notifications.Message{}, false, err
	}
	agent, err := k.Agents.Get(ctx, p.AgentId)
	if err != nil {
		return notifications.Message{}, false, err
	}
	reasons, err := k.WaitReasons(ctx, []Proposal{p})
	if err != nil {
		return notifications.Message{}, false, err
	}
	return notifications.Message{ProposalId: p.Id, Action: p.Action, Risk: p.Risk, Agent: agent.Name, Reason: reasons[p.Id]}, true, nil
}

// WaitReasons implements agentapi.Host: why each pending proposal in list
// waits for a person. That is what the last attempt to execute it recorded,
// or, for one with nothing recorded, what rules it out: a removed action, or
// what keeps it from being a candidate (the empty string when nothing does).
// A proposal that is not pending has no entry. The recorded reasons come in
// one read, and each action is looked up once.
func (k *Kernel) WaitReasons(ctx context.Context, list []Proposal) (map[uuid.UUID]string, error) {
	ids := make([]uuid.UUID, 0, len(list))
	for _, p := range list {
		if p.Status == proposals.StatusPending {
			ids = append(ids, p.Id)
		}
	}
	reasons, err := k.Proposals.SkipReasons(ctx, ids)
	if err != nil {
		return nil, err
	}
	type lookup struct {
		action Action
		found  bool
	}
	actionsByKey := map[string]lookup{}
	for _, p := range list {
		// A record of no action waits only for a verdict: it has nothing
		// to be skipped.
		if p.Status != proposals.StatusPending || p.Kind == proposals.KindNoAction {
			continue
		}
		known, cached := actionsByKey[p.Action]
		if !cached {
			action, found, err := k.Lookup(ctx, p.Action)
			if err != nil {
				return nil, err
			}
			known = lookup{action, found}
			actionsByKey[p.Action] = known
		}
		// An action disconnected since says more than what an execution
		// recorded before: a person can now only reject.
		if known.found && known.action.NotConnected && !p.DryRun {
			reasons[p.Id] = proposals.SkipNotConnected
			continue
		}
		if _, recorded := reasons[p.Id]; !recorded {
			reasons[p.Id] = proposals.WaitReason(known.action, known.found, p)
		}
	}
	return reasons, nil
}

// checkFacts queues the check of a proposal of an action that declares
// facts, in the transaction that stores it. An action with no checker has
// nothing to ask: its execution is queued at once, and finds the facts
// missing.
func (k *Kernel) checkFacts(ctx context.Context, tx pgx.Tx, proposal Proposal, action Action) error {
	if action.Facts.CheckUrl == "" {
		if proposals.Candidate(action, proposal) {
			return k.enqueueExecution(ctx, tx, proposal.Id)
		}
		return nil
	}
	return k.Facts.Enqueue(ctx, tx, proposal.Id, proposal.Action)
}

// afterCheck follows a check that ended, in the transaction that stores
// it: the execution is queued for a proposal that still waits and is a
// candidate. One that is not was left to a person when it was made.
func (k *Kernel) afterCheck(ctx context.Context, tx pgx.Tx, proposalId uuid.UUID) error {
	if k.queue == nil {
		return nil
	}
	p, found, err := k.Proposals.GetIn(ctx, tx, proposalId)
	if err != nil || !found || p.Status != proposals.StatusPending {
		return err
	}
	action, found, err := k.LookupIn(ctx, tx, p.Action)
	if err != nil || !found || !proposals.Candidate(action, p) {
		return err
	}
	return k.enqueueExecution(ctx, tx, proposalId)
}

// CheckFacts asks the checker of a proposal's action for its facts now,
// once, as the system, and stores what it answered. A host that runs the
// kernel without a queue calls it before ExecuteProposal: without it, a
// proposal of an action that declares facts always waits with
// facts_missing. It returns the check, and false when none was made: the
// proposal no longer waits, its action has no checker, or there is no
// signing key.
func (k *Kernel) CheckFacts(ctx context.Context, tenantId, proposalId uuid.UUID) (facts.Check, bool, error) {
	return k.Facts.Check(ctx, tenantId, proposalId)
}

// enqueueExecution queues the execution in the transaction that stores the
// proposal, so the two are committed or rolled back together.
func (k *Kernel) enqueueExecution(ctx context.Context, tx pgx.Tx, proposalId uuid.UUID) error {
	tenantId, ok := actor.TenantFrom(ctx)
	if !ok {
		return errors.New("enqueue execution: no tenant in context")
	}
	return k.queue.InsertTx(ctx, tx, ExecuteArgs{TenantId: tenantId, ProposalId: proposalId},
		&river.InsertOpts{UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: jobs.InFlight}})
}

// SweepInterval is how often the sweep looks for work that is due.
const SweepInterval = time.Minute

// SweepArgs is the periodic job that finds the tenants with work due, such
// as proposals past their deadline. River runs it on its leader only.
type SweepArgs struct{}

func (SweepArgs) Kind() string { return "mandate.sweep" }

type sweepWorker struct {
	river.WorkerDefaults[SweepArgs]
	kernel *Kernel
}

func (w *sweepWorker) Work(ctx context.Context, _ *river.Job[SweepArgs]) error {
	tenantIds, err := w.kernel.tenantsWithDueWork(ctx)
	if err != nil {
		return err
	}
	for _, tenantId := range tenantIds {
		// One job per tenant at a time: a tenant already being swept is
		// not queued twice.
		if err := w.kernel.queue.Insert(ctx, SweepTenantArgs{TenantId: tenantId},
			&river.InsertOpts{UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: jobs.InFlight}}); err != nil {
			return err
		}
	}
	return nil
}

// SweepTenantArgs does the due work of one tenant, as the system.
type SweepTenantArgs struct {
	TenantId uuid.UUID `json:"tenantId"`
}

func (SweepTenantArgs) Kind() string { return "mandate.sweep_tenant" }

type sweepTenantWorker struct {
	river.WorkerDefaults[SweepTenantArgs]
	kernel *Kernel
}

func (w *sweepTenantWorker) Work(ctx context.Context, job *river.Job[SweepTenantArgs]) error {
	scoped := actor.AsSystem(ctx, job.Args.TenantId)
	if _, err := w.kernel.Proposals.ExpireDue(scoped); err != nil {
		return err
	}
	_, err := w.kernel.Deliveries.FinishDue(scoped)
	return err
}

// ExpireDue expires, in every tenant, the waiting proposals past their
// deadline, and returns how many. The sweep does this every minute; a host
// that runs the kernel without a queue calls it, and FinishDue, itself. A
// tenant that fails does not keep the others from being swept; every
// tenant's failure is returned, joined, with its tenant id.
func (k *Kernel) ExpireDue(ctx context.Context) (int, error) {
	return k.forDueTenants(ctx, k.Proposals.ExpireDue)
}

// FinishDue, in every tenant, closes delivery attempts left open by a crash
// and finishes the deliveries past the last moment an attempt may open,
// and returns how many it finished.
func (k *Kernel) FinishDue(ctx context.Context) (int, error) {
	return k.forDueTenants(ctx, k.Deliveries.FinishDue)
}

func (k *Kernel) forDueTenants(ctx context.Context, do func(context.Context) (int, error)) (int, error) {
	tenantIds, err := k.tenantsWithDueWork(ctx)
	if err != nil {
		return 0, err
	}
	return forEachTenant(ctx, tenantIds, do)
}

// forEachTenant runs do for every tenant, as the system scoped to it, and
// returns the total and every tenant's failure. A tenant that fails does not
// keep the ones after it from being swept, as one job per tenant does not
// on the queue.
func forEachTenant(ctx context.Context, tenantIds []uuid.UUID, do func(context.Context) (int, error)) (int, error) {
	total := 0
	var errs []error
	for _, tenantId := range tenantIds {
		n, err := do(actor.AsSystem(ctx, tenantId))
		total += n
		if err != nil {
			errs = append(errs, fmt.Errorf("tenant %s: %w", tenantId, err))
		}
	}
	return total, errors.Join(errs...)
}

// tenantsWithDueWork lists the tenants the sweep must visit. The database
// function returns ids only, across tenants, for the system to scope itself
// to each.
func (k *Kernel) tenantsWithDueWork(ctx context.Context) ([]uuid.UUID, error) {
	rows, err := k.pool.Query(ctx, `SELECT mandate.tenants_with_due_work()`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// ExportOptions says what an export of decisions holds.
type ExportOptions struct {
	DryRuns proposals.DryRuns
	// WithAccount adds the agent's rationale and evidence, its own prose.
	WithAccount bool
	// NoActions adds the records of no action among the dry runs asked
	// for.
	NoActions bool
	// WithSignatures adds the exact bytes each checker signed, and its
	// signature, so the facts can be verified without pgmandate.
	WithSignatures bool
}

// ExportDecisions is the record an evaluation reads: each proposal with its
// verdict, who wrote it, and for one that waits, why and what in its
// payload stood in the way of each mandate's condition.
func (k *Kernel) ExportDecisions(ctx context.Context, opts ExportOptions) ([]proposals.Exported, error) {
	list, verdicts, err := k.Proposals.ForExport(ctx, opts.DryRuns, opts.NoActions)
	if err != nil {
		return nil, err
	}
	reasons, err := k.WaitReasons(ctx, list)
	if err != nil {
		return nil, err
	}
	// Why each dry run that ended waiting waited, as recorded, whatever
	// became of it: a verdict sets a waiting dry run aside, and the rows a
	// rule is set against are exactly those.
	var waitedIds []uuid.UUID
	for _, p := range list {
		if p.DryRun && p.Status != proposals.StatusWouldAllow {
			waitedIds = append(waitedIds, p.Id)
		}
	}
	waited, err := k.Proposals.SkipReasons(ctx, waitedIds)
	if err != nil {
		return nil, err
	}
	// Which are earlier attempts at their case, over the whole record, so a
	// reader can keep the latest attempt of each.
	earlier, err := k.Proposals.EarlierAttempts(ctx, list)
	if err != nil {
		return nil, err
	}
	still := func(p proposals.Proposal) bool { return p.Status == proposals.StatusPending && !p.PastDeadline }
	// The mandates of each agent whose proposal a condition held back, read
	// once for all its proposals.
	var unmetAgents []uuid.UUID
	for _, p := range list {
		if (still(p) && mandates.Explained(reasons[p.Id])) || mandates.Explained(waited[p.Id]) {
			unmetAgents = append(unmetAgents, p.AgentId)
		}
	}
	live, err := k.Mandates.LiveForAgents(ctx, unmetAgents)
	if err != nil {
		return nil, err
	}
	// Each proposal's facts, whatever else held it: its newest completed
	// check, read once for all, and the pairs of its action as it is now.
	ids := make([]uuid.UUID, 0, len(list))
	for _, p := range list {
		if p.Kind == proposals.KindAction {
			ids = append(ids, p.Id)
		}
	}
	checks, err := k.Facts.Newest(ctx, ids)
	if err != nil {
		return nil, err
	}
	pairs := map[string][]mandates.Pair{}
	known := map[string]*Action{}
	for _, p := range list {
		if _, checked := checks[p.Id]; !checked {
			continue
		}
		if _, read := pairs[p.Action]; read {
			continue
		}
		action, found, err := k.Lookup(ctx, p.Action)
		if err != nil {
			return nil, err
		}
		pairs[p.Action] = nil
		if found && action.Facts != nil {
			pairs[p.Action] = action.Facts.Pairs
		}
	}
	out := make([]proposals.Exported, 0, len(list))
	for _, p := range list {
		e := proposals.NewExported(p, verdicts[p.Id], opts.WithAccount)
		if latest, ok := earlier[p.Id]; ok {
			e.EarlierAttempt, e.LatestAttempt = true, &latest
		}
		// Only one that still waits has a reason: past its deadline it reads
		// as expired.
		if reason := reasons[p.Id]; reason != "" && still(p) {
			e.Skipped = reason
		}
		e.Waited = waited[p.Id]
		if mandates.Explained(e.Skipped) || mandates.Explained(e.Waited) {
			subject, err := k.subjectOf(ctx, p, checks, known)
			if err != nil {
				return nil, err
			}
			e.Unmet = mandates.UnmetFor(live[p.AgentId], subject, true)
		}
		if check, checked := checks[p.Id]; checked {
			e.Facts = proposals.NewExportedFacts(check, p, pairs[p.Action], opts.WithSignatures)
		}
		out = append(out, e)
	}
	return out, nil
}

// TryWindow bounds the record a draft is tried against by when the
// proposals were made: from Since, before Until. Nil leaves an end open.
type TryWindow struct {
	Since, Until *time.Time
	// EveryAttempt judges every proposal in the window. Without it, only
	// the latest attempt at each case within the window is judged, and the
	// earlier ones are counted apart (docs/design-try-second-round.md, 2).
	EveryAttempt bool
}

// CheckCondition checks a condition as a grant of these actions would, and
// returns what a grant would refuse in it, "" when it would take it. Only
// the condition's own refusal is returned as text: one about the actions is
// an error, as it is for a grant. It reads no proposal and writes nothing.
func (k *Kernel) CheckCondition(ctx context.Context, actions []string, condition string) (string, error) {
	if a, ok := actor.From(ctx); !ok || a.Kind != actor.Person {
		return "", fault.New(fault.PermissionDenied, "only a person checks a condition")
	}
	if _, ok := actor.TenantFrom(ctx); !ok {
		return "", fault.New(fault.InvalidArgument, "no tenant in scope")
	}
	draft := mandates.Draft{Actions: actions, MaxRisk: mandates.RiskLow, BudgetCount: 1}
	// The terms other than the condition are checked first, on their own,
	// so a refusal of them is never taken for one of the condition.
	if _, err := k.Mandates.CheckDraft(ctx, draft); err != nil {
		return "", err
	}
	draft.Condition = condition
	_, err := k.Mandates.CheckDraft(ctx, draft)
	if err != nil && fault.CodeOf(err) == fault.InvalidArgument {
		return fault.Message(err), nil
	}
	return "", err
}

// TryMandate tries a draft mandate against the proposals already made, as
// docs/design-trying.md sets out: what it would have allowed, what it would
// have left to a person and why, and how that compares with what people
// decided. The draft is checked as a grant is. Any person of the tenant
// may; nothing is granted and nothing is written.
func (k *Kernel) TryMandate(ctx context.Context, draft mandates.Draft, window TryWindow) (proposals.TryResult, error) {
	if a, ok := actor.From(ctx); !ok || a.Kind != actor.Person {
		return proposals.TryResult{}, fault.New(fault.PermissionDenied, "only a person tries a mandate")
	}
	if _, ok := actor.TenantFrom(ctx); !ok {
		return proposals.TryResult{}, fault.New(fault.InvalidArgument, "no tenant in scope")
	}
	if window.Since != nil && window.Until != nil && !window.Until.After(*window.Since) {
		return proposals.TryResult{}, fault.New(fault.InvalidArgument, "the window must end after it starts")
	}
	// The draft is checked in the try's own snapshot: an agent revoked or a
	// schema changed meanwhile is either seen by both or by neither.
	return k.Proposals.Try(ctx, proposals.TryInput{
		AgentId: draft.AgentId, Actions: draft.Actions, MaxRisk: draft.MaxRisk, BudgetCount: draft.BudgetCount, AtMost: draft.AtMost,
		Since: window.Since, Until: window.Until, EveryAttempt: window.EveryAttempt,
		Check: func(ctx context.Context, tx pgx.Tx) (json.RawMessage, error) {
			return k.Mandates.CheckDraftIn(ctx, tx, draft)
		},
	})
}
