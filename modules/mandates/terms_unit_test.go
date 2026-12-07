package mandates

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// The comparisons that stood in the way, as a try counts them
// (docs/design-try-second-round.md, 3), from a table written by hand.
func TestTheTermsNameWhatStoodInTheWay(t *testing.T) {
	type term = UnmetTerm
	for _, c := range []struct {
		name, condition, payload, facts string
		holds                           bool
		want                            []term
	}{
		{name: "and, both failing: neither alone", condition: `payload.a == 1 && payload.b == 2`, payload: `{"a": 2, "b": 3}`,
			want: []term{{Text: "payload.a == 1"}, {Text: "payload.b == 2"}}},
		{name: "or, both failing: each alone", condition: `payload.a == 1 || payload.b == 2`, payload: `{"a": 2, "b": 3}`,
			want: []term{{Text: "payload.a == 1", Alone: true}, {Text: "payload.b == 2", Alone: true}}},
		{name: "and, one failing", condition: `payload.a == 1 && payload.b == 2`, payload: `{"a": 2, "b": 2}`,
			want: []term{{Text: "payload.a == 1", Alone: true}}},
		{name: "a missing field is unknown", condition: `payload.amount <= 200`, payload: `{}`,
			want: []term{{Text: "payload.amount <= 200", Unknown: true, Alone: true}}},
		{name: "a field of another type is unknown", condition: `payload.amount <= 200 && payload.reason == "damaged"`, payload: `{"amount": "300", "reason": "late"}`,
			want: []term{{Text: "payload.amount <= 200", Unknown: true}, {Text: `payload.reason == "damaged"`}}},
		{name: "an in over values of another kind is unknown", condition: `payload.tier in ["gold", "silver"]`, payload: `{"tier": 3}`,
			want: []term{{Text: `payload.tier in ["gold", "silver"]`, Unknown: true, Alone: true}}},
		{name: "a negated and fails through each part, as an or", condition: `!(payload.vip == true && payload.amount > 100)`, payload: `{"vip": true, "amount": 200}`,
			want: []term{{Text: "!(payload.vip == true)", Alone: true}, {Text: "!(payload.amount > 100)", Alone: true}}},
		{name: "a negated or fails through the part that held", condition: `!(payload.vip == true || payload.amount > 100)`, payload: `{"vip": false, "amount": 200}`,
			want: []term{{Text: "!(payload.amount > 100)", Alone: true}}},
		{name: "a comparison over facts", condition: `facts.amount_paid <= 50 && payload.reason == "damaged"`, payload: `{"reason": "damaged"}`, facts: `{"amount_paid": 60}`,
			want: []term{{Text: "facts.amount_paid <= 50", Alone: true}}},
		{name: "a comparison over facts, when none were attested", condition: `facts.amount_paid <= 50 && payload.reason == "damaged"`, payload: `{"reason": "late"}`,
			want: []term{{Text: "facts.amount_paid <= 50", Unknown: true}, {Text: `payload.reason == "damaged"`}}},
		{name: "a comparison the condition has twice is one term, loosened everywhere", condition: `(payload.a == 1 && payload.b == 2) || (payload.a == 1 && payload.c == 3)`,
			payload: `{"a": 0, "b": 2, "c": 0}`,
			want:    []term{{Text: "payload.a == 1", Alone: true}, {Text: "payload.c == 3"}}},
		{name: "none alone where two stand in the way of each branch", condition: `payload.a == 1 && (payload.b == 2 || payload.c == 3)`, payload: `{"a": 0, "b": 0, "c": 0}`,
			want: []term{{Text: "payload.a == 1"}, {Text: "payload.b == 2"}, {Text: "payload.c == 3"}}},
		{name: "has, false", condition: `has(payload.note)`, payload: `{}`,
			want: []term{{Text: "has(payload.note)", Alone: true}}},
		{name: "has, under a not", condition: `!has(payload.note) && payload.a == 1`, payload: `{"note": "x", "a": 2}`,
			want: []term{{Text: "!(has(payload.note))"}, {Text: "payload.a == 1"}}},
		{name: "the action", condition: `action == "refunds.issue" || payload.a == 1`, payload: `{"a": 2}`,
			want: []term{{Text: `action == "refunds.issue"`, Alone: true}, {Text: "payload.a == 1", Alone: true}}},
		{name: "an unknown that a false decides is still in the way", condition: `payload.a == 1 && payload.b == 2`, payload: `{"b": 3}`,
			want: []term{{Text: "payload.a == 1", Unknown: true}, {Text: "payload.b == 2"}}},
		{name: "holds", condition: `payload.a == 1 || payload.b == 2`, payload: `{"a": 1}`, holds: true},
		{name: "not JSON: nothing holds, no term", condition: `payload.a == 1`, payload: `{`},
	} {
		t.Run(c.name, func(t *testing.T) {
			plan, err := CompileCondition(c.condition)
			require.NoError(t, err)
			var facts json.RawMessage
			if c.facts != "" {
				facts = json.RawMessage(c.facts)
			}
			holds, terms := NewTermReader(plan).Unmet("tickets.close", json.RawMessage(c.payload), facts)
			require.Equal(t, c.holds, holds)
			require.Equal(t, c.want, terms)
		})
	}
}

// A reader is made once and reads many payloads: one answer never leaks
// into the next.
func TestATermReaderReadsManyPayloads(t *testing.T) {
	plan, err := CompileCondition(`payload.a == 1 && payload.b == 2`)
	require.NoError(t, err)
	r := NewTermReader(plan)
	_, first := r.Unmet("x.y", json.RawMessage(`{"a": 2, "b": 3}`), nil)
	require.Len(t, first, 2)
	_, second := r.Unmet("x.y", json.RawMessage(`{"a": 1}`), nil)
	require.Equal(t, []UnmetTerm{{Text: "payload.b == 2", Unknown: true, Alone: true}}, second)
	holds, third := r.Unmet("x.y", json.RawMessage(`{"a": 1, "b": 2}`), nil)
	require.True(t, holds)
	require.Empty(t, third)
}
