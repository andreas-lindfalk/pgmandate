package proposals

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/andreas-lindfalk/pgmandate/modules/facts"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals/internal/repo"
	"github.com/andreas-lindfalk/pgmandate/pkg/actor"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// TryInput is a draft mandate, already checked as a grant is, and the
// window of the record it is tried against (docs/design-trying.md).
type TryInput struct {
	// AgentId nil means every agent of the tenant.
	AgentId     *uuid.UUID
	Actions     []string
	MaxRisk     string
	BudgetCount int64
	// AtMost are the draft's bounds within rolling windows, as a grant's.
	AtMost []mandates.AtMost
	// Plan is the condition compiled, or nil for none.
	Plan json.RawMessage
	// Since and Until bound when the proposals were made, from Since and
	// before Until; nil leaves that end open.
	Since, Until *time.Time
	// EveryAttempt judges every proposal. Without it, a proposal the agent
	// made a later attempt at the case after, within the window, is set
	// aside as an earlier attempt (docs/design-try-second-round.md, 2).
	EveryAttempt bool
	// Check, when set, checks the draft inside the try's own read
	// transaction and returns its condition compiled, which then replaces
	// Plan: the draft is checked against the same snapshot the record is
	// read from.
	Check func(ctx context.Context, tx pgx.Tx) (json.RawMessage, error)
}

// TriedProposal is one proposal as the draft would have judged it.
type TriedProposal struct {
	Id      uuid.UUID
	AgentId uuid.UUID
	Action  string
	// CaseRef is the case the agent named, empty for none.
	CaseRef    string
	Title      string
	Risk       string
	Status     string
	DryRun     bool
	ProposedAt time.Time
	Allowed    bool
	// Reason is why the draft would have left it to a person, a skip reason
	// as an execution writes it; empty when allowed.
	Reason string
	// Unmet, for a proposal left with condition_not_met, are the
	// comparisons that stood in the way, as the service's evaluator names
	// them. Empty when that evaluator found the condition to hold where the
	// database did not, which the differential tests rule out: the
	// proposal is then counted under the condition as a whole.
	Unmet []mandates.UnmetTerm
	// Verdict and VerdictReason are the person's, empty when nobody gave one.
	Verdict       string
	VerdictReason string
	// EditAllowed says, for an edit, whether the draft would have allowed
	// the payload the person approved, budget aside; nil when no such
	// payload is kept, or when the action declares facts: the payload a
	// person approved was never checked, so the answer is unknown.
	EditAllowed *bool
	// Windowed says it was judged against a rolling window: an "at most"
	// of the draft, or its action's cap per key.
	Windowed bool
	// FactsKeyRemoved says its facts were signed by a key the action no
	// longer trusts. It is judged on them all the same: a key rotation is
	// not a reason a rule would have refused.
	FactsKeyRemoved bool
	// FactsAsOf says it was judged on facts as of a time the agent chose,
	// for a replay.
	FactsAsOf bool
	// FactsFromReplica says it is a dry run of an action that requires facts
	// from the system of record, judged on a replica's facts: a live
	// proposal on them would have waited with facts_not_from_record.
	FactsFromReplica bool
}

// TryCounts counts proposals by the person's verdict.
type TryCounts struct {
	Approve, Edit, Reject, None int64
}

func (c *TryCounts) add(verdict string) {
	switch verdict {
	case VerdictApprove:
		c.Approve++
	case VerdictEdit:
		c.Edit++
	case VerdictReject:
		c.Reject++
	default:
		c.None++
	}
}

// TryList is at most TryListLimit proposals, newest first, and how many
// there were in all.
type TryList struct {
	Total     int64
	Proposals []TriedProposal
}

// TryListLimit is how many proposals a list of a try holds.
const TryListLimit = 200

// add keeps the newest TryListLimit, given proposals oldest first.
func (l *TryList) add(p TriedProposal) {
	l.Total++
	l.Proposals = append(l.Proposals, p)
	if len(l.Proposals) > TryListLimit {
		l.Proposals = l.Proposals[1:]
	}
}

