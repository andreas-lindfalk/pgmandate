package pgmandate

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

// Tests a mandate carries (docs/design-try-second-round.md, 6). An owner
// gives a mandate examples: payloads it must allow, and payloads that must
// wait for a person. Each is judged as an execution would judge a
// proposal with that payload under this mandate alone
// (proposals.JudgeExample), at the grant, when the examples change, and
// when an action they name is defined again. The database holds the part
// it can evaluate (schema 0026).

// ExampleResult is an example as judged against the actions.
type ExampleResult struct {
	Example mandates.Example
	// Judged is false for an action that is builtin code this process
	// does not have, such as the command line serving an embedded host's
	// tenant: it is not judged here, as a grant's check does not judge it.
	Judged bool
	// Reason is why it would wait for a person, "" when it would be
	// allowed.
	Reason string
	// Unmet, for a condition not met, are the comparisons that stood in
	// the way, each with the value it found.
	Unmet []string
}

// Holds says whether it does what it expects, or was not judged here.
func (r ExampleResult) Holds() bool {
	return !r.Judged || r.Example.Holds(r.Reason)
}

// Loosened says whether an example that must wait would be allowed: what
// a change of an action may not do.
func (r ExampleResult) Loosened() bool {
	return r.Judged && r.Example.Expect == mandates.ExpectWait && r.Reason == ""
}

// Got says what the example would do, in a few words.
func (r ExampleResult) Got() string {
	switch {
	case !r.Judged:
		return "is not judged here: its action is builtin code this process does not have"
	case r.Reason == "":
		return "would be allowed"
	case len(r.Unmet) > 0:
		return fmt.Sprintf("would wait for %s (%s)", r.Reason, strings.Join(r.Unmet, "; "))
	}
	return "would wait for " + r.Reason
}

// String says it whole, for a refusal or a note.
func (r ExampleResult) String() string {
	return fmt.Sprintf("the example %q expects %s, and %s", r.Example.Name, r.Example.Expected(), r.Got())
}

// exampleLookup finds an action as an example is judged against it:
// whether it is registered, and whether this process can judge it.
type exampleLookup func(key string) (action Action, found, judged bool, err error)

// exampleAction is resolve for an example: a definition with builtin code
// this process does not have cannot be judged here.
func (k *Kernel) exampleAction(key string, defined actions.Action, err error) (Action, bool, bool, error) {
	k.mu.RLock()
	_, hasCode := k.builtin[key]
	k.mu.RUnlock()
	if err == nil && defined.RemovedAt == nil && defined.ConnectorKind == actions.ConnectorBuiltin && !hasCode {
		return Action{}, false, false, nil
	}
	action, found, err := k.resolve(key, defined, err)
	return action, found, true, err
}

// lookupNow finds the actions as they are now.
func (k *Kernel) lookupNow(ctx context.Context) exampleLookup {
	return func(key string) (Action, bool, bool, error) {
		defined, err := k.Actions.Get(ctx, key)
		return k.exampleAction(key, defined, err)
	}
}

// lookupIn finds them inside the caller's transaction.
func (k *Kernel) lookupIn(ctx context.Context, tx pgx.Tx) exampleLookup {
	return func(key string) (Action, bool, bool, error) {
		defined, err := k.Actions.GetIn(ctx, tx, key)
		return k.exampleAction(key, defined, err)
	}
}

// lookupOver finds them among the definitions given, as a setup that is
// only planned will have them, and as builtin code where none is given.
func (k *Kernel) lookupOver(definitions []actions.Action) exampleLookup {
	return func(key string) (Action, bool, bool, error) {
		at := slices.IndexFunc(definitions, func(d actions.Action) bool { return d.Key == key })
		if at < 0 {
			return k.exampleAction(key, actions.Action{}, fault.New(fault.NotFound, "no such action"))
		}
		return k.exampleAction(key, definitions[at], nil)
	}
}

