package agentapi

import (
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
