package main

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/andreas-lindfalk/pgmandate"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
)

// printExplained says what an agent may do without a person, action by
// action, with the mandates that cover it. An action's cap per key is in
// its sentence.
func printExplained(out io.Writer, e pgmandate.Explained) {
	mode := "live"
	if e.DryRun {
		mode = "in dry run: nothing it proposes is carried out; below is what would run once it is live"
	}
	fmt.Fprintf(out, "agent %s (%s) %s\n", e.Agent.Name, e.Agent.Id, mode)
	if len(e.NotJudged) > 0 {
		fmt.Fprintf(out, "  not judged here, as builtin code this command does not have: %s\n", strings.Join(e.NotJudged, ", "))
	}
	for _, x := range e.Actions {
		mark := "person"
		if x.Autonomy.Autonomous && !x.BudgetSpent {
			mark = "runs"
		}
		fmt.Fprintf(out, "  %-6s %-24s %s\n", mark, x.Action, x.Text)
		for _, c := range x.Mandates {
			fmt.Fprintf(out, "         %-24s %s\n", "", coveringText(c))
		}
	}
}

// coveringText is a mandate that covers an action, in a line.
func coveringText(c pgmandate.CoveringMandate) string {
	m := c.Mandate
	// Counted as the mandates list counts it: used, of the month's budget.
	parts := []string{fmt.Sprintf("mandate %s (%s): up to %s risk, %d of %d used this month", m.Id.String()[:8], m.PolicyRef, m.MaxRisk, m.BudgetCount-c.Remaining, m.BudgetCount)}
	if m.AgentId == nil {
		parts = append(parts, "shared by every agent")
	}
	if m.Condition != "" {
		parts = append(parts, "when "+m.Condition)
	}
	for _, a := range m.AtMost {
		parts = append(parts, fmt.Sprintf("at most %d within %s", a.Count, mandates.FormatWindow(a.Window())))
	}
	return strings.Join(parts, ", ")
}

// perKeyText is an action's cap per key in a line: what it stops, and
// that a person is not held to it.
func perKeyText(field string, perKey mandates.AtMost) string {
	return fmt.Sprintf("at most %d carried out per %s within %s; the next waits for a person", perKey.Count, field, mandates.FormatWindow(perKey.Window()))
}

type explainedActionJson struct {
	Action      string `json:"action"`
	Risk        string `json:"risk"`
	Autonomous  bool   `json:"autonomous"`
	Conditional bool   `json:"conditional"`
	Family      string `json:"family,omitempty"`
	Why         string `json:"why,omitempty"`
	MaxRisk     string `json:"maxRisk,omitempty"`
	BudgetSpent bool   `json:"budgetSpent"`
	Text        string `json:"text"`
	// KeyField and PerKey are the action's key field and its cap per key:
	// empty and null for an action without them.
	KeyField string                `json:"keyField"`
	PerKey   *mandates.AtMost      `json:"perKey"`
	Mandates []coveringMandateJson `json:"mandates"`
}

type coveringMandateJson struct {
	Id          string `json:"id"`
	PolicyRef   string `json:"policyRef"`
	MaxRisk     string `json:"maxRisk"`
	Condition   string `json:"condition,omitempty"`
	BudgetCount int64  `json:"budgetCount"`
	Remaining   int64  `json:"remaining"`
	EveryAgent  bool   `json:"everyAgent"`
	// AtMost are the mandate's bounds within rolling windows, in its order.
	AtMost []mandates.AtMost `json:"atMost"`
}

// explainedJson is an agent's explanation as one JSON object, the shape
// ExplainAgents answers with, and with it each action's key field and cap
// and each mandate's "at most".
func explainedJson(e pgmandate.Explained) any {
	list := make([]explainedActionJson, 0, len(e.Actions))
	for _, x := range e.Actions {
		a := explainedActionJson{
			Action: x.Action, Risk: x.Risk, Autonomous: x.Autonomy.Autonomous, Conditional: x.Autonomy.Conditional,
			Family: x.Autonomy.Family, Why: x.Autonomy.Why, MaxRisk: x.Autonomy.MaxRisk, BudgetSpent: x.BudgetSpent, Text: x.Text,
			KeyField: x.KeyField, PerKey: x.PerKey,
			Mandates: []coveringMandateJson{},
		}
		for _, c := range x.Mandates {
			a.Mandates = append(a.Mandates, coveringMandateJson{Id: c.Mandate.Id.String(), PolicyRef: c.Mandate.PolicyRef, MaxRisk: c.Mandate.MaxRisk,
				Condition: c.Mandate.Condition, BudgetCount: c.Mandate.BudgetCount, Remaining: c.Remaining, EveryAgent: c.Mandate.AgentId == nil,
				AtMost: slices.Concat([]mandates.AtMost{}, c.Mandate.AtMost)})
		}
		list = append(list, a)
	}
	notJudged := e.NotJudged
	if notJudged == nil {
		notJudged = []string{}
	}
	return map[string]any{"agentId": e.Agent.Id, "agent": e.Agent.Name, "mode": e.Agent.Mode, "dryRun": e.DryRun, "actions": list, "notJudged": notJudged}
}

// actionJson is an action whole, as one JSON object: every setting the
// owner gave it, and what the database drew for it (the audiences).
func actionJson(e actions.Action) any {
	keys := e.FactKeys
	if keys == nil {
		keys = []actions.FactKey{}
	}
	pairs := e.FactPairs
	if pairs == nil {
		pairs = []mandates.Pair{}
	}
	fields := e.Fields
	if fields == nil {
		fields = []actions.Field{}
	}
	claims := e.ClaimFields
	if claims == nil {
		claims = []string{}
	}
	keyNotes := e.KeyNotes()
	if keyNotes == nil {
		keyNotes = []string{}
	}
	return map[string]any{
		"key": e.Key, "description": e.Description, "risk": e.Risk, "mayExecute": e.MayExecute,
		"waitSeconds": int64(e.WaitLimit.Seconds()), "deliverWithinSeconds": int64(e.DeliverWithin.Seconds()),
		"connector": e.ConnectorKind, "url": e.ConnectorUrl, "audience": e.ConnectorAudience, "department": e.Department,
		"schema": rawOrNull(e.Schema), "fields": fields,
		"factsSchema": rawOrNull(e.FactsSchema), "checkUrl": e.CheckUrl, "checkAudience": e.CheckAudience, "factKeys": keys, "factPairs": pairs,
		"factsValidSeconds": int64(e.FactsValidFor.Seconds()), "checkWithinSeconds": int64(e.CheckWithin.Seconds()),
		"factsOnly": e.FactsOnly, "claimFields": claims, "factsFromRecord": e.FactsFromRecord,
		"keyField": e.KeyField, "perKey": e.PerKey, "keyNotes": keyNotes,
		"createdAt": e.CreatedAt, "updatedAt": e.UpdatedAt, "removedAt": e.RemovedAt,
	}
}

func rawOrNull(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("null")
	}
	return raw
}
