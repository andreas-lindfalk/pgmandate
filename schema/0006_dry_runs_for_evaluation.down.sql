DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM mandate.actions WHERE connector_kind = 'none') THEN
        RAISE EXCEPTION 'some actions are not connected (connector none): define them with a connector, or remove them, before going back past 0006';
    END IF;
END
$$;
DROP TRIGGER proposals_unconnected ON mandate.proposals;
DROP FUNCTION mandate.proposals_unconnected();
ALTER TABLE mandate.actions DROP CONSTRAINT actions_connector_kind_check;
ALTER TABLE mandate.actions ADD CONSTRAINT actions_connector_kind_check CHECK (connector_kind IN ('webhook', 'builtin'));
ALTER TABLE mandate.agents DROP COLUMN only_proposes;
-- agents_guard as in 0001.
CREATE OR REPLACE FUNCTION mandate.agents_guard() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF mandate.current_role() IS DISTINCT FROM 'owner' THEN
        RAISE EXCEPTION 'only an owner registers or revokes agents' USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF TG_OP = 'INSERT' THEN
        NEW.created_by := mandate.current_actor();
        NEW.created_at := now();
        NEW.revoked_at := NULL;
        NEW.revoked_by := NULL;
        RETURN NEW;
    END IF;
    IF OLD.revoked_at IS NULL AND NEW.revoked_at IS NULL
        AND (to_jsonb(NEW) - 'max_per_minute' - 'max_per_hour' - 'mode') = (to_jsonb(OLD) - 'max_per_minute' - 'max_per_hour' - 'mode') THEN
        RETURN NEW;
    END IF;
    IF OLD.revoked_at IS NOT NULL OR NEW.revoked_at IS NULL
        OR (to_jsonb(NEW) - 'revoked_at' - 'revoked_by') <> (to_jsonb(OLD) - 'revoked_at' - 'revoked_by') THEN
        RAISE EXCEPTION 'an agent can only be revoked, once, or have its limits or mode changed while not revoked' USING ERRCODE = 'insufficient_privilege';
    END IF;
    NEW.revoked_by := mandate.current_actor();
    RETURN NEW;
END
$$;
