import { timestampDate, timestampFromDate } from "@bufbuild/protobuf/wkt";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { FlaskConical, Plus, ScrollText } from "lucide-react";
import * as React from "react";
import { Link } from "react-router";
import { toast } from "sonner";
import { PageHeader } from "@/components/layout/AppShell";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogTrigger } from "@/components/ui/dialog";
import { Badge, Card, EmptyState, ErrorState, Field, Input, Skeleton, StaleNote, Textarea } from "@/components/ui/primitives";
import { Select } from "@/components/ui/select";
import type { Mandate, TriedProposal, TryCounts, TryMandateResponse, TryReason } from "@/gen/mandate/v1/mandates_pb";
import { api } from "@/lib/api";
import { errorText } from "@/lib/errors";
import { singleClick, useFocusBack } from "@/lib/utils";
import { countOf, durationLabel, executions, formatDate, reasonLabel, riskLabel, riskTone, shortId } from "@/lib/format";
import { useSession } from "@/lib/session";

/** Whether a mandate pattern covers an action key: the server's rule. */
function covers(pattern: string, key: string) {
  if (pattern === "*" || pattern === key) return true;
  return pattern.endsWith(".*") && key.startsWith(pattern.slice(0, -1));
}

/**
 * The grant form, or for a reviewer the same terms without the grant: both
 * try the draft against the proposals already made before anything is
 * granted.
 */
