import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, Bot, Check, CircleCheck, CircleDashed, Inbox, RotateCw, Search, ShieldAlert, X } from "lucide-react";
import * as React from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import { toast } from "sonner";
import { PageHeader } from "@/components/layout/AppShell";
import { DeliveryBadge, RiskBadge, StatusBadge } from "@/components/ui/badges";
import { Button } from "@/components/ui/button";
import { CopyButton } from "@/components/ui/copy-button";
import { Badge, Card, EmptyState, ErrorState, Field, Input, MoreFooter, Skeleton, StaleNote, Textarea } from "@/components/ui/primitives";
import { Select } from "@/components/ui/select";
import type { Event } from "@/gen/mandate/v1/evidence_pb";
import type { Delivery, Facts, Proposal, ShownField } from "@/gen/mandate/v1/proposals_pb";
import { api } from "@/lib/api";
import { errorText } from "@/lib/errors";
import {
  actorLabel,
  eventText,
  flagLabel,
  durationLabel,
  formatDateTime,
  formatRelative,
  hostOf,
  noActionReasonLabel,
  noActionVerdictLabel,
  prettyJson,
  reasonLabel,
  reasons,
  riskLabel,
  shortId,
  statusLabel,
  countOf,
  executions,
  toDate,
  verdictLabel,
} from "@/lib/format";
import { compactJson, rawValueAt, sameJson } from "@/lib/json";
import { carriedOutText, keyHistoryLink, perKeyText, windowLabel } from "@/lib/limits";
import { tryLink } from "@/lib/mandates";
import { agentLabels } from "@/lib/names";
import { whatRuns } from "@/lib/proposals";
import { useSession } from "@/lib/session";
import { cn, singleClick } from "@/lib/utils";

// Two views: what needs a person, and the history, filtered by what became
// of each. Waiting dry runs are in the history: nobody decides them, so
// they stay out of the queue a person works and out of its count. Records
// that an agent proposed nothing are kept apart from proposals.
const needsYou = { key: "pending", label: "Needs you", status: "pending", dryRun: false } as const;
/** Deliveries a person must settle or send again for them to end: a queue too, worked oldest first. */
const followUp = { key: "follow_up", label: "Follow up", status: "" } as const;
/** The inbox's views, in the order of its tabs. */
const views = [
  { key: "needs", label: "Needs you" },
  { key: "followup", label: "Follow up" },
  { key: "history", label: "History" },
] as const;
type View = (typeof views)[number]["key"];
/** What a delivery filter in History is called, when a link sets one. */
const deliveryFilterLabel: Record<string, string> = {
  refused: "refused by the receiver",
  not_sent: "never delivered, too late to send again",
  unknown: "outcome unknown",
};
/** What a change of view clears: History's own filters, which mean nothing in the queues. */
const viewReset = { status: "", q: "", window: "", delivery: "", decided: "", check: "", mandate: "", family: "", since: "", span: "" };
/** What a family of reasons is called, as the overview names it. */
const familyLabel: Record<string, string> = {
  person_decides: "a person always decides",
  attention: "changed, failed or flagged",
  facts: "facts not confirmed",
  no_mandate: "no mandate allows it",
  budget_spent: "limit reached",
};
const uuidPattern = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const history: readonly { key: string; label: string; status: string; dryRun?: boolean; noActions?: boolean }[] = [
  { key: "all", label: "Every proposal", status: "" },
  { key: "executed", label: "Allowed by a mandate", status: "executed" },
  { key: "approved", label: "Approved", status: "approved" },
  { key: "rejected", label: "Rejected", status: "rejected" },
  { key: "withdrawn", label: "Withdrawn", status: "withdrawn" },
  { key: "expired", label: "Expired", status: "expired" },
  { key: "dry_run", label: "Dry runs waiting", status: "pending", dryRun: true },
  { key: "would_allow", label: "Dry runs allowed", status: "would_allow" },
  { key: "dismissed", label: "Dry runs dismissed", status: "dismissed" },
  { key: "no_action", label: "No action", status: "pending", noActions: true },
  { key: "no_action_judged", label: "No action judged", status: "dismissed", noActions: true },
];

/** The time now, read again every `every` milliseconds. */
function useNow(every: number) {
  const [now, setNow] = React.useState(() => Date.now());
  React.useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), every);
    return () => clearInterval(timer);
  }, [every]);
  return now;
}

/** A record that the agent looked at a case and proposed nothing. */
const isNoAction = (p: Proposal) => p.kind === "no_action";

/** What became of a record of no action: the person's verdict, or set aside without one, which nobody can label any more. */
const noActionState = (p: Proposal) =>
  p.status === "pending" ? "Waiting" : p.verdict ? (noActionVerdictLabel[p.verdict.verdict] ?? p.verdict.verdict) : "Set aside";

/** The order of setting a tenant up, shown to an owner until the first two steps are done. */
function SetupCard() {
  const actions = useQuery({ queryKey: ["actions"], queryFn: () => api.actions.listActions({}) });
  const agents = useQuery({ queryKey: ["agents"], queryFn: () => api.agents.listAgents({}) });
  const mandates = useQuery({ queryKey: ["mandates", false], queryFn: () => api.mandates.listMandates({}) });
  if (!actions.data || !agents.data || !mandates.data) return null;
  const hasAction = actions.data.actions.some((a) => !a.builtinOnly);
  const hasAgent = agents.data.agents.some((a) => !a.revokedAt);
  const hasMandate = mandates.data.mandates.length > 0;
  if (hasAction && hasAgent) return null;
  const steps = [
    { done: hasAction, to: "/actions", title: "Define an action", text: "What an agent may ask for, such as tickets.create, and where a decision is sent." },
    { done: hasAgent, to: "/agents", title: "Register an agent and connect it", text: "It gets a token; paste the ready-made line into Claude Code or any MCP client." },
    { done: hasMandate, to: "/mandates", title: "Grant a mandate (optional)", text: "Until you do, every proposal waits here for a person." },
  ];
  return (
    <Card className="mb-6 p-6">
      <p className="label-mono text-accent">Set up</p>
      <h2 className="mt-1 font-serif text-2xl">Three steps to the first proposal</h2>
      <ol className="mt-4 flex flex-col gap-3">
        {steps.map((step, i) => (
          <li key={step.title} className="flex gap-3">
            {step.done ? <CircleCheck className="mt-0.5 size-5 shrink-0 text-success" aria-label="Done" /> : <CircleDashed className="mt-0.5 size-5 shrink-0 text-muted" aria-label="To do" />}
            <div>
              <Link to={step.to} className="font-medium underline decoration-border-strong underline-offset-4 hover:decoration-current">
                {i + 1}. {step.title}
              </Link>
              <p className="text-[13.5px] text-muted">{step.text}</p>
            </div>
          </li>
        ))}
      </ol>
    </Card>
  );
}

/**
 * What a person does next for a delivery to end, in a line; nothing when
 * nothing is left to do (lib/format.ts says what became of it).
 */
function nextStep(delivery?: Delivery): { text: string; now: boolean } | null {
  if (!delivery) return null;
  const host = hostOf(delivery.url);
  if (delivery.status === "unknown") {
    const from = toDate(delivery.settleAfter);
    return from && from > new Date()
      ? { text: `Settle from ${formatDateTime(delivery.settleAfter)} (${formatRelative(delivery.settleAfter)}): nothing to do until then`, now: false }
      : { text: `Ready to settle: check whether ${host} did it`, now: true };
  }
  if (delivery.status === "not_sent") {
    const until = toDate(delivery.sendAgainBefore);
    if (until && until > new Date()) return { text: `Send it again before ${formatDateTime(delivery.sendAgainBefore)}`, now: true };
  }
  return null;
}

function Row({
  proposal,
  agentLabel,
  decider,
  agentRevoked,
  showWaiting,
  selected,
  onSelect,
}: {
  proposal: Proposal;
  agentLabel: string;
  /** Who decided it, for a proposal a person decided. */
  decider?: string;
  /** Whether its agent has been revoked since. */
  agentRevoked?: boolean;
  /** Whether a waiting proposal says so: in History, where it sits among decided ones. */
  showWaiting?: boolean;
  selected: boolean;
  onSelect: () => void;
}) {
  const runs = whatRuns(proposal);
  const step = nextStep(proposal.delivery);
  return (
    <li>
      <button
        type="button"
        onClick={onSelect}
        aria-current={selected || undefined}
        className={cn("flex w-full flex-col gap-1 border-t border-border px-4 py-3 text-left transition-colors hover:bg-row-hover", selected && "bg-selected")}
      >
        {/* The time keeps its place at the top right, however the badges wrap. */}
        <span className="flex items-start gap-2">
        <span className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
          {isNoAction(proposal) ? <Badge tone="accent">no action</Badge> : <span className="font-mono text-[12px] text-accent">{proposal.action}</span>}
          <RiskBadge risk={proposal.risk} />
          {proposal.dryRun && !isNoAction(proposal) ? <Badge tone="accent">dry run</Badge> : null}
          {isNoAction(proposal) && proposal.status !== "pending" ? <Badge tone="neutral">{noActionState(proposal)}</Badge> : null}
          {!isNoAction(proposal) && (proposal.status !== "pending" || showWaiting) ? (
            <StatusBadge status={proposal.status}>{decider ? ` by ${decider}` : ""}</StatusBadge>
          ) : null}
          {proposal.flags.length ? (
            <Badge tone="danger">
              <ShieldAlert /> {flagLabel[proposal.flags[0]] ?? "flagged"}
            </Badge>
          ) : null}
          <DeliveryBadge delivery={proposal.delivery} />
          {agentRevoked ? <Badge tone="danger">agent revoked</Badge> : null}
        </span>
          <span className="shrink-0 whitespace-nowrap pt-0.5 text-[12px] text-muted">{formatRelative(proposal.createdAt)}</span>
        </span>
        {/* What would run leads; the agent's own words follow, marked as theirs. */}
        {isNoAction(proposal) ? (
          <span className="block text-[14px] font-medium">
            Proposed nothing: {(noActionReasonLabel[proposal.noActionReason] ?? proposal.noActionReason).toLowerCase()}
          </span>
        ) : "raw" in runs ? (
          <span className="block break-words font-mono text-[12.5px]">{runs.raw}</span>
        ) : (
          // Each label muted and each value plain: a value never reads as a label.
          <span className="flex flex-wrap gap-x-3 gap-y-0.5 text-[14px]">
            {runs.parts.map((part, i) => (
              <span key={i} className="min-w-0 break-words">
                <span className="text-[12.5px] text-muted">{part.label}</span> <span className="font-medium">{part.value}</span>
              </span>
            ))}
          </span>
        )}
        <span className="block truncate text-[12.5px] text-muted">
          <Bot className="mr-1 inline size-3.5" aria-hidden />
          {agentLabel}: <span className="italic">“{proposal.title}”</span>
        </span>
        {proposal.status === "pending" && proposal.skipReason ? (
          <span className="block text-[12.5px] text-warning-ink">{proposal.skipText || proposal.skipReason}</span>
        ) : null}
        {step ? <span className={cn("block text-[12.5px]", step.now ? "text-danger-ink" : "text-muted")}>{step.text}</span> : null}
      </button>
    </li>
  );
}

