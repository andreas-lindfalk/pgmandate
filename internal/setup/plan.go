package setup

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/andreas-lindfalk/pgmandate"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/agents"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

// Options are how a file is held against a tenant.
type Options struct {
	// Prune removes the actions and revokes the agents the file does not
	// have. Mandates are exact without it.
	Prune bool
}

// Kinds of a change, and what it does.
const (
	KindAction  = "action"
	KindAgent   = "agent"
	KindMandate = "mandate"

	Add    = "+"
	Alter  = "~"
	Remove = "-"
)

// Change is one thing applying would do, in the words a person reviews.
type Change struct {
	Kind string
	Op   string
	// Name is what it is about: an action's key, an agent's name, a
	// mandate's policy reference.
	Name string
	// Lines say what changes and what that means.
	Lines []string
	// Counts say how much a mandate that goes has been used: true when the
	// plan was made, and moving with every execution since. They are shown,
	// and are not part of what an answer was given to.
	Counts []string
	// parts are what it does, each at its step: a changed mandate is a
	// revoke early and a grant late.
	parts []part
}

// part is one call of a change.
type part struct {
	step int
	do   func(ctx context.Context, r *run) ([]string, error)
}

// The order the parts are made in, so that at every moment between two of
// them, whatever runs without a person is allowed by the tenant as it was
// or by the file, never by a mix of the two that neither has:
//
//   - every mandate that goes or changes is revoked first, and every
//     mandate that comes or changed is granted last, so the mandates in
//     force in between are only those both sides have;
//   - an agent that leaves live mode leaves, and a limit that is lowered
//     is lowered, before any action changes; an agent becomes live, and a
//     limit is raised, only once every action is as the file says;
//   - an action is then as it was or as the file says, each on its own.
//
// A new agent is registered and then limited, in two calls: it has no token
// until a person issues one, so it proposes nothing in between.
//
// A mandate's examples never change what it allows, and are set in place
// (docs/design-try-second-round.md, 6). A mandate that stays drops the
// examples the file removes or changes before any action changes, and is
// given the file's after the grants: an action the file loosens together
// with the example that said it must not is then defined between the two,
// and the file's examples are judged against the actions as the file has
// them.
const (
	stepRevoke = iota
	stepRestrict
	stepPrune
	stepDropExamples
	stepAction
	stepAgent
	stepGrant
	stepExamples
)

func one(step int, do func(ctx context.Context, r *run) ([]string, error)) []part {
	return []part{{step: step, do: do}}
}

// Plan is what applying a file to a tenant would do.
type Plan struct {
	Changes []Change
	// Left are the actions and agents the tenant has and the file does
	// not, which are left as they are.
	Left []string
	// Problems stop an apply: what the file asks for cannot be done as
	// written.
	Problems []string
	// Notes are what the grant's checks say of a mandate that stays as it
	// is, once the rest of the file is applied.
	Notes []string
}

