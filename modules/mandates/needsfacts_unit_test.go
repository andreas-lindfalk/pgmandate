package mandates

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// A condition that needs facts never holds without them, for any payload;
// one that does not need them may hold without them.
func TestAConditionThatNeedsFactsNeverHoldsWithoutThem(t *testing.T) {
	var payloads []json.RawMessage
	for _, p := range []string{`{}`, `{"amount": 5}`, `{"amount": 500}`, `{"amount": "x"}`, `{"days": 3, "amount": 1}`} {
		payloads = append(payloads, json.RawMessage(p))
	}
	for condition, needs := range map[string]bool{
		`facts.paid <= 500`:                                         true,
		`facts.paid <= 500 && payload.amount <= 200`:                true,
		`payload.amount <= 200 && has(facts.paid)`:                  true,
		`facts.paid <= 500 || facts.open == true`:                   true,
		`!(facts.paid <= 500)`:                                      true,
		`!has(facts.paid)`:                                          false,
		`facts.paid <= 500 || payload.amount <= 200`:                false,
		`payload.amount <= 200`:                                     false,
		`action == "a.b"`:                                           false,
		`(facts.paid <= 500 || facts.x == 1) && payload.amount < 9`: true,
	} {
		plan, err := CompileCondition(condition)
		require.NoError(t, err, condition)
		require.Equal(t, needs, plan.NeedsFacts(), condition)
		holdsSomewhere := false
		for _, payload := range payloads {
			if plan.HoldsWith("a.b", payload, nil) {
				holdsSomewhere = true
			}
		}
		if needs {
			require.False(t, holdsSomewhere, "%s needs facts, so it never holds without them", condition)
		}
	}
}
