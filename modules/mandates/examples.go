package mandates

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// Tests a mandate carries (docs/design-try-second-round.md, 6): examples
// an owner gives a mandate, payloads it must allow and payloads that must
// wait for a person. The kernel judges them as an execution would judge a
// proposal with that payload under this mandate alone; this file holds
// their shape, and what the mandate alone says of a subject.

const (
	// MaxExamples is how many examples a mandate carries at most.
	MaxExamples = 20
	// MaxExamplesBytes bounds a mandate's examples as JSON. The database
	// holds twice this, since the text of a jsonb spaces what JSON packs.
	MaxExamplesBytes = 64 << 10

	ExpectAllow = "allow"
	ExpectWait  = "wait"
)

// ExampleReasons are the reasons an example may say it must wait for:
// those an execution writes that an example can meet. It is judged as the
// first proposal of its month under this mandate alone, with facts taken
// as attested now from the system of record, so the counts, the
// connection and the freshness of facts are not among them, and an action
// it names is one the mandate covers.
var ExampleReasons = []string{
	"action_not_executable", // proposals.SkipNotExecutable
	"flagged",               // proposals.SkipFlagged
	SkipRiskAbove,
	"facts_missing",  // proposals.SkipFactsMissing
	"facts_mismatch", // proposals.SkipFactsMismatch
	SkipConditionReadsClaims,
	SkipConditionUnmet,
}

// Example is one example a mandate carries.
type Example struct {
	// Name says what it shows, such as "a cent over"; unique within the
	// mandate.
	Name string `json:"name"`
	// Action is the action it proposes. It may be left out when the
	// mandate covers one action by its key, and is then filled in.
	Action string `json:"action"`
	// Payload is the payload it proposes, a JSON object.
	Payload json.RawMessage `json:"payload"`
	// Facts are the facts it is judged against, taken as attested now, for
	// an action that declares facts; nil for none.
	Facts json.RawMessage `json:"facts,omitempty"`
	// Expect is allow or wait.
	Expect string `json:"expect"`
	// Because is, for a wait, the reason it must wait for, a skip reason
	// as an execution writes it; empty for any.
	Because string `json:"because,omitempty"`
}

// Holds says whether a reason an example was judged with, "" for allowed,
// is what it expects.
func (e Example) Holds(reason string) bool {
	if e.Expect == ExpectAllow {
		return reason == ""
	}
	return reason != "" && (e.Because == "" || e.Because == reason)
}

// Expected says what an example expects, in a few words: "to be
// allowed", "to wait", or "to wait for condition_not_met".
func (e Example) Expected() string {
	if e.Expect == ExpectAllow {
		return "to be allowed"
	}
	if e.Because != "" {
		return "to wait for " + e.Because
	}
	return "to wait"
}

// DraftExamples checks a draft's terms and its examples' shape as a grant
// would, and returns the draft as the one mandate its examples are judged
// under, with them as stored: for judging examples while a person writes
// them. It reads nothing.
func DraftExamples(d Draft, examples []Example) (Mandate, []Example, error) {
	d.Condition = strings.TrimSpace(d.Condition)
	if err := d.checkTerms(); err != nil {
		return Mandate{}, nil, err
	}
	m := Mandate{AgentId: d.AgentId, Actions: d.Actions, MaxRisk: d.MaxRisk, BudgetCount: d.BudgetCount, AtMost: d.AtMost}
	if d.Condition != "" {
		var err error
		if m, err = m.WithCondition(d.Condition); err != nil {
			return Mandate{}, nil, err
		}
	}
	checked, err := CheckExamples(d.Actions, examples)
	if err != nil {
		return Mandate{}, nil, err
	}
	m.Examples = checked
	return m, checked, nil
}