// Build compares the file with the tenant in ctx as it is at now, the
// database's time, and returns what applying would change. It writes
// nothing, and asks the services what a definition and a grant must be.
func Build(ctx context.Context, k *pgmandate.Kernel, file File, now time.Time, opts Options) (Plan, error) {
	var plan Plan
	have, err := read(ctx, k)
	if err != nil {
		return plan, err
	}

	// Actions: each as Define would store it, held against what is stored.
	future := []actions.Action{}
	wanted := map[string]bool{}
	// defines are the actions applying defines, whose change a mandate's
	// examples are judged against.
	defines := map[string]bool{}
	for _, a := range file.Actions {
		wanted[a.Key] = true
		in, err := a.input()
		if err != nil {
			plan.Problems = append(plan.Problems, err.Error())
			continue
		}
		want, err := in.AsDefined()
		if err != nil {
			plan.Problems = append(plan.Problems, fmt.Sprintf("action %s: %s", a.Key, fault.Message(err)))
			continue
		}
		existing, defined := have.actions[a.Key]
		// As a grant will see it once this is applied. An id of its own, so
		// its compiled schema is never taken for another definition's.
		want.Id = uuid.New()
		future = append(future, want)
		define := func(ctx context.Context, r *run) ([]string, error) {
			stored, err := r.k.Actions.Define(ctx, in)
			if err != nil {
				return nil, err
			}
			return audienceNotes(existing, stored), nil
		}
		switch lines := actionDiff(existing, want); {
		case !defined:
			lines = append([]string{"defined; " + actionSummary(want)}, keyNotes(existing, want)...)
			plan.Changes = append(plan.Changes, Change{Kind: KindAction, Op: Add, Name: a.Key, Lines: lines, parts: one(stepAction, define)})
			defines[a.Key] = true
		case len(lines) > 0:
			lines = append(lines, keyNotes(existing, want)...)
			plan.Changes = append(plan.Changes, Change{Kind: KindAction, Op: Alter, Name: a.Key, Lines: lines, parts: one(stepAction, define)})
			defines[a.Key] = true
		}
	}
	for _, key := range sortedKeys(have.actions) {
		if wanted[key] {
			continue
		}
		if !opts.Prune {
			plan.Left = append(plan.Left, "action  "+key)
			future = append(future, have.actions[key])
			continue
		}
		plan.Changes = append(plan.Changes, Change{
			Kind: KindAction, Op: Remove, Name: key,
			Lines: []string{"removed: agents can no longer propose it, and its proposals that wait can only be rejected"},
			parts: one(stepPrune, func(ctx context.Context, r *run) ([]string, error) {
				return nil, r.k.Actions.Remove(ctx, key)
			}),
		})
	}

	// Agents: a file knows an agent by its name, among those not revoked.
	inFile := map[string]Agent{}
	for _, a := range file.Agents {
		inFile[a.Name] = a
		live := have.agents[a.Name]
		switch {
		case len(live) > 1:
			plan.Problems = append(plan.Problems, fmt.Sprintf("agent %s: the tenant has %d agents of that name that are not revoked, and a file cannot tell them apart; revoke all but one first", a.Name, len(live)))
		case len(live) == 0:
			// What registering it would refuse is said now, not half way
			// through an apply.
			if _, err := (agents.NewAgent{Name: a.Name, Department: a.Department, Mode: a.Mode, OnlyProposes: a.OnlyProposes}).Checked(); err != nil {
				plan.Problems = append(plan.Problems, fmt.Sprintf("agent %s: %s", a.Name, fault.Message(err)))
				continue
			}
			if a.Limits != nil {
				if err := agents.CheckLimits(a.Limits.PerMinute, a.Limits.PerHour); err != nil {
					plan.Problems = append(plan.Problems, fmt.Sprintf("agent %s: %s", a.Name, fault.Message(err)))
					continue
				}
			}
			plan.Changes = append(plan.Changes, Change{
				Kind: KindAgent, Op: Add, Name: a.Name,
				Lines: registered(a, have.revoked[a.Name]),
				parts: one(stepAgent, func(ctx context.Context, r *run) ([]string, error) {
					created, err := r.k.Agents.CreateWith(ctx, agents.NewAgent{Name: a.Name, Department: a.Department, Mode: a.Mode, OnlyProposes: a.OnlyProposes})
					if err != nil {
						return nil, err
					}
					r.agents[a.Name] = created.Id
					note := fmt.Sprintf("agent %s is %s; issue its token: pgmandate agent token -as %s -agent %s", a.Name, created.Id, r.by, a.Name)
					if a.Limits != nil {
						if _, err := r.k.Agents.SetLimits(ctx, created.Id, a.Limits.PerMinute, a.Limits.PerHour); err != nil {
							// It is registered: its id is said with the failure.
							return []string{note}, err
						}
					}
					return []string{note}, nil
				}),
			})
		default:
			existing := live[0]
			if strings.TrimSpace(a.Department) != existing.Department && a.Department != "" {
				plan.Problems = append(plan.Problems, fmt.Sprintf("agent %s: its department is %q and the file says %q; a department is set when an agent is registered and is not changed", a.Name, existing.Department, a.Department))
			}
			var lines []string
			var parts []part
			// Whether it only proposes is about a dry run: for a live agent
			// the stored setting is left as it is, and is not compared.
			only := a.Mode == agents.ModeDryRun && a.OnlyProposes != existing.OnlyProposes
			setMode := func(ctx context.Context, r *run) ([]string, error) {
				var flag *bool
				if a.Mode == agents.ModeDryRun {
					flag = &a.OnlyProposes
				}
				_, err := r.k.Agents.SetModeWith(ctx, existing.Id, a.Mode, flag)
				return nil, err
			}
			switch {
			case a.Mode != existing.Mode && a.Mode == agents.ModeDryRun:
				lines = append(lines, "live → dry run: nothing it proposes is carried out")
				if a.OnlyProposes != existing.OnlyProposes {
					lines = append(lines, map[bool]string{true: "in its dry run it only proposes", false: "in its dry run it acts itself"}[a.OnlyProposes])
				}
				// Before any action changes: it restricts.
				parts = append(parts, part{step: stepRestrict, do: setMode})
			case a.Mode != existing.Mode:
				lines = append(lines, "dry run → live: what it proposes is carried out once a person or a mandate allows it")
				parts = append(parts, part{step: stepAgent, do: setMode})
			case only:
				lines = append(lines, map[bool]string{true: "in its dry run it only proposes from now on", false: "in its dry run it acts itself from now on"}[a.OnlyProposes])
				parts = append(parts, part{step: stepAgent, do: setMode})
			}
			if a.Limits != nil && (a.Limits.PerMinute != existing.MaxPerMinute || a.Limits.PerHour != existing.MaxPerHour) {
				if err := agents.CheckLimits(a.Limits.PerMinute, a.Limits.PerHour); err != nil {
					plan.Problems = append(plan.Problems, fmt.Sprintf("agent %s: %s", a.Name, fault.Message(err)))
					continue
				}
				lines = append(lines, fmt.Sprintf("proposals: %d a minute and %d an hour → %d and %d", existing.MaxPerMinute, existing.MaxPerHour, a.Limits.PerMinute, a.Limits.PerHour))
				limit := func(step, perMinute, perHour int) part {
					return part{step: step, do: func(ctx context.Context, r *run) ([]string, error) {
						_, err := r.k.Agents.SetLimits(ctx, existing.Id, perMinute, perHour)
						return nil, err
					}}
				}
				// What is lowered restricts, and goes first, before the
				// agent can become live; what is raised goes with the
				// rest of the agent's changes. Both, when one of the two
				// numbers goes each way.
				lowMinute, lowHour := min(existing.MaxPerMinute, a.Limits.PerMinute), min(existing.MaxPerHour, a.Limits.PerHour)
				lowered := lowMinute != existing.MaxPerMinute || lowHour != existing.MaxPerHour
				raised := lowMinute != a.Limits.PerMinute || lowHour != a.Limits.PerHour
				if lowered {
					// First among its parts: the part that ends the change
					// is the last one.
					parts = append([]part{limit(stepRestrict, lowMinute, lowHour)}, parts...)
				}
				if raised {
					parts = append(parts, limit(stepAgent, a.Limits.PerMinute, a.Limits.PerHour))
				}
			}
			if len(lines) > 0 {
				plan.Changes = append(plan.Changes, Change{Kind: KindAgent, Op: Alter, Name: a.Name, Lines: lines, parts: parts})
			}
		}
	}
	// Who a mandate of the file may name: an agent the file registers, or
	// one the tenant has that the file leaves as it is.
	named := map[string]bool{}
	for _, m := range file.Mandates {
		named[m.Agent] = true
	}
	for _, name := range sortedKeys(have.agents) {
		if _, listed := inFile[name]; listed {
			continue
		}
		if !opts.Prune {
			for range have.agents[name] {
				plan.Left = append(plan.Left, "agent   "+name)
			}
			continue
		}
		if named[name] {
			plan.Problems = append(plan.Problems, fmt.Sprintf("agent %s: a mandate in the file names it, and -prune would revoke it since the file does not register it; add it under agents", name))
			continue
		}
		for _, a := range have.agents[name] {
			plan.Changes = append(plan.Changes, Change{
				Kind: KindAgent, Op: Remove, Name: name,
				Lines: []string{"revoked: it can no longer propose, and a revoked agent is not brought back"},
				parts: one(stepPrune, func(ctx context.Context, r *run) ([]string, error) {
					return nil, r.k.Agents.Revoke(ctx, a.Id)
				}),
			})
		}
	}

	// Mandates: exact. One in the file and one in force are the same when
	// every term is. Its examples are not terms: they are set in place.
	var grants []wantedMandate
	left := slices.Clone(have.mandates)
	for i, m := range file.Mandates {
		w := wantedMandate{file: m, terms: termsOf(m), index: i + 1}
		var err error
		if w.examples, err = examples(m.Examples); err != nil {
			plan.Problems = append(plan.Problems, fmt.Sprintf("mandate %d (%s): %s", w.index, m.Policy, err))
			continue
		}
		at := slices.IndexFunc(left, func(h heldMandate) bool { return h.matchable && h.terms.equal(w.terms) })
		if at < 0 {
			grants = append(grants, w)
			continue
		}
		held := left[at]
		left = slices.Delete(left, at, at+1)
		// It stays as it is. What a grant would say of it, with the rest of
		// the file applied, is said all the same: an action the same file
		// changes may leave it allowing nothing.
		input, agent, problem := w.input(have, inFile, now)
		termsHold := true
		if problem == "" && !w.file.Anyway {
			terms := input
			terms.Examples = nil
			_, problems, _ := grantCheck(ctx, k, terms, agent, future)
			for _, p := range problems {
				termsHold = termsHold && p.anyway
				plan.Notes = append(plan.Notes, fmt.Sprintf("mandate %s stays in force, and a grant of it would be refused as things will be: %s", w.file.Policy, p))
			}
		}
		plan.keep(ctx, k, w, held, keeping{input: input, agent: agent, problem: problem, termsHold: termsHold}, future, defines)
	}
	for _, w := range grants {
		input, agent, problem := w.input(have, inFile, now)
		if problem != "" {
			plan.Problems = append(plan.Problems, problem)
			continue
		}
		notes, problems, judged := grantCheck(ctx, k, input, agent, future)
		for _, p := range problems {
			// As at the grant: refused, unless the file says anyway, and
			// then it is still said.
			if w.file.Anyway && p.anyway {
				notes = append([]string{p.text}, notes...)
				continue
			}
			plan.Problems = append(plan.Problems, fmt.Sprintf("mandate %s: %s", w.file.Policy, p))
		}
		grant := part{step: stepGrant, do: func(ctx context.Context, r *run) ([]string, error) {
			// At the database's time now, not the plan's: the question may
			// have stood open past midnight, and the file's date is the
			// last day it holds.
			now, err := r.clock(ctx)
			if err != nil {
				return nil, err
			}
			in, _, problem := w.input(have, inFile, now)
			if problem != "" {
				return nil, fault.New(fault.FailedPrecondition, problem)
			}
			if w.file.Agent != "" {
				id, ok := r.agents[w.file.Agent]
				if !ok {
					return nil, fault.New(fault.FailedPrecondition, "the agent "+w.file.Agent+" is not registered")
				}
				in.AgentId = &id
			}
			return nil, grantUntil(w.terms.Until, in.Days,
				func() (time.Time, error) { return r.clock(ctx) },
				func(days int) (uuid.UUID, time.Time, error) {
					in.Days = days
					granted, _, err := r.k.GrantChecked(ctx, in, w.file.Anyway)
					return granted.Id, granted.ValidUntil, err
				},
				func(id uuid.UUID) error { return r.k.Mandates.Revoke(ctx, id) })
		}}
		// A changed mandate: the same agent and policy reference, one on
		// each side. The old one is revoked first and the new one granted
		// last, as every mandate is, so the old terms never meet the new
		// actions; between the two, what it covers waits for a person.
		same := func(h heldMandate) bool {
			return h.matchable && h.terms.Agent == w.terms.Agent && h.terms.Policy == w.terms.Policy
		}
		others := 0
		for _, o := range grants {
			if o.terms.Agent == w.terms.Agent && o.terms.Policy == w.terms.Policy {
				others++
			}
		}
		change := Change{Kind: KindMandate, Op: Add, Name: w.file.Policy, Lines: []string{w.terms.sentence()}, parts: []part{grant}}
		var before []mandates.Example
		if at := slices.IndexFunc(left, same); at >= 0 && others == 1 && countFunc(left, same) == 1 {
			held := left[at]
			left = slices.Delete(left, at, at+1)
			change.Op = Alter
			change.Lines = append(held.terms.diff(w.terms),
				"A mandate is never edited: this one is revoked and a new one granted in its place; between the two, what it covers waits for a person",
				"The new one's budget counts from zero this month")
			if len(w.terms.AtMost) > 0 {
				change.Lines = append(change.Lines, "The new one's \"at most\" counts from zero too")
			}
			change.Counts = []string{fmt.Sprintf("The old one has allowed %d of %d this month", held.spent, held.terms.Budget)}
			before = held.examples
			change.parts = []part{{step: stepRevoke, do: func(ctx context.Context, r *run) ([]string, error) {
				return nil, r.k.Mandates.Revoke(ctx, held.id)
			}}, grant}
		}
		// The examples it is granted with, as judged against the actions
		// as they will be; one that does not hold is a problem above.
		if want, err := mandates.CheckExamples(w.file.Actions, w.examples); err == nil {
			change.Lines = append(change.Lines, exampleLines(before, want, judged)...)
		}
		for _, n := range notes {
			change.Lines = append(change.Lines, "note: "+n)
		}
		plan.Changes = append(plan.Changes, change)
	}
	for _, h := range left {
		plan.Changes = append(plan.Changes, Change{
			Kind: KindMandate, Op: Remove, Name: h.terms.Policy,
			Lines:  []string{"in force, not in the file: revoked. " + capital(h.terms.sentence())},
			Counts: []string{fmt.Sprintf("It has allowed %d of %d this month", h.spent, h.terms.Budget)},
			parts: one(stepRevoke, func(ctx context.Context, r *run) ([]string, error) {
				return nil, r.k.Mandates.Revoke(ctx, h.id)
			}),
		})
	}
	sort.Strings(plan.Left)
	return plan, nil
}

