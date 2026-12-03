package web

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Trying a draft mandate (docs/design-trying.md): any person may, so an
// owner tries from the grant form and a reviewer from the same terms
// without the grant. A result is shown only for the terms it was tried
// with, so a person never reads figures for terms they have since changed.
func TestADraftMandateIsTriedBeforeItIsGranted(t *testing.T) {
	data, err := os.ReadFile("src/pages/MandatesPage.tsx")
	require.NoError(t, err)
	src := string(data)
	start := strings.Index(src, "function GrantDialog(")
	require.GreaterOrEqual(t, start, 0)
	end := strings.Index(src[start:], "\nfunction ")
	require.Positive(t, end)
	dialog := src[start : start+end]

	require.Regexp(t, `session\.isOwner \? \(\s+<GrantDialog onDone=\{refresh\}[\s\S]*?/>\s+\) : \(\s+<GrantDialog onDone=\{refresh\} tryOnly />`, src, "a reviewer tries too")
	require.Contains(t, dialog, "api.mandates.tryMandate(request),")
	require.Contains(t, dialog, `agentId: agentId === "*" ? "" : agentId,`)
	require.Contains(t, dialog, "const canTry = loaded && !!agentId && patterns.length > 0 && budgetValid && atMostValid;", "a try needs only the terms that decide")
	// A fraction would throw in BigInt in the click handler, with no message.
	require.Contains(t, dialog, "const budgetValid = Number.isInteger(Number(budget)) && Number(budget) > 0;")
	require.Contains(t, dialog, "const ready = loaded && !!agentId && patterns.length > 0 && !!policy.trim() && budgetValid && daysValid && atMostValid && accountable && stalePicked.length === 0;", "an action that can no longer be granted is removed first")
	require.Contains(t, dialog, "const tryTerms = [agentId, patterns.join(\",\"), maxRisk, budget, condition.trim(), atMostTerms, since, until].join(\"|\");", "figures are for the “at most” they were tried with")
	// Days are UTC days, as the budget's months are and as the command line
	// reads them, so the same date means the same window everywhere.
	require.Contains(t, dialog, "since: since ? timestampFromDate(new Date(`${since}T00:00:00Z`)) : undefined,")
	require.Contains(t, dialog, "until: until ? timestampFromDate(new Date(`${until}T00:00:00Z`)) : undefined,")
	// The terms travel with the request, taken at the click: a term changed
	// while it runs never relabels the answer as the new terms'.
	require.Contains(t, dialog, "onSuccess: (result, { terms, opening: openedAt }) => {\n      if (openedAt === opening.current) setTried({ terms, result });")
	require.Contains(t, dialog, "tryDraft.mutate({\n      terms: tryTerms,\n      opening: opening.current,\n      request: {")
	// An answer that lands after the dialog was closed or opened again is
	// dropped, and every opening starts with no try pending or failed.
	require.Contains(t, dialog, "const onOpenChange = (next: boolean) => {\n    opening.current += 1;\n    if (next) {\n      tryDraft.reset();")
	require.NotContains(t, dialog, "setTried({ terms: tryTerms", "never the terms of the render the answer lands in")
	require.Contains(t, dialog, "{tried && tried.terms === tryTerms ? (\n                <TryResults result={tried.result} everyAgent={agentId === \"*\"} windowed={!!since || !!until} />", "figures only for the terms they were tried with")
	require.Contains(t, dialog, `<div role="status" aria-live="polite">`, "a screen reader hears the result")
	require.Contains(t, dialog, "The terms have changed since the last try.")
	require.Contains(t, dialog, "setTried(null);", "every opening starts without an earlier try")

	// Without the grant: no policy, days or department, no accountability,
	// no grant button.
	policyAt := strings.Index(dialog, `<Field label="Policy reference"`)
	require.Positive(t, policyAt)
	require.Contains(t, dialog[:policyAt], "{tryOnly ? null : (", "the grant's own fields are left out of a try")
	require.Contains(t, dialog, "{!tryOnly && agentId && patterns.length > 0 && loaded ? (", "the accountability preview is the grant's")
	require.Contains(t, dialog, ") : tryOnly ? null : (\n              <Button type=\"submit\" loading={grant.isPending} disabled={!ready}>")

	// The results link each proposal to its page, and say what the figures
	// are not.
	resultsAt := strings.Index(src, "function TryResults(")
	require.Positive(t, resultsAt)
	require.Contains(t, src, "<Link to={`/inbox/${p.id}`} target=\"_blank\" rel=\"noopener noreferrer\"", "a new tab, so the draft is not lost")
	require.Contains(t, src[resultsAt:], "these figures rest on the agent&apos;s claims, except that where an action has a", "the main caveat, where the decision is made")
	require.Contains(t, src, "<FactsCounts result={result} />", "and what of it rests on facts, beside it")
	require.Contains(t, src[resultsAt:], "Dry runs\n        count against the budget as though they had been live.")
	require.Contains(t, src[resultsAt:], `title="Allowed, and a person rejected or edited"`)
	require.Contains(t, src[resultsAt:], `title="Left to a person, and a person approved as proposed"`)
	require.Contains(t, src, "The {list.length} newest are shown, of {String(total)}.", "a list that was cut says so")
}

