-- Limits per key (docs/design-limits-per-key.md), first of three: what is
-- stored. 0021 builds the index the count reads, and 0022 holds the rules.
--
-- A budget counts a mandate's executions in a calendar month, whoever they
-- are for. Two bounds join it:
--
--   An action names its key field, the payload field that says whom or
--   what a proposal is for, and may cap what is carried out per key
--   without a person: no mandate allows a proposal while that many of the
--   action have been carried out for the same key within a window,
--   whoever allowed them, a person included.
--
--   A mandate may say "at most" over another window than the month: the
--   budget's count, of its own executions, within a rolling window.
--
-- Existing actions have no key field and no cap, existing mandates no "at
-- most", and existing proposals no key.

------------------------------------------------------------------------------
-- The key
------------------------------------------------------------------------------
ALTER TABLE mandate.actions
    -- The payload field that says whom or what a proposal is for.
    ADD COLUMN key_field text CHECK (key_field IS NULL OR mandate.valid_field_path(key_field)),
    -- How many of this action may be carried out for one key within the
    -- window before the next waits for a person. The window is in seconds,
    -- from a minute to 366 days of 24 hours.
    ADD COLUMN per_key_count bigint CHECK (per_key_count IS NULL OR per_key_count BETWEEN 1 AND 1000000000),
    ADD COLUMN per_key_window_seconds bigint CHECK (per_key_window_seconds IS NULL OR per_key_window_seconds BETWEEN 60 AND 31622400),
    -- A key is read from a payload held to a schema.
    ADD CONSTRAINT actions_key_field_needs_schema CHECK (key_field IS NULL OR schema IS NOT NULL),
    ADD CONSTRAINT actions_per_key_whole CHECK ((per_key_count IS NULL) = (per_key_window_seconds IS NULL)),
    ADD CONSTRAINT actions_per_key_needs_key_field CHECK (per_key_count IS NULL OR key_field IS NOT NULL);

-- The key a payload holds at a path: a string of 1 to 200 characters, or a
-- whole number, kept in one form so that 42 and 42.0 are one key. Anything
-- else is no key: a missing field, an object, a list, true, null, a
-- fraction. Every step of the path is an object's key, which starts with a
-- letter, so it is never read as a list's index.
CREATE FUNCTION mandate.key_of(p_path text, p_payload jsonb) RETURNS jsonb
LANGUAGE plpgsql IMMUTABLE SET search_path = pg_catalog, mandate, pg_temp AS $$
DECLARE
    v_value  jsonb;
    v_number numeric;
BEGIN
    IF p_path IS NULL OR NOT mandate.valid_field_path(p_path) OR p_payload IS NULL THEN
        RETURN NULL;
    END IF;
    v_value := p_payload #> string_to_array(p_path, '.');
    IF jsonb_typeof(v_value) = 'string' THEN
        IF length(v_value #>> '{}') BETWEEN 1 AND 200 THEN
            RETURN v_value;
        END IF;
        RETURN NULL;
    END IF;
    IF jsonb_typeof(v_value) = 'number' THEN
        v_number := (v_value #>> '{}')::numeric;
        IF v_number = trunc(v_number) AND abs(v_number) < 1e40 THEN
            RETURN to_jsonb(trunc(v_number));
        END IF;
    END IF;
    RETURN NULL;
END
$$;
GRANT EXECUTE ON FUNCTION mandate.key_of(text, jsonb) TO mandate_app;

ALTER TABLE mandate.proposals
    -- The action's key field when the proposal was made, never changed, and
    -- the key the payload holds there. A person's edit that changes the
    -- field changes the key with it: the count is of what is carried out.
    -- No constraint ties the two: adding one would read the whole table
    -- under a lock that stops every proposal, and the trigger below is the
    -- only writer of both.
    ADD COLUMN key_field text,
    ADD COLUMN key_value jsonb;

-- The key is the database's to read, from the action as it is when the
-- proposal is made and from the payload as it stands.
CREATE FUNCTION mandate.proposals_key() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, mandate, pg_temp AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        -- A record of no action gets its action's key field too, and is
        -- never counted: nothing of it is executed or approved.
        NEW.key_field := (SELECT a.key_field FROM mandate.actions a
            WHERE a.tenant_id = NEW.tenant_id AND a.key = NEW.action);
        NEW.key_value := mandate.key_of(NEW.key_field, NEW.payload);
        RETURN NEW;
    END IF;
    NEW.key_field := OLD.key_field;
    IF NEW.payload IS DISTINCT FROM OLD.payload THEN
        NEW.key_value := mandate.key_of(OLD.key_field, NEW.payload);
    ELSE
        NEW.key_value := OLD.key_value;
    END IF;
    RETURN NEW;
END
$$;

CREATE TRIGGER proposals_key BEFORE INSERT OR UPDATE ON mandate.proposals
    FOR EACH ROW EXECUTE FUNCTION mandate.proposals_key();

------------------------------------------------------------------------------
-- A mandate's "at most"
------------------------------------------------------------------------------
-- Up to three, each a count within a window in seconds, from a minute to
-- 366 days of 24 hours. Both are whole numbers written in plain digits: a
-- value such as 3600.0 is kept as written, and would fail every reader that
-- casts its text to a whole number.
CREATE FUNCTION mandate.valid_at_most(p_at_most jsonb) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE WHEN jsonb_typeof(p_at_most) = 'array' THEN
        coalesce(jsonb_array_length(p_at_most) <= 3
        AND (SELECT bool_and(CASE WHEN jsonb_typeof(l) = 'object' THEN
                -- Anything not plainly right is wrong: an entry with a key
                -- misnamed would otherwise answer neither yes nor no.
                coalesce((SELECT count(*) FROM jsonb_object_keys(l)) = 2
                AND jsonb_typeof(l->'count') = 'number' AND jsonb_typeof(l->'windowSeconds') = 'number'
                AND l->>'count' ~ '^[0-9]{1,10}$' AND l->>'windowSeconds' ~ '^[0-9]{1,8}$'
                AND (l->>'count')::numeric BETWEEN 1 AND 1000000000
                AND (l->>'windowSeconds')::numeric BETWEEN 60 AND 31622400, false)
            ELSE false END)
            FROM jsonb_array_elements(p_at_most) AS l) IS NOT FALSE,
        false) ELSE false END
$$;
GRANT EXECUTE ON FUNCTION mandate.valid_at_most(jsonb) TO mandate_app;

ALTER TABLE mandate.mandates
    ADD COLUMN at_most jsonb NOT NULL DEFAULT '[]' CHECK (mandate.valid_at_most(at_most));

CREATE OR REPLACE FUNCTION mandate.schema_level() RETURNS int
LANGUAGE sql IMMUTABLE AS 'SELECT 20';