// problem is what a grant would refuse.
type problem struct {
	text string
	// anyway says a grant "anyway" would go ahead: the mandate would allow
	// nothing as written, which is the owner's to accept. Its terms and its
	// condition being wrong is never that.
	anyway bool
}

func (p problem) String() string {
	if p.anyway {
		return p.text + " (anyway: true grants it as written)"
	}
	return p.text
}

// grantCheck asks the grant's own checks of a mandate, over the actions as
// they will be once the plan is applied: its terms and its condition
// against their schemas, whether it would allow anything as written, and
// its examples, each as judged. An example that does not hold is a problem
// anyway does not pass.
func grantCheck(ctx context.Context, k *pgmandate.Kernel, input mandates.Input, agent *agents.Agent, future []actions.Action) (notes []string, problems []problem, judged []pgmandate.ExampleResult) {
	covered := make([]mandates.Covered, 0, len(future))
	for _, a := range future {
		covered = append(covered, mandates.Covered{Key: a.Key, Schema: a.Schema, FactsSchema: a.FactsSchema, FactsOnly: a.FactsOnly, ClaimFields: a.ClaimFields})
	}
	if err := input.CheckOver(covered); err != nil {
		return nil, []problem{{text: fault.Message(err)}}, nil
	}
	check, err := k.CheckGrantOver(ctx, input, future, agent)
	if err != nil {
		return nil, []problem{{text: fault.Message(err)}}, nil
	}
	for _, line := range check.Failing {
		problems = append(problems, problem{text: line + "; an example is not granted anyway: change the condition or the example"})
	}
	for _, p := range check.Problems {
		problems = append(problems, problem{text: p, anyway: true})
	}
	return check.Notes, problems, check.Examples
}

