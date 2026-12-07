CREATE OR REPLACE FUNCTION mandate.schema_level() RETURNS int
LANGUAGE sql IMMUTABLE AS 'SELECT 25';

DROP TRIGGER mandates_guard_examples ON mandate.mandates;
DROP FUNCTION mandate.mandates_examples();

-- As in 0001, with the search path 0010 gave it.
CREATE OR REPLACE FUNCTION mandate.mandates_guard() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, mandate, pg_temp AS $$
BEGIN
    IF mandate.current_role() IS DISTINCT FROM 'owner' THEN
        RAISE EXCEPTION 'only an owner grants or revokes a mandate' USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF TG_OP = 'INSERT' THEN
        NEW.granted_by := mandate.current_actor();
        NEW.created_at := now();
        NEW.revoked_at := NULL;
        NEW.revoked_by := NULL;
        RETURN NEW;
    END IF;
    IF OLD.revoked_at IS NOT NULL OR NEW.revoked_at IS NULL
        OR (to_jsonb(NEW) - 'revoked_at' - 'revoked_by') <> (to_jsonb(OLD) - 'revoked_at' - 'revoked_by') THEN
        RAISE EXCEPTION 'a mandate can only be revoked, once' USING ERRCODE = 'insufficient_privilege';
    END IF;
    NEW.revoked_by := mandate.current_actor();
    RETURN NEW;
END
$$;

REVOKE UPDATE (examples) ON mandate.mandates FROM mandate_app;
ALTER TABLE mandate.mandates DROP COLUMN examples;
DROP FUNCTION mandate.valid_examples(jsonb);
