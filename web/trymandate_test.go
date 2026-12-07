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

	require.Regexp(t, `session\.isOwner \? \(\s+<>[\s\S]*?<GrantDialog onDone=\{refresh\} start=\{grantStart\}[\s\S]*?\) : \(\s+<GrantDialog onDone=\{refresh\} tryOnly start=\{tryStart\} onClosed=\{endTryLink\} />`, src, "a reviewer tries too")
	require.Contains(t, dialog, "api.mandates.tryMandate(request),")
	require.Contains(t, dialog, `agentId: agentId === "*" ? "" : agentId,`)
	require.Contains(t, dialog, "const canTry = loaded && !!agentId && patterns.length > 0 && budgetValid && atMostValid;", "a try needs only the terms that decide")
	// A fraction would throw in BigInt in the click handler, with no message.
	require.Contains(t, dialog, "const budgetValid = Number.isInteger(Number(budget)) && Number(budget) > 0;")
	require.Contains(t, dialog, "const ready = loaded && !!agentId && patterns.length > 0 && !!policy.trim() && budgetValid && daysValid && atMostValid && accountable && stalePicked.length === 0 && examplesComplete;", "an action that can no longer be granted is removed first, and every example is complete")
	require.Contains(t, dialog, "const tryTerms = [agentId, patterns.join(\",\"), maxRisk, budget, condition.trim(), atMostTerms, since, until, everyAttempt].join(\"|\");",
		"figures are for the “at most” and the attempts they were tried with")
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
	require.Contains(t, dialog, "{tried && tried.terms === tryTerms ? (\n                <TryResults result={tried.result} everyAgent={agentId === \"*\"} windowed={!!since || !!until} everyAttempt={everyAttempt} />", "figures only for the terms they were tried with")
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
	require.Contains(t, src[resultsAt:], "Dry runs count against the budget as though they had been live.")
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

// A try that judged nothing still shows the records of no action and the
// proposals the agent should have made: an agent that only recorded no
// action is where they matter most.
func TestATryThatJudgedNothingStillShowsWhatWasMissed(t *testing.T) {
	data, err := os.ReadFile("src/pages/MandatesPage.tsx")
	require.NoError(t, err)
	src := string(data)
	results := src[strings.Index(src, "function TryResults("):]
	empty := results[:strings.Index(results, "  return (\n    <div className=\"flex flex-col gap-4")]
	require.Contains(t, empty, "if (result.judged === 0n) {")
	require.Contains(t, empty, "<NoActions result={result} everyAgent={everyAgent} />")
	require.Contains(t, empty, "<EarlierAttempts result={result} everyAgent={everyAgent} />", "and what it set aside, which may be all it read")
	require.Contains(t, empty, `${everyAgent ? "any agent" : "this agent"}`)
	require.Contains(t, empty, `{result.earlierAttempts > 0n
            ? "Nothing was judged: every proposal of these actions made"`, "never \"no proposal was made\" when every one was set aside")
}

