package web

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// A proposal's page names its case and lists the agent's attempts at it,
// and the inbox filters by case from the address, so the page's link to
// the case opens the list it means (docs/design-try-second-round.md, 1).
func TestTheInboxShowsACaseAndItsAttempts(t *testing.T) {
	inbox := source(t, "src/pages/InboxPage.tsx")

	// The filter is in the address, asked of the server and in the query's
	// key, so a change of case reads again; it counts as a filter for the
	// empty list's words.
	require.Contains(t, inbox, `const caseRef = params.get("case") ?? "";`)
	require.Contains(t, inbox, `queryKey: ["proposals", tab, agentId, action, mandateId, caseRef,`)
	require.Contains(t, inbox, "        mandateId,\n        caseRef,\n")
	require.Contains(t, inbox, `const filtered = !!(agentId || action || mandateId || caseRef ||`)
	require.Contains(t, inbox, `onClick={() => choose({ case: "" })}`, "the filter says so and can be lifted")
	// Like the agent and the action, a case means the same in every view,
	// so a change of view keeps it.
	reset := inbox[strings.Index(inbox, "const viewReset"):]
	reset = reset[:strings.Index(reset, "\n")]
	require.NotContains(t, reset, "case:")

	// The page: the case beside the run, a mark when a later run tried it
	// again, and the attempts when there is more than this one.
	require.Contains(t, inbox, "{` · case ${p.caseRef}`}")
	require.Contains(t, inbox, `{p.earlierAttempt ? <Badge tone="neutral">tried again later</Badge> : null}`)
	require.Contains(t, inbox, `{p.caseRef && (one.data.caseAttempts.length > 1 || one.data.moreCaseAttempts) ? (`)
	require.Contains(t, inbox, `<CaseAttempts proposal={p} attempts={one.data.caseAttempts} more={one.data.moreCaseAttempts} />`)
	// A case is the agent's own: the link to it in History names the agent
	// too, and reads every outcome.
	require.Contains(t, inbox, "const all = `/inbox?view=history&case=${encodeURIComponent(proposal.caseRef)}&agent=${proposal.agentId}`;")
	require.Contains(t, inbox, "{more ? `The ${attempts.length} newest, ${kinds},` : kinds} at case", "a list cut short says so")
	// An attempt is a run's: the rows are proposals, which one run may make
	// several of, and records of no action, each kind counted as itself as
	// History lists them.
	require.Contains(t, inbox, `countOf(attempts.length - noActions, "proposal", "proposals")`)
	require.Contains(t, inbox, `countOf(noActions, "record of no action", "records of no action")`)
	// Each agent names its own cases: without an agent, the filter says it
	// holds every agent's.
	require.Contains(t, inbox, `{agentId ? "the agent's own id for it" : "as each agent named it: pick an agent for one agent's case"}`)
	require.Contains(t, inbox, `aria-current={self || undefined}`)
}