// keeping is what is known of a mandate of the file that is in force as
// written: the grant it would be, the agent as it will be, why it could not
// be granted now, and whether its terms hold as things will be.
type keeping struct {
	input     mandates.Input
	agent     *agents.Agent
	problem   string
	termsHold bool
}

// keep plans a mandate that stays in force: its examples, where they differ
// from the file's, are set in place, and the mandate keeps its id, its
// budget and its "at most". The file's examples are judged against the
// actions as they will be. Set, they must all hold, as a person setting
// them must. Left as they are, one that must wait and would be allowed
// stands in the way of the action change that loosens it, which the
// service refuses; one that must be allowed and would wait does not, since
// nothing may stand in the way of making an action stricter: it is said.
func (p *Plan) keep(ctx context.Context, k *pgmandate.Kernel, w wantedMandate, held heldMandate, kept keeping, future []actions.Action, defines map[string]bool) {
	policy := w.file.Policy
	want, err := mandates.CheckExamples(w.file.Actions, w.examples)
	if err != nil {
		p.Problems = append(p.Problems, fmt.Sprintf("mandate %d (%s): %s", w.index, policy, fault.Message(err)))
		return
	}
	stays := keptExamples(held.examples, want)
	changes := len(stays) != len(held.examples) || len(want) != len(held.examples)
	if changes && kept.problem != "" {
		p.Problems = append(p.Problems, kept.problem)
		return
	}
	var judged []pgmandate.ExampleResult
	// Terms that would not be granted as things will be are said above; a
	// set of examples on them is refused here as setting it would be.
	if len(want) > 0 && kept.problem == "" && (kept.termsHold || changes) {
		input := kept.input
		input.Examples = want
		check, err := k.CheckGrantOver(ctx, input, future, kept.agent)
		switch {
		case err != nil && changes:
			p.Problems = append(p.Problems, fmt.Sprintf("mandate %s: %s", policy, fault.Message(err)))
			return
		case err != nil:
			p.Notes = append(p.Notes, fmt.Sprintf("mandate %s stays in force, and its examples would not be taken as things will be: %s", policy, fault.Message(err)))
		}
		judged = check.Examples
		for _, r := range judged {
			switch {
			case r.Holds():
			case changes:
				p.Problems = append(p.Problems, fmt.Sprintf("mandate %s: %s; an example is not set anyway: change the condition or the example", policy, r))
			case r.Loosened() && defines[r.Example.Action]:
				p.Problems = append(p.Problems, fmt.Sprintf("mandate %s: %s, so defining %s as the file does would be refused: change the example first, or the mandate", policy, r, r.Example.Action))
			default:
				p.Notes = append(p.Notes, fmt.Sprintf("mandate %s stays in force with an example that will no longer hold: %s", policy, r))
			}
		}
	}
	if !changes {
		return
	}
	id, mandate := held.id, held.mandate
	set := part{step: stepExamples, do: func(ctx context.Context, r *run) ([]string, error) {
		_, _, err := r.k.SetMandateExamples(ctx, id, want)
		return nil, err
	}}
	change := Change{
		Kind: KindMandate, Op: Alter, Name: policy,
		Lines: append([]string{`Its examples are set in place: it stays in force, and its budget and "at most" keep counting`},
			exampleLines(held.examples, want, judged)...),
		parts: []part{set},
	}
	if len(stays) < len(held.examples) {
		// Before any action changes, it keeps only the examples the file
		// keeps, and of those the ones that hold as the actions are: an
		// action made stricter since may have left one that does not.
		drop := part{step: stepDropExamples, do: func(ctx context.Context, r *run) ([]string, error) {
			m := mandate
			m.Examples = stays
			judged, err := r.k.JudgeExamples(ctx, []mandates.Mandate{m})
			if err != nil {
				return nil, err
			}
			holding := []mandates.Example{}
			for _, r := range judged[m.Id] {
				if r.Holds() {
					holding = append(holding, r.Example)
				}
			}
			_, _, err = r.k.SetMandateExamples(ctx, id, holding)
			return nil, err
		}}
		change.parts = []part{drop, set}
	}
	p.Changes = append(p.Changes, change)
}

// keptExamples are the examples in force that the file has as they are,
// in their order: by name, the same action, payload, facts and
// expectation. The order examples are written in changes nothing.
func keptExamples(held, want []mandates.Example) []mandates.Example {
	out := []mandates.Example{}
	for _, h := range held {
		if slices.ContainsFunc(want, func(e mandates.Example) bool { return sameExample(h, e) }) {
			out = append(out, h)
		}
	}
	return out
}

// sameExample says whether two examples say the same, their payloads and
// facts compared as JSON.
func sameExample(a, b mandates.Example) bool {
	return a.Name == b.Name && a.Action == b.Action && a.Expect == b.Expect && a.Because == b.Because &&
		sameJson(a.Payload, b.Payload) && sameJson(a.Facts, b.Facts)
}

// exampleLines say which examples a mandate gains, changes and loses, from
// held to want, each gained or changed with what it would do where it was
// judged.
func exampleLines(held, want []mandates.Example, judged []pgmandate.ExampleResult) []string {
	said := func(e mandates.Example) string {
		at := slices.IndexFunc(judged, func(r pgmandate.ExampleResult) bool { return r.Example.Name == e.Name })
		if at < 0 {
			return fmt.Sprintf("the example %q expects %s", e.Name, e.Expected())
		}
		return judged[at].String()
	}
	var lines []string
	for _, e := range want {
		at := slices.IndexFunc(held, func(h mandates.Example) bool { return h.Name == e.Name })
		switch {
		case at < 0:
			lines = append(lines, "example + "+said(e))
		case !sameExample(held[at], e):
			lines = append(lines, "example ~ "+said(e))
		}
	}
	for _, h := range held {
		if !slices.ContainsFunc(want, func(e mandates.Example) bool { return e.Name == h.Name }) {
			lines = append(lines, fmt.Sprintf("example - the example %q", h.Name))
		}
	}
	return lines
}

