import { Code, ConnectError } from "@connectrpc/connect";
import { useQuery } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import * as React from "react";
import { Button } from "@/components/ui/button";
import { Badge, Field, Input, Textarea } from "@/components/ui/primitives";
import { Select } from "@/components/ui/select";
import type { ExampleResult, MandateExample } from "@/gen/mandate/v1/mandates_pb";
import { api } from "@/lib/api";
import { errorText } from "@/lib/errors";
import {
  covers,
  exampleOf,
  exampleProblem,
  exampleReasons,
  exampleRow,
  type ExampleRow,
  isExampleError,
  maxExamples,
  namesItsAction,
  showsItsAction,
  resultSentence,
} from "@/lib/examples";
import { compactJson } from "@/lib/json";

// Tests a mandate carries (docs/design-try-second-round.md, 6): the
// editor the grant form and a mandate's row share, and how a judged
// example reads.

/** The terms examples are judged under: the draft's, or a mandate's. */
export type ExampleTerms = { agentId: string; patterns: string[]; maxRisk: string; condition: string };

const expectOptions = [
  { value: "allow", label: "Allowed by the mandate" },
  { value: "wait", label: "Waits for a person" },
];

// Radix gives no option the empty value: "any" stands for no reason named.
const anyReason = "any";
const becauseOptions = [{ value: anyReason, label: "For any reason" }].concat(exampleReasons.map((r) => ({ value: r, label: r })));

/** How an example was judged: whether it holds, the server's sentence, why it would wait, and the comparisons that stood in the way. */
export function ExampleVerdict({ result }: { result: ExampleResult }) {
  return (
    <div className="flex flex-col gap-1 text-[12.5px]">
      <p className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
        {!result.judged ? <Badge tone="neutral">not judged</Badge> : result.holds ? <Badge tone="success">holds</Badge> : <Badge tone="danger">does not hold</Badge>}
        <span className={result.judged && !result.holds ? "text-danger-ink" : undefined}>{resultSentence(result)}</span>
      </p>
      {result.reason && result.reasonText ? <p className="text-muted">{result.reasonText}</p> : null}
      {result.unmet.length > 0 ? (
        <div>
          <p className="text-muted">What stood in the way of the condition:</p>
          <ul className="mt-0.5 flex flex-col gap-0.5">
            {result.unmet.map((u) => (
              <li key={u}>
                <code className="font-mono text-[12px] [overflow-wrap:anywhere]">{u}</code>
              </li>
            ))}
          </ul>
        </div>
      ) : null}
    </div>
  );
}

/** The examples a mandate carries, each with how it is judged now while the mandate is in force. */
export function ExampleList({ examples, results }: { examples: MandateExample[]; results: ExampleResult[] }) {
  return (
    <ul className="flex flex-col divide-y divide-border rounded-[var(--radius-control)] border border-border">
      {examples.map((e, i) => {
        const result = results[i];
        return (
          <li key={e.name} className="flex flex-col gap-1.5 px-3 py-2.5 text-[12.5px]">
            <p className="flex flex-wrap items-baseline gap-x-3 gap-y-0.5">
              <span className="font-medium">{e.name}</span>
              <span className="font-mono text-[12px] text-muted">{e.action}</span>
              <span className="text-muted">
                {e.expect === "allow" ? "must be allowed" : e.because ? `must wait for ${e.because}` : "must wait for a person"}
              </span>
            </p>
            <p className="font-mono text-[12px] [overflow-wrap:anywhere]">
              <span className="text-muted">payload </span>
              {compactJson(e.payloadJson)}
            </p>
            {e.factsJson ? (
              <p className="font-mono text-[12px] [overflow-wrap:anywhere]">
                <span className="text-muted">facts </span>
                {compactJson(e.factsJson)}
              </p>
            ) : null}
            {result ? <ExampleVerdict result={result} /> : null}
          </li>
        );
      })}
    </ul>
  );
}

/**
 * The examples as they are written, each judged through checkExamples
 * after a pause in typing, as the condition is checked: the complete ones
 * under the terms given, as an execution would judge a proposal of their
 * payload under that mandate alone. Nothing is written.
 */
