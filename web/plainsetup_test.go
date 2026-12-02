package web

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func page(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("src/pages/" + name)
	require.NoError(t, err)
	return string(data)
}

// "Grant it anyway" stands only beside the terms the refusal was about, so
// an edit since is checked again before it can be granted.
func TestGrantAnywayIsForTheTermsChecked(t *testing.T) {
	src := page(t, "MandatesPage.tsx")
	require.Contains(t, src, "isGrantProblem(refusal) && grant.variables?.terms === terms")
	require.Contains(t, src, "onClick={() => grant.mutate({ anyway: true, terms })}")
	require.Contains(t, src, `toast.success(replacing ? "Mandate changed" : "Mandate granted", response.notes.length ? { description: response.notes.join(" ") } : undefined);`, "what did not stop a grant is said with it")
}

// Registering an agent issues its token; a token that fails leaves the
// agent registered, and says so, rather than invite a second registration.
func TestRegisteringIssuesTheToken(t *testing.T) {
	src := page(t, "AgentsPage.tsx")
	require.Contains(t, src, "api.agents.issueToken({ agentId: created.agent?.id ?? \"\", days: firstTokenDays })")
	require.Contains(t, src, "is registered, without a token")
	require.Contains(t, src, "if (issued) setSecret(issued);")
	inbox := page(t, "InboxPage.tsx")
	require.Contains(t, inbox, "It gets a token", "the first-run checklist's promise holds")
}

// The action form asks whether it may run without a person beside the
// risk; the check audience is shown when saved and on the card, under its
// technical details; and the
// department, which limits nothing, is shown only where one was set.
func TestTheActionFormSaysWhatMatters(t *testing.T) {
	src := page(t, "ActionsPage.tsx")
	risk := strings.Index(src, `htmlFor="action-risk"`)
	delegable := strings.Index(src, `htmlFor="action-delegable"`)
	wait := strings.Index(src, `htmlFor="action-wait"`)
	require.True(t, risk > 0 && risk < delegable && delegable < wait, "the question comes right after the risk")
	require.Contains(t, src, `label="Without a person?"`)
	require.Contains(t, src, `<Snippet title="Check audience" text={receiverFor.checkAudience} />`)
	require.Contains(t, src, "defined?.checkAudience && defined.checkAudience !== before?.checkAudience")
	require.Contains(t, src, `{action.checkAudience ? <Snippet title="Check audience" text={action.checkAudience} /> : null}`, "and on the card, under its technical details")
	require.Contains(t, src, "{existing?.department ? (")
	require.Contains(t, page(t, "AgentsPage.tsx"), "<WithoutAPerson explained={explained} isOwner={isOwner} />", "each agent says what it may do without a person")
}

// A check of facts that was refused or failed says so in a history; it
// never reads as one that confirmed the facts.
func TestARefusedCheckReadsAsOne(t *testing.T) {
	data, err := os.ReadFile("src/lib/format.ts")
	require.NoError(t, err)
	src := string(data)
	require.Contains(t, src, `if (p.outcome === "refused") return "Check refused";`, "named as the overview names it")
	require.Contains(t, src, "if (p.outcome === \"failed\") return `Facts check failed")
	for _, name := range []string{"EvidencePage.tsx", "InboxPage.tsx"} {
		require.Contains(t, page(t, name), "eventText(", name)
		require.NotContains(t, page(t, name), "eventLabel[", "%s labels events through eventText", name)
	}
	require.Contains(t, page(t, "AgentsPage.tsx"), "used this month", "budgets counted as the mandates list counts them")
}

// When an action with a checker is saved, the card that tells the checker
// its audience also shows the stand-in's command, filled in, for trying
// rules on facts before a checker exists.
func TestTheStandInCheckerIsOfferedWithTheCheckAudience(t *testing.T) {
	src := page(t, "ActionsPage.tsx")
	require.Contains(t, src, "{receiverFor.checkAudience && session.tenant ? (")
	require.Contains(t, src, "text={`pgmandate checker -tenant ${session.tenant.tenantId} -audience ${receiverFor.checkAudience} -facts facts.json`}")
	require.Contains(t, src, "Not for production.")
}
