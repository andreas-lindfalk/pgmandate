# An overview, an inbox that fits, and the operational minimum

Status: built.

## Why

After the plain setup, the first-hour walkthrough's watching part still fails its test: an owner answers "what did the rules do?" only by putting it together by hand ([feedback.md](feedback.md#1-december-2026-the-first-hour-from-five-sides)). Both walkers counted proposals per action row by row, found failed deliveries only by opening proposals, and judged each agent from its proposals one by one. The operations review graded backup and restore D, monitoring D and alerting D−: a restore brings back what was revoked after the backup with no word in the docs, failures are logged at INFO without the tenant, and there is nothing to alert on.

This branch shows what happened in one place, and gives an operator what a team needs in its first live week. It adds no concept: each part shows what the database already records.

## What it does

*The list of what needs attention described below was replaced by [design-ui-overhaul.md](design-ui-overhaul.md#what-it-does): what a person must follow up, and what went wrong grouped by kind and receiver.*

**1. An overview, as the first page.** For a window (the last 7 days, the last 30, or all time):
- **Per action and per agent:** proposed, allowed by a mandate (without a person, whatever the receiver then answered), approved by a person, rejected, waiting, expired or withdrawn, failed deliveries, and when last seen. Proposals are counted by when they were made, failed deliveries by when they ended without being done, so a delivery settled later leaves the count. Dry runs are counted apart, and records of no action are left out.
- **Waiting now,** by the families of reasons (docs/model.md), with a link to the inbox's *Needs you*. The inbox does not filter by family yet.
- **Needs attention:** deliveries refused, not sent or with an unknown outcome, checks of facts refused or failed, and proposals waiting because their facts were not confirmed, a claim that disagrees with a fact included; each with a sentence and a link. An unknown outcome and an approval never sent are said to be stuck, since a person must act.
- **Budgets:** mandates in force that have used 80% or more of the month's budget.

It is one call, `ProposalService.GetOverview`, worked out by the database in a few queries that count rather than return proposals. The deliveries in trouble and the checks in the window have indexes of their own (migration `0017`). "All time" counts every proposal the tenant has made, which grows with the tenant; the last 7 and 30 days read only their window.

**2. An inbox that fits.** Two views in place of eleven tabs: *Needs you* (live proposals waiting for a person) and *History*, with a filter by status, dry runs and records of no action included, by agent and by action. The view and the filters are in the address, so a link from the overview opens the inbox as it means. A decision keeps the proposal open, with what came of it, instead of returning to an empty list.

**3. The operational minimum.**
- **Backup and restore** in [running.md](running.md): what to back up (the database with both schemas and the migrations table, the signing key apart from it, the role first on a new cluster), and a runbook for a restore, which takes everything back to the backup's moment: revoke again what was revoked since, or rotate the agent tokens and the signing key; hold the mandates in force back, since their budgets went back too; know that deliveries done since are sent again, which is safe only while receivers keep their delivery ids; and record the restore point and the head after it, since a head kept from after the backup no longer verifies.
- **Failures a person can be paged on:** a delivery attempt that fails, a delivery that ends refused, not sent or unknown, and a check that fails are logged at WARN, with the tenant and the action.
- **Metrics for the alerts,** on an address of their own (`MANDATE_METRICS_ADDR`, off by default), in Prometheus' text form. Each names the alert it feeds, and there are no others. Gauges are read against a threshold, counters by their rate:

| Metric | Kind | Alert |
|---|---|---|
| `pgmandate_jobs_oldest_seconds{queue,state}` | gauge | the job queue is stuck |
| `pgmandate_jobs_failed_last_hour{queue,kind}` | gauge | work keeps failing, and is given up |
| `pgmandate_sweep_last_seconds` | gauge | the sweep has stopped |
| `pgmandate_deliveries_stuck{tenant,status}` | gauge | deliveries wait for a person to settle or send again |
| `pgmandate_waiting_oldest_seconds{tenant}` | gauge | proposals wait for a person too long |
| `pgmandate_budgets_nearly_spent{tenant}` | gauge | mandates are about to stop allowing |
| `pgmandate_db_connections{state}` | gauge | the pool is exhausted |
| `pgmandate_delivery_attempt_failures_total{reason}`, `pgmandate_delivery_ends_total{status}`, `pgmandate_check_failures_total{failure}` | counter | receivers or checkers are failing; deliveries end without being done |

Counts across tenants come from one function of the database's owner (`mandate.health_counts`, migration `0017`) that returns counts and tenant ids, never rows; the application role may call it, which is within the threat model's first limit, and [threat-model.md](threat-model.md) says so. The `tenant` label carries tenant ids into the metrics system, and its series grow with the tenants; `MANDATE_METRICS_TENANTS=false` sums them. The main address answers `/metrics` with 404, not the web app.
- `restart: unless-stopped` in the server's compose file.

## What it does not do

- Charts, a dashboard product, or counters beyond the alerts above.
- A preview of what revoking a mandate would stop: `explain` answers it today.
- Workers per tenant, retries of the database at start, `apply -f`, the stand-in checker (both after the web UI overhaul, [design-ui-overhaul.md](design-ui-overhaul.md)).

## How it is measured

The walkthrough's watching part, on the same seed: each answer found in one place.
