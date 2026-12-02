import { useQuery } from "@tanstack/react-query";
import { Gauge } from "lucide-react";
import * as React from "react";
import { Link } from "react-router";
import { PageHeader } from "@/components/layout/AppShell";
import { Badge, Card, EmptyState, ErrorState, Skeleton, StaleNote } from "@/components/ui/primitives";
import { Select } from "@/components/ui/select";
import type { Attention, OverviewRow } from "@/gen/mandate/v1/proposals_pb";
import { api } from "@/lib/api";
import { formatDateTime, formatRelative } from "@/lib/format";
import { useSession } from "@/lib/session";

/** The windows an overview offers, in days; -1 is since the tenant began. */
const windows = [
  { value: "7", label: "Last 7 days" },
  { value: "30", label: "Last 30 days" },
  { value: "-1", label: "Since the tenant began" },
];

/** What a kind of attention is called, in a word or two. */
const attentionLabel: Record<string, string> = {
  delivery_refused: "Refused by the receiver",
  delivery_not_sent: "Never delivered",
  delivery_unknown: "Outcome unknown",
  check_refused: "Check refused",
  check_failed: "Check failed",
  facts: "Facts not confirmed",
};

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
            <section className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4" aria-label="In short">
              <Tile label="Allowed by a mandate" value={sum(o.actions, (r) => r.automatic)}>
                without a person, of {String(sum(o.actions, (r) => r.proposed))} proposed in the window
              </Tile>
              <Tile label="Waiting for a person" value={o.waitingTotal} to="/inbox">
                {o.waiting.length === 0 ? "nothing waits" : o.waiting.map((w) => `${String(w.count)} ${w.label.toLowerCase()}`).join(" · ")}
                {o.waitingTotal > o.waiting.reduce((n, w) => n + w.count, 0n) ? " (of the newest 500)" : ""}
              </Tile>
              <Tile label="Needs attention" value={o.attentionTotal} tone={o.attention.some((a) => a.stuck) ? "danger" : undefined}>
                {o.attention.some((a) => a.stuck) ? `${o.attention.filter((a) => a.stuck).length} stuck until a person acts` : "deliveries and checks that went wrong"}
              </Tile>
              <Tile label="Budgets nearly spent" value={BigInt(o.budgets.length)} to="/mandates" tone={o.budgets.length ? "warning" : undefined}>
                mandates at 80% or more of this month's budget
              </Tile>
            </section>

            {o.attention.length > 0 ? (
              <section className="flex flex-col gap-3">
                <h2 className="font-serif text-xl">Needs attention</h2>
                <Card>
                  <ul>
                    {o.attention.map((a) => (
                      <AttentionRow key={`${a.kind}-${a.proposalId}`} a={a} />
                    ))}
                  </ul>
                </Card>
                {o.attentionTotal > BigInt(o.attention.length) ? (
                  <p className="text-[12px] text-muted">
                    Showing {o.attention.length} of {String(o.attentionTotal)}, the deliveries with an unknown outcome first.
                  </p>
                ) : null}
              </section>
            ) : null}

            {o.budgets.length > 0 ? (
              <section className="flex flex-col gap-3">
                <h2 className="font-serif text-xl">Budgets nearly spent</h2>
                <Card>
                  <ul>
                    {o.budgets.map((b) => (
                      <li key={b.mandateId} className="flex flex-wrap items-center gap-2 border-t border-border px-5 py-3 text-[13.5px] first:border-t-0">
                        <span className="font-medium">{b.policyRef}</span>
                        <span className="font-mono text-[12px] text-muted">{b.actions.join(", ")}</span>
                        <span className="ml-auto tabular-nums">
                          {String(b.used)} of {String(b.budgetCount)} used this month
                        </span>
                      </li>
                    ))}
                  </ul>
                </Card>
              </section>
            ) : null}

            <CountsTable title="By action" rows={o.actions} name={(r) => <span className="font-mono text-[12.5px] text-accent">{r.key}</span>} />
            <CountsTable title="By agent" rows={o.agents} name={(r) => <span className="font-medium">{r.name || r.key}</span>} />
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
    <Card className="flex h-full flex-col gap-1 p-5">
      <span className="label-mono text-[11px] text-muted">{label}</span>
      <span className={tone === "danger" ? "font-serif text-3xl tabular-nums text-danger-ink" : tone === "warning" ? "font-serif text-3xl tabular-nums text-warning-ink" : "font-serif text-3xl tabular-nums"}>
        {String(value)}
      </span>
      <span className="text-[12.5px] text-muted">{children}</span>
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

