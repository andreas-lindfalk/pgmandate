import type { Proposal } from "@/gen/mandate/v1/proposals_pb";
import { compactJson, topLevelMembers } from "@/lib/json";

/** The most of one value a row shows, so no one value hides the rest. */
const rowValueChars = 40;
/** The most of a payload a row shows when it is not an object to read by key. */
const rowPayloadChars = 140;

/** One label and its value, kept apart so a value can never read as a label. */
export type RunPart = { label: string; value: string };

const cut = (text: string, max: number) => (text.length > max ? `${text.slice(0, max)}…` : text);

/**
 * What would run, in one line: the payload's key values read through the
 * owner's fields for the action, or, for an action with no fields, its own
 * keys, each value cut short. A payload that is not an object is shown as
 * compact JSON, cut short. Never the agent's title: that is the agent's own
 * framing of its request (docs/design-ui-overhaul.md).
 */
export function whatRuns(p: Proposal): { parts: RunPart[] } | { raw: string } {
  if (p.fields.length > 0) return { parts: p.fields.map((f) => ({ label: f.label, value: cut(f.value, rowValueChars) })) };
  const members = topLevelMembers(p.payloadJson);
  if (!members) return { raw: cut(compactJson(p.payloadJson), rowPayloadChars) };
  return { parts: members.map(([key, value]) => ({ label: readableKey(key), value: cut(value, rowValueChars) })) };
}

/** A payload's key as a label: account_id reads "Account id". */
function readableKey(key: string): string {
  const words = key.replace(/[_.-]+/g, " ").trim();
  return words ? words[0].toUpperCase() + words.slice(1) : key;
}
