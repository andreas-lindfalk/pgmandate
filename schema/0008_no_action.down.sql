DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM mandate.proposals WHERE kind = 'no_action') THEN
        RAISE EXCEPTION 'some proposals are records of no action: going back past 0008 would turn them into proposals';
    END IF;
END
$$;
-- proposals_on_insert as in 0001, and proposals_unconnected as in 0006.
CREATE OR REPLACE FUNCTION mandate.proposals_on_insert() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    v_removed_at     timestamptz;
    v_kind           text;
    v_risk           text;
    v_wait_limit     interval;
    v_deliver_within interval;
BEGIN
    IF mandate.current_actor_kind() IS DISTINCT FROM 'agent' OR mandate.current_actor() IS NULL THEN
        RAISE EXCEPTION 'only an agent proposes' USING ERRCODE = 'insufficient_privilege';
    END IF;
    SELECT a.mode = 'dry_run' INTO NEW.dry_run FROM mandate.agents a
        WHERE a.id = mandate.current_actor() AND a.tenant_id = NEW.tenant_id AND a.revoked_at IS NULL;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'only an agent of the tenant that is not revoked proposes' USING ERRCODE = 'insufficient_privilege';
    END IF;
    -- Where the tenant has defined the action, the proposal is held to the
    -- definition: not removed, and for a webhook action a risk no lower than
    -- the definition's. An action that exists only as code in an embedded
    -- host has no row to check against; there the host's code is the
    -- authority, and the waiting time and delivery window are the defaults.
    SELECT a.removed_at, a.connector_kind, a.risk, a.wait_limit, a.deliver_within
        INTO v_removed_at, v_kind, v_risk, v_wait_limit, v_deliver_within
        FROM mandate.actions a WHERE a.tenant_id = NEW.tenant_id AND a.key = NEW.action;
    IF FOUND THEN
        IF v_removed_at IS NOT NULL THEN
            RAISE EXCEPTION 'the action % is removed', NEW.action USING ERRCODE = 'insufficient_privilege';
        END IF;
        IF v_kind = 'webhook' AND mandate.risk_rank(NEW.risk) < mandate.risk_rank(v_risk) THEN
            RAISE EXCEPTION 'a proposal cannot claim a lower risk than its action' USING ERRCODE = 'insufficient_privilege';
        END IF;
    END IF;
    NEW.agent_id := mandate.current_actor();
    NEW.run_id := mandate.current_run();
    NEW.status := 'pending';
    NEW.edited := false;
    NEW.decided_by := NULL;
    NEW.decided_at := NULL;
    NEW.decision_note := NULL;
    NEW.execution_basis := NULL;
    NEW.proposed_payload := NEW.payload;
    NEW.created_at := now();
    -- Hours, not days: a day in an interval follows the session's time zone
    -- across a daylight saving change, and the defaults are exact.
    NEW.expires_at := now() + coalesce(v_wait_limit, interval '168 hours');
    NEW.deliver_within := coalesce(v_deliver_within, interval '1 hour');
    RETURN NEW;
END
$$;

CREATE OR REPLACE FUNCTION mandate.proposals_unconnected() RETURNS trigger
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

-- verdicts_guard as in 0007.
CREATE OR REPLACE FUNCTION mandate.verdicts_guard() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    v_proposal mandate.proposals;
BEGIN
    IF mandate.current_role() IS NULL THEN
        RAISE EXCEPTION 'only a person records a verdict' USING ERRCODE = 'insufficient_privilege';
    END IF;
    NEW.decided_by := mandate.current_actor();
    NEW.decided_at := now();
    SELECT * INTO v_proposal FROM mandate.proposals p
        WHERE p.tenant_id = mandate.current_tenant() AND p.tenant_id = NEW.tenant_id AND p.id = NEW.proposal_id;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'a verdict is on a proposal of the tenant' USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF v_proposal.dry_run THEN
        IF NOT (v_proposal.status = 'would_allow'
            OR (v_proposal.status = 'dismissed' AND v_proposal.decided_by = NEW.decided_by AND v_proposal.decided_at = now())) THEN
            RAISE EXCEPTION 'a verdict on a dry run is on one a mandate would have allowed, or set aside with it'
                USING ERRCODE = 'insufficient_privilege';
        END IF;
        IF NEW.verdict IN ('edit', 'reject') AND NEW.reason IS NULL THEN
            RAISE EXCEPTION 'an edit or a rejection of a dry run says why' USING ERRCODE = 'check_violation';
        END IF;
        IF NEW.payload IS NOT NULL AND NEW.payload = v_proposal.payload THEN
            RAISE EXCEPTION 'an edit that leaves the payload as proposed is an approval' USING ERRCODE = 'check_violation';
        END IF;
    ELSIF NOT (v_proposal.decided_by = NEW.decided_by AND v_proposal.decided_at = now() AND NEW.note IS NULL AND NEW.payload IS NULL
        AND ((v_proposal.status = 'approved' AND NEW.verdict = CASE WHEN v_proposal.edited THEN 'edit' ELSE 'approve' END)
            OR (v_proposal.status = 'rejected' AND NEW.verdict = 'reject'))) THEN
        RAISE EXCEPTION 'a verdict on a live proposal is the decision its person made, written with it'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
END
$$;

ALTER TABLE mandate.verdicts DROP COLUMN expected_action;
DROP TRIGGER proposals_kind ON mandate.proposals;
DROP FUNCTION mandate.proposals_kind();
ALTER TABLE mandate.actions DROP CONSTRAINT actions_key_not_none;
ALTER TABLE mandate.proposals DROP CONSTRAINT proposals_no_action_shape;
ALTER TABLE mandate.proposals DROP COLUMN no_action_reason;
ALTER TABLE mandate.proposals DROP COLUMN kind;
