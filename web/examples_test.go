package web

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
)

// Tests a mandate carries (docs/design-try-second-round.md, 6), as the web
// app writes them, judges them while they are typed, and shows them.

// runExamples runs a script against web/src/lib/examples.ts in Node (see
// runJSONModule). The module imports nothing at run time, so Node runs it
// as it stands.
func runExamples(t *testing.T, names, script string) map[string]any {
	t.Helper()
	module, err := filepath.Abs("src/lib/examples.ts")
	require.NoError(t, err)
	return runJSONModule(t, "import { "+names+" } from "+strconv.Quote("file://"+filepath.ToSlash(module))+";\n"+script)
}

// The reasons a wait may name, and how many examples a mandate carries,
// are the server's.
func TestTheExampleReasonsAreTheServers(t *testing.T) {
	lib := source(t, "src/lib/examples.ts")
	start := strings.Index(lib, "export const exampleReasons = [")
	require.GreaterOrEqual(t, start, 0)
	end := strings.Index(lib[start:], "];")
	var codes []string
	for _, m := range regexp.MustCompile(`"([a-z_]+)"`).FindAllStringSubmatch(lib[start:start+end], -1) {
		codes = append(codes, m[1])
	}
	require.Equal(t, mandates.ExampleReasons, codes)
	require.Contains(t, lib, "export const maxExamples = "+strconv.Itoa(mandates.MaxExamples)+";")
}

// An example is judged only once it is complete, and is sent as written:
// its JSON as typed, so a number keeps every digit, its action whenever it
// has one, and a reason only for a wait.
func TestAnExampleIsReadFromTheForm(t *testing.T) {
	result := runExamples(t, "exampleRow, exampleProblem, exampleOf, namesItsAction, showsItsAction, isJsonObject", `
const ok = { name: "the limit itself", action: "", payload: '{"amount": 50}', facts: "", expect: "allow", because: "" };
const rows = [
  exampleRow(ok),
  exampleRow({ ...ok, name: " " }),
  exampleRow({ ...ok, name: "the limit itself" }),
  exampleRow({ ...ok, name: "no payload", payload: "" }),
  exampleRow({ ...ok, name: "a list", payload: "[1]" }),
  exampleRow({ ...ok, name: "not json", payload: "{amount: 50}" }),
  exampleRow({ ...ok, name: "bad facts", facts: "50" }),
  exampleRow({ ...ok, name: "x".repeat(101) }),
];
const big = exampleRow({ ...ok, name: " big ", payload: ' {"amount": 9007199254740993} ', expect: "allow", because: "flagged" });
const wait = exampleRow({ ...ok, name: "a cent over", action: "refunds.issue", expect: "wait", because: "condition_not_met" });
console.log(JSON.stringify({
  problems: rows.map((r) => exampleProblem(r, rows, false)),
  actionMissing: exampleProblem(rows[0], rows, true),
  named: [namesItsAction(["refunds.issue"]), namesItsAction(["refunds.*"]), namesItsAction(["*"]), namesItsAction(["a.b", "c.d"])],
  big: exampleOf(big),
  bigNamed: exampleOf({ ...big, action: " refunds.issue " }),
  wait: exampleOf(wait),
  shown: [showsItsAction(ok, ["refunds.issue"]), showsItsAction(wait, ["refunds.issue"]), showsItsAction(wait, ["refunds.void"]), showsItsAction(ok, ["refunds.*"])],
  objects: ["{}", '{"a": 1}', "[]", "null", "1", "", "{"].map(isJsonObject),
  keys: rows[0].key !== rows[1].key,
}));
`)
	require.Equal(t, []any{
		"",
		"Give it a name that says what it shows.",
		"An example above has that name. Each name says what its example shows, once.",
		"Write its payload, a JSON object.",
		"The payload is not a JSON object.",
		"The payload is not a JSON object.",
		"The facts are not a JSON object.",
		"A name is up to 100 characters.",
	}, result["problems"])
	require.Equal(t, "Choose its action: the mandate covers more than one.", result["actionMissing"])
	require.Equal(t, []any{false, true, true, true}, result["named"], "one action by its key is filled in by the server")
	require.Equal(t, map[string]any{"name": "big", "action": "", "payloadJson": `{"amount": 9007199254740993}`, "factsJson": "", "expect": "allow", "because": ""}, result["big"],
		"the payload as typed, never through a float64; no reason for an allow")
	require.Equal(t, "refunds.issue", result["bigNamed"].(map[string]any)["action"], "an action the row has is sent, never dropped for the mandate's one")
	require.Equal(t, []any{false, false, true, true}, result["shown"], "a row shows an action the mandate no longer covers, so it is never moved to another")
	require.Equal(t, "condition_not_met", result["wait"].(map[string]any)["because"])
	require.Equal(t, []any{true, true, false, false, false, false, false}, result["objects"])
	require.Equal(t, true, result["keys"], "each row has a key of its own")
}