// A try counts the budget in the month each proposal was made, so it never
// says "this month" about one made in another.
func TestATrysBudgetReasonNamesTheMonthOfTheProposal(t *testing.T) {
	data, err := os.ReadFile("src/pages/MandatesPage.tsx")
	require.NoError(t, err)
	src := string(data)
	require.Contains(t, src, `budget_spent: "The budget for the month it was made in was already spent",`)
	require.Contains(t, src, "return tryReasonLabel[reason] ?? (text || reason);", "otherwise the server's sentence")
	require.Contains(t, src, `action_not_connected: "The action is not connected to any system now",`, "not 'can only be rejected', which reads wrong of the past")
	require.Contains(t, src, "{tryReasonText(r.reason, r.text)}")
	require.Contains(t, src, "` · ${tryReasonText(p.reason, p.reasonText)}`")
	results := src[strings.Index(src, "function ReasonList("):strings.Index(src, "function MandateRow(")]
	require.NotContains(t, results, ".text}", "every reason a try shows goes through tryReasonText")
}

// Enter in the try's date field tries, and never submits the grant form
// around it: an owner who ticked "I am accountable" would otherwise grant a
// mandate while asking to see its figures.
func TestEnterInTheTryNeverGrants(t *testing.T) {
	data, err := os.ReadFile("src/pages/MandatesPage.tsx")
	require.NoError(t, err)
	src := string(data)
	since := src[strings.Index(src, `id="since"`):]
	since = since[:strings.Index(since, "/>")]
	require.Contains(t, since, "onKeyDown={(e) => {\n                    if (e.key === \"Enter\") {\n                      e.preventDefault();\n                      runTry();")
	require.Contains(t, src, "if (tryOnly) runTry();\n            else if (ready) grant.mutate({ anyway: false, terms });", "in a try alone, Enter tries; a grant goes ahead only on what it checks")
}

// Only the refusal of whichever ran last is shown, so an old grant refusal
// never stands beside a newer try's figures, nor the other way round.
func TestOnlyTheLatestRefusalIsShown(t *testing.T) {
	data, err := os.ReadFile("src/pages/MandatesPage.tsx")
	require.NoError(t, err)
	src := string(data)
	require.Contains(t, src, "const latest = grant.submittedAt >= tryDraft.submittedAt ? grant : tryDraft;")
	require.Contains(t, src, `const refusal = latest.isError ? errorText(latest.error) : "";`)
}

// A try that judged nothing still shows the proposals the agent should have
// made: an agent that only recorded no action is where they matter most.
func TestATryThatJudgedNothingStillShowsWhatWasMissed(t *testing.T) {
	data, err := os.ReadFile("src/pages/MandatesPage.tsx")
	require.NoError(t, err)
	src := string(data)
	results := src[strings.Index(src, "function TryResults("):]
	empty := results[:strings.Index(results, "  return (\n    <div className=\"flex flex-col gap-4")]
	require.Contains(t, empty, "if (result.judged === 0n) {")
	require.Contains(t, empty, "<Missed count={result.missed} />")
	require.Contains(t, empty, `{everyAgent ? "any agent" : "this agent"}`)
}
