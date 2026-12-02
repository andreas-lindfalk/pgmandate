package pgmandate

import (
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/andreas-lindfalk/pgmandate/modules/agents"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

// Explained is what an agent may do without a person, action by action, as
// its mandates stand now (docs/model.md).
type Explained struct {
	Agent agents.Agent
	// DryRun: nothing the agent proposes is carried out, whatever the
	// actions say; they say what would run once it is live.
	DryRun  bool
	Actions []ExplainedAction
	// NotJudged are the tenant's actions this process cannot judge: builtin
	// code of an embedded host it does not have, as on the command line.
	NotJudged []string
}

// ExplainedAction is one action for one agent.
type ExplainedAction struct {
	Action   string
	Risk     string
	Autonomy proposals.Autonomy
	// Mandates are the agent's mandates in force that cover the action,
	// newest first, with the budget each has left this month.
	Mandates []CoveringMandate
	// BudgetSpent: it would run without a person, and every mandate that
	// allows it has spent its budget for the month.
	BudgetSpent bool
	// Text says it in a sentence for the people who decide.
	Text string
}

// CoveringMandate is a mandate in force that covers an action.
type CoveringMandate struct {
	Mandate   mandates.Mandate
	Remaining int64
}

// Explain says, for each agent not revoked (or only the one named) and
// each action, whether its proposals run without a person, and if not,
// why. It is what the agent's list_actions says, worked out the same way
// (proposals.AutonomyOf), for the owner.
func (k *Kernel) Explain(ctx context.Context, agentId *uuid.UUID) ([]Explained, error) {
	all, err := k.Agents.List(ctx)
	if err != nil {
		return nil, err
	}
	var list []agents.Agent
	for _, a := range all {
		if agentId != nil && a.Id == *agentId && a.RevokedAt != nil {
			return nil, fault.New(fault.FailedPrecondition, "the agent is revoked: nothing it proposes runs, with or without a person")
		}
		if a.RevokedAt == nil && (agentId == nil || a.Id == *agentId) {
			list = append(list, a)
		}
	}
	if agentId != nil && len(list) == 0 {
		return nil, fault.New(fault.NotFound, "no such agent in this tenant")
	}
	ids := make([]uuid.UUID, 0, len(list))
	for _, a := range list {
		ids = append(ids, a.Id)
	}
	live, err := k.Mandates.LiveForAgents(ctx, ids)
	if err != nil {
		return nil, err
	}
	var mandateIds []uuid.UUID
	for _, ms := range live {
		for _, m := range ms {
			if !slices.Contains(mandateIds, m.Id) {
				mandateIds = append(mandateIds, m.Id)
			}
		}
	}
	spent, err := k.Mandates.SpentFor(ctx, mandateIds)
	if err != nil {
		return nil, err
	}
	actionList, err := k.ListActions(ctx)
	if err != nil {
		return nil, err
	}
	defined, err := k.Actions.List(ctx, false)
	if err != nil {
		return nil, err
	}
	var notJudged []string
	for _, d := range defined {
		if d.Key != proposals.NoneFits && !slices.ContainsFunc(actionList, func(a Action) bool { return a.Key == d.Key }) {
			notJudged = append(notJudged, d.Key)
		}
	}
	out := make([]Explained, 0, len(list))
	for _, a := range list {
		// Newest first, as the agent's list_actions and the mandates list
		// show them.
		slices.SortStableFunc(live[a.Id], func(x, y mandates.Mandate) int { return y.CreatedAt.Compare(x.CreatedAt) })
		e := Explained{Agent: a, DryRun: a.Mode == agents.ModeDryRun, NotJudged: notJudged}
		for _, action := range actionList {
			remaining := map[uuid.UUID]int64{}
			x := ExplainedAction{Action: action.Key, Risk: action.Risk}
			for _, m := range live[a.Id] {
				remaining[m.Id] = max(m.BudgetCount-spent[m.Id], 0)
				if m.Covers(action.Key) {
					x.Mandates = append(x.Mandates, CoveringMandate{Mandate: m, Remaining: remaining[m.Id]})
				}
			}
			x.Autonomy = proposals.AutonomyOf(action, live[a.Id], remaining, k.Executes())
			x.BudgetSpent = x.Autonomy.BudgetSpent
			x.Text = explainText(x)
			e.Actions = append(e.Actions, x)
		}
		out = append(out, e)
	}
	return out, nil
}

// explainText is an action's autonomy for one agent in a sentence.
func explainText(x ExplainedAction) string {
	a := x.Autonomy
	switch a.Why {
	case proposals.SkipNotConnected:
		return "Not connected to any system yet: nothing of it is carried out."
	case proposals.SkipNotExecutable:
		return "A person always decides it."
	case proposals.WhyIdle:
		return "A person decides: executions do not run on this server."
	case proposals.SkipFactsMissing:
		return "A person decides: it is decided on facts, and no checker is set up to confirm them."
	case mandates.SkipNoMandate:
		return "A person decides: no mandate covers it for this agent."
	case mandates.SkipConditionReadsClaims:
		return "A person decides: it is decided on facts only, and the conditions of the mandates covering it read the payload."
	case mandates.SkipConditionUnmet:
		return "A person decides: the conditions of the mandates covering it read facts, and it declares none."
	case mandates.SkipRiskAbove:
		return fmt.Sprintf("A person decides: it is %s risk, and the agent's mandates allow up to %s.", x.Risk, a.MaxRisk)
	}
	text := fmt.Sprintf("Runs without a person, up to %s risk, within the mandate's budget.", a.MaxRisk)
	if a.Assessed {
		text = fmt.Sprintf("Its risk depends on the payload: runs without a person when assessed at %s risk or below, within the mandate's budget.", a.MaxRisk)
	}
	if a.Conditional {
		text += " Only when the payload meets a mandate's condition; otherwise a person decides."
	}
	if a.FactsRequired {
		text += " Only when the checker confirms the facts."
	}
	if x.BudgetSpent {
		text += " The budget is spent this month, so a person decides until it starts again."
	}
	return text
}
