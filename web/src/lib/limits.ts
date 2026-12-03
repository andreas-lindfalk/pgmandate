// Counts within rolling windows (docs/design-limits-per-key.md): an action's
// cap per key and a mandate's "at most", as a person reads and writes them.
// The server holds the rules; this words them and reads the forms. It
// imports nothing, so web/limits_test.go runs it as it stands.

/** A count within a rolling window, as the API carries it (mandate.v1.AtMost). */
export type AtMostLike = { count: number | bigint; windowSeconds: number | bigint };

/** The units a window is written in. A day is 24 hours. */
export type WindowUnit = "minutes" | "hours" | "days";

const unitSeconds: Record<WindowUnit, number> = { minutes: 60, hours: 3600, days: 86400 };

export const windowUnits: { value: WindowUnit; label: string }[] = [
  { value: "minutes", label: "minutes" },
  { value: "hours", label: "hours" },
  { value: "days", label: "days" },
];

/** A window is one minute to 366 days of 24 hours, as the server holds it. */
const minWindowSeconds = 60;
const maxWindowSeconds = 366 * 86400;
/** The most a count may be. */
const maxCount = 1_000_000_000;
/** How many "at most" a mandate may have. */
export const maxAtMost = 3;

/**
 * A length of time in whole seconds, in words, in the largest unit that
 * divides it: "90 days", "1 hour", "30 minutes", and "90 minutes" rather
 * than an hour and a half.
 */
