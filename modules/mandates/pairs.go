package mandates

import (
	"encoding/json"
	"strings"
)

// Pair pairs a claim in a payload with a fact a checker attests
// (docs/design-facts.md): a dotted path into each, as a field's path is
// written, such as amount with amount_paid.
type Pair struct {
	Claim string `json:"claim"`
	Fact  string `json:"fact"`
}

// Disagreeing lists the pairs whose claim disagrees with its fact, in the
// order given. A pair disagrees when both are present and differ, and when
// only one of the two is present: an agent that leaves out a paired claim,
// or a checker that leaves out a paired fact, is not taken on trust. Both
// missing agree. Values compare as JSON does: numbers by value (50 and
// 50.0 agree), strings by their bytes, objects and arrays whole. The
// database's mandate.fact_pairs_agree is the same, and a test runs both on
// the same cases. A payload or facts that are not JSON objects disagree
// with every pair.
func Disagreeing(pairs []Pair, payload, facts json.RawMessage) []Pair {
	if len(pairs) == 0 {
		return nil
	}
	claims, okClaims := decodeJson(payload)
	values, okFacts := decodeJson(facts)
	var out []Pair
	for _, pair := range pairs {
		if !okClaims || !okFacts {
			out = append(out, pair)
			continue
		}
		claim, hasClaim := at(claims, pair.Claim)
		fact, hasFact := at(values, pair.Fact)
		switch {
		case !hasClaim && !hasFact:
		case hasClaim != hasFact || !sameJson(claim, fact):
			out = append(out, pair)
		}
	}
	return out
}

// at is the value at a dotted path, through objects only.
func at(value any, path string) (any, bool) {
	current := value
	for _, key := range strings.Split(path, ".") {
		object, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		if current, ok = object[key]; !ok {
			return nil, false
		}
	}
	return current, true
}

// sameJson compares two decoded JSON values as jsonb's = does.
func sameJson(left, right any) bool {
	if jsonKind(left) != jsonKind(right) {
		return false
	}
	switch l := left.(type) {
	case nil:
		return true
	case json.Number:
		cmp, ok := compareDecimals(string(l), string(right.(json.Number)))
		return ok && cmp == 0
	case string:
		return l == right.(string)
	case bool:
		return l == right.(bool)
	case []any:
		r := right.([]any)
		if len(l) != len(r) {
			return false
		}
		for i := range l {
			if !sameJson(l[i], r[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		r := right.(map[string]any)
		if len(l) != len(r) {
			return false
		}
		for key, value := range l {
			other, ok := r[key]
			if !ok || !sameJson(value, other) {
				return false
			}
		}
		return true
	}
	return false
}
