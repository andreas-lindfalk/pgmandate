package web

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The Evidence table reads the log a page at a time, newest first: the next
// page starts before the last event shown, and asks only while the server
// says there are more. A list that stopped at a fixed number would let an
// auditor who filters think they had seen everything (docs/design-ui-overhaul.md).
func TestTheEvidenceTablePagesFromTheLastEventShown(t *testing.T) {
	data, err := os.ReadFile("src/pages/EvidencePage.tsx")
	require.NoError(t, err)
	src := string(data)

	require.Contains(t, src, "useInfiniteQuery(", "the events are read a page at a time")
	require.Contains(t, src, "beforeSeq: pageParam,", "a page asks for the events before the last one shown")
	require.Contains(t, src, "getNextPageParam: (last) => (last.more && last.events.length ? last.events[last.events.length - 1].seq : undefined),",
		"the next page starts at the last event shown, and only while the server says there are more")
	require.NotRegexp(t, `listEvents\(\{[^}]*limit:\s*\d`, src, "a literal limit beside the page size")

	table := strings.Index(src, "</ul>\n          </Card>")
	require.Positive(t, table)
	footer := regexp.MustCompile(`<MoreFooter\s+shown=\{loaded\.length\}[\s\S]{0,200}?more=\{!!events\.hasNextPage\}`).FindStringIndex(src)
	require.NotNil(t, footer, "the list says how much it shows and offers the next page")
	require.Greater(t, footer[0], table, "under the list")
}

// Every kind of event is in exactly one of the groups Evidence filters by,
// so filtering by what happened never hides a kind of event for good.
func TestEveryEventTypeIsInOneEvidenceGroup(t *testing.T) {
	format, err := os.ReadFile("src/lib/format.ts")
	require.NoError(t, err)
	src := string(format)
	start := strings.Index(src, "export const eventLabel")
	require.GreaterOrEqual(t, start, 0)
	end := strings.Index(src[start:], "\n};")
	labels := regexp.MustCompile(`"([a-z_]+\.[a-z_]+)":`).FindAllStringSubmatch(src[start:start+end], -1)
	require.NotEmpty(t, labels)

	page, err := os.ReadFile("src/lib/events.ts")
	require.NoError(t, err)
	p := string(page)
	start = strings.Index(p, "export const eventGroups")
	require.GreaterOrEqual(t, start, 0, "src/lib/events.ts has no eventGroups")
	end = strings.Index(p[start:], "\n];")
	groups := p[start : start+end]
	for _, m := range labels {
		require.Equal(t, 1, strings.Count(groups, `"`+m[1]+`"`), "%s is in %d groups of eventGroups, not one", m[1], strings.Count(groups, `"`+m[1]+`"`))
	}
	for _, m := range regexp.MustCompile(`"([a-z_]+\.[a-z_]+)"`).FindAllStringSubmatch(groups, -1) {
		require.Contains(t, src[strings.Index(src, "export const eventLabel"):], `"`+m[1]+`":`, "eventGroups names %s, which eventLabel does not", m[1])
	}
}
