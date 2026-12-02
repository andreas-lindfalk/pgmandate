package proposals

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
)

func conditioned(t *testing.T, m mandates.Mandate, condition string) mandates.Mandate {
	t.Helper()
	m.Id = uuid.New()
	out, err := m.WithCondition(condition)
	require.NoError(t, err)
	return out
}

func TestAutonomyOfAnAction(t *testing.T) {
	medium := Action{Key: "tickets.create", Risk: mandates.RiskMedium, MayExecute: true}
	upToMedium := mandates.Mandate{Id: uuid.New(), Actions: []string{"tickets.*"}, MaxRisk: mandates.RiskMedium}
	upToLow := mandates.Mandate{Id: uuid.New(), Actions: []string{"tickets.create"}, MaxRisk: mandates.RiskLow}
	conditional := conditioned(t, mandates.Mandate{Actions: []string{"*"}, MaxRisk: mandates.RiskMedium}, "payload.days <= 7")
	assessed := Action{Key: "refunds.issue", Risk: mandates.RiskHigh, MayExecute: true, Assess: func(json.RawMessage) string { return mandates.RiskLow }}

	for name, c := range map[string]struct {
		action   Action
		live     []mandates.Mandate
		executes bool
		want     Autonomy
	}{
		"covered": {medium, []mandates.Mandate{upToMedium}, true, Autonomy{Autonomous: true, MaxRisk: mandates.RiskMedium}},
		"covered only under a condition": {medium, []mandates.Mandate{conditional}, true,
			Autonomy{Autonomous: true, MaxRisk: mandates.RiskMedium, Conditional: true}},
		"one without a condition is enough": {medium, []mandates.Mandate{conditional, upToMedium}, true, Autonomy{Autonomous: true, MaxRisk: mandates.RiskMedium}},
		"no mandate":                        {medium, nil, true, Autonomy{Family: FamilyNoMandate, Why: mandates.SkipNoMandate}},
		"risk above": {medium, []mandates.Mandate{upToLow}, true,
			Autonomy{Family: FamilyNoMandate, Why: mandates.SkipRiskAbove, MaxRisk: mandates.RiskLow}},
		"never delegated": {Action{Key: "tickets.create", Risk: mandates.RiskLow}, []mandates.Mandate{upToMedium}, true,
			Autonomy{Family: FamilyPersonDecides, Why: SkipNotExecutable, MaxRisk: mandates.RiskMedium}},
		"high risk": {Action{Key: "tickets.create", Risk: mandates.RiskHigh, MayExecute: true}, []mandates.Mandate{upToMedium}, true,
			Autonomy{Family: FamilyPersonDecides, Why: SkipNotExecutable, MaxRisk: mandates.RiskMedium}},
		"not connected": {Action{Key: "tickets.create", Risk: mandates.RiskLow, MayExecute: true, NotConnected: true}, []mandates.Mandate{upToMedium}, true,
			Autonomy{Family: FamilyAttention, Why: SkipNotConnected, MaxRisk: mandates.RiskMedium}},
		"no executions here": {medium, []mandates.Mandate{upToMedium}, false,
			Autonomy{Family: FamilyAttention, Why: WhyIdle, MaxRisk: mandates.RiskMedium}},
		"assessed": {assessed, []mandates.Mandate{{Actions: []string{"refunds.*"}, MaxRisk: mandates.RiskLow}}, true,
			Autonomy{Autonomous: true, MaxRisk: mandates.RiskLow, Assessed: true}},
		"assessed, no mandate": {assessed, []mandates.Mandate{upToMedium}, true,
			Autonomy{Family: FamilyNoMandate, Why: mandates.SkipNoMandate, Assessed: true}},
	} {
		require.Equal(t, c.want, AutonomyOf(c.action, c.live, nil, c.executes), name)
	}
}

