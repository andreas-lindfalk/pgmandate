import type * as React from "react";
import { Badge } from "@/components/ui/primitives";
import type { Delivery } from "@/gen/mandate/v1/proposals_pb";
import { deliveryState, riskLabel, riskTone, statusLabel } from "@/lib/format";

/** A risk, worded the same on every page. No badge for no risk: a record of no action that names none has no action to assess. */
export function RiskBadge({ risk }: { risk: string }) {
  if (!risk) return null;
  return <Badge tone={riskTone[risk] ?? "neutral"}>{riskLabel[risk] ?? risk} risk</Badge>;
}

/** What became of a delivery, worded the same on every page (lib/format.ts); none once it is done. */
export function DeliveryBadge({ delivery }: { delivery?: Delivery }) {
  const state = delivery ? deliveryState[delivery.status] : undefined;
  if (!state) return null;
  return <Badge tone={state.tone}>{state.label}</Badge>;
}

/** What became of a proposal, worded and coloured the same in a list and on the proposal. */
export function StatusBadge({ status, children }: { status: string; children?: React.ReactNode }) {
  const tone = status === "pending" ? "warning" : status === "approved" || status === "executed" || status === "would_allow" ? "success" : "neutral";
  return (
    <Badge tone={tone}>
      {statusLabel[status] ?? status}
      {children}
    </Badge>
  );
}