// state is the tenant as it is.
type state struct {
	// actions by key, removed ones left out.
	actions map[string]actions.Action
	// agents by name, revoked ones left out; a name may have several.
	agents map[string][]agents.Agent
	// revoked are the names of agents that are revoked.
	revoked map[string]bool
	// mandates in force.
	mandates []heldMandate
}

// heldMandate is a mandate in force, in the file's terms.
type heldMandate struct {
	id    uuid.UUID
	terms terms
	// examples are its examples as stored, and mandate the mandate whole,
	// to judge them against.
	examples []mandates.Example
	mandate  mandates.Mandate
	// spent is how many executions it has allowed this month.
	spent int64
	// matchable is false for a mandate a file cannot name: one of a revoked
	// agent, or of an agent whose name another shares.
	matchable bool
}

func read(ctx context.Context, k *pgmandate.Kernel) (state, error) {
	s := state{actions: map[string]actions.Action{}, agents: map[string][]agents.Agent{}, revoked: map[string]bool{}}
	defined, err := k.Actions.List(ctx, false)
	if err != nil {
		return s, err
	}
	for _, a := range defined {
		s.actions[a.Key] = a
	}
	all, err := k.Agents.List(ctx)
	if err != nil {
		return s, err
	}
	byId := map[uuid.UUID]agents.Agent{}
	for _, a := range all {
		byId[a.Id] = a
		if a.RevokedAt == nil {
			s.agents[a.Name] = append(s.agents[a.Name], a)
		} else {
			s.revoked[a.Name] = true
		}
	}
	held, err := k.Mandates.List(ctx, false)
	if err != nil {
		return s, err
	}
	for _, m := range held {
		h := heldMandate{id: m.Id, matchable: true, examples: m.Examples, mandate: m, terms: terms{
			Actions: sorted(m.Actions), MaxRisk: m.MaxRisk, Budget: m.BudgetCount, Condition: strings.TrimSpace(m.Condition),
			Policy: m.PolicyRef, Department: m.Department, Until: DateOf(m.ValidUntil), AtMost: inOrder(m.AtMost),
		}}
		if m.AgentId != nil {
			a := byId[*m.AgentId]
			h.terms.Agent = a.Name
			if a.RevokedAt != nil || len(s.agents[a.Name]) != 1 {
				h.matchable = false
				h.terms.Agent = fmt.Sprintf("%s (%s)", a.Name, m.AgentId.String()[:8])
			}
		}
		s.mandates = append(s.mandates, h)
	}
	ids := make([]uuid.UUID, 0, len(s.mandates))
	for _, h := range s.mandates {
		ids = append(ids, h.id)
	}
	spent, err := k.SpentCount(ctx, ids)
	if err != nil {
		return s, err
	}
	for i := range s.mandates {
		s.mandates[i].spent = spent[s.mandates[i].id]
	}
	return s, nil
}

// terms are a mandate's terms as a file writes them.
type terms struct {
	// Agent is an agent's name; empty for every agent.
	Agent      string
	Actions    []string
	MaxRisk    string
	Budget     int64
	Condition  string
	Policy     string
	Department string
	Until      Date
	// AtMost are its "at most", the shortest window first: the order they
	// are written in changes nothing about what they allow.
	AtMost []mandates.AtMost
}

func termsOf(m Mandate) terms {
	risk := m.MaxRisk
	if risk == "" {
		risk = mandates.RiskLow
	}
	return terms{
		Agent: m.Agent, Actions: sorted(m.Actions), MaxRisk: risk, Budget: m.Budget, Condition: strings.TrimSpace(m.Condition),
		Policy: strings.TrimSpace(m.Policy), Department: strings.TrimSpace(m.Department), Until: m.Until, AtMost: inOrder(m.atMost()),
	}
}

// atMost are a file's "at most" as the services take them, in the order
// they are written.
func (m Mandate) atMost() []mandates.AtMost {
	if len(m.AtMost) == 0 {
		return nil
	}
	out := make([]mandates.AtMost, 0, len(m.AtMost))
	for _, a := range m.AtMost {
		out = append(out, atMost(a.Count, a.Window))
	}
	return out
}

// inOrder is a copy of a mandate's "at most" with the shortest window
// first, and nil for none.
func inOrder(list []mandates.AtMost) []mandates.AtMost {
	if len(list) == 0 {
		return nil
	}
	out := slices.Clone(list)
	slices.SortFunc(out, func(a, b mandates.AtMost) int {
		return cmp.Or(cmp.Compare(a.WindowSeconds, b.WindowSeconds), cmp.Compare(a.Count, b.Count))
	})
	return out
}

// atMostText says a mandate's "at most" in words: 20 in 1h and 100 in 1d.
func atMostText(list []mandates.AtMost) string {
	parts := make([]string, 0, len(list))
	for _, a := range list {
		parts = append(parts, within(a))
	}
	return strings.Join(parts, " and ")
}

// within says a count and its window: 20 in 1h.
func within(a mandates.AtMost) string {
	return fmt.Sprintf("%d in %s", a.Count, mandates.FormatWindow(a.Window()))
}

func (t terms) equal(o terms) bool {
	return t.Agent == o.Agent && slices.Equal(t.Actions, o.Actions) && t.MaxRisk == o.MaxRisk && t.Budget == o.Budget &&
		t.Condition == o.Condition && t.Policy == o.Policy && t.Department == o.Department && t.Until == o.Until &&
		slices.Equal(t.AtMost, o.AtMost)
}

