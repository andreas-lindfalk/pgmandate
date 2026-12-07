import { timestampDate, timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { FlaskConical, Plus, ScrollText } from "lucide-react";
import * as React from "react";
import { Link, useLocation, useSearchParams } from "react-router";
import { toast } from "sonner";
import { PageHeader } from "@/components/layout/AppShell";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogTrigger } from "@/components/ui/dialog";
import { Badge, Card, EmptyState, ErrorState, Field, Input, Skeleton, StaleNote, Textarea } from "@/components/ui/primitives";
import { Select } from "@/components/ui/select";
import type { Mandate, TriedProposal, TryCounts, TryMandateResponse, TryReason } from "@/gen/mandate/v1/mandates_pb";
import { api } from "@/lib/api";
import { errorText } from "@/lib/errors";
import { cn, singleClick, useFocusBack } from "@/lib/utils";
import { countOf, durationLabel, executions, formatDate, reasonLabel, riskLabel, riskTone, shortId } from "@/lib/format";
import { agentLabels } from "@/lib/names";
import { RiskBadge } from "@/components/ui/badges";
import { useSession } from "@/lib/session";
import { conditionFields, exampleFor } from "@/lib/conditions";
import { ExampleList, ExamplesEditor } from "@/components/examples";
import { covers, exampleOf, exampleProblem, type ExampleRow, exampleRow, exampleRows, isExampleError, isExampleRefusal, namesItsAction } from "@/lib/examples";
import { prettyJson } from "@/lib/json";
import {
  type AtMostRow,
  atMostClause,
  atMostFromParam,
  atMostOf,
  atMostParam,
  atMostUseText,
  maxAtMost,
  wholeCount,
  windowSecondsOf,
  windowUnits,
} from "@/lib/limits";

/**
 * The grant form, or for a reviewer the same terms without the grant: both
 * try the draft against the proposals already made before anything is
 * granted.
 */
/** What a grant starts from when a link asks for one: from a proposal that waits because no mandate allows it. */
// The value most of the list shares; 0 for an empty list.
function mostCommon(values: bigint[] | number[]): number {
  const counts = new Map<number, number>();
  for (const v of values) counts.set(Number(v), (counts.get(Number(v)) ?? 0) + 1);
  let best = 0;
  let most = 0;
  for (const [v, n] of counts) if (n > most) [best, most] = [v, n];
  return best;
}

// The condition checked as it is written, as a grant of the same actions
// would check it: a pause in typing asks the server, which says what it
// would refuse, so a mistake is found before Grant or Try.
function ConditionCheck({ condition, patterns }: { condition: string; patterns: string[] }) {
  const typed = condition.trim();
  const [settled, setSettled] = React.useState(typed);
  React.useEffect(() => {
    const timer = window.setTimeout(() => setSettled(typed), 400);
    return () => window.clearTimeout(timer);
  }, [typed]);
  const check = useQuery({
    queryKey: ["mandates", "condition", patterns, settled],
    queryFn: () => api.mandates.checkCondition({ actions: patterns, condition: settled }),
    enabled: !!settled && patterns.length > 0,
    staleTime: Infinity,
    retry: false,
  });
  let line: React.ReactNode = null;
  if (!typed) line = null;
  else if (patterns.length === 0) line = <span className="text-muted">Choose the actions first: the condition is checked against their payloads.</span>;
  else if (settled !== typed || check.isFetching) line = <span className="text-muted">Checking…</span>;
  else if (check.isError)
    // A mistake in the other terms, such as a pattern that is not one, is
    // said as it is; anything else is the check's own failure.
    line =
      ConnectError.from(check.error).code === Code.InvalidArgument ? (
        <span className="text-danger-ink">{errorText(check.error)}</span>
      ) : (
        <span className="text-muted">Could not check it now; Grant and Try check it again.</span>
      );
  else if (check.data?.problem) line = <span className="whitespace-pre-wrap font-mono text-[12px] text-danger-ink">{check.data.problem}</span>;
  else if (check.data) line = <span className="text-success">A grant would take this condition.</span>;
  return (
    <p role="status" aria-live="polite" className="-mt-2 min-h-5 text-[12.5px]">
      {line}
    </p>
  );
}

// The fields a condition may name, from the schemas of the actions it
// would cover, each to put in with a click, and an example to start from.
function ConditionFields({
  covered,
  patterns,
  onPick,
}: {
  covered: Parameters<typeof conditionFields>[0];
  patterns: string[];
  onPick: (text: string) => void;
}) {
  if (patterns.length === 0) return null;
  const { fields, unschemed } = conditionFields(covered);
  const all = covered.length;
  return (
    <div className="-mt-2 flex flex-col gap-1.5 text-[12.5px]">
      {fields.length > 0 ? (
        <>
          <p className="text-muted">Fields you can use. Click one to put it in.</p>
          <ul className="flex flex-wrap gap-1.5" aria-label="Fields you can use">
            {fields.map((f) => (
              <li key={f.path}>
                <button
                  type="button"
                  onClick={() => onPick(f.path)}
                  title={f.actions.length < all ? `Only in ${f.actions.join(", ")}` : undefined}
                  className="inline-flex min-h-10 items-center gap-1.5 rounded-[var(--radius-control)] border border-border bg-surface px-2 py-0.5 hover:bg-sunken focus-visible:outline-2 focus-visible:outline-accent sm:min-h-8"
                >
                  <span className="font-mono text-[12px]">{f.path}</span>
                  <span className="text-muted">
                    {f.values.length ? f.values.slice(0, 3).join(" | ") + (f.values.length > 3 ? " …" : "") : f.type}
                    {f.actions.length < all ? ` · ${f.actions.length === 1 ? f.actions[0] : `${f.actions.length} of ${all} actions`}` : ""}
                  </span>
                </button>
              </li>
            ))}
          </ul>
          <p className="text-muted">
            For example:{" "}
            {examplesOf(fields).map((e, i) => (
              <React.Fragment key={e}>
                {i > 0 ? ", " : null}
                <button type="button" onClick={() => onPick(e)} className="font-mono text-[12px] text-accent underline underline-offset-2 hover:no-underline">
                  {e}
                </button>
              </React.Fragment>
            ))}
          </p>
        </>
      ) : null}
      {unschemed.length > 0 ? (
        <p className="text-muted">
          {unschemed.join(", ")} {unschemed.length === 1 ? "has" : "have"} no payload schema: a condition may name any payload field there, and its name cannot be checked.
        </p>
      ) : null}
    </div>
  );
}

// Up to two examples: a number and a string or a flag, when there are.
function examplesOf(fields: ReturnType<typeof conditionFields>["fields"]): string[] {
  const payload = fields.filter((f) => f.path.startsWith("payload."));
  const pick = [
    payload.find((f) => f.type === "number"),
    payload.find((f) => f.values.length > 1) ?? payload.find((f) => f.type === "boolean"),
  ].filter((f) => !!f);
  return (pick.length ? pick : fields.slice(0, 1)).map(exampleFor);
}

type GrantStart = {
  agentId: string;
  actions: string[];
  risk: string;
  budget?: string;
  condition?: string;
  department?: string;
  // Its "at most" within rolling windows, as a link writes them: "20/3600".
  atMost?: string;
  // A change: the mandate the grant replaces, and its policy reference.
  policy?: string;
  replaces?: string;
};