// A judged example reads as the server's sentence, with the comparisons
// that stood in the way listed beside it rather than twice. A refusal of
// an example is told from the grant's other refusals.
func TestAJudgedExampleReadsAsTheServersSentence(t *testing.T) {
	result := runExamples(t, "resultSentence, isExampleRefusal, isExampleError, exampleRows", `
const unmet = ["facts.amount_paid <= 50 (found 50.01)", "payload.reason == \"damaged\" (found \"late\")"];
console.log(JSON.stringify({
  waits: resultSentence({ holds: true, judged: true, reason: "condition_not_met", unmet, text: 'the example "a cent over" expects to wait for condition_not_met, and would wait for condition_not_met (' + unmet.join("; ") + ")" }),
  allowed: resultSentence({ holds: true, judged: true, reason: "", unmet: [], text: 'the example "the limit itself" expects to be allowed, and would be allowed' }),
  refusals: [
    "an example of the mandate does not hold: the example \"x\" expects to be allowed, and would wait for risk_above_mandate. Change the condition or the example; an example is not granted anyway",
    "this mandate would not do what it seems to: x. Grant it anyway if that is what you mean",
  ].map(isExampleRefusal),
  errors: [
    'the example "x": the payload does not match the schema',
    "example 2: the payload is not JSON",
    "a mandate carries at most 20 examples",
    "a mandate's examples are at most 64 KiB as JSON, and these are 70",
    "the condition is not valid",
  ].map(isExampleError),
  rows: exampleRows([{ name: "n", action: "a.b", payloadJson: '{"a":1}', factsJson: "", expect: "allow", because: "" }, { name: "w", action: "a.b", payloadJson: "{}", factsJson: '{"f":2}', expect: "wait", because: "flagged" }], (j) => "<" + j + ">")
    .map(({ key, ...r }) => r),
}));
`)
	require.Equal(t, `The example "a cent over" expects to wait for condition_not_met, and would wait for condition_not_met.`, result["waits"])
	require.Equal(t, `The example "the limit itself" expects to be allowed, and would be allowed.`, result["allowed"])
	require.Equal(t, []any{true, false}, result["refusals"])
	require.Equal(t, []any{true, true, true, true, false}, result["errors"])
	require.Equal(t, []any{
		map[string]any{"name": "n", "action": "a.b", "payload": `<{"a":1}>`, "facts": "", "expect": "allow", "because": ""},
		map[string]any{"name": "w", "action": "a.b", "payload": "<{}>", "facts": `<{"f":2}>`, "expect": "wait", "because": "flagged"},
	}, result["rows"], "a mandate's examples read into the form as they are kept")
}

