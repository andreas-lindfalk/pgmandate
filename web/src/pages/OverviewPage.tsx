import { useQuery } from "@tanstack/react-query";
import { timestampDate, timestampFromDate } from "@bufbuild/protobuf/wkt";
import { ChevronRight, Gauge } from "lucide-react";
import * as React from "react";
import { Link } from "react-router";
import { PageHeader } from "@/components/layout/AppShell";
import { Badge, Card, EmptyState, ErrorState, Skeleton, StaleNote } from "@/components/ui/primitives";
import { Select } from "@/components/ui/select";
import type { AttentionGroup, GetOverviewResponse, OverviewRow } from "@/gen/mandate/v1/proposals_pb";
import { api } from "@/lib/api";
import { budgetText, deliveryState, formatDateTime, formatRelative, toDate } from "@/lib/format";
import { agentLabels } from "@/lib/names";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/utils";

/** The windows an overview offers, in days; -1 is everything recorded. */
const windows = [
  { value: "7", label: "Last 7 days" },
  { value: "30", label: "Last 30 days" },
  { value: "-1", label: "All time" },
];

/** What a group of what went wrong is called: a delivery as on every page (lib/format.ts). */
const wentWrongLabel: Record<string, string> = {
  delivery_refused: deliveryState.refused.label,
  delivery_not_sent: `${deliveryState.not_sent.label}, too late to send again`,
  check_refused: "Check refused",
  check_failed: "Check failed",
};

/** Where the proposals of a group of what went wrong are listed in full. */
function wentWrongLink(g: AttentionGroup) {
  const action = `action=${encodeURIComponent(g.action)}`;
  switch (g.kind) {
    case "delivery_refused":
      return `/inbox?view=history&${action}&delivery=refused`;
    case "delivery_not_sent":
      return `/inbox?view=history&${action}&delivery=not_sent`;
    case "check_refused":
      return `/inbox?view=history&${action}&check=refused`;
    default:
      return `/inbox?view=history&${action}&check=failed`;
  }
}

const sum = (rows: OverviewRow[], pick: (r: OverviewRow) => bigint) => rows.reduce((n, r) => n + pick(r), 0n);

/**
 * What happened in the tenant, in one place: what ran without a person,
 * what waits now and why, what needs a person, which budgets are nearly
 * spent, and the same per action and per agent (docs/design-overview.md).
 */
export function OverviewPage() {
  const tenantId = useSession().tenant?.tenantId;
  return <TenantOverview key={tenantId} />;
}

