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

-- name: OverviewFollowUp :many
-- Deliveries a person must act on for them to end, whenever they ended
-- (mandate.delivery_needs_person): settle an unknown outcome, or send again
-- one never sent while it still may be. The oldest first, as a queue is
-- worked; deliveries_trouble_idx serves the statuses.
SELECT d.proposal_id, p.agent_id, p.action, p.title, d.status, coalesce(d.last_error, '')::text AS last_error,
    coalesce(d.finished_at, d.created_at)::timestamptz AS at, d.url,
    mandate.delivery_settles_from(d.not_after)::timestamptz AS settles_from,
    mandate.delivery_sends_until(d.not_after)::timestamptz AS sends_until
FROM mandate.deliveries d
JOIN mandate.proposals p ON p.tenant_id = d.tenant_id AND p.id = d.proposal_id
WHERE d.status IN ('unknown', 'not_sent') AND mandate.delivery_needs_person(d.status, d.not_after)
ORDER BY at, d.proposal_id
LIMIT 200;

-- name: OverviewAttentionGroups :many
-- What needs attention, counted without a limit, by kind, next step, action
-- and the receiver's host: one line for what one outage left behind.
-- next_step is settle or send_again for what a person must act on, whenever
-- it ended; empty for what went wrong in the window with nothing left to do
-- in pgmandate: a delivery refused, or never sent past sending again, and a
-- check that failed on a proposal already decided. A check on a proposal
-- that still waits is in the inbox, and not here. ready counts those a
-- person can act on now: an unknown outcome once it may be settled.
SELECT t.kind::text AS kind, t.next_step::text AS next_step, t.action::text AS action, t.host::text AS host,
    count(*)::bigint AS n, count(*) FILTER (WHERE t.ready)::bigint AS ready,
    min(t.at)::timestamptz AS oldest, max(t.at)::timestamptz AS newest,
    -- The newest failure recorded, such as a receiver that could not be reached.
    coalesce((array_agg(t.detail ORDER BY t.at DESC) FILTER (WHERE t.detail <> ''))[1], '')::text AS detail
FROM (
    SELECT
        CASE d.status WHEN 'unknown' THEN 'delivery_unknown' WHEN 'refused' THEN 'delivery_refused' ELSE 'delivery_not_sent' END AS kind,
        CASE WHEN d.status = 'unknown' THEN 'settle'
            WHEN mandate.delivery_needs_person(d.status, d.not_after) THEN 'send_again'
            ELSE '' END AS next_step,
        p.action,
        -- The host only: a user and password in the address are never shown.
        coalesce(substring(d.url FROM '^[A-Za-z][A-Za-z0-9+.-]*://(?:[^@/?#]*@)?([^/?#]+)'), '') AS host,
        (d.status <> 'unknown' OR now() >= mandate.delivery_settles_from(d.not_after)) AS ready,
        coalesce(d.finished_at, d.created_at) AS at,
        coalesce(d.last_error, '') AS detail
    FROM mandate.deliveries d
    JOIN mandate.proposals p ON p.tenant_id = d.tenant_id AND p.id = d.proposal_id
    WHERE d.status IN ('unknown', 'refused', 'not_sent')
        AND (mandate.delivery_needs_person(d.status, d.not_after)
            OR (d.finished_at >= @since::timestamptz AND d.finished_at < @until::timestamptz))
    UNION ALL
    SELECT CASE WHEN c.outcome = 'refused' THEN 'check_refused' ELSE 'check_failed' END, '', p.action, '', true, c.answered_at, ''
    FROM (
        SELECT DISTINCT ON (a.proposal_id) a.tenant_id, a.proposal_id, a.outcome, a.answered_at
        FROM mandate.attestations a
        WHERE a.answered_at >= @since::timestamptz AND a.answered_at < @until::timestamptz
        ORDER BY a.proposal_id, a.seq DESC
    ) c
    JOIN mandate.proposals p ON p.tenant_id = c.tenant_id AND p.id = c.proposal_id
    WHERE c.outcome <> 'attested' AND NOT p.dry_run AND p.status <> 'pending'
) t
GROUP BY t.kind, t.next_step, t.action, t.host
ORDER BY t.next_step = '', count(*) DESC, t.kind, t.action, t.host;
