package web

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The overview is the first page, and says what happened in one place.
func TestTheOverviewIsTheFirstPage(t *testing.T) {
	app := source(t, "src/App.tsx")
	require.Contains(t, app, `<Route index element={<Navigate to="/overview" replace />} />`)
	require.Contains(t, app, `<Route path="/overview" element={<OverviewPage />} />`)
	shell := source(t, "src/components/layout/AppShell.tsx")
	require.Less(t, strings.Index(shell, `to="/overview"`), strings.Index(shell, `to="/inbox"`), "first in the navigation")
	page := page(t, "OverviewPage.tsx")
	for _, part := range []string{`label="Allowed by a mandate"`, `label="Waiting for a person"`, `label="Needs attention"`, `label="Budgets nearly spent"`, `title="By action"`, `title="By agent"`} {
		require.Contains(t, page, part)
	}
	require.Contains(t, page, "api.proposals.getOverview({ days: Number(days) })", "one call, the window by the server's clock")
	require.Contains(t, page, "value={o.attentionTotal}", "the total, not a list cut short")
	require.Contains(t, page, "Showing {o.attention.length} of {String(o.attentionTotal)}")
	require.Contains(t, page, "to={`/inbox/${a.proposalId}`}", "each thing that needs attention opens its proposal")
}

// The inbox has two views, and its view and filters live in the address.
func TestTheInboxHasTwoViewsAndFiltersInTheAddress(t *testing.T) {
	inbox := page(t, "InboxPage.tsx")
	require.Contains(t, inbox, `const view = params.get("view") === "history" ? "history" : "needs";`)
	require.Contains(t, inbox, `{v === "needs" ? "Needs you" : "History"}`)
	require.Contains(t, inbox, `const agentId = params.get("agent") ?? "";`)
	require.Contains(t, inbox, `const action = params.get("action") ?? "";`)
	require.Contains(t, inbox, "navigate(`/inbox/${p.id}${search}`)", "opening a proposal keeps the filters")
	require.NotContains(t, inbox, "const tabs", "no eleven tabs")
	// A decision with nothing else waiting keeps the decided proposal open.
	next := inbox[strings.Index(inbox, "const next = () => {"):]
	next = next[:strings.Index(next, "\n  };")]
	require.NotContains(t, next, `navigate("/inbox")`, "never back to an empty list")
	require.Contains(t, next, `current.status === "pending" && after.length`, "every waiting queue opens its next, dry runs and records of no action included")
	require.Contains(t, inbox, `tabIndex={view === v ? 0 : -1}`, "a roving tab stop")
	require.Contains(t, inbox, `if (e.key !== "ArrowRight" && e.key !== "ArrowLeft") return;`, "arrow keys move between the views")
}
