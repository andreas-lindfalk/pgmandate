package web

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// A replacement for a spent mandate starts from all of its terms that bound
// it: a replacement without the condition would allow more than the mandate
// it replaces.
func TestAReplacementKeepsTheConditionAndTheDepartment(t *testing.T) {
	src := page(t, "MandatesPage.tsx")
	link := src[strings.Index(src, "function changeLink("):]
	link = link[:strings.Index(link, "\n}\n")]
	require.Contains(t, link, "condition: mandate.condition,")
	require.Contains(t, link, "department: mandate.department,")
	require.Contains(t, link, "policy: mandate.policyRef,")
	require.Contains(t, link, "replaces: mandate.id,", "a change replaces the mandate in the grant")
	require.Contains(t, src, `condition: params.get("condition") ?? undefined,`)
	require.Contains(t, src, `replaces: params.get("replaces") ?? undefined,`)
	require.Contains(t, src, `setCondition(from?.condition ?? "");`)
	require.Contains(t, src, `setPolicy(from?.policy ?? "");`)
	require.Contains(t, src, `replaces: replacing ?? "",`)
	require.Contains(t, src, `setBudget(from?.budget ?? "100");`, "a link's budget is kept, not reset after it")
}

// A settled delivery's sentence keeps its spaces: JSX drops a line break
// between an expression and the next word.
func TestASettledDeliveryReadsAsASentence(t *testing.T) {
	src := page(t, "InboxPage.tsx")
	require.Contains(t, src, "settled it after the outcome at{\" \"}\n            {host} was unknown.")
}