// sentence says what the mandate lets happen, as the mandates page does.
func (t terms) sentence() string {
	who := t.Agent
	if who == "" {
		who = "every agent"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s may have %s carried out without a person, up to %s risk, %d a month", who, strings.Join(t.Actions, ", "), t.MaxRisk, t.Budget)
	if len(t.AtMost) > 0 {
		fmt.Fprintf(&b, ", at most %s", atMostText(t.AtMost))
	}
	if t.Condition != "" {
		fmt.Fprintf(&b, ", only when %s", t.Condition)
	}
	fmt.Fprintf(&b, ", until %s (%s)", t.Until.Time().Format("2 Jan 2006"), t.Policy)
	return b.String()
}

// diff says which terms differ, from t to o.
func (t terms) diff(o terms) []string {
	var lines []string
	if !slices.Equal(t.Actions, o.Actions) {
		lines = append(lines, fmt.Sprintf("actions %s → %s", strings.Join(t.Actions, ", "), strings.Join(o.Actions, ", ")))
	}
	if t.MaxRisk != o.MaxRisk {
		lines = append(lines, fmt.Sprintf("up to %s risk → %s", t.MaxRisk, o.MaxRisk))
	}
	if t.Budget != o.Budget {
		lines = append(lines, fmt.Sprintf("budget %d → %d a month", t.Budget, o.Budget))
	}
	if !slices.Equal(t.AtMost, o.AtMost) {
		lines = append(lines, fmt.Sprintf("at most %s → %s", orNone(atMostText(t.AtMost)), orNone(atMostText(o.AtMost))))
	}
	if t.Condition != o.Condition {
		lines = append(lines, fmt.Sprintf("condition %s → %s", orNone(t.Condition), orNone(o.Condition)))
	}
	if t.Department != o.Department {
		lines = append(lines, fmt.Sprintf("department %s → %s", orNone(t.Department), orNone(o.Department)))
	}
	if t.Until != o.Until {
		lines = append(lines, fmt.Sprintf("until %s → %s", t.Until, o.Until))
	}
	return lines
}

func orNone(text string) string {
	if text == "" {
		return "none"
	}
	return text
}

// wantedMandate is a mandate of the file, with its examples as the
// services take them.
type wantedMandate struct {
	file     Mandate
	terms    terms
	index    int
	examples []mandates.Example
}

// input is the grant a mandate of the file asks for, at now, and the agent
// as it will be when it is granted; or why it cannot be granted.
func (w wantedMandate) input(have state, inFile map[string]Agent, now time.Time) (mandates.Input, *agents.Agent, string) {
	label := fmt.Sprintf("mandate %d (%s)", w.index, w.file.Policy)
	days := daysUntil(w.terms.Until, now)
	switch {
	case days < 1:
		return mandates.Input{}, nil, fmt.Sprintf("%s: until %s is today or has passed; a mandate holds for at least a day", label, w.terms.Until)
	case days > 366:
		return mandates.Input{}, nil, fmt.Sprintf("%s: until %s is more than 366 days off, the longest a mandate holds", label, w.terms.Until)
	}
	in := mandates.Input{
		Actions: w.file.Actions, MaxRisk: w.terms.MaxRisk, BudgetCount: w.terms.Budget, PolicyRef: w.terms.Policy, Days: days,
		Department: w.terms.Department, Condition: w.terms.Condition, AtMost: w.file.atMost(), Examples: w.examples,
	}
	if w.file.Agent == "" {
		return in, nil, ""
	}
	live := have.agents[w.file.Agent]
	listed, registers := inFile[w.file.Agent]
	switch {
	case len(live) > 1:
		return in, nil, fmt.Sprintf("%s: the tenant has %d agents named %s that are not revoked, and a file cannot tell them apart", label, len(live), w.file.Agent)
	case len(live) == 0 && !registers:
		return in, nil, fmt.Sprintf("%s: it names the agent %s, which the file does not register and the tenant does not have", label, w.file.Agent)
	}
	// The agent as it will be: the file's mode if the file lists it.
	agent := agents.Agent{Name: w.file.Agent}
	if len(live) == 1 {
		agent = live[0]
		in.AgentId = &agent.Id
	}
	if registers {
		agent.Mode = listed.Mode
	}
	return in, &agent, ""
}

// grantUntil grants for the days given and checks the mandate ends on the
// file's date. If midnight passed between reading the time and the grant,
// it would hold a day longer: it is then taken back, and granted once more
// for the days that are left by the clock now.
func grantUntil(until Date, days int, clock func() (time.Time, error), grant func(days int) (uuid.UUID, time.Time, error), revoke func(uuid.UUID) error) error {
	id, ends, err := grant(days)
	if err != nil || DateOf(ends) == until {
		return err
	}
	if err := revoke(id); err != nil {
		return err
	}
	now, err := clock()
	if err != nil {
		return err
	}
	if days = daysUntil(until, now); days < 1 {
		return fault.New(fault.FailedPrecondition, fmt.Sprintf("until %s is today: a mandate holds for at least a day", until))
	}
	if _, ends, err = grant(days); err != nil {
		return err
	}
	if DateOf(ends) != until {
		return fault.New(fault.FailedPrecondition, fmt.Sprintf("granted until %s, not the file's %s", DateOf(ends), until))
	}
	return nil
}

// capital is a sentence with its first letter in upper case.
func capital(sentence string) string {
	if sentence == "" {
		return sentence
	}
	return strings.ToUpper(sentence[:1]) + sentence[1:]
}

// daysUntil is how many days a grant made at now holds to end on the date.
func daysUntil(until Date, now time.Time) int {
	return int(until.Time().Sub(DateOf(now).Time()).Hours() / 24)
}

// actionSummary says where a new action goes and what checks it.
func actionSummary(a actions.Action) string {
	parts := []string{a.Risk + " risk"}
	if a.MayExecute {
		parts = append(parts, "a mandate may allow it without a person")
	} else {
		parts = append(parts, "a person always decides it")
	}
	switch a.ConnectorKind {
	case actions.ConnectorWebhook:
		parts = append(parts, "delivered to "+hostOf(a.ConnectorUrl)+", which must be told its audience")
	case actions.ConnectorNone:
		parts = append(parts, "not connected yet: only dry runs propose it")
	default:
		parts = append(parts, "carried out by builtin code")
	}
	if a.CheckUrl != "" {
		parts = append(parts, "facts checked at "+hostOf(a.CheckUrl)+", which must be told its audience")
	}
	if a.KeyField != "" {
		parts = append(parts, "a proposal is for its "+a.KeyField)
	}
	if a.PerKey != nil {
		parts = append(parts, capText(a.KeyField, *a.PerKey))
	}
	return strings.Join(parts, "; ")
}

// capText says what an action's cap per key means.
func capText(field string, perKey mandates.AtMost) string {
	return fmt.Sprintf("at most %s is carried out for one %s without a person, whoever allowed the earlier ones: the next for it waits for a person", within(perKey), field)
}

// keyNotes are what defining an action would say of its key field that it
// does not say of the action as it is: a key that can be written in more
// than one way, or one that is only the agent's claim.
func keyNotes(have, want actions.Action) []string {
	var notes []string
	said := have.KeyNotes()
	for _, note := range want.KeyNotes() {
		if !slices.Contains(said, note) {
			notes = append(notes, "note: "+note)
		}
	}
	return notes
}

// keyDiff says what differs in an action's key field and its cap per key,
// and what the difference means (docs/design-limits-per-key.md).
func keyDiff(have, want actions.Action) []string {
	var lines []string
	switch {
	case have.KeyField == want.KeyField:
	case have.KeyField == "":
		lines = append(lines, fmt.Sprintf("key field %s: a proposal made from now on is for its %s; one made before has no key", want.KeyField, want.KeyField))
	case want.KeyField == "":
		lines = append(lines, fmt.Sprintf("key field %s removed: a proposal made from now on has no key", have.KeyField))
	default:
		lines = append(lines, fmt.Sprintf("key field %s → %s: a proposal made from now on is for its %s", have.KeyField, want.KeyField, want.KeyField))
	}
	switch {
	case have.PerKey == nil && want.PerKey == nil:
	case have.PerKey == nil:
		lines = append(lines, "cap per key: "+capText(want.KeyField, *want.PerKey)+", and so does a proposal without a key")
	case want.PerKey == nil:
		lines = append(lines, fmt.Sprintf("cap per key removed: at most %s no longer holds, and a mandate may allow any number for one key within its own limits", within(*have.PerKey)))
	case *have.PerKey != *want.PerKey:
		lines = append(lines, fmt.Sprintf("cap per key: at most %s → %s", within(*have.PerKey), within(*want.PerKey)))
	}
	// A count is of one field's values: under another field, or none, what
	// was carried out before is not what the cap counts.
	if have.KeyField != "" && have.KeyField != want.KeyField && (have.PerKey != nil || want.PerKey != nil) {
		lines = append(lines, fmt.Sprintf("What was carried out before is named by %s, so the counts per key start again", have.KeyField))
	}
	return lines
}

// actionDiff says what differs between an action as it is stored and as
// the file would have it stored, and what the difference means.
func actionDiff(have, want actions.Action) []string {
	var lines []string
	text := func(what, from, to string) {
		if from != to {
			lines = append(lines, fmt.Sprintf("%s %s → %s", what, orNone(from), orNone(to)))
		}
	}
	text("description", have.Description, want.Description)
	text("risk", have.Risk, want.Risk)
	if have.MayExecute != want.MayExecute {
		lines = append(lines, map[bool]string{true: "a mandate may allow it without a person from now on", false: "a person always decides it from now on, whatever mandate covers it"}[want.MayExecute])
	}
	if have.WaitLimit != want.WaitLimit {
		lines = append(lines, fmt.Sprintf("a proposal waits up to %s → %s", durationText(have.WaitLimit), durationText(want.WaitLimit)))
	}
	if have.DeliverWithin != want.DeliverWithin {
		lines = append(lines, fmt.Sprintf("a decision is delivered within %s → %s", durationText(have.DeliverWithin), durationText(want.DeliverWithin)))
	}
	if !sameJson(have.Schema, want.Schema) {
		lines = append(lines, "the payload schema changes: proposals that wait are held to the new one")
	}
	if have.ConnectorKind != want.ConnectorKind || have.ConnectorUrl != want.ConnectorUrl {
		switch {
		case want.ConnectorKind == actions.ConnectorWebhook && have.ConnectorKind == actions.ConnectorWebhook:
			lines = append(lines, fmt.Sprintf("delivered to %s → %s: a new audience, which the receiver there must be told; the old receiver accepts nothing more", have.ConnectorUrl, want.ConnectorUrl))
		case want.ConnectorKind == actions.ConnectorWebhook:
			lines = append(lines, fmt.Sprintf("connected: delivered to %s, which must be told its audience", want.ConnectorUrl))
		case want.ConnectorKind == actions.ConnectorNone:
			lines = append(lines, "no longer connected: its live proposals that wait can only be rejected")
		default:
			lines = append(lines, fmt.Sprintf("connector %s → %s", have.ConnectorKind, want.ConnectorKind))
		}
	}
	text("department", have.Department, want.Department)
	if !slices.Equal(have.Fields, want.Fields) {
		lines = append(lines, "the fields a reviewer is shown change")
	}
	lines = append(lines, keyDiff(have, want)...)
	// What a checker attests, only where either side declares facts.
	if len(have.FactsSchema) == 0 && len(want.FactsSchema) == 0 {
		return lines
	}
	if !sameJson(have.FactsSchema, want.FactsSchema) {
		switch {
		case len(have.FactsSchema) == 0:
			lines = append(lines, "it is decided on facts from now on: a proposal waits for a person until a checker confirms them")
		case len(want.FactsSchema) == 0:
			lines = append(lines, "it is no longer decided on facts: conditions that read facts no longer hold for it")
		default:
			lines = append(lines, "the facts schema changes")
		}
	}
	switch {
	case have.CheckUrl == want.CheckUrl:
	case want.CheckUrl == "":
		lines = append(lines, fmt.Sprintf("the checker at %s is removed: nothing confirms its facts any more", have.CheckUrl))
	default:
		lines = append(lines, fmt.Sprintf("checker %s → %s: a new audience, which the checker there must be told", orNone(have.CheckUrl), want.CheckUrl))
	}
	switch {
	case slices.Equal(sorted(publicKeys(have.FactKeys)), sorted(publicKeys(want.FactKeys))):
	case len(want.FactKeys) == 0:
		lines = append(lines, "the checker's keys are removed: no facts are accepted for it")
	default:
		lines = append(lines, fmt.Sprintf("the checker's keys change: facts are accepted under %s from now on", strings.Join(keyIds(want.FactKeys), ", ")))
	}
	if !slices.Equal(have.FactPairs, want.FactPairs) {
		lines = append(lines, "the claims paired with facts change")
	}
	if len(want.FactsSchema) > 0 && len(have.FactsSchema) > 0 {
		if have.FactsValidFor != want.FactsValidFor {
			lines = append(lines, fmt.Sprintf("facts hold %s → %s", durationText(have.FactsValidFor), durationText(want.FactsValidFor)))
		}
		if have.CheckWithin != want.CheckWithin {
			lines = append(lines, fmt.Sprintf("a check takes at most %s → %s", durationText(have.CheckWithin), durationText(want.CheckWithin)))
		}
	}
	if have.FactsOnly != want.FactsOnly || !slices.Equal(sorted(have.ClaimFields), sorted(want.ClaimFields)) {
		lines = append(lines, map[bool]string{true: "held to facts only: a mandate's condition may read facts, the action and its claim fields", false: "no longer held to facts only"}[want.FactsOnly])
	}
	if have.FactsFromRecord != want.FactsFromRecord {
		lines = append(lines, map[bool]string{true: "a live proposal is allowed only on facts from the system of record from now on", false: "a live proposal may be allowed on a replica's facts from now on"}[want.FactsFromRecord])
	}
	return lines
}

// audienceNotes says which audiences a definition drew anew, for whoever
// must tell a receiver or a checker.
func audienceNotes(before, after actions.Action) []string {
	var notes []string
	// An audience names its tenant: pgm:<tenant>:<action>:<random>.
	tenantOf := func(audience string) string {
		if parts := strings.Split(audience, ":"); len(parts) == 4 {
			return parts[1]
		}
		return "TENANT"
	}
	if after.ConnectorAudience != "" && after.ConnectorAudience != before.ConnectorAudience {
		notes = append(notes,
			fmt.Sprintf("%s: tell the receiver at %s its audience %s", after.Key, hostOf(after.ConnectorUrl), after.ConnectorAudience),
			fmt.Sprintf("    a receiver accepts only deliveries for its tenant and audience; to try it: pgmandate receiver -tenant %s -audience %s", tenantOf(after.ConnectorAudience), after.ConnectorAudience))
	}
	if after.CheckAudience != "" && after.CheckAudience != before.CheckAudience {
		notes = append(notes,
			fmt.Sprintf("%s: tell the checker at %s its audience %s", after.Key, hostOf(after.CheckUrl), after.CheckAudience),
			fmt.Sprintf("    to try it: pgmandate checker -tenant %s -audience %s -facts facts.json", tenantOf(after.CheckAudience), after.CheckAudience))
	}
	return notes
}

// registered says what registering an agent of the file does.
func registered(a Agent, revokedBefore bool) []string {
	lines := []string{"registered, " + modeText(a.Mode, a.OnlyProposes) + ". It gets no token here: pgmandate agent token issues one"}
	if revokedBefore {
		lines = append(lines, "An agent of that name was revoked before: this is a new one, with a new id and none of its mandates")
	}
	return lines
}

func modeText(mode string, onlyProposes bool) string {
	switch {
	case mode == agents.ModeLive:
		return "live"
	case onlyProposes:
		return "in dry run, only proposing"
	}
	return "in dry run"
}

func publicKeys(keys []actions.FactKey) []string {
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k.Public)
	}
	return out
}