function TenantOverview() {
  const [days, setDays] = React.useState("7");
  const overview = useQuery({
    queryKey: ["overview", days],
    // The window by the server's clock, not this browser's.
    queryFn: () => api.proposals.getOverview({ days: Number(days) }),
  });
  const o = overview.data;
  // The window, for the links: what they open is what was counted.
  const inWindow = o?.since ? `&since=${encodeURIComponent(timestampDate(o.since).toISOString())}` : "";
  // What went wrong with nothing left to do in pgmandate, counted.
  const wentWrong = (o?.attentionGroups ?? []).filter((g) => !g.nextStep && g.kind.startsWith("delivery_")).reduce((n, g) => n + g.count, 0n);
  const agentList = useQuery({ queryKey: ["agents"], queryFn: () => api.agents.listAgents({}) });
  const labels = agentLabels(agentList.data?.agents ?? []);
  return (
    <div>
      <PageHeader
        eyebrow={
          <>
            <Gauge className="size-3.5" /> What happened
          </>
        }
        title="Overview"
      >
        <div className="w-44">
          <Select id="overview-window" value={days} onValueChange={setDays} options={windows} />
        </div>
      </PageHeader>
      <div className="flex max-w-6xl flex-col gap-8 px-6 py-6 lg:px-8">
        {overview.isError && o ? <StaleNote error={overview.error} /> : null}
        {overview.isPending ? (
          <Skeleton className="h-40" />
        ) : !o ? (
          <ErrorState error={overview.error} onRetry={() => overview.refetch()} />
        ) : (
          <>
            <section className="grid grid-cols-2 gap-3 sm:gap-4 lg:grid-cols-4" aria-label="In short">
              <Tile label="Allowed by a mandate" value={sum(o.actions, (r) => r.automatic)} to={`/inbox?view=history&status=executed${inWindow}`}>
                without a person, of {String(sum(o.actions, (r) => r.proposed))} proposed in the window
              </Tile>
              <Tile label="Waiting for a person" value={o.waitingTotal} to="/inbox">
                {o.waiting.length === 0 ? "nothing waits" : o.waiting.map((w) => `${String(w.count)} ${w.label.toLowerCase()}`).join(" · ")}
                {o.waitingTotal > o.waiting.reduce((n, w) => n + w.count, 0n) ? " (of the newest 500)" : ""}
              </Tile>
              <Tile label="To follow up" value={o.attentionTotal} to="/inbox?view=followup" tone={o.attentionTotal > 0n ? "danger" : undefined}>
                {o.attentionTotal > 0n ? "deliveries to settle or send again" : "no delivery needs a person"}
                {wentWrong > 0n ? ` · ${String(wentWrong)} not carried out` : ""}
              </Tile>
              <Tile label="Budgets nearly spent" value={BigInt(o.budgets.length)} to="/mandates" tone={o.budgets.length ? "warning" : undefined}>
                mandates at 80% or more of this month's budget
              </Tile>
            </section>

            <NeedsAttention o={o} inWindow={inWindow} />

            {o.budgets.length > 0 ? (
              <section className="flex flex-col gap-3">
                <h2 className="font-serif text-xl">Budgets nearly spent</h2>
                <Card>
                  <ul>
                    {o.budgets.map((b) => (
                      <li key={b.mandateId} className="flex flex-wrap items-center gap-2 border-t border-border px-5 py-3 text-[13.5px] first:border-t-0">
                        <Link to={`/inbox?view=history&mandate=${b.mandateId}`} className="inline-flex min-h-10 items-center font-medium underline decoration-border-strong underline-offset-2 hover:decoration-current sm:min-h-0">
                          {b.policyRef}
                        </Link>
                        <span className="font-mono text-[12px] text-muted">{b.actions.join(", ")}</span>
                        <span className="ml-auto tabular-nums">
                          {budgetText(b.used, b.budgetCount)}
                        </span>
                      </li>
                    ))}
                  </ul>
                </Card>
              </section>
            ) : null}

            <CountsTable
              title="By action"
              rows={o.actions}
              name={(r) => (
                <Link to={`/inbox?view=history&action=${encodeURIComponent(r.key)}${inWindow}`} className="inline-flex min-h-10 items-center font-mono text-[12.5px] text-accent underline decoration-border-strong underline-offset-2 hover:decoration-current xl:min-h-0">
                  {r.key}
                </Link>
              )}
            />
            <CountsTable
              title="By agent"
              rows={o.agents}
              name={(r) => (
                <Link to={`/inbox?view=history&agent=${r.key}${inWindow}`} className="inline-flex min-h-10 items-center font-medium underline decoration-border-strong underline-offset-2 hover:decoration-current xl:min-h-0">
                  {labels.get(r.key) ?? (r.name || r.key)}
                </Link>
              )}
            />
            {o.actions.length === 0 ? (
              <EmptyState icon={<Gauge />} title="Nothing proposed in this window">
                Choose a longer window, or connect an agent.
              </EmptyState>
            ) : null}
          </>
        )}
      </div>
    </div>
  );
}

function Tile({
  label,
  value,
  to,
  tone,
  children,
}: {
  label: string;
  value: bigint;
  to?: string;
  tone?: "danger" | "warning";
  children: React.ReactNode;
}) {
  const body = (
    <Card className="flex h-full flex-col gap-1 p-4 sm:p-5">
      <span className="label-mono text-[11px] text-muted">{label}</span>
      <span className={tone === "danger" ? "font-serif text-3xl tabular-nums text-danger-ink" : tone === "warning" ? "font-serif text-3xl tabular-nums text-warning-ink" : "font-serif text-3xl tabular-nums"}>
        {String(value)}
      </span>
      {/* On a phone the tiles are numbers; the rest of the page says why. */}
      <span className="hidden text-[12.5px] text-muted sm:block">{children}</span>
    </Card>
  );
  return to ? (
    <Link to={to} className="rounded-[var(--radius-card)] focus-visible:outline-2">
      {body}
    </Link>
  ) : (
    body
  );
}

