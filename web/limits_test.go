package web

import (
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// runLimits runs a script against web/src/lib/limits.ts in Node (see
// runJSONModule) and returns what it printed. The module imports nothing,
// so Node runs it as it stands.
func runLimits(t *testing.T, names, script string) map[string]any {
	t.Helper()
	module, err := filepath.Abs("src/lib/limits.ts")
	require.NoError(t, err)
	return runJSONModule(t, "import { "+names+" } from "+strconv.Quote("file://"+filepath.ToSlash(module))+";\n"+script)
}

// A window is said in words, in the largest unit that divides it, with the
// noun in the singular for one: "1 hour", "30 minutes", "90 days". A value
// that is no whole number of a larger unit stays in the smaller one, so an
// hour and a half is "90 minutes" and never "1.5 hours". Every other
// duration on the pages is worded by the same function.
func TestAWindowReadsInWords(t *testing.T) {
	result := runLimits(t, "windowLabel", `
console.log(JSON.stringify({
  labels: [60, 120, 1800, 3600, 5400, 7200, 86400, 129600, 7776000, 31622400, 1, 90, 0].map((s) => windowLabel(s)),
  bigint: windowLabel(3600n),
}));
`)
	require.Equal(t, []any{
		"1 minute", "2 minutes", "30 minutes", "1 hour", "90 minutes", "2 hours", "1 day", "36 hours", "90 days", "366 days",
		"1 second", "90 seconds", "0 seconds",
	}, result["labels"])
	require.Equal(t, "1 hour", result["bigint"], "the API's int64 reads the same")

	format := page(t, "../lib/format.ts")
	require.Contains(t, format, `export { windowLabel as durationLabel } from "@/lib/limits";`, "one wording for every length of time")
	require.NotContains(t, format, "function durationLabel", "not a second implementation")
}

// A window is typed as a number and a unit, and read back from the seconds
// the server keeps into the largest unit that divides them, so an action or
// a mandate that is edited sends the window it had. What is not a window
// (empty, under a minute, over 366 days, not whole minutes, which the
// server refuses) and what is not
// a count (empty, zero, a fraction, over the server's most) is none.
func TestAWindowAndACountAreReadFromAForm(t *testing.T) {
	result := runLimits(t, "windowParts, windowSecondsOf, wholeCount, atMostOf, atMostRow", `
const back = (s) => { const p = windowParts(s); return windowSecondsOf(p.amount, p.unit); };
const sent = (row) => { const a = atMostOf(row); return a ? String(a.count) + "/" + String(a.windowSeconds) : null; };
console.log(JSON.stringify({
  parts: [7776000, 3600, 5400, 60, 90].map((s) => windowParts(s)),
  seconds: [["90", "days"], ["1", "hours"], ["30", "minutes"], ["1.5", "hours"], ["0.5", "days"], ["366", "days"]].map(([a, u]) => windowSecondsOf(a, u)),
  notWindows: [["", "days"], [" ", "hours"], ["0", "days"], ["0.5", "minutes"], ["367", "days"], ["abc", "hours"], ["-1", "days"], ["0.0001", "hours"], ["1.5", "minutes"], ["1.1", "minutes"], ["0.01", "hours"]].map(([a, u]) => windowSecondsOf(a, u)),
  roundTrip: [60, 1800, 3600, 5400, 86400, 129600, 7776000, 31622400].map((s) => back(s) === s),
  counts: ["1", "20", "1000000000", " 7 "].map(wholeCount),
  notCounts: ["", "0", "-1", "1.5", "abc", "1000000001"].map(wholeCount),
  row: atMostRow({ count: 20n, windowSeconds: 3600n }),
  sent: sent({ count: "20", amount: "1", unit: "hours" }),
  notSent: [sent({ count: "", amount: "1", unit: "hours" }), sent({ count: "20", amount: "", unit: "hours" }), sent({ count: "20", amount: "400", unit: "days" })],
}));
`)
	require.Equal(t, []any{
		map[string]any{"amount": "90", "unit": "days"},
		map[string]any{"amount": "1", "unit": "hours"},
		map[string]any{"amount": "90", "unit": "minutes"},
		map[string]any{"amount": "1", "unit": "minutes"},
		map[string]any{"amount": "1.5", "unit": "minutes"},
	}, result["parts"])
	require.Equal(t, []any{7776000.0, 3600.0, 1800.0, 5400.0, 43200.0, 31622400.0}, result["seconds"])
	require.Equal(t, []any{nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil}, result["notWindows"])
	require.Equal(t, []any{true, true, true, true, true, true, true, true}, result["roundTrip"], "a window read into a form is sent back as it was")
	require.Equal(t, []any{1.0, 20.0, 1000000000.0, 7.0}, result["counts"])
	require.Equal(t, []any{nil, nil, nil, nil, nil, nil}, result["notCounts"])
	require.Equal(t, map[string]any{"count": "20", "amount": "1", "unit": "hours"}, result["row"])
	require.Equal(t, "20/3600", result["sent"])
	require.Equal(t, []any{nil, nil, nil}, result["notSent"], "a row that is not complete is never sent")
}

// The sentences the pages build from a count and a window: a mandate's "at
// most" as the end of a list, an action's cap in a line, how many were
// carried out for a key, and how much of an "at most" is used.
func TestCountsWithinWindowsAsSentences(t *testing.T) {
	result := runLimits(t, "atMostText, atMostClause, perKeyText, carriedOutText, atMostUseText", `
const hour = { count: 20n, windowSeconds: 3600n };
const day = { count: 100n, windowSeconds: 86400n };
const life = { count: 1n, windowSeconds: 7776000n };
console.log(JSON.stringify({
  one: atMostText(hour),
  clauses: [atMostClause([]), atMostClause([hour]), atMostClause([hour, day]), atMostClause([hour, day, life])],
  cap: perKeyText("customer_id", life),
  capCase: perKeyText("customerId", { count: 3, windowSeconds: 60 }),
  carriedOut: [0, 1, 2, 12n].map(carriedOutText),
  use: [atMostUseText(hour, 3n), atMostUseText(hour, 20n), atMostUseText(hour, 21n), atMostUseText(hour, 0n), atMostUseText(hour, undefined)],
}));
`)
	require.Equal(t, "at most 20 in 1 hour", result["one"])
	require.Equal(t, []any{
		"",
		" and at most 20 in 1 hour",
		", at most 20 in 1 hour and at most 100 in 1 day",
		", at most 20 in 1 hour, at most 100 in 1 day and at most 1 in 90 days",
	}, result["clauses"])
	require.Equal(t, "At most 1 per customer_id in 90 days without a person", result["cap"])
	require.Equal(t, "At most 3 per customerId in 1 minute without a person", result["capCase"], "a field's name is kept as written")
	require.Equal(t, []any{"None was carried out", "1 was carried out", "2 were carried out", "12 were carried out"}, result["carriedOut"])
	require.Equal(t, []any{
		"3 of 20 used in 1 hour · 17 left",
		"20 of 20 used in 1 hour · none left",
		"21 of 20 used in 1 hour · none left",
		"0 of 20 used in 1 hour · 20 left",
		"20 in 1 hour",
	}, result["use"], "without a count from the server, the bound alone and no invented use")
}

// What a key field may be is read from the payload schema, as the server
// holds it: required, a string or an integer, on required objects on the
// way. A number, a field that is not required, a field inside an object
// that is not required and an array are not offered; neither is anything
// from a schema that does not parse.
func TestAKeyFieldIsOfferedFromTheSchema(t *testing.T) {
	result := runLimits(t, "keyFieldCandidates", `
const schema = JSON.stringify({
  type: "object",
  required: ["customer_id", "amount", "order", "tags", "seats", "ghost", "bad name"],
  properties: {
    customer_id: { type: "string", pattern: "^C-[0-9]+$" },
    amount: { type: "number" },
    seats: { type: "integer" },
    note: { type: "string" },
    tags: { type: "array" },
    "bad name": { type: "string" },
    order: { type: "object", required: ["id"], properties: { id: { type: "integer" }, memo: { type: "string" } } },
    extra: { type: "object", required: ["id"], properties: { id: { type: "string" } } },
  },
});
console.log(JSON.stringify({
  found: keyFieldCandidates(schema),
  notJson: keyFieldCandidates('{"type": "object"'),
  empty: keyFieldCandidates(""),
  noRequired: keyFieldCandidates('{"type":"object","properties":{"a":{"type":"string"}}}'),
  notObject: keyFieldCandidates('[1, 2]'),
}));
`)
	require.Equal(t, []any{
		map[string]any{"path": "customer_id", "type": "string"},
		map[string]any{"path": "order.id", "type": "integer"},
		map[string]any{"path": "seats", "type": "integer"},
	}, result["found"])
	for _, none := range []string{"notJson", "empty", "noRequired", "notObject"} {
		require.Equal(t, []any{}, result[none], none)
	}
}

// A change starts from the mandate's "at most" as well as its condition: a
// replacement without them would allow more than the mandate it replaces.
// They travel in the link as count and seconds, and anything in a link that
// is not one, or beyond the three a mandate may have, is left out.
func TestAReplacementKeepsItsAtMost(t *testing.T) {
	result := runLimits(t, "atMostParam, atMostFromParam", `
const param = atMostParam([{ count: 20n, windowSeconds: 3600n }, { count: 100n, windowSeconds: 86400n }]);
console.log(JSON.stringify({
  param,
  rows: atMostFromParam(param),
  none: atMostFromParam(""),
  mixed: atMostFromParam("x/1, 0/3600, 5/30, 7/60, 1/7776000,2/120,3/180, 20/1/hours"),
  empty: atMostParam([]),
}));
`)
	require.Equal(t, "20/3600,100/86400", result["param"])
	require.Equal(t, []any{
		map[string]any{"count": "20", "amount": "1", "unit": "hours"},
		map[string]any{"count": "100", "amount": "1", "unit": "days"},
	}, result["rows"])
	require.Equal(t, []any{}, result["none"])
	require.Equal(t, []any{
		map[string]any{"count": "7", "amount": "1", "unit": "minutes"},
		map[string]any{"count": "1", "amount": "90", "unit": "days"},
		map[string]any{"count": "2", "amount": "2", "unit": "minutes"},
	}, result["mixed"], "what is not a count within a window is dropped, and so is a fourth")
	require.Equal(t, "", result["empty"])

	src := page(t, "MandatesPage.tsx")
	link := src[strings.Index(src, "function changeLink("):]
	link = link[:strings.Index(link, "\n}\n")]
	require.Contains(t, link, "at_most: atMostParam(mandate.atMost),")
	require.Contains(t, src, `atMost: params.get("at_most") ?? undefined,`)
	require.Contains(t, src, `setAtMost(atMostFromParam(from?.atMost ?? ""));`)
	require.Equal(t, 2, strings.Count(src, "        atMost: atMostSent,\n"), "the grant and the try both send them")
}

// The proposals for a key are a link into History: of the action, searched
// for the key as the payload writes it (a string in its quotes, so C-1 does
// not also find C-10), made within the cap's window up to now, with the
// window's length so History can say whose window it is.
func TestTheProposalsForAKeyAreALinkIntoHistory(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 42, 0, time.UTC)
	result := runLimits(t, "keyHistoryLink", `
const now = `+strconv.FormatInt(now.UnixMilli(), 10)+`;
console.log(JSON.stringify({
  text: keyHistoryLink("refunds.issue", '"C-1"', 7776000n, now),
  number: keyHistoryLink("orders.cancel", "12345678901234567890", 3600, now),
  later: keyHistoryLink("refunds.issue", '"C-1"', 7776000n, now + 10000),
}));
`)
	link, err := url.Parse(result["text"].(string))
	require.NoError(t, err)
	require.Equal(t, "/inbox", link.Path)
	q := link.Query()
	require.Equal(t, "history", q.Get("view"))
	require.Equal(t, "refunds.issue", q.Get("action"))
	require.Equal(t, `"C-1"`, q.Get("q"))
	require.Equal(t, now.Truncate(time.Minute).Add(-90*24*time.Hour).Format("2006-01-02T15:04:05.000Z"), q.Get("since"))
	require.Equal(t, "7776000", q.Get("span"))
	require.Len(t, q, 5)
	require.Equal(t, result["text"], result["later"], "the address holds still within a minute")

	number, err := url.Parse(result["number"].(string))
	require.NoError(t, err)
	require.Equal(t, "12345678901234567890", number.Query().Get("q"), "a large id keeps every digit")
	require.Equal(t, now.Truncate(time.Minute).Add(-time.Hour).Format("2006-01-02T15:04:05.000Z"), number.Query().Get("since"))

	inbox := page(t, "InboxPage.tsx")
	require.Contains(t, inbox, "to={keyHistoryLink(proposal.action, use.keyJson, use.cap.windowSeconds, now)}")
	require.Contains(t, inbox, "Proposals of {proposal.action} that hold {use.keyJson}, made in the last {span}", "the link says what the search finds, not more")
	// History says whose window "since" is, shows no second window beside
	// it, and lifts both together.
	require.Contains(t, inbox, `const span = sinceDate ? Number(params.get("span")) || 0 : 0;`)
	require.Contains(t, inbox, "{span > 0 ? `the last ${windowLabel(span)}, the window of the action's cap per key` : \"the overview’s window\"}")
	require.Contains(t, inbox, `onClick={() => choose({ since: "", span: "" })}`)
	require.Contains(t, inbox, "{query && !sinceDate ? (\n                <div className=\"w-full sm:w-36\">", "the 30 days of a search are not offered beside a link's own window")
	require.Contains(t, inbox, `? query && !anyTime && !sinceDate`)
	require.Regexp(t, `const viewReset = \{[^}]*since: "", span: "" \};`, inbox, "a change of view clears it")
}