func keyIds(keys []actions.FactKey) []string {
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k.Kid)
	}
	sort.Strings(out)
	return out
}

// sameJson says whether two JSON texts say the same, whatever their
// spacing, the order of their keys and the way a number is written: 1,
// 1.0 and 1e0 are one number, and a whole number past 53 bits is not
// rounded into its neighbour. None equals none.
func sameJson(a, b json.RawMessage) bool {
	if len(a) == 0 || len(b) == 0 {
		return len(a) == len(b)
	}
	read := func(raw json.RawMessage) (any, bool) {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		var value any
		return value, decoder.Decode(&value) == nil
	}
	left, okLeft := read(a)
	right, okRight := read(b)
	if !okLeft || !okRight {
		return bytes.Equal(a, b)
	}
	return sameValue(left, right)
}

func sameValue(a, b any) bool {
	switch left := a.(type) {
	case json.Number:
		right, ok := b.(json.Number)
		if !ok {
			return false
		}
		// Exactly, as fractions: no float is in between.
		l, okLeft := new(big.Rat).SetString(left.String())
		r, okRight := new(big.Rat).SetString(right.String())
		if !okLeft || !okRight {
			return left == right
		}
		return l.Cmp(r) == 0
	case map[string]any:
		right, ok := b.(map[string]any)
		if !ok || len(left) != len(right) {
			return false
		}
		for key, value := range left {
			other, has := right[key]
			if !has || !sameValue(value, other) {
				return false
			}
		}
		return true
	case []any:
		right, ok := b.([]any)
		if !ok || len(left) != len(right) {
			return false
		}
		for i := range left {
			if !sameValue(left[i], right[i]) {
				return false
			}
		}
		return true
	}
	return a == b
}