// TryTerm counts one comparison of the draft's condition over the
// proposals it stood in the way of (docs/design-try-second-round.md, 3).
type TryTerm struct {
	// Text is the comparison as the condition writes it.
	Text string
	// Failed counts the proposals it did not hold for; Alone, those of them
	// that would have met the condition had it alone held; Unknown, those
	// where it could not be compared, a field missing or of another type;
	// Approved, those a person approved unedited.
	Failed, Alone, Unknown, Approved int64
}

// TryNoActions is the records of no action in the try's part of the
// record (docs/design-try-second-round.md, 4).
type TryNoActions struct {
	// Records counts them all; Considered, those that considered an action
	// the draft covers; Agreed and Rejected, those of Considered a person
	// agreed with or rejected.
	Records, Considered, Agreed, Rejected int64
}

// TryAside is what a try reads and does not judge: records of no action,
// and earlier attempts at a case.
type TryAside struct {
	// Missed counts records of no action a person rejected naming an
	// action the draft covers, latest attempts only unless every attempt
	// is judged.
	Missed    int64
	NoActions TryNoActions
	// EarlierAttempts counts the proposals set aside as earlier attempts,
	// and EarlierObjected those of them a person rejected or edited.
	EarlierAttempts, EarlierObjected int64
	// EarlierMissed counts the records of no action set aside as earlier
	// attempts that a person rejected naming an action the draft covers.
	EarlierMissed int64
}

// TryResult is what a draft would have done to the record.
type TryResult struct {
	Judged, Allowed, Left int64
	// LeftByReason counts what was left to a person by reason.
	LeftByReason     map[string]int64
	AllowedByVerdict TryCounts
	LeftByVerdict    TryCounts
	// Objected: allowed, and a person rejected or edited.
	Objected TryList
	// Passed: left to a person, and a person approved unedited.
	Passed         TryList
	PassedByReason map[string]int64
	// Missed counts records of no action a person rejected naming an
	// action the draft covers, and NoActions the records of no action in
	// all: latest attempts only unless every attempt is judged, as the
	// proposals are. EarlierMissed counts the misses set aside.
	Missed    int64
	NoActions TryNoActions
	// EarlierAttempts counts the proposals not judged because the agent
	// made a later attempt at their case within the window, and
	// EarlierObjected those of them a person rejected or edited: an agent
	// that reused a case reference would take a rejection out of the
	// figures, and this keeps it in sight. EarlierMissed does the same for
	// a record of no action a person rejected naming an action the draft
	// covers, set aside by a later attempt, which may or may not have
	// corrected it. All zero with every attempt.
	EarlierAttempts, EarlierObjected, EarlierMissed int64
	// Terms counts the comparisons that stood in the way of the proposals
	// left with condition_not_met, the most failed first, and
	// ConditionWhole those of them where the service's evaluator named
	// none: counted under the condition as a whole.
	Terms          []TryTerm
	ConditionWhole int64
	// WithoutFacts counts the proposals of an action that declares facts
	// with none attested by their first completed check (made before
	// checks, or their check failed or was refused): left with
	// facts_missing, and not measured. FactsKeyRemoved counts those judged
	// on facts signed by a key since removed.
	WithoutFacts    int64
	FactsKeyRemoved int64
	// AsOfJudged counts the proposals judged on facts as of a time the
	// agent chose, and AsOfAllowed those of them allowed: the figures rest
	// on that time being the case's own.
	AsOfJudged, AsOfAllowed int64
	// Windowed counts the proposals judged against a rolling window: an
	// "at most" of the draft, or the cap per key of their action. Their
	// figures rest on when each proposal was made, so a replay of past
	// cases counts when it was replayed, and on this try's part of the
	// record alone: the count starts empty where the try's window starts,
	// and what other agents had carried out for a key is not in it when
	// the draft names one agent.
	Windowed int64
	// ReplicaJudged counts the dry runs of actions that require facts from
	// the system of record judged on a replica's facts, and ReplicaAllowed
	// those of them allowed: live, they would have waited.
	ReplicaJudged, ReplicaAllowed int64
}

// tryPageSize is how many proposals a try reads at a time.
var tryPageSize int32 = 1000