// The action form asks what a proposal is for and how many per key
// (docs/design-limits-per-key.md, 9). Defining replaces both, so an edit
// starts from what the action has and every save sends them; the cap is
// asked for, and sent, only with a key field.
func TestTheActionFormKeepsTheKeyFieldAndItsCap(t *testing.T) {
	src := page(t, "ActionsPage.tsx")
	start := strings.Index(src, "function DefineActionDialog(")
	require.GreaterOrEqual(t, start, 0)
	form := src[start : start+strings.Index(src[start:], "\nfunction ")]

	require.Contains(t, form, `setKeyField(existing?.keyField ?? "");`)
	require.Contains(t, form, "setCapOn(!!existing?.perKey);")
	require.Contains(t, form, "setCap(existing?.perKey ? atMostRow(existing.perKey) : startCap);")
	require.Contains(t, form, "const capValue = keyPath && capOn ? atMostOf(cap) : null;", "no cap without a key field")
	require.Contains(t, form, "        keyField: keyPath,\n        perKey: capValue ?? undefined,\n")

	require.Contains(t, form, `<legend className="text-[13.5px] font-medium">What a proposal is for</legend>`)
	require.Contains(t, form, `<Field
              label="Key field, optional"
              htmlFor="action-key-field"`)
	require.Contains(t, form, "const keyCandidates = keyFieldCandidates(schema);")
	require.Contains(t, form, "onClick={() => setKeyField(c.path)}", "a field of the schema goes in with a click")
	capAt := strings.Index(form, `<input type="checkbox" className="mt-0.5" checked={capOn}`)
	require.Positive(t, capAt)
	require.Contains(t, form[:capAt], "{keyPath ? (\n              <div className=\"flex flex-col gap-3\">", "the cap is offered only with a key field")
	for _, field := range []string{
		`<Field label="At most, per key" htmlFor="action-cap-count"`,
		`<Field label="Within" htmlFor="action-cap-window">`,
		`<Field label="Unit of the window" htmlFor="action-cap-unit">`,
	} {
		require.Contains(t, form, field, "every field has its label")
	}
	require.Contains(t, form, "`No mandate lets more than ${String(capValue.count)} through for one ${keyPath} within ${windowLabel(capValue.windowSeconds)}; a person can still approve.`")

	// What holds Save back is said, and Save points at it.
	require.Contains(t, form, "if (schemaError || timesProblem || fieldsProblem || factsProblem || keyProblem) return;")
	require.Contains(t, form, `timesProblem ? "action-times-problem" : keyProblem ? "action-key-problem" : factsProblem`)
	require.Contains(t, form, `<p id="action-key-problem" className="-mt-1 text-[12px] text-danger-ink">`)
	require.Contains(t, form, `"A key field needs a payload schema that requires it."`)
	require.Contains(t, form, "`A new key field starts the counts per key again: what was carried out before is named by ${existing.keyField}.`")
}

