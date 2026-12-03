package agentapi

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
)

// Every reason an agent can be told has its own explanation, keyed on the
// modules' constants; an unknown reason comes back as it is.
func TestExplainCoversEveryReason(t *testing.T) {
	all := []string{
		mandates.SkipNoMandate, mandates.SkipRiskAbove, mandates.SkipBudgetSpent, mandates.SkipConditionUnmet,
		proposals.SkipFlagged, proposals.SkipNotExecutable, proposals.SkipActionFailed, proposals.SkipExecutionFailed,
		proposals.SkipAgentRevoked, proposals.SkipActionChanged, proposals.SkipPayloadInvalid, proposals.SkipActionRemoved,
		proposals.SkipNotConnected,
		mandates.SkipLimitReached, proposals.SkipKeyLimitReached, proposals.SkipKeyMissing,
	}
	seen := map[string]string{}
	for _, reason := range all {
		text := explainFor(reason, mandates.RiskLow)
		require.NotEqual(t, reason, text, "%s has no explanation", reason)
		require.NotContains(t, seen, text, "%s explains the same as %s", reason, seen[text])
		seen[text] = reason
	}
	require.Equal(t, "it waits for a person (some_new_reason)", explainFor("some_new_reason", mandates.RiskLow), "a reason this version does not know keeps its code")
}

// A refusal by the database's own rules is a prefix and a code: the agent
// reads a sentence that names the code, and Skipped keeps the code itself.
func TestExplainRefusedNamesTheCode(t *testing.T) {
	reason := proposals.SkipRefused + "permission_denied"
	require.Equal(t, "the database refused to carry it out under its own rules (permission_denied), so a person must look at it", explainFor(reason, mandates.RiskLow))

	view := proposalView(proposals.Proposal{Status: proposals.StatusPending}, reason, nil, nil)
	require.Equal(t, reason, view.Skipped)
	require.Equal(t, "waits for a person: the database refused to carry it out under its own rules (permission_denied), so a person must look at it", view.Outcome)
	require.Equal(t, pendingNext, view.Next)
}

// A pending proposal past its deadline that the sweep has not reached yet
// shows as expired, live or dry run: nobody can decide it any more.
func TestPastDeadlineShowsAsExpired(t *testing.T) {
	live := proposalView(proposals.Proposal{Status: proposals.StatusPending, PastDeadline: true}, mandates.SkipNoMandate, nil, nil)
	require.Equal(t, proposals.StatusExpired, live.Status)
	require.Contains(t, live.Outcome, "expired: nobody decided it before ")
	require.Empty(t, live.Skipped, "an expired proposal no longer waits for a person")

	dry := proposalView(proposals.Proposal{Status: proposals.StatusPending, PastDeadline: true, DryRun: true}, mandates.SkipNoMandate, nil, nil)
	require.Equal(t, proposals.StatusExpired, dry.Status)
	require.Contains(t, dry.Outcome, "dry run: nobody looked at it before ")
	require.Empty(t, dry.Skipped)
	require.Equal(t, dryRunReadNext, dry.Next)

	fresh := proposalView(proposals.Proposal{Status: proposals.StatusPending}, "", nil, nil)
	require.Equal(t, proposals.StatusPending, fresh.Status)
	require.Equal(t, "waits for a person", fresh.Outcome)
}

