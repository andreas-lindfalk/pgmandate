import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { ChevronRight, Download, FileCheck, ListFilter, ShieldAlert, ShieldCheck } from "lucide-react";
import * as React from "react";
import { toast } from "sonner";
import { PageHeader } from "@/components/layout/AppShell";
import { Button } from "@/components/ui/button";
import { CopyButton } from "@/components/ui/copy-button";
import { Badge, Card, EmptyState, ErrorState, Field, Input, MoreFooter, Skeleton, StaleNote } from "@/components/ui/primitives";
import { Picker, type PickerOption } from "@/components/ui/picker";
import { Select } from "@/components/ui/select";
import type { Event } from "@/gen/mandate/v1/evidence_pb";
import { api } from "@/lib/api";
import { errorText } from "@/lib/errors";
import { Link, useSearchParams } from "react-router";
import { actorLabel, countOf, eventText, formatDateTime, formatDateTimeSeconds, prettyJson, shortId } from "@/lib/format";
import { eventGroups } from "@/lib/events";
import { agentLabels } from "@/lib/names";
import { cn } from "@/lib/utils";
import { useSession } from "@/lib/session";

function download(name: string, text: string) {
  const blob = new Blob([text], { type: "application/x-ndjson" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  document.body.append(a);
  a.click();
  a.remove();
  // WebKit can drop the download if the URL is revoked before it has started.
  window.setTimeout(() => URL.revokeObjectURL(url), 30_000);
}

/** How many events a page of the log holds. */
const eventPage = 100;

/** A date field's value (YYYY-MM-DD) as the start of that day, here. */
function dayStart(day: string): Date | undefined {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(day)) return undefined;
  const [y, m, d] = day.split("-").map(Number);
  return new Date(y, m - 1, d);
}

/** What an event is about, as it reads: a proposal's title is the agent's words, so it is quoted, as in the inbox. */
function subjectText(e: Event) {
  if (!e.subjectLabel) return shortId(e.subjectId);
  return e.subjectKind === "proposal" ? `“${e.subjectLabel}”` : e.subjectLabel;
}

/** Where a subject is shown in the app, by what kind of thing it is. */
function subjectLink(e: Event): string | null {
  switch (e.subjectKind) {
    case "proposal":
      return `/inbox/${e.subjectId}?view=history`;
    case "agent":
      return `/inbox?view=history&agent=${e.subjectId}`;
    case "mandate":
      return `/inbox?view=history&mandate=${e.subjectId}`;
    case "action":
      // An action is named by its key, which is how the inbox filters.
      return e.subjectLabel ? `/inbox?view=history&action=${encodeURIComponent(e.subjectLabel)}` : "/actions";
    case "person":
      return "/people";
    default:
      return null;
  }
}

export function EvidencePage() {
  const session = useSession();
  // The filters are in the address, so a link opens the log as it means.
  const [params, setParams] = useSearchParams();
  const what = params.get("what") ?? "";
  const who = params.get("who") ?? "";
  const subject = params.get("subject") ?? "";
  const from = params.get("from") ?? "";
  const to = params.get("to") ?? "";
  const choose = (change: Record<string, string>) => {
    const next = new URLSearchParams(params);
    for (const [key, value] of Object.entries(change)) {
      if (value) next.set(key, value);
      else next.delete(key);
    }
    setParams(next, { replace: true });
  };
  const chain = useQuery({ queryKey: ["chain"], queryFn: () => api.evidence.verifyChain({}) });
  const since = dayStart(from);
  const untilDay = dayStart(to);
  const until = untilDay ? new Date(untilDay.getFullYear(), untilDay.getMonth(), untilDay.getDate() + 1) : undefined;
  // A range that ends before it starts is said under the dates, not sent:
  // the server would refuse it, and the list would give way to an error.
  const backwards = !!since && !!until && since >= until;
  const [actorKind, actorId] = who.includes(":") ? who.split(":", 2) : [who, ""];
  const events = useInfiniteQuery({
    queryKey: ["events", what, who, subject, from, to],
    queryFn: ({ pageParam }) =>
      api.evidence.listEvents({
        subjectId: subject,
        types: eventGroups.find((g) => g.value === what)?.types ?? [],
        actorKind,
        actorId,
        since: since ? timestampFromDate(since) : undefined,
        until: until ? timestampFromDate(until) : undefined,
        limit: eventPage,
        beforeSeq: pageParam,
      }),
    initialPageParam: 0n,
    getNextPageParam: (last) => (last.more && last.events.length ? last.events[last.events.length - 1].seq : undefined),
    refetchInterval: 15_000,
    enabled: !backwards,
  });
  const persons = useQuery({ queryKey: ["persons"], queryFn: () => api.persons.listPersons({}) });
  const agentList = useQuery({ queryKey: ["agents"], queryFn: () => api.agents.listAgents({}) });
  const actionList = useQuery({ queryKey: ["actions", "all"], queryFn: () => api.actions.listActions({ includeRemoved: true }) });
  const mandateList = useQuery({ queryKey: ["mandates", "all"], queryFn: () => api.mandates.listMandates({ includeEnded: true }) });
  const labels = agentLabels(agentList.data?.agents ?? []);
  // Proposals of the last 30 days are found by their title, a moment after
  // the typing stops: a search reads every proposal in its window, so it
  // keeps the server's window and asks for no count.
  const [typedQuery, setTypedQuery] = React.useState("");
  const [proposalQuery, setProposalQuery] = React.useState("");
  React.useEffect(() => {
    const timer = window.setTimeout(() => setProposalQuery(typedQuery.trim()), 300);
    return () => window.clearTimeout(timer);
  }, [typedQuery]);
  const found = useQuery({
    queryKey: ["proposals", "picker", proposalQuery],
    queryFn: () => api.proposals.listProposals({ search: proposalQuery, limit: 8, noTotal: true }),
    enabled: proposalQuery.length >= 3,
  });
  const subjects: PickerOption[] = [
    ...(agentList.data?.agents ?? []).map((a) => ({ value: a.id, label: labels.get(a.id) ?? a.name, detail: a.id, group: "agent" })),
    ...(mandateList.data?.mandates ?? []).map((m) => ({
      value: m.id,
      label: m.policyRef,
      detail: `${m.actions.join(", ")} · ${m.agentId ? (labels.get(m.agentId) ?? shortId(m.agentId)) : "every agent"} · ${shortId(m.id)}`,
      group: "mandate",
    })),
    ...(actionList.data?.actions ?? []).map((a) => ({ value: a.id, label: a.key, detail: a.description, group: "action" })),
    ...(persons.data?.persons ?? []).map((p) => ({ value: p.id, label: p.name, detail: p.email, group: "person" })),
    ...(found.data?.proposals ?? []).map((p) => ({ value: p.id, label: p.title, detail: `${p.action} · ${formatDateTime(p.createdAt)}`, group: "proposal" })),
  ];
  const loaded = events.data?.pages.flatMap((page) => page.events) ?? [];
  const subjectLabel =
    subjects.find((o) => o.value === subject)?.label ?? loaded.find((e) => e.subjectId === subject)?.subjectLabel ?? (subject ? shortId(subject) : "");
  const whoOptions = [
    { value: "*", label: "Anyone" },
    { value: "person", label: "Any person" },
    { value: "agent", label: "Any agent" },
    { value: "system", label: "pgmandate itself" },
    ...(persons.data?.persons ?? []).map((p) => ({ value: `person:${p.id}`, label: `Person: ${p.name}` })),
    ...(agentList.data?.agents ?? []).map((a) => ({ value: `agent:${a.id}`, label: `Agent: ${labels.get(a.id) ?? a.name}` })),
  ];
  const [open, setOpen] = React.useState<bigint | null>(null);
  const filtered = !!(what || who || subject || from || to);
  const [busy, setBusy] = React.useState<string | null>(null);
  // One name for the chain file, so the verify-export command below names the file the export saves.
  const prefix = (session.tenant?.tenantName ?? "pgmandate").replace(/[^a-z0-9]+/gi, "-").toLowerCase();
  const chainFile = `${prefix}-chain.jsonl`;
  async function exportIt(kind: "chain" | "decisions") {
    setBusy(kind);
    try {
      if (kind === "chain") {
        const response = await api.evidence.exportChain({});
        download(chainFile, response.jsonl);
      } else {
        const response = await api.evidence.exportDecisions({});
        download(`${prefix}-decisions.jsonl`, response.jsonl);
      }
    } catch (error) {
      toast.error("Could not export", { description: errorText(error) });
    } finally {
      setBusy(null);
    }
  }
  return (
    <div>
      <PageHeader
        eyebrow={
          <>
            <FileCheck className="size-3.5" /> The audit trail
          </>
        }
        title="Evidence"
      >
        <Button variant="secondary" onClick={() => exportIt("chain")} loading={busy === "chain"}>
          <Download /> Export the chain
        </Button>
        <Button variant="secondary" onClick={() => exportIt("decisions")} loading={busy === "decisions"}>
          <Download /> Export decisions
        </Button>
      </PageHeader>
      <div className="max-w-6xl px-6 py-6 lg:px-8">
        {/* The verification in one line; the head to keep and the command
            that checks it without this server open on demand. */}
        <Card className="mb-6 p-4 sm:p-5">
          <details className="group">
            <summary className="flex min-h-10 cursor-pointer list-none flex-wrap items-center gap-2 text-[14px]">
              {chain.data?.ok ? <ShieldCheck className="size-5 text-success" /> : chain.data ? <ShieldAlert className="size-5 text-danger" /> : null}
              {chain.isPending ? (
                "Checking the audit trail…"
              ) : !chain.data ? (
                "Could not check the audit trail right now."
              ) : chain.data.ok ? (
                <span>
                  <span className="font-medium">Audit trail verified</span> · {countOf(chain.data.events, "event", "events")}, each linked to the one before it
                  by a hash
                </span>
              ) : (
                <span>
                  <span className="font-medium text-danger">The audit trail is broken</span> at {chain.data.error}.
                </span>
              )}
              <span className="ml-auto inline-flex items-center gap-1 text-[12.5px] text-muted">
                <ChevronRight className="size-3.5 transition-transform group-open:rotate-90" aria-hidden />
                Head and how to check it
              </span>
            </summary>
            <div className="mt-3 flex flex-col gap-3 border-t border-border pt-3 text-[13.5px]">
              <p>
                "Export the chain" gives every event with its hashes; it verifies without this server:{" "}
                <code className="font-mono text-[12px] [overflow-wrap:anywhere]">pgmandate verify-export -tenant {session.tenant?.tenantId} -file {chainFile}</code>
                . "Export decisions" gives each decided proposal with its outcome.
              </p>
              {chain.data?.ok && chain.data.head && session.tenant?.tenantId ? (
                <KeptHead head={chain.data.head} tenantId={session.tenant.tenantId} chainFile={chainFile} />
              ) : null}
            </div>
          </details>
          {/* A failed re-check keeps the last result, above all a broken one. */}
          {chain.isError && chain.data ? <StaleNote error={chain.error} className="mt-2" /> : null}
        </Card>
        <div className="mb-4 grid gap-3 sm:grid-cols-2 xl:grid-cols-[1fr_1fr_1.4fr_auto]" role="group" aria-label="Filter the events">
          <Field label="What happened" htmlFor="events-what">
            <Select
              id="events-what"
              value={what || "*"}
              onValueChange={(v) => choose({ what: v === "*" ? "" : v })}
              options={[{ value: "*", label: "Everything" }, ...eventGroups.map((g) => ({ value: g.value, label: g.label }))]}
            />
          </Field>
          <Field label="Who" htmlFor="events-who">
            <Select id="events-who" value={who || "*"} onValueChange={(v) => choose({ who: v === "*" ? "" : v })} options={whoOptions} />
          </Field>
          <Field label="About" htmlFor="events-subject" hint="An agent, mandate, action or person by name; a proposal of the last 30 days by its title.">
            <Picker
              id="events-subject"
              label="About"
              value={subject}
              valueLabel={subjectLabel}
              options={subjects}
              onPick={(v) => choose({ subject: v })}
              onQuery={setTypedQuery}
              placeholder="Find by name or title"
            />
          </Field>
          <fieldset className="flex flex-col gap-1.5">
            <legend className="mb-1.5 text-[13px] font-medium">When</legend>
            <div className="flex items-center gap-2">
              <Input type="date" aria-label="From" value={from} max={to || undefined} onChange={(e) => choose({ from: e.target.value })} className="w-full sm:w-40" />
              <span className="text-muted" aria-hidden>
                –
              </span>
              <Input type="date" aria-label="To" value={to} min={from || undefined} onChange={(e) => choose({ to: e.target.value })} className="w-full sm:w-40" />
            </div>
            {backwards ? (
              <p role="alert" className="text-[12px] text-danger-ink">
                The range ends before it starts: From must be on or before To.
              </p>
            ) : null}
          </fieldset>
        </div>
        {filtered ? (
          <p className="mb-3 text-[12.5px]">
            <button type="button" className="text-muted underline underline-offset-2 hover:text-foreground" onClick={() => setParams(new URLSearchParams(), { replace: true })}>
              Clear the filters
            </button>
          </p>
        ) : null}
        {/* A failed poll keeps the events it had; only a first load that
            fails shows the error. */}
        {events.isError && events.data ? <StaleNote error={events.error} className="mb-2" /> : null}
        {backwards ? null : events.isPending ? (
          <Skeleton className="h-40" />
        ) : !events.data ? (
          <ErrorState error={events.error} onRetry={() => events.refetch()} />
        ) : loaded.length === 0 ? (
          <EmptyState icon={<FileCheck />} title={filtered ? "No events match" : "No events"}>
            {filtered ? "Widen the time, or clear a filter." : null}
          </EmptyState>
        ) : (
          <Card>
            <div className="label-mono hidden grid-cols-[48px_150px_minmax(0,.7fr)_minmax(0,1fr)_minmax(0,1.5fr)_64px] gap-3 border-b border-border px-4 py-2 text-[11px] text-muted lg:grid">
              <span>#</span>
              <span>When</span>
              <span>Who</span>
              <span>What happened</span>
              <span>About</span>
              <span className="text-right">Details</span>
            </div>
            <ul>
              {loaded.map((e) => {
                const link = subjectLink(e);
                const expanded = open === e.seq;
                return (
                  <li key={String(e.seq)} className="border-t border-border first:border-t-0">
                    <div className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 px-4 py-2.5 text-[13px] lg:grid-cols-[48px_150px_minmax(0,.7fr)_minmax(0,1fr)_minmax(0,1.5fr)_64px] lg:items-baseline lg:gap-y-0">
                      <span className="font-mono text-[12px] text-muted">{Number(e.seq)}</span>
                      <span className="whitespace-nowrap text-muted">{formatDateTimeSeconds(e.createdAt)}</span>
                      <span className="col-span-2 min-w-0 truncate lg:col-span-1">
                        {e.actorKind === "agent" && e.actorId ? (labels.get(e.actorId) || e.actorName || actorLabel.agent) : e.actorName || actorLabel[e.actorKind] || e.actorKind}
                        <span className="ml-1 text-[11.5px] text-muted">{e.actorKind === "system" ? "" : (actorLabel[e.actorKind] ?? "").toLowerCase()}</span>
                      </span>
                      <span className="col-span-2 min-w-0 lg:col-span-1" title={e.type}>
                        {eventText(e.type, e.payloadJson)}
                        {isDryRun(e.payloadJson) ? (
                          <Badge tone="accent" className="ml-2">
                            dry run
                          </Badge>
                        ) : null}
                      </span>
                      <span className="col-span-2 flex min-w-0 items-center gap-1.5 lg:col-span-1">
                        {e.subjectId ? (
                          <>
                            {link ? (
                              <Link to={link} className="flex min-h-10 min-w-0 items-center underline decoration-border-strong underline-offset-2 hover:decoration-current lg:block lg:min-h-0" title={e.subjectLabel || e.subjectId}>
                                <span className="truncate">{subjectText(e)}</span>
                              </Link>
                            ) : (
                              <span className="min-w-0 truncate" title={e.subjectId}>
                                {subjectText(e)}
                              </span>
                            )}
                            {subject !== e.subjectId ? (
                              <button
                                type="button"
                                className="flex size-10 shrink-0 items-center justify-center rounded-[4px] text-muted hover:bg-sunken hover:text-foreground sm:size-7"
                                aria-label={`Only events about ${e.subjectLabel || e.subjectId}`}
                                title="Only events about this"
                                onClick={() => choose({ subject: e.subjectId })}
                              >
                                <ListFilter className="size-3.5" />
                              </button>
                            ) : null}
                          </>
                        ) : (
                          <span className="text-muted">-</span>
                        )}
                      </span>
                      <span className="col-span-2 lg:col-span-1 lg:text-right">
                        <button
                          type="button"
                          aria-expanded={expanded}
                          aria-controls={`event-${e.seq}`}
                          onClick={() => setOpen(expanded ? null : e.seq)}
                          className="inline-flex min-h-10 items-center gap-1 text-[12px] text-muted hover:text-foreground sm:min-h-8"
                        >
                          <ChevronRight className={cn("size-3.5 transition-transform", expanded && "rotate-90")} aria-hidden />
                          {expanded ? "Hide" : "Show"}
                        </button>
                      </span>
                    </div>
                    {expanded ? (
                      <div id={`event-${e.seq}`} className="border-t border-dashed border-border bg-sunken/50 px-4 py-3">
                        <dl className="mb-2 grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-[12.5px]">
                          <dt className="text-muted">Type</dt>
                          <dd className="font-mono">{e.type}</dd>
                          {e.subjectId ? (
                            <>
                              <dt className="text-muted">About</dt>
                              <dd className="flex flex-wrap items-center gap-2 font-mono">
                                {e.subjectKind ? `${e.subjectKind} ` : ""}
                                {e.subjectId}
                                <CopyButton text={e.subjectId} label="Copy the id" />
                              </dd>
                            </>
                          ) : null}
                          {e.runId ? (
                            <>
                              <dt className="text-muted">Run</dt>
                              <dd className="font-mono">{e.runId}</dd>
                            </>
                          ) : null}
                        </dl>
                        <pre className="whitespace-pre-wrap [overflow-wrap:anywhere] font-mono text-[12px] text-muted">{prettyJson(e.payloadJson)}</pre>
                      </div>
                    ) : null}
                  </li>
                );
              })}
            </ul>
          </Card>
        )}
        <MoreFooter
          shown={loaded.length}
          // Unfiltered, the log holds what the verified chain counted.
          total={!filtered && chain.data?.ok ? Number(chain.data.events) : undefined}
          more={!!events.hasNextPage}
          loading={events.isFetchingNextPage}
          onMore={() => events.fetchNextPage()}
          noun="events, newest first"
        />
      </div>
    </div>
  );
}

/**
 * The head to keep. Whoever owns the database could rebuild the chain so that
 * it verifies again; a head kept where they cannot reach shows it, since a
 * rebuilt chain does not hold it. The check runs without this server.
 */
function KeptHead({ head, tenantId, chainFile }: { head: string; tenantId: string; chainFile: string }) {
  const command = `pgmandate verify-export -tenant ${tenantId} -file ${chainFile} -head ${head}`;
  return (
    <div className="min-w-0 basis-full border-t border-border pt-3 text-[13px]">
      <div className="flex flex-wrap items-center gap-2">
        <span className="label-mono text-[11px] text-muted">Head</span>
        <code className="min-w-0 wrap-anywhere font-mono text-[12px]">{head}</code>
        <CopyButton text={head} label="Copy the head" />
      </div>
      <p className="mt-1.5 text-muted">
        Keep it somewhere the owner of this server's database cannot reach, such as a ticket or another account's storage. Later, an export
        shows the chain was not rebuilt up to it:
      </p>
      <div className="mt-1.5 flex items-center gap-2">
        <pre className="min-w-0 flex-1 overflow-x-auto rounded-[var(--radius-control)] bg-espresso px-4 py-3 font-mono text-[12px] leading-relaxed text-cream">
          {command}
        </pre>
        <CopyButton text={command} label="Copy the command" />
      </div>
    </div>
  );
}

/** Whether an event is about a dry run: its payload says so. Dry runs are in the log, marked, and never carried out. */
function isDryRun(payloadJson: string) {
  try {
    return (JSON.parse(payloadJson) as { dryRun?: unknown }).dryRun === true;
  } catch {
    return false;
  }
}
