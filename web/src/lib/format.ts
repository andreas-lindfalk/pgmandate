import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { timestampDate } from "@bufbuild/protobuf/wkt";

const dateTime = new Intl.DateTimeFormat("en-GB", { dateStyle: "medium", timeStyle: "short" });
const dateTimeSeconds = new Intl.DateTimeFormat("en-GB", { dateStyle: "medium", timeStyle: "medium" });
const dateOnly = new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "short", year: "numeric" });
const relative = new Intl.RelativeTimeFormat("en", { numeric: "auto" });

export function toDate(ts?: Timestamp): Date | null {
  return ts ? timestampDate(ts) : null;
}

export function formatDateTime(ts?: Timestamp) {
  const date = toDate(ts);
  return date ? dateTime.format(date) : "–";
}

/** A time to the second, where the order of what happened within a minute matters, as in the audit trail. */
export function formatDateTimeSeconds(ts?: Timestamp) {
  const date = toDate(ts);
  return date ? dateTimeSeconds.format(date) : "–";
}

export function formatDate(ts?: Timestamp) {
  const date = toDate(ts);
  return date ? dateOnly.format(date) : "–";
}

export function formatRelative(ts?: Timestamp) {
  const date = toDate(ts);
  if (!date) return "";
  const minutes = Math.round((date.getTime() - Date.now()) / 60000);
  if (Math.abs(minutes) < 60) return relative.format(minutes, "minute");
  const hours = Math.round(minutes / 60);
  if (Math.abs(hours) < 24) return relative.format(hours, "hour");
  return relative.format(Math.round(hours / 24), "day");
}

export const riskLabel: Record<string, string> = { low: "Low", medium: "Medium", high: "High" };

export const riskTone: Record<string, "success" | "warning" | "danger"> = { low: "success", medium: "warning", high: "danger" };

export const statusLabel: Record<string, string> = {
  pending: "Waiting",
  approved: "Approved",
  rejected: "Rejected",
  executed: "Allowed by a mandate",
  withdrawn: "Withdrawn",
  expired: "Expired",
  would_allow: "A mandate would allow it",
  dismissed: "Dismissed",
};

/**
 * Why a person edited or rejected, in the server's order: the codes a
 * program counts, with the words a person reads. Held to the server's list
 * (proposals.Reasons) by a test.
 */
export const reasons: { value: string; label: string }[] = [
  { value: "wrong_facts", label: "The facts are wrong" },
  { value: "wrong_amount", label: "The amount is wrong" },
  { value: "wrong_action", label: "Something else was needed" },
  { value: "against_policy", label: "Not what we do" },
  { value: "needs_info", label: "Not enough to decide on" },
  { value: "duplicate", label: "Already done or asked for" },
  { value: "other", label: "Other: the note says" },
];

export const reasonLabel: Record<string, string> = Object.fromEntries(reasons.map((r) => [r.value, r.label]));

/** What a person decided, or on a dry run would have. */
export const verdictLabel: Record<string, string> = { approve: "Approve", edit: "Approve with changes", reject: "Reject" };

/** A verdict on a record of no action: whether not acting was right. There is nothing to edit. */
export const noActionVerdictLabel: Record<string, string> = { approve: "Right not to act", reject: "Should have proposed" };

/** Why an agent proposed nothing. */
export const noActionReasonLabel: Record<string, string> = {
  no_change_needed: "Nothing needed to change",
  already_done: "Already done",
  no_action_fits: "No action fits",
  needs_info: "Not enough to go on",
  against_policy: "Against policy",
  other: "Other",
};

export const flagLabel: Record<string, string> = {
  steering_text: "Text that tries to steer a model",
};

export const actorLabel: Record<string, string> = { person: "Person", agent: "Agent", system: "pgmandate" };