// An action's card says its key field and its cap in a line, shows what an
// owner should know about the key field as notes that do not rest on colour
// alone, and after a save shows what the server said about the change.
func TestAnActionsCardSaysItsCap(t *testing.T) {
	src := page(t, "ActionsPage.tsx")
	start := strings.Index(src, "function ActionRow(")
	require.GreaterOrEqual(t, start, 0)
	row := src[start : start+strings.Index(src[start:], "\nexport function ")]
	require.Contains(t, row, "{action.perKey ? perKeyText(action.keyField, action.perKey) : `A proposal is for its ${action.keyField}; no cap per key`}")
	require.Contains(t, row, "{action.keyNotes.map((note) => (")
	require.Contains(t, row, `<span className="font-medium">Note:</span> {note}`)
	require.Contains(t, row, `<span className="font-medium">Saved.</span> {note}`)
	require.Contains(t, src, "onDone(response.action, existing, response.notes);")
	require.Contains(t, src, "setSaved(defined && notes?.length ? { key: defined.key, notes } : null);")
	require.Contains(t, src, "savedNotes={saved?.key === action.key ? saved.notes : []}")
}

// The grant dialog's terms step takes up to three "at most", closed until
// asked for. Each field has its label, a row that is not complete holds the
// step back and says why, focus follows a row that is added or removed, and
// the terms a person is accountable for, and a try's figures are for,
// include them.
func TestTheGrantTakesAtMostWithinAWindow(t *testing.T) {
	src := page(t, "MandatesPage.tsx")
	start := strings.Index(src, "function GrantDialog(")
	require.GreaterOrEqual(t, start, 0)
	dialog := src[start : start+strings.Index(src[start:], "\nfunction ")]

	require.Contains(t, dialog, "const [atMost, setAtMost] = React.useState<AtMostRow[]>([]);", "none until asked for")
	require.Contains(t, dialog, "{atMost.length > 0 ? (\n            <fieldset className=\"flex flex-col gap-3\">\n              <legend className=\"text-[13px] font-medium\">At most, within a rolling window</legend>")
	require.Contains(t, dialog, "disabled={atMost.length >= maxAtMost}\n              aria-describedby=\"at-most-hint\"", "the button that adds a fourth says why it cannot")
	require.Contains(t, dialog, `? "A mandate has up to three."`)
	for _, label := range []string{"At most ${i + 1}: executions", "At most ${i + 1}: within", "At most ${i + 1}: unit", "Remove at most ${i + 1}"} {
		require.Contains(t, dialog, label)
	}
	require.Contains(t, dialog, "n === 2 ? stepDone(1) && budgetValid && atMostValid && (tryOnly || daysValid)")
	require.Contains(t, dialog, `? "Finish or remove the “at most” that is not complete."`)
	require.Contains(t, dialog, "const terms = [agentId, picked.join(\",\"), pattern, maxRisk, budget, policy, days, condition.trim(), atMostTerms].join(\"|\");",
		"a changed “at most” asks for the tick again")
	require.Contains(t, dialog, "if (atMostFocus.row < 0) addAtMostButton.current?.focus();\n    else document.getElementById(`at-most-count-${atMostFocus.row}`)?.focus();")
	require.Contains(t, dialog, "setAtMostFocus({ row: atMost.length });")
	require.Contains(t, dialog, "setAtMostFocus({ row: -1 });")
	require.Contains(t, dialog, "a month\n                {atMostClause(atMostSent)}, for {countOf(Number(days) || 0, \"day\", \"days\")}", "the sentence a person is accountable for says them")
	require.Contains(t, dialog, `{atMostSent.length ? "each “at most” counts from empty, " : ""}and its days count from today.`)
}

