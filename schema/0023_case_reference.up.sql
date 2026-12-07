------------------------------------------------------------------------------
-- A case reference (docs/design-try-second-round.md): the agent's name for
-- the request a proposal answers, such as a ticket's id, the same in every
-- attempt at that case. It is the agent's word, and nothing that decides
-- reads it: not a mandate, a condition or a cap. It has a run id's form, is
-- set when the proposal is made, and never changes.
--
-- No CHECK: one added here would read every proposal under a lock that stops
-- them all (docs/schema.md). The trigger below holds the form of every row
-- written from here on, and the rows before have none.
ALTER TABLE mandate.proposals ADD COLUMN case_ref text;

CREATE FUNCTION mandate.proposals_case_ref() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, mandate, pg_temp AS $$
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF NEW.case_ref IS DISTINCT FROM OLD.case_ref THEN
            RAISE EXCEPTION 'a proposal''s case reference never changes' USING ERRCODE = 'insufficient_privilege';
        END IF;
        RETURN NEW;
    END IF;
    IF NEW.case_ref IS NOT NULL AND NEW.case_ref !~ '^[A-Za-z0-9._:-]{1,100}$' THEN
        RAISE EXCEPTION 'a case reference is 1 to 100 letters, digits and . _ : -' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END
$$;

-- On an update only when the statement names the column: one that does not
-- cannot change it, and a proposal's status changes often.
CREATE TRIGGER proposals_case_ref BEFORE INSERT OR UPDATE OF case_ref ON mandate.proposals
    FOR EACH ROW EXECUTE FUNCTION mandate.proposals_case_ref();

-- Whether a proposal is an earlier attempt at its case: the same agent made
-- a proposal, or a record of no action, for the same case after it, in
-- another attempt. An attempt is what one run made for one case; a proposal
-- with no run id is an attempt of its own. Only proposals made before
-- p_until count as later, so a try over a window keeps the latest attempt
-- within it; NULL leaves it open. "After" is in the order proposals are
-- read everywhere: the time made, then the id.
--
-- The export and a proposal's page ask it, with no end; the try, which
-- keeps the latest attempt within its window, is to ask it with one
-- (docs/design-try-second-round.md, 2). proposals_case_idx (0024) serves it.
CREATE FUNCTION mandate.has_later_attempt(p_tenant uuid, p_agent uuid, p_case_ref text, p_run_id text,
    p_created_at timestamptz, p_id uuid, p_until timestamptz) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT p_case_ref IS NOT NULL AND EXISTS (
        SELECT 1 FROM mandate.proposals q
        WHERE q.tenant_id = p_tenant AND q.agent_id = p_agent AND q.case_ref = p_case_ref
            AND (q.created_at, q.id) > (p_created_at, p_id)
            AND (p_run_id IS NULL OR q.run_id IS DISTINCT FROM p_run_id)
            AND (p_until IS NULL OR q.created_at < p_until)
    )
$$;

GRANT EXECUTE ON FUNCTION mandate.has_later_attempt(uuid, uuid, text, text, timestamptz, uuid, timestamptz) TO mandate_app;

CREATE OR REPLACE FUNCTION mandate.schema_level() RETURNS int
LANGUAGE sql IMMUTABLE AS 'SELECT 23';
