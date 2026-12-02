package web

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
)

func source(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(data)
}

// The reasons a person can choose are the server's, in its order, each
// with words of its own.
func TestTheReasonsAreTheServers(t *testing.T) {
	format := source(t, "src/lib/format.ts")
	start := strings.Index(format, "export const reasons:")
	require.GreaterOrEqual(t, start, 0)
	end := strings.Index(format[start:], "];")
	values := regexp.MustCompile(`\{ value: "([a-z_]+)", label: "([^"]+)" \}`).FindAllStringSubmatch(format[start:start+end], -1)
	var codes []string
	labels := map[string]bool{}
	for _, v := range values {
		codes = append(codes, v[1])
		require.False(t, labels[v[2]], "%s has the words of another reason", v[1])
		labels[v[2]] = true
	}
	require.Equal(t, proposals.Reasons, codes)
	require.Contains(t, format, `"proposal.verdict": "A person's verdict on a dry run"`)
}

// On a dry run a person says what they would have done: approve with no
// reason, an edit or a rejection only with one. A dry run that waits can
// still be dismissed without a verdict; one a mandate would have allowed
// takes a verdict only. A live rejection sends its reason, or none.
func TestTheInboxAsksForAVerdictOnADryRun(t *testing.T) {
	inbox := source(t, "src/pages/InboxPage.tsx")
	require.Contains(t, inbox, `const judging = dry && !p.verdict && (pending || p.status === "would_allow");`)
	require.Contains(t, inbox, `reason: verdict === "approve" ? "" : reason,`)
	require.Contains(t, inbox, `payloadJson: verdictPayloadChanged ? verdictPayload : "",`, "an edited payload goes only with an edit that changed it")
	require.Contains(t, inbox, `const verdictPayloadChanged = verdict === "edit" && !verdictPayloadError && verdictPayload.trim() !== "" && !sameJson(verdictPayload, original);`)
	require.Contains(t, inbox, `disabled={!verdict || (verdict !== "approve" && (!reason || reason === noReason)) || !!verdictPayloadError}`, "an edit or a rejection waits for a reason, and an edit for valid JSON")
	require.Contains(t, inbox, `if (value === "edit" && !verdictPayload) setVerdictPayload(prettyJson(original));`, "an edit starts from the agent's payload")
	require.Contains(t, inbox, `{p.verdict.payloadJson ? (`, "a recorded edit shows the payload")
	require.Contains(t, inbox, `{pending ? (
              <Button variant="ghost" className="ml-auto" onClick={() => dismiss.mutate()} loading={dismiss.isPending}>`, "only a waiting dry run is dismissed")
	require.Contains(t, inbox, `api.proposals.rejectProposal({ id, note, reason: reason === noReason ? "" : reason })`, "no reason is sent as none")
	require.Contains(t, inbox, `reason: changed && reason !== noReason ? reason : ""`, "an approval sends a reason only with an edit")
	require.NotContains(t, inbox, "{pending && dry ? (", "the old dismiss-only form is gone")
}

// A field's link opens the owner's system in a new tab, without telling it
// where the reviewer came from, and the host it goes to is shown beside it.
func TestAFieldsLinkShowsWhereItGoes(t *testing.T) {
	inbox := source(t, "src/pages/InboxPage.tsx")
	card := inbox[strings.Index(inbox, "function FieldsCard("):]
	card = card[:strings.Index(card, "\n}\n")]
	require.Contains(t, card, `<a href={f.link} target="_blank" rel="noopener noreferrer"`)
	require.Contains(t, card, `{hostOf(f.link)}`)
	require.Contains(t, inbox, "{p.fields.length > 0 ? <FieldsCard fields={p.fields} /> : null}")
}

// Defining an action replaces its fields, so every save sends them, and the
// form opens with the fields the action has.
func TestTheActionFormKeepsItsFields(t *testing.T) {
	agents := source(t, "src/pages/ActionsPage.tsx")
	require.Contains(t, agents, "setFields((existing?.fields ?? []).map((f) => ({ path: f.path, label: f.label, link: f.link })));")
	require.Contains(t, agents, "fields: fields.map((f) => ({ path: f.path.trim(), label: f.label.trim(), link: f.link.trim() })),")
	require.Contains(t, agents, "<FieldsEditor fields={fields} onChange={setFields} />")
}