/**
 * What needs attention, as what a person does next (docs/design-ui-overhaul.md):
 * first what is theirs to follow up, grouped by what to do and where, with
 * the work itself in the inbox's Follow up; then what went wrong in the
 * window with nothing left to do in pgmandate, one line per kind, action and
 * receiver, however many proposals one outage left behind.
 */
function NeedsAttention({ o, inWindow }: { o: GetOverviewResponse; inWindow: string }) {
  const toDo = o.attentionGroups.filter((g) => g.nextStep);
  // Deliveries not carried out, counted; failed checks apart, since a
  // proposal can be in both (refused by its checker, then by its receiver).
  const wentWrong = o.attentionGroups.filter((g) => !g.nextStep && g.kind.startsWith("delivery_"));
  const checks = o.attentionGroups.filter((g) => !g.nextStep && g.kind.startsWith("check_"));
  const waiting = o.waiting.filter((w) => w.family && w.count > 0n);
  const facts = o.waiting.find((w) => w.family === "facts")?.count ?? 0n;
  // An action most of whose proposals expire is one nobody can keep up
  // with: said here, since nothing else flags it.
  const expiring = o.actions.filter((r) => r.proposed >= 10n && r.ended * 10n >= r.proposed * 8n);
  // The first moment of a group's items to send again: the soonest deadline.
  const soonest = (g: AttentionGroup) =>
    o.attention
      .filter((a) => a.nextStep === g.nextStep && a.action === g.action && a.host === g.host && a.until)
      .map((a) => toDate(a.until)!)
      .sort((x, y) => x.getTime() - y.getTime())[0];
  // Mandates in force with an example that no longer holds: an action
  // they cover became stricter since (docs/design-try-second-round.md, 6).
  const notHolding = o.examplesNotHolding;
  if (toDo.length === 0 && wentWrong.length === 0 && checks.length === 0 && waiting.length === 0 && expiring.length === 0 && notHolding.length === 0) return null;
  return (
    <section className="flex flex-col gap-3" aria-labelledby="attention-heading">
      <h2 id="attention-heading" className="font-serif text-xl">
        Needs attention
      </h2>
      {waiting.length > 0 ? (
        <Card>
          <div className="flex flex-wrap items-center gap-2 border-b border-border px-4 py-3 sm:px-5">
            <span className="label-mono text-[11px] text-muted">For you to decide · {String(o.waitingTotal)}</span>
            <Link to="/inbox" className="ml-auto inline-flex min-h-10 items-center text-[13px] font-medium underline underline-offset-2 sm:min-h-0">
              Open Needs you
            </Link>
          </div>
          <ul>
            {waiting.map((w) => (
              <li key={w.family} className="border-t border-border first:border-t-0">
                <Link to={`/inbox?family=${w.family}`} className="flex min-h-11 items-center gap-3 px-4 py-2 hover:bg-row-hover sm:px-5">
                  <span className="w-12 shrink-0 text-right font-serif text-lg tabular-nums">{String(w.count)}</span>
                  <span className="text-[13.5px]">{w.label}</span>
                </Link>
              </li>
            ))}
          </ul>
        </Card>
      ) : null}
      <Card>
        <div className="flex flex-wrap items-center gap-2 border-b border-border px-4 py-3 sm:px-5">
          <span className="label-mono text-[11px] text-muted">For you to follow up · {String(o.attentionTotal)}</span>
          {o.attentionTotal > 0n ? (
            <Link to="/inbox?view=followup" className="ml-auto inline-flex min-h-10 items-center text-[13px] font-medium underline underline-offset-2 sm:min-h-0">
              Open Follow up
            </Link>
          ) : null}
        </div>
        {toDo.length === 0 ? (
          <p className="px-4 py-3 text-[13.5px] text-muted sm:px-5">No delivery needs a person: nothing to settle or send again.</p>
        ) : (
          <ul>
            {toDo.map((g) => {
              // Send again: before the soonest deadline. Settle: from the soonest moment one may be.
              const until = soonest(g);
              return (
                <li key={`${g.nextStep}-${g.action}-${g.host}`} className="border-t border-border first:border-t-0">
                  <Link
                    to={`/inbox?view=followup&action=${encodeURIComponent(g.action)}`}
                    className="flex flex-col gap-1 px-4 py-3 hover:bg-row-hover sm:px-5"
                  >
                    <span className="flex flex-wrap items-center gap-2">
                      <Badge tone={g.nextStep === "settle" ? "danger" : "warning"}>{g.nextStep === "settle" ? "Settle" : "Send again"}</Badge>
                      <span className="font-serif text-xl tabular-nums">{String(g.count)}</span>
                      <span className="font-medium">
                        {g.nextStep === "settle" ? `Outcome unknown at ${g.host || "the receiver"}` : `Never reached ${g.host || "the receiver"}: nothing was done`}
                      </span>
                    </span>
                    <span className="text-[13px] text-muted">
                      {g.nextStep === "settle"
                        ? "Check there whether each was carried out, then settle it on its proposal."
                        : `Send each again once the receiver is back${until ? `, before ${formatDateTime(timestampFromDate(until))}` : ""}.`}
                    </span>
                    <span className="text-[12.5px] text-muted">
                      <span className="font-mono text-accent">{g.action}</span> · oldest {formatRelative(g.oldest)}
                      {g.nextStep === "settle"
                        ? g.ready === g.count
                          ? " · all can be settled now"
                          : g.ready > 0n
                            ? ` · ${String(g.ready)} can be settled now`
                            : until
                              ? ` · the first can be settled from ${formatDateTime(timestampFromDate(until))}`
                              : ""
                        : ""}
                    </span>
                  </Link>
                </li>
              );
            })}
          </ul>
        )}
        {wentWrong.length + checks.length > 0 ? (
          <details className="group border-t border-border" open={wideAtStart()}>
            <summary className="flex min-h-11 cursor-pointer list-none items-center gap-2 px-4 py-2 sm:px-5">
              <ChevronRight className="size-3.5 text-muted transition-transform group-open:rotate-90" aria-hidden />
              <span className="label-mono text-[11px] text-muted">
                Not carried out, nothing left to do here · {String(wentWrong.reduce((n, g) => n + g.count, 0n))}
              </span>
            </summary>
            <ul>
              {wentWrong.map((g) => (
                <li key={`${g.kind}-${g.action}-${g.host}`} className="flex flex-wrap items-start gap-x-3 gap-y-1 border-t border-border px-4 py-2.5 text-[13px] sm:px-5">
                  {/* The count in a column of its own; what and when beside it, wrapping within. */}
                  <span className="w-12 shrink-0 text-right font-serif text-lg leading-tight tabular-nums">{String(g.count)}</span>
                  <span className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-3 gap-y-0.5">
                    <span className="font-medium">{wentWrongLabel[g.kind] ?? g.kind}</span>
                    <span className="font-mono text-[12px] text-accent [overflow-wrap:anywhere]">
                      {g.action}
                      {g.host ? ` → ${g.host}` : ""}
                    </span>
                    <span className="text-[12px] text-muted">
                      {formatDateTime(g.oldest)}
                      {g.count > 1n ? ` to ${formatDateTime(g.newest)}` : ""}
                    </span>
                  </span>
                  <Link to={wentWrongLink(g) + inWindow} className="inline-flex min-h-10 shrink-0 items-center text-[12.5px] underline underline-offset-2 sm:min-h-0">
                    See them
                  </Link>
                  {unreachable(g) ? (
                    <span className="basis-full pl-[60px] text-[12.5px] text-warning-ink">
                      {g.host || "The receiver"} could not be reached: check the receiver, or the action&rsquo;s address under{" "}
                      <Link to={`/actions#action-${g.action}`} className="underline underline-offset-2">
                        Actions
                      </Link>
                      .
                    </span>
                  ) : null}
                </li>
              ))}
            </ul>
            {checks.length > 0 ? (
              <>
                <p className="label-mono border-t border-border px-4 pt-2.5 text-[11px] text-muted sm:px-5">Checks of facts that failed, on proposals since decided</p>
                <ul>
                  {checks.map((g) => (
                    <li key={`${g.kind}-${g.action}`} className="flex items-start gap-3 px-4 py-2 text-[13px] sm:px-5">
                      <span className="w-12 shrink-0 text-right font-serif text-lg leading-tight tabular-nums">{String(g.count)}</span>
                      <span className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-3">
                        <span className="font-medium">{wentWrongLabel[g.kind] ?? g.kind}</span>
                        <span className="font-mono text-[12px] text-accent">{g.action}</span>
                      </span>
                      <Link to={wentWrongLink(g) + inWindow} className="inline-flex min-h-10 shrink-0 items-center text-[12.5px] underline underline-offset-2 sm:min-h-0">
                        See them
                      </Link>
                    </li>
                  ))}
                </ul>
              </>
            ) : null}
            <p className="border-t border-border px-4 py-2.5 text-[12.5px] text-muted sm:px-5">
              A delivery refused, or never delivered before its deadline, is final: nothing was done there. If it is still needed, the agent proposes it
              again; it has been told it may. A mandate&rsquo;s budget counts what it allowed, delivered or not. A failed check is counted apart: its
              proposal may also be among the deliveries above.
            </p>
          </details>
        ) : null}
      </Card>
      {notHolding.length > 0 ? (
        <Card>
          <div className="flex flex-wrap items-center gap-2 border-b border-border px-4 py-3 sm:px-5">
            <span className="label-mono text-[11px] text-muted">Examples that no longer hold · {notHolding.length}</span>
            <Link to="/mandates" className="ml-auto inline-flex min-h-10 items-center text-[13px] font-medium underline underline-offset-2 sm:min-h-0">
              Open Mandates
            </Link>
          </div>
          <ul>
            {notHolding.map((n) => (
              <li key={n.mandateId} className="flex flex-col gap-1 border-t border-border px-4 py-3 text-[13px] first:border-t-0 sm:px-5">
                <span>
                  <Link
                    to={`/mandates#mandate-${n.mandateId}`}
                    className="inline-flex min-h-10 items-center font-medium underline decoration-border-strong underline-offset-2 hover:decoration-current sm:min-h-0"
                  >
                    {n.policyRef}
                  </Link>{" "}
                  has {n.examples.length === 1 ? "an example that no longer holds" : `${n.examples.length} examples that no longer hold`}.
                </span>
                <ul className="flex flex-col gap-0.5 text-[12.5px] text-muted">
                  {n.examples.map((e) => (
                    <li key={e} className="[overflow-wrap:anywhere]">
                      {asSentence(e)}
                    </li>
                  ))}
                </ul>
              </li>
            ))}
          </ul>
          <p className="border-t border-border px-4 py-2.5 text-[12.5px] text-muted sm:px-5">
            An action these mandates cover was defined again since, and is stricter now than when the examples were written: most often, a payload
            an example says must be allowed now waits for a person. Change the example or the mandate, or define the action as it was.
          </p>
        </Card>
      ) : null}
      {expiring.map((r) => (
        <p key={r.key} className="text-[13px] text-warning-ink">
          <span className="font-mono">{r.key}</span>: {String(r.ended)} of {String(r.proposed)} proposed in the window expired or were withdrawn, so nobody
          decided them in time. Its wait may be too short for your reviewers:{" "}
          <Link to={`/actions#action-${r.key}`} className="inline-flex min-h-10 items-center underline underline-offset-2 sm:min-h-0">
            see the action
          </Link>
          .
        </p>
      ))}
      {facts > 0n ? (
        <p className="text-[12.5px] text-muted">
          Proposals waiting because their facts were not confirmed are yours to decide in{" "}
          <Link to="/inbox" className="inline-flex min-h-10 items-center underline underline-offset-2 sm:min-h-0">
            Needs you
          </Link>{" "}
          ({String(facts)}).
        </p>
      ) : null}
    </section>
  );
}

