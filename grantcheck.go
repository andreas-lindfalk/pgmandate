package pgmandate

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/agents"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

// GrantCheck is what a grant would leave undone that the owner most likely
// meant: Problems make a grant that allows nothing as the owner meant it,
// and are refused unless the owner grants anyway; Notes are said and do
// not stop it (docs/design-plain-setup.md).
type GrantCheck struct {
	Problems []string
	Notes    []string
	// Examples are the grant's examples as judged, and Failing those that
	// do not hold, as sentences: a failing example refuses the grant, and
	// anyway does not reach it (docs/design-try-second-round.md, 6).
	Examples []ExampleResult
	Failing  []string
}

// CheckGrant looks at a grant against the actions and the agent as they
// are now: a pattern that names no action, a grant that can allow none of
// the actions it covers, a condition that needs facts an action does not
// declare, and an agent in dry run. Grant's own checks still hold; this
// writes nothing.
func (k *Kernel) CheckGrant(ctx context.Context, input mandates.Input) (GrantCheck, error) {
	defined, err := k.Actions.List(ctx, true)
	if err != nil {
		return GrantCheck{}, err
	}
	return k.CheckGrantOver(ctx, input, defined, nil)
}

// CheckGrantOver is CheckGrant against the definitions given, in place of
// the tenant's as they are now, and, when agent is not nil, against that
// agent in place of the one the grant names: what a grant would leave
// undone once a setup that is only planned is applied
// (docs/design-apply-file.md). A definition that is not stored yet has an
// id of its own, so its compiled schema is never taken for another's. It
// writes nothing.
func (k *Kernel) CheckGrantOver(ctx context.Context, input mandates.Input, definitions []actions.Action, agent *agents.Agent) (GrantCheck, error) {
	var check GrantCheck
	list, err := k.actionsFrom(definitions)
	if err != nil {
		return check, err
	}
	// The tenant's definitions too: a builtin action of an embedded host
	// is defined here, though this process, such as the command line, has
	// no code for it and cannot judge it.
	var defined []actions.Action
	for _, d := range definitions {
		if d.RemovedAt == nil {
			defined = append(defined, d)
		}
	}
	var covered []Action
	var unjudgedKeys []string
	for _, pattern := range input.Actions {
		matched := false
		for _, a := range list {
			if mandates.Covers([]string{pattern}, a.Key) {
				matched = true
				if !slices.ContainsFunc(covered, func(c Action) bool { return c.Key == a.Key }) {
					covered = append(covered, a)
				}
			}
		}
		for _, d := range defined {
			if d.Key != proposals.NoneFits && mandates.Covers([]string{pattern}, d.Key) && !slices.ContainsFunc(list, func(a Action) bool { return a.Key == d.Key }) {
				matched = true
				if !slices.Contains(unjudgedKeys, d.Key) {
					unjudgedKeys = append(unjudgedKeys, d.Key)
				}
			}
		}
		if !matched {
			check.Problems = append(check.Problems, fmt.Sprintf("%s names no action of this tenant", pattern))
		}
	}
	slices.SortFunc(covered, func(a, b Action) int { return strings.Compare(a.Key, b.Key) })

	// Whether it can allow any action it covers, as an execution would: the
	// draft mandate alone, through the same rules explain uses.
	draft := mandates.Mandate{Id: uuid.New(), AgentId: input.AgentId, Actions: input.Actions, MaxRisk: input.MaxRisk}
	if condition := strings.TrimSpace(input.Condition); condition != "" {
		if draft, err = draft.WithCondition(condition); err != nil {
			return check, err
		}
	}
	var blocked, unconnected []string
	allows := false
	for _, a := range covered {
		autonomy := proposals.AutonomyOf(a, []mandates.Mandate{draft}, nil, true)
		switch {
		case autonomy.Autonomous:
			allows = true
		case autonomy.Why == proposals.SkipNotConnected:
			// Its dry runs are judged by mandates now, and it is allowed once
			// it is connected: a note, not a problem.
			unconnected = append(unconnected, a.Key)
			allows = true
		default:
			blocked = append(blocked, fmt.Sprintf("%s (%s)", a.Key, whyNot(autonomy, a.Risk, input.MaxRisk)))
		}
	}
	// The examples, under the draft alone, against the actions given. One
	// an agent could not propose is refused as the grant would refuse it.
	if len(input.Examples) > 0 {
		examples, err := mandates.CheckExamples(input.Actions, input.Examples)
		if err != nil {
			return check, err
		}
		lookup := k.lookupOver(definitions)
		if err := checkGiven(examples, lookup); err != nil {
			return check, err
		}
		if check.Examples, err = judgeExamples(draft, examples, lookup); err != nil {
			return check, err
		}
		check.Failing = failing(check.Examples)
	}
	if len(unconnected) > 0 {
		check.Notes = append(check.Notes, strings.Join(unconnected, ", ")+" is not connected yet: the mandate judges its dry runs now, and allows it once it is connected")
	}
	if len(unjudgedKeys) > 0 {
		check.Notes = append(check.Notes, "not judged here, as builtin code this process does not have: "+strings.Join(unjudgedKeys, ", "))
	}
	switch {
	case len(blocked) > 0 && !allows && len(unjudgedKeys) == 0:
		check.Problems = append(check.Problems, "it can allow none of the actions it covers: "+strings.Join(blocked, ", "))
	case len(blocked) > 0:
		check.Notes = append(check.Notes, "it allows none of "+strings.Join(blocked, ", "))
	}

	switch {
	case agent != nil:
		if agent.Mode == agents.ModeDryRun {
			check.Notes = append(check.Notes, "the agent is in dry run: nothing it proposes is carried out until it is live")
		}
	case input.AgentId != nil:
		named, err := k.Agents.Get(ctx, *input.AgentId)
		if err == nil && named.Mode == agents.ModeDryRun {
			check.Notes = append(check.Notes, "the agent is in dry run: nothing it proposes is carried out until it is live")
		}
	default:
		check.Notes = append(check.Notes, "it covers every agent of the tenant, and they share its budget")
	}
	return check, nil
}