function History({ events }: { events: Event[] }) {
  return (
    <ol className="flex flex-col gap-2">
      {events.map((event) => (
        <li key={event.seq} className="flex gap-3 text-[13px]">
          <span className="w-12 shrink-0 font-mono text-[12px] text-muted">#{Number(event.seq)}</span>
          <div className="min-w-0 flex-1">
            <p>
              <span className="font-medium" title={event.type}>
                {eventText(event.type, event.payloadJson)}
              </span>
              <span className="text-muted">
                {" "}
                · {actorLabel[event.actorKind] ?? event.actorKind}
                {event.actorName ? ` ${event.actorName}` : ""} · {formatDateTime(event.createdAt)}
              </span>
            </p>
            <details className="mt-0.5">
              <summary className="flex min-h-10 cursor-pointer items-center text-[12px] text-muted">Details</summary>
              <pre className="mt-1 overflow-x-auto whitespace-pre-wrap [overflow-wrap:anywhere] font-mono text-[12px] text-muted">{prettyJson(event.payloadJson)}</pre>
            </details>
          </div>
        </li>
      ))}
    </ol>
  );
}

function DeliveryCard({
  proposalId,
  delivery,
  onChanged,
  onResolved,
  settledBy,
}: {
  proposalId: string;
  delivery: Delivery;
  onChanged: () => void;
  /** After it is settled or sent again: the next to follow up opens. */
  onResolved?: () => void;
  /** Who settled it, by name. */
  settledBy?: string;
}) {
  // Settling is final and goes in the record, and sending again reaches the
  // receiver: each is asked once more.
  const [settling, setSettling] = React.useState<boolean | null>(null);
  const [sendingAgain, setSendingAgain] = React.useState(false);
  // The clock moves on while the card is open: sending again ends, and
  // settling opens, at a moment the card must notice.
  const [now, setNow] = React.useState(() => new Date());
  React.useEffect(() => {
    const timer = setInterval(() => setNow(new Date()), 15_000);
    return () => clearInterval(timer);
  }, []);
  const sendAgain = useMutation({
    mutationFn: () => api.proposals.redeliverProposal({ id: proposalId }),
    onSuccess: () => {
      setSendingAgain(false);
      toast.success("Sent again");
      onChanged();
      onResolved?.();
    },
    onError: (error) => toast.error("Could not send it again", { description: errorText(error) }),
  });
  const settle = useMutation({
    mutationFn: (done: boolean) => api.proposals.settleDelivery({ id: proposalId, done }),
    onSuccess: () => {
      toast.success("Settled");
      setSettling(null);
      onChanged();
      onResolved?.();
    },
    onError: (error) => toast.error("Could not settle it", { description: errorText(error) }),
  });
  const host = hostOf(delivery.url);
  const attempts = `${delivery.attempts} ${delivery.attempts === 1 ? "attempt" : "attempts"}`;
  const answer = delivery.resultJson ? (
    <pre className="mt-2 overflow-x-auto whitespace-pre-wrap [overflow-wrap:anywhere] font-mono text-[12px]" aria-label="What the receiving system answered">
      {prettyJson(delivery.resultJson)}
    </pre>
  ) : null;
  switch (delivery.status) {
    case "pending":
      return (
        <Card className="bg-sunken p-4 text-[13.5px]">
          Being delivered to {host}
          {delivery.attempts ? ` (${delivery.attempts} of ${delivery.maxAttempts} attempts so far${delivery.lastError ? `: ${delivery.lastError}` : ""})` : ""}. It
          must be carried out by {formatDateTime(delivery.notAfter)}, or not at all.
        </Card>
      );
    case "done":
      return (
        <Card className="bg-sunken p-4 text-[13.5px]">
          <p>
            Carried out by {host} {formatDateTime(delivery.finishedAt)}.
          </p>
          {answer ? <div className="text-muted">{answer}</div> : null}
        </Card>
      );
    case "refused":
      return (
        <Card className="border-warning/30 bg-warning-soft p-4 text-[13.5px] text-warning-ink">
          <p className="font-medium">Decided, but refused by the receiver.</p>
          <p className="mt-1">{host} refused it and did nothing. The refusal is final: it is not sent again. If it is still needed, it must be proposed again.</p>
          {answer ? (
            <>
              <p className="mt-2">Its reason, as it gave it:</p>
              {answer}
            </>
          ) : null}
        </Card>
      );
    case "not_sent": {
      const deadline = toDate(delivery.sendAgainBefore);
      const canSendAgain = !!deadline && deadline > now;
      return (
        <Card className="border-danger/30 bg-danger-soft p-4 text-[13.5px] text-danger-ink">
          <p className="font-medium">{canSendAgain ? "Decided, but it never reached the receiving system." : "Not carried out, and final."}</p>
          <p className="mt-1">
            None of the {attempts} reached {host}
            {delivery.lastError ? `: ${delivery.lastError}` : ""}. Nothing was done there.{" "}
            {canSendAgain
              ? `Send it again once ${host} is back, before ${formatDateTime(delivery.sendAgainBefore)}.`
              : "Its deadline has passed, so it is not sent again. If it is still needed, the agent proposes it again; it has been told it may."}
          </p>
          {canSendAgain ? (
            <ol className="mt-2 flex list-decimal flex-col gap-1 pl-5 text-foreground">
              <li>Make sure {host} is reachable again, or fix the action&rsquo;s address under Actions.</li>
              <li>Send it again, before {formatDateTime(delivery.sendAgainBefore)} ({formatRelative(delivery.sendAgainBefore)}):</li>
            </ol>
          ) : null}
          {canSendAgain ? (
            sendingAgain ? (
              <div className="mt-3 flex flex-col gap-2 rounded-[var(--radius-control)] border border-danger/30 bg-surface p-3 text-foreground">
                <p>Send it to {host} again? It is the same decision, signed for the same delivery id.</p>
                <div className="flex flex-wrap gap-2">
                  <Button variant="primary" size="sm" onClick={singleClick(() => sendAgain.mutate())} loading={sendAgain.isPending}>
                    <RotateCw /> Send it again
                  </Button>
                  <Button variant="ghost" size="sm" autoFocus onClick={() => setSendingAgain(false)}>
                    Cancel
                  </Button>
                </div>
              </div>
            ) : (
              <Button variant="secondary" size="sm" className="mt-3" onClick={() => setSendingAgain(true)}>
                <RotateCw /> Send again
              </Button>
            )
          ) : null}
        </Card>
      );
    }
    case "unknown": {
      const from = toDate(delivery.settleAfter);
      const canSettle = !!from && from <= now;
      return (
        <Card className="border-warning/30 bg-warning-soft p-4 text-[13.5px] text-warning-ink">
          <p className="font-medium">Outcome unknown: {host} took it, and did not say whether it carried it out.</p>
          {canSettle ? null : (
            <p className="mt-2 font-medium text-foreground">
              Nothing to do yet. Until {formatDateTime(delivery.settleAfter)} ({formatRelative(delivery.settleAfter)}) {host} may still carry it out, so
              nobody can say yet what happened. Then:
            </p>
          )}
          <ol className="mt-2 flex list-decimal flex-col gap-2 pl-5 text-foreground">
            <li>
              Look it up in {host} by its delivery id:
              <span className="ml-2 inline-flex flex-wrap items-center gap-2">
                <code className="font-mono text-[12px] [overflow-wrap:anywhere]">{delivery.id}</code>
                <CopyButton text={delivery.id} label="Copy the delivery id" />
              </span>
            </li>
            <li>
              Say what you found{canSettle ? ":" : `, here, from ${formatDateTime(delivery.settleAfter)}:`}
              {settling === null ? (
                <div className="mt-2 flex flex-wrap gap-2">
                  <Button variant="secondary" size="sm" onClick={() => setSettling(true)} disabled={!canSettle} aria-describedby={canSettle ? undefined : "settle-when"}>
                    <Check /> It was carried out
                  </Button>
                  <Button variant="secondary" size="sm" onClick={() => setSettling(false)} disabled={!canSettle} aria-describedby={canSettle ? undefined : "settle-when"}>
                    <X /> It was not carried out
                  </Button>
                </div>
              ) : (
                <div className="mt-2 flex flex-col gap-2 rounded-[var(--radius-control)] border border-warning/40 bg-surface p-3">
                  <p>
                    Settle it as {settling ? "carried out" : "not carried out"} at {host}? It is final, and goes in the record with your name.
                  </p>
                  <div className="flex flex-wrap gap-2">
                    <Button variant="primary" size="sm" onClick={singleClick(() => settle.mutate(settling))} loading={settle.isPending}>
                      Settle as {settling ? "carried out" : "not carried out"}
                    </Button>
                    <Button variant="ghost" size="sm" autoFocus onClick={() => setSettling(null)}>
                      Cancel
                    </Button>
                  </div>
                </div>
              )}
              {canSettle ? null : (
                <p id="settle-when" className="mt-1 text-[12px] text-muted">
                  The buttons open at {formatDateTime(delivery.settleAfter)}.
                </p>
              )}
            </li>
          </ol>
          <details className="mt-3 text-[12.5px]">
            <summary className="flex min-h-10 cursor-pointer items-center">Why it is never sent again, and what {host} said</summary>
            <p className="mt-1">
              It was tried {attempts}
              {delivery.lastError ? ` (${delivery.lastError})` : ""}. Sending it again could do it twice, which can be worse than not at all, so a person
              settles it instead.
            </p>
            {answer ? (
              <>
                <p className="mt-2">What it said:</p>
                {answer}
              </>
            ) : null}
          </details>
        </Card>
      );
    }
    case "settled_done":
    case "settled_not_done":
      return (
        <Card className="bg-sunken p-4 text-[13.5px]">
          <p>
            {delivery.status === "settled_done" ? "Carried out" : "Not carried out"}, as {settledBy || "a person"} settled it after the outcome at{" "}
            {host} was unknown.
          </p>
          {answer ? <div className="text-muted">{answer}</div> : null}
        </Card>
      );
    default:
      return <Card className="bg-sunken p-4 text-[13.5px]">Delivery to {host}: {delivery.status}.</Card>;
  }
}

/**
 * The schema line of the checks. A pending proposal that waits because its
 * payload no longer fits says so, whatever is known about the action. A
 * decided proposal was checked against the schema as it was then, which need
 * not be the schema today.
 */
function schemaCheck(proposal: Proposal, hasSchema: boolean | undefined): { ok: boolean; text: string }[] {
  const pending = proposal.status === "pending";
  if (pending && proposal.skipReason === "payload_invalid") {
    return [{ ok: false, text: "The action's schema has changed since this was proposed, and the payload no longer fits it." }];
  }
  if (hasSchema === undefined) return [];
  if (!hasSchema) return [{ ok: false, text: "The action has no payload schema, so the payload's shape was not checked." }];
  return [{ ok: true, text: pending ? "The payload fits the action's schema." : "The payload fit the action's schema when it was proposed." }];
}

/**
 * What pgmandate itself checked, apart from what the agent claims.
 * hasSchema is undefined while the action is not known yet, and the
 * schema line is then left out rather than guessed.
 */
/** What pgmandate checked of a proposal, each passed or not. */
function checkItems(proposal: Proposal, hasSchema: boolean | undefined): { ok: boolean; text: string }[] {
  const flagged = proposal.flags.length > 0;
  return [
    { ok: true, text: `Proposed by ${proposal.agentName || shortId(proposal.agentId)}, with that agent's own token.` },
    ...schemaCheck(proposal, hasSchema),
    flagged
      ? { ok: false, text: "What the agent wrote holds text that tries to steer a model: the risk is high and no mandate allows it." }
      : { ok: true, text: "No known phrasing that tries to steer a model was found. This is a tripwire, not a guarantee." },
    { ok: true, text: `The risk, ${riskLabel[proposal.risk]?.toLowerCase() ?? proposal.risk}, is set by the action and these checks, not by the agent.` },
  ];
}