/** The server's line about an example, as a sentence of its own. */
function asSentence(text: string) {
  return text ? `${text[0].toUpperCase()}${text.slice(1)}.` : text;
}

/** Whether a group's deliveries failed because the receiver could not be reached at all. */
function unreachable(g: AttentionGroup) {
  return g.kind === "delivery_not_sent" && /could not be reached/i.test(g.detail);
}

/** Whether the screen was wide when the page opened: what went wrong starts open there, folded on a phone. */
function wideAtStart() {
  return typeof window === "undefined" || window.matchMedia("(min-width: 640px)").matches;
}

/** The columns of a counts table: what each is called, and what it reads. */
const countColumns: { label: string; title?: string; pick: (r: OverviewRow) => bigint; danger?: boolean }[] = [
  { label: "Proposed", pick: (r) => r.proposed },
  { label: "Allowed by a mandate", title: "Allowed without a person, whatever the receiver then answered", pick: (r) => r.automatic },
  { label: "Approved", pick: (r) => r.approved },
  { label: "Rejected", pick: (r) => r.rejected },
  { label: "Waiting", pick: (r) => r.waiting },
  { label: "Expired or withdrawn", pick: (r) => r.ended },
  {
    label: "Deliveries not done",
    title: "Deliveries that ended in the window without being done: refused, never delivered, or with an outcome still unknown",
    pick: (r) => r.failedDeliveries,
    danger: true,
  },
  { label: "Dry runs", pick: (r) => r.dryRuns },
];

