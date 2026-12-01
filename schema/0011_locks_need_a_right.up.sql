-- A tenant's log, its people and each agent's limits were held by
-- advisory locks, with keys anyone can work out (a hash of the tenant's or
-- the agent's id) and anyone can read in pg_locks. Any role that may
-- connect to the database may take an advisory lock, a role with no right
-- at all on pgmandate's schemas included, such as a host's reporting role.
-- Taken and held, one stopped every write of the tenant, and each stopped
-- write kept one of the server's connections, until none was left for any
-- tenant.
--
-- The locks are now rows: one per tenant and name, made the first time it
-- is taken, and locked FOR NO KEY UPDATE. Locking a row needs a right on
-- its table, which only the application role has, and row level security
-- keeps each tenant to its own. They are taken where and in the order the
-- advisory locks were, so no new deadlock comes of it.
CREATE TABLE mandate.locks (
    tenant_id  uuid NOT NULL REFERENCES mandate.tenants (id) ON DELETE CASCADE,
    name       text NOT NULL CHECK (name ~ '^(log|persons|proposals:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$'),
    PRIMARY KEY (tenant_id, name)
);

ALTER TABLE mandate.locks ENABLE ROW LEVEL SECURITY;
CREATE POLICY locks_scope ON mandate.locks
    USING (tenant_id = mandate.current_tenant())
    WITH CHECK (tenant_id = mandate.current_tenant());

-- Locking a row FOR NO KEY UPDATE needs the UPDATE right on one of its
-- columns. The rows are never changed: the trigger refuses it.
GRANT SELECT, INSERT, UPDATE (name) ON mandate.locks TO mandate_app;
CREATE TRIGGER locks_append_only BEFORE UPDATE OR DELETE ON mandate.locks
    FOR EACH ROW EXECUTE FUNCTION mandate.forbid_change();

-- Takes the tenant's lock of that name until the transaction ends, making
-- it the first time. Only in the tenant's own scope: another tenant's row
-- is neither made nor seen.
CREATE FUNCTION mandate.lock_tenant(p_tenant uuid, p_name text) RETURNS void
LANGUAGE plpgsql SET search_path = pg_catalog, mandate, pg_temp AS $$
BEGIN
    -- The row is there after the first time, so it is locked first, and
    -- made only when it is not.
    PERFORM 1 FROM mandate.locks l WHERE l.tenant_id = p_tenant AND l.name = p_name FOR NO KEY UPDATE;
    IF FOUND THEN
        RETURN;
    END IF;
    INSERT INTO mandate.locks (tenant_id, name) VALUES (p_tenant, p_name) ON CONFLICT DO NOTHING;
    PERFORM 1 FROM mandate.locks l WHERE l.tenant_id = p_tenant AND l.name = p_name FOR NO KEY UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'a tenant''s lock is taken in its own scope' USING ERRCODE = 'insufficient_privilege';
    END IF;
END
$$;
REVOKE ALL ON FUNCTION mandate.lock_tenant(uuid, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION mandate.lock_tenant(uuid, text) TO mandate_app;

-- As in 0003, with the row lock.
CREATE OR REPLACE FUNCTION mandate.persons_guard() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, mandate, pg_temp AS $$
BEGIN
    -- One change to a tenant's people at a time, so that "the first person"
    -- and "the last owner" are judged against what is really there: two
    -- owners removing each other at once cannot both pass.
    PERFORM mandate.lock_tenant(NEW.tenant_id, 'persons');
    -- That judgement after the lock sees what committed before it only
    -- under read committed, where each statement takes a new snapshot.
    IF current_setting('transaction_isolation') <> 'read committed' THEN
        RAISE EXCEPTION 'people are changed under read committed isolation only, so the last owner is counted after the lock'
            USING ERRCODE = 'feature_not_supported';
    END IF;
    IF TG_OP = 'INSERT' THEN
        IF mandate.current_role() IS DISTINCT FROM 'owner' AND NOT (
            mandate.current_actor_kind() = 'system'
            AND NOT EXISTS (SELECT 1 FROM mandate.persons p WHERE p.tenant_id = NEW.tenant_id)) THEN
            RAISE EXCEPTION 'only an owner adds people' USING ERRCODE = 'insufficient_privilege';
        END IF;
        NEW.created_at := now();
        NEW.removed_at := NULL;
        NEW.removed_by := NULL;
        -- A person is bound at their own first sign-in, never on the way in.
        NEW.issuer := NULL;
        NEW.subject := NULL;
        RETURN NEW;
    END IF;
    -- The binding: by the system, once, both columns together, nothing else
    -- changed, and only for a person who is not removed.
    IF NEW.issuer IS DISTINCT FROM OLD.issuer OR NEW.subject IS DISTINCT FROM OLD.subject THEN
        IF mandate.current_actor_kind() IS DISTINCT FROM 'system' OR OLD.issuer IS NOT NULL
            OR NEW.issuer IS NULL OR OLD.removed_at IS NOT NULL
            OR (to_jsonb(NEW) - 'issuer' - 'subject') <> (to_jsonb(OLD) - 'issuer' - 'subject') THEN
            RAISE EXCEPTION 'a person is bound to an identity once, by the system, and never changed' USING ERRCODE = 'insufficient_privilege';
        END IF;
        RETURN NEW;
    END IF;
    IF mandate.current_role() IS DISTINCT FROM 'owner' THEN
        RAISE EXCEPTION 'only an owner removes people' USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF OLD.removed_at IS NOT NULL OR NEW.removed_at IS NULL
        OR (to_jsonb(NEW) - 'removed_at' - 'removed_by') <> (to_jsonb(OLD) - 'removed_at' - 'removed_by') THEN
        RAISE EXCEPTION 'a person can only be removed, once' USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF OLD.role = 'owner' AND NOT EXISTS (
        SELECT 1 FROM mandate.persons p
        WHERE p.tenant_id = OLD.tenant_id AND p.role = 'owner' AND p.removed_at IS NULL AND p.id <> OLD.id) THEN
        RAISE EXCEPTION 'the last owner cannot be removed' USING ERRCODE = 'check_violation';
    END IF;
    NEW.removed_by := mandate.current_actor();
    RETURN NEW;
END
$$;

-- As in 0001, with the row lock, which the application takes too.
CREATE OR REPLACE FUNCTION mandate.events_on_insert() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, mandate, pg_temp AS $$
DECLARE
    v_seq  bigint;
    v_hash bytea;
    v_at   timestamptz;
BEGIN
    IF mandate.current_actor_kind() IS NULL THEN
        RAISE EXCEPTION 'an event needs an actor' USING ERRCODE = 'insufficient_privilege';
    END IF;
    PERFORM mandate.lock_tenant(NEW.tenant_id, 'log');
    SELECT e.seq, e.hash, e.created_at INTO v_seq, v_hash, v_at FROM mandate.events e
        WHERE e.tenant_id = NEW.tenant_id ORDER BY e.seq DESC LIMIT 1;
    IF NEW.seq IS DISTINCT FROM coalesce(v_seq, 0) + 1
        OR NEW.prev_hash IS DISTINCT FROM coalesce(v_hash, decode(repeat('00', 32), 'hex')) THEN
        RAISE EXCEPTION 'an event must continue the chain' USING ERRCODE = 'insufficient_privilege';
    END IF;
    -- The time is part of the hash, so the application sets it, from this
    -- database's clock. It never goes back, and is never ahead of the clock
    -- unless it holds at the previous event's time while the clock, stepped
    -- back, catches up.
    IF NEW.created_at < v_at OR (NEW.created_at > clock_timestamp() AND NEW.created_at IS DISTINCT FROM v_at) THEN
        RAISE EXCEPTION 'an event''s time follows the one before it and is not in the future' USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF NEW.actor_kind IS DISTINCT FROM mandate.current_actor_kind()
        OR NEW.actor_id IS DISTINCT FROM mandate.current_actor()
        OR NEW.run_id IS DISTINCT FROM mandate.current_run() THEN
        RAISE EXCEPTION 'an event carries the actor and the run of its session' USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
END
$$;

-- As in 0001, with the row lock.
CREATE OR REPLACE FUNCTION mandate.proposals_rate_limit() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, mandate, pg_temp AS $$
DECLARE
    v_per_minute int;
    v_per_hour   int;
    v_minute     int;
    v_hour       int;
    v_since_hour timestamptz;
    v_since_min  timestamptz;
BEGIN
    -- The count after the lock sees what committed before it only under
    -- read committed, where each statement takes a new snapshot.
    IF current_setting('transaction_isolation') <> 'read committed' THEN
        RAISE EXCEPTION 'a proposal is stored under read committed isolation only, so its agent''s limits are counted after the lock'
            USING ERRCODE = 'feature_not_supported';
    END IF;
    SELECT a.max_per_minute, a.max_per_hour INTO v_per_minute, v_per_hour
        FROM mandate.agents a WHERE a.id = NEW.agent_id AND a.tenant_id = NEW.tenant_id;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'only a known agent of the tenant proposes' USING ERRCODE = 'insufficient_privilege';
    END IF;
    PERFORM mandate.lock_tenant(NEW.tenant_id, 'proposals:' || NEW.agent_id::text);
    IF EXISTS (SELECT 1 FROM mandate.proposals p
            WHERE p.tenant_id = NEW.tenant_id AND p.agent_id = NEW.agent_id AND p.idempotency_key = NEW.idempotency_key) THEN
        RETURN NEW;
    END IF;
    -- The bounds are values, not clock_timestamp() in the query, so the
    -- index on (tenant, agent, created_at) bounds the scan to the hour.
    v_since_hour := clock_timestamp() - interval '1 hour';
    v_since_min := clock_timestamp() - interval '1 minute';
    SELECT count(*) FILTER (WHERE p.created_at > v_since_min), count(*)
        INTO v_minute, v_hour
        FROM mandate.proposals p
        WHERE p.tenant_id = NEW.tenant_id AND p.agent_id = NEW.agent_id AND p.created_at > v_since_hour;
    -- The hint is the seconds until the oldest proposal in the window
    -- leaves it, when a place opens again.
    IF v_minute >= v_per_minute THEN
        RAISE EXCEPTION 'this agent may make % proposals a minute and has made %; wait a minute', v_per_minute, v_minute USING ERRCODE = 'MD429',
            HINT = (SELECT ceil(extract(epoch FROM min(p.created_at) + interval '1 minute' - clock_timestamp()))::int::text
                FROM mandate.proposals p WHERE p.tenant_id = NEW.tenant_id AND p.agent_id = NEW.agent_id AND p.created_at > v_since_min);
    END IF;
    IF v_hour >= v_per_hour THEN
        RAISE EXCEPTION 'this agent may make % proposals an hour and has made %; wait, or ask an owner to raise the limit', v_per_hour, v_hour USING ERRCODE = 'MD429',
            HINT = (SELECT ceil(extract(epoch FROM min(p.created_at) + interval '1 hour' - clock_timestamp()))::int::text
                FROM mandate.proposals p WHERE p.tenant_id = NEW.tenant_id AND p.agent_id = NEW.agent_id AND p.created_at > v_since_hour);
    END IF;
    RETURN NEW;
END
$$;
