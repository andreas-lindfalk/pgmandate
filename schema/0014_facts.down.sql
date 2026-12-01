CREATE OR REPLACE FUNCTION mandate.schema_level() RETURNS int
LANGUAGE sql IMMUTABLE AS 'SELECT 13';

DROP TRIGGER proposals_facts_hold ON mandate.proposals;
DROP FUNCTION mandate.proposals_facts_hold();
DROP FUNCTION mandate.fact_pairs_agree(jsonb, jsonb, jsonb);

DROP TABLE mandate.attestations;
DROP FUNCTION mandate.attestations_guard();

DROP TRIGGER proposals_keep_as_of ON mandate.proposals;
DROP TRIGGER proposals_set_as_of ON mandate.proposals;
DROP FUNCTION mandate.proposals_as_of();
ALTER TABLE mandate.proposals DROP COLUMN as_of;

-- As in 0001, with 0010's fixed path.
CREATE OR REPLACE FUNCTION mandate.actions_guard() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, mandate, pg_temp AS $$
BEGIN
    IF mandate.current_role() IS DISTINCT FROM 'owner' THEN
        RAISE EXCEPTION 'only an owner defines actions' USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF TG_OP = 'INSERT' THEN
        NEW.created_by := mandate.current_actor();
        NEW.created_at := now();
        NEW.removed_at := NULL;
    ELSIF NEW.tenant_id <> OLD.tenant_id OR NEW.key <> OLD.key OR NEW.id <> OLD.id
        OR NEW.created_by IS DISTINCT FROM OLD.created_by OR NEW.created_at <> OLD.created_at THEN
        RAISE EXCEPTION 'an action keeps its key' USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF NEW.connector_kind <> 'webhook' THEN
        NEW.connector_audience := NULL;
    ELSIF TG_OP = 'INSERT' OR OLD.connector_kind <> 'webhook'
        OR NEW.connector_url IS DISTINCT FROM OLD.connector_url
        OR (OLD.removed_at IS NOT NULL AND NEW.removed_at IS NULL) THEN
        NEW.connector_audience := 'pgm:' || NEW.tenant_id || ':' || NEW.key || ':' || substr(replace(gen_random_uuid()::text, '-', ''), 1, 16);
    ELSE
        NEW.connector_audience := OLD.connector_audience;
    END IF;
    NEW.updated_by := mandate.current_actor();
    NEW.updated_at := now();
    RETURN NEW;
END
$$;

ALTER TABLE mandate.actions
    DROP CONSTRAINT actions_pairs_need_facts,
    DROP CONSTRAINT actions_check_audience,
    DROP CONSTRAINT actions_checker_has_facts,
    DROP CONSTRAINT actions_check_within_facts,
    DROP COLUMN check_within,
    DROP COLUMN facts_valid_for,
    DROP COLUMN fact_pairs,
    DROP COLUMN fact_keys,
    DROP COLUMN check_audience,
    DROP COLUMN check_url,
    DROP COLUMN facts_schema;

DROP FUNCTION mandate.valid_fact_pairs(jsonb);
DROP FUNCTION mandate.valid_fact_keys(jsonb);