// A person's reason reaches the agent: on a live rejection, and on a dry
// run with what they would have done.
func TestTheAgentReadsAPersonsVerdict(t *testing.T) {
	rejected := proposalView(proposals.Proposal{Status: proposals.StatusRejected}, "", nil,
		&proposals.Verdict{Verdict: proposals.VerdictReject, Reason: "wrong_amount"})
	require.Equal(t, "wrong_amount", rejected.GetReason())
	require.Empty(t, rejected.GetVerdict(), "a live proposal's verdict is its status")
	require.Equal(t, "rejected by a person, for this reason: wrong_amount", rejected.GetOutcome())
	require.Contains(t, rejected.GetNext(), "Read the reason and the note")

	plain := proposalView(proposals.Proposal{Status: proposals.StatusRejected}, "", nil, &proposals.Verdict{Verdict: proposals.VerdictReject})
	require.Empty(t, plain.GetReason())
	require.Equal(t, "rejected by a person", plain.GetOutcome())

	allowed := proposalView(proposals.Proposal{Status: proposals.StatusWouldAllow, DryRun: true}, "", nil,
		&proposals.Verdict{Verdict: proposals.VerdictReject, Reason: "against_policy"})
	require.Equal(t, "reject", allowed.GetVerdict())
	require.Equal(t, "against_policy", allowed.GetReason())
	require.Equal(t, "dry run: a mandate would have allowed it without a person, and a person would have rejected it, for this reason: against_policy; nothing was carried out", allowed.GetOutcome())
	require.Equal(t, dryRunReadNext, allowed.GetNext(), "a verdict never tells a dry run's agent to act")

	set := proposalView(proposals.Proposal{Status: proposals.StatusDismissed, DryRun: true}, "", nil,
		&proposals.Verdict{Verdict: proposals.VerdictEdit, Reason: "wrong_amount"})
	require.Equal(t, "dry run: a person would have approved it with changes, for this reason: wrong_amount; nothing was carried out", set.GetOutcome())
	approved := proposalView(proposals.Proposal{Status: proposals.StatusDismissed, DryRun: true}, "", nil, &proposals.Verdict{Verdict: proposals.VerdictApprove})
	require.Equal(t, "dry run: a person would have approved it; nothing was carried out", approved.GetOutcome())
	require.Empty(t, approved.GetReason())

	none := proposalView(proposals.Proposal{Status: proposals.StatusDismissed, DryRun: true}, "", nil, nil)
	require.Equal(t, "dry run: a person looked at it and set it aside; nothing was carried out", none.GetOutcome())
	require.Empty(t, none.GetVerdict())
	for _, verdict := range []string{proposals.VerdictApprove, proposals.VerdictEdit, proposals.VerdictReject} {
		require.NotEmpty(t, wouldHave[verdict], verdict)
	}
}

// A proposal waiting on a spent budget says so; when a mandate that would
// allow it is shared by every agent, the agent is told others spent it too.
func TestASharedBudgetIsSaidToBeShared(t *testing.T) {
	waiting := proposals.Proposal{Action: "tickets.create", Risk: mandates.RiskLow, Status: proposals.StatusPending}
	agent := uuid.New()
	own := mandates.Mandate{AgentId: &agent, Actions: []string{"tickets.*"}, MaxRisk: mandates.RiskLow}
	shared := mandates.Mandate{Actions: []string{"tickets.*"}, MaxRisk: mandates.RiskLow}
	sharedElsewhere := mandates.Mandate{Actions: []string{"refunds.*"}, MaxRisk: mandates.RiskLow}

	view := proposalView(waiting, mandates.SkipBudgetSpent, nil, nil)
	noteShared(view, waiting, mandates.SkipBudgetSpent, []mandates.Mandate{own, sharedElsewhere})
	require.Equal(t, "waits for a person: your mandate's budget for this month is spent; it starts again on the first of the month (UTC)", view.Outcome,
		"its own mandate, and a shared one for other actions: nothing about sharing")

	view = proposalView(waiting, mandates.SkipBudgetSpent, nil, nil)
	noteShared(view, waiting, mandates.SkipBudgetSpent, []mandates.Mandate{own, shared})
	require.True(t, strings.HasSuffix(view.Outcome, "; it is a mandate every agent of the tenant shares, so their executions count too"), view.Outcome)

	view = proposalView(waiting, mandates.SkipNoMandate, nil, nil)
	noteShared(view, waiting, mandates.SkipNoMandate, []mandates.Mandate{shared})
	require.NotContains(t, view.Outcome, "shares", "only for a spent budget")
}

