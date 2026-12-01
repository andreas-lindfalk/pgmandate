-- As before 0011: the advisory locks, with the fixed search path 0010 gave.
-- Going back brings back the advisory locks any role that can connect may
-- take, which 0011 closed; it is for undoing an upgrade, not a state to run in.
CREATE OR REPLACE FUNCTION mandate.persons_guard() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, mandate, pg_temp AS $$
BEGIN
    -- One change to a tenant's people at a time, so that "the first person"
    -- and "the last owner" are judged against what is really there: two
    -- owners removing each other at once cannot both pass.
    PERFORM pg_advisory_xact_lock(hashtextextended(NEW.tenant_id::text, 11));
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
    PERFORM pg_advisory_xact_lock(hashtextextended(NEW.tenant_id::text, 7));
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
    PERFORM pg_advisory_xact_lock(hashtextextended('mandate.proposals_rate_limit:' || NEW.agent_id::text, 0));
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

DROP FUNCTION mandate.lock_tenant(uuid, text);
DROP TABLE mandate.locks;