function Checks({ proposal, hasSchema }: { proposal: Proposal; hasSchema: boolean | undefined }) {
  const items = checkItems(proposal, hasSchema);
  return (
    <section aria-labelledby="checks-heading">
      <p id="checks-heading" className="label-mono mb-2 text-[12px] text-muted">
        Checked by pgmandate
      </p>
      <ul className="flex flex-col gap-1 text-[13.5px]">
        {items.map((item) => (
          <li key={item.text} className="flex items-start gap-2">
            {item.ok ? (
              <CircleCheck className="mt-0.5 size-4 shrink-0 text-success" aria-label="Checked" />
            ) : (
              <ShieldAlert className="mt-0.5 size-4 shrink-0 text-danger" aria-label="Look closer" />
            )}
            <span>{item.text}</span>
          </li>
        ))}
      </ul>
    </section>
  );
}

/**
 * What the agent proposed, or recorded it would not, for the case this
 * proposal belongs to, newest first, this one among them: what each
 * became, and which a later run tried again. An attempt is a run's, so
 * one run's proposals are counted as proposals, not attempts, and records
 * of no action as such. The case is the agent's own name for it, so
 * another agent's attempts are not here (docs/design-try-second-round.md, 1).
 */
function CaseAttempts({ proposal, attempts, more }: { proposal: Proposal; attempts: Proposal[]; more: boolean }) {
  const all = `/inbox?view=history&case=${encodeURIComponent(proposal.caseRef)}&agent=${proposal.agentId}`;
  // Each kind counted as itself, so the count agrees with History, which
  // lists records of no action under their own filter.
  const noActions = attempts.filter(isNoAction).length;
  const kinds = [
    attempts.length > noActions ? countOf(attempts.length - noActions, "proposal", "proposals") : "",
    noActions ? countOf(noActions, "record of no action", "records of no action") : "",
  ]
    .filter(Boolean)
    .join(" and ");
  return (
    <section aria-labelledby="case-heading">
      <p id="case-heading" className="label-mono mb-2 text-[12px] text-muted">
        {more ? `The ${attempts.length} newest, ${kinds},` : kinds} at case{" "}
        <span className="font-mono normal-case [overflow-wrap:anywhere]">{proposal.caseRef}</span>
      </p>
      <Card>
        <ol className="[&>li:first-child]:border-t-0">
          {attempts.map((a) => {
            const self = a.id === proposal.id;
            return (
              <li key={a.id} className="border-t border-border">
                <Link
                  to={`/inbox/${a.id}${window.location.search}`}
                  aria-current={self || undefined}
                  className={cn("flex flex-wrap items-center gap-x-2 gap-y-1 px-4 py-2.5 text-[13px] hover:bg-row-hover", self && "bg-selected")}
                >
                  {isNoAction(a) ? (
                    <>
                      <Badge tone="accent">no action</Badge>
                      <Badge tone={a.status === "pending" ? "warning" : "neutral"}>{noActionState(a)}</Badge>
                    </>
                  ) : (
                    <>
                      <span className="font-mono text-[12px] text-accent">{a.action}</span>
                      <StatusBadge status={a.status} />
                    </>
                  )}
                  {a.earlierAttempt ? (
                    <span className="text-[12px] text-muted" title="The agent made another attempt at this case later">
                      tried again later
                    </span>
                  ) : null}
                  <span className="ml-auto whitespace-nowrap text-[12px] text-muted">
                    {self ? "this one · " : ""}
                    {a.runId ? `run ${a.runId} · ` : ""}
                    {formatDateTime(a.createdAt)}
                  </span>
                </Link>
              </li>
            );
          })}
        </ol>
      </Card>
      <p className="mt-2 text-[12.5px] text-muted">
        {more ? "Older ones are not shown here. " : ""}
        <Link to={all} className="underline underline-offset-2 hover:text-foreground">
          List the case in History
        </Link>
        , records of no action under their own filter.
      </p>
    </section>
  );
}

/** The agent's account: its rationale, what it says it looked at, and who
 * wrote it. It argues for the proposal, so it comes after the facts,
 * folded, in the agent's colour, and hidden when it was flagged. */
function Account({ proposal }: { proposal: Proposal }) {
  const flagged = proposal.flags.length > 0;
  const [open, setOpen] = React.useState(false);
  const [revealed, setRevealed] = React.useState(false);
  // Revealing unmounts the button that had focus: the text it revealed takes it.
  const text = React.useRef<HTMLParagraphElement>(null);
  React.useEffect(() => {
    if (revealed) text.current?.focus();
  }, [revealed]);
  const provenance = proposal.provenance;
  const written = [
    provenance?.client ? `${provenance.client}${provenance.clientVersion ? ` ${provenance.clientVersion}` : ""}` : "",
    provenance?.model ? `model ${provenance.model}` : "",
    provenance?.agentVersion ? `agent ${provenance.agentVersion}` : "",
  ].filter(Boolean);
  const long = proposal.rationale.length > 400 || proposal.evidence.length > 0;
  return (
    <section aria-labelledby="account-heading">
      <p id="account-heading" className="label-mono mb-2 flex items-center gap-1.5 text-[12px] text-ai">
        <Bot className="size-3.5" aria-hidden /> Claimed by the agent, not checked
      </p>
      {!proposal.rationale ? (
        <p className="text-[13.5px] text-muted">No rationale: this was proposed before agents had to give one.</p>
      ) : flagged && !revealed ? (
        <Card className="bg-danger-soft p-4 text-[13.5px] text-danger-ink">
          The agent's account holds text that tries to steer a model, so it is hidden. Read it knowing that.
          <Button variant="secondary" size="sm" className="mt-3 block" onClick={() => setRevealed(true)}>
            Show the flagged text
          </Button>
        </Card>
      ) : (
        <Card className="border-l-2 border-l-ai bg-ai-soft/40 p-4">
          <p
            id="account-text"
            ref={text}
            tabIndex={-1}
            className={cn("whitespace-pre-wrap text-[14px] leading-relaxed outline-none", !open && long && "line-clamp-4")}
          >
            {proposal.rationale}
          </p>
          {open && proposal.evidence.length > 0 ? (
            <div className="mt-4">
              <p className="label-mono mb-2 text-[11px] text-muted">What it says it looked at</p>
              <ul className="flex flex-col gap-2">
                {proposal.evidence.map((e, i) => (
                  <li key={i} className="text-[13.5px]">
                    <span className="font-medium">{e.source}</span>
                    {e.ref ? <span className="ml-2 [overflow-wrap:anywhere] font-mono text-[12px] text-muted select-all">{e.ref}</span> : null}
                    <p className="text-muted">{e.summary}</p>
                  </li>
                ))}
              </ul>
            </div>
          ) : null}
          {long ? (
            <Button variant="ghost" size="sm" className="mt-2 -ml-2" aria-expanded={open} aria-controls="account-text" onClick={() => setOpen(!open)}>
              {open ? "Show less" : proposal.evidence.length > 0 ? `Read it all, with ${countOf(proposal.evidence.length, "reference", "references")}` : "Read it all"}
            </Button>
          ) : null}
          <p className="mt-3 text-[12px] text-muted">
            Written by the agent{written.length ? ` (${written.join(", ")})` : ""}. The references are text to look up yourself, never links.
          </p>
        </Card>
      )}
    </section>
  );
}

/**
 * The action's fields, read from the payload: the owner's label, the
 * agent's value, and the owner's link with the value in it. The host is
 * shown beside a link, since it is the owner's and says where it goes.
 */
function FieldsCard({ fields }: { fields: Pick<ShownField, "path" | "label" | "value" | "link">[] }) {
  return (
    <Card className="p-4">
      <dl className="grid grid-cols-[minmax(0,auto)_minmax(0,1fr)] items-baseline gap-x-4 gap-y-2 text-[13.5px]">
        {fields.map((f) => (
          <React.Fragment key={f.path}>
            <dt className="label-mono text-[11px] text-muted" title={f.path}>
              {f.label}
            </dt>
            <dd className="min-w-0 break-words font-mono text-[12.5px]">
              {f.link ? (
                <>
                  <a href={f.link} target="_blank" rel="noopener noreferrer" className="underline underline-offset-2" title={f.link}>
                    {f.value}
                  </a>
                  <span className="ml-2 font-sans text-[12px] text-muted">{hostOf(f.link)}</span>
                </>
              ) : (
                f.value
              )}
            </dd>
          </React.Fragment>
        ))}
      </dl>
    </Card>
  );
}

/** A value as the page shows it: as written, every digit kept (lib/json.ts), or "nothing". */
const shown = (raw: string | undefined) => (raw === undefined ? "nothing" : raw);

/**
 * What the system that holds the data attests, beside what the agent
 * claims: the facts of the newest completed check, who signed them and
 * when, where they were read, and every paired claim that disagrees. The
 * facts are the system's own data, shown escaped.
 */
function FactsCard({ facts, proposedPayloadJson, pending }: { facts: Facts; proposedPayloadJson: string; pending: boolean }) {
  const checks = `${facts.checks} ${facts.checks === 1 ? "check" : "checks"}`;
  if (facts.outcome === "checking") {
    return <Card className="p-4 text-[13.5px] text-muted">Being checked with the system that holds the data ({checks} so far).</Card>;
  }
  if (facts.outcome !== "attested") {
    return (
      <Card className="bg-warning-soft p-4 text-[13.5px] text-warning-ink">
        {facts.outcome === "refused" ? "The checker refused: the payload names nothing it holds, or a time it cannot answer for." : `No facts: ${facts.failureText}.`}
        {facts.refusalJson ? <pre className="mt-2 overflow-x-auto whitespace-pre-wrap [overflow-wrap:anywhere] font-mono text-[12px]">{prettyJson(facts.refusalJson)}</pre> : null}
        <span className="mt-1 block text-[12px]">{checks}.</span>
      </Card>
    );
  }
  return (
    <Card className="p-4 text-[13.5px]">
      <p className="label-mono mb-2 text-[12px] text-muted">Facts from the system</p>
      {facts.disagreeing.length > 0 ? (
        <ul className="mb-3 flex flex-col gap-1 text-danger-ink">
          {facts.disagreeing.map((pair) => (
            <li key={pair.claim}>
              The agent claims <span className="font-mono text-[12.5px]">{pair.claim}</span> is {shown(rawValueAt(proposedPayloadJson, pair.claim))}; the
              system says <span className="font-mono text-[12.5px]">{pair.fact}</span> is {shown(rawValueAt(facts.valuesJson, pair.fact))}.
            </li>
          ))}
        </ul>
      ) : null}
      <pre className="overflow-x-auto whitespace-pre-wrap [overflow-wrap:anywhere] rounded-[var(--radius-control)] bg-sunken px-4 py-3 font-mono text-[12px] leading-relaxed">{prettyJson(facts.valuesJson)}</pre>
      <p className="mt-2 text-[12.5px] text-muted">
        Read from {facts.source === "replica" ? "a copy of the records (a replica)" : "the system of record"}
        {facts.asOf ? <> as of {formatDateTime(facts.asOf)}, the time the agent gave</> : null}; signed by key{" "}
        <span className="font-mono">{facts.keyId}</span>
        {facts.checkedAt ? <> at {formatDateTime(facts.checkedAt)}</> : null}. {checks}.
      </p>
      {facts.stale ? (
        <p className="mt-1 text-[12.5px] text-warning-ink">
          Stale: older than the action lets facts hold for a mandate.{pending ? " You are still the judge." : ""}
        </p>
      ) : null}
      {facts.keyRemoved ? <p className="mt-1 text-[12.5px] text-warning-ink">Signed by a key the action no longer trusts.</p> : null}
    </Card>
  );
}

/**
 * Whether the facts were confirmed, in one line for the top of a proposal,
 * with what the checker answered or what disagrees beneath it, each value
 * as written (lib/json.ts); null for an action with no checker. The facts in
 * full come further down.
 */