// A mandate's "at most" counts the mandate's own executions, as its budget
// does, so a shared mandate that has one says so when it is reached. The
// action's cap per key is no mandate's count, and says nothing of who
// carried out the earlier ones.
func TestASharedAtMostIsSaidToBeSharedAndACapPerKeyIsNot(t *testing.T) {
	waiting := proposals.Proposal{Action: "tickets.create", Risk: mandates.RiskLow, Status: proposals.StatusPending}
	agent := uuid.New()
	hourly := []mandates.AtMost{{Count: 20, WindowSeconds: 3600}}
	own := mandates.Mandate{AgentId: &agent, Actions: []string{"tickets.*"}, MaxRisk: mandates.RiskLow, AtMost: hourly}
	shared := mandates.Mandate{Actions: []string{"tickets.*"}, MaxRisk: mandates.RiskLow, AtMost: hourly}
	sharedWithout := mandates.Mandate{Actions: []string{"tickets.*"}, MaxRisk: mandates.RiskLow}
	const reached = "waits for a person: your mandate has allowed as many as it may within a window of time, so a person must decide this one"
	const said = "; it is a mandate every agent of the tenant shares, so their executions count too"

	view := proposalView(waiting, mandates.SkipLimitReached, nil, nil)
	noteShared(view, waiting, mandates.SkipLimitReached, []mandates.Mandate{own, sharedWithout})
	require.Equal(t, reached, view.Outcome, "its own mandate's, and a shared mandate with no at most to reach: nothing about sharing")

	view = proposalView(waiting, mandates.SkipLimitReached, nil, nil)
	noteShared(view, waiting, mandates.SkipLimitReached, []mandates.Mandate{own, shared})
	require.Equal(t, reached+said, view.Outcome)

	decided := waiting
	decided.Status = proposals.StatusRejected
	view = proposalView(decided, "", nil, nil)
	noteShared(view, decided, mandates.SkipLimitReached, []mandates.Mandate{shared})
	require.NotContains(t, view.Outcome, "shares", "only while it waits")

	for _, reason := range []string{proposals.SkipKeyLimitReached, proposals.SkipKeyMissing} {
		view = proposalView(waiting, reason, nil, nil)
		before := view.Outcome
		noteShared(view, waiting, reason, []mandates.Mandate{own, shared})
		require.Equal(t, before, view.Outcome, reason)
		require.False(t, spentOwnCount(reason), reason)
	}
	require.True(t, spentOwnCount(mandates.SkipBudgetSpent))
	require.True(t, spentOwnCount(mandates.SkipLimitReached))
}

// The three reasons of limits reach the agent as the others do: the code,
// a sentence, and what to do, which is never to propose it again. Nothing
// says when a limit has room again.
func TestTheLimitsReasonsTellTheAgentNotToProposeAgain(t *testing.T) {
	want := map[string]string{
		mandates.SkipLimitReached:     "your mandate has allowed as many as it may within a window of time, so a person must decide this one",
		proposals.SkipKeyLimitReached: "as many as this action allows without a person were already carried out for this proposal's key, the one its key field names, so a person must decide this one. Do not propose it again",
		proposals.SkipKeyMissing:      "this action counts what is carried out per key, and this proposal has no key it can count by, so a person must decide it",
	}
	for reason, sentence := range want {
		live := proposalView(proposals.Proposal{Status: proposals.StatusPending, Risk: mandates.RiskLow}, reason, nil, nil)
		require.Equal(t, reason, live.GetSkipped())
		require.Equal(t, "waits for a person: "+sentence, live.GetOutcome())
		require.Equal(t, pendingNext, live.GetNext())
		require.Contains(t, live.GetNext(), "Do not propose it again")

		dry := proposalView(proposals.Proposal{Status: proposals.StatusPending, Risk: mandates.RiskLow, DryRun: true}, reason, nil, nil)
		require.Equal(t, reason, dry.GetSkipped())
		require.Equal(t, "dry run: a person would have decided it: "+sentence, dry.GetOutcome())
		require.Equal(t, dryRunReadNext, dry.GetNext())
	}
}