// tryConcurrency is the most tries that run at once on one server, one per
// tenant, and tryTimeout how long one may take. A try holds a connection
// and a snapshot for as long as it reads; on 100,000 proposals it takes
// about a second. The timeout is under the server's write timeout (90
// seconds), so a try that runs out is answered with why, not cut off.
var (
	tryConcurrency = 4
	tryTimeout     = 75 * time.Second
)

// tryPlaces is how many tries may run at once on a pool: a quarter of its
// connections, at least one and at most tryConcurrency, so tries never take
// the connections agents, people and the job queue need. A pool of four,
// as on a small machine, allows one.
func tryPlaces(pool *pgxpool.Pool) int {
	if pool == nil {
		return 1
	}
	return min(tryConcurrency, max(1, int(pool.Config().MaxConns)/4))
}

// errTryTimeout is why a try's context ends when it ran for tryTimeout,
// told apart from a caller's own deadline.
var errTryTimeout = errors.New("the try ran out of time")

// takeTryPlace takes the tenant's place, and one of the server's, or says
// why it cannot; the function it returns gives both back.
func (s *Service) takeTryPlace(tenantId uuid.UUID) (func(), error) {
	s.triesMu.Lock()
	defer s.triesMu.Unlock()
	if s.trying[tenantId] {
		return nil, fault.New(fault.RateLimited, "a try is already running for this tenant: wait for it to finish")
	}
	select {
	case s.tries <- struct{}{}:
	default:
		return nil, fault.New(fault.RateLimited, "other tries are running on this server: try again in a moment")
	}
	s.trying[tenantId] = true
	return func() {
		s.triesMu.Lock()
		defer s.triesMu.Unlock()
		delete(s.trying, tenantId)
		<-s.tries
	}, nil
}

// Try judges every proposal of the record the draft covers as an execution
// would have, had the draft been granted when the proposal was made and
// been the only mandate, and sets that against what people decided. Any
// person of the tenant may; it reads one snapshot and writes nothing.
func (s *Service) Try(ctx context.Context, input TryInput) (TryResult, error) {
	result := TryResult{LeftByReason: map[string]int64{}, PassedByReason: map[string]int64{}}
	terms := map[string]*TryTerm{}
	aside, err := s.TryEach(ctx, input, func(tried TriedProposal) error {
		result.Judged++
		if tried.Reason == mandates.SkipConditionUnmet {
			if len(tried.Unmet) == 0 {
				result.ConditionWhole++
			}
			for _, u := range tried.Unmet {
				term, ok := terms[u.Text]
				if !ok {
					term = &TryTerm{Text: u.Text}
					terms[u.Text] = term
				}
				term.Failed++
				if u.Alone {
					term.Alone++
				}
				if u.Unknown {
					term.Unknown++
				}
				if tried.Verdict == VerdictApprove {
					term.Approved++
				}
			}
		}
		if tried.Reason == SkipFactsMissing {
			result.WithoutFacts++
		}
		if tried.FactsKeyRemoved {
			result.FactsKeyRemoved++
		}
		if tried.Windowed {
			result.Windowed++
		}
		if tried.FactsAsOf {
			result.AsOfJudged++
			if tried.Allowed {
				result.AsOfAllowed++
			}
		}
		if tried.FactsFromReplica {
			result.ReplicaJudged++
			if tried.Allowed {
				result.ReplicaAllowed++
			}
		}
		if tried.Allowed {
			result.Allowed++
			result.AllowedByVerdict.add(tried.Verdict)
			if tried.Verdict == VerdictReject || tried.Verdict == VerdictEdit {
				result.Objected.add(tried)
			}
			return nil
		}
		result.Left++
		result.LeftByReason[tried.Reason]++
		result.LeftByVerdict.add(tried.Verdict)
		if tried.Verdict == VerdictApprove {
			result.PassedByReason[tried.Reason]++
			result.Passed.add(tried)
		}
		return nil
	})
	if err != nil {
		return TryResult{}, err
	}
	result.Missed, result.NoActions = aside.Missed, aside.NoActions
	result.EarlierAttempts, result.EarlierObjected, result.EarlierMissed = aside.EarlierAttempts, aside.EarlierObjected, aside.EarlierMissed
	for _, term := range terms {
		result.Terms = append(result.Terms, *term)
	}
	// The comparison most in the way first, then those enough alone.
	slices.SortFunc(result.Terms, func(a, b TryTerm) int {
		return cmp.Or(cmp.Compare(b.Failed, a.Failed), cmp.Compare(b.Alone, a.Alone), cmp.Compare(a.Text, b.Text))
	})
	newestFirst(result.Objected.Proposals)
	newestFirst(result.Passed.Proposals)
	return result, nil
}

