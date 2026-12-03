package proposals

import (
	"strings"

	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
)

// Families of reasons a proposal waits for a person (docs/model.md). Each
// skip code belongs to one; the codes stay as they are in the API, the
// export and the log, and the family and its sentence go beside them.
const (
	// FamilyPersonDecides: the action is never carried out without a person.
	FamilyPersonDecides = "person_decides"
	// FamilyNoMandate: no mandate allows it: none covers it, at its risk, or
	// for this payload.
	FamilyNoMandate = "no_mandate"
	// FamilyBudgetSpent: a mandate would allow it, and a limit is reached:
	// its month's budget, one of its windows, or the action's cap for the
	// proposal's key. The family's code keeps its first name.
	FamilyBudgetSpent = "budget_spent"
	// FamilyFacts: the facts the action is decided on were not confirmed.
	FamilyFacts = "facts"
	// FamilyAttention: something changed, failed or looks wrong.
	FamilyAttention = "attention"
)

// Families lists the families in the order a proposal is checked.
var Families = []string{FamilyPersonDecides, FamilyAttention, FamilyFacts, FamilyNoMandate, FamilyBudgetSpent}

// FamilyLabel is a family as a person reads it, short enough for a heading.
func FamilyLabel(family string) string {
	switch family {
	case FamilyPersonDecides:
		return "A person decides"
	case FamilyNoMandate:
		return "No mandate allows it"
	case FamilyBudgetSpent:
		return "Limit reached"
	case FamilyFacts:
		return "Facts not confirmed"
	case FamilyAttention:
		return "Changed, failed or flagged"
	}
	return family
}

// Reason is why a proposal waits for a person, in words: its code, its
// family, and a sentence for a person and one for the agent.
type Reason struct {
	Code   string
	Family string
	// Person is a sentence for the people who decide, ending with a period.
	Person string
	// Agent is the same addressed to the agent, as a clause without a
	// capital or a period, as the agent's outcome reads it.
	Agent string
}