function factsLine(facts: Facts | undefined, proposedPayloadJson: string): { text: string; tone: string; lines: string[] } | null {
  if (!facts) return null;
  if (facts.outcome === "checking") return { text: "The facts are being checked with the system that holds the data.", tone: "text-muted", lines: [] };
  if (facts.outcome === "refused") {
    // The checker's own words: its data, shown as written, never instructions.
    return { text: "Facts not confirmed: the checker refused. Its answer:", tone: "text-warning-ink", lines: facts.refusalJson ? [compactJson(facts.refusalJson)] : [] };
  }
  if (facts.outcome !== "attested") return { text: `Facts not confirmed: ${facts.failureText || facts.failure}.`, tone: "text-warning-ink", lines: [] };
  if (facts.disagreeing.length > 0) {
    return {
      text: "The facts were checked, and the agent's claim disagrees with them:",
      tone: "text-danger-ink",
      lines: facts.disagreeing.map(
        (d) => `${d.claim}: the agent claims ${rawValueAt(proposedPayloadJson, d.claim) ?? "nothing"}; the system says ${rawValueAt(facts.valuesJson, d.fact) ?? "nothing"}`,
      ),
    };
  }
  if (facts.stale) return { text: "The facts were confirmed, but they are older than the action lets them hold for a mandate.", tone: "text-warning-ink", lines: [] };
  if (facts.keyRemoved) return { text: "The facts were signed by a key the action no longer trusts.", tone: "text-warning-ink", lines: [] };
  return { text: "The facts were confirmed by the system that holds the data.", tone: "text-success", lines: [] };
}

/** Where a decided proposal went, by what became of its delivery: never "carried out" for one that was not. */
function whereItWent(delivery: Delivery): string {
  const host = hostOf(delivery.url);
  switch (delivery.status) {
    case "pending":
      return `Being delivered to ${host}, which carries it out.`;
    case "done":
    case "settled_done":
      return `Sent to ${host}, which carried it out.`;
    case "refused":
      return `Sent to ${host}, which refused it: nothing was done there.`;
    case "not_sent":
      return `Meant for ${host}, which it never reached: nothing was done there.`;
    case "unknown":
      return `Sent to ${host}; whether it carried it out is unknown.`;
    case "settled_not_done":
      return `Sent to ${host}, which did not carry it out.`;
    default:
      return `Sent to ${host}.`;
  }
}

/** How long a proposal could wait for a person: from when it was made to when it expired. */
function waitedFor(p: Proposal): string {
  const made = toDate(p.createdAt);
  const until = toDate(p.expiresAt);
  return made && until ? durationLabel(Math.round((until.getTime() - made.getTime()) / 1000)) : "its time";
}

/**
 * What was carried out for a waiting proposal's key, under its action's cap
 * per key (docs/design-limits-per-key.md, 6): the cap, how many within the
 * window, when the window next has room, and where those proposals are. A
 * person is not held to the cap, so nothing here stands in the way of an
 * approval.
 */
function KeyUse({ proposal, now, dry }: { proposal: Proposal; now: number; dry: boolean }) {
  const use = proposal.perKey;
  if (!use?.cap) return null;
  const span = windowLabel(use.cap.windowSeconds);
  return (
    <div className="flex flex-col gap-1 text-[12.5px]">
      <p>
        <span className="font-medium">{perKeyText(use.field, use.cap)}:</span> the action&rsquo;s cap per key.
      </p>
      {use.keyJson ? (
        <p>
          {carriedOutText(use.carriedOut)} for <code className="font-mono text-[12px] [overflow-wrap:anywhere]">{use.keyJson}</code> in the last {span}
          {use.roomAt ? `; the window next has room on ${formatDateTime(use.roomAt)} (${formatRelative(use.roomAt)}).` : "; the window has room now."}
        </p>
      ) : (
        <p>This proposal names no {use.field}, so nothing is counted for it.</p>
      )}
      {dry ? null : <p>A person is not held to the cap: you can approve it as any other.</p>}
      {use.keyJson ? (
        <p>
          <Link
            to={keyHistoryLink(proposal.action, use.keyJson, use.cap.windowSeconds, now)}
            className="inline-flex min-h-10 items-center font-medium underline underline-offset-2 [overflow-wrap:anywhere] sm:min-h-0"
          >
            Proposals of {proposal.action} that hold {use.keyJson}, made in the last {span}
          </Link>
        </p>
      ) : null}
    </div>
  );
}

/** What a person would have done, in words. */
const wouldHave: Record<string, string> = { approve: "approved it", edit: "approved it with changes", reject: "rejected it" };

/** The option a live rejection takes when no reason is given: the select cannot hold an empty value. */
const noReason = "none";

/** The option a rejected record of no action takes when the person names no action. */
const noExpected = "-";

