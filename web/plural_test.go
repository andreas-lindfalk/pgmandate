package web

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
)

// A count a person reads takes its noun in the singular for one: "with 1
// reference", "1 event", "for 1 day", "1 proposal a minute". Counts that can
// be one go through countOf (or executions, built on it); a bare number
// followed by a plural noun is how "with 1 references" got into the inbox.
func TestCountsThatCanBeOneArePluralisedByCountOf(t *testing.T) {
	format, err := os.ReadFile("src/lib/format.ts")
	require.NoError(t, err)
	require.Contains(t, string(format), "return `${value} ${value === 1 ? one : many}`;")
	require.Contains(t, string(format), `return countOf(n, "execution", "executions");`)

	pages, err := filepath.Glob("src/pages/*.tsx")
	require.NoError(t, err)
	require.NotEmpty(t, pages)
	// A number in a template or in JSX, then one of the nouns a count of
	// one has been seen with.
	bare := regexp.MustCompile(`\$?\{[^{}]*(length|Number\([^)]*\)|days|maxPerMinute|events)[^{}]*\} (references|events|days|proposals)\b`)
	for _, page := range pages {
		data, err := os.ReadFile(page)
		require.NoError(t, err)
		require.Empty(t, bare.FindAllString(string(data), -1), "%s: a count that can be one, without countOf", page)
	}

	inbox, err := os.ReadFile("src/pages/InboxPage.tsx")
	require.NoError(t, err)
	require.Contains(t, string(inbox), "`Read it all, with ${countOf(proposal.evidence.length, \"reference\", \"references\")}`")
	evidence, err := os.ReadFile("src/pages/EvidencePage.tsx")
	require.NoError(t, err)
	require.Contains(t, string(evidence), `{countOf(chain.data.events, "event", "events")}, each linked`)
	agents, err := os.ReadFile("src/pages/AgentsPage.tsx")
	require.NoError(t, err)
	require.Contains(t, string(agents), `Up to {countOf(agent.maxPerMinute, "proposal", "proposals")} a minute`)
	mandates, err := os.ReadFile("src/pages/MandatesPage.tsx")
	require.NoError(t, err)
	require.Contains(t, string(mandates), `for {countOf(Number(days) || 0, "day", "days")}`)
}
