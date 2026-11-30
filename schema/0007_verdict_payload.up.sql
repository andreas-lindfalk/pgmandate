-- A dry run's edit keeps the payload a person would have approved: for an
-- evaluation, the corrected payload is the label. A live edit keeps its
-- payload on the proposal, so a live verdict carries none.

ALTER TABLE mandate.verdicts ADD COLUMN payload jsonb
    CHECK (payload IS NULL OR (verdict = 'edit' AND jsonb_typeof(payload) = 'object' AND mandate.keys_unambiguous(payload)));

-- As in 0005, with a live verdict carrying no payload, and a dry run's
-- edit never carrying the payload as proposed.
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
