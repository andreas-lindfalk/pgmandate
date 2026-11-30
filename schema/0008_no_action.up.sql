-- A decision not to act (docs/design-reviewing.md): a dry run's record that
-- the agent looked at a case and proposed nothing, for a person to judge.
-- Stored as a proposal of the kind 'no_action', so a case keeps one key.

ALTER TABLE mandate.proposals ADD COLUMN kind text NOT NULL DEFAULT 'action' CHECK (kind IN ('action', 'no_action'));
ALTER TABLE mandate.proposals ADD COLUMN no_action_reason text
    CHECK (no_action_reason IN ('no_change_needed', 'already_done', 'no_action_fits', 'needs_info', 'against_policy', 'other'));

-- A record of no action is a dry run with a reason and no payload, and only
-- waits, is set aside or expires: it is never approved, rejected, executed,
-- allowed by a mandate or withdrawn. A proposal has no such reason.
ALTER TABLE mandate.proposals ADD CONSTRAINT proposals_no_action_shape CHECK (
    (kind = 'action' AND no_action_reason IS NULL)
    OR (kind = 'no_action' AND dry_run AND no_action_reason IS NOT NULL AND payload = '{}'::jsonb
        AND status IN ('pending', 'dismissed', 'expired')));

-- 'none' is the action a record of no action names when none fits: no
-- tenant defines it, and no proposal of it is made (proposals_kind, below).
-- A NOT VALID check is still held on every later update of an old row, so
-- an action of that name from before this can be removed, and is never
-- defined again; a proposal of it from before is checked only when made,
-- so it can still be decided, withdrawn or expire.
ALTER TABLE mandate.actions ADD CONSTRAINT actions_key_not_none CHECK (key <> 'none' OR removed_at IS NOT NULL) NOT VALID;

-- A proposal never changes kind, a proposal is never of none, and a record
-- of no action never expires: an evaluation's negatives wait for a verdict
-- as long as it takes. It runs after proposals_insert, which sets the
-- deadline from the action.
CREATE FUNCTION mandate.proposals_kind() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF NEW.kind IS DISTINCT FROM OLD.kind OR NEW.no_action_reason IS DISTINCT FROM OLD.no_action_reason THEN
            RAISE EXCEPTION 'a proposal never changes kind' USING ERRCODE = 'insufficient_privilege';
        END IF;
        RETURN NEW;
    END IF;
    IF NEW.kind = 'action' AND NEW.action = 'none' THEN
        RAISE EXCEPTION 'none is no action: only a record of no action names it' USING ERRCODE = 'check_violation';
    END IF;
    IF NEW.kind = 'no_action' THEN
        NEW.expires_at := now() + interval '100 years';
    END IF;
    RETURN NEW;
END
$$;

CREATE TRIGGER proposals_kind BEFORE INSERT OR UPDATE ON mandate.proposals
    FOR EACH ROW EXECUTE FUNCTION mandate.proposals_kind();

-- As in 0001 and 0006, with a record that no action fits never read
-- against an action named none that a tenant defined before this.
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
    -- A record that no action fits names none, which is no tenant's action:
    -- an action of that name from before 0008 is not its definition.
    IF NOT (NEW.kind = 'no_action' AND NEW.action = 'none') THEN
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
    IF NEW.kind = 'no_action' AND NEW.action = 'none' THEN
        RETURN NEW;
    END IF;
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

ALTER TABLE mandate.verdicts ADD COLUMN expected_action text CHECK (expected_action IS NULL OR mandate.valid_action_key(expected_action));

-- As in 0007, with a record of no action judged only approve (right not to
-- act) or reject (it should have proposed), and only such a rejection
-- naming the action that should have been proposed.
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
    IF NEW.expected_action IS NOT NULL AND NOT (v_proposal.kind = 'no_action' AND NEW.verdict = 'reject') THEN
        RAISE EXCEPTION 'only a rejection of a record of no action names the action that should have been proposed' USING ERRCODE = 'check_violation';
    END IF;
    IF v_proposal.kind = 'no_action' AND NEW.verdict = 'edit' THEN
        RAISE EXCEPTION 'a record of no action is judged approve or reject: there is nothing to edit' USING ERRCODE = 'check_violation';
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
