// Tests a mandate carries (docs/design-try-second-round.md, 6): payloads it
// must allow and payloads that must wait for a person, as a person writes
// them in a form. The server judges them; this reads the form and words
// the answer. It imports nothing at run time, so web/examples_test.go runs
// it as it stands.

/** How many examples a mandate carries at most (mandates.MaxExamples). */
export const maxExamples = 20;

/**
 * The reasons an example may say it waits for, as an execution writes
 * them: the server's, in its order (mandates.ExampleReasons).
 */
export const exampleReasons = [
  "action_not_executable",
  "flagged",
  "risk_above_mandate",
  "facts_missing",
  "facts_mismatch",
  "condition_reads_claims",
  "condition_not_met",
];

/** An example as the form holds it; key tells the rows apart while they are edited. */
export type ExampleRow = {
  key: number;
  name: string;
  action: string;
  payload: string;
  facts: string;
  expect: "allow" | "wait";
  because: string;
};

/** An example as the API carries it (mandate.v1.MandateExample). */
export type ExampleLike = { name: string; action: string; payloadJson: string; factsJson: string; expect: string; because: string };

/** An example as the API judged it (mandate.v1.ExampleResult). */
export type ExampleResultLike = { holds: boolean; judged: boolean; reason: string; unmet: string[]; text: string };

let lastKey = 0;

/** A row for a new example, or one read from a mandate. */
export function exampleRow(from: Partial<Omit<ExampleRow, "key">> = {}): ExampleRow {
  lastKey += 1;
  return { key: lastKey, name: "", action: "", payload: "", facts: "", expect: "allow", because: "", ...from };
}

/** The rows of the examples a mandate carries, each JSON laid out by layout. */
export function exampleRows(examples: readonly ExampleLike[], layout: (json: string) => string = (json) => json): ExampleRow[] {
  return examples.map((e) =>
    exampleRow({
      name: e.name,
      action: e.action,
      payload: layout(e.payloadJson),
      facts: e.factsJson ? layout(e.factsJson) : "",
      expect: e.expect === "wait" ? "wait" : "allow",
      because: e.expect === "wait" ? e.because : "",
    }),
  );
}

/** Whether a mandate pattern covers an action key: the server's rule. */
export function covers(pattern: string, key: string): boolean {
  if (pattern === "*" || pattern === key) return true;
  return pattern.endsWith(".*") && key.startsWith(pattern.slice(0, -1));
}

/**
 * Whether an example names its action: when the mandate covers more than
 * one action, or covers by a pattern. With one action named by its key,
 * the server fills it in.
 */
export function namesItsAction(patterns: readonly string[]): boolean {
  return !(patterns.length === 1 && !patterns[0].includes("*"));
}

/** Whether a text is a JSON object. JSON.parse only checks it: the text is sent as written, so a number keeps every digit. */
export function isJsonObject(text: string): boolean {
  try {
    const value: unknown = JSON.parse(text);
    return typeof value === "object" && value !== null && !Array.isArray(value);
  } catch {
    return false;
  }
}

/** What keeps a row from being judged, in words; "" when it is complete. */
export function exampleProblem(row: ExampleRow, rows: readonly ExampleRow[], namesAction: boolean): string {
  const name = row.name.trim();
  if (!name) return "Give it a name that says what it shows.";
  if ([...name].length > 100) return "A name is up to 100 characters.";
  if (rows.find((r) => r.name.trim() === name)?.key !== row.key) return "An example above has that name. Each name says what its example shows, once.";
  if (namesAction && !row.action.trim()) return "Choose its action: the mandate covers more than one.";
  if (!row.payload.trim()) return "Write its payload, a JSON object.";
  if (!isJsonObject(row.payload)) return "The payload is not a JSON object.";
  if (row.facts.trim() && !isJsonObject(row.facts)) return "The facts are not a JSON object.";
  return "";
}

/**
 * Whether a row shows its action: where the mandate leaves it to be named,
 * or where the row names one the mandate no longer covers, as after a
 * change of the actions, so that it is seen and not moved to another.
 */
export function showsItsAction(row: ExampleRow, patterns: readonly string[]): boolean {
  const action = row.action.trim();
  return namesItsAction(patterns) || (action !== "" && !patterns.some((p) => covers(p, action)));
}

/**
 * A complete row as it is sent: its action whenever it has one, which the
 * server holds to the mandate, so an example is never moved to another
 * action; without one, the server fills in the mandate's one action. A
 * reason only for a wait.
 */
export function exampleOf(row: ExampleRow): ExampleLike {
  return {
    name: row.name.trim(),
    action: row.action.trim(),
    payloadJson: row.payload.trim(),
    factsJson: row.facts.trim(),
    expect: row.expect,
    because: row.expect === "wait" ? row.because : "",
  };
}

/**
 * The server's sentence for a judged example, without the comparisons that
 * stood in the way, which are shown as a list beside it.
 */
export function resultSentence(result: ExampleResultLike): string {
  const unmet = result.unmet.length ? ` (${result.unmet.join("; ")})` : "";
  const text = unmet && result.text.endsWith(unmet) ? result.text.slice(0, -unmet.length) : result.text;
  return text ? text[0].toUpperCase() + text.slice(1) + "." : "";
}

/** A grant, or a change of examples, refused because an example does not hold: nothing grants past it. */
export function isExampleRefusal(text: string): boolean {
  return text.startsWith("an example of the mandate does not hold");
}

/** A refusal of the examples as given: their shape, or a payload an agent could not propose. */
export function isExampleError(text: string): boolean {
  return /^(the example |example \d+:|a mandate carries at most |a mandate's examples )/.test(text);
}
