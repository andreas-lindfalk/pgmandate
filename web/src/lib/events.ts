/**
 * The kinds of event a person filters by, as the table names them. Every
 * event type is in one group (web/eventlimit_test.go holds the groups to eventLabel).
 */
export const eventGroups: { value: string; label: string; types: string[] }[] = [
  { value: "proposed", label: "Proposals made", types: ["proposal.created"] },
  {
    value: "people",
    label: "Decided by a person",
    types: ["proposal.approved", "proposal.rejected", "proposal.dismissed", "proposal.verdict", "proposal.rapid_approvals", "delivery.settled"],
  },
  { value: "mandates", label: "Allowed by a mandate", types: ["proposal.executed", "proposal.would_allow"] },
  {
    value: "waiting",
    label: "Left for a person, expired or withdrawn",
    types: ["proposal.execution_skipped", "proposal.expired", "proposal.withdrawn", "proposal.no_action", "proposal.notified"],
  },
  {
    value: "deliveries",
    label: "Deliveries",
    types: ["delivery.done", "delivery.refused", "delivery.not_sent", "delivery.unknown", "delivery.conflict", "delivery.retried", "delivery.retargeted"],
  },
  { value: "facts", label: "Checks of facts", types: ["proposal.checked"] },
  {
    value: "setup",
    label: "Mandates, actions and agents",
    types: [
      "mandate.granted",
      "mandate.revoked",
      "mandate.examples_set",
      "action.defined",
      "action.changed",
      "action.removed",
      "agent.created",
      "agent.revoked",
      "agent.token_issued",
      "agent.token_revoked",
      "agent.mode_changed",
      "agent.limits_set",
    ],
  },
  { value: "tenant", label: "People and notifications", types: ["tenant.created", "person.added", "person.removed", "person.bound", "notifier.set", "notifier.removed"] },
  { value: "calls", label: "Agent tool calls", types: ["agent.tool_called"] },
];
