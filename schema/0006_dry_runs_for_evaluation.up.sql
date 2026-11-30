-- Dry runs for an evaluation (docs/design-reviewing.md).
--
-- An agent may be set to only propose in a dry run: what it is told
-- changes, never what the database allows. An action may be defined before
-- it is connected (connector 'none'): its dry runs are judged as any
-- other, and nothing live of it is proposed, approved or carried out.

ALTER TABLE mandate.agents ADD COLUMN only_proposes boolean NOT NULL DEFAULT false;
-- Changed with the mode, as 0001 grants the mode.
GRANT UPDATE (only_proposes) ON mandate.agents TO mandate_app;

-- As in 0001, with only_proposes beside the limits and the mode: what an
-- owner may change on an agent that is not revoked.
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
        AND (to_jsonb(NEW) - 'max_per_minute' - 'max_per_hour' - 'mode' - 'only_proposes')
            = (to_jsonb(OLD) - 'max_per_minute' - 'max_per_hour' - 'mode' - 'only_proposes') THEN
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

ALTER TABLE mandate.actions DROP CONSTRAINT actions_connector_kind_check;
ALTER TABLE mandate.actions ADD CONSTRAINT actions_connector_kind_check CHECK (connector_kind IN ('webhook', 'builtin', 'none'));

-- An action that is not connected: nothing live of it is proposed, and a
-- waiting proposal of one is never approved or carried out, since nothing
-- could carry it out. Its dry runs are proposed and judged as any other,
-- and held to its risk as 0001 holds a webhook action's: never proposed
-- below it, and never allowed by a mandate once the action is riskier than
-- when it was proposed. The trigger runs after proposals_insert, which
-- marks a dry run.
CREATE FUNCTION mandate.proposals_unconnected() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    v_risk text;
BEGIN
    SELECT x.risk INTO v_risk FROM mandate.actions x
        WHERE x.tenant_id = NEW.tenant_id AND x.key = NEW.action AND x.connector_kind = 'none';
    IF NOT FOUND THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'INSERT' THEN
        IF NOT NEW.dry_run THEN
            RAISE EXCEPTION 'the action % is not connected yet: only a dry run proposes it, and nothing of it is approved or carried out', NEW.action
                USING ERRCODE = 'insufficient_privilege';
        END IF;
        IF mandate.risk_rank(NEW.risk) < mandate.risk_rank(v_risk) THEN
            RAISE EXCEPTION 'a proposal cannot claim a lower risk than its action' USING ERRCODE = 'insufficient_privilege';
        END IF;
    ELSIF OLD.status = 'pending' AND NEW.status IN ('approved', 'executed') THEN
        RAISE EXCEPTION 'the action % is not connected yet: only a dry run proposes it, and nothing of it is approved or carried out', NEW.action
            USING ERRCODE = 'insufficient_privilege';
    ELSIF OLD.status = 'pending' AND NEW.status = 'would_allow' AND mandate.risk_rank(v_risk) > mandate.risk_rank(OLD.risk) THEN
        RAISE EXCEPTION 'the action % is riskier than when this was proposed: a mandate does not allow it', NEW.action
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
END
$$;

CREATE TRIGGER proposals_unconnected BEFORE INSERT OR UPDATE OF status ON mandate.proposals
    FOR EACH ROW EXECUTE FUNCTION mandate.proposals_unconnected();