function GrantDialog({ onDone, tryOnly = false }: { onDone: () => void; tryOnly?: boolean }) {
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
  const [since, setSince] = React.useState("");
  const [until, setUntil] = React.useState("");
  // The last try, with the terms it was for: shown only while they still are.
  const [tried, setTried] = React.useState<{ terms: string; result: TryMandateResponse } | null>(null);
  // Counts the dialog's openings and closings, so an answer that arrives
  // after the dialog was closed, or opened again, is never shown.
  const opening = React.useRef(0);
  // The terms the person said they are accountable for; ticked only while
  // the terms are still those.
  const [accountableFor, setAccountableFor] = React.useState<string | null>(null);

  // Every opening starts empty: a grant cancelled half way never comes
  // back with its actions still ticked.
  const onOpenChange = (next: boolean) => {
    opening.current += 1;
    if (next) {
      tryDraft.reset();
      setAgentId("");
      setPicked([]);
      setPattern("");
      setMaxRisk("low");
      setBudget("100");
      setPolicy("");
      setDays("90");
      setDepartment("");
      setCondition("");
      setSince("");
      setUntil("");
      setTried(null);
      setAccountableFor(null);
    }
    setOpen(next);
  };

  // "I am accountable" is for the terms as they were when it was ticked;
  // any change to them asks for it again.
  const terms = [agentId, picked.join(","), pattern, maxRisk, budget, policy, days, condition.trim()].join("|");
  const accountable = accountableFor === terms;

  const patterns = picked.concat(pattern.split(",").map((e) => e.trim()).filter(Boolean));
  const defined = actions.data?.actions ?? [];
  const rank: Record<string, number> = { low: 0, medium: 1, high: 2 };
  // What the mandate will really let through: covered, delegable, and within the risk.
  const covered = defined.filter((a) => patterns.some((p) => covers(p, a.key)));
  const effective = covered.filter((a) => a.mayExecute && rank[a.risk] <= rank[maxRisk]);
  const agentName = agentId === "*" ? "Every agent of the tenant" : ((agents.data?.agents ?? []).find((a) => a.id === agentId)?.name ?? "");
  // The preview speaks for what is defined today, so it and the grant wait
  // for both lists: an empty list while loading, or after a failed load,
  // would read as "nothing is defined".
  const loaded = !!actions.data && !!agents.data;
  // A budget is a whole number of executions: BigInt refuses anything else.
  const budgetValid = Number.isInteger(Number(budget)) && Number(budget) > 0;
  const ready = loaded && !!agentId && patterns.length > 0 && !!policy.trim() && budgetValid && accountable;
  // A try needs only the terms that decide something.
  const canTry = loaded && !!agentId && patterns.length > 0 && budgetValid;
  const tryTerms = [agentId, patterns.join(","), maxRisk, budget, condition.trim(), since, until].join("|");

  // The request and its terms are taken when Try is clicked, and travel with
  // the mutation: a term changed while it runs never relabels its answer.
  const tryDraft = useMutation({
    mutationFn: ({ request }: { terms: string; opening: number; request: Parameters<typeof api.mandates.tryMandate>[0] }) =>
      api.mandates.tryMandate(request),
    onSuccess: (result, { terms, opening: openedAt }) => {
      if (openedAt === opening.current) setTried({ terms, result });
    },
    onError: (error) => {
      if (!isConditionError(errorText(error))) toast.error("Could not try it", { description: errorText(error) });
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
        // Days are UTC days, as the budget's months are and as the command
        // line reads them: from the start of since, up to the start of until.
        since: since ? timestampFromDate(new Date(`${since}T00:00:00Z`)) : undefined,
        until: until ? timestampFromDate(new Date(`${until}T00:00:00Z`)) : undefined,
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
        anyway,
      }),
    onSuccess: (response) => {
      // What did not stop the grant is said with it.
      toast.success("Mandate granted", response.notes.length ? { description: response.notes.join(" ") } : undefined);
      setOpen(false);
      setAccountableFor(null);
      onDone();
    },
    onError: (error) => {
      const text = errorText(error);
      if (!isConditionError(text) && !isGrantProblem(text)) toast.error("Could not grant", { description: text });
    },
  });
  // A grant that would not allow what it seems to is shown above the
  // button, with the choice to grant it anyway.
  const isGrantProblem = (text: string) => text.startsWith("this mandate would not do what it seems to");
  // A refusal of the condition is shown at the field, where it can be fixed:
  // only when there is one, and the server's message is about it.
  const isConditionError = (text: string) => !!condition.trim() && /\bcondition\b/i.test(text) && !isGrantProblem(text);
  // Only the refusal of whichever ran last: an older one never stands beside
  // a newer answer.
  const latest = grant.submittedAt >= tryDraft.submittedAt ? grant : tryDraft;
  const refusal = latest.isError ? errorText(latest.error) : "";
  const conditionError = isConditionError(refusal) ? refusal : "";
  // "Grant it anyway" stands only beside the terms that were checked: an
  // edit since asks again, with a plain Grant.
  const grantProblem = latest === grant && isGrantProblem(refusal) && grant.variables?.terms === terms ? refusal : "";
  const agentOptions = (agents.data?.agents ?? [])
    .filter((a) => !a.revokedAt)
    .map((a) => ({ value: a.id, label: a.name }))
    .concat([{ value: "*", label: "Every agent of the tenant" }]);
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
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
      <DialogContent
        className="w-[min(820px,calc(100vw-32px))]"
        title={tryOnly ? "Try a mandate" : "Grant a mandate"}
        description={
          tryOnly
            ? "See what a mandate would have done to the proposals already made, and how that compares with what people decided. Nothing is granted."
            : "A mandate lets an agent have actions carried out without anyone looking, within the limits you set here."
        }
      >
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (tryOnly) runTry();
            else if (ready) grant.mutate({ anyway: false, terms });
          }}
        >
          <div className="grid gap-x-6 gap-y-4 md:grid-cols-2">
            <div className="flex flex-col gap-4">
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
            <legend className="mb-1.5 text-[13px] font-medium">Actions</legend>
            {!actions.data ? (
              actions.isError ? (
                <ErrorState className="py-4" title="Could not load the actions" error={actions.error} onRetry={() => actions.refetch()} />
              ) : (
                <Skeleton className="h-20" />
              )
            ) : defined.length === 0 ? (
              <p className="text-[13px] text-muted">No actions are defined yet. Define one under Agents & actions first.</p>
            ) : (
              <ul className="flex flex-col gap-1.5">
                {defined.map((a) => {
                  const never = !a.mayExecute || a.risk === "high";
                  return (
                    <li key={a.key}>
                      <label className={never ? "flex items-center gap-2 text-[13.5px] text-muted" : "flex items-center gap-2 text-[13.5px]"}>
                        <input
                          type="checkbox"
                          disabled={never}
                          checked={picked.includes(a.key)}
                          onChange={(e) => setPicked(e.target.checked ? picked.concat(a.key) : picked.filter((k) => k !== a.key))}
                        />
                        <span className="font-mono text-[12.5px]">{a.key}</span>
                        <Badge tone={riskTone[a.risk] ?? "neutral"}>{riskLabel[a.risk]}</Badge>
                        <span className="text-muted">{never ? "always waits for a person" : `waits up to ${durationLabel(a.waitSeconds)} for a person otherwise`}</span>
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
            <div className="flex flex-col gap-4">
          <div className="grid grid-cols-2 gap-4">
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
            <Field label="Budget, executions per month" htmlFor="budget" hint="Once this many have run this month, further proposals wait for a person.">
              <Input id="budget" type="number" min={1} step={1} value={budget} onChange={(e) => setBudget(e.target.value)} aria-invalid={!!budget && !budgetValid} aria-describedby={budget && !budgetValid ? "budget-error" : undefined} />
              {budget && !budgetValid ? (
                <p id="budget-error" className="mt-1 text-[12px] text-danger-ink">
                  A whole number of executions, 1 or more.
                </p>
              ) : null}
            </Field>
          </div>
          {tryOnly ? null : (
            <>
          <Field label="Policy reference" htmlFor="policy" hint="The document this mandate rests on, such as AI-POLICY-2026-01 §4. Recorded with every decision; the document itself is not stored or checked.">
            <Input id="policy" value={policy} onChange={(e) => setPolicy(e.target.value)} />
          </Field>
          <div className="grid grid-cols-2 gap-4">
            <Field label="Valid for, days" htmlFor="days">
              <Input id="days" type="number" min={1} max={366} value={days} onChange={(e) => setDays(e.target.value)} />
            </Field>
            <Field label="Department" htmlFor="department" hint="A label for finding things. It limits nothing yet.">
              <Input id="department" value={department} onChange={(e) => setDepartment(e.target.value)} placeholder="optional" />
            </Field>
          </div>
            </>
          )}
            </div>
          </div>
          <Field
            label="Condition on the payload, optional"
            htmlFor="condition"
            hint={
              'Narrows the mandate to proposals whose payload meets it, such as payload.amount <= 500 && payload.currency in ["EUR", "SEK"]. ' +
              "Fields are compared with values (== != < <= > >= in) and combined with && || !. Where an action has a checker, facts.field reads what " +
              "the system holds, such as facts.amount_paid <= 50. The database checks it again on every use."
            }
          >
            <Textarea
              id="condition"
              value={condition}
              onChange={(e) => {
                setCondition(e.target.value);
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
          ) : null}
          <Card className="flex flex-col gap-3 p-4">
            <div className="flex flex-wrap items-end gap-3">
              <div className="min-w-0 flex-1">
                <p className="text-[13.5px] font-medium">Try it against the record</p>
                <p className="text-[12.5px] text-muted">
                  What these terms would have done to the proposals made so far, set against what people decided. Nothing is granted or written.
                </p>
              </div>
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
            {!canTry && loaded ? (
              <p className="text-[12.5px] text-muted">To try, choose an agent, at least one action and a whole budget.</p>
            ) : null}
            <div role="status" aria-live="polite">
              {tried && tried.terms === tryTerms ? (
                <TryResults result={tried.result} everyAgent={agentId === "*"} windowed={!!since || !!until} />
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
                <span className="font-medium">without anyone looking</span>, up to {maxRisk} risk and {executions(Number(budget) || 0)} a month, for {countOf(Number(days) || 0, "day", "days")}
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
          <div className="flex justify-end gap-2">
            <Button type="button" variant="ghost" onClick={() => setOpen(false)}>
              {tryOnly ? "Close" : "Cancel"}
            </Button>
            {tryOnly ? null : (
              <Button type="submit" loading={grant.isPending} disabled={!ready}>
                Grant mandate
              </Button>
            )}
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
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
              <span className="font-mono">{p.action}</span>
              {/* A new tab, so the draft and its results stay where they are. */}
              <Link to={`/inbox/${p.id}`} target="_blank" rel="noopener noreferrer" className="min-w-0 flex-1 truncate text-accent underline-offset-4 hover:underline">
                {p.title}
              </Link>
              {p.dryRun ? <Badge tone="neutral">dry run</Badge> : null}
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

function Missed({ count }: { count: bigint }) {
  if (count === 0n) return null;
  return (
    <p>
      <span className="font-medium">{String(count)}</span> {count === 1n ? "time" : "times"} the agent proposed nothing where a person said it should
      have proposed one of these actions. No mandate can allow what was never proposed.
    </p>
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

/** What a draft would have done to the record (docs/design-trying.md). */
function TryResults({ result, everyAgent, windowed }: { result: TryMandateResponse; everyAgent: boolean; windowed: boolean }) {
  if (result.judged === 0n) {
    return (
      <div className="flex flex-col gap-2 text-[13px]">
        <p className="text-muted">
          No proposal of these actions by {everyAgent ? "any agent" : "this agent"} was made{windowed ? " in that time" : " yet"}, so there is nothing to try it on.
        </p>
        <Missed count={result.missed} />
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
      <Missed count={result.missed} />
      <FactsCounts result={result} />
      <p className="text-[12px] text-muted">
        A condition reads the payload as the agent wrote it, so these figures rest on the agent&apos;s claims, except that where an action has a
        checker, a claim paired with a fact is judged against the facts checked when the proposal was made. Each
        proposal is judged as if this mandate had been granted when it was made, and been the only one, with the actions as they are now. Dry runs
        count against the budget as though they had been live. It is not what would have happened, and an approval only shows that nobody objected.
      </p>
    </div>
  );
}

function MandateRow({
  mandate,
  agentName,
  agentRevoked,
  canRevoke,
  onChanged,
}: {
  mandate: Mandate;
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
    },
    onError: (error) => toast.error("Could not revoke", { description: errorText(error) }),
  });
  const spent = Number(mandate.spentCount);
  const budget = Number(mandate.budgetCount);
  const share = budget ? Math.min(100, Math.round((spent / budget) * 100)) : 0;
  // The clock is read once per mount: a mandate that expires while the page is open shows on the next refresh.
  const [now] = React.useState(() => new Date());
  const expired = !!mandate.validUntil && timestampDate(mandate.validUntil) < now;
  // A revoked agent can no longer propose, so its mandates can no longer
  // apply, though the server still lists them as not revoked and not expired.
  const ended = !!mandate.revokedAt || expired || agentRevoked;
  return (
    <li className="border-t border-border px-5 py-4 first:border-t-0">
      <div className="flex flex-wrap items-center gap-2">
        <p className="font-medium">{agentName}</p>
        <span className="font-mono text-[12px] text-accent">{mandate.actions.join(", ")}</span>
        <Badge tone={mandate.maxRisk === "medium" ? "warning" : "success"}>up to {riskLabel[mandate.maxRisk]?.toLowerCase()} risk</Badge>
        {mandate.department ? <Badge tone="neutral">{mandate.department}</Badge> : null}
        {mandate.revokedAt ? (
          <Badge tone="neutral">revoked</Badge>
        ) : expired ? (
          <Badge tone="neutral">expired</Badge>
        ) : agentRevoked ? (
          <Badge tone="neutral">agent revoked</Badge>
        ) : null}
        {canRevoke && !ended ? (
          <div className="ml-auto flex gap-2">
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
              <Button variant="secondary" size="sm" ref={revokeTrigger()} onClick={() => setConfirming(true)}>
                Revoke
              </Button>
            )}
          </div>
        ) : null}
      </div>
      {mandate.condition ? (
        <p className="mt-1 text-[13px]">
          <span className="text-muted">Only when </span>
          <code className="font-mono text-[12px]">{mandate.condition}</code>
        </p>
      ) : null}
      <p className="mt-1 text-[12.5px] text-muted">
        Policy {mandate.policyRef} · valid {formatDate(mandate.validFrom)} to {formatDate(mandate.validUntil)} · {shortId(mandate.id)}
      </p>
      <div className="mt-2 flex items-center gap-3">
        <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-sunken" role="progressbar" aria-valuenow={share} aria-valuemin={0} aria-valuemax={100} aria-label="Budget used this month">
          <div className={share >= 100 ? "h-full bg-danger" : share >= 80 ? "h-full bg-warning" : "h-full bg-success"} style={{ width: `${share}%` }} />
        </div>
        <span className="font-mono text-[12px] text-muted">
          {spent} / {executions(budget)} this month
        </span>
      </div>
    </li>
  );
}

export function MandatesPage() {
  const session = useSession();
  const queryClient = useQueryClient();
  const [includeEnded, setIncludeEnded] = React.useState(false);
  const mandates = useQuery({ queryKey: ["mandates", includeEnded], queryFn: () => api.mandates.listMandates({ includeEnded }) });
  const agents = useQuery({ queryKey: ["agents"], queryFn: () => api.agents.listAgents({}) });
  const names = new Map((agents.data?.agents ?? []).map((a) => [a.id, a.name]));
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
        <label className="mr-2 flex items-center gap-2 text-[13px] text-muted">
          <input type="checkbox" checked={includeEnded} onChange={(e) => setIncludeEnded(e.target.checked)} /> Show ended
        </label>
        {session.isOwner ? <GrantDialog onDone={refresh} /> : <GrantDialog onDone={refresh} tryOnly />}
      </PageHeader>
      <div className="max-w-5xl px-6 py-6 lg:px-8">
        <p className="mb-6 max-w-2xl text-[15px] leading-relaxed text-foreground/85">
          A mandate lets an agent have actions carried out without a person: up to a risk, within a budget per calendar month, resting on a
          policy reference, until a date. Everything outside a mandate waits in the inbox, and the database checks each use of a mandate
          against what is written here.{session.isOwner ? "" : " You are a reviewer here; owners grant and revoke mandates."}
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
            <ul>
              {list.map((m) => (
                <MandateRow
                  key={m.id}
                  mandate={m}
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
