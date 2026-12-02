CREATE OR REPLACE FUNCTION mandate.schema_level() RETURNS int
LANGUAGE sql IMMUTABLE AS 'SELECT 17';

CREATE OR REPLACE FUNCTION mandate.health_counts()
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
DROP FUNCTION mandate.delivery_sends_until(timestamptz);
DROP FUNCTION mandate.delivery_settles_from(timestamptz);
DROP FUNCTION mandate.delivery_needs_person(text, timestamptz);
DROP INDEX mandate.events_actor_idx;