export function windowLabel(seconds: number | bigint): string {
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

/** A window as a form holds it: a number and the largest unit that divides it. */
export function windowParts(seconds: number | bigint): { amount: string; unit: WindowUnit } {
  const s = Number(seconds);
  for (const unit of ["days", "hours", "minutes"] as const) {
    if (s >= unitSeconds[unit] && s % unitSeconds[unit] === 0) return { amount: String(s / unitSeconds[unit]), unit };
  }
  // Not a whole minute, which only a write past the server makes: shown as a
  // fraction of one, and not a window the form sends until it is corrected.
  return { amount: String(s / 60), unit: "minutes" };
}

/** The seconds of a window as typed, or null when it is not one: whole minutes, one minute to 366 days, as the server takes it. */
export function windowSecondsOf(amount: string, unit: WindowUnit): number | null {
  if (amount.trim() === "") return null;
  const exact = Number(amount) * unitSeconds[unit];
  const seconds = Math.round(exact);
  if (!Number.isFinite(exact) || Math.abs(exact - seconds) > 1e-6 || seconds % 60 !== 0) return null;
  return seconds >= minWindowSeconds && seconds <= maxWindowSeconds ? seconds : null;
}

/** A count as typed, or null when it is not one: a whole number, 1 to 1000000000. */
export function wholeCount(text: string): number | null {
  if (text.trim() === "") return null;
  const n = Number(text);
  return Number.isInteger(n) && n >= 1 && n <= maxCount ? n : null;
}

/** An "at most" as a form holds it. */
export type AtMostRow = { count: string; amount: string; unit: WindowUnit };

export function atMostRow(a: AtMostLike): AtMostRow {
  return { count: String(a.count), ...windowParts(a.windowSeconds) };
}

/** What a row is sent as, or null while it is not complete. */
export function atMostOf(row: AtMostRow): { count: bigint; windowSeconds: bigint } | null {
  const count = wholeCount(row.count);
  const seconds = windowSecondsOf(row.amount, row.unit);
  return count === null || seconds === null ? null : { count: BigInt(count), windowSeconds: BigInt(seconds) };
}

/** "at most 20 in 1 hour". */
export function atMostText(a: AtMostLike): string {
  return `at most ${String(a.count)} in ${windowLabel(a.windowSeconds)}`;
}

/**
 * A mandate's "at most" as the end of a list in a sentence, with what joins
 * it to the words before: " and at most 20 in 1 hour", or ", at most 20 in 1
 * hour and at most 100 in 1 day". Empty for none.
 */
export function atMostClause(list: readonly AtMostLike[]): string {
  const texts = list.map(atMostText);
  if (texts.length === 0) return "";
  if (texts.length === 1) return ` and ${texts[0]}`;
  return `, ${texts.slice(0, -1).join(", ")} and ${texts[texts.length - 1]}`;
}

/** An action's cap per key in a line: "At most 1 per customer_id in 90 days without a person". */
export function perKeyText(field: string, cap: AtMostLike): string {
  return `At most ${String(cap.count)} per ${field} in ${windowLabel(cap.windowSeconds)} without a person`;
}

/** How many were carried out, as the start of a sentence: "None was", "1 was", "2 were". */
export function carriedOutText(n: number | bigint): string {
  const count = Number(n);
  return count === 0 ? "None was carried out" : `${count} ${count === 1 ? "was" : "were"} carried out`;
}

/** A mandate's "at most" in a link's address: "20/3600,100/86400", count and seconds. */
export function atMostParam(list: readonly AtMostLike[]): string {
  return list.map((a) => `${String(a.count)}/${String(a.windowSeconds)}`).join(",");
}

/** The rows a link's "at most" starts a form from: what does not read as one is left out, and no more than a mandate may have. */
export function atMostFromParam(text: string): AtMostRow[] {
  const rows: AtMostRow[] = [];
  for (const part of text.split(",")) {
    const m = /^(\d+)\/(\d+)$/.exec(part.trim());
    if (!m) continue;
    const row = atMostRow({ count: Number(m[1]), windowSeconds: Number(m[2]) });
    if (atMostOf(row) && rows.length < maxAtMost) rows.push(row);
  }
  return rows;
}

type Schema = { type?: unknown; properties?: Record<string, Schema>; required?: unknown };

/**
 * What a key field may be, read from a payload schema: the fields it
 * requires as a string or an integer, on required objects on the way, as
 * dotted paths. A schema that is not plain (not JSON, or built from
 * references) gives none; the server decides either way.
 */
export function keyFieldCandidates(schemaJson: string): { path: string; type: "string" | "integer" }[] {
  let schema: unknown;
  try {
    schema = JSON.parse(schemaJson);
  } catch {
    return [];
  }
  const out: { path: string; type: "string" | "integer" }[] = [];
  const walk = (node: unknown, prefix: string, depth: number) => {
    if (!node || typeof node !== "object" || Array.isArray(node)) return;
    const { properties, required } = node as Schema;
    if (!properties || typeof properties !== "object" || !Array.isArray(required)) return;
    for (const name of required) {
      if (typeof name !== "string" || !/^[A-Za-z_][A-Za-z0-9_]*$/.test(name) || !Object.hasOwn(properties, name)) continue;
      const sub = properties[name];
      if (!sub || typeof sub !== "object") continue;
      const path = prefix ? `${prefix}.${name}` : name;
      if (sub.type === "string" || sub.type === "integer") out.push({ path, type: sub.type });
      else if (sub.type === "object" && depth < 3) walk(sub, path, depth + 1);
    }
  };
  walk(schema, "", 1);
  return out;
}

/**
 * Where the proposals for a key are listed: History, of the action,
 * searched for the key as its payload writes it, made within the window
 * that ends now. The search reads titles and payloads, so it is the
 * proposals that hold the key, whatever became of them.
 */
export function keyHistoryLink(action: string, keyJson: string, windowSeconds: number | bigint, now: number): string {
  // To the minute, so the address stays the same from one reading of the clock to the next.
  const since = new Date(Math.floor((now - Number(windowSeconds) * 1000) / 60_000) * 60_000);
  return `/inbox?${new URLSearchParams({ view: "history", action, q: keyJson, since: since.toISOString(), span: String(windowSeconds) })}`;
}

/** How much of an "at most" is used within its window now: "3 of 20 used in 1 hour · 17 left". Without a count, the bound alone. */
export function atMostUseText(a: AtMostLike, used: number | bigint | undefined): string {
  if (used === undefined) return `${String(a.count)} in ${windowLabel(a.windowSeconds)}`;
  const left = BigInt(a.count) - BigInt(used);
  return `${String(used)} of ${String(a.count)} used in ${windowLabel(a.windowSeconds)} · ${left > 0n ? `${String(left)} left` : "none left"}`;
}
