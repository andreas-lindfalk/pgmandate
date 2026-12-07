import type { Mandate } from "@/gen/mandate/v1/mandates_pb";
import { atMostParam } from "@/lib/limits";

/**
 * The address that opens a try of a mandate's terms against the record,
 * filled in, for anyone of the tenant: what a dry run's "would allow"
 * rests on is counted in turn there (docs/design-try-second-round.md, 5).
 */
export function tryLink(mandate: Mandate): string {
  return `/mandates?${new URLSearchParams({
    try: "1",
    agent: mandate.agentId || "*",
    action: mandate.actions.join(","),
    risk: mandate.maxRisk,
    budget: String(mandate.budgetCount),
    condition: mandate.condition,
    at_most: atMostParam(mandate.atMost),
  })}`;
}
