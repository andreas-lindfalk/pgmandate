-- name: OverviewCounts :many
-- Proposals made in a window, counted by agent, action, status and whether
-- a dry run, with the newest of each: the overview's tables, worked out in
-- one read. Records of no action are left out.
SELECT p.agent_id, p.action, p.status, p.dry_run, count(*)::bigint AS n, max(p.created_at)::timestamptz AS newest
FROM mandate.proposals p
WHERE p.kind = 'action' AND p.created_at >= @since::timestamptz AND p.created_at < @until::timestamptz
GROUP BY p.agent_id, p.action, p.status, p.dry_run;

-- name: OverviewDeliveryFailures :many
-- Deliveries that ended without being done in the window, counted by agent
-- and action: refused, never sent, or with an unknown outcome.
SELECT p.agent_id, p.action, count(*)::bigint AS n
FROM mandate.deliveries d
JOIN mandate.proposals p ON p.tenant_id = d.tenant_id AND p.id = d.proposal_id
WHERE d.status IN ('unknown', 'refused', 'not_sent') AND d.finished_at >= @since::timestamptz AND d.finished_at < @until::timestamptz
GROUP BY p.agent_id, p.action;

-- name: OverviewDeliveries :many
-- Deliveries that need a person or went wrong, for the overview's list:
-- every one whose outcome is unknown, whenever it ended, first, then those
-- refused or never sent that ended in the window, newest first.
SELECT d.proposal_id, p.agent_id, p.action, p.title, d.status, coalesce(d.last_error, '')::text AS last_error,
    coalesce(d.finished_at, d.created_at)::timestamptz AS at
FROM mandate.deliveries d
JOIN mandate.proposals p ON p.tenant_id = d.tenant_id AND p.id = d.proposal_id
WHERE d.status = 'unknown'
    OR (d.status IN ('refused', 'not_sent') AND d.finished_at >= @since::timestamptz AND d.finished_at < @until::timestamptz)
ORDER BY d.status = 'unknown' DESC, at DESC, d.proposal_id
LIMIT 200;

-- name: OverviewChecks :many
-- The newest check of each proposal checked in the window, for those whose
-- newest check did not attest the facts and has ended: refused or failed
-- outright, or failed in a way a retry may pass once the proposal no longer
-- waits, so no retry comes.
SELECT c.proposal_id, p.agent_id, p.action, p.title, c.outcome, coalesce(c.failure, '')::text AS failure, c.answered_at
FROM (
    SELECT DISTINCT ON (a.proposal_id) a.tenant_id, a.proposal_id, a.outcome, a.failure, a.answered_at
    FROM mandate.attestations a
    WHERE a.answered_at >= @since::timestamptz AND a.answered_at < @until::timestamptz
    ORDER BY a.proposal_id, a.seq DESC
) c
JOIN mandate.proposals p ON p.tenant_id = c.tenant_id AND p.id = c.proposal_id
WHERE c.outcome <> 'attested' AND NOT p.dry_run AND (mandate.check_completed(c.outcome, c.failure) OR p.status <> 'pending')
ORDER BY c.answered_at DESC, c.proposal_id
LIMIT 200;

-- name: OverviewTroubleTotals :one
-- How many deliveries and checks OverviewDeliveries and OverviewChecks
-- would list without their limit, so a list cut short says so.
SELECT
    (SELECT count(*) FROM mandate.deliveries d
        WHERE d.status = 'unknown'
            OR (d.status IN ('refused', 'not_sent') AND d.finished_at >= @since::timestamptz AND d.finished_at < @until::timestamptz))::bigint AS deliveries,
    (SELECT count(*) FROM (
        SELECT DISTINCT ON (a.proposal_id) a.proposal_id, a.outcome, a.failure
        FROM mandate.attestations a
        WHERE a.answered_at >= @since::timestamptz AND a.answered_at < @until::timestamptz
        ORDER BY a.proposal_id, a.seq DESC
    ) c
    JOIN mandate.proposals p ON p.id = c.proposal_id
    WHERE c.outcome <> 'attested' AND NOT p.dry_run AND (mandate.check_completed(c.outcome, c.failure) OR p.status <> 'pending'))::bigint AS checks;