func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return raw
}

func sorted(list []string) []string {
	out := slices.Clone(list)
	sort.Strings(out)
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func countFunc[T any](list []T, match func(T) bool) int {
	n := 0
	for _, e := range list {
		if match(e) {
			n++
		}
	}
	return n
}

// Text is the plan as a person reads it before applying.
func (p Plan) Text() string { return p.text(true) }

// Same says whether two plans would do the same: what an answer given to
// one is an answer to. How much a mandate has been used is left out of it,
// since that moves with every execution while a question stands.
func (p Plan) Same(o Plan) bool { return p.text(false) == o.text(false) }

func (p Plan) text(counts bool) string {
	var b strings.Builder
	for _, kind := range []string{KindAction, KindAgent, KindMandate} {
		first := true
		for _, c := range p.Changes {
			if c.Kind != kind {
				continue
			}
			if first {
				fmt.Fprintf(&b, "%ss\n", kind)
				first = false
			}
			fmt.Fprintf(&b, "  %s %s\n", c.Op, c.Name)
			for _, line := range c.Lines {
				fmt.Fprintf(&b, "      %s\n", line)
			}
			if counts {
				for _, line := range c.Counts {
					fmt.Fprintf(&b, "      %s\n", line)
				}
			}
		}
	}
	if len(p.Left) > 0 {
		b.WriteString("not in the file, left as they are\n")
		for _, l := range p.Left {
			fmt.Fprintf(&b, "  %s\n", l)
		}
	}
	if len(p.Notes) > 0 {
		b.WriteString("to know\n")
		for _, note := range p.Notes {
			fmt.Fprintf(&b, "  %s\n", note)
		}
	}
	if len(p.Problems) > 0 {
		b.WriteString("cannot be applied as written\n")
		for _, problem := range p.Problems {
			fmt.Fprintf(&b, "  ! %s\n", problem)
		}
	}
	return b.String()
}
