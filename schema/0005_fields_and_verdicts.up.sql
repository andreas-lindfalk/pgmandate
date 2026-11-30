-- Fields a reviewer can read, and a person's verdict on a proposal
-- (docs/design-reviewing.md).
--
-- An action gains a list of fields to show: where a value is in the
-- payload, what a person calls it, and where they look it up. The link is
-- the owner's: an agent's value fills one part of its path or query, never
-- the scheme, the host, the port or the user part. Nothing that decides
-- reads the fields.
--
-- A verdict is a person's view of a proposal: approve, edit or reject, with
-- a reason from a short list. A live decision writes its own; on a dry run
-- a person records what they would have done. One per proposal, never
-- changed. Decisions made before this migration are filled in, without a
-- reason.

-- A field's path: dotted keys into the payload.
CREATE FUNCTION mandate.valid_field_path(p_path text) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
    SELECT COALESCE(p_path ~ '^[A-Za-z_][A-Za-z0-9_]{0,63}(\.[A-Za-z_][A-Za-z0-9_]{0,63}){0,7}$', false)
$$;

-- A link pattern: only the characters a URL allows (RFC 3986), with % only
-- as an escape of two hex digits; an http(s) URL whose host is fixed, with
-- exactly one {value} after the first slash that follows the host, so in
-- the path or the query; no fragment and no other braces. The service holds
-- the same rule (actions.ValidLink), and a test holds the two to the same
-- answer.
CREATE FUNCTION mandate.valid_field_link(p_link text) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
    SELECT COALESCE(octet_length(p_link) <= 2000
        AND p_link ~ '^([A-Za-z0-9._~:/?@!$&''()*+,;={}-]|%[0-9A-Fa-f]{2})+$'
        AND p_link ~ '^https?://[A-Za-z0-9.-]+(:[0-9]{1,5})?/[^{}#]*\{value\}[^{}#]*$', false)
$$;

-- An action's fields: at most 50, each with exactly a path, a label and
-- optionally a link, paths unique. True or false, never NULL.
CREATE FUNCTION mandate.valid_fields(p_fields jsonb) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE WHEN jsonb_typeof(p_fields) = 'array' THEN COALESCE(
        jsonb_array_length(p_fields) <= 50
        AND NOT EXISTS (
            SELECT 1 FROM jsonb_array_elements(p_fields) AS f
            WHERE CASE WHEN jsonb_typeof(f) = 'object' THEN
                NOT (f ? 'path' AND f ? 'label')
                OR EXISTS (SELECT 1 FROM jsonb_object_keys(f) AS k WHERE k NOT IN ('path', 'label', 'link'))
                OR jsonb_typeof(f->'path') IS DISTINCT FROM 'string'
                OR jsonb_typeof(f->'label') IS DISTINCT FROM 'string'
                OR (f ? 'link' AND jsonb_typeof(f->'link') IS DISTINCT FROM 'string')
                OR NOT mandate.valid_field_path(f->>'path')
                OR length(f->>'label') NOT BETWEEN 1 AND 80
                OR (f ? 'link' AND NOT mandate.valid_field_link(f->>'link'))
            ELSE true END)
        AND (SELECT count(DISTINCT f->>'path') = count(*) FROM jsonb_array_elements(p_fields) AS f),
        false) ELSE false END
$$;

GRANT EXECUTE ON FUNCTION mandate.valid_field_path(text), mandate.valid_field_link(text), mandate.valid_fields(jsonb) TO mandate_app;

ALTER TABLE mandate.actions ADD COLUMN fields jsonb NOT NULL DEFAULT '[]' CHECK (mandate.valid_fields(fields));

CREATE TABLE mandate.verdicts (
    tenant_id   uuid NOT NULL REFERENCES mandate.tenants (id) ON DELETE CASCADE,
    proposal_id uuid NOT NULL,
    verdict     text NOT NULL CHECK (verdict IN ('approve', 'edit', 'reject')),
    reason      text CHECK (reason IN ('wrong_facts', 'wrong_amount', 'wrong_action', 'against_policy', 'needs_info', 'duplicate', 'other')),
    -- The note of a dry run's verdict. A live decision's note is the
    -- proposal's decision_note.
    note        text CHECK (note IS NULL OR length(note) BETWEEN 1 AND 1000),
    decided_by  uuid NOT NULL,
    decided_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, proposal_id),
    FOREIGN KEY (tenant_id, proposal_id) REFERENCES mandate.proposals (tenant_id, id) ON DELETE CASCADE,
    CHECK (verdict <> 'approve' OR reason IS NULL)
);

-- Decisions made before verdicts existed: what the person did, without a
-- reason. A proposal carried out under a mandate had no person's view.
INSERT INTO mandate.verdicts (tenant_id, proposal_id, verdict, decided_by, decided_at)
SELECT tenant_id, id, CASE WHEN status = 'rejected' THEN 'reject' WHEN edited THEN 'edit' ELSE 'approve' END, decided_by, decided_at
FROM mandate.proposals
WHERE NOT dry_run AND status IN ('approved', 'rejected') AND decided_by IS NOT NULL AND decided_at IS NOT NULL;

ALTER TABLE mandate.verdicts ENABLE ROW LEVEL SECURITY;
CREATE POLICY verdicts_scope ON mandate.verdicts
    USING (tenant_id = mandate.current_tenant())
    WITH CHECK (tenant_id = mandate.current_tenant());

GRANT SELECT, INSERT ON mandate.verdicts TO mandate_app;

-- A verdict is a person's, written as themselves, and agrees with its
-- proposal: on a live one, the decision the same person made in the same
-- transaction; on a dry run, one a mandate would have allowed, or one the
-- same person set aside in the same transaction. An edit or a rejection of
-- a dry run says why.
CREATE FUNCTION mandate.verdicts_guard() RETURNS trigger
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
    ELSIF NOT (v_proposal.decided_by = NEW.decided_by AND v_proposal.decided_at = now() AND NEW.note IS NULL
        AND ((v_proposal.status = 'approved' AND NEW.verdict = CASE WHEN v_proposal.edited THEN 'edit' ELSE 'approve' END)
            OR (v_proposal.status = 'rejected' AND NEW.verdict = 'reject'))) THEN
        RAISE EXCEPTION 'a verdict on a live proposal is the decision its person made, written with it'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
END
$$;

CREATE TRIGGER verdicts_guard BEFORE INSERT ON mandate.verdicts
    FOR EACH ROW EXECUTE FUNCTION mandate.verdicts_guard();
CREATE TRIGGER verdicts_append_only BEFORE UPDATE OR DELETE ON mandate.verdicts
    FOR EACH ROW EXECUTE FUNCTION mandate.forbid_change();

-- A person's decision on a live proposal commits with its verdict, or not
-- at all. Checked when the transaction commits, since the verdict is
-- written after the decision it agrees with.
CREATE FUNCTION mandate.decision_has_verdict() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM mandate.verdicts v WHERE v.tenant_id = NEW.tenant_id AND v.proposal_id = NEW.id) THEN
        RAISE EXCEPTION 'proposal %: a person''s decision is written with its verdict', NEW.id USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NULL;
END
$$;

CREATE CONSTRAINT TRIGGER proposals_decision_has_verdict AFTER UPDATE OF status ON mandate.proposals
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW
    WHEN (OLD.status = 'pending' AND NEW.status IN ('approved', 'rejected'))
    EXECUTE FUNCTION mandate.decision_has_verdict();