function CountsTable({ title, rows, name }: { title: string; rows: OverviewRow[]; name: (r: OverviewRow) => React.ReactNode }) {
  if (rows.length === 0) return null;
  return (
    <section className="flex flex-col gap-3">
      <h2 className="font-serif text-xl">{title}</h2>
      {/* One card per row until the table fits beside the menu. */}
      <ul className="grid gap-3 md:grid-cols-2 xl:hidden">
        {rows.map((r) => (
          <li key={r.key}>
            <Card className="p-4">
              <div className="mb-2 flex items-baseline justify-between gap-2">
                {name(r)}
                <span className="text-[12px] text-muted" title={formatDateTime(r.lastSeen)}>
                  {r.lastSeen ? formatRelative(r.lastSeen) : "-"}
                </span>
              </div>
              <dl className="grid grid-cols-2 gap-x-4 gap-y-1 text-[13px]">
                {countColumns.map((c) => (
                  <div key={c.label} className="flex justify-between gap-2">
                    <dt className="text-muted">{c.label}</dt>
                    <dd className={cn("tabular-nums", c.danger && c.pick(r) > 0n && "text-danger-ink")}>{String(c.pick(r))}</dd>
                  </div>
                ))}
              </dl>
            </Card>
          </li>
        ))}
      </ul>
      <Card className="hidden xl:block">
        <table className="w-full text-[13px]">
          <thead>
            <tr className="label-mono border-b border-border text-left text-[11px] text-muted">
              <th className="px-4 py-2">
                <span className="sr-only">{title}</span>
              </th>
              {countColumns.map((c) => (
                <th key={c.label} className="px-2 py-2 text-right" title={c.title}>
                  {c.label}
                </th>
              ))}
              <th className="whitespace-nowrap px-4 py-2 text-right">Last seen</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.key} className="border-t border-border tabular-nums">
                <td className="px-4 py-2">{name(r)}</td>
                {countColumns.map((c) => (
                  <td key={c.label} className={cn("px-2 py-2 text-right", c.danger && c.pick(r) > 0n && "text-danger-ink")}>
                    {String(c.pick(r))}
                  </td>
                ))}
                <td className="whitespace-nowrap px-4 py-2 text-right text-muted" title={formatDateTime(r.lastSeen)}>
                  {r.lastSeen ? formatRelative(r.lastSeen) : "-"}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </Card>
    </section>
  );
}
