package web

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
)

// Why an agent proposed nothing is the server's list, in its order, each
// reason with words of its own.
func TestTheNoActionReasonsAreTheServers(t *testing.T) {
	format := source(t, "src/lib/format.ts")
	start := strings.Index(format, "export const noActionReasonLabel")
	require.GreaterOrEqual(t, start, 0)
	end := strings.Index(format[start:], "};")
	entries := regexp.MustCompile(`\n  ([a-z_]+): "([^"]+)",`).FindAllStringSubmatch(format[start:start+end], -1)
	var codes []string
	labels := map[string]bool{}
	for _, e := range entries {
		codes = append(codes, e[1])
		require.False(t, labels[e[2]], "%s has the words of another reason", e[1])
		labels[e[2]] = true
	}
	require.Equal(t, proposals.NoActionReasons, codes)
	require.Contains(t, format, `export const noActionVerdictLabel: Record<string, string> = { approve: "Right not to act", reject: "Should have proposed" };`,
		"a record of no action has nothing to edit")
}

// Records of no action have a filter of their own in the history and are in
// no other view: the dry runs and the counts leave them out, as the server
// does unless asked. A person judges one approve or reject, never edit, and names the
// action it should have proposed only with a rejection.
func TestTheInboxKeepsRecordsOfNoActionApart(t *testing.T) {
	inbox := source(t, "src/pages/InboxPage.tsx")
	// Waiting ones are a queue, oldest first, with its length; judged ones
	// are apart, so a long run's judged records never push the waiting ones
	// off the list.
	require.Contains(t, inbox, `{ key: "no_action", label: "No action", status: "pending", noActions: true },`)
	require.Contains(t, inbox, `{ key: "no_action_judged", label: "No action judged", status: "dismissed", noActions: true },`)
	require.Contains(t, inbox, `const oldestFirst = current.status === "pending" || view === "followup";`)
	require.Contains(t, inbox, `{v !== "history" && queueCount(v) ? `+"` (${queueCount(v)})`"+` : ""}`, "each queue says how long it is, whichever view is open")
	require.Contains(t, inbox, `p.status === "pending" ? "Waiting" : p.verdict ? (noActionVerdictLabel[p.verdict.verdict] ?? p.verdict.verdict) : "Set aside";`,
		"a record set aside without a verdict is told apart from a judged one")
	require.Contains(t, inbox, `.filter((a) => a.proposable)`, "only what the server takes as an expected action is offered")
	require.Contains(t, inbox, `noActions: "noActions" in current ? current.noActions : undefined,`)
	require.Contains(t, inbox, `dryRun: "dryRun" in current ? current.dryRun : undefined,`)
	require.Equal(t, 2, strings.Count(inbox, "noActions: true"), "only those tabs ask for them")
	require.Contains(t, inbox, `const choices = noAction ? noActionVerdictLabel : verdictLabel;`)
	require.Contains(t, inbox, `{Object.entries(choices).map(([value, label]) => (`)
	require.Contains(t, inbox, `expectedAction: verdict === "reject" && expectedAction !== noExpected ? expectedAction : "",`)
	require.Contains(t, inbox, `{noAction && verdict === "reject" ? (`)
	require.Contains(t, inbox, `{pending && !noAction ? `+"` · waits until ${formatDateTime(p.expiresAt)}`"+` : ""}`, "it never expires, so no deadline is shown")
	// Nothing goes anywhere and there is no payload to read or edit.
	require.Contains(t, inbox, "{noAction ? null : (\n        <>\n          {deciding ? null : (\n          <div>\n            <p className=\"label-mono mb-2 text-[12px] text-muted\">Where it goes</p>")
}

// A record of no action that names none has no risk to show, so the risk
// badge shows nothing rather than " risk".
func TestNoRiskShowsNoBadge(t *testing.T) {
	data, err := os.ReadFile("src/components/ui/badges.tsx")
	require.NoError(t, err)
	src := string(data)
	badge := src[strings.Index(src, "export function RiskBadge("):]
	badge = badge[:strings.Index(badge, "\n}\n")]
	require.Contains(t, badge, "if (!risk) return null;")
}