// TryEach is Try one proposal at a time: it calls fn with each proposal the
// draft covers, as the draft would have judged it, in the order proposed,
// and returns what it read and did not judge: the records of no action,
// and the earlier attempts it set aside.
//
// The gate is the one Execute runs, with the actions as they are now; the
// database answers the risk limit and the condition with the functions an
// execution uses; the budget is counted per UTC calendar month in the order
// the proposals were made, every proposal counting, dry run or not.
func (s *Service) TryEach(ctx context.Context, input TryInput, fn func(TriedProposal) error) (TryAside, error) {
	a, ok := actor.From(ctx)
	if !ok || a.Kind != actor.Person {
		return TryAside{}, fault.New(fault.PermissionDenied, "only a person tries a mandate")
	}
	tenantId, ok := actor.TenantFrom(ctx)
	if !ok {
		return TryAside{}, fault.New(fault.InvalidArgument, "no tenant in scope")
	}
	giveBack, err := s.takeTryPlace(tenantId)
	if err != nil {
		return TryAside{}, err
	}
	defer giveBack()
	ctx, cancel := context.WithTimeoutCause(ctx, tryTimeout, errTryTimeout)
	defer cancel()
	type found struct {
		action Action
		ok     bool
	}
	actionsSeen := map[string]found{}
	spent := map[time.Time]int64{}
	// What the draft would have allowed, by when each was made, for its
	// "at most"; and what was carried out per action and key, for a cap.
	allowedAt := make([]tryWindow, len(input.AtMost))
	carried := map[string]*tryWindow{}
	var aside TryAside
	err = db.InReadTx(ctx, s.pool, func(tx pgx.Tx) error {
		if input.Check != nil {
			plan, err := input.Check(ctx, tx)
			if err != nil {
				return err
			}
			input.Plan = plan
		}
		// The comparisons that stood in the way are named by the service's
		// evaluator, which the differential tests hold to the database's.
		var terms *mandates.TermReader
		if input.Plan != nil {
			var plan mandates.Plan
			if err := json.Unmarshal(input.Plan, &plan); err != nil {
				return err
			}
			terms = mandates.NewTermReader(plan)
		}
		q := repo.New(tx)
		noActions, err := q.TryNoActions(ctx, repo.TryNoActionsParams{
			AgentId: input.AgentId, Actions: input.Actions, Since: input.Since, Until: input.Until, EveryAttempt: input.EveryAttempt,
		})
		if err != nil {
			return err
		}
		aside.Missed, aside.EarlierMissed = noActions.Missed, noActions.EarlierMissed
		aside.NoActions = TryNoActions{
			Records: noActions.Records, Considered: noActions.Considered, Agreed: noActions.Agreed, Rejected: noActions.Rejected,
		}
		// Before every proposal: no row is made before the epoch.
		afterAt, afterId := time.Unix(0, 0).UTC(), uuid.Nil
		for {
			rows, err := q.TryPage(ctx, repo.TryPageParams{
				MaxRisk: input.MaxRisk, Plan: input.Plan, AgentId: input.AgentId, Actions: input.Actions,
				Since: input.Since, Until: input.Until, AfterAt: afterAt, AfterId: afterId, PageSize: tryPageSize,
				EveryAttempt: input.EveryAttempt,
			})
			if err != nil {
				return err
			}
			for _, row := range rows {
				seen, ok := actionsSeen[row.Action]
				if !ok {
					action, present, err := s.actions.LookupIn(ctx, tx, row.Action)
					if err != nil {
						return err
					}
					seen = found{action, present}
					actionsSeen[row.Action] = seen
				}
				// What the draft leaves and a person in fact approved was
				// carried out all the same, and counts for its key from
				// when it was decided, under the key approved. So does an
				// earlier attempt that was carried out, by a person or by a
				// mandate: the try does not judge it, but it happened, and
				// a live execution of the later attempt would count it.
				carriedForKey := func(executedToo bool) {
					done := row.Status == StatusApproved || executedToo && row.Status == StatusExecuted
					if done && row.DecidedAt != nil && seen.ok && seen.action.PerKey != nil &&
						row.DecidedKey != "" && row.KeyField == seen.action.KeyField {
						capOf(carried, row.Action, row.KeyField, row.DecidedKey).add(*row.DecidedAt)
					}
				}
				if row.EarlierAttempt {
					aside.EarlierAttempts++
					if v := deref(row.Verdict); v == VerdictReject || v == VerdictEdit {
						aside.EarlierObjected++
					}
					carriedForKey(true)
					continue
				}
				tried := TriedProposal{
					Id: row.Id, AgentId: row.AgentId, Action: row.Action, CaseRef: row.CaseRef, Title: row.Title, Risk: row.Risk,
					Status: row.Status, DryRun: row.DryRun, ProposedAt: row.CreatedAt,
					Verdict: deref(row.Verdict), VerdictReason: deref(row.VerdictReason),
				}
				proposal := Proposal{
					Id: row.Id, AgentId: row.AgentId, Action: row.Action, Risk: row.Risk, Flags: row.Flags,
					Payload: row.ProposedPayload, DryRun: row.DryRun, Kind: row.Kind, AsOf: row.AsOf,
				}
				hasFacts := seen.ok && seen.action.Facts != nil
				if row.ApprovedPayload != nil && !hasFacts {
					holds, _ := row.EditConditionHolds.(bool)
					allowed := holds && editPasses(seen.action, seen.ok, proposal, row.ApprovedPayload, input.MaxRisk)
					tried.EditAllowed = &allowed
				}
				// The facts a mandate deciding at the time had: those of the
				// first completed check, which the execution followed.
				var check *facts.Check
				if row.FirstCheckOutcome != "" {
					check = &facts.Check{
						Outcome: row.FirstCheckOutcome, Facts: row.FirstCheckFacts, KeyId: deref(row.FirstCheckKeyId),
						PayloadSha256: row.FirstCheckPayloadSha256, AsOf: row.FirstCheckAsOf, Source: row.FirstCheckSource,
					}
				}
				// The order of an execution: the gate, the facts, then the
				// mandates (the risk, the condition, the budget).
				period, _ := mandates.Period(row.CreatedAt)
				reason := executionGate(seen.action, seen.ok, proposal)
				if reason == "" && hasFacts {
					reason = factsReason(seen.action, proposal, factsSeen{check: check, forTry: true})
					tried.FactsKeyRemoved = reason != SkipFactsMissing && !slices.Contains(seen.action.Facts.KeyIds, check.KeyId)
					tried.FactsAsOf = reason != SkipFactsMissing && check.AsOf != nil
					tried.FactsFromReplica = reason != SkipFactsMissing && proposal.DryRun && seen.action.Facts.FromRecord && check.Source != sign.SourceSystemOfRecord
				}
				switch {
				case reason != "":
					tried.Reason = reason
				case !row.RiskAllowed:
					tried.Reason = mandates.SkipRiskAbove
				case !row.ConditionHolds:
					tried.Reason = mandates.SkipConditionUnmet
					if terms != nil {
						// The facts the database read: those attested, for an
						// action that declares facts now.
						var attested json.RawMessage
						if hasFacts && check != nil && check.Outcome == facts.OutcomeAttested {
							attested = check.Facts
						}
						if holds, unmet := terms.Unmet(row.Action, row.ProposedPayload, attested); !holds {
							tried.Unmet = unmet
						}
					}
				case spent[period] >= input.BudgetCount:
					tried.Reason = mandates.SkipBudgetSpent
				default:
					// As an execution: the draft's windows after its month,
					// and the action's cap per key last.
					tried.Windowed = len(input.AtMost) > 0 || seen.action.PerKey != nil
					tried.Reason = tryWindows(input.AtMost, allowedAt, row.CreatedAt)
					if tried.Reason == "" {
						tried.Reason = tryCap(seen.action, carried, row.Action, row.KeyField, row.ProposedKey, row.CreatedAt)
					}
					if tried.Reason == "" {
						tried.Allowed = true
						spent[period]++
						for i := range allowedAt {
							allowedAt[i].add(row.CreatedAt)
						}
						if seen.action.PerKey != nil {
							capOf(carried, row.Action, row.KeyField, row.ProposedKey).add(row.CreatedAt)
						}
					}
				}
				if !tried.Allowed {
					carriedForKey(false)
				}
				if err := fn(tried); err != nil {
					return err
				}
			}
			if len(rows) < int(tryPageSize) {
				return nil
			}
			last := rows[len(rows)-1]
			afterAt, afterId = last.CreatedAt, last.Id
		}
	})
	if err != nil {
		if errors.Is(context.Cause(ctx), errTryTimeout) {
			return TryAside{}, fault.New(fault.FailedPrecondition, "the try took longer than "+tryTimeout.String()+": narrow it to one agent or a window")
		}
		return TryAside{}, fault.FromDb(err)
	}
	return aside, nil
}