// A mandate's sentence says its "at most", and how much of each is used
// within its window now stands with the budget's use. One that is used up
// is not called "in force" without saying that what it covers waits.
func TestAMandateSaysItsAtMost(t *testing.T) {
	src := page(t, "MandatesPage.tsx")
	row := src[strings.Index(src, "function MandateRow("):strings.Index(src, "export function MandatesPage(")]
	require.Regexp(t, regexp.MustCompile(`risk</span>\s*\{atMostClause\(mandate\.atMost\)\}\s*\{mandate\.condition \? \(`), row)
	require.Contains(t, row, "<li key={i}>{atMostUseText(a, mandate.spentWithin[i])}</li>")
	require.Contains(t, row, "{!ended && mandate.atMost.length > 0 ? (", "a count within a window now means nothing for a mandate that has ended")
	require.Contains(t, row, "const windowFull = !ended && mandate.atMost.some((a, i) => mandate.spentWithin[i] !== undefined && mandate.spentWithin[i] >= a.count);")
	require.Contains(t, row, `<Badge tone="warning">at most reached</Badge>`)
	require.Contains(t, row, "Room comes back as the window moves\n          on, not at the start of a month.")
}

// A try that judged proposals against a rolling window says what those
// figures rest on (docs/design-limits-per-key.md, 8), and words the three
// reasons for a draft in the past rather than as the inbox does for every
// mandate now.
func TestATrySaysWhatItsWindowsRestOn(t *testing.T) {
	src := page(t, "MandatesPage.tsx")
	note := src[strings.Index(src, "function WindowedNote("):strings.Index(src, "function TryResults(")]
	require.Contains(t, note, "if (result.windowed <= 0n) return null;")
	require.Contains(t, note, `{result.windowed === 1n ? "was" : "were"} judged against a rolling window.`)
	require.Contains(t, note, "counts each proposal when it was made, so a replay counts when it was replayed, and the counts start empty where the try starts")
	require.Contains(t, note, `{everyAgent ? "." : "; with one agent named, what other agents had carried out for a key is not counted."}`)
	require.Contains(t, src, "<WindowedNote result={result} everyAgent={everyAgent} />")
	for _, label := range []string{
		`limit_reached: "An “at most” of the draft was already used up within its window",`,
		`key_limit_reached: "Enough of its action was already counted for its key within the cap’s window",`,
		`key_missing: "Its action has a cap per key, and it names no key",`,
	} {
		require.Contains(t, src, label)
	}
}