function GrantDialog({
  onDone,
  tryOnly = false,
  start,
  onClosed,
  trigger = true,
}: {
  onDone: () => void;
  tryOnly?: boolean;
  start?: GrantStart;
  onClosed?: () => void;
  /** Without a button of its own: opened by its start alone. */
  trigger?: boolean;
}) {
  const [open, setOpen] = React.useState(false);
  const agents = useQuery({ queryKey: ["agents"], queryFn: () => api.agents.listAgents({}) });
  const actions = useQuery({ queryKey: ["actions"], queryFn: () => api.actions.listActions({}) });
  const [agentId, setAgentId] = React.useState("");
  const [picked, setPicked] = React.useState<string[]>([]);
  const [pattern, setPattern] = React.useState("");
  const [maxRisk, setMaxRisk] = React.useState("low");
  const [budget, setBudget] = React.useState("100");
  const [policy, setPolicy] = React.useState("");
  const [days, setDays] = React.useState("90");
  const [department, setDepartment] = React.useState("");
  const [condition, setCondition] = React.useState("");
  // "At most" within a rolling window, beside the month's budget: none
  // until asked for, up to three (docs/design-limits-per-key.md, 4).
  const [atMost, setAtMost] = React.useState<AtMostRow[]>([]);
  // The grant is taken in three steps, so each shows only what it asks.
  const [step, setStep] = React.useState(1);
  // A condition is asked for on purpose; one already written stays shown.
  const [conditionOpen, setConditionOpen] = React.useState(false);
  // A change whose mandate ended meanwhile goes on as a new grant.
  const [replaceDropped, setReplaceDropped] = React.useState(false);
  const [since, setSince] = React.useState("");
  const [until, setUntil] = React.useState("");
  // Judge an earlier attempt at a case too; by default only the latest
  // attempt at each case is (docs/design-try-second-round.md, 2).
  const [everyAttempt, setEveryAttempt] = React.useState(false);
  // The last try, with the terms it was for: shown only while they still are.
  const [tried, setTried] = React.useState<{ terms: string; result: TryMandateResponse } | null>(null);
  // Counts the dialog's openings and closings, so an answer that arrives
  // after the dialog was closed, or opened again, is never shown.
  const opening = React.useRef(0);
  // The terms the person said they are accountable for; ticked only while
  // the terms are still those.
  const [accountableFor, setAccountableFor] = React.useState<string | null>(null);
  // Where the caret was in the condition, for a field put in with a click.
  const caret = React.useRef<number | null>(null);
  // Payloads the mandate must allow and payloads that must wait, judged as
  // they are written and with the grant (docs/design-try-second-round.md, 6).
  const [examples, setExamples] = React.useState<ExampleRow[]>([]);
  // A change carries over the examples of the mandate it replaces, read
  // once per opening: the mandate it replaces is named by the link.
  const [examplesFrom, setExamplesFrom] = React.useState("");

  // A link that asks for a grant opens the dialog with its terms filled in,
  // to try against the record before granting: once per link, set while
  // rendering. Every other field starts as it does on any opening.
  const startKey = start ? JSON.stringify(start) : "";
  const [startedFor, setStartedFor] = React.useState("");
  if (start && startKey !== startedFor) {
    setStartedFor(startKey);
    // A fresh draft, as any opening starts: nothing of an earlier one stays.
    fresh(start);
    setOpen(true);
  }
  // The link is gone once the dialog closes: the same link opens it again.
  if (!start && startedFor) setStartedFor("");

  // The terms a grant starts from: a link's, such as a replacement that
  // keeps the condition and the department of the mandate it replaces, or
  // none. Everything else starts as on any opening.
  function fill(from?: GrantStart) {
    setAgentId(from?.agentId ?? "");
    setPicked(from?.actions.filter((a) => !a.includes("*")) ?? []);
    setPattern(from?.actions.filter((a) => a.includes("*")).join(", ") ?? "");
    setMaxRisk(from?.risk === "medium" ? "medium" : "low");
    setBudget(from?.budget ?? "100");
    setCondition(from?.condition ?? "");
    setDepartment(from?.department ?? "");
    // A change keeps the "at most" of the mandate it replaces: without
    // them the replacement would allow more than it did.
    setAtMost(atMostFromParam(from?.atMost ?? ""));
    // Its examples follow once the mandate is read.
    setExamples([]);
    setExamplesFrom("");
  }

  // Every field as an opening starts it, from a link's terms or none. A try
  // answer that lands later is shown only while its terms are the draft's.
  function fresh(from?: GrantStart) {
    fill(from);
    // A link's terms name the agent and the actions: it opens on trying
    // and granting, with the steps before it a click back.
    // A change opens on the limits, which are what a change most often
    // is about.
    setStep(from?.replaces ? 2 : from?.agentId && from.actions.length ? 3 : 1);
    setConditionOpen(false);
    setReplaceDropped(false);
    setPolicy(from?.policy ?? "");
    setDays("90");
    setSince("");
    setUntil("");
    setEveryAttempt(false);
    setTried(null);
    setAccountableFor(null);
  }

  // Every opening starts empty: a grant cancelled half way never comes
  // back with its actions still ticked.
  const onOpenChange = (next: boolean) => {
    opening.current += 1;
    if (next) {
      tryDraft.reset();
      caret.current = null;
      fresh(start);
    }
    setOpen(next);
    // Every way of closing, a grant included, ends a link's start.
    if (!next) onClosed?.();
  };


  // The examples of the mandate a change replaces, put in once they are
  // read, set while rendering, once per opening.
  const replacesId = open && !tryOnly && !replaceDropped ? (start?.replaces ?? "") : "";
  const replaced = useQuery({
    queryKey: ["mandates", "one", replacesId],
    queryFn: () => api.mandates.getMandate({ id: replacesId }),
    enabled: !!replacesId,
  });
  if (replacesId && replaced.data && examplesFrom !== replacesId) {
    setExamplesFrom(replacesId);
    setExamples(exampleRows(replaced.data.mandate?.examples ?? [], prettyJson));
  }

  // "I am accountable" is for the terms as they were when it was ticked;
  // any change to them asks for it again.
  // Each "at most" as it is sent; null for a row that is not complete.
  const atMostValues = atMost.map(atMostOf);
  const atMostValid = atMostValues.every((a) => a !== null);
  const atMostSent = atMostValues.flatMap((a) => (a ? [a] : []));
  const atMostTerms = atMostValues.map((a) => (a ? `${a.count}/${a.windowSeconds}` : "?")).join(",");
  const terms = [agentId, picked.join(","), pattern, maxRisk, budget, policy, days, condition.trim(), atMostTerms].join("|");
  const accountable = accountableFor === terms;

  const patterns = picked.concat(pattern.split(",").map((e) => e.trim()).filter(Boolean));
  const defined = actions.data?.actions ?? [];
  // Actions a change carried over that can no longer be granted: removed
  // since, or never carried out without a person. They have no box to
  // untick, so they are named, to remove.
  const grantable = new Set(defined.filter((a) => a.mayExecute && a.risk !== "high").map((a) => a.key));
  const stalePicked = actions.data ? picked.filter((k) => !grantable.has(k)) : [];
  const rank: Record<string, number> = { low: 0, medium: 1, high: 2 };
  // What the mandate will really let through: covered, delegable, and within the risk.
  const covered = defined.filter((a) => patterns.some((p) => covers(p, a.key)));
  // The wait most delegable actions share, said once above the list; a row
  // says its own only when it differs.
  const usualWait = mostCommon(defined.filter((a) => a.mayExecute && a.risk !== "high").map((a) => a.waitSeconds));
  const effective = covered.filter((a) => a.mayExecute && rank[a.risk] <= rank[maxRisk]);
  const agentName = agentId === "*" ? "Every agent of the tenant" : ((agents.data?.agents ?? []).find((a) => a.id === agentId)?.name ?? "");
  // The preview speaks for what is defined today, so it and the grant wait
  // for both lists: an empty list while loading, or after a failed load,
  // would read as "nothing is defined".
  const loaded = !!actions.data && !!agents.data;
  // A budget is a whole number of executions: BigInt refuses anything else.
  const budgetValid = Number.isInteger(Number(budget)) && Number(budget) > 0;
  // Days are a whole number, 1 to 366, as the server holds them.
  const daysValid = days.trim() !== "" && Number.isInteger(Number(days)) && Number(days) >= 1 && Number(days) <= 366;
  // Every example is complete before the grant: the server refuses one
  // that is not, whatever it expects. A change waits for the examples of
  // the mandate it replaces, so it never drops them by being quick.
  const namesAction = namesItsAction(patterns);
  const examplesRead = !replacesId || examplesFrom === replacesId || replaced.isError;
  const examplesComplete = examplesRead && examples.every((r) => !exampleProblem(r, examples, namesAction));
  const ready = loaded && !!agentId && patterns.length > 0 && !!policy.trim() && budgetValid && daysValid && atMostValid && accountable && stalePicked.length === 0 && examplesComplete;
  // A try needs only the terms that decide something.
  const canTry = loaded && !!agentId && patterns.length > 0 && budgetValid && atMostValid;
  const showCondition = conditionOpen || !!condition;
  // Moving to a step puts the focus on its first control, so a keyboard
  // stays in the dialog's flow: the button that moved on may be gone
  // (Next becomes Grant), and the new step's fields are above it.
  const stepRefs = [React.useRef<HTMLDivElement>(null), React.useRef<HTMLDivElement>(null), React.useRef<HTMLDivElement>(null)];
  // Focus is asked for with the step and given in an effect, once the step
  // is on screen: a frame can come before React has shown it, and a field
  // in a hidden step takes no focus.
  const [focusAsk, setFocusAsk] = React.useState<{ step: number; on: "first" | "condition" } | null>(null);
  React.useEffect(() => {
    if (!focusAsk) return;
    const target =
      focusAsk.on === "condition"
        ? conditionRef.current
        : stepRefs[focusAsk.step - 1].current?.querySelector<HTMLElement>("input:not([disabled]), textarea, select, button:not([disabled]), [href]");
    target?.focus();
    // Only when focus is asked for: the refs are stable.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [focusAsk]);
  const goTo = (n: number) => {
    setStep(n);
    setFocusAsk({ step: n, on: "first" });
  };
  // An "at most" that is added takes the focus in its first field. One that
  // is removed gives it to the button that adds one, which is always there:
  // the row's own Remove is gone with it.
  const addAtMostButton = React.useRef<HTMLButtonElement>(null);
  const [atMostFocus, setAtMostFocus] = React.useState<{ row: number } | null>(null);
  React.useEffect(() => {
    if (!atMostFocus) return;
    if (atMostFocus.row < 0) addAtMostButton.current?.focus();
    else document.getElementById(`at-most-count-${atMostFocus.row}`)?.focus();
  }, [atMostFocus]);
  const setAtMostRow = (i: number, change: Partial<AtMostRow>) => setAtMost(atMost.map((row, j) => (j === i ? { ...row, ...change } : row)));
  // The mandate this grant replaces, when it is a change.
  const replacing = tryOnly || replaceDropped ? undefined : start?.replaces;
  const stepNames = ["What it covers", "Its limits", tryOnly ? "Try it" : "Check and grant"];
  const stepDone = (n: number): boolean =>
    n === 1 ? loaded && !!agentId && patterns.length > 0 : n === 2 ? stepDone(1) && budgetValid && atMostValid && (tryOnly || daysValid) : false;
  // What holds the step's button back, said beside it.
  const stepHint = (n: number) =>
    n === 1
      ? "Choose an agent and at least one action."
      : n === 2
        ? !budgetValid
          ? "The budget is a whole number, 1 or more."
          : !atMostValid
            ? "Finish or remove the “at most” that is not complete."
            : "Valid for is a whole number of days, 1 to 366."
        : stalePicked.length
          ? "Remove what can no longer be granted."
          : !policy.trim()
            ? "Give the policy reference this mandate rests on."
            : !examplesComplete
              ? examplesRead
                ? "Finish or remove the example that is not complete."
                : "Reading the examples of the mandate it replaces."
              : !accountable
              ? "Tick that you are accountable for this delegation."
              : "";
  const tryTerms = [agentId, patterns.join(","), maxRisk, budget, condition.trim(), atMostTerms, since, until, everyAttempt].join("|");

  // The request and its terms are taken when Try is clicked, and travel with
  // the mutation: a term changed while it runs never relabels its answer.
  const tryDraft = useMutation({
    mutationFn: ({ request }: { terms: string; opening: number; request: Parameters<typeof api.mandates.tryMandate>[0] }) =>
      api.mandates.tryMandate(request),
    onSuccess: (result, { terms, opening: openedAt }) => {
      if (openedAt === opening.current) setTried({ terms, result });
    },
    onError: (error) => {
      if (isConditionError(errorText(error))) showConditionError();
      else toast.error("Could not try it", { description: errorText(error) });
    },
  });
  const runTry = () => {
    if (!canTry) return;
    tryDraft.mutate({
      terms: tryTerms,
      opening: opening.current,
      request: {
        agentId: agentId === "*" ? "" : agentId,
        actions: patterns,
        maxRisk,
        budgetCount: BigInt(Number(budget) || 0),
        condition,
        atMost: atMostSent,
        // Days are UTC days, as the budget's months are and as the command
        // line reads them: from the start of since, up to the start of until.
        since: since ? timestampFromDate(new Date(`${since}T00:00:00Z`)) : undefined,
        until: until ? timestampFromDate(new Date(`${until}T00:00:00Z`)) : undefined,
        everyAttempt,
      },
    });
  };

  const grant = useMutation({
    // The terms travel with the mutation, so a refusal is shown only for the
    // terms it was about.
    mutationFn: ({ anyway }: { anyway: boolean; terms: string }) =>
      api.mandates.grantMandate({
        agentId: agentId === "*" ? "" : agentId,
        actions: patterns,
        maxRisk,
        budgetCount: BigInt(Number(budget) || 0),
        policyRef: policy,
        days: Number(days),
        department,
        condition,
        atMost: atMostSent,
        anyway,
        replaces: replacing ?? "",
        examples: examples.map((r) => exampleOf(r)),
      }),
    onSuccess: (response) => {
      // What did not stop the grant is said with it.
      toast.success(replacing ? "Mandate changed" : "Mandate granted", response.notes.length ? { description: response.notes.join(" ") } : undefined);
      onOpenChange(false);
      setAccountableFor(null);
      onDone();
    },
    onError: (error) => {
      const text = errorText(error);
      if (isConditionError(text)) showConditionError();
      // A refusal of an example is shown beside the examples, without "anyway".
      else if (!isGrantProblem(text) && !isReplacedEnded(text) && !isExampleRefusal(text) && !isExampleError(text)) toast.error("Could not grant", { description: text });
    },
  });
  // A grant that would not allow what it seems to is shown above the
  // button, with the choice to grant it anyway.
  const isGrantProblem = (text: string) => text.startsWith("this mandate would not do what it seems to");
  // The mandate a change replaces ended meanwhile: it can go on as a new grant.
  const isReplacedEnded = (text: string) => text.includes("the mandate it replaces is no longer in force");
  // A condition refused on Grant or Try is shown where it is written, on
  // the limits step, with the caret in it.
  const showConditionError = () => {
    setConditionOpen(true);
    setStep(2);
    setFocusAsk({ step: 2, on: "condition" });
  };
  // A refusal of the condition is shown at the field, where it can be fixed:
  // only when there is one, and the server's message is about it.
  // An example's refusal may name the condition too, and is the examples'.
  const isConditionError = (text: string) =>
    !!condition.trim() && /\bcondition\b/i.test(text) && !isGrantProblem(text) && !isExampleRefusal(text) && !isExampleError(text);
  // Only the refusal of whichever ran last: an older one never stands beside
  // a newer answer.
  const latest = grant.submittedAt >= tryDraft.submittedAt ? grant : tryDraft;
  const refusal = latest.isError ? errorText(latest.error) : "";
  const conditionError = isConditionError(refusal) ? refusal : "";
  // A field or an example picked below the condition goes in at the caret,
  // joined to what is there with &&.
  const conditionRef = React.useRef<HTMLTextAreaElement>(null);
  const insertCondition = (text: string) => {
    const field = conditionRef.current;
    // The caret as the field last had it: a click on a field's button takes
    // the focus from the textarea before it lands.
    const at = Math.min(caret.current ?? condition.length, condition.length);
    const before = condition.slice(0, at).trimEnd();
    const after = condition.slice(at).trimStart();
    const whole = /^payload\.|^facts\./.test(text) && / /.test(text);
    const joined = before && whole && !/(&&|\|\||\(|!)$/.test(before) ? `${before} && ${text}` : before ? `${before} ${text}` : text;
    const next = after ? `${joined} ${after}` : joined;
    setCondition(next);
    caret.current = joined.length;
    if (grant.isError) grant.reset();
    if (tryDraft.isError) tryDraft.reset();
    requestAnimationFrame(() => {
      // Only while the text is still what was put in: an edit in between
      // keeps its own caret.
      if (!field || field.value !== next) return;
      field.focus();
      field.setSelectionRange(joined.length, joined.length);
    });
  };
  // "Grant it anyway" stands only beside the terms that were checked: an
  // edit since asks again, with a plain Grant.
  const grantProblem = latest === grant && isGrantProblem(refusal) && grant.variables?.terms === terms ? refusal : "";
  // A grant an example refused: the owner said what they meant, so nothing
  // grants past it, and there is no "anyway" (docs/design-try-second-round.md, 6).
  const exampleRefusal = latest === grant && grant.isError && (isExampleRefusal(refusal) || isExampleError(refusal)) ? refusal : "";
  // Two agents may share a name: the options tell them apart (lib/names.ts).
  const optionLabels = agentLabels(agents.data?.agents ?? []);
  const agentOptions = (agents.data?.agents ?? [])
    .filter((a) => !a.revokedAt)
    .map((a) => ({ value: a.id, label: optionLabels.get(a.id) ?? a.name }))
    .concat([{ value: "*", label: "Every agent of the tenant" }]);
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      {trigger ? (
        <DialogTrigger asChild>
          {tryOnly ? (
            <Button variant="secondary">
              <FlaskConical /> Try a mandate
            </Button>
          ) : (
            <Button>
              <Plus /> Grant a mandate
            </Button>
          )}
        </DialogTrigger>
      ) : null}
      <DialogContent
        keepOnOutsideClick
        className="w-[min(820px,calc(100vw-32px))]"
        title={tryOnly ? "Try a mandate" : replacing ? `Change ${start?.policy ?? "a mandate"}` : "Grant a mandate"}
        description={
          tryOnly
            ? "See what a mandate would have done to the proposals already made, and how that compares with what people decided. Nothing is granted."
            : replacing
              ? "A mandate's terms are never edited in place. Change what you need: granting puts a new mandate with these terms in its place, and revokes the old one at the same moment. Its examples come with it; to change only the examples, edit them on the mandate, which keeps its budget."
              : "A mandate lets an agent have actions carried out without anyone looking, within the limits you set here."
        }
      >
        <form
          className="flex flex-col gap-4"
          // The checks are in code and said at their fields: the browser's
          // own cannot show its bubble on a field in a hidden step.
          noValidate
          onSubmit={(e) => {
            e.preventDefault();
            // Enter moves on a step, and grants or tries only on the last.
            if (step < 3) {
              if (stepDone(step)) goTo(step + 1);
            } else if (tryOnly) runTry();
            else if (ready) grant.mutate({ anyway: false, terms });
          }}
        >
          <ol className="flex flex-wrap gap-x-4 gap-y-1 text-[13px]" aria-label="Steps">
            {stepNames.map((name, i) => {
              const n = i + 1;
              const reachable = n === 1 || stepDone(n - 1);
              return (
                <li key={name}>
                  <button
                    type="button"
                    disabled={!reachable}
                    aria-current={step === n ? "step" : undefined}
                    onClick={() => goTo(n)}
                    className={cn(
                      "inline-flex min-h-10 items-center gap-1.5 rounded-[var(--radius-control)] px-1 disabled:opacity-50 sm:min-h-8",
                      step === n ? "font-medium text-foreground" : "text-muted hover:text-foreground",
                    )}
                  >
                    <span className={cn("grid size-5 place-items-center rounded-full border text-[11px]", step === n ? "border-foreground bg-foreground text-background" : "border-border")}>{n}</span>
                    {name}
                  </button>
                </li>
              );
            })}
          </ol>
          <p className="sr-only" aria-live="polite">
            Step {step} of 3: {stepNames[step - 1]}
          </p>
          {stalePicked.length > 0 ? (
            <Card className="border-warning/50 bg-warning-soft p-3 text-[13px] text-warning-ink" role="alert">
              <p>
                {stalePicked.join(", ")} can no longer be granted: removed since, or never carried out without a person.{" "}
                <button type="button" className="font-medium underline underline-offset-2" onClick={() => setPicked(picked.filter((k) => grantable.has(k)))}>
                  Remove {stalePicked.length === 1 ? "it" : "them"}
                </button>
              </p>
            </Card>
          ) : null}
          <div hidden={step !== 1} ref={stepRefs[0]} className="flex flex-col gap-4">
          <Field label="Agent" htmlFor="agent">
            {agents.data ? (
              <Select id="agent" value={agentId} onValueChange={setAgentId} options={agentOptions} placeholder="Choose an agent" />
            ) : agents.isError ? (
              <ErrorState className="py-4" title="Could not load the agents" error={agents.error} onRetry={() => agents.refetch()} />
            ) : (
              <Skeleton className="h-9" />
            )}
          </Field>
          {agents.isError && agents.data ? <StaleNote error={agents.error} className="-mt-2" /> : null}
          <fieldset>
            <legend className="text-[13px] font-medium">Actions</legend>
            {usualWait ? (
              <p className="mb-1.5 text-[12.5px] text-muted">What the mandate does not cover waits up to {durationLabel(usualWait)} for a person.</p>
            ) : (
              <div className="mb-1.5" />
            )}
            {!actions.data ? (
              actions.isError ? (
                <ErrorState className="py-4" title="Could not load the actions" error={actions.error} onRetry={() => actions.refetch()} />
              ) : (
                <Skeleton className="h-20" />
              )
            ) : defined.length === 0 ? (
              <p className="text-[13px] text-muted">No actions are defined yet. Define one under Actions first.</p>
            ) : (
              <ul className="flex flex-col gap-1.5">
                {defined.map((a) => {
                  const never = !a.mayExecute || a.risk === "high";
                  return (
                    <li key={a.key}>
                      <label className={cn("flex min-h-10 flex-wrap items-center gap-x-2 gap-y-0.5 text-[13.5px] sm:min-h-0", never && "text-muted")}>
                        <input
                          type="checkbox"
                          disabled={never}
                          checked={picked.includes(a.key)}
                          onChange={(e) => setPicked(e.target.checked ? picked.concat(a.key) : picked.filter((k) => k !== a.key))}
                        />
                        <span className="font-mono text-[12.5px]">{a.key}</span>
                        <Badge tone={riskTone[a.risk] ?? "neutral"}>{riskLabel[a.risk]}</Badge>
                        {never ? (
                          <span className="text-[12.5px] text-muted">never without a person</span>
                        ) : Number(a.waitSeconds) !== usualWait ? (
                          <span className="text-[12.5px] text-muted">waits up to {durationLabel(a.waitSeconds)}</span>
                        ) : null}
                      </label>
                    </li>
                  );
                })}
              </ul>
            )}
            {actions.isError && actions.data ? <StaleNote error={actions.error} className="mt-1.5" /> : null}
            <details className="mt-2">
              <summary className="cursor-pointer text-[12.5px] text-muted">Advanced: a pattern</summary>
              <Input
                className="mt-1.5"
                value={pattern}
                onChange={(e) => setPattern(e.target.value)}
                placeholder="tickets.*"
                aria-label="Action patterns, comma separated"
              />
              <p className="mt-1 text-xs text-muted">A key, a prefix such as tickets.*, or * for every action, including ones defined later.</p>
            </details>
          </fieldset>
          </div>
          <div hidden={step !== 2} ref={stepRefs[1]} className="flex flex-col gap-4">
          <div className="grid gap-4 sm:grid-cols-3">
            <Field label="Up to risk" htmlFor="risk" hint="High is never delegated.">
              <Select
                id="risk"
                value={maxRisk}
                onValueChange={setMaxRisk}
                options={[
                  { value: "low", label: "Low" },
                  { value: "medium", label: "Medium" },
                ]}
              />
            </Field>
            <Field label="Budget per month" htmlFor="budget" hint="How many it may carry out each month; past that, proposals wait for a person.">
              <Input id="budget" type="number" min={1} step={1} value={budget} onChange={(e) => setBudget(e.target.value)} aria-invalid={!!budget && !budgetValid} aria-describedby={budget && !budgetValid ? "budget-error" : undefined} />
              {budget && !budgetValid ? (
                <p id="budget-error" className="mt-1 text-[12px] text-danger-ink">
                  A whole number of executions, 1 or more.
                </p>
              ) : null}
            </Field>
            {tryOnly ? null : (
            <Field label="Valid for, days" htmlFor="days" hint="1 to 366.">
              <Input id="days" type="number" min={1} max={366} value={days} onChange={(e) => setDays(e.target.value)} aria-invalid={!daysValid} aria-describedby={!daysValid ? "days-error" : undefined} />
              {!daysValid ? (
                <p id="days-error" className="mt-1 text-[12px] text-danger-ink">
                  A whole number of days, 1 to 366.
                </p>
              ) : null}
            </Field>
            )}
          </div>
          {showCondition ? (
            <>
          <Field
            label="Condition on the payload, optional"
            htmlFor="condition"
            hint="Without one, the mandate allows any payload. Compare a field with a value (== != < <= > >= in) and join comparisons with && || !."
          >
            <Textarea
              id="condition"
              ref={conditionRef}
              value={condition}
              onSelect={(e) => {
                caret.current = e.currentTarget.selectionStart;
              }}
              // A click on a field's button blurs the textarea first: where
              // the caret stood then is where the field goes in.
              onBlur={(e) => {
                caret.current = e.currentTarget.selectionStart;
              }}
              onChange={(e) => {
                setCondition(e.target.value);
                caret.current = e.target.selectionStart;
                if (grant.isError) grant.reset();
                if (tryDraft.isError) tryDraft.reset();
              }}
              rows={2}
              className="font-mono text-[12.5px]"
              placeholder="payload.amount <= 500"
              spellCheck={false}
              aria-invalid={!!conditionError}
              aria-errormessage={conditionError ? "condition-error" : undefined}
              aria-describedby={conditionError ? "condition-error" : undefined}
            />
          </Field>
          {conditionError ? (
            <p id="condition-error" role="alert" className="-mt-2 overflow-x-auto whitespace-pre font-mono text-[12px] text-danger-ink">
              {conditionError}
            </p>
          ) : (
            <ConditionCheck condition={condition} patterns={patterns} />
          )}
          <ConditionFields covered={covered} patterns={patterns} onPick={insertCondition} />
            </>
          ) : (
            <div>
              <Button type="button" variant="secondary" size="sm" onClick={() => setConditionOpen(true)}>
                <Plus /> Add a condition on the payload
              </Button>
              <p className="mt-1 text-[12.5px] text-muted">Without one, the mandate allows any payload, such as any amount.</p>
            </div>
          )}
          {/* Optional, and closed until asked for, so the common grant is no longer. */}
          {atMost.length > 0 ? (
            <fieldset className="flex flex-col gap-3">
              <legend className="text-[13px] font-medium">At most, within a rolling window</legend>
              <p className="text-[12.5px] text-muted">
                Beside the month&rsquo;s budget. Each counts what this mandate itself allowed within the window up to now; past it, proposals wait for a
                person until the window has room.
              </p>
              {atMost.map((row, i) => {
                const countBad = wholeCount(row.count) === null;
                const windowBad = windowSecondsOf(row.amount, row.unit) === null;
                const problem = countBad || windowBad ? `at-most-problem-${i}` : undefined;
                return (
                  <div key={i} className="grid grid-cols-2 gap-x-3 gap-y-2 sm:grid-cols-[1fr_1fr_1fr_auto] sm:items-end">
                    <Field label={`At most ${i + 1}: executions`} htmlFor={`at-most-count-${i}`} className="col-span-2 sm:col-span-1">
                      <Input
                        id={`at-most-count-${i}`}
                        type="number"
                        min={1}
                        step={1}
                        value={row.count}
                        onChange={(e) => setAtMostRow(i, { count: e.target.value })}
                        aria-invalid={countBad}
                        aria-describedby={problem}
                      />
                    </Field>
                    <Field label={`At most ${i + 1}: within`} htmlFor={`at-most-window-${i}`}>
                      <Input
                        id={`at-most-window-${i}`}
                        type="number"
                        min={1}
                        step="any"
                        value={row.amount}
                        onChange={(e) => setAtMostRow(i, { amount: e.target.value })}
                        aria-invalid={windowBad}
                        aria-describedby={problem}
                      />
                    </Field>
                    <Field label={`At most ${i + 1}: unit`} htmlFor={`at-most-unit-${i}`}>
                      <Select id={`at-most-unit-${i}`} value={row.unit} onValueChange={(unit) => setAtMostRow(i, { unit: unit as AtMostRow["unit"] })} options={windowUnits} />
                    </Field>
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      className="col-span-2 justify-self-start sm:col-span-1"
                      aria-label={`Remove at most ${i + 1}`}
                      onClick={() => {
                        setAtMost(atMost.filter((_, j) => j !== i));
                        setAtMostFocus({ row: -1 });
                      }}
                    >
                      Remove
                    </Button>
                    {problem ? (
                      <p id={problem} className="col-span-2 text-[12px] text-danger-ink sm:col-span-4">
                        {countBad ? "A whole number of executions, 1 or more." : "A window is in whole minutes, from 1 minute to 366 days."}
                      </p>
                    ) : null}
                  </div>
                );
              })}
            </fieldset>
          ) : null}
          <div>
            <Button
              type="button"
              variant="secondary"
              size="sm"
              ref={addAtMostButton}
              disabled={atMost.length >= maxAtMost}
              aria-describedby="at-most-hint"
              onClick={() => {
                setAtMost([...atMost, { count: "20", amount: "1", unit: "hours" }]);
                setAtMostFocus({ row: atMost.length });
              }}
            >
              <Plus /> Add an &ldquo;at most&rdquo; within a window
            </Button>
            <p id="at-most-hint" className="mt-1 text-[12.5px] text-muted">
              {atMost.length >= maxAtMost
                ? "A mandate has up to three."
                : atMost.length > 0
                  ? "Up to three."
                  : "Optional: at most so many within a rolling window, such as 20 in 1 hour, beside the month’s budget."}
            </p>
          </div>
          </div>
          <div hidden={step !== 3} ref={stepRefs[2]} className="flex flex-col gap-4">
          {tryOnly ? null : (
            <div className="grid gap-4 sm:grid-cols-[2fr_1fr]">
          <Field label="Policy reference" htmlFor="policy" hint="The document this mandate rests on, such as AI-POLICY-2026-01 §4. Recorded with every decision; the document itself is not stored or checked.">
            <Input id="policy" value={policy} onChange={(e) => setPolicy(e.target.value)} />
          </Field>
            <Field label="Department" htmlFor="department" hint="A label; it limits nothing.">
              <Input id="department" value={department} onChange={(e) => setDepartment(e.target.value)} placeholder="optional" />
            </Field>
            </div>
          )}
          {tryOnly ? null : (
            <fieldset className="flex flex-col gap-2">
              <legend className="text-[13px] font-medium">Examples</legend>
              <p className="-mt-0.5 text-[12.5px] text-muted">
                Payloads this mandate must allow, and payloads that must wait for a person, to catch a condition that does not say what you mean.
                {replacing && replacesId && !replaced.data && !replaced.isError ? " Reading the examples of the mandate it replaces…" : ""}
              </p>
              {replacing && replaced.isError ? (
                <p className="text-[12.5px] text-danger-ink">
                  Could not read the examples of the mandate it replaces: {errorText(replaced.error)} Granting without them leaves them out.
                </p>
              ) : null}
              <ExamplesEditor
                rows={examples}
                onChange={(next) => {
                  setExamples(next);
                  if (grant.isError) grant.reset();
                }}
                terms={{ agentId, patterns, maxRisk, condition }}
                idPrefix="grant-example"
              />
            </fieldset>
          )}
          <Card className="flex flex-col gap-3 p-4">
            <div>
              <p className="text-[13.5px] font-medium">Try it against the record</p>
              <p className="text-[12.5px] text-muted">
                What these terms would have done to the proposals made so far, set against what people decided. Nothing is granted or written.
              </p>
            </div>
            <div className="flex flex-wrap items-end gap-3">
              <Field label="Made from, UTC" htmlFor="since">
                <Input
                  id="since"
                  type="date"
                  value={since}
                  onChange={(e) => setSince(e.target.value)}
                  // Enter here tries; it never submits the grant around it.
                  onKeyDown={(e) => {
                    if (e.key === "Enter") {
                      e.preventDefault();
                      runTry();
                    }
                  }}
                  className="w-[10rem]"
                />
              </Field>
              <Field label="Before, UTC" htmlFor="until">
                <Input
                  id="until"
                  type="date"
                  value={until}
                  onChange={(e) => setUntil(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter") {
                      e.preventDefault();
                      runTry();
                    }
                  }}
                  className="w-[10rem]"
                />
              </Field>
              <Button type="button" variant="secondary" disabled={!canTry} loading={tryDraft.isPending} onClick={runTry}>
                <FlaskConical /> Try against the record
              </Button>
            </div>
            {/* Said once under the row, so the button lines up with the dates. */}
            <p className="-mt-1 text-[12px] text-muted">Leave a date empty to try from the start, or up to now.</p>
            <label className="flex min-h-10 items-start gap-2 text-[13px] sm:min-h-0">
              <input type="checkbox" className="mt-1" checked={everyAttempt} onChange={(e) => setEveryAttempt(e.target.checked)} aria-describedby="every-attempt-hint" />
              <span>
                Judge every attempt
                <span id="every-attempt-hint" className="block text-[12px] text-muted">
                  Where an agent named the case it answered, only its latest attempt at each case in this time is judged, so a case tried
                  again counts once. Tick to judge the earlier ones too.
                </span>
              </span>
            </label>
            {!canTry && loaded ? (
              <p className="text-[12.5px] text-muted">To try, choose an agent, at least one action and a whole budget.</p>
            ) : null}
            <div role="status" aria-live="polite">
              {tried && tried.terms === tryTerms ? (
                <TryResults result={tried.result} everyAgent={agentId === "*"} windowed={!!since || !!until} everyAttempt={everyAttempt} />
              ) : tried ? (
                <p className="text-[12.5px] text-muted">The terms have changed since the last try. Try again to see what these would have done.</p>
              ) : null}
            </div>
          </Card>
          {tryOnly ? null : agentId && patterns.length > 0 && !loaded && !actions.isError && !agents.isError ? <Skeleton className="h-28" /> : null}
          {!tryOnly && agentId && patterns.length > 0 && loaded ? (
            <Card className="bg-warning-soft p-4 text-[13.5px] text-warning-ink">
              <p>
                <span className="font-medium">{agentName}</span> will have{" "}
                {effective.length ? effective.map((a) => a.key).join(", ") : "nothing that is defined today"} carried out{" "}
                <span className="font-medium">without anyone looking</span>, up to {maxRisk} risk{atMostSent.length ? "," : " and"} {executions(Number(budget) || 0)} a month
                {atMostClause(atMostSent)}, for {countOf(Number(days) || 0, "day", "days")}
                {policy.trim() ? `, under ${policy.trim()}` : ""}
                {condition.trim() ? (
                  <>
                    , and only when the payload meets <code className="font-mono text-[12px]">{condition.trim()}</code>
                  </>
                ) : (
                  <>
                    , <span className="font-medium">whatever the payload says</span>: no condition limits an amount or any other field
                  </>
                )}
                . The budget counts executions, not money.
              </p>
              {replacing ? (
                <p className="mt-1">
                  It replaces {start?.policy}, which is revoked when this is granted. Its budget starts from zero this month,{" "}
                  {atMostSent.length ? "each “at most” counts from empty, " : ""}and its days count from today.
                </p>
              ) : null}
              {patterns.includes("*") ? <p className="mt-1">The pattern * also covers every action defined later.</p> : null}
              {covered.length > effective.length ? (
                <p className="mt-1">
                  Covered but still decided by a person: {covered.filter((a) => !effective.includes(a)).map((a) => a.key).join(", ")}.
                </p>
              ) : null}
              <label className="mt-3 flex items-center gap-2 font-medium">
                <input type="checkbox" checked={accountable} onChange={(e) => setAccountableFor(e.target.checked ? terms : null)} />I am accountable for this delegation
              </label>
            </Card>
          ) : null}
          {latest === grant && grant.isError && isReplacedEnded(refusal) && replacing ? (
            <Card className="border-danger/50 p-3 text-[13px]" role="alert">
              <p className="font-medium">{start?.policy} is no longer in force.</p>
              <p className="mt-1 text-muted">It was revoked or ran out while this was open, so there is nothing to replace.</p>
              <div className="mt-2 flex justify-end">
                <Button
                  type="button"
                  variant="secondary"
                  size="sm"
                  onClick={() => {
                    setReplaceDropped(true);
                    grant.reset();
                  }}
                >
                  Grant it as a new mandate
                </Button>
              </div>
            </Card>
          ) : null}
          {exampleRefusal && !tryOnly ? (
            <Card className="border-danger/50 p-3 text-[13px]" role="alert">
              <p className="font-medium">{isExampleRefusal(exampleRefusal) ? "An example of the mandate does not hold." : "An example cannot be taken as it is."}</p>
              <p className="mt-1 text-muted">{refusalDetail(exampleRefusal)}</p>
              <p className="mt-1">
                Change the condition or the example. A grant does not go past an example: it says what you meant the mandate to do.
              </p>
            </Card>
          ) : null}
          {grantProblem && !tryOnly ? (
            <Card className="border-danger/50 p-3 text-[13px]" role="alert">
              <p className="font-medium">This mandate would not do what it seems to.</p>
              <p className="mt-1 text-muted">{grantProblem.replace(/^this mandate would not do what it seems to: /, "").replace(/ Grant it anyway if that is what you mean$/, "")}</p>
              <div className="mt-2 flex justify-end">
                <Button type="button" variant="secondary" size="sm" loading={grant.isPending} disabled={!ready} onClick={() => grant.mutate({ anyway: true, terms })}>
                  Grant it anyway
                </Button>
              </div>
            </Card>
          ) : null}
          </div>
          <div className="flex flex-wrap items-center justify-end gap-2">
            {loaded && (step < 3 ? !stepDone(step) : !tryOnly && !ready) && stepHint(step) ? (
              <p className="mr-auto text-[12.5px] text-muted">{stepHint(step)}</p>
            ) : null}
            <Button type="button" variant="ghost" onClick={() => onOpenChange(false)}>
              {tryOnly ? "Close" : "Cancel"}
            </Button>
            {step > 1 ? (
              <Button type="button" variant="secondary" onClick={() => goTo(step - 1)}>
                Back
              </Button>
            ) : null}
            {step < 3 ? (
              <Button type="button" disabled={!stepDone(step)} onClick={() => goTo(step + 1)}>
                Next
              </Button>
            ) : tryOnly ? null : (
              <Button type="submit" loading={grant.isPending} disabled={!ready}>
                {replacing ? "Grant the change" : "Grant mandate"}
              </Button>
            )}
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** What an example's refusal says of each example, without the heading and the advice the card gives itself. */
function refusalDetail(text: string) {
  const detail = text.replace(/^an example of the mandate does not hold: /, "").replace(/\. Change the condition or the example; an example is not granted anyway$/, ".");
  return detail ? detail[0].toUpperCase() + detail.slice(1) : detail;
}

/**
 * Why a try left a proposal to a person, as the inbox says it, except the
 * budget: a try counts it in the month each proposal was made, not this one.
 */
function tryReasonText(reason: string, text: string) {
  return tryReasonLabel[reason] ?? (text || reason);
}

/** Where the inbox's words for a waiting proposal read wrongly for one in the past. */
const tryReasonLabel: Record<string, string> = {
  budget_spent: "The budget for the month it was made in was already spent",
  // A try has one mandate, the draft, and counts as section 8 of
  // docs/design-limits-per-key.md says.
  limit_reached: "An “at most” of the draft was already used up within its window",
  key_limit_reached: "Enough of its action was already counted for its key within the cap’s window",
  key_missing: "Its action has a cap per key, and it names no key",
  action_not_connected: "The action is not connected to any system now",
  action_not_executable: "The action, as it is now, is never carried out without a person, or has been removed",
};

/** A person's verdict, said of the past, as the table's columns say it. */
const triedVerdictLabel: Record<string, string> = { approve: "Approved", edit: "Edited", reject: "Rejected" };

/** How a person judged a proposal, in the words the inbox uses. */
function verdictText(p: TriedProposal) {
  if (!p.verdict) return "No verdict";
  const reason = p.verdictReason ? ` (${reasonLabel[p.verdictReason] ?? p.verdictReason})` : "";
  return `${triedVerdictLabel[p.verdict] ?? p.verdict}${reason}`;
}

function ReasonList({ reasons }: { reasons: TryReason[] }) {
  return (
    <ul className="mt-1 flex flex-col gap-0.5 text-[12.5px]">
      {reasons.map((r) => (
        <li key={r.reason}>
          <span className="font-mono">{String(r.count)}</span> {tryReasonText(r.reason, r.text)}
        </li>
      ))}
    </ul>
  );
}

function TriedList({ title, total, list, empty }: { title: string; total: bigint; list: TriedProposal[]; empty: string }) {
  return (
    <section>
      <h4 className="text-[13px] font-medium">
        {title}: <span className="font-mono">{String(total)}</span>
      </h4>
      {list.length === 0 ? (
        <p className="text-[12.5px] text-muted">{empty}</p>
      ) : (
        <ul className="mt-1 flex flex-col divide-y divide-border rounded-[var(--radius-control)] border border-border">
          {list.map((p) => (
            <li key={p.id} className="flex flex-wrap items-baseline gap-x-3 gap-y-0.5 px-3 py-2 text-[12.5px]">
              <span className="font-mono text-muted">{formatDate(p.proposedAt)}</span>
              {/* What it was leads, the action and its risk; the agent's title follows, marked as the agent's. */}
              {/* A new tab, so the draft and its results stay where they are. */}
              <Link to={`/inbox/${p.id}`} target="_blank" rel="noopener noreferrer" className="font-mono text-accent underline decoration-border-strong underline-offset-4 hover:decoration-current">
                {p.action}
              </Link>
              <RiskBadge risk={p.risk} />
              <span className="min-w-0 flex-1 truncate italic text-muted">“{p.title}”</span>
              {p.dryRun ? <Badge tone="neutral">dry run</Badge> : null}
              {p.caseRef ? <span className="font-mono text-[12px] text-muted">case {p.caseRef}</span> : null}
              <span className="w-full text-muted">
                {verdictText(p)}
                {p.allowed ? "" : ` · ${tryReasonText(p.reason, p.reasonText)}`}
                {p.editAllowed === undefined ? "" : p.editAllowed ? " · the payload approved would be allowed too" : " · the payload approved would not be allowed"}
              </span>
            </li>
          ))}
        </ul>
      )}
      {BigInt(list.length) < total ? (
        <p className="mt-1 text-[12px] text-muted">The {list.length} newest are shown, of {String(total)}.</p>
      ) : null}
    </section>
  );
}

function CountsRow({ name, counts }: { name: string; counts?: TryCounts }) {
  const cells = [counts?.approve, counts?.edit, counts?.reject, counts?.none];
  return (
    <tr className="border-t border-border">
      <th scope="row" className="py-1 pr-3 text-left font-medium">
        {name}
      </th>
      {cells.map((n, i) => (
        <td key={i} className="py-1 pl-3 text-right font-mono">
          {String(n ?? 0n)}
        </td>
      ))}
    </tr>
  );
}

/**
 * The records of no action in the part of the record tried: what the
 * figures above cannot see, since no mandate allows what was never
 * proposed (docs/design-try-second-round.md, 4).
 */
function NoActions({ result, everyAgent }: { result: TryMandateResponse; everyAgent: boolean }) {
  const records = result.noActions?.records ?? 0n;
  const considered = result.noActions?.considered ?? 0n;
  if (records === 0n && result.missed === 0n) return null;
  return (
    <section className="flex flex-col gap-1">
      <h4 className="text-[13px] font-medium">Records of no action</h4>
      <p>
        {everyAgent ? "The agents recorded that they" : "The agent recorded that it"} would do nothing <span className="font-medium">{String(records)}</span> {records === 1n ? "time" : "times"}
        {considered > 0n ? (
          <>
            , {String(considered)} of them after considering one of these actions: a person agreed with {String(result.noActions?.agreed ?? 0n)} and
            rejected {String(result.noActions?.rejected ?? 0n)}
          </>
        ) : null}
        .
      </p>
      {result.missed > 0n ? (
        <p>
          <span className="font-medium">{String(result.missed)}</span> {result.missed === 1n ? "time" : "times"} a person said it should have proposed
          one of these actions.
        </p>
      ) : null}
      <p className="text-[12px] text-muted">No mandate can allow what was never proposed: these are beside the figures above, not in them.</p>
    </section>
  );
}

/** What a try set aside as earlier attempts at a case (docs/design-try-second-round.md, 2). */
function EarlierAttempts({ result, everyAgent }: { result: TryMandateResponse; everyAgent: boolean }) {
  if (result.earlierAttempts === 0n && result.earlierMissed === 0n) return null;
  return (
    <>
      {result.earlierAttempts > 0n ? (
        <p>
          <span className="font-medium">{String(result.earlierAttempts)}</span> earlier {result.earlierAttempts === 1n ? "attempt" : "attempts"} at a case{" "}
          {result.earlierAttempts === 1n ? "was" : "were"} set aside: {everyAgent ? "an agent" : "the agent"} tried{" "}
          {result.earlierAttempts === 1n ? "that case" : "those cases"} again later in this time, and only the latest attempt is judged. People rejected or edited{" "}
          <span className="font-medium">{String(result.earlierObjected)}</span> of them. What was carried out of them, by a person or a mandate, still counts
          under an action&apos;s cap per key, since it happened. Tick Judge every attempt to see them judged.
        </p>
      ) : null}
      {/* A miss a later attempt set aside, which it may not have corrected: never out of sight. */}
      {result.earlierMissed > 0n ? (
        <p>
          <span className="font-medium">{String(result.earlierMissed)}</span> {result.earlierMissed === 1n ? "record" : "records"} of no action that a person
          said should have proposed one of these actions {result.earlierMissed === 1n ? "was" : "were"} set aside by a later attempt at the case, which
          may or may not have corrected {result.earlierMissed === 1n ? "it" : "them"}.
        </p>
      ) : null}
    </>
  );
}

/**
 * The comparisons of the condition that stood in the way of what it left
 * with condition_not_met, the most failed first, never with a value
 * (docs/design-try-second-round.md, 3).
 */
function Terms({ result }: { result: TryMandateResponse }) {
  if (result.terms.length === 0 && result.conditionWhole === 0n) return null;
  return (
    <section className="flex flex-col gap-1">
      <h4 className="text-[13px] font-medium">What stood in the way of the condition</h4>
      {result.terms.length ? (
        <div className="overflow-x-auto">
          <table className="w-full text-[12.5px]">
            <caption className="sr-only">Each comparison of the condition, and the proposals it did not hold for</caption>
            <thead>
              <tr className="text-muted">
                <th scope="col" className="pr-3 text-left font-normal">Comparison</th>
                <th scope="col" className="pl-3 text-right font-normal">Failed</th>
                <th scope="col" className="pl-3 text-right font-normal">Enough alone</th>
                <th scope="col" className="pl-3 text-right font-normal">Could not compare</th>
                <th scope="col" className="pl-3 text-right font-normal">People approved</th>
              </tr>
            </thead>
            <tbody>
              {/* A comparison as the condition writes it: not a reason, so not through tryReasonText. */}
              {result.terms.map(({ text: comparison, failed, alone, unknown, approved }) => (
                <tr key={comparison} className="border-t border-border">
                  <th scope="row" className="py-1 pr-3 text-left font-normal">
                    <code className="font-mono text-[12px] [overflow-wrap:anywhere]">{comparison}</code>
                  </th>
                  <td className="py-1 pl-3 text-right font-mono">{String(failed)}</td>
                  <td className="py-1 pl-3 text-right font-mono">{String(alone)}</td>
                  <td className="py-1 pl-3 text-right font-mono">{String(unknown)}</td>
                  <td className="py-1 pl-3 text-right font-mono">{String(approved)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : null}
      {result.conditionWhole > 0n ? (
        <p>
          <span className="font-medium">{String(result.conditionWhole)}</span> did not meet the condition as a whole, where no one comparison could be named.
        </p>
      ) : null}
      <p className="text-[12px] text-muted">
        Enough alone: the condition would have held had only that comparison held, so loosening it is enough. Could not compare: the field was missing,
        or of another type, which is for the agent to correct rather than a limit to move. The values are on each proposal&apos;s page.
      </p>
    </section>
  );
}

/** What of a try rests on facts a checker attested, for actions that have one. */
function FactsCounts({ result }: { result: TryMandateResponse }) {
  if (result.withoutFacts === 0n && result.factsKeyRemoved === 0n && result.asOfJudged === 0n && result.replicaJudged === 0n) return null;
  return (
    <section className="flex flex-col gap-1">
      <h4 className="text-[13px] font-medium">Facts</h4>
      {result.withoutFacts > 0n ? (
        <p>
          <span className="font-medium">{String(result.withoutFacts)}</span> had no facts: made before the action had a checker, or their check failed
          or was refused. They are left to a person here, and not measured.
        </p>
      ) : null}
      {result.factsKeyRemoved > 0n ? (
        <p>
          <span className="font-medium">{String(result.factsKeyRemoved)}</span> were judged on facts signed by a key removed since.
        </p>
      ) : null}
      {result.asOfJudged > 0n ? (
        <p>
          <span className="font-medium">{String(result.asOfJudged)}</span> were judged on facts as of a time the agent gave, of which{" "}
          {String(result.asOfAllowed)} allowed. Those rest on that time being the case&apos;s own.
        </p>
      ) : null}
      {result.replicaJudged > 0n ? (
        <p>
          <span className="font-medium">{String(result.replicaJudged)}</span> dry runs were judged on facts from a copy where the action requires the
          system of record, of which {String(result.replicaAllowed)} allowed. Live, they would have waited for a person.
        </p>
      ) : null}
    </section>
  );
}

/**
 * What the figures of a try rest on where a rolling window judged a
 * proposal: an "at most" of the draft, or its action's cap per key
 * (docs/design-limits-per-key.md, 8).
 */
function WindowedNote({ result, everyAgent }: { result: TryMandateResponse; everyAgent: boolean }) {
  if (result.windowed <= 0n) return null;
  return (
    <p>
      <span className="font-medium">{String(result.windowed)}</span> {result.windowed === 1n ? "was" : "were"} judged against a rolling window. A window
      counts each proposal when it was made, so a replay counts when it was replayed, and the counts start empty where the try starts
      {everyAgent ? "." : "; with one agent named, what other agents had carried out for a key is not counted."}
    </p>
  );
}

/** What a draft would have done to the record (docs/design-trying.md). */
function TryResults({
  result,
  everyAgent,
  windowed,
  everyAttempt,
}: {
  result: TryMandateResponse;
  everyAgent: boolean;
  windowed: boolean;
  everyAttempt: boolean;
}) {
  if (result.judged === 0n) {
    return (
      <div className="flex flex-col gap-2 text-[13px]">
        <p className="text-muted">
          {result.earlierAttempts > 0n
            ? "Nothing was judged: every proposal of these actions made" +
              (windowed ? " in that time" : "") +
              ` was an earlier attempt at a case ${everyAgent ? "its agent" : "the agent"} tried again later, so it was set aside.`
            : `No proposal of these actions by ${everyAgent ? "any agent" : "this agent"} was made${windowed ? " in that time" : " yet"}, so there is nothing to try it on.`}
        </p>
        <EarlierAttempts result={result} everyAgent={everyAgent} />
        <NoActions result={result} everyAgent={everyAgent} />
      </div>
    );
  }
  return (
    <div className="flex flex-col gap-4 text-[13px]">
      <p>
        Of {countOf(result.judged, "proposal", "proposals")} made, it would have allowed <span className="font-medium">{String(result.allowed)}</span>{" "}
        and left <span className="font-medium">{String(result.left)}</span> to a person.
      </p>
      <table className="w-full max-w-md text-[12.5px]">
        <caption className="sr-only">What it would have done, by the verdict people gave</caption>
        <thead>
          <tr className="text-muted">
            <td />
            <th scope="col" className="pl-3 text-right font-normal">Approved</th>
            <th scope="col" className="pl-3 text-right font-normal">Edited</th>
            <th scope="col" className="pl-3 text-right font-normal">Rejected</th>
            <th scope="col" className="pl-3 text-right font-normal">No verdict</th>
          </tr>
        </thead>
        <tbody>
          <CountsRow name="Allowed" counts={result.allowedByVerdict} />
          <CountsRow name="Left to a person" counts={result.leftByVerdict} />
        </tbody>
      </table>
      {result.leftByReason.length ? (
        <section>
          <h4 className="text-[13px] font-medium">Why it would have left them to a person</h4>
          <ReasonList reasons={result.leftByReason} />
        </section>
      ) : null}
      <TriedList
        title="Allowed, and a person rejected or edited"
        total={result.objectedCount}
        list={result.objected}
        empty="None: everything it would have allowed, people approved as proposed or never judged."
      />
      <div>
        <TriedList
          title="Left to a person, and a person approved as proposed"
          total={result.passedCount}
          list={result.passed}
          empty="None."
        />
        {result.passedByReason.length ? <ReasonList reasons={result.passedByReason} /> : null}
      </div>
      <Terms result={result} />
      <EarlierAttempts result={result} everyAgent={everyAgent} />
      <NoActions result={result} everyAgent={everyAgent} />
      <FactsCounts result={result} />
      <WindowedNote result={result} everyAgent={everyAgent} />
      <p className="text-[12px] text-muted">
        A condition reads the payload as the agent wrote it, so these figures rest on the agent&apos;s claims, except that where an action has a
        checker, a claim paired with a fact is judged against the facts checked when the proposal was made. Each
        proposal is judged as if this mandate had been granted when it was made, and been the only one, with the actions as they are now.
        {everyAttempt ? " Every attempt at a case is judged." : " Where the agent named the case it answered, only its latest attempt at each case in this time is judged."}{" "}
        Dry runs count against the budget as though they had been live. It is not what would have happened, and an approval only shows that nobody
        objected.
      </p>
    </div>
  );
}

// The address that opens the grant on a mandate's terms, to change it: the
// grant replaces it (GrantMandateRequest.replaces).
function changeLink(mandate: Mandate) {
  return `/mandates?${new URLSearchParams({
    grant: "1",
    agent: mandate.agentId || "*",
    action: mandate.actions.join(","),
    risk: mandate.maxRisk,
    budget: String(mandate.budgetCount),
    condition: mandate.condition,
    department: mandate.department,
    // Its "at most" too: a replacement without them would allow more.
    at_most: atMostParam(mandate.atMost),
    policy: mandate.policyRef,
    replaces: mandate.id,
  })}`;
}

// What a mandate's actions read as in a sentence: a pattern as the family
// it covers.
function actionsText(actions: string[]) {
  return actions.map((a) => (a === "*" ? "every action" : a.endsWith(".*") ? `any ${a.slice(0, -2)} action` : a)).join(", ");
}

// The first day of next month, UTC, when every budget starts again.
function nextMonth(now: Date) {
  return new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth() + 1, 1));
}

function MandateRow({
  mandate,
  linked,
  agentName,
  agentRevoked,
  canRevoke,
  onChanged,
}: {
  mandate: Mandate;
  /** Whether a link opened the page on this mandate. */
  linked: boolean;
  agentName: string;
  agentRevoked: boolean;
  canRevoke: boolean;
  onChanged: () => void;
}) {
  const [confirming, setConfirming] = React.useState(false);
  const revokeTrigger = useFocusBack(confirming);
  const revoke = useMutation({
    mutationFn: () => api.mandates.revokeMandate({ id: mandate.id }),
    onSuccess: () => {
      toast.success("Mandate revoked");
      onChanged();
      // The row goes from the list: focus goes to the list's heading, not
      // to the top of the page.
      document.getElementById("mandates-count")?.focus();
    },
    onError: (error) => toast.error("Could not revoke", { description: errorText(error) }),
  });
  // Its examples, changed in place by an owner: the mandate stays, and its
  // budget and "at most" keep counting (docs/design-try-second-round.md, 6).
  const [editingExamples, setEditingExamples] = React.useState(false);
  const examplesTrigger = useFocusBack(editingExamples);
  const [exampleDraft, setExampleDraft] = React.useState<ExampleRow[]>([]);
  const draftNamesAction = namesItsAction(mandate.actions);
  const draftComplete = exampleDraft.every((r) => !exampleProblem(r, exampleDraft, draftNamesAction));
  const saveExamples = useMutation({
    mutationFn: () => api.mandates.setMandateExamples({ id: mandate.id, examples: exampleDraft.map((r) => exampleOf(r)) }),
    onSuccess: () => {
      toast.success("Examples saved", { description: `${mandate.policyRef} is the same mandate, and its budget keeps counting.` });
      onChanged();
      setEditingExamples(false);
    },
  });
  const spent = Number(mandate.spentCount);
  const budget = Number(mandate.budgetCount);
  const share = budget ? Math.min(100, Math.round((spent / budget) * 100)) : 0;
  // The clock is read once per mount: a mandate that expires while the page is open shows on the next refresh.
  const [now] = React.useState(() => new Date());
  const until = mandate.validUntil ? timestampDate(mandate.validUntil) : null;
  const expired = !!until && until < now;
  // A revoked agent can no longer propose, so its mandates can no longer
  // apply, though the server still lists them as not revoked and not expired.
  const ended = !!mandate.revokedAt || expired || agentRevoked;
  const daysLeft = until ? Math.max(0, Math.ceil((until.getTime() - now.getTime()) / 86_400_000)) : 0;
  const spentOut = !ended && budget > 0 && spent >= budget;
  // An "at most" whose window is full now: what the mandate covers waits,
  // as with a spent budget, until the window has room.
  const windowFull = !ended && mandate.atMost.some((a, i) => mandate.spentWithin[i] !== undefined && mandate.spentWithin[i] >= a.count);
  // Examples an action defined since, made stricter, no longer holds:
  // judged when the mandate is read, while it is in force.
  const notHolding = ended ? [] : mandate.exampleResults.filter((r) => !r.holds);
  return (
    <li id={`mandate-${mandate.id}`} className={cn("scroll-mt-4 border-t border-border px-5 py-4 first:border-t-0", linked && "bg-selected")} aria-current={linked || undefined}>
      <div className="flex flex-wrap items-start gap-x-3 gap-y-2">
        <div className="min-w-0 basis-full sm:basis-0 sm:flex-1">
          <div className="flex flex-wrap items-center gap-2">
            {/* The policy it rests on names it: it is what a decision cites. */}
            <h3 className="font-medium">{mandate.policyRef}</h3>
            {mandate.revokedAt ? (
              <Badge tone="neutral">revoked</Badge>
            ) : expired ? (
              <Badge tone="neutral">expired</Badge>
            ) : agentRevoked ? (
              <Badge tone="neutral">agent revoked</Badge>
            ) : spentOut ? (
              <Badge tone="danger">budget spent</Badge>
            ) : windowFull ? (
              <Badge tone="warning">at most reached</Badge>
            ) : (
              <Badge tone="success">in force</Badge>
            )}
            {notHolding.length > 0 ? <Badge tone="warning">an example no longer holds</Badge> : null}
            {mandate.department ? <Badge tone="neutral">{mandate.department}</Badge> : null}
          </div>
          {/* What it does, as one sentence: who, what, how far, on what. */}
          <p className="mt-1 text-[14px] leading-relaxed">
            <span className="font-medium">{agentName}</span> {ended ? "could have" : "may have"}{" "}
            <span className="font-mono text-[12.5px]">{actionsText(mandate.actions)}</span> carried out without a person, up to{" "}
            <span className="font-medium">{riskLabel[mandate.maxRisk]?.toLowerCase()} risk</span>
            {atMostClause(mandate.atMost)}
            {mandate.condition ? (
              <>
                , only when <code className="font-mono text-[12.5px]">{mandate.condition}</code>
              </>
            ) : (
              <>, whatever the payload says</>
            )}
            .
          </p>
        </div>
        {canRevoke && !ended ? (
          <div className="flex gap-2 sm:shrink-0">
            {confirming ? null : (
              <Button variant="secondary" size="sm" asChild>
                <Link to={changeLink(mandate)} aria-label={`Change ${mandate.policyRef}`}>
                  Change
                </Link>
              </Button>
            )}
            {confirming ? (
              <>
                {/* Cancel takes the trigger's place, so the click that armed this never lands on the danger button. */}
                <Button variant="danger" size="sm" onClick={singleClick(() => revoke.mutate())} loading={revoke.isPending}>
                  Revoke now
                </Button>
                <Button variant="ghost" size="sm" autoFocus onClick={() => setConfirming(false)}>
                  Cancel
                </Button>
              </>
            ) : (
              <Button variant="ghost" size="sm" ref={revokeTrigger()} onClick={() => setConfirming(true)}>
                Revoke
              </Button>
            )}
          </div>
        ) : null}
      </div>
      {confirming ? (
        <p className="mt-2 text-[13px] text-danger-ink" role="status">
          Revoking takes effect at once: {agentName}&rsquo;s {mandate.actions.join(", ")} wait for a person from now on, unless another mandate allows
          them. What it allowed stays in the record.
        </p>
      ) : null}
      <dl className="mt-3 grid gap-x-6 gap-y-2 text-[13px] sm:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        <div className="min-w-0">
          <dt className="text-[12px] text-muted">{ended ? "Budget" : "Budget this month"}</dt>
          <dd className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1">
            <div className="h-1.5 min-w-16 flex-1 overflow-hidden rounded-full bg-border-strong" role="progressbar" aria-valuenow={share} aria-valuemin={0} aria-valuemax={100} aria-label="Budget used this month">
              <div className={share >= 100 ? "h-full bg-danger" : share >= 80 ? "h-full bg-warning" : "h-full bg-success"} style={{ width: `${share}%` }} />
            </div>
            <span className="shrink-0 font-mono text-[12px] tabular-nums text-muted">
              {/* The label says it is executions this month; the figure stays short. */}
              {ended ? `${spent} of ${budget} used, before it ended` : `${spent} of ${budget} used · ${spent >= budget ? "none" : budget - spent} left`}
            </span>
          </dd>
        </div>
        <div>
          <dt className="text-[12px] text-muted">Valid</dt>
          <dd className="mt-1">
            {formatDate(mandate.validFrom)} to {formatDate(mandate.validUntil)}
            {!ended ? <span className="text-muted"> · {countOf(daysLeft, "day", "days")} left</span> : null}
          </dd>
        </div>
        {/* How much of each "at most" is used within its window now, beside the budget's use. */}
        {!ended && mandate.atMost.length > 0 ? (
          <div className="min-w-0 sm:col-span-2">
            <dt className="text-[12px] text-muted">At most, within the window up to now</dt>
            <dd className="mt-1">
              <ul className="flex flex-col gap-0.5 font-mono text-[12px] tabular-nums text-muted">
                {mandate.atMost.map((a, i) => (
                  <li key={i}>{atMostUseText(a, mandate.spentWithin[i])}</li>
                ))}
              </ul>
            </dd>
          </div>
        ) : null}
      </dl>
      {windowFull && !spentOut ? (
        <p className="mt-2 text-[13px] text-muted">
          An &ldquo;at most&rdquo; is used up, so what it covers waits for a person until its window has room again. Room comes back as the window moves
          on, not at the start of a month.
        </p>
      ) : null}
      {spentOut ? (
        <p className="mt-2 text-[13px]">
          <span className="text-muted">
            What it covers waits for a person until the budget starts again on {formatDate(timestampFromDate(nextMonth(now)))}.
          </span>
          {canRevoke ? (
            <>
              <span className="text-muted"> To allow more before then, </span>
              <Link to={changeLink(mandate)} className="inline-flex min-h-10 items-center font-medium underline underline-offset-2 sm:min-h-0">
                change it
              </Link>
              <span className="text-muted">: the replacement&rsquo;s budget counts from zero.</span>
            </>
          ) : null}
        </p>
      ) : null}
      {notHolding.length > 0 ? (
        <p className="mt-2 text-[13px] text-warning-ink">
          {mandate.policyRef} has {notHolding.length === 1 ? "an example that no longer holds" : `${notHolding.length} examples that no longer hold`}. An
          action it covers was defined again since, and is stricter now than when the examples were written: most often, a payload an example
          says it must allow now waits for a person. Change the example or the mandate, or define the action as it was.
        </p>
      ) : null}
      {editingExamples ? (
        <div className="mt-3 flex flex-col gap-3 rounded-[var(--radius-control)] border border-border p-3">
          <div>
            <p className="text-[13px] font-medium">Examples of {mandate.policyRef}</p>
            <p className="text-[12.5px] text-muted">
              Changing the examples keeps this mandate: what it allows does not change, and its budget and its &ldquo;at most&rdquo; keep counting. The
              new set must hold.
            </p>
          </div>
          <ExamplesEditor
            rows={exampleDraft}
            onChange={(next) => {
              setExampleDraft(next);
              if (saveExamples.isError) saveExamples.reset();
            }}
            terms={{ agentId: mandate.agentId, patterns: mandate.actions, maxRisk: mandate.maxRisk, condition: mandate.condition }}
            idPrefix={`examples-${mandate.id}`}
            focusFirst
          />
          {saveExamples.isError ? (
            <p role="alert" className="text-[12.5px] text-danger-ink">
              {isExampleRefusal(errorText(saveExamples.error)) ? refusalDetail(errorText(saveExamples.error)) : errorText(saveExamples.error)}
            </p>
          ) : null}
          <div className="flex flex-wrap items-center justify-end gap-2">
            {!draftComplete ? <p className="mr-auto text-[12.5px] text-muted">Finish or remove the example that is not complete.</p> : null}
            <Button type="button" variant="ghost" onClick={() => setEditingExamples(false)}>
              Cancel
            </Button>
            <Button type="button" loading={saveExamples.isPending} disabled={!draftComplete} onClick={() => saveExamples.mutate()}>
              Save the examples
            </Button>
          </div>
        </div>
      ) : mandate.examples.length > 0 ? (
        <details className="mt-3" open={notHolding.length > 0}>
          <summary className="inline-flex min-h-10 cursor-pointer items-center text-[12.5px] text-muted sm:min-h-0">
            Examples · {mandate.examples.length}
            {notHolding.length > 0 ? `, ${notHolding.length} no longer ${notHolding.length === 1 ? "holds" : "hold"}` : ""}
          </summary>
          <div className="mt-2">
            <ExampleList examples={mandate.examples} results={ended ? [] : mandate.exampleResults} />
          </div>
          {ended ? <p className="mt-1 text-[12px] text-muted">Not judged: the mandate is no longer in force.</p> : null}
        </details>
      ) : null}
      <div className="mt-2 flex flex-wrap items-center gap-x-4 text-[12.5px]">
        <Link to={`/inbox?view=history&mandate=${mandate.id}`} className="inline-flex min-h-10 items-center underline underline-offset-2 sm:min-h-0">
          What it allowed
        </Link>
        {canRevoke && !ended && !editingExamples ? (
          <Button
            variant="ghost"
            size="sm"
            ref={examplesTrigger()}
            onClick={() => {
              setExampleDraft(mandate.examples.length ? exampleRows(mandate.examples, prettyJson) : [exampleRow()]);
              saveExamples.reset();
              setEditingExamples(true);
            }}
          >
            {mandate.examples.length ? "Edit the examples" : "Add examples"}
          </Button>
        ) : null}
      </div>
    </li>
  );
}

export function MandatesPage() {
  const session = useSession();
  const queryClient = useQueryClient();
  // A link to one mandate (#mandate-<id>, from a decision) shows the ended
  // ones too, since the mandate it names may have ended since.
  const [includeEnded, setIncludeEnded] = React.useState(() => window.location.hash.startsWith("#mandate-"));
  const list0 = useQuery({ queryKey: ["mandates", includeEnded], queryFn: () => api.mandates.listMandates({ includeEnded }) });
  // The mandate a link names, marked, and scrolled to once its row is there.
  const { hash } = useLocation();
  // /mandates?grant=1&agent=…&action=…&risk=…: a grant to start from;
  // try=1 instead, the same terms to try, for anyone of the tenant.
  const [params, setParams] = useSearchParams();
  const linkStart: GrantStart | undefined =
    (params.get("grant") || params.get("try")) && params.get("agent") && params.get("action")
      ? {
          agentId: params.get("agent")!,
          actions: params.get("action")!.split(","),
          risk: params.get("risk") ?? "low",
          budget: params.get("budget") ?? undefined,
          condition: params.get("condition") ?? undefined,
          department: params.get("department") ?? undefined,
          atMost: params.get("at_most") ?? undefined,
          policy: params.get("policy") ?? undefined,
          replaces: params.get("replaces") ?? undefined,
        }
      : undefined;
  const tryStart = linkStart && params.get("try") ? linkStart : undefined;
  const grantStart = linkStart && !tryStart ? linkStart : undefined;
  // Each dialog ends only its own kind of link: closing the grant dialog
  // leaves a try link's dialog open.
  const endTryLink = () => tryStart && setParams(new URLSearchParams(), { replace: true });
  const endGrantLink = () => grantStart && setParams(new URLSearchParams(), { replace: true });
  const linked = hash.startsWith("#mandate-") ? hash.slice("#mandate-".length) : "";
  const scrolled = React.useRef("");
  React.useEffect(() => {
    if (!linked || scrolled.current === linked || !list0.data) return;
    const row = document.getElementById(`mandate-${linked}`);
    if (!row) return;
    row.scrollIntoView({ block: "center" });
    scrolled.current = linked;
  }, [linked, list0.data]);
  const mandates = list0;
  const agents = useQuery({ queryKey: ["agents"], queryFn: () => api.agents.listAgents({}) });
  const names = agentLabels(agents.data?.agents ?? []);
  const revokedAgents = new Set((agents.data?.agents ?? []).filter((a) => !!a.revokedAt).map((a) => a.id));
  const refresh = () => {
    queryClient.invalidateQueries({ queryKey: ["mandates"] });
    queryClient.invalidateQueries({ queryKey: ["chain"] });
  };
  const list = mandates.data?.mandates ?? [];
  return (
    <div>
      <PageHeader
        eyebrow={
          <>
            <ScrollText className="size-3.5" /> Standing permissions
          </>
        }
        title="Mandates"
      >
        <label className="mr-2 flex min-h-10 items-center gap-2 text-[13px] text-muted">
          <input type="checkbox" checked={includeEnded} onChange={(e) => setIncludeEnded(e.target.checked)} /> Show ended
        </label>
        {session.isOwner ? (
          <>
            {/* A try link opens a try for an owner too, without a second button: the mandate it names may be in force already. */}
            {tryStart ? <GrantDialog onDone={refresh} tryOnly trigger={false} start={tryStart} onClosed={endTryLink} /> : null}
            <GrantDialog onDone={refresh} start={grantStart} onClosed={endGrantLink} />
          </>
        ) : (
          <GrantDialog onDone={refresh} tryOnly start={tryStart} onClosed={endTryLink} />
        )}
      </PageHeader>
      <div className="max-w-5xl px-6 py-6 lg:px-8">
        <p className="mb-6 max-w-2xl text-[15px] leading-relaxed text-foreground/85">
          A mandate lets an agent have actions carried out without a person, within the limits it states. Whatever no mandate allows waits in the
          inbox. To change a mandate, use <span className="font-medium">Change</span>: a new one with your terms takes its place in one step. Its
          examples are changed in place, and keep the mandate and its budget.
          {session.isOwner ? "" : " You are a reviewer here; owners grant, change and revoke mandates."}
        </p>
        {mandates.isError && mandates.data ? <StaleNote error={mandates.error} className="mb-2" /> : null}
        {mandates.isPending ? (
          <Skeleton className="h-32" />
        ) : !mandates.data ? (
          <ErrorState error={mandates.error} onRetry={() => mandates.refetch()} />
        ) : list.length === 0 ? (
          <EmptyState icon={<ScrollText />} title="No mandates">
            Without a mandate every proposal waits for a person. {session.isOwner ? "Grant one above." : "An owner grants them."}
          </EmptyState>
        ) : (
          <Card>
            <h2 id="mandates-count" tabIndex={-1} className="label-mono border-b border-border px-5 py-2.5 text-[11px] text-muted outline-none">
              {list.length} {list.length === 1 ? "mandate" : "mandates"}
              {includeEnded ? ", ended ones included" : " in force"}
            </h2>
            <ul>
              {list.map((m) => (
                <MandateRow
                  key={m.id}
                  mandate={m}
                  linked={m.id === linked}
                  agentName={m.agentId ? (names.get(m.agentId) ?? shortId(m.agentId)) : "Every agent"}
                  agentRevoked={!!m.agentId && revokedAgents.has(m.agentId)}
                  canRevoke={session.isOwner}
                  onChanged={refresh}
                />
              ))}
            </ul>
          </Card>
        )}
      </div>
    </div>
  );
}