// checkGiven refuses an example an agent could not propose: a payload
// that does not fit its action's schema, whatever it expects, since a wait
// that waits because its payload is malformed tests nothing; facts for an
// action that declares none; facts that do not fit its facts schema.
func checkGiven(examples []mandates.Example, lookup exampleLookup) error {
	for _, e := range examples {
		action, found, judged, err := lookup(e.Action)
		if err != nil {
			return err
		}
		if !found || !judged {
			continue
		}
		if err := proposals.ExamplePayloadError(action, e.Payload); err != nil {
			return fault.New(fault.InvalidArgument, fmt.Sprintf("the example %q: %s", e.Name, fault.Message(err)))
		}
		if len(e.Facts) == 0 {
			continue
		}
		if action.Facts == nil {
			return fault.New(fault.InvalidArgument, fmt.Sprintf("the example %q gives facts, and %s declares none", e.Name, e.Action))
		}
		compiled, err := actions.Compile(action.Facts.Schema)
		if err != nil {
			return err
		}
		if _, err := validator(compiled)(e.Facts); err != nil {
			return fault.New(fault.InvalidArgument, fmt.Sprintf("the example %q: its facts do not match the facts schema of %s: %v", e.Name, e.Action, err))
		}
	}
	return nil
}

// judgeExamples judges each example under the mandate alone.
func judgeExamples(m Mandate, examples []mandates.Example, lookup exampleLookup) ([]ExampleResult, error) {
	out := make([]ExampleResult, 0, len(examples))
	for _, e := range examples {
		action, found, judged, err := lookup(e.Action)
		if err != nil {
			return nil, err
		}
		r := ExampleResult{Example: e, Judged: judged}
		if judged {
			r.Reason, r.Unmet = proposals.JudgeExample(action, found, m, e)
		}
		out = append(out, r)
	}
	return out, nil
}

// failing are the results that do not hold, as sentences.
func failing(results []ExampleResult) []string {
	var out []string
	for _, r := range results {
		if !r.Holds() {
			out = append(out, r.String())
		}
	}
	return out
}

// errExamplesFail refuses a grant, or a change of examples, an example
// stands in the way of. There is no anyway: the person wrote it to catch
// exactly this.
func errExamplesFail(lines []string) error {
	return fault.New(fault.FailedPrecondition, "an example of the mandate does not hold: "+strings.Join(lines, "; ")+
		". Change the condition or the example; an example is not granted anyway")
}

// exampleKeys are the actions the examples name, each once, in order.
func exampleKeys(examples []mandates.Example) []string {
	var keys []string
	for _, e := range examples {
		if !slices.Contains(keys, e.Action) {
			keys = append(keys, e.Action)
		}
	}
	slices.Sort(keys)
	return keys
}

// holdExamples is what a transaction that writes a mandate's examples runs
// before it locks or writes the mandate: it locks the actions they name,
// as an execution locks its action, and judges them as those actions are,
// so no change of an action commits between the judgement and the write.
func (k *Kernel) holdExamples(ctx context.Context, tx pgx.Tx, m Mandate, examples []mandates.Example) ([]ExampleResult, error) {
	if len(examples) == 0 {
		return nil, nil
	}
	if err := k.Mandates.LockActionsIn(ctx, tx, exampleKeys(examples)); err != nil {
		return nil, err
	}
	lookup := k.lookupIn(ctx, tx)
	if err := checkGiven(examples, lookup); err != nil {
		return nil, err
	}
	results, err := judgeExamples(m, examples, lookup)
	if err != nil {
		return nil, err
	}
	if lines := failing(results); len(lines) > 0 {
		return results, errExamplesFail(lines)
	}
	return results, nil
}

// CheckExamples judges a draft's examples against the actions as they are
// now, as a grant would, while a person writes them: the draft's terms and
// the examples' shape are checked first, and an example an agent could not
// propose is refused. Any person of the tenant may; nothing is written.
func (k *Kernel) CheckExamples(ctx context.Context, draft mandates.Draft, examples []mandates.Example) ([]ExampleResult, error) {
	m, checked, err := mandates.DraftExamples(draft, examples)
	if err != nil {
		return nil, err
	}
	lookup := k.lookupNow(ctx)
	if err := checkGiven(checked, lookup); err != nil {
		return nil, err
	}
	return judgeExamples(m, checked, lookup)
}