// The try's second round (docs/design-try-second-round.md, 2 to 5): every
// attempt on request, the earlier attempts set aside with the objections
// among them, the comparisons in the way, the records of no action, and a
// try of the mandate a dry run would be allowed under, from the inbox.
func TestTheTrysSecondRound(t *testing.T) {
	src := source(t, "src/pages/MandatesPage.tsx")
	dialog := src[strings.Index(src, "function GrantDialog("):]
	dialog = dialog[:strings.Index(dialog, "\nfunction ")]
	require.Contains(t, dialog, "        everyAttempt,\n      },\n    });", "asked of the server")
	require.Contains(t, dialog, "setEveryAttempt(false);", "every opening starts with the latest attempts")
	require.Contains(t, dialog, `onChange={(e) => setEveryAttempt(e.target.checked)} aria-describedby="every-attempt-hint"`)

	results := src[strings.Index(src, "function TryResults("):]
	results = results[:strings.Index(results, "\nfunction ")]
	for _, part := range []string{"<Terms result={result} />", "<EarlierAttempts result={result} everyAgent={everyAgent} />", "<NoActions result={result} everyAgent={everyAgent} />"} {
		require.Contains(t, results, part)
	}
	require.Contains(t, results, `" Where the agent named the case it answered, only its latest attempt at each case in this time is judged."`)
	earlier := src[strings.Index(src, "function EarlierAttempts("):]
	earlier = earlier[:strings.Index(earlier, "\nfunction ")]
	require.Regexp(t, `People rejected or edited\{" "\}\s+<span className="font-medium">\{String\(result\.earlierObjected\)\}</span>`, earlier,
		"what a reused case reference set aside stays in sight")
	require.Contains(t, earlier, "result.earlierMissed > 0n ? (", "a miss set aside too")
	require.Regexp(t, `What was carried out of them, by a person or a mandate, still counts\s+under an action&apos;s cap per key`, earlier,
		"a cap counts what happened, whichever attempt it was")
	require.Contains(t, earlier, "if (result.earlierAttempts === 0n && result.earlierMissed === 0n) return null;")
	// With every agent tried, the figures are no one agent's.
	require.Contains(t, earlier, `{everyAgent ? "an agent" : "the agent"} tried`)
	require.Contains(t, src, `{everyAgent ? "The agents recorded that they" : "The agent recorded that it"} would do nothing`)
	require.Contains(t, src, `was an earlier attempt at a case ${everyAgent ? "its agent" : "the agent"} tried again later`)
	terms := src[strings.Index(src, "function Terms("):]
	terms = terms[:strings.Index(terms, "\nfunction ")]
	require.Contains(t, terms, "{String(alone)}")
	require.Contains(t, terms, "{String(unknown)}")
	require.Contains(t, terms, "{String(approved)}")
	require.Contains(t, terms, "result.conditionWhole > 0n", "what no one comparison explains is said too")
	require.NotContains(t, terms, "payloadJson", "a comparison, never a value")
	require.Contains(t, src, `{p.caseRef ? <span className="font-mono text-[12px] text-muted">case {p.caseRef}</span> : null}`)

	// A try link opens a try, for an owner as for a reviewer.
	require.Contains(t, src, `(params.get("grant") || params.get("try")) && params.get("agent") && params.get("action")`)
	require.Contains(t, src, `const tryStart = linkStart && params.get("try") ? linkStart : undefined;`)
	// An owner's try link opens a dialog without a second button, and
	// closing the grant dialog leaves it open.
	require.Contains(t, src, "{tryStart ? <GrantDialog onDone={refresh} tryOnly trigger={false} start={tryStart} onClosed={endTryLink} /> : null}")
	require.Contains(t, src, "<GrantDialog onDone={refresh} start={grantStart} onClosed={endGrantLink} />")
	require.Contains(t, src, "const endGrantLink = () => grantStart && setParams(")
	require.Contains(t, src, "{trigger ? (\n        <DialogTrigger asChild>")

	link := source(t, "src/lib/mandates.ts")
	require.Contains(t, link, `try: "1",`)
	require.Contains(t, link, "at_most: atMostParam(mandate.atMost),", "a try without its \"at most\" would allow more")
	require.NotContains(t, link, "replaces", "a try replaces nothing")

	inbox := source(t, "src/pages/InboxPage.tsx")
	require.Contains(t, inbox, `const basisMandateId = one.data?.proposal?.dryRun ? (one.data.proposal.executionBasis?.mandateId ?? "") : "";`)
	require.Contains(t, inbox, "enabled: !!basisMandateId,", "read only for a dry run a mandate would allow")
	// The one mandate, not the list of every mandate ever granted, since
	// the page is opened once a dry run.
	require.Contains(t, inbox, "queryFn: () => api.mandates.getMandate({ id: basisMandateId }),")
	require.NotContains(t, inbox, "listMandates({ includeEnded: true })")
	require.Contains(t, inbox, "A dry run spends nothing, so each is judged against what live executions have spent")
	require.Contains(t, inbox, "<Link to={tryLink(basisMandate)}")
}