// editPasses says whether the payload a person approved with an edit would
// pass what an execution checks before the budget, given that the condition
// holds for it (the database's answer): the gate, with the risk an approval
// with that edit takes, the higher of the proposal's and the action's for
// the payload, and the draft's risk limit.
func editPasses(action Action, found bool, proposal Proposal, approved json.RawMessage, maxRisk string) bool {
	edited := proposal
	edited.Payload = approved
	if found {
		if current := currentRisk(action, approved); mandates.RiskRank(current) > mandates.RiskRank(edited.Risk) {
			edited.Risk = current
		}
	}
	return executionGate(action, found, edited) == "" && mandates.RiskRank(edited.Risk) <= mandates.RiskRank(maxRisk)
}

func newestFirst(list []TriedProposal) {
	for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
		list[i], list[j] = list[j], list[i]
	}
}

// tryWindow is the times of what counts within a rolling window, for a
// try: what a draft would have allowed, or what was carried out for a key.
type tryWindow struct {
	at []time.Time
}

func (w *tryWindow) add(at time.Time) { w.at = append(w.at, at) }

// within counts the times in the window that ends at now, now included,
// and forgets those before it. The proposals are judged in the order made,
// so no later one reaches back before this window's start; a person's
// approval is added with the time it was decided, which may lie ahead, and
// counts once the proposals judged have reached it.
func (w *tryWindow) within(now time.Time, window time.Duration) int64 {
	from := now.Add(-window)
	kept := w.at[:0]
	var n int64
	for _, at := range w.at {
		if !at.After(from) {
			continue
		}
		kept = append(kept, at)
		if !at.After(now) {
			n++
		}
	}
	w.at = kept
	return n
}