function AttentionRow({ a }: { a: Attention }) {
  return (
    <li className="border-t border-border first:border-t-0">
      <Link to={`/inbox/${a.proposalId}`} className="flex flex-col gap-1 px-5 py-3 hover:bg-row-hover">
        <span className="flex flex-wrap items-center gap-2">
          <Badge tone={a.stuck ? "danger" : "warning"}>{attentionLabel[a.kind] ?? a.kind}</Badge>
          {a.stuck ? <Badge tone="danger">stuck</Badge> : null}
          <span className="font-mono text-[12px] text-accent">{a.action}</span>
          <span className="text-[12px] text-muted">{a.agent}</span>
          <span className="ml-auto text-[12px] text-muted" title={formatDateTime(a.at)}>
            {formatRelative(a.at)}
          </span>
        </span>
        <span className="font-medium">{a.title}</span>
        <span className="text-[13px] text-muted">{a.text}</span>
      </Link>
    </li>
  );
}

function CountsTable({ title, rows, name }: { title: string; rows: OverviewRow[]; name: (r: OverviewRow) => React.ReactNode }) {
  if (rows.length === 0) return null;
  return (
    <section className="flex flex-col gap-3">
      <h2 className="font-serif text-xl">{title}</h2>
      <Card className="overflow-x-auto">
        <table className="w-full min-w-[760px] text-[13px]">
          <thead>
            <tr className="label-mono border-b border-border text-left text-[11px] text-muted">
              <th className="px-4 py-2"> </th>
              <th className="px-2 py-2 text-right">Proposed</th>
              <th className="px-2 py-2 text-right" title="Allowed without a person, whatever the receiver then answered">
                Allowed by a mandate
              </th>
              <th className="px-2 py-2 text-right">Approved</th>
              <th className="px-2 py-2 text-right">Rejected</th>
              <th className="px-2 py-2 text-right">Waiting</th>
              <th className="px-2 py-2 text-right">Expired or withdrawn</th>
              <th className="px-2 py-2 text-right" title="Deliveries that ended in the window without being done: refused, never sent, or outcome unknown">
                Failed deliveries
              </th>
              <th className="px-2 py-2 text-right">Dry runs</th>
              <th className="px-4 py-2 text-right">Last seen</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.key} className="border-t border-border tabular-nums">
                <td className="px-4 py-2">{name(r)}</td>
                <td className="px-2 py-2 text-right">{String(r.proposed)}</td>
                <td className="px-2 py-2 text-right">{String(r.automatic)}</td>
                <td className="px-2 py-2 text-right">{String(r.approved)}</td>
                <td className="px-2 py-2 text-right">{String(r.rejected)}</td>
                <td className="px-2 py-2 text-right">{String(r.waiting)}</td>
                <td className="px-2 py-2 text-right">{String(r.ended)}</td>
                <td className={r.failedDeliveries > 0n ? "px-2 py-2 text-right text-danger-ink" : "px-2 py-2 text-right"}>{String(r.failedDeliveries)}</td>
                <td className="px-2 py-2 text-right">{String(r.dryRuns)}</td>
                <td className="px-4 py-2 text-right text-muted" title={formatDateTime(r.lastSeen)}>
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