// CheckExamples checks the shape of a mandate's examples against the
// actions it covers, and returns them as they are stored: each names its
// action, its payload and facts as compact JSON. Nil is none. It reads
// nothing: what an example's action is, and whether its payload fits, are
// the kernel's to check.
func CheckExamples(patterns []string, examples []Example) ([]Example, error) {
	if len(examples) > MaxExamples {
		return nil, exampleError("a mandate carries at most %d examples", MaxExamples)
	}
	out := make([]Example, 0, len(examples))
	var names []string
	for i, e := range examples {
		e.Name = strings.TrimSpace(e.Name)
		e.Action = strings.TrimSpace(e.Action)
		e.Expect = strings.TrimSpace(e.Expect)
		e.Because = strings.TrimSpace(e.Because)
		label := fmt.Sprintf("example %d", i+1)
		if e.Name != "" {
			label = fmt.Sprintf("the example %q", e.Name)
		}
		switch {
		case e.Name == "" || utf8.RuneCountInString(e.Name) > 100:
			return nil, exampleError("%s: an example has a name, 1 to 100 characters", label)
		case slices.Contains(names, e.Name):
			return nil, exampleError("%s: two examples have that name; each says what it shows, once", label)
		}
		names = append(names, e.Name)
		if e.Action == "" {
			if len(patterns) != 1 || !ValidKey(patterns[0]) {
				return nil, exampleError("%s: name its action: the mandate covers more than one", label)
			}
			e.Action = patterns[0]
		}
		switch {
		case !ValidKey(e.Action):
			return nil, exampleError("%s: the action is a key like tickets.create", label)
		case !Covers(patterns, e.Action):
			return nil, exampleError("%s: the mandate does not cover %s", label, e.Action)
		case e.Expect != ExpectAllow && e.Expect != ExpectWait:
			return nil, exampleError("%s: it expects allow or wait", label)
		case e.Because != "" && e.Expect != ExpectWait:
			return nil, exampleError("%s: only a wait says what it waits for", label)
		case e.Because != "" && !slices.Contains(ExampleReasons, e.Because):
			return nil, exampleError("%s: a wait is for %s, or for any reason when it says none", label, strings.Join(ExampleReasons, ", "))
		}
		payload, ok := compactObject(e.Payload)
		if !ok {
			return nil, exampleError("%s: the payload is a JSON object", label)
		}
		e.Payload = payload
		if len(e.Facts) > 0 && !bytes.Equal(bytes.TrimSpace(e.Facts), []byte("null")) {
			facts, ok := compactObject(e.Facts)
			if !ok {
				return nil, exampleError("%s: the facts are a JSON object", label)
			}
			e.Facts = facts
		} else {
			e.Facts = nil
		}
		out = append(out, e)
	}
	stored, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	if len(stored) > MaxExamplesBytes {
		return nil, exampleError("a mandate's examples are at most %d KiB as JSON, and these are %d", MaxExamplesBytes>>10, len(stored)>>10)
	}
	return out, nil
}

// compactObject is a JSON object as compact JSON, and whether it is one.
func compactObject(raw json.RawMessage) (json.RawMessage, bool) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		return nil, false
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return nil, false
	}
	return buf.Bytes(), true
}

func exampleError(format string, args ...any) error {
	return conditionError(format, args...)
}

// examplesJson is a mandate's examples as stored: [] for none.
func examplesJson(examples []Example) ([]byte, error) {
	if examples == nil {
		examples = []Example{}
	}
	return json.Marshal(examples)
}

// Judge is what the mandate alone says of a subject, as an execution
// resolves one among the mandates in force, without the counts: "" when it
// would allow it, otherwise the reason it would leave it to a person. The
// budget, an "at most" and a cap per key are not asked: an example is
// judged as the first proposal of its month.
func (m Mandate) Judge(subject Subject) string {
	switch {
	case !m.Covers(subject.Action):
		return SkipNoMandate
	case !m.Allows(subject.Risk):
		return SkipRiskAbove
	case m.readsClaims(subject):
		return SkipConditionReadsClaims
	case m.Condition != "" && !m.plan.HoldsWith(subject.Action, subject.Payload, subject.Facts):
		return SkipConditionUnmet
	}
	return ""
}

// UnmetOf is what stood in the way of the mandate's condition for a
// subject, each comparison with the value it found, facts included: for
// the owner who wrote an example.
func (m Mandate) UnmetOf(subject Subject) []string {
	if m.Condition == "" {
		return nil
	}
	return m.plan.UnmetWith(subject.Action, subject.Payload, subject.Facts, true)
}