// An action decided on facts runs only on confirmed facts, and not at all
// without a checker; a mandate the execution passes over allows nothing.
func TestAutonomyFollowsTheFactsGate(t *testing.T) {
	checked := &FactsSpec{CheckUrl: "https://checker.example/", KeyIds: []string{"0123456789abcdef"}}
	refund := Action{Key: "orders.refund", Risk: mandates.RiskLow, MayExecute: true, Facts: checked}
	plain := mandates.Mandate{Id: uuid.New(), Actions: []string{"orders.*"}, MaxRisk: mandates.RiskLow}

	got := AutonomyOf(refund, []mandates.Mandate{plain}, nil, true)
	require.True(t, got.Autonomous)
	require.True(t, got.FactsRequired, "only on facts a checker confirms")

	noChecker := refund
	noChecker.Facts = &FactsSpec{}
	got = AutonomyOf(noChecker, []mandates.Mandate{plain}, nil, true)
	require.Equal(t, Autonomy{Family: FamilyFacts, Why: SkipFactsMissing, MaxRisk: mandates.RiskLow}, got, "facts declared, nothing to confirm them: every proposal waits")

	factsOnly := refund
	factsOnly.Facts = &FactsSpec{CheckUrl: checked.CheckUrl, KeyIds: checked.KeyIds, FactsOnly: true, ClaimFields: []string{"order"}}
	readsAmount := conditioned(t, plain, "payload.amount <= 500")
	got = AutonomyOf(factsOnly, []mandates.Mandate{readsAmount}, nil, true)
	require.Equal(t, mandates.SkipConditionReadsClaims, got.Why, "passed over, as an execution would")
	require.Equal(t, FamilyNoMandate, got.Family)
	readsOrder := conditioned(t, plain, `payload.order == "o-1" && facts.paid <= 50`)
	require.True(t, AutonomyOf(factsOnly, []mandates.Mandate{readsAmount, readsOrder}, nil, true).Autonomous, "a mandate reading only claim fields still allows")

	noFacts := Action{Key: "orders.refund", Risk: mandates.RiskLow, MayExecute: true}
	needsFacts := conditioned(t, plain, "facts.paid <= 50")
	got = AutonomyOf(noFacts, []mandates.Mandate{needsFacts}, nil, true)
	require.Equal(t, mandates.SkipConditionUnmet, got.Why, "a condition that needs facts never holds for an action without them")
}

// With the budgets known, a spent mandate allows nothing more this month: an
// action runs on what has budget left, conditions included.
func TestAutonomyCountsTheBudgets(t *testing.T) {
	medium := Action{Key: "tickets.create", Risk: mandates.RiskMedium, MayExecute: true}
	unconditional := mandates.Mandate{Id: uuid.New(), Actions: []string{"tickets.*"}, MaxRisk: mandates.RiskMedium}
	conditional := conditioned(t, mandates.Mandate{Actions: []string{"tickets.*"}, MaxRisk: mandates.RiskMedium}, "payload.days <= 7")
	low := mandates.Mandate{Id: uuid.New(), Actions: []string{"tickets.*"}, MaxRisk: mandates.RiskLow}
	live := []mandates.Mandate{unconditional, conditional, low}

	got := AutonomyOf(medium, live, map[uuid.UUID]int64{unconditional.Id: 0, conditional.Id: 3, low.Id: 9}, true)
	require.True(t, got.Autonomous)
	require.False(t, got.BudgetSpent)
	require.True(t, got.Conditional, "the mandate without a condition is spent: only the conditional one has room")

	got = AutonomyOf(medium, live, map[uuid.UUID]int64{low.Id: 9}, true)
	require.True(t, got.BudgetSpent, "every mandate that allows medium risk is spent; the low one cannot allow it")

	assessed := Action{Key: "refunds.issue", Risk: mandates.RiskHigh, MayExecute: true, Assess: func(json.RawMessage) string { return mandates.RiskLow }}
	got = AutonomyOf(assessed, []mandates.Mandate{
		{Id: unconditional.Id, Actions: []string{"refunds.*"}, MaxRisk: mandates.RiskMedium},
		{Id: low.Id, Actions: []string{"refunds.*"}, MaxRisk: mandates.RiskLow},
	}, map[uuid.UUID]int64{low.Id: 9}, true)
	require.False(t, got.BudgetSpent, "an assessed action may be assessed low, and run under the low one")
}

// The reason follows the execution's order (mandates.ResolveFor): coverage,
// then risk, then mandates passed over, then conditions.
func TestAutonomyGivesTheExecutionsReason(t *testing.T) {
	checked := &FactsSpec{CheckUrl: "https://checker.example/", KeyIds: []string{"0123456789abcdef"}, FactsOnly: true, ClaimFields: []string{"order"}}
	refund := Action{Key: "orders.refund", Risk: mandates.RiskMedium, MayExecute: true, Facts: checked}
	lowReadsAmount := conditioned(t, mandates.Mandate{Actions: []string{"orders.*"}, MaxRisk: mandates.RiskLow}, "payload.amount <= 500")
	mediumReadsAmount := conditioned(t, mandates.Mandate{Actions: []string{"orders.*"}, MaxRisk: mandates.RiskMedium}, "payload.amount <= 500")
	lowPlain := mandates.Mandate{Id: uuid.New(), Actions: []string{"orders.*"}, MaxRisk: mandates.RiskLow}

	require.Equal(t, mandates.SkipRiskAbove, AutonomyOf(refund, []mandates.Mandate{lowReadsAmount}, nil, true).Why,
		"no mandate allows medium risk: the risk is the reason, before what the condition reads")
	got := AutonomyOf(refund, []mandates.Mandate{lowPlain, mediumReadsAmount}, nil, true)
	require.Equal(t, mandates.SkipConditionReadsClaims, got.Why, "the one that allows the risk is passed over")
	require.Equal(t, mandates.RiskLow, AutonomyOf(refund, []mandates.Mandate{lowPlain}, nil, true).MaxRisk, "risk above names the highest risk covered")
}