// An action's cap per key is said in its autonomy, where a mandate can
// carry the action out at all: the rule, in the words a count and a window
// are written in.
func TestTheCapPerKeyIsSaidInAnActionsAutonomy(t *testing.T) {
	autonomous := proposals.Autonomy{Autonomous: true, MaxRisk: mandates.RiskLow}
	plain := proposals.Action{Key: "refunds.issue", Risk: mandates.RiskLow}
	one := proposals.Action{Key: "refunds.issue", Risk: mandates.RiskLow, KeyField: "customer_id", PerKey: &mandates.AtMost{Count: 1, WindowSeconds: 90 * 24 * 3600}}
	three := proposals.Action{Key: "pods.restart", Risk: mandates.RiskLow, KeyField: "pod", PerKey: &mandates.AtMost{Count: 3, WindowSeconds: 600}}
	keyOnly := proposals.Action{Key: "refunds.issue", Risk: mandates.RiskLow, KeyField: "customer_id"}
	const base = "carried out without a person, within the mandate's budget (risk up to low)"

	require.Equal(t, base, autonomyText(autonomous, plain, false))
	require.Equal(t, base, autonomyText(autonomous, keyOnly, false), "a key field alone caps nothing")
	require.Equal(t, base+"; at most 1 per customer_id is carried out without a person within 90d, whoever allowed the earlier ones: the next for the same customer_id waits for a person",
		autonomyText(autonomous, one, false))
	require.Equal(t, base+"; at most 3 per pod are carried out without a person within 10m, whoever allowed the earlier ones: the next for the same pod waits for a person",
		autonomyText(autonomous, three, false))

	// A mandate's full window is told apart from a spent month.
	spent := proposals.Autonomy{Autonomous: true, MaxRisk: mandates.RiskLow, BudgetSpent: true}
	require.Equal(t, base+"; the budget of every mandate that would allow it is spent this month, so a person decides until it starts again",
		autonomyText(spent, plain, false))
	require.Equal(t, base+"; a mandate that would allow it has allowed as many as it may within a window of time, so a person decides until the window has room again",
		autonomyText(spent, plain, true))

	// After the facts, before the spent budget, which says what holds now.
	full := autonomyText(proposals.Autonomy{Autonomous: true, MaxRisk: mandates.RiskLow, FactsRequired: true, BudgetSpent: true}, one, false)
	require.Less(t, strings.Index(full, "confirms the facts"), strings.Index(full, "at most 1 per customer_id"))
	require.Less(t, strings.Index(full, "at most 1 per customer_id"), strings.Index(full, "is spent this month"))

	// Where a person decides anyway, the cap changes nothing for the agent.
	require.Equal(t, "a person decides: no mandate covers it", autonomyText(proposals.Autonomy{Why: mandates.SkipNoMandate}, one, false))
	require.Equal(t, "never without a person", autonomyText(proposals.Autonomy{Why: proposals.SkipNotExecutable}, one, false))
}

// A mandate's "at most" in words, in the mandate's order.
func TestAtMostInWords(t *testing.T) {
	require.Nil(t, atMostWords(nil))
	require.Equal(t, []string{"20 in 1h", "100 in 1d", "5 in 30m"}, atMostWords([]mandates.AtMost{
		{Count: 20, WindowSeconds: 3600}, {Count: 100, WindowSeconds: 86400}, {Count: 5, WindowSeconds: 1800},
	}))
}

// An agent's view of the log leaves out how many were carried out for its
// proposal's key, which is what every agent and person did for that key;
// the rest of the event is as it was.
func TestAnAgentsViewOfTheLogLeavesOutTheCountPerKey(t *testing.T) {
	with := json.RawMessage(`{"action":"refunds.issue","basis":{"mandateId":"m","budgets":[{"kind":"count","limit":5,"spent":1}],"perKey":{"field":"customer_id","limit":3,"windowSeconds":60,"spent":2}},"risk":"low"}`)
	require.JSONEq(t, `{"action":"refunds.issue","basis":{"mandateId":"m","budgets":[{"kind":"count","limit":5,"spent":1}]},"risk":"low"}`, withoutPerKey(with))
	for _, same := range []string{
		`{"action":"refunds.issue","basis":{"mandateId":"m"},"risk":"low"}`,
		`{"reason":"key_limit_reached"}`,
		`{"basis":"not an object"}`,
		`not json`,
		``,
	} {
		require.Equal(t, same, withoutPerKey(json.RawMessage(same)), "what holds no count per key is given as written")
	}
}