// whyNot says, in a few words, why the draft mandate alone cannot allow an
// action, for the grant's problems and notes.
func whyNot(a proposals.Autonomy, risk, maxRisk string) string {
	switch a.Why {
	case proposals.SkipNotExecutable:
		return "a person always decides it"
	case mandates.SkipRiskAbove:
		return fmt.Sprintf("%s risk, above the mandate's %s", risk, maxRisk)
	case mandates.SkipConditionReadsClaims:
		return "it is decided on facts only, and the condition reads other payload fields"
	case mandates.SkipConditionUnmet:
		return "the condition needs facts, and it declares none"
	case proposals.SkipFactsMissing:
		return "it is decided on facts, and no checker is set up to confirm them"
	}
	return a.Why
}

// GrantChecked grants a mandate after CheckGrant: with a problem, it is
// refused unless anyway, as FailedPrecondition naming every problem. It
// returns the check's notes, and when granted anyway its problems too. It returns the
// check's notes beside the mandate.
func (k *Kernel) GrantChecked(ctx context.Context, input mandates.Input, anyway bool) (Mandate, []string, error) {
	// Grant's own refusals first, so a grant wrong in its terms is told so.
	if err := k.Mandates.Validate(ctx, input); err != nil {
		return Mandate{}, nil, err
	}
	check, err := k.CheckGrant(ctx, input)
	if err != nil {
		return Mandate{}, nil, err
	}
	// A failing example first, and whatever anyway says: the owner wrote
	// it to say what they meant.
	if len(check.Failing) > 0 {
		return Mandate{}, nil, errExamplesFail(check.Failing)
	}
	if len(check.Problems) > 0 && !anyway {
		return Mandate{}, nil, fault.New(fault.FailedPrecondition, "this mandate would not do what it seems to: "+strings.Join(check.Problems, "; ")+". Grant it anyway if that is what you mean")
	}
	// The examples are judged again in the grant's transaction, with the
	// actions they name locked, so no change of one passes between.
	draft, _, err := mandates.DraftExamples(mandates.Draft{
		AgentId: input.AgentId, Actions: input.Actions, MaxRisk: input.MaxRisk, BudgetCount: input.BudgetCount, Condition: input.Condition, AtMost: input.AtMost,
	}, input.Examples)
	if err != nil {
		return Mandate{}, nil, err
	}
	m, err := k.Mandates.GrantWith(ctx, input, func(ctx context.Context, tx pgx.Tx, examples []mandates.Example) error {
		_, err := k.holdExamples(ctx, tx, draft, examples)
		return err
	})
	if err != nil {
		return Mandate{}, nil, err
	}
	// Granted anyway, the problems are still said.
	return m, append(check.Problems, check.Notes...), nil
}
