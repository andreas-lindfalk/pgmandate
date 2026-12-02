-- Lists that hold up in daily use (docs/design-ui-overhaul.md).

-- Evidence's filter by who: the events of one person or agent, newest
-- first, a page at a time. Without it a person's events in a large log are
-- found only by reading the log back from the newest. It is the one index
-- the lists add to the log, and every write to the log pays for it. The
-- other filters need none: by subject, events_subject_idx; by type, read in
-- order of seq; by time, a range of seq (events.Page).
CREATE INDEX events_actor_idx ON mandate.events (tenant_id, actor_id, seq) WHERE actor_id IS NOT NULL;

-- What a person must act on for a delivery to end, said once for the
-- overview, the inbox's Follow up and the alert: settle one whose outcome is
-- unknown, or send again one never sent while it still may be. A delivery
-- never sent past that point is final, as a refusal is: nothing was done,
-- and the agent is told it may propose it again. The intervals are the ones
-- the delivery guard reads (mandate.delivery_timeout and delivery_skew), and
-- a test holds them to deliveries.RequestTimeout and deliveries.Skew
-- (delivery_times_test.go).
CREATE FUNCTION mandate.delivery_needs_person(p_status text, p_not_after timestamptz) RETURNS boolean
LANGUAGE sql STABLE SET search_path = pg_catalog, mandate, pg_temp AS $$
    SELECT p_status = 'unknown' OR (p_status = 'not_sent' AND now() < p_not_after - mandate.delivery_timeout())
$$;
-- When an unknown outcome may be settled: once the receiver can no longer
-- carry it out (deliveries.Delivery.SettleAfter).
CREATE FUNCTION mandate.delivery_settles_from(p_not_after timestamptz) RETURNS timestamptz
LANGUAGE sql IMMUTABLE SET search_path = pg_catalog, mandate, pg_temp AS $$
    SELECT p_not_after + mandate.delivery_timeout() + mandate.delivery_skew()
$$;
-- The last moment one never sent may be sent again (deliveries.Delivery.SendAgainBefore).
CREATE FUNCTION mandate.delivery_sends_until(p_not_after timestamptz) RETURNS timestamptz
LANGUAGE sql IMMUTABLE SET search_path = pg_catalog, mandate, pg_temp AS $$
    SELECT p_not_after - mandate.delivery_timeout()
$$;
GRANT EXECUTE ON FUNCTION mandate.delivery_needs_person(text, timestamptz) TO mandate_app;
GRANT EXECUTE ON FUNCTION mandate.delivery_settles_from(timestamptz) TO mandate_app;
GRANT EXECUTE ON FUNCTION mandate.delivery_sends_until(timestamptz) TO mandate_app;

-- The alert on stuck deliveries counts what a person can and must act on,
-- by the same rule; before, it counted every delivery never sent in the
-- last day, most of them past sending again and so nobody's to act on.
CREATE OR REPLACE FUNCTION mandate.health_counts()
RETURNS TABLE (metric text, tenant_id uuid, label text, value double precision)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, mandate, pg_temp AS $$
    SELECT 'deliveries_stuck', d.tenant_id, d.status, count(*)::double precision
    FROM mandate.deliveries d
    WHERE d.status IN ('unknown', 'not_sent') AND mandate.delivery_needs_person(d.status, d.not_after)
    GROUP BY d.tenant_id, d.status
    UNION ALL
    SELECT 'waiting_oldest_seconds', p.tenant_id, '', extract(epoch FROM now() - min(p.created_at))::double precision
    FROM mandate.proposals p
    WHERE p.status = 'pending' AND NOT p.dry_run AND p.kind = 'action'
    GROUP BY p.tenant_id
    UNION ALL
    SELECT 'budgets_nearly_spent', m.tenant_id, '', count(*)::double precision
    FROM mandate.mandates m
    WHERE m.revoked_at IS NULL AND now() >= m.valid_from AND now() < m.valid_until
        AND mandate.spent_count(m.id) >= 0.8 * m.budget_count
    GROUP BY m.tenant_id
$$;

CREATE OR REPLACE FUNCTION mandate.schema_level() RETURNS int
LANGUAGE sql IMMUTABLE AS 'SELECT 18';