function Detail({ id, onDecided }: { id: string; onDecided: () => void }) {
  const queryClient = useQueryClient();
  const one = useQuery({ queryKey: ["proposal", id], queryFn: () => api.proposals.getProposal({ id }), refetchInterval: 5_000 });
  const actions = useQuery({ queryKey: ["actions", "all"], queryFn: () => api.actions.listActions({ includeRemoved: true }) });
  const agentList = useQuery({ queryKey: ["agents"], queryFn: () => api.agents.listAgents({}) });
  const persons = useQuery({ queryKey: ["persons"], queryFn: () => api.persons.listPersons({}) });
  // The mandate a dry run would have been allowed under, ended or not, to
  // try its terms against the record: read only for such a dry run.
  const basisMandateId = one.data?.proposal?.dryRun ? (one.data.proposal.executionBasis?.mandateId ?? "") : "";
  const basisRead = useQuery({
    queryKey: ["mandates", "one", basisMandateId],
    queryFn: () => api.mandates.getMandate({ id: basisMandateId }),
    enabled: !!basisMandateId,
    retry: false,
  });
  const basisMandate = basisRead.data?.mandate;
  const session = useSession();
  // The clock, read every 15 seconds: settling opens at a moment the page must notice.
  const now = useNow(15_000);
  const [note, setNote] = React.useState("");
  const [reason, setReason] = React.useState("");
  // What a person would have done with a dry run, and on an edit the
  // payload they would have approved.
  const [verdict, setVerdict] = React.useState("");
  const [verdictPayload, setVerdictPayload] = React.useState("");
  // On a rejected record of no action, the action that should have been
  // proposed; empty when the person does not say.
  const [expectedAction, setExpectedAction] = React.useState("");
  // The server asks for a confirmation the page did not foresee, such as
  // an edit its own assessment makes high risk: then the page asks too.
  const [confirmAsked, setConfirmAsked] = React.useState(false);
  const [editing, setEditing] = React.useState(false);
  const [payload, setPayload] = React.useState("");
  const [confirm, setConfirm] = React.useState(false);
  // After a decision the next proposal opens in place of this one; focus
  // moves to its heading instead of being lost with the old buttons.
  const heading = React.useRef<HTMLHeadingElement>(null);
  const loaded = !!one.data;
  React.useEffect(() => {
    if (loaded && (document.activeElement === document.body || document.activeElement === null)) heading.current?.focus();
  }, [loaded]);
  const invalidate = () => {
    queryClient.invalidateQueries({ queryKey: ["proposals"] });
    queryClient.invalidateQueries({ queryKey: ["proposal", id] });
    queryClient.invalidateQueries({ queryKey: ["chain"] });
  };
  const original = one.data?.proposal?.payloadJson ?? "";
  let payloadError = "";
  if (editing) {
    try {
      JSON.parse(payload);
    } catch {
      payloadError = "This is not valid JSON.";
    }
  }
  const changed = editing && !payloadError && !sameJson(payload, original);
  const approve = useMutation({
    // The payload is sent only when it really differs, so looking at it
    // never marks a proposal as edited.
    // A reason goes with an edit; an approval that changes nothing sends none.
    mutationFn: () =>
      api.proposals.approveProposal({ id, note, confirm, payloadJson: changed ? payload : "", reason: changed && reason !== noReason ? reason : "" }),
    onSuccess: () => {
      toast.success(changed ? "Approved with your edits" : "Approved");
      invalidate();
      onDecided();
    },
    onError: (error) => {
      if (errorText(error).includes("confirmed explicitly")) setConfirmAsked(true);
      toast.error("Could not approve", { description: errorText(error) });
    },
  });
  const reject = useMutation({
    mutationFn: () => api.proposals.rejectProposal({ id, note, reason: reason === noReason ? "" : reason }),
    onSuccess: () => {
      toast.success("Rejected");
      invalidate();
      onDecided();
    },
    onError: (error) => toast.error("Could not reject", { description: errorText(error) }),
  });
  // The edited payload is sent only with an edit, and only when it changed.
  let verdictPayloadError = "";
  if (verdict === "edit" && verdictPayload.trim()) {
    try {
      JSON.parse(verdictPayload);
    } catch {
      verdictPayloadError = "This is not valid JSON.";
    }
  }
  const verdictPayloadChanged = verdict === "edit" && !verdictPayloadError && verdictPayload.trim() !== "" && !sameJson(verdictPayload, original);
  const record = useMutation({
    mutationFn: () =>
      api.proposals.recordVerdict({
        id,
        verdict,
        reason: verdict === "approve" ? "" : reason,
        note,
        payloadJson: verdictPayloadChanged ? verdictPayload : "",
        expectedAction: verdict === "reject" && expectedAction !== noExpected ? expectedAction : "",
      }),
    onSuccess: () => {
      toast.success("Verdict recorded");
      invalidate();
      onDecided();
    },
    onError: (error) => toast.error("Could not record the verdict", { description: errorText(error) }),
  });
  const dismiss = useMutation({
    mutationFn: () => api.proposals.dismissProposal({ id, note }),
    onSuccess: () => {
      toast.success("Dismissed");
      invalidate();
      onDecided();
    },
    onError: (error) => toast.error("Could not dismiss", { description: errorText(error) }),
  });

  if (one.isPending) return <Skeleton className="h-64" />;
  // A failed poll keeps the proposal it had, so a review in progress is
  // not taken away; only a first load that fails shows the error.
  if (!one.data) return <ErrorState error={one.error} onRetry={() => one.refetch()} />;
  const p = one.data.proposal!;
  const pending = p.status === "pending";
  const action = actions.data?.actions.find((a) => a.key === p.action);
  // The server says what risk an approval would run at, under the action
  // as it is now; empty when the action is gone and it can only be rejected.
  const approvalRisk = p.approvalRisk || p.risk;
  const raisedToHigh = p.risk !== "high" && approvalRisk === "high";
  const needsConfirm = approvalRisk === "high" || confirmAsked;
  const actionGone = pending && !p.approvalRisk;
  // An action not connected yet: nothing could carry an approval out.
  const notConnected = pending && action?.connector === "none";
  const decision = one.data.history.find((e) =>
    ["proposal.approved", "proposal.rejected", "proposal.withdrawn", "proposal.expired", "proposal.dismissed"].includes(e.type),
  );
  // A dry run is never carried out: a person says what they would have
  // done, or dismisses it.
  const dry = p.dryRun;
  const judging = dry && !p.verdict && (pending || p.status === "would_allow");
  // A record that the agent proposed nothing: nothing to carry out, edit or
  // see in a payload, only whether not acting was right.
  const noAction = isNoAction(p);
  const choices = noAction ? noActionVerdictLabel : verdictLabel;
  const verdictEvent = one.data.history.find((e) => e.type === "proposal.verdict");
  // A live proposal waiting for a person: what to decide comes first, with
  // what would run, why it waits and whether the facts were confirmed, so a
  // decision is never made on its own; the facts in full, the checks and
  // the agent's claims follow (docs/design-ui-overhaul.md).
  const deciding = pending && !dry && !noAction;
  const facts = factsLine(p.facts, p.proposedPayloadJson || p.payloadJson);
  // A delivery a person must settle or send again opens the page, as a
  // decision does: what you do now comes first.
  const following = !!nextStep(p.delivery);
  // An unknown outcome that cannot be settled yet: nothing to do now.
  const settleLater = p.delivery?.status === "unknown" && (toDate(p.delivery.settleAfter)?.getTime() ?? 0) > now;
  const agentRevoked = !!agentList.data?.agents.find((a) => a.id === p.agentId)?.revokedAt;
  const settledBy = p.delivery?.settledBy ? persons.data?.persons.find((x) => x.id === p.delivery?.settledBy)?.name : undefined;
  const deliveryCard = p.delivery ? (
    <DeliveryCard proposalId={p.id} delivery={p.delivery} onChanged={invalidate} onResolved={onDecided} settledBy={settledBy} />
  ) : null;
  // The owner's fields read from the payload that would run: the edit while
  // there is one, as written; a link is left out, since it was made for the
  // value the agent proposed.
  // While editing, the owner's fields are read from the edit: one the
  // reviewer adds shows, one they remove says "nothing", and a link stays
  // only on a value that did not change.
  const shownFields =
    editing && !payloadError
      ? (action?.fields.length ? action.fields : p.fields).flatMap((f) => {
          const before = p.fields.find((s) => s.path === f.path);
          const raw = rawValueAt(payload, f.path);
          if (raw === undefined && !before) return [];
          const value = raw === undefined ? "nothing" : raw.startsWith('"') ? (JSON.parse(raw) as string) : raw;
          return [{ path: f.path, label: f.label, value, link: before && value === before.value ? before.link : "" }];
        })
      : p.fields;
  // What pgmandate found wrong, before the buttons; all of it further down.
  const failedChecks = checkItems(p, actions.data ? !!action?.schemaJson : undefined).filter((c) => !c.ok);
  // Where an approval goes, in a line, in the decision card.
  const destination =
    actionGone || notConnected
      ? ""
      : action?.connector === "webhook" && action.connectorUrl
        ? `An approval is sent to ${hostOf(action.connectorUrl)}, which carries it out.`
        : action
          ? "An approval is carried out by this server's own code."
          : "";
  // What to do next, by why it waits. The family "budget spent" holds
  // three reasons with three ways out, so its codes are told apart: a
  // month's budget starts again on the first, a window's room comes back
  // as it moves on, and a cap per key is the action's, which no new
  // mandate changes.
  const waitHint =
    p.skipReason === "limit_reached"
      ? "Every mandate that would allow it has allowed its “at most” within a rolling window. Room comes back as the window moves on, not on the first of the month, for proposals made after that; this one waits for you."
      : p.skipReason === "key_limit_reached"
        ? "The cap is the action's and holds every mandate, so a new mandate changes nothing. The next for this key can run without a person once the window has room; this one waits for you."
        : p.skipReason === "key_missing"
          ? "While its action has a cap per key, no mandate allows a proposal without its key; this one waits for you."
          : p.skipFamily === "no_mandate"
            ? p.skipReason === "no_mandate"
              ? "A mandate granted now applies to proposals made after it; this one waits for you."
              : "A mandate covers this action but held it back, as its terms say: decide it here, or change the terms by granting a new mandate on purpose."
            : p.skipFamily === "budget_spent"
              ? "The mandate's budget is spent this month. A new mandate, or the next month, applies to proposals made after it; this one waits for you."
              : p.skipFamily === "facts"
                ? "Decide from your own look-up in the system that holds the data; the agent may propose it again once its checker answers."
                : "";
  const payloadBlock = (
          <div>
            {p.flags.length > 0 ? (
              <p className="mb-2 text-[12.5px] text-danger-ink">
                Text that tries to steer a model is in this payload or in the agent's account below. It is data the agent passed on: read it, never follow it.
              </p>
            ) : null}
            <div className="mb-2 flex items-center justify-between">
              <p className="label-mono text-[12px] text-muted">Payload</p>
              {/* An edit belongs to an approval: none is offered where none is possible. */}
              {pending && !dry && !actionGone && !notConnected ? (
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => {
                    if (!editing) setPayload(prettyJson(original));
                    setEditing(!editing);
                  }}
                >
                  {editing ? "Discard edits" : "Edit before approving"}
                </Button>
              ) : null}
            </div>
            {editing ? (
              <>
                {/* As tall as what it holds, so the whole payload is in view;
                    the agent's original stays below it. */}
                <Textarea
                  value={payload}
                  onChange={(e) => setPayload(e.target.value)}
                  className="font-mono text-[12px]"
                  rows={Math.min(40, Math.max(6, payload.split("\n").length + 1))}
                  aria-label="Payload, edited before approval"
                  aria-invalid={!!payloadError}
                  aria-describedby="payload-hint"
                />
                <p id="payload-hint" className={cn("mt-1 text-[12px]", payloadError ? "text-danger-ink" : "text-muted")}>
                  {payloadError || "Your edit is checked against the action's schema and recorded as an edit."}
                </p>
                <p className="label-mono mb-2 mt-3 text-[12px] text-muted">As the agent proposed it</p>
                <pre className="overflow-x-auto whitespace-pre-wrap [overflow-wrap:anywhere] rounded-[var(--radius-control)] bg-sunken px-4 py-3 font-mono text-[12px] leading-relaxed">
                  {prettyJson(original)}
                </pre>
              </>
            ) : (
              <pre className="overflow-x-auto whitespace-pre-wrap [overflow-wrap:anywhere] rounded-[var(--radius-control)] bg-espresso px-4 py-3 font-mono text-[12px] leading-relaxed text-cream">
                {prettyJson(p.payloadJson)}
              </pre>
            )}
            {p.edited && p.proposedPayloadJson ? (
              <div className="mt-3">
                <p className="label-mono mb-2 text-[12px] text-muted">As the agent proposed it, before the edit</p>
                <pre className="overflow-x-auto whitespace-pre-wrap [overflow-wrap:anywhere] rounded-[var(--radius-control)] bg-sunken px-4 py-3 font-mono text-[12px] leading-relaxed">
                  {prettyJson(p.proposedPayloadJson)}
                </pre>
              </div>
            ) : null}
          </div>
  );
  const waitCard = pending && p.skipReason ? (
        <Card className="bg-warning-soft p-4 text-[13.5px] text-warning-ink">
          {dry ? "A person would have decided it" : "Waits for a person"}: {p.skipText || p.skipReason}
          {waitHint && !dry ? <span className="mt-1 block text-[12.5px]">{waitHint}</span> : null}
          {/* Only when no mandate covers it at all. One that turned it down
              (a condition unmet, the risk above it) is named by its term:
              a grant from here would widen what that mandate holds back. */}
          {p.skipReason === "no_mandate" && !dry && session.isOwner && p.risk !== "high" ? (
            <Link
              to={`/mandates?grant=1&agent=${p.agentId}&action=${encodeURIComponent(p.action)}&risk=${p.risk}`}
              className="mt-1 inline-flex min-h-10 items-center text-[12.5px] font-medium underline underline-offset-2 sm:min-h-0"
            >
              Grant a mandate for {p.agentName || "this agent"} · {p.action}
            </Link>
          ) : null}
          {p.unmetConditions.length > 0 ? (
            <ul className="mt-2 flex flex-col gap-1 font-mono text-[12px]">
              {p.unmetConditions.map((line) => (
                <li key={line}>{line}</li>
              ))}
            </ul>
          ) : null}
          {p.perKey?.cap ? (
            <div className="mt-2 border-t border-warning/30 pt-2">
              <KeyUse proposal={p} now={now} dry={dry} />
            </div>
          ) : null}
        </Card>
      ) : pending && p.perKey?.cap ? (
        // No reason yet, or none given: what was carried out for its key is
        // still what the person deciding it should see.
        <Card className="bg-sunken p-4">
          <KeyUse proposal={p} now={now} dry={dry} />
        </Card>
      ) : null;
  const decideForm = pending && !dry ? (
        <div className="flex flex-col gap-3 border-t border-border pt-4">
          <Field label="Note" htmlFor="note" hint="Kept in the audit trail with the decision. Required to reject: the agent and the auditor will read it.">
            <Textarea id="note" value={note} onChange={(e) => setNote(e.target.value)} rows={2} />
          </Field>
          <Field label="Reason, if you reject or edit" htmlFor="reject-reason" hint="A code the agent and the figures can count: wrong amount is not the same as not our policy.">
            <Select
              id="reject-reason"
              value={reason}
              onValueChange={setReason}
              options={[{ value: noReason, label: "No reason given" }, ...reasons]}
              placeholder="Choose a reason"
            />
          </Field>
          {needsConfirm ? (
            <label className="flex min-h-10 items-center gap-2 text-[13.5px]">
              <input type="checkbox" checked={confirm} onChange={(e) => setConfirm(e.target.checked)} />
              {raisedToHigh
                ? "The action has been made high risk since this was proposed. I confirm it."
                : confirmAsked && approvalRisk !== "high"
                  ? "Your edit makes this high risk. I confirm it."
                  : "I confirm this high risk action"}
            </label>
          ) : null}
          <div className="flex gap-2">
            {actionGone || notConnected ? null : (
              <Button variant="success" onClick={() => approve.mutate()} loading={approve.isPending} disabled={(needsConfirm && !confirm) || !!payloadError || !actions.data}
                aria-describedby={payloadError ? "payload-hint" : !actions.data ? "approve-where" : needsConfirm && !confirm ? "approve-why" : undefined}
              >
                <Check /> {changed ? "Approve with edits" : "Approve"}
              </Button>
            )}
            <Button
              variant="danger"
              className="ml-auto"
              onClick={() => reject.mutate()}
              loading={reject.isPending}
              disabled={!note.trim()}
              aria-describedby={note.trim() ? undefined : "reject-why"}
            >
              <X /> Reject
            </Button>
          </div>
          {!actions.data ? (
            <p id="approve-where" className="text-[12px] text-muted">
              {actions.isError ? "Could not load where an approval goes, so it cannot be approved yet." : "Loading where an approval goes…"}
            </p>
          ) : null}
          {needsConfirm && !confirm && !actionGone && !notConnected ? (
            <p id="approve-why" className="text-[12px] text-muted">
              Tick the confirmation above to approve.
            </p>
          ) : null}
          {note.trim() ? null : (
            <p id="reject-why" className="text-[12px] text-muted">
              A rejection needs a note.
            </p>
          )}
        </div>
      ) : null;
  return (
    <div className="flex min-w-0 flex-col gap-5">
      <Link to={`/inbox${window.location.search}`} className="-my-2 flex min-h-11 items-center gap-1 text-[13px] text-muted hover:text-foreground xl:hidden">
        <ArrowLeft className="size-3.5" /> Back to the inbox
      </Link>
      {one.isError ? <StaleNote error={one.error} /> : null}
      <div>
        <div className="flex flex-wrap items-center gap-2">
          {noAction ? <Badge tone="accent">no action</Badge> : <span className="font-mono text-[12px] text-accent">{p.action}</span>}
          <RiskBadge risk={p.risk} />
          {noAction ? <Badge tone={p.status === "pending" ? "warning" : "neutral"}>{noActionState(p)}</Badge> : <StatusBadge status={p.status} />}
          <DeliveryBadge delivery={p.delivery} />
          {agentRevoked ? <Badge tone="danger">agent revoked</Badge> : null}
          {dry && !noAction ? <Badge tone="accent">dry run</Badge> : null}
          {p.flags.map((flag) => (
            <Badge key={flag} tone="danger">
              {flagLabel[flag] ?? flag}
            </Badge>
          ))}
          {p.edited ? <Badge tone="accent">edited by the approver</Badge> : null}
          {p.earlierAttempt ? <Badge tone="neutral">tried again later</Badge> : null}
        </div>
        <h2 ref={heading} tabIndex={-1} className="mt-3 font-serif text-[26px] leading-tight outline-none">
          {noAction ? "The agent proposed nothing" : action?.description || p.action}
        </h2>
        <p className="mt-2 text-[14px]">
          <span className="label-mono mr-2 text-[11px] text-muted">Agent's summary</span>
          {p.title}
        </p>
        <p className="mt-1 text-[13px] text-muted">
          Proposed by {p.agentName || shortId(p.agentId)} · {formatDateTime(p.createdAt)}
          {pending && !noAction ? ` · waits until ${formatDateTime(p.expiresAt)}` : ""}
          {p.runId ? (
            <span title="The agent's own id for the run this proposal belongs to">{` · run ${p.runId}`}</span>
          ) : null}
          {p.caseRef ? (
            <span title="The agent's own id for the case this proposal belongs to, such as a ticket" className="[overflow-wrap:anywhere]">{` · case ${p.caseRef}`}</span>
          ) : null}
        </p>
      </div>

      {following ? (
        <section className="flex flex-col gap-2" aria-labelledby="follow-heading">
          <h3 id="follow-heading" className="font-serif text-[19px]">
            {settleLater ? "What happens next" : "What you do now"}
          </h3>
          {/* What was sent, then what became of it and what to do. */}
          {p.fields.length > 0 ? <FieldsCard fields={p.fields} /> : null}
          {deliveryCard}
        </section>
      ) : null}
      {deciding ? (
        <Card className="flex flex-col gap-4 border-accent/50 p-4 sm:p-5">
          <h3 className="font-serif text-[19px]">What you decide</h3>
          {agentRevoked ? (
            <p className="text-[13.5px] text-danger-ink">Its agent has been revoked since it proposed this. An approval is still carried out.</p>
          ) : null}
          {waitCard}
          {facts ? (
            <div className={cn("text-[13.5px]", facts.tone)}>
              <p>{facts.text}</p>
              {facts.lines.map((line) => (
                <p key={line} className="mt-0.5 font-mono text-[12.5px] [overflow-wrap:anywhere]">
                  {line}
                </p>
              ))}
            </div>
          ) : null}
          <div className="flex flex-col gap-2">
            <p className="label-mono text-[12px] text-muted">What would run{editing ? ", as you edited it" : ""}</p>
            {shownFields.length > 0 ? <FieldsCard fields={shownFields} /> : null}
            {payloadBlock}
          </div>
          {failedChecks.length > 0 ? (
            <ul className="flex flex-col gap-1 text-[13.5px] text-danger-ink">
              {failedChecks.map((c) => (
                <li key={c.text} className="flex items-start gap-2">
                  <ShieldAlert className="mt-0.5 size-4 shrink-0" aria-hidden />
                  <span>{c.text}</span>
                </li>
              ))}
            </ul>
          ) : null}
          {destination ? <p className="text-[13.5px]">{destination}</p> : null}
          {decideForm}
        </Card>
      ) : !following && p.fields.length > 0 ? (
        <FieldsCard fields={p.fields} />
      ) : null}

      {noAction ? (
        <Card className="border-accent/40 p-4 text-[13.5px]">
          <p className="font-medium">{judging ? "A decision not to act, for you to judge." : "A decision not to act."}</p>
          <p className="mt-1 text-muted">
            The agent looked at this case and proposed nothing.{" "}
            {p.action === "none" ? (
              "It found no action that fits."
            ) : (
              <>
                It considered <span className="font-mono text-[12.5px]">{p.action}</span>
                {action?.description ? ` (${action.description.replace(/\.$/, "")})` : ""}.
              </>
            )}{" "}
            {/* "None fits" because none fits says it once. */}
            {p.action === "none" && p.noActionReason === "no_action_fits"
              ? ""
              : `Its reason: ${(noActionReasonLabel[p.noActionReason] ?? p.noActionReason).toLowerCase()}.`}
            {judging ? " Say whether not acting was right; if it should have proposed, say what. It never expires, so an evaluation keeps it." : ""}
          </p>
        </Card>
      ) : dry ? (
        <Card className="border-accent/40 p-4 text-[13.5px]">
          <p className="font-medium">A dry run: nothing here is carried out.</p>
          <p className="mt-1 text-muted">
            The agent is in dry run. It keeps its own credential and does this itself; pgmandate records what it would have decided. A dry run is never
            approved or rejected: say what you would have done, and the record shows where your people and your mandates differ. An owner makes the
            agent live under Agents.
          </p>
        </Card>
      ) : null}
      {following ? null : deliveryCard}
      {deciding ? null : waitCard}
      {p.executionBasis ? (
        <Card className="bg-success-soft p-4 text-[13.5px] text-success">
          {dry ? "Would have been allowed without a person under" : "Allowed without a person under"} the mandate{" "}
          <Link to={`/mandates#mandate-${p.executionBasis.mandateId}`} className="font-medium underline underline-offset-2">
            {p.executionBasis.policyRef}
          </Link>
          , up to {riskLabel[p.executionBasis.maxRisk]?.toLowerCase()} risk (
          <Link to={`/inbox?view=history&mandate=${p.executionBasis.mandateId}`} className="underline underline-offset-2">
            everything it allowed
          </Link>
          ).
          {/* The month's budget, then each "at most" of the mandate, as the execution counted them. */}
          {p.executionBasis.budgets.map((b, i) => (
            <React.Fragment key={`${b.kind}-${i}`}>
              {" "}
              {Number(b.spent ?? 0)} of {executions(b.limit)} {b.kind === "window" ? `in ${windowLabel(b.windowSeconds)}` : "this month"} were used before this one
              {dry ? "; a dry run uses none" : ""}.
            </React.Fragment>
          ))}
          {/* The action's cap per key: the key's field, never its value, which is in the payload. */}
          {p.executionBasis.perKey ? (
            <>
              {" "}
              Under the action&rsquo;s cap, {Number(p.executionBasis.perKey.spent)} of {Number(p.executionBasis.perKey.limit)} per{" "}
              {p.executionBasis.perKey.field} in {windowLabel(p.executionBasis.perKey.windowSeconds)} had been carried out for its key before this one.
            </>
          ) : null}
          {p.executionBasis.condition ? (
            <>
              {" "}
              Its condition held: <code className="font-mono text-[12px]">{p.executionBasis.condition}</code>
            </>
          ) : null}
          {/* What a dry run's "would allow" rests on (docs/design-try-second-round.md, 5). */}
          {dry ? (
            <span className="mt-2 block text-[12.5px]">
              A dry run spends nothing, so each is judged against what live executions have spent: several dry runs can each be allowed the same last
              place in a budget, an &ldquo;at most&rdquo; or a cap. A try counts them in turn
              {basisMandate ? (
                <>
                  :{" "}
                  <Link to={tryLink(basisMandate)} className="font-medium underline underline-offset-2">
                    try this mandate against the record
                  </Link>
                </>
              ) : null}
              .
            </span>
          ) : null}
        </Card>
      ) : null}
      {noAction && p.verdict ? (
        <Card className="bg-sunken p-4 text-[13.5px]">
          {verdictEvent?.actorName || "A person"}{" "}
          {p.verdict.verdict === "approve" ? "agreed that not acting was right" : "says the agent should have proposed"}
          {p.verdict.expectedAction ? (
            <>
              {" "}
              <span className="font-mono text-[12.5px]">{p.verdict.expectedAction}</span>
            </>
          ) : (
            p.verdict.verdict === "approve" ? "" : " something"
          )}
          {p.verdict.reason ? ` (${(reasonLabel[p.verdict.reason] ?? p.verdict.reason).toLowerCase()})` : ""}, {formatDateTime(p.verdict.decidedAt)}
          {p.verdict.note ? `: “${p.verdict.note}”` : "."}
        </Card>
      ) : dry && p.verdict ? (
        <Card className="bg-sunken p-4 text-[13.5px]">
          {verdictEvent?.actorName || "A person"} would have {wouldHave[p.verdict.verdict] ?? p.verdict.verdict}
          {p.verdict.reason ? ` (${(reasonLabel[p.verdict.reason] ?? p.verdict.reason).toLowerCase()})` : ""}, {formatDateTime(p.verdict.decidedAt)}
          {p.verdict.note ? `: “${p.verdict.note}”` : "."}
          {p.verdict.payloadJson ? (
            <div className="mt-3">
              <p className="label-mono mb-2 text-[11px] text-muted">The payload they would have approved</p>
              <pre className="overflow-x-auto whitespace-pre-wrap [overflow-wrap:anywhere] rounded-[var(--radius-control)] bg-espresso px-4 py-3 font-mono text-[12px] leading-relaxed text-cream">
                {prettyJson(p.verdict.payloadJson)}
              </pre>
            </div>
          ) : null}
        </Card>
      ) : null}
      {decision && !(dry && p.verdict) ? (
        <Card className="bg-sunken p-4 text-[13.5px]">
          {p.status === "withdrawn"
            ? `Withdrawn by the agent, ${formatDateTime(p.decidedAt)}`
            : p.status === "expired"
            ? `Expired, ${formatDateTime(p.decidedAt)}: nobody decided it within ${waitedFor(p)}, the longest its action lets a proposal wait, and nothing was done`
            : p.status === "dismissed"
            ? `Dismissed by ${decision.actorName || "a person"}, ${formatDateTime(p.decidedAt)}`
            : `${statusLabel[p.status]} by ${decision.actorName || "a person"}, ${formatDateTime(p.decidedAt)}`}
          {p.decisionNote ? `: “${p.decisionNote}”` : "."}
          {!dry && p.verdict?.reason ? ` Reason: ${(reasonLabel[p.verdict.reason] ?? p.verdict.reason).toLowerCase()}.` : null}
        </Card>
      ) : null}

      {noAction ? null : (
        <>
          {deciding ? null : (
          <div>
            <p className="label-mono mb-2 text-[12px] text-muted">Where it goes</p>
            {/* Where an approval goes depends on the action, so nothing is
                claimed until the actions have loaded. A failed refetch keeps
                the data it had, and that is still shown. */}
            {!dry && !actionGone && !actions.data ? (
              actions.isError ? (
                <ErrorState title="Could not load the action" error={actions.error} onRetry={() => actions.refetch()} />
              ) : (
                <Skeleton className="h-5 w-2/3" />
              )
            ) : (
              <p className="text-[14px]">
                {dry
                  ? "Nowhere: a dry run is never carried out by pgmandate."
                  : notConnected
                  ? "Nowhere yet: the action is not connected to any system. An owner connects it under Actions; until then it can only be rejected."
                  : !pending && p.status !== "approved" && p.status !== "executed"
                  ? "Nowhere: it was not approved, so nothing was sent."
                  : actionGone
                  ? "The action has been removed, so this can only be rejected."
                  : p.delivery && !pending
                    ? whereItWent(p.delivery)
                  : action?.connector === "webhook" && action.connectorUrl
                    ? pending
                      ? `An approval is sent to ${hostOf(action.connectorUrl)}, which carries it out.`
                      : `Sent to ${hostOf(action.connectorUrl)}, which carries it out.`
                    : pending
                      ? "An approval is carried out by this server's own code."
                      : "Carried out by this server's own code."}
              </p>
            )}
          </div>
          )}

          {deciding ? null : payloadBlock}
          {p.facts ? <FactsCard facts={p.facts} proposedPayloadJson={p.proposedPayloadJson || p.payloadJson} pending={pending} /> : null}
          <Checks proposal={p} hasSchema={actions.data ? !!action?.schemaJson : undefined} />
        </>
      )}
      <Account proposal={p} />
      {/* A case of one has nothing more to show than its name above. */}
      {p.caseRef && (one.data.caseAttempts.length > 1 || one.data.moreCaseAttempts) ? (
        <CaseAttempts proposal={p} attempts={one.data.caseAttempts} more={one.data.moreCaseAttempts} />
      ) : null}

      {judging ? (
        <div className="flex flex-col gap-3 border-t border-border pt-5">
          <fieldset>
            <legend className="text-[14px] font-medium">What would you have done?</legend>
            <div className="mt-2 flex flex-wrap gap-2">
              {Object.entries(choices).map(([value, label]) => (
                <label
                  key={value}
                  className={cn(
                    "flex min-h-10 cursor-pointer items-center gap-2 rounded-[var(--radius-control)] border px-3 text-[13.5px]",
                    verdict === value ? "border-accent bg-accent/10" : "border-input-border",
                  )}
                >
                  <input
                    type="radio"
                    name="verdict"
                    value={value}
                    checked={verdict === value}
                    onChange={() => {
                      setVerdict(value);
                      // An edit starts from the payload as the agent proposed it.
                      if (value === "edit" && !verdictPayload) setVerdictPayload(prettyJson(original));
                    }}
                  />
                  {label}
                </label>
              ))}
            </div>
          </fieldset>
          {verdict && verdict !== "approve" ? (
            <Field label="Why" htmlFor="verdict-reason" hint="Counted with the others, so the agent and its rules can be set against them.">
              <Select id="verdict-reason" value={reason === noReason ? "" : reason} onValueChange={setReason} options={reasons} placeholder="Choose a reason" />
            </Field>
          ) : null}
          {noAction && verdict === "reject" ? (
            <Field label="What it should have proposed" htmlFor="verdict-expected" hint="The label an evaluation counts. Optional.">
              <Select
                id="verdict-expected"
                value={expectedAction}
                onValueChange={setExpectedAction}
                options={[
                  { value: noExpected, label: "Not saying" },
                  ...(actions.data?.actions ?? []).filter((a) => a.proposable).map((a) => ({ value: a.key, label: a.key })),
                ]}
                placeholder="Choose an action"
              />
            </Field>
          ) : null}
          {verdict === "edit" ? (
            <Field
              label="The payload you would have approved"
              htmlFor="verdict-payload"
              hint={
                verdictPayloadError ? (
                  <span className="text-danger-ink">{verdictPayloadError}</span>
                ) : (
                  "Change what you would have changed. It is checked against the action's schema and kept with your verdict. Optional."
                )
              }
            >
              <Textarea
                id="verdict-payload"
                value={verdictPayload}
                onChange={(e) => setVerdictPayload(e.target.value)}
                className="font-mono text-[12px]"
                rows={7}
                aria-invalid={!!verdictPayloadError}
              />
            </Field>
          ) : null}
          <Field label="Note" htmlFor="note" hint={pending ? "Kept with your verdict, or with a dismissal. Optional." : "Kept with your verdict. Optional."}>
            <Textarea id="note" value={note} onChange={(e) => setNote(e.target.value)} rows={2} />
          </Field>
          <div className="flex flex-wrap gap-2">
            <Button
              onClick={() => record.mutate()}
              loading={record.isPending}
              disabled={!verdict || (verdict !== "approve" && (!reason || reason === noReason)) || !!verdictPayloadError}
            >
              <Check /> Record the verdict
            </Button>
            {pending ? (
              <Button variant="ghost" className="ml-auto" onClick={() => dismiss.mutate()} loading={dismiss.isPending}>
                <X /> Dismiss without a verdict
              </Button>
            ) : null}
          </div>
        </div>
      ) : null}
      <details>
        <summary className="label-mono flex min-h-10 cursor-pointer items-center text-[12px] text-muted">History, {one.data.history.length} {one.data.history.length === 1 ? "event" : "events"}</summary>
        <div className="mt-2">
          <History events={one.data.history} />
        </div>
      </details>
    </div>
  );
}

