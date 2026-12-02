package web

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// An owner sets an agent to only propose when registering it, never for a
// live one, and switches it while it is in dry run.
func TestAnAgentCanBeSetToOnlyPropose(t *testing.T) {
	agents := source(t, "src/pages/AgentsPage.tsx")
	require.Contains(t, agents, `mode: live ? "live" : "dry_run", onlyProposes: !live && onlyProposes })`, "a live agent is never registered as only proposing")
	require.Contains(t, agents, `checked={!live && onlyProposes} disabled={live}`)
	require.Contains(t, agents, `setMode.mutate({ mode: "dry_run", onlyProposes: !agent.onlyProposes })`)
	require.Regexp(t, `\{dryRun && !goingLive \? \(\s+<Button variant="ghost" size="sm" onClick=\{\(\) => setMode\.mutate\(\{ mode: "dry_run", onlyProposes: !agent\.onlyProposes \}\)\}`, agents, "the switch is offered only in dry run")
	require.Contains(t, agents, `setMode.mutate({ mode: "live" }, { onSettled: () => setGoingLive(false) })`, "making it live leaves the setting as it is")
	require.Contains(t, agents, `onClick={() => setGoingLive(true)}`, "and asks once more first")
}

// An action may be defined before it is connected; like a webhook, a high
// risk one is never one a mandate may allow.
func TestAnActionCanBeDefinedBeforeItIsConnected(t *testing.T) {
	agents := source(t, "src/pages/ActionsPage.tsx")
	require.Contains(t, agents, `{ value: "none", label: "Not connected yet (dry runs only)" },`)
	require.Contains(t, agents, `const highWebhook = connector !== "builtin" && risk === "high";`)
	require.Contains(t, agents, `{action.connector === "none" ? <Badge tone="neutral">not connected</Badge> : null}`)
	require.Contains(t, agents, `action.connector === "none" ? "not connected yet: dry runs only" : "builtin code"`, "an action not connected never reads as builtin code")
	require.Contains(t, agents, `{existing?.connector === "webhook" && connector === "none" ? (`, "disconnecting a webhook says what it does to what waits")
}

// A proposal of an action that is not connected can only be rejected: the
// page says so and offers no approval.
func TestAProposalOfAnActionNotConnectedOffersNoApproval(t *testing.T) {
	inbox := source(t, "src/pages/InboxPage.tsx")
	require.Contains(t, inbox, `const notConnected = pending && action?.connector === "none";`, "a decided proposal never reads as one that can only be rejected")
	require.Contains(t, inbox, `{actionGone || notConnected ? null : (`)
	require.Contains(t, inbox, `{pending && !dry && !actionGone && !notConnected ? (`, "nor an edit, which belongs to an approval")
	require.True(t, strings.Contains(inbox, "Nowhere yet: the action is not connected to any system. An owner connects it under Actions; until then it can only be rejected."))
}
