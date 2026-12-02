package web

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// A copy button says "Copied" for two seconds. A second click restarts the
// two seconds rather than letting the first click's timer cut it short, and
// leaving the page stops the timer, so it never sets state on a button that
// is gone. Both pages that copy use the one shared button.
func TestTheCopyButtonKeepsOneTimer(t *testing.T) {
	data, err := os.ReadFile("src/components/ui/copy-button.tsx")
	require.NoError(t, err)
	src := string(data)
	require.Contains(t, src, "React.useEffect(() => () => window.clearTimeout(timer.current), []);", "the timer stops when the button goes")
	clear := strings.Index(src, "window.clearTimeout(timer.current);\n")
	set := strings.Index(src, "timer.current = window.setTimeout(() => setCopied(false), 2000);")
	require.GreaterOrEqual(t, clear, 0, "a click clears the timer before it")
	require.Greater(t, set, clear, "and then starts its own")
	require.Equal(t, 1, strings.Count(src, "window.setTimeout("), "one timer, kept in the ref")

	for _, page := range []string{"src/components/ui/snippet.tsx", "src/pages/EvidencePage.tsx"} {
		data, err := os.ReadFile(page)
		require.NoError(t, err)
		require.Contains(t, string(data), `import { CopyButton } from "@/components/ui/copy-button";`, page)
		require.NotContains(t, string(data), "function CopyButton(", "%s keeps no copy button of its own", page)
	}
}
