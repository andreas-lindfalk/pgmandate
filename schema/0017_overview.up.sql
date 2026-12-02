-- The overview and the operational minimum (docs/design-overview.md).

-- The overview reads the deliveries in trouble and the checks answered in
-- a window: indexes so that it does not read all of a tenant's.
CREATE INDEX deliveries_trouble_idx ON mandate.deliveries (tenant_id, finished_at)
    WHERE status IN ('unknown', 'refused', 'not_sent');
CREATE INDEX attestations_answered_idx ON mandate.attestations (tenant_id, answered_at);

-- What the alerts read across tenants: counts and tenant ids, never rows.
-- It runs with its owner's rights, past row level security, since it
-- counts for every tenant; the server reads it for its metrics, on an
-- address of its own (threat-model.md, "What holds").
--   deliveries_stuck: deliveries a person must settle (unknown) or send
--     again (not sent, in the last day), by status;
--   waiting_oldest_seconds: how long the oldest live proposal waiting for a
--     person has waited;
--   budgets_nearly_spent: mandates in force at 80% or more of this month's
--     budget.
CREATE FUNCTION mandate.health_counts()
RETURNS TABLE (metric text, tenant_id uuid, label text, value double precision)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, mandate, pg_temp AS $$
    SELECT 'deliveries_stuck', d.tenant_id, d.status, count(*)::double precision
    FROM mandate.deliveries d
    WHERE d.status = 'unknown' OR (d.status = 'not_sent' AND d.finished_at > now() - interval '1 day')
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
REVOKE ALL ON FUNCTION mandate.health_counts() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION mandate.health_counts() TO mandate_app;

CREATE OR REPLACE FUNCTION mandate.schema_level() RETURNS int
LANGUAGE sql IMMUTABLE AS 'SELECT 17';
