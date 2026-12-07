------------------------------------------------------------------------------
-- Tests a mandate carries (docs/design-try-second-round.md, 6): examples an
-- owner gives a mandate, payloads it must allow and payloads that must wait
-- for a person. The service judges each as an execution would judge a
-- proposal with that payload under this mandate alone, at the grant, when
-- they change, and when an action they read changes. The database holds
-- the part it can evaluate: an example names an action the mandate covers,
-- an allow meets the condition, and a wait because the condition is not met
-- does not meet it.
--
-- mandates is small: the check below reads every row once, briefly, under
-- the lock the column takes (docs/schema.md).

-- The shape of a mandate's examples: up to 20, each with a name of its own,
-- an action, a payload, optionally facts, and what is expected, allow or
-- wait, with optionally the reason it must wait for. The service holds them
-- to 64 KiB as JSON; this bound is twice that, since the text of a jsonb
-- spaces what JSON packs.
CREATE FUNCTION mandate.valid_examples(p_examples jsonb) RETURNS boolean
LANGUAGE sql IMMUTABLE SET search_path = pg_catalog, mandate, pg_temp AS $$
    SELECT CASE WHEN jsonb_typeof(p_examples) = 'array' THEN COALESCE(
        jsonb_array_length(p_examples) <= 20
        AND octet_length(p_examples::text) <= 131072
        -- An element that is not an object is never read as one: SQL does
        -- not promise to stop at the first false of an AND.
        AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(p_examples) AS e WHERE (CASE WHEN jsonb_typeof(e) <> 'object' THEN false ELSE
            NOT EXISTS (SELECT 1 FROM jsonb_object_keys(e) AS k WHERE k NOT IN ('name', 'action', 'payload', 'facts', 'expect', 'because'))
            AND jsonb_typeof(e->'name') = 'string' AND char_length(e->>'name') BETWEEN 1 AND 100
            AND jsonb_typeof(e->'action') = 'string' AND mandate.valid_action_key(e->>'action')
            AND jsonb_typeof(e->'payload') = 'object'
            AND (NOT e ? 'facts' OR jsonb_typeof(e->'facts') = 'object')
            AND jsonb_typeof(e->'expect') = 'string' AND e->>'expect' IN ('allow', 'wait')
            AND (NOT e ? 'because' OR (e->>'expect' = 'wait' AND jsonb_typeof(e->'because') = 'string' AND e->>'because' ~ '^[a-z_]{1,50}$'))
        END) IS NOT TRUE)
        AND (SELECT count(DISTINCT e->>'name') = count(*) FROM jsonb_array_elements(p_examples) AS e), false)
        ELSE false END
$$;
GRANT EXECUTE ON FUNCTION mandate.valid_examples(jsonb) TO mandate_app;

ALTER TABLE mandate.mandates
    ADD COLUMN examples jsonb NOT NULL DEFAULT '[]' CHECK (mandate.valid_examples(examples));

GRANT UPDATE (examples) ON mandate.mandates TO mandate_app;

-- As in 0001, with the search path 0010 gave it, save that an owner may
-- also change a mandate's examples while it is not revoked, and nothing
-- else with them: examples never widen what a mandate allows, so changing
-- them does not replace it, and its budget keeps counting.
CREATE OR REPLACE FUNCTION mandate.mandates_guard() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, mandate, pg_temp AS $$
BEGIN
    IF mandate.current_role() IS DISTINCT FROM 'owner' THEN
        RAISE EXCEPTION 'only an owner grants or revokes a mandate, or changes its examples' USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF TG_OP = 'INSERT' THEN
        NEW.granted_by := mandate.current_actor();
        NEW.created_at := now();
        NEW.revoked_at := NULL;
        NEW.revoked_by := NULL;
        RETURN NEW;
    END IF;
    IF OLD.revoked_at IS NOT NULL
        OR (to_jsonb(NEW) - 'revoked_at' - 'revoked_by' - 'examples') <> (to_jsonb(OLD) - 'revoked_at' - 'revoked_by' - 'examples') THEN
        RAISE EXCEPTION 'a mandate can only be revoked, once, or have its examples changed while it is not revoked' USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF NEW.revoked_at IS NOT NULL THEN
        -- A revocation, and nothing else.
        IF NEW.examples IS DISTINCT FROM OLD.examples THEN
            RAISE EXCEPTION 'a mandate can only be revoked, once, or have its examples changed while it is not revoked' USING ERRCODE = 'insufficient_privilege';
        END IF;
        NEW.revoked_by := mandate.current_actor();
        RETURN NEW;
    END IF;
    -- A change of examples, and nothing else (setting the ones it has is
    -- one too: a file applied again sets what it already says).
    IF NEW.revoked_by IS NOT NULL THEN
        RAISE EXCEPTION 'a mandate can only be revoked, once, or have its examples changed while it is not revoked' USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
END
$$;

-- The part of an example the database can evaluate, on every insert and
-- every change of a mandate's examples: its action is one the mandate
-- covers, an allow meets the condition, and a wait because the condition is
-- not met does not, with mandate.condition_holds over the payload and the
-- facts. A condition that cannot be evaluated does not hold. The rest (the
-- schema, the risk the action assesses, the pairs, facts only) and the run
-- when an action changes are the service's (docs/threat-model.md).
CREATE FUNCTION mandate.mandates_examples() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, mandate, pg_temp AS $$
DECLARE
    v_example jsonb;
    v_holds   boolean;
BEGIN
    -- A shape the column's check refuses is left to it: checks run after
    -- the triggers before a row is written.
    IF NOT mandate.valid_examples(NEW.examples) THEN
        RETURN NEW;
    END IF;
    FOR v_example IN SELECT e FROM jsonb_array_elements(NEW.examples) AS e LOOP
        IF NOT mandate.covers(NEW.actions, v_example->>'action') THEN
            RAISE EXCEPTION 'the example "%" names %, which the mandate does not cover', v_example->>'name', v_example->>'action'
                USING ERRCODE = 'check_violation';
        END IF;
        v_holds := NEW.condition_plan IS NULL
            OR mandate.condition_holds(NEW.condition_plan, v_example->>'action', v_example->'payload', v_example->'facts') IS TRUE;
        IF v_example->>'expect' = 'allow' AND NOT v_holds THEN
            RAISE EXCEPTION 'the example "%" must be allowed, and the mandate''s condition does not hold for it', v_example->>'name'
                USING ERRCODE = 'check_violation';
        END IF;
        IF v_example->>'expect' = 'wait' AND v_example->>'because' = 'condition_not_met' AND v_holds THEN
            RAISE EXCEPTION 'the example "%" must wait because the condition is not met, and the mandate''s condition holds for it', v_example->>'name'
                USING ERRCODE = 'check_violation';
        END IF;
    END LOOP;
    RETURN NEW;
END
$$;

-- After mandates_guard, whose name sorts first: who may write is said
-- before what was written.
CREATE TRIGGER mandates_guard_examples BEFORE INSERT OR UPDATE OF examples ON mandate.mandates
    FOR EACH ROW EXECUTE FUNCTION mandate.mandates_examples();

CREATE OR REPLACE FUNCTION mandate.schema_level() RETURNS int
LANGUAGE sql IMMUTABLE AS 'SELECT 26';