// JudgeExamples judges a mandate's examples against the actions as they
// are now: whether each still holds. A mandate that is not in force has
// none judged.
func (k *Kernel) JudgeExamples(ctx context.Context, list []Mandate) (map[uuid.UUID][]ExampleResult, error) {
	out := map[uuid.UUID][]ExampleResult{}
	seen := map[string]struct {
		action        Action
		found, judged bool
	}{}
	now := k.lookupNow(ctx)
	// Each action read once for all the mandates.
	lookup := func(key string) (Action, bool, bool, error) {
		if s, ok := seen[key]; ok {
			return s.action, s.found, s.judged, nil
		}
		action, found, judged, err := now(key)
		if err == nil {
			seen[key] = struct {
				action        Action
				found, judged bool
			}{action, found, judged}
		}
		return action, found, judged, err
	}
	at := time.Now()
	for _, m := range list {
		if len(m.Examples) == 0 || m.RevokedAt != nil || !m.ValidUntil.After(at) {
			continue
		}
		results, err := judgeExamples(m, m.Examples, lookup)
		if err != nil {
			return nil, err
		}
		out[m.Id] = results
	}
	return out, nil
}

// SetMandateExamples changes the examples of a mandate in force, in place,
// as an owner: the new set must hold, against the actions as they are. Its
// budget and its "at most" keep counting. The change is logged, the
// examples by digest.
func (k *Kernel) SetMandateExamples(ctx context.Context, id uuid.UUID, examples []mandates.Example) (Mandate, []ExampleResult, error) {
	var results []ExampleResult
	m, err := k.Mandates.SetExamples(ctx, id, examples, func(ctx context.Context, tx pgx.Tx, m Mandate, checked []mandates.Example) error {
		var err error
		results, err = k.holdExamples(ctx, tx, m, checked)
		return err
	})
	if err != nil {
		return Mandate{}, nil, err
	}
	return m, results, nil
}

// onActionDefined runs in the transaction that defines an action, once its
// row is written: the examples that name it, of every mandate in force
// that covers it, are judged against it as it now is. One that must wait
// and would now be allowed refuses the change: the action has become
// looser than a person said the mandate may be. One that must be allowed
// and would now wait does not: a stricter action, such as a risk raised
// during an incident, must never be stood in the way of. Its mandate is
// then marked when it is read (JudgeExamples).
func (k *Kernel) onActionDefined(ctx context.Context, tx pgx.Tx, key string) error {
	covering, err := k.Mandates.LiveCoveringIn(ctx, tx, key)
	if err != nil {
		return err
	}
	lookup := k.lookupIn(ctx, tx)
	var loosened []string
	for _, m := range covering {
		var named []mandates.Example
		for _, e := range m.Examples {
			if e.Action == key {
				named = append(named, e)
			}
		}
		if len(named) == 0 {
			continue
		}
		results, err := judgeExamples(m, named, lookup)
		if err != nil {
			return err
		}
		for _, r := range results {
			if r.Loosened() {
				loosened = append(loosened, fmt.Sprintf("mandate %s (%s): the example %q, which must wait, would be allowed", m.PolicyRef, m.Id.String()[:8], r.Example.Name))
			}
		}
	}
	if len(loosened) > 0 {
		return fault.New(fault.FailedPrecondition, "this definition would let a mandate allow what its owner said must wait for a person: "+
			strings.Join(loosened, "; ")+". Change the example first, or the mandate")
	}
	return nil
}

// ExamplesNoLongerHolding says, of the mandates in force that cover the
// action, which have an example of it that no longer holds: what a
// definition that made the action stricter is told.
func (k *Kernel) ExamplesNoLongerHolding(ctx context.Context, key string) ([]string, error) {
	live, err := k.Mandates.List(ctx, false)
	if err != nil {
		return nil, err
	}
	var covering []Mandate
	for _, m := range live {
		if m.Covers(key) {
			covering = append(covering, m)
		}
	}
	judged, err := k.JudgeExamples(ctx, covering)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range covering {
		for _, r := range judged[m.Id] {
			// Only the examples of this action: another's that no longer
			// holds was not made so by this definition.
			if r.Example.Action == key && !r.Holds() {
				out = append(out, fmt.Sprintf("mandate %s (%s) has an example that no longer holds: %s", m.PolicyRef, m.Id.String()[:8], r))
			}
		}
	}
	return out, nil
}
