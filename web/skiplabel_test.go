package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Why a proposal waits is worded once, on the server (proposals.ReasonOf),
// and the web shows the server's sentence: no page keeps its own table of
// reasons, which drifted from the agent's and the chat tool's words.
func TestTheWebShowsTheServersWordsForAReason(t *testing.T) {
	format, err := os.ReadFile("src/lib/format.ts")
	require.NoError(t, err)
	require.NotContains(t, string(format), "skipLabel", "no table of reasons in the web")
	require.NotContains(t, string(format), "function skipText", "no table of reasons in the web")

	pages, err := filepath.Glob("src/pages/*.tsx")
	require.NoError(t, err)
	require.NotEmpty(t, pages)
	for _, page := range pages {
		data, err := os.ReadFile(page)
		require.NoError(t, err)
		require.NotContains(t, string(data), "skipText(", "%s words a reason itself", page)
	}
	inbox, err := os.ReadFile("src/pages/InboxPage.tsx")
	require.NoError(t, err)
	require.Equal(t, 2, strings.Count(string(inbox), ".skipText || "), "the inbox row and the detail show the server's sentence, and the code if a server sends none")
}