// The family "budget spent" holds three reasons with three ways out. The
// month's sentence ("a new mandate, or the next month") is wrong for the
// other two: a window's room comes back as it moves on, and a cap per key
// is the action's, which no new mandate changes. Each is told by its code,
// before the family is read.
func TestTheWaitCardTellsALimitFromASpentBudget(t *testing.T) {
	src := page(t, "InboxPage.tsx")
	hint := src[strings.Index(src, "const waitHint ="):]
	hint = hint[:strings.Index(hint, "const payloadBlock")]
	limit := strings.Index(hint, `p.skipReason === "limit_reached"`)
	key := strings.Index(hint, `p.skipReason === "key_limit_reached"`)
	missing := strings.Index(hint, `p.skipReason === "key_missing"`)
	family := strings.Index(hint, `p.skipFamily === "budget_spent"`)
	require.GreaterOrEqual(t, limit, 0)
	require.Greater(t, key, limit)
	require.Greater(t, missing, key)
	require.Greater(t, family, missing, "the codes are read before their family")
	require.Contains(t, hint[limit:key], "Room comes back as the window moves on, not on the first of the month")
	require.NotContains(t, hint[limit:key], "A new mandate")
	require.Contains(t, hint[key:missing], "so a new mandate changes nothing")
	require.NotContains(t, hint[key:missing], "month")
	require.Contains(t, hint[missing:family], "no mandate allows a proposal without its key")
	require.Contains(t, hint[family:], "The mandate's budget is spent this month.", "the month's own sentence stays for the month's budget")
}

