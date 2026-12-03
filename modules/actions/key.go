package actions

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

// checkKey holds a definition's key field and cap to their rules
// (docs/design-limits-per-key.md): the key field is a path the payload
// schema requires, as a string or an integer, so a proposal without its key
// is refused when it is made; and a cap needs a key field to count per.
func checkKey(input Input) error {
	if input.PerKey != nil {
		if err := input.PerKey.Check(); err != nil {
			return fault.New(fault.InvalidArgument, "the cap per key: "+err.Error())
		}
		if input.KeyField == "" {
			return fault.New(fault.InvalidArgument, "a cap per key needs a key field: the payload field that says whom or what a proposal is for")
		}
	}
	if input.KeyField == "" {
		return nil
	}
	if !ValidPath(input.KeyField) {
		return fault.New(fault.InvalidArgument, "the key field is a payload path of dotted names, such as customer_id or order.customer_id")
	}
	if len(input.Schema) == 0 {
		return fault.New(fault.InvalidArgument, "a key field needs a payload schema that requires it, so that no proposal is made without its key")
	}
	if _, required := keySchema(input.Schema, input.KeyField); !required {
		return fault.New(fault.InvalidArgument, "the payload schema must require the key field "+input.KeyField+
			", as a string or an integer: every object on its path lists it under required, and its type is string or integer")
	}
	return nil
}

// keySchema finds the schema of the field at a dotted path, and says
// whether the schema requires it as a string or an integer: each object on
// the way lists the next name under required, and the field's type is
// exactly string or integer. It reads the plain form only, properties and
// required; a field required through allOf or a reference is not found, and
// the definition is refused with how to write it.
func keySchema(schema json.RawMessage, path string) (map[string]any, bool) {
	var node map[string]any
	if err := json.Unmarshal(schema, &node); err != nil {
		return nil, false
	}
	for _, name := range strings.Split(path, ".") {
		properties, _ := node["properties"].(map[string]any)
		required, _ := node["required"].([]any)
		next, ok := properties[name].(map[string]any)
		if !ok || !slices.Contains(required, any(name)) {
			return nil, false
		}
		node = next
	}
	kind, _ := node["type"].(string)
	return node, kind == "string" || kind == "integer"
}

// KeyNotes are what an owner should know about an action's key field as it
// is defined, none of them a refusal: a key is compared exactly, so a text
// key that can be written in more than one way is more than one key; and a
// key that is neither paired with a fact nor what the receiver acts on is
// the agent's claim.
func (a Action) KeyNotes() []string {
	if a.KeyField == "" {
		return nil
	}
	var notes []string
	node, _ := keySchema(a.Schema, a.KeyField)
	if kind, _ := node["type"].(string); kind == "string" {
		_, pattern := node["pattern"]
		_, enum := node["enum"]
		_, format := node["format"]
		if !pattern && !enum && !format {
			notes = append(notes, "keys are compared exactly, and the schema gives "+a.KeyField+
				" no pattern: C-1, c-1 and \" C-1\" would be three keys. Give it a pattern, and have the receiver refuse an id in any other form")
		}
	}
	if len(a.FactsSchema) > 0 && !slices.ContainsFunc(a.FactPairs, func(p mandates.Pair) bool { return p.Claim == a.KeyField }) {
		notes = append(notes, "the key field "+a.KeyField+
			" is not paired with a fact: it is then the agent's claim, unless it is the id the receiver acts on")
	}
	return notes
}

// KeyChangeNotes say what a definition changed beyond itself: an action
// whose key field is another than before, or none, counts per key from
// nothing, since what was carried out before is named by the old field
// (docs/design-limits-per-key.md). It matters where there is or was a cap;
// without one nothing is counted. The people's API and the command line
// both say it after a define.
func KeyChangeNotes(before, after Action) []string {
	if before.KeyField == "" || before.KeyField == after.KeyField || (before.PerKey == nil && after.PerKey == nil) {
		return nil
	}
	named := "what was carried out before is named by " + before.KeyField
	if after.KeyField == "" {
		return []string{"the key field " + before.KeyField + " is removed, and the cap per key with it: " + named +
			", so a cap on another key field starts its counts again"}
	}
	return []string{"the key field changed from " + before.KeyField + " to " + after.KeyField + ": " + named +
		", so the counts per key start again"}
}