// tryWindows says whether a draft's "at most" leave room for a proposal
// made at the time: limit_reached when one does not.
func tryWindows(atMost []mandates.AtMost, allowedAt []tryWindow, at time.Time) string {
	reason := ""
	for i, a := range atMost {
		if allowedAt[i].within(at, a.Window()) >= a.Count {
			reason = mandates.SkipLimitReached
		}
	}
	return reason
}

// capOf is the window of what was carried out of an action for a key.
func capOf(carried map[string]*tryWindow, action, field, key string) *tryWindow {
	name := action + "\x00" + field + "\x00" + key
	w, ok := carried[name]
	if !ok {
		w = &tryWindow{}
		carried[name] = w
	}
	return w
}

// tryCap holds a proposal to its action's cap per key as it is now, as an
// execution does: key_missing without the action's key, key_limit_reached
// when the cap's number was carried out for it within the window.
func tryCap(action Action, carried map[string]*tryWindow, key, field, proposedKey string, at time.Time) string {
	if action.PerKey == nil {
		return ""
	}
	if proposedKey == "" || field != action.KeyField {
		return SkipKeyMissing
	}
	if capOf(carried, key, field, proposedKey).within(at, action.PerKey.Window()) >= action.PerKey.Count {
		return SkipKeyLimitReached
	}
	return ""
}
