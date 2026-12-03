-- What was carried out of an action for a key: executed under a mandate,
-- or approved by a person. The cap per key counts over it (0022).
--
-- Built without blocking proposals and decisions, so it is the only
-- statement in its file (docs/schema.md).
CREATE INDEX CONCURRENTLY IF NOT EXISTS proposals_key_idx ON mandate.proposals (tenant_id, action, key_field, key_value, decided_at)
    WHERE status IN ('executed', 'approved') AND key_value IS NOT NULL;