/** How many proposals a page of the inbox holds. */
const pageSize = 50;

/** How far back a search in History reads: the server's own default, or any time. */
const searchWindows = [
  { value: "30", label: "Last 30 days" },
  { value: "all", label: "Any time" },
];

export function InboxPage() {
  const { id } = useParams();
  const navigate = useNavigate();
  const session = useSession();
  // The view and the filters are in the address, so a link (from the
  // overview, a mandate or an agent, or shared) opens the inbox as it means.
  const [params, setParams] = useSearchParams();
  const view: View = params.get("view") === "history" ? "history" : params.get("view") === "followup" ? "followup" : "needs";
  const tab = view === "needs" ? needsYou.key : view === "followup" ? followUp.key : (history.find((t) => t.key === params.get("status")) ?? history[0]).key;
  const current = view === "needs" ? needsYou : view === "followup" ? followUp : (history.find((t) => t.key === tab) ?? history[0]);
  // Follow up lists what a person must settle or send again; History can
  // show what became of deliveries, as a link from the overview asks.
  const delivery = view === "followup" ? "follow_up" : view === "history" ? (params.get("delivery") ?? "") : "";
  const decidedBy = view === "history" ? (params.get("decided") ?? "") : "";
  // Made since a moment, as a link from the overview's window asks.
  const sinceParam = view === "history" ? (params.get("since") ?? "") : "";
  const sinceDate = sinceParam && !Number.isNaN(Date.parse(sinceParam)) ? new Date(sinceParam) : undefined;
  // The window "since" stands for, in seconds, when a link from a
  // proposal's cap per key set it; none for the overview's.
  const span = sinceDate ? Number(params.get("span")) || 0 : 0;
  // Why proposals wait, as the overview links ask: Needs you only.
  const family = view === "needs" ? (params.get("family") ?? "") : "";
  const check = view === "history" ? (params.get("check") ?? "") : "";
  const agentId = params.get("agent") ?? "";
  const action = params.get("action") ?? "";
  const mandateId = params.get("mandate") ?? "";
  // An agent's own id for a case, as a proposal's attempts link to it.
  const caseRef = params.get("case") ?? "";
  const query = view === "history" ? (params.get("q") ?? "") : "";
  const anyTime = params.get("window") === "all";
  const search = params.toString() ? `?${params.toString()}` : "";
  // What waits is a queue, worked oldest first (dry runs and records of no
  // action waiting too); the rest reads newest first.
  const oldestFirst = current.status === "pending" || view === "followup";
  // A search reads the last 30 days unless widened: any time is since the
  // epoch, which the server takes as given.
  const since = sinceDate ? timestampFromDate(sinceDate) : query && anyTime ? timestampFromDate(new Date(0)) : undefined;
  const list = useInfiniteQuery({
    queryKey: ["proposals", tab, agentId, action, mandateId, caseRef, delivery, decidedBy, check, family, sinceParam, query, anyTime],
    queryFn: ({ pageParam }) =>
      api.proposals.listProposals({
        status: current.status,
        dryRun: "dryRun" in current ? current.dryRun : undefined,
        noActions: "noActions" in current ? current.noActions : undefined,
        agentId,
        action,
        mandateId,
        caseRef,
        delivery,
        decidedBy,
        check,
        family,
        search: query,
        since,
        limit: pageSize,
        oldestFirst,
        pageToken: pageParam,
      }),
    initialPageParam: "",
    getNextPageParam: (last) => last.nextPageToken || undefined,
    refetchInterval: 10_000,
  });
  const agentList = useQuery({ queryKey: ["agents"], queryFn: () => api.agents.listAgents({}) });
  const labels = agentLabels(agentList.data?.agents ?? []);
  // Both queues say how long they are, whichever view is open.
  // The open view counts what its list shows, every filter applied; the
  // other queue counts with the same agent and action.
  const needsCount = useQuery({
    queryKey: ["proposals", "count", "needs", agentId, action],
    queryFn: () => api.proposals.listProposals({ status: "pending", dryRun: false, agentId, action, limit: 1 }),
    refetchInterval: 15_000,
    enabled: view !== "needs",
  });
  const followCount = useQuery({
    queryKey: ["proposals", "count", "followup", agentId, action],
    queryFn: () => api.proposals.listProposals({ delivery: "follow_up", agentId, action, limit: 1 }),
    refetchInterval: 15_000,
    enabled: view !== "followup",
  });
  const queueCount = (v: View) =>
    v === "history"
      ? 0
      : v === view
        ? total
        : Number((v === "needs" ? needsCount : followCount).data?.total ?? 0);
  // A revoked agent's proposals may still wait, and may still be approved:
  // they are marked.
  const revoked = new Set((agentList.data?.agents ?? []).filter((a) => a.revokedAt).map((a) => a.id));
  // Who decided what, by name, on the rows of History.
  const persons = useQuery({ queryKey: ["persons"], queryFn: () => api.persons.listPersons({}), enabled: view === "history" });
  const people = new Map((persons.data?.persons ?? []).map((p) => [p.id, p.name]));
  const proposals = list.data?.pages.flatMap((page) => page.proposals) ?? [];
  const total = Number(list.data?.pages[0]?.total ?? 0);
  const allActions = useQuery({ queryKey: ["actions", "all"], queryFn: () => api.actions.listActions({ includeRemoved: true }) });
  const mandateRead = useQuery({
    queryKey: ["mandates", "one", mandateId],
    queryFn: () => api.mandates.getMandate({ id: mandateId }),
    enabled: !!mandateId,
    retry: false,
  });
  const mandate = mandateRead.data?.mandate;
  // The panel takes focus when the last waiting proposal is decided, so a
  // keyboard user is not left on the page itself.
  const focusPanel = () => window.setTimeout(() => document.getElementById("inbox-panel")?.focus(), 0);
  const choose = React.useCallback(
    (change: Record<string, string>) => {
      const next = new URLSearchParams(params);
      for (const [key, value] of Object.entries(change)) {
        if (value) next.set(key, value);
        else next.delete(key);
      }
      const query = next.toString() ? `?${next.toString()}` : "";
      // The search alone, as it is typed, replaces the entry and keeps an
      // open proposal open; a change of view or filter is an entry of its
      // own, so Back undoes it.
      const typing = Object.keys(change).length === 1 && "q" in change;
      if (typing) navigate(`${id ? `/inbox/${id}` : "/inbox"}${query}`, { replace: true });
      // An open proposal hides the list on a narrow screen: close it, so the
      // view shows what it says.
      else if (id) navigate(`/inbox${query}`);
      else setParams(next);
    },
    [params, setParams, id, navigate],
  );
  // The search is typed into a field of its own and put in the address a
  // moment after the typing stops.
  const [typed, setTyped] = React.useState(query);
  // When the address changes the search (another view, a link), the field
  // follows it: adjusted while rendering, not in an effect.
  const [shownQuery, setShownQuery] = React.useState(query);
  if (query !== shownQuery) {
    setShownQuery(query);
    setTyped(query);
  }
  React.useEffect(() => {
    // A proposal's id, pasted in, opens that proposal.
    if (uuidPattern.test(typed.trim())) {
      const timer = window.setTimeout(() => {
        const pasted = typed.trim().toLowerCase();
        // Once: the field lets go of the id, so nothing opens it again.
        setTyped("");
        navigate(`/inbox/${pasted}?view=history`);
      }, 350);
      return () => window.clearTimeout(timer);
    }
    if (typed.trim() === query) return;
    const timer = window.setTimeout(() => choose({ q: typed.trim() }), 350);
    return () => window.clearTimeout(timer);
  }, [typed, query, choose, navigate]);
  // After a decision the next waiting proposal opens, so a reviewer can
  // work through the queue without going back to the list; with none left,
  // the decided one stays open, with what came of it.
  const next = () => {
    const at = proposals.findIndex((p) => p.id === id);
    // In Follow up, what still needs a person is what is left to follow up.
    const open = (p: Proposal) => (view === "followup" ? !!nextStep(p.delivery) : p.status === "pending");
    const after = [...proposals.slice(at + 1), ...proposals.slice(0, Math.max(at, 0))].filter((p) => p.id !== id && open(p));
    if ((current.status === "pending" || view === "followup") && after.length) {
      navigate(`/inbox/${after[0].id}${search}`);
    } else {
      focusPanel();
    }
  };
  const filtered = !!(agentId || action || mandateId || caseRef || query || decidedBy || check || family || sinceDate || (view === "history" && delivery));
  return (
    // From 1280px the inbox fills the window like a mail client: the list and
    // the proposal each scroll on their own, and the page itself does not, so
    // no scroll hands over to another half way.
    <div className="xl:flex xl:h-dvh xl:flex-col xl:overflow-hidden">
      <PageHeader
        eyebrow={
          <>
            <Inbox className="size-3.5" /> Proposals
          </>
        }
        title="Inbox"
      />
      {/* On a narrow screen an open proposal takes the page: the list's
          views and filters wait behind "Back to the inbox". */}
      <div className={cn("flex flex-wrap items-end gap-3 border-b border-border px-4 pb-3 sm:px-6 lg:px-8", id && "hidden xl:flex")}>
        <div role="tablist" aria-label="Proposals" className="flex gap-1">
          {views.map(({ key: v, label }) => (
            <button
              key={v}
              id={`view-${v}`}
              type="button"
              role="tab"
              aria-selected={view === v}
              aria-controls="inbox-panel"
              tabIndex={view === v ? 0 : -1}
              onClick={() => choose({ view: v === "needs" ? "" : v, ...viewReset })}
              onKeyDown={(e) => {
                // Arrow keys move between the views, as for any tab list.
                if (e.key !== "ArrowRight" && e.key !== "ArrowLeft") return;
                e.preventDefault();
                const at = views.findIndex((x) => x.key === v);
                const to = views[(at + (e.key === "ArrowRight" ? 1 : views.length - 1)) % views.length].key;
                choose({ view: to === "needs" ? "" : to, ...viewReset });
                document.getElementById(`view-${to}`)?.focus();
              }}
              className={cn("-mb-px border-b-2 px-3 py-3 text-[14px]", view === v ? "border-accent font-medium" : "border-transparent text-muted hover:text-foreground")}
            >
              {label}
              {/* A queue says how long it is. */}
              {v !== "history" && queueCount(v) ? ` (${queueCount(v)})` : ""}
            </button>
          ))}
        </div>
        <div className="flex w-full flex-wrap items-end gap-2 sm:ml-auto sm:w-auto">
          {view === "history" ? (
            <>
              <div className="relative w-full sm:w-72">
                <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted" aria-hidden />
                <Input
                  id="inbox-search"
                  type="search"
                  aria-label="Search titles and payloads"
                  placeholder="Search titles and payloads"
                  value={typed}
                  onChange={(e) => setTyped(e.target.value)}
                  className="pl-9"
                />
              </div>
              {/* A link's "since" already holds the search to its window; the chip below says so and lifts it. */}
              {query && !sinceDate ? (
                <div className="w-full sm:w-36">
                  <Select id="inbox-window" aria-label="How far back to search" value={anyTime ? "all" : "30"} onValueChange={(v) => choose({ window: v === "all" ? "all" : "" })} options={searchWindows} />
                </div>
              ) : null}
              <div className="w-full sm:w-48">
                <Select id="inbox-status" aria-label="Status" value={tab} onValueChange={(v) => choose({ status: v === "all" ? "" : v })} options={history.map((t) => ({ value: t.key, label: t.label }))} />
              </div>
            </>
          ) : null}
          <div className="w-full sm:w-48">
            <Select
              id="inbox-agent"
              aria-label="Agent"
              value={agentId || "*"}
              onValueChange={(v) => choose({ agent: v === "*" ? "" : v })}
              options={[{ value: "*", label: "Every agent" }].concat((agentList.data?.agents ?? []).map((a) => ({ value: a.id, label: labels.get(a.id) ?? a.name })))}
            />
          </div>
          <div className="w-full sm:w-48">
            <Select
              id="inbox-action"
              aria-label="Action"
              value={action || "*"}
              onValueChange={(v) => choose({ action: v === "*" ? "" : v })}
              options={[{ value: "*", label: "Every action" }].concat((allActions.data?.actions ?? []).map((a) => ({ value: a.key, label: a.key })))}
            />
          </div>
        </div>
      </div>
      <div
        id="inbox-panel"
        role="tabpanel"
        tabIndex={-1}
        aria-labelledby={`view-${view}`}
        className="px-4 py-6 outline-none sm:px-6 lg:px-8 xl:flex xl:min-h-0 xl:flex-1 xl:flex-col xl:pb-0"
      >
        {session.isOwner ? <SetupCard /> : null}
        {mandateId ? (
          <p className="mb-4 flex flex-wrap items-center gap-2 text-[13px]">
            <span className="text-muted">What a mandate allowed:</span>
            <Badge tone="accent">{mandate ? mandate.policyRef : shortId(mandateId)}</Badge>
            <button type="button" className="text-[12.5px] text-muted underline underline-offset-2 hover:text-foreground" onClick={() => choose({ mandate: "" })}>
              show every proposal
            </button>
          </p>
        ) : null}
        {caseRef ? (
          <p className="mb-4 flex flex-wrap items-center gap-2 text-[13px]">
            <span className="text-muted">Case:</span>
            <Badge tone="accent">
              <span className="font-mono [overflow-wrap:anywhere]">{caseRef}</span>
            </Badge>
            <span className="text-[12.5px] text-muted">{agentId ? "the agent's own id for it" : "as each agent named it: pick an agent for one agent's case"}</span>
            <button type="button" className="text-[12.5px] text-muted underline underline-offset-2 hover:text-foreground" onClick={() => choose({ case: "" })}>
              show every proposal
            </button>
          </p>
        ) : null}
        {delivery && view === "history" ? (
          <p className="mb-4 flex flex-wrap items-center gap-2 text-[13px]">
            <span className="text-muted">Deliveries:</span>
            <Badge tone="accent">{deliveryFilterLabel[delivery] ?? delivery}</Badge>
            <span className="text-[12.5px] text-muted">whenever they ended, to every receiver</span>
            <button type="button" className="text-[12.5px] text-muted underline underline-offset-2 hover:text-foreground" onClick={() => choose({ delivery: "" })}>
              show every proposal
            </button>
          </p>
        ) : null}
        {family ? (
          <p className="mb-4 flex flex-wrap items-center gap-2 text-[13px]">
            <span className="text-muted">Waiting because:</span>
            <Badge tone="accent">{familyLabel[family] ?? family}</Badge>
            <span className="text-[12.5px] text-muted">among the 500 that have waited longest</span>
            <button type="button" className="text-[12.5px] text-muted underline underline-offset-2 hover:text-foreground" onClick={() => choose({ family: "" })}>
              show every proposal
            </button>
          </p>
        ) : null}
        {sinceDate ? (
          <p className="mb-4 flex flex-wrap items-center gap-2 text-[13px]">
            <span className="text-muted">Made since:</span>
            <Badge tone="accent">{formatDateTime(timestampFromDate(sinceDate))}</Badge>
            <span className="text-[12.5px] text-muted">{span > 0 ? `the last ${windowLabel(span)}, the window of the action's cap per key` : "the overview’s window"}</span>
            <button type="button" className="text-[12.5px] text-muted underline underline-offset-2 hover:text-foreground" onClick={() => choose({ since: "", span: "" })}>
              any time
            </button>
          </p>
        ) : null}
        {decidedBy || check ? (
          <p className="mb-4 flex flex-wrap items-center gap-2 text-[13px]">
            <span className="text-muted">{decidedBy ? "Decided by:" : "Facts:"}</span>
            <Badge tone="accent">{decidedBy ? (people.get(decidedBy) ?? shortId(decidedBy)) : check === "refused" ? "check refused" : "check failed"}</Badge>
            {check ? <span className="text-[12.5px] text-muted">on proposals since decided, whenever checked</span> : null}
            <button type="button" className="text-[12.5px] text-muted underline underline-offset-2 hover:text-foreground" onClick={() => choose({ decided: "", check: "" })}>
              show every proposal
            </button>
          </p>
        ) : null}
        {view === "followup" ? (
          <p className="mb-4 max-w-3xl text-[13.5px] text-muted">
            Deliveries a person must act on for them to end: settle one whose outcome is unknown, once you have checked the receiving system, or send
            one again that never reached it, while it still may be. The oldest first.
          </p>
        ) : null}
        <div className="grid gap-6 xl:min-h-0 xl:flex-1 xl:grid-cols-[minmax(340px,420px)_1fr]">
          <div className={cn("min-w-0 xl:overflow-y-auto xl:overscroll-contain xl:pb-6", id && "hidden xl:block")}>
            {list.isPending ? (
              <Skeleton className="h-40" />
            ) : !list.data ? (
              <ErrorState error={list.error} onRetry={() => list.refetch()} />
            ) : proposals.length === 0 ? (
              <EmptyState
                icon={<Inbox />}
                title={filtered ? "Nothing matches" : view === "needs" ? "Nothing waits for you" : view === "followup" ? "Nothing to follow up" : "Nothing here yet"}
              >
                {view === "needs" && agentList.data?.agents.find((a) => a.id === agentId)?.mode === "dry_run"
                  ? "This agent is in dry run: what it proposes is never carried out, and waits under History, Dry runs waiting."
                  : filtered
                  ? query && !anyTime && !sinceDate
                    ? "The search reads the last 30 days. Search any time, or clear a filter."
                    : "Clear a filter to see more."
                  : view === "needs"
                    ? "When an agent proposes something no mandate covers, it appears here for a person to decide."
                    : view === "followup"
                      ? "No delivery needs a person: nothing to settle or send again."
                      : null}
              </EmptyState>
            ) : (
              <Card>
                {/* Up and down move between the rows; Enter opens one. */}
                <ul
                  className="[&>li:first-child>button]:border-t-0"
                  onKeyDown={(e) => {
                    if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
                    const rows = Array.from(e.currentTarget.querySelectorAll<HTMLButtonElement>(":scope > li > button"));
                    const at = rows.indexOf(document.activeElement as HTMLButtonElement);
                    if (at < 0) return;
                    e.preventDefault();
                    rows[Math.max(0, Math.min(rows.length - 1, at + (e.key === "ArrowDown" ? 1 : -1)))]?.focus();
                  }}
                >
                  {proposals.map((p) => (
                    <Row
                      key={p.id}
                      proposal={p}
                      agentLabel={labels.get(p.agentId) ?? (p.agentName || shortId(p.agentId))}
                      decider={p.decidedBy ? people.get(p.decidedBy) : undefined}
                      agentRevoked={revoked.has(p.agentId)}
                      showWaiting={view === "history"}
                      selected={p.id === id}
                      onSelect={() => navigate(`/inbox/${p.id}${search}`)}
                    />
                  ))}
                </ul>
              </Card>
            )}
            {list.isError && list.data ? <StaleNote error={list.error} className="mt-2" /> : null}
            <MoreFooter
              shown={proposals.length}
              total={total}
              more={!!list.hasNextPage}
              loading={list.isFetchingNextPage}
              onMore={() => list.fetchNextPage()}
              noun={oldestFirst ? "proposals, oldest first" : "proposals, newest first"}
              one="proposal"
            />
          </div>
          {/* The proposal scrolls on its own, beside the list, wherever in the
              list it was picked; a new one opens at its top. */}
          <div key={id ?? "none"} className="min-w-0 xl:overflow-y-auto xl:overscroll-contain xl:pb-6 xl:pr-1">
            {id ? <Detail key={id} id={id} onDecided={next} /> : <p className="hidden pt-10 text-center text-sm text-muted xl:block">Select a proposal.</p>}
          </div>
        </div>
      </div>
    </div>
  );
}