// reasons is every skip code in words. A test holds it complete.
var reasons = map[string]Reason{
	SkipNotExecutable: {Family: FamilyPersonDecides, Person: "A person always decides this action.",
		Agent: "this action is never carried out without a person"},

	mandates.SkipNoMandate: {Family: FamilyNoMandate, Person: "No mandate covers this action for this agent.",
		Agent: "no mandate covers this action for you"},
	mandates.SkipRiskAbove: {Family: FamilyNoMandate, Person: "Its risk is above what the agent's mandates allow.",
		Agent: "the risk is above what your mandate allows"},
	mandates.SkipConditionUnmet: {Family: FamilyNoMandate, Person: "It does not meet the condition of any mandate that covers it.",
		Agent: "the proposal does not meet your mandate's condition; unmet says what stands in the way. A missing payload field or a wrong type is yours to correct; a value beyond a limit, or a fact the system holds, is for the person"},
	mandates.SkipConditionReadsClaims: {Family: FamilyNoMandate, Person: "The action is decided on confirmed facts only, and the mandates that cover it read what the agent wrote.",
		Agent: "the action is decided only on facts the system holds, and your mandates' conditions read the payload, so a person must look at it"},

	mandates.SkipBudgetSpent: {Family: FamilyBudgetSpent, Person: "The mandate's budget for this month is spent.",
		Agent: "your mandate's budget for this month is spent; it starts again on the first of the month (UTC)"},

	mandates.SkipLimitReached: {Family: FamilyBudgetSpent, Person: "The mandate has allowed as many as it may within its window.",
		Agent: "your mandate has allowed as many as it may within a window of time, so a person must decide this one"},
	SkipKeyLimitReached: {Family: FamilyBudgetSpent, Person: "As many as the action allows without a person were already carried out for this key within the window.",
		Agent: "as many as this action allows without a person were already carried out for this proposal's key, the one its key field names, so a person must decide this one. Do not propose it again"},
	SkipKeyMissing: {Family: FamilyPersonDecides, Person: "The action limits how many are carried out per key, and this proposal has no key.",
		Agent: "this action counts what is carried out per key, and this proposal has no key it can count by, so a person must decide it"},

	SkipFactsMissing: {Family: FamilyFacts, Person: "The facts could not be confirmed with the system that holds them.",
		Agent: "the facts this action is checked against could not be had from the system that holds them, so a person must look at it"},
	SkipFactsStale: {Family: FamilyFacts, Person: "The confirmed facts are too old to decide on.",
		Agent: "the facts it was checked against are too old to decide on, so a person must look at it"},
	SkipFactsKeyRemoved: {Family: FamilyFacts, Person: "The facts were signed by a key the action no longer trusts.",
		Agent: "the facts it was checked against were signed by a key no longer trusted, so a person must look at it"},
	SkipFactsMismatch: {Family: FamilyFacts, Person: "What the agent claimed differs from what the system holds.",
		Agent: "what you claimed in the payload differs from what the system that holds the data says, so a person must look at it. Check your facts before you propose again"},
	SkipFactsNotFromRecord: {Family: FamilyFacts, Person: "The facts came from a copy, and this action needs them from the system of record.",
		Agent: "the action is decided without a person only on facts from the system of record, and these came from a copy, so a person must look at it"},

	SkipFlagged: {Family: FamilyAttention, Person: "It carries text that tries to steer a model.",
		Agent: "the proposal holds text that tries to steer a model, so a person must look at it"},
	SkipActionChanged: {Family: FamilyAttention, Person: "The action's risk was raised after it was proposed.",
		Agent: "the action's risk was raised since you proposed it, so a person must look at it"},
	SkipPayloadInvalid: {Family: FamilyAttention, Person: "The action's schema changed, and the payload no longer fits it.",
		Agent: "the action's schema has changed and the payload no longer fits it; a person can edit it or reject it"},
	SkipActionRemoved: {Family: FamilyAttention, Person: "The action was removed, so it can only be rejected.",
		Agent: "the action has been removed; a person can only reject this"},
	SkipNotConnected: {Family: FamilyAttention, Person: "The action is not connected to any system yet, so it can only be rejected.",
		Agent: "the action is not connected to any system yet, so nothing could carry this out; a person can only reject it"},
	SkipAgentRevoked: {Family: FamilyAttention, Person: "The agent is revoked.",
		Agent: "your agent is revoked"},
	SkipActionFailed: {Family: FamilyAttention, Person: "The system that carries it out refused it.",
		Agent: "the system that carries the action out refused it"},
	SkipExecutionFailed: {Family: FamilyAttention, Person: "Carrying it out failed before the action ran.",
		Agent: "the execution failed before the action ran"},
}

// ReasonOf is a skip code in words. A code the database refused under its
// own rules (SkipRefused followed by the error's name) and a code this
// version does not know are both in the attention family; an unknown one
// is said to wait, with its code.
func ReasonOf(code string) Reason {
	if r, ok := reasons[code]; ok {
		r.Code = code
		return r
	}
	if name, ok := strings.CutPrefix(code, SkipRefused); ok {
		return Reason{Code: code, Family: FamilyAttention,
			Person: "The database refused to carry it out under its own rules (" + name + ").",
			Agent:  "the database refused to carry it out under its own rules (" + name + "), so a person must look at it"}
	}
	return Reason{Code: code, Family: FamilyAttention, Person: "It waits for a person (" + code + ").", Agent: "it waits for a person (" + code + ")"}
}

// ReasonFor is ReasonOf for a proposal of the risk: a high risk proposal
// waits with risk_above_mandate, and no mandate can ever allow it, so it
// reads as one a person always decides.
func ReasonFor(code, risk string) Reason {
	r := ReasonOf(code)
	if code == mandates.SkipRiskAbove && risk == mandates.RiskHigh {
		r.Family = FamilyPersonDecides
		r.Person = "It is high risk, and a person always decides high risk."
		r.Agent = "the proposal is high risk, and a person always decides high risk"
	}
	return r
}

// ReasonCodes lists every code the table words, for tests and docs.
func ReasonCodes() []string {
	codes := make([]string, 0, len(reasons))
	for code := range reasons {
		codes = append(codes, code)
	}
	return codes
}
