-- 0001's guard on a person's decision lists the fields a decision keeps,
-- and the id is not among them: an approval or a rejection could give the
-- proposal a new id, with its verdict written for the new one, and the
-- log's events, which name the proposal by id, were then about a proposal
-- that is gone. Every other change compares the whole row. A proposal
-- keeps its id, whoever changes it.
CREATE FUNCTION mandate.proposals_keep_id() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, mandate, pg_temp AS $$
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id THEN
        RAISE EXCEPTION 'immutable proposal fields changed: a proposal keeps its id' USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
END
$$;

CREATE TRIGGER proposals_keep_id BEFORE UPDATE ON mandate.proposals
    FOR EACH ROW EXECUTE FUNCTION mandate.proposals_keep_id();