export function ExamplesEditor({
  rows,
  onChange,
  terms,
  idPrefix,
  focusFirst = false,
}: {
  rows: ExampleRow[];
  onChange: (rows: ExampleRow[]) => void;
  terms: ExampleTerms;
  /** Tells the fields of one editor from another's on the same page. */
  idPrefix: string;
  /** The first field takes focus when the editor opens. */
  focusFirst?: boolean;
}) {
  const actions = useQuery({ queryKey: ["actions"], queryFn: () => api.actions.listActions({}) });
  const defined = actions.data?.actions ?? [];
  const namesAction = namesItsAction(terms.patterns);
  const problems = rows.map((r) => exampleProblem(r, rows, namesAction));
  const sent = rows.filter((_, i) => !problems[i]).map((r) => exampleOf(r));
  // The request as it would be sent now, settled after a pause in typing.
  const typed = JSON.stringify({
    agentId: terms.agentId === "*" ? "" : terms.agentId,
    actions: terms.patterns,
    maxRisk: terms.maxRisk,
    condition: terms.condition.trim(),
    examples: sent,
  });
  const [settled, setSettled] = React.useState(typed);
  React.useEffect(() => {
    const timer = window.setTimeout(() => setSettled(typed), 400);
    return () => window.clearTimeout(timer);
  }, [typed]);
  const request = React.useMemo(() => JSON.parse(settled) as { actions: string[]; examples: unknown[] }, [settled]);
  const check = useQuery({
    queryKey: ["mandates", "examples", settled],
    queryFn: () => api.mandates.checkExamples(JSON.parse(settled)),
    enabled: request.examples.length > 0 && request.actions.length > 0,
    staleTime: Infinity,
    retry: false,
  });
  const current = settled === typed && !check.isFetching && !!check.data;
  // Names are unique among the complete rows: each result finds its row by name.
  const byName = new Map((current ? (check.data?.results ?? []) : []).map((r) => [r.name, r]));
  const failing = current ? (check.data?.results ?? []).filter((r) => !r.holds).length : 0;

  const covered = defined.filter((a) => terms.patterns.some((p) => covers(p, a.key)));
  const setRow = (key: number, change: Partial<ExampleRow>) => onChange(rows.map((r) => (r.key === key ? { ...r, ...change } : r)));
  // A row that is added takes the focus in its name; one that is removed
  // gives it to the button that adds one, which is always there.
  const addButton = React.useRef<HTMLButtonElement>(null);
  // A new object each time, so the same move asked twice is made twice.
  const [focusOn, setFocusOn] = React.useState<{ key: number } | null>(focusFirst && rows.length ? { key: rows[0].key } : null);
  React.useEffect(() => {
    if (!focusOn) return;
    if (focusOn.key < 0) addButton.current?.focus();
    else document.getElementById(`${idPrefix}-name-${focusOn.key}`)?.focus();
  }, [focusOn, idPrefix]);
  React.useEffect(() => {
    if (focusFirst && rows.length === 0) addButton.current?.focus();
    // Only when the editor opens.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  let summary: React.ReactNode = null;
  if (sent.length === 0 || terms.patterns.length === 0) summary = null;
  else if (settled !== typed || check.isFetching) summary = <span className="text-muted">Judging them…</span>;
  else if (check.isError) {
    const text = errorText(check.error);
    // An example the server cannot take as it is, said as it is; terms it
    // refuses are said where they are written.
    summary =
      ConnectError.from(check.error).code === Code.InvalidArgument ? (
        isExampleError(text) ? (
          <span className="text-danger-ink">{text}</span>
        ) : (
          <span className="text-muted">The examples are judged once the terms are accepted: {text}</span>
        )
      ) : (
        <span className="text-muted">Could not judge them now; they are judged again when they are saved.</span>
      );
  } else if (current)
    summary =
      failing === 0 ? (
        <span className="text-success">{sent.length === 1 ? "The example holds." : `All ${sent.length} examples hold.`}</span>
      ) : (
        <span className="text-danger-ink">
          {failing} of {sent.length} {sent.length === 1 ? "does" : "do"} not hold: the mandate cannot be saved with {failing === 1 ? "it" : "them"} as{" "}
          {failing === 1 ? "it is" : "they are"}. Change the condition or the example.
        </span>
      );

  return (
    <div className="flex flex-col gap-3">
      {rows.length > 0 ? (
        <ol className="flex flex-col gap-3">
          {rows.map((row, i) => {
            const id = `${idPrefix}-${row.key}`;
            const showAction = showsItsAction(row, terms.patterns);
            const actionKey = showAction || row.action ? row.action : terms.patterns[0];
            const action = defined.find((a) => a.key === actionKey);
            // Facts for an action that declares them, or ones already written.
            const showFacts = !!action?.factsSchemaJson || !!row.facts.trim();
            const result = problems[i] ? undefined : byName.get(row.name.trim());
            const actionOptions = covered.map((a) => ({ value: a.key, label: a.key }));
            if (row.action && !actionOptions.some((o) => o.value === row.action)) actionOptions.push({ value: row.action, label: row.action });
            return (
              <li key={row.key}>
                <fieldset className="flex flex-col gap-3 rounded-[var(--radius-control)] border border-border p-3">
                  <legend className="px-1 text-[13px] font-medium">Example {i + 1}</legend>
                  <div className="grid gap-3 sm:grid-cols-[3fr_2fr_2fr]">
                    <Field label="Name" htmlFor={`${idPrefix}-name-${row.key}`}>
                      <Input
                        id={`${idPrefix}-name-${row.key}`}
                        value={row.name}
                        maxLength={100}
                        placeholder="a cent over"
                        onChange={(e) => setRow(row.key, { name: e.target.value })}
                      />
                    </Field>
                    <Field label="Expected" htmlFor={`${id}-expect`}>
                      <Select
                        id={`${id}-expect`}
                        value={row.expect}
                        onValueChange={(v) => setRow(row.key, { expect: v === "wait" ? "wait" : "allow" })}
                        options={expectOptions}
                      />
                    </Field>
                    {row.expect === "wait" ? (
                      <Field label="Waits because" htmlFor={`${id}-because`}>
                        <Select
                          id={`${id}-because`}
                          value={row.because || anyReason}
                          onValueChange={(v) => setRow(row.key, { because: v === anyReason ? "" : v })}
                          options={becauseOptions}
                        />
                      </Field>
                    ) : null}
                  </div>
                  {showAction ? (
                    <Field label="Action" htmlFor={`${id}-action`}>
                      <Select
                        id={`${id}-action`}
                        value={row.action}
                        onValueChange={(v) => setRow(row.key, { action: v })}
                        options={actionOptions}
                        placeholder={actionOptions.length ? "Choose an action" : "No action defined is covered"}
                        disabled={actionOptions.length === 0}
                      />
                    </Field>
                  ) : null}
                  <Field label="Payload" htmlFor={`${id}-payload`} hint="A JSON object, as an agent would propose it. Use made-up ids, never a real customer's.">
                    <Textarea
                      id={`${id}-payload`}
                      value={row.payload}
                      rows={3}
                      spellCheck={false}
                      className="min-h-16 font-mono text-[12.5px]"
                      placeholder='{"order_id": "O-1", "amount": 50}'
                      onChange={(e) => setRow(row.key, { payload: e.target.value })}
                    />
                  </Field>
                  {showFacts ? (
                    <Field label="Facts, optional" htmlFor={`${id}-facts`} hint="The facts it is judged against, as a checker would attest them now: a JSON object.">
                      <Textarea
                        id={`${id}-facts`}
                        value={row.facts}
                        rows={2}
                        spellCheck={false}
                        className="min-h-12 font-mono text-[12.5px]"
                        placeholder='{"amount_paid": 50}'
                        onChange={(e) => setRow(row.key, { facts: e.target.value })}
                      />
                    </Field>
                  ) : null}
                  <div className="flex flex-wrap items-start gap-x-3 gap-y-2">
                    {/* Said once for all of them below, to a screen reader. */}
                    <div className="min-w-0 flex-1">
                      {problems[i] ? (
                        <p className="text-[12.5px] text-muted">{problems[i]}</p>
                      ) : result ? (
                        <ExampleVerdict result={result} />
                      ) : null}
                    </div>
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      aria-label={`Remove example ${i + 1}`}
                      onClick={() => {
                        onChange(rows.filter((r) => r.key !== row.key));
                        setFocusOn({ key: -1 });
                      }}
                    >
                      Remove
                    </Button>
                  </div>
                </fieldset>
              </li>
            );
          })}
        </ol>
      ) : null}
      {summary ? (
        <p role="status" aria-live="polite" className="text-[12.5px]">
          {summary}
        </p>
      ) : null}
      <div>
        <Button
          type="button"
          variant="secondary"
          size="sm"
          ref={addButton}
          disabled={rows.length >= maxExamples}
          aria-describedby={`${idPrefix}-add-hint`}
          onClick={() => {
            const row = exampleRow();
            onChange([...rows, row]);
            setFocusOn({ key: row.key });
          }}
        >
          <Plus /> Add an example
        </Button>
        <p id={`${idPrefix}-add-hint`} className="mt-1 text-[12.5px] text-muted">
          {rows.length >= maxExamples
            ? `A mandate carries up to ${maxExamples}.`
            : `Optional, up to ${maxExamples}: a payload the mandate must allow, or one that must wait for a person. Each is judged as an execution would judge it under this mandate alone, and one that does not hold stops the mandate from being saved.`}
        </p>
      </div>
    </div>
  );
}
