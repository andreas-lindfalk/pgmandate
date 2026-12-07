package mandates

import (
	"encoding/json"
	"slices"
)

// The comparisons that stood in the way of a condition, counted over many
// proposals, for a try (docs/design-try-second-round.md, 3). Unmet names
// them for one proposal with the value it has; a try counts them, so it
// names each comparison as the condition writes it, never a value, and
// says of each whether it alone stood in the way.

// UnmetTerm is a comparison of a condition that did not hold for a
// payload.
type UnmetTerm struct {
	// Text is the comparison as the condition writes it, such as
	// payload.amount <= 200, or !(payload.vip == true) under a not.
	Text string
	// Unknown says it could not be compared: the field was missing, of
	// another type than the value, or a fact when none were attested.
	Unknown bool
	// Alone says the condition would have held had this comparison held,
	// everywhere the condition has it, and nothing else changed: loosening
	// it is enough.
	Alone bool
}

// TermReader names the comparisons of one plan that stood in the way of
// payloads. Made once per plan, it reads as many payloads as asked.
type TermReader struct {
	plan Plan
	// texts is each comparison's text, in the order the condition writes
	// them (the order walk visits them); a comparison the condition has
	// twice is two leaves of one text.
	texts []string
}

// NewTermReader readies a plan's comparisons to be named.
func NewTermReader(plan Plan) *TermReader {
	r := &TermReader{plan: plan}
	_ = plan.walk(false, func(leaf Plan, negated bool) error {
		r.texts = append(r.texts, leaf.text(negated))
		return nil
	})
	return r
}

// Unmet evaluates the plan on the action, the payload and the facts (nil
// for none), as EvaluateWith does. holds says the plan holds; when it does
// not, terms are the comparisons that stood in the way, each once, in the
// order the condition writes them. A payload that is not JSON holds
// nothing and names no term.
func (r *TermReader) Unmet(action string, payload, facts json.RawMessage) (holds bool, terms []UnmetTerm) {
	d, ok := newSubject(action, payload, facts)
	if !ok {
		return false, nil
	}
	if value, known := r.plan.eval(d); known && value {
		return true, nil
	}
	unknown := make([]bool, len(r.texts))
	in := make([]bool, len(r.texts))
	next := 0
	r.plan.unmetLeaves(d, false, &next, func(i int, known bool) {
		in[i] = true
		unknown[i] = unknown[i] || !known
	})
	var named []string
	for i, text := range r.texts {
		if !in[i] {
			continue
		}
		at := slices.Index(named, text)
		if at < 0 {
			named = append(named, text)
			terms = append(terms, UnmetTerm{Text: text})
			at = len(terms) - 1
		}
		terms[at].Unknown = terms[at].Unknown || unknown[i]
	}
	forced := make([]bool, len(r.texts))
	for t := range terms {
		for i, text := range r.texts {
			forced[i] = text == terms[t].Text
		}
		next := 0
		value, known := r.plan.evalForced(d, false, forced, &next)
		terms[t].Alone = known && value
	}
	return false, terms
}

// leaves counts the comparisons under a plan, as walk visits them.
func (p Plan) leaves() int {
	switch p.Op {
	case "and", "or", "not":
		n := 0
		for _, arg := range p.Args {
			n += arg.leaves()
		}
		return n
	}
	return 1
}

// unmetLeaves is unmet's walk by the comparisons' places: it calls found
// with the place of each comparison that stands in the way, and whether it
// could be compared. next is the place of the plan's first comparison, and
// is moved past the plan's last.
func (p Plan) unmetLeaves(d subject, negated bool, next *int, found func(i int, known bool)) {
	if value, known := p.eval(d); known && value != negated {
		*next += p.leaves()
		return
	}
	switch p.Op {
	case "and", "or", "not":
		for _, arg := range p.Args {
			arg.unmetLeaves(d, negated != (p.Op == "not"), next, found)
		}
		return
	}
	_, known := p.eval(d)
	found(*next, known)
	*next++
}

// evalForced is eval with the comparisons at the places forced taken as
// met: true, or false under a not. It reads every comparison, so next
// moves past the plan's last whatever the answer.
func (p Plan) evalForced(d subject, negated bool, forced []bool, next *int) (value, known bool) {
	switch p.Op {
	case "and", "or":
		decisive := p.Op == "or"
		decided, unknown := false, false
		for _, arg := range p.Args {
			v, k := arg.evalForced(d, negated, forced, next)
			if !k {
				unknown = true
			} else if v == decisive {
				decided = true
			}
		}
		switch {
		case len(p.Args) == 0:
			return false, false
		case decided:
			return decisive, true
		case unknown:
			return false, false
		}
		return !decisive, true
	case "not":
		var v, k bool
		for _, arg := range p.Args {
			v, k = arg.evalForced(d, !negated, forced, next)
		}
		if len(p.Args) != 1 {
			return false, false
		}
		return !v, k
	}
	i := *next
	*next++
	if forced[i] {
		return !negated, true
	}
	return p.eval(d)
}