// The grant form writes examples, judges them through checkExamples after
// a pause in typing, as the condition is checked, and sends them with the
// grant. A grant an example refused is shown beside them with no "Grant it
// anyway": the owner wrote the example to say what they meant. The other
// refusals keep their way on.
func TestTheGrantFormCarriesExamples(t *testing.T) {
	src := page(t, "MandatesPage.tsx")
	start := strings.Index(src, "function GrantDialog(")
	require.GreaterOrEqual(t, start, 0)
	end := strings.Index(src[start:], "\nfunction ")
	require.Positive(t, end)
	dialog := src[start : start+end]

	require.Contains(t, dialog, "<ExamplesEditor\n                rows={examples}")
	require.Contains(t, dialog, "terms={{ agentId, patterns, maxRisk, condition }}", "judged under the draft's terms")
	require.Contains(t, dialog, "examples: examples.map((r) => exampleOf(r)),", "sent with the grant")
	require.Contains(t, dialog, "&& stalePicked.length === 0 && examplesComplete;", "an example that is not complete holds the grant back")
	require.Contains(t, dialog, `"Finish or remove the example that is not complete."`)

	require.Contains(t, dialog, "const exampleRefusal = latest === grant && grant.isError && (isExampleRefusal(refusal) || isExampleError(refusal)) ? refusal : \"\";")
	refusalAt := strings.Index(dialog, "{exampleRefusal && !tryOnly ? (")
	require.Positive(t, refusalAt)
	card := dialog[refusalAt:]
	card = card[:strings.Index(card, ") : null}")]
	require.NotContains(t, card, "anyway: true", "nothing grants past an example")
	require.NotContains(t, card, "Grant it anyway")
	require.Contains(t, card, "A grant does not go past an example")
	require.Equal(t, 1, strings.Count(dialog, "\n                  Grant it anyway\n"), "the way on stays for the grant's other refusals, and only there")
	require.Less(t, strings.Index(dialog, "{grantProblem && !tryOnly ? ("), strings.Index(dialog, "\n                  Grant it anyway\n"))
	require.Contains(t, dialog, `const isGrantProblem = (text: string) => text.startsWith("this mandate would not do what it seems to");`)
	require.Contains(t, dialog, "&& !isExampleRefusal(text) && !isExampleError(text)) toast.error(\"Could not grant\"", "shown beside the examples, not in a toast")
	require.Contains(t, dialog, "!!condition.trim() && /\\bcondition\\b/i.test(text) && !isGrantProblem(text) && !isExampleRefusal(text) && !isExampleError(text);",
		"an example's refusal names the condition, and is still the examples'")

	// A change carries over the examples of the mandate it replaces.
	require.Contains(t, dialog, "queryFn: () => api.mandates.getMandate({ id: replacesId }),")
	require.Contains(t, dialog, "setExamples(exampleRows(replaced.data.mandate?.examples ?? [], prettyJson));")

	editor := source(t, "src/components/examples.tsx")
	require.Contains(t, editor, "const timer = window.setTimeout(() => setSettled(typed), 400);", "judged after a pause in typing")
	require.Contains(t, editor, "queryFn: () => api.mandates.checkExamples(JSON.parse(settled)),")
	require.Contains(t, editor, "const sent = rows.filter((_, i) => !problems[i]).map((r) => exampleOf(r));", "only complete examples are judged")
	require.Contains(t, editor, "disabled={rows.length >= maxExamples}", "up to 20")
	require.Contains(t, editor, "{row.expect === \"wait\" ? (\n                      <Field label=\"Waits because\"", "a reason only for a wait")
	require.Contains(t, editor, "{showAction ? (\n                    <Field label=\"Action\"", "the action where it must be named, or where the mandate no longer covers it")
	require.Contains(t, editor, "<ExampleVerdict result={result} />")
	require.Contains(t, editor, "{result.unmet.map((u) => (", "the comparisons that stood in the way")
}

// A mandate shows its examples with how they are judged now, and is marked
// when one no longer holds. An owner edits them in place, which keeps the
// mandate and its budget.
func TestAMandateCarriesItsExamples(t *testing.T) {
	src := page(t, "MandatesPage.tsx")
	start := strings.Index(src, "function MandateRow(")
	require.GreaterOrEqual(t, start, 0)
	end := strings.Index(src[start:], "\nexport function ")
	require.Positive(t, end)
	row := src[start : start+end]

	require.Contains(t, row, "const notHolding = ended ? [] : mandate.exampleResults.filter((r) => !r.holds);")
	require.Contains(t, row, `{notHolding.length > 0 ? <Badge tone="warning">an example no longer holds</Badge> : null}`, "marked in the list")
	require.Contains(t, row, `"an example that no longer holds"`)
	require.Contains(t, row, "<ExampleList examples={mandate.examples} results={ended ? [] : mandate.exampleResults} />")

	require.Contains(t, row, "api.mandates.setMandateExamples({ id: mandate.id, examples: exampleDraft.map((r) => exampleOf(r)) })")
	require.Contains(t, row, "Changing the examples keeps this mandate: what it allows does not change, and its budget and its &ldquo;at most&rdquo; keep counting.")
	require.Contains(t, row, "{canRevoke && !ended && !editingExamples ? (", "an owner, on a mandate in force")
	require.Contains(t, row, "const examplesTrigger = useFocusBack(editingExamples);", "focus goes back to the button that opened the editor")
	require.Contains(t, row, "ref={examplesTrigger()}")
	require.Contains(t, row, "terms={{ agentId: mandate.agentId, patterns: mandate.actions, maxRisk: mandate.maxRisk, condition: mandate.condition }}")
	require.Contains(t, row, "focusFirst")
}

// The overview names each mandate with an example that no longer holds,
// with a link to it; the actions page points to the mandates when a
// definition left one.
func TestExamplesThatNoLongerHoldAreSaid(t *testing.T) {
	overview := page(t, "OverviewPage.tsx")
	require.Contains(t, overview, "const notHolding = o.examplesNotHolding;")
	require.Contains(t, overview, "&& notHolding.length === 0) return null;", "a needs-attention section of its own when nothing else needs it")
	require.Contains(t, overview, "to={`/mandates#mandate-${n.mandateId}`}")
	require.Contains(t, overview, "{n.examples.map((e) => (")

	actions := page(t, "ActionsPage.tsx")
	require.Contains(t, actions, "{/ has an example that no longer holds: /.test(note) ? (")
	require.Contains(t, actions, `queryClient.invalidateQueries({ queryKey: ["mandates"] });`, "a definition can change how a mandate's examples are judged")
}