// A waiting proposal of an action with a cap says the cap, how many were
// carried out for its key within the window and when the window next has
// room, with the reason or without one. A person is not held to the cap:
// nothing about it reaches the form that decides.
func TestTheWaitCardSaysWhatWasCarriedOutForTheKey(t *testing.T) {
	src := page(t, "InboxPage.tsx")
	use := src[strings.Index(src, "function KeyUse("):]
	use = use[:strings.Index(use, "\n}\n")]
	require.Contains(t, use, "if (!use?.cap) return null;")
	require.Contains(t, use, `<span className="font-medium">{perKeyText(use.field, use.cap)}:</span> the action&rsquo;s cap per key.`)
	require.Contains(t, use, "{carriedOutText(use.carriedOut)} for <code className=\"font-mono text-[12px] [overflow-wrap:anywhere]\">{use.keyJson}</code> in the last {span}")
	require.Contains(t, use, "{use.roomAt ? `; the window next has room on ${formatDateTime(use.roomAt)} (${formatRelative(use.roomAt)}).` : \"; the window has room now.\"}")
	require.Contains(t, use, "<p>This proposal names no {use.field}, so nothing is counted for it.</p>", "a proposal without a key has nothing to count or to link to")
	require.Contains(t, use, "{dry ? null : <p>A person is not held to the cap: you can approve it as any other.</p>}")
	require.NotContains(t, use, "JSON.parse", "the key is shown as the server writes it")

	card := src[strings.Index(src, "const waitCard ="):strings.Index(src, "const decideForm =")]
	require.Contains(t, card, "{p.perKey?.cap ? (\n            <div className=\"mt-2 border-t border-warning/30 pt-2\">\n              <KeyUse proposal={p} now={now} dry={dry} />", "with the reason it waits for")
	require.Contains(t, card, ") : pending && p.perKey?.cap ? (", "and when no reason is given")

	rest := src[strings.Index(src, "const decideForm ="):]
	require.NotContains(t, rest, "perKey?.cap", "the cap never holds an approval back")
	require.Equal(t, 2, strings.Count(src, "<KeyUse "))
}

// An execution's basis lists what was counted: the month's budget, each "at
// most" of the mandate with its window, and the action's cap per key with
// the key's field.
func TestTheBasisShowsEveryCount(t *testing.T) {
	src := page(t, "InboxPage.tsx")
	require.Contains(t, src, "{Number(b.spent ?? 0)} of {executions(b.limit)} {b.kind === \"window\" ? `in ${windowLabel(b.windowSeconds)}` : \"this month\"} were used before this one")
	require.Contains(t, src, "<React.Fragment key={`${b.kind}-${i}`}>", "two windows are two entries")
	require.Contains(t, src, "Under the action&rsquo;s cap, {Number(p.executionBasis.perKey.spent)} of {Number(p.executionBasis.perKey.limit)} per{\" \"}\n              {p.executionBasis.perKey.field} in {windowLabel(p.executionBasis.perKey.windowSeconds)} had been carried out for its key before this one.")
}
