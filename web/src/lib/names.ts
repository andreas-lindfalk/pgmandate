import type { Agent } from "@/gen/mandate/v1/agents_pb";
import { shortId } from "@/lib/format";

/**
 * What each agent is called where a person picks or reads it. Names are not
 * unique: nothing stops two agents sharing one, so an agent whose name
 * another agent has too is told apart by the start of its id and its mode.
 * A list or a filter holds the id, never the name.
 */
export function agentLabels(agents: readonly Agent[]): Map<string, string> {
  const count = new Map<string, number>();
  for (const a of agents) count.set(a.name, (count.get(a.name) ?? 0) + 1);
  return new Map(
    agents.map((a) => {
      if ((count.get(a.name) ?? 0) < 2) return [a.id, a.name];
      const traits = [shortId(a.id), a.mode === "dry_run" ? "dry run" : "", a.revokedAt ? "revoked" : ""].filter(Boolean);
      return [a.id, `${a.name} (${traits.join(", ")})`];
    }),
  );
}
