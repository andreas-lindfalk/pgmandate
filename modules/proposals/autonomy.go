package proposals

import (
	"slices"

	"github.com/google/uuid"

	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
)

// Autonomy is whether proposals of an action can be carried out without a
// person under an agent's mandates as they are now, and if not, why. The
// agent's list_actions and the owner's explain read it, so both say the
// same, and it follows the execution's own steps (docs/model.md).
type Autonomy struct {
	// Autonomous: a mandate can carry it out without a person, within its
	// budget, when Conditional only if the payload meets a condition, and
	// when FactsRequired only on confirmed facts.
	Autonomous bool
	// Family is why not, as the reasons' families name it; empty when
	// Autonomous.
	Family string
	// Why is the reason's code when not Autonomous: action_not_connected,
	// action_not_executable, facts_missing (no checker to confirm the
	// facts), no_mandate, condition_reads_claims, condition_not_met (every
	// covering mandate needs facts the action does not declare) or
	// risk_above_mandate; or WhyIdle when no executions run here.
	Why string
	// MaxRisk is the highest risk a mandate that can allow it allows, or
	// empty when none can.
	MaxRisk string
	// Assessed: the action's risk depends on the payload.
	Assessed bool
	// Conditional: every mandate that would allow it, with budget left, has
	// a condition.
	Conditional bool
	// FactsRequired: it runs only on facts a checker confirms.
	FactsRequired bool
	// BudgetSpent: it would run, and every mandate that would allow it has
	// spent its budget this month. Known only when the budgets are given.
	BudgetSpent bool
}

// WhyIdle is Autonomy.Why when no executions run on this server.
const WhyIdle = "idle"

// AutonomyOf works out an action's autonomy under live, the agent's mandates
// in force, with remaining, each mandate's executions left this month (nil
// when not known); executes says whether executions run here at all.
func AutonomyOf(action Action, live []mandates.Mandate, remaining map[uuid.UUID]int64, executes bool) Autonomy {
	a := Autonomy{Assessed: action.Assess != nil}
	// The mandates in the execution's own order (mandates.ResolveFor): those
	// that cover the action; of those, the ones that allow its risk (for an
	// action whose risk is assessed per payload, any risk may come out);
	// and of those, the ones it does not pass over: for an action held to
	// facts only, one whose condition reads other payload fields, and for an
	// action without facts, one whose condition cannot hold without them.
	var covering, atRisk, usable []mandates.Mandate
	passedOver := false
	for _, m := range live {
		if !m.Covers(action.Key) {
			continue
		}
		covering = append(covering, m)
		if !a.Assessed && !m.Allows(action.Risk) {
			continue
		}
		atRisk = append(atRisk, m)
		switch {
		case action.Facts != nil && m.PassedOver(action.Facts.FactsOnly, action.Facts.ClaimFields):
			passedOver = true
		case action.Facts == nil && m.NeedsFacts():
		default:
			usable = append(usable, m)
		}
	}
	// The highest risk said: of the mandates that can allow it, or when
	// none allows its risk, of those that cover it.
	said := usable
	if len(said) == 0 {
		said = covering
	}
	for _, m := range said {
		if mandates.RiskRank(m.MaxRisk) > mandates.RiskRank(a.MaxRisk) {
			a.MaxRisk = m.MaxRisk
		}
	}
	switch {
	case action.NotConnected:
		a.Family, a.Why = FamilyAttention, SkipNotConnected
	case !action.MayExecute || (action.Risk == mandates.RiskHigh && !a.Assessed):
		a.Family, a.Why = FamilyPersonDecides, SkipNotExecutable
	case !executes:
		a.Family, a.Why = FamilyAttention, WhyIdle
	case action.Facts != nil && (action.Facts.CheckUrl == "" || len(action.Facts.KeyIds) == 0):
		// Facts declared and nothing to confirm them: every proposal waits
		// with facts_missing.
		a.Family, a.Why = FamilyFacts, SkipFactsMissing
	case len(covering) == 0:
		a.Family, a.Why = FamilyNoMandate, mandates.SkipNoMandate
	case len(atRisk) == 0:
		a.Family, a.Why = FamilyNoMandate, mandates.SkipRiskAbove
	case len(usable) == 0 && passedOver:
		a.Family, a.Why = FamilyNoMandate, mandates.SkipConditionReadsClaims
	case len(usable) == 0:
		a.Family, a.Why = FamilyNoMandate, mandates.SkipConditionUnmet
	default:
		a.Autonomous = true
		a.FactsRequired = action.Facts != nil
	}
	if !a.Autonomous {
		return a
	}
	allowing := usable
	withBudget := allowing
	if remaining != nil {
		withBudget = slices.DeleteFunc(slices.Clone(allowing), func(m mandates.Mandate) bool { return remaining[m.Id] <= 0 })
		a.BudgetSpent = len(withBudget) == 0
		if a.BudgetSpent {
			withBudget = allowing
		}
	}
	a.Conditional = !slices.ContainsFunc(withBudget, func(m mandates.Mandate) bool { return m.Condition == "" })
	return a
}