/** Plain words for the events in the audit trail. */
export const eventLabel: Record<string, string> = {
  "tenant.created": "Tenant created",
  "person.added": "Person added",
  "person.removed": "Person removed",
  "person.bound": "Person bound to a sign-in identity",
  "agent.created": "Agent registered",
  "agent.revoked": "Agent revoked",
  "agent.token_issued": "Token issued",
  "agent.token_revoked": "Token revoked",
  "agent.tool_called": "Agent called a tool",
  "action.defined": "Action defined",
  "action.changed": "Action changed",
  "action.removed": "Action removed",
  "mandate.granted": "Mandate granted",
  "mandate.revoked": "Mandate revoked",
  "proposal.created": "Proposal made",
  "proposal.approved": "Approved by a person",
  "proposal.rejected": "Rejected by a person",
  "proposal.executed": "Allowed by a mandate",
  "proposal.execution_skipped": "Left for a person",
  "proposal.rapid_approvals": "Many approvals in a short time",
  "proposal.withdrawn": "Withdrawn by the agent",
  "proposal.expired": "Expired: nobody decided in time",
  "proposal.would_allow": "Dry run: a mandate would allow it",
  "proposal.dismissed": "Dry run dismissed by a person",
  "proposal.verdict": "A person's verdict on a dry run",
  "proposal.no_action": "Dry run: the agent proposed nothing",
  "proposal.checked": "Facts checked with their source",
  "agent.mode_changed": "Agent's mode changed",
  "proposal.notified": "Chat channel told",
  "agent.limits_set": "Agent's limits set",
  "notifier.set": "Notifications set",
  "notifier.removed": "Notifications turned off",
  "delivery.retargeted": "Delivery moved with its action",
  "delivery.done": "Carried out by the receiver",
  "delivery.refused": "Refused by the receiver",
  "delivery.not_sent": "Never delivered",
  "delivery.unknown": "Outcome unknown",
  "delivery.conflict": "An answer came after the attempt was closed",
  "delivery.retried": "Delivery sent again",
  "delivery.settled": "Settled by a person",
};

/**
 * What became of a delivery, worded and coloured once for every page. A
 * state that ends only when a person acts (never delivered, outcome
 * unknown) is danger; one that is final with nothing done is warning.
 */
export const deliveryState: Record<string, { label: string; tone: "neutral" | "warning" | "danger" }> = {
  pending: { label: "Delivering", tone: "neutral" },
  refused: { label: "Refused by the receiver", tone: "warning" },
  not_sent: { label: "Never delivered", tone: "danger" },
  unknown: { label: "Outcome unknown", tone: "danger" },
  settled_not_done: { label: "Not carried out", tone: "warning" },
};

/** A mandate's budget this month, worded once: what is used, of what, and what is left. */
export function budgetText(used: number | bigint, budget: number | bigint) {
  const left = BigInt(budget) - BigInt(used);
  return `${String(used)} of ${executions(budget)} used this month · ${left > 0n ? `${String(left)} left` : "none left"}`;
}

/** The host of a URL, for showing where something goes without the whole address. */
export function hostOf(url: string) {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

/** A length of time in whole seconds, in the largest unit that divides it: "7 days", "90 minutes". */
export function durationLabel(seconds: number | bigint) {
  const s = Number(seconds);
  for (const [size, name] of [
    [86400, "day"],
    [3600, "hour"],
    [60, "minute"],
  ] as const) {
    if (s >= size && s % size === 0) {
      const n = s / size;
      return `${n} ${name}${n === 1 ? "" : "s"}`;
    }
  }
  return `${s} second${s === 1 ? "" : "s"}`;
}

/** A count with its noun: "1 reference", "2 references". */
export function countOf(n: number | bigint, one: string, many: string) {
  const value = Number(n);
  return `${value} ${value === 1 ? one : many}`;
}

/** What a budget allows and has used, from an execution's basis or a mandate. */
export function executions(n: number | bigint) {
  return countOf(n, "execution", "executions");
}

/**
 * An event as a person reads it in a history: its label, and for a check of
 * facts what came of it, so a refused or failed check never reads as one
 * that confirmed the facts.
 */
export function eventText(type: string, payloadJson: string) {
  const label = eventLabel[type] ?? type;
  if (type !== "proposal.checked") return label;
  try {
    const p = JSON.parse(payloadJson) as { outcome?: unknown; failure?: unknown };
    if (p.outcome === "refused") return "Check refused";
    if (p.outcome === "failed") return `Facts check failed${typeof p.failure === "string" && p.failure ? ` (${p.failure})` : ""}`;
  } catch {
    // A payload that does not parse keeps the plain label.
  }
  return label;
}

export const roleLabel: Record<string, string> = { owner: "Owner", reviewer: "Reviewer" };

export { prettyJson } from "@/lib/json";

export function shortId(id: string) {
  return id.slice(0, 8);
}
