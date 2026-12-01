-- Facts a system attests, step 1 (docs/design-facts.md): an action may
-- name a checker, which pgmandate asks for every proposal of it before a
-- mandate decides. The checker answers with facts it signs; they are kept,
-- one row per check, and a claim in the payload that disagrees with the
-- fact it is paired with leaves the proposal to a person. Mandates still
-- read the payload: conditions over facts are step 2.
--
-- Actions that declare no facts behave as before, and a server one version
-- older keeps working for them.

-- A key whose signature on facts is accepted: its id, the first 16 hex
-- digits of the key's SHA-256, and the 32-byte Ed25519 public key in
-- standard base64. At most 10, ids unique: several at once for a rotation.
-- The service checks that the id is the key's.
CREATE FUNCTION mandate.valid_fact_keys(p_keys jsonb) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE WHEN jsonb_typeof(p_keys) = 'array' THEN COALESCE(
        jsonb_array_length(p_keys) <= 10
        AND NOT EXISTS (
            SELECT 1 FROM jsonb_array_elements(p_keys) AS k
            WHERE CASE WHEN jsonb_typeof(k) = 'object' THEN
                EXISTS (SELECT 1 FROM jsonb_object_keys(k) AS f WHERE f NOT IN ('kid', 'public'))
                OR jsonb_typeof(k->'kid') IS DISTINCT FROM 'string' OR (k->>'kid') !~ '^[0-9a-f]{16}$'
                OR jsonb_typeof(k->'public') IS DISTINCT FROM 'string' OR (k->>'public') !~ '^[A-Za-z0-9+/]{43}=$'
            ELSE true END)
        AND (SELECT count(DISTINCT k->>'kid') = count(*) FROM jsonb_array_elements(p_keys) AS k),
        false) ELSE false END
$$;

-- A claim paired with a fact: a dotted path into the payload and one into
-- the facts, as a field's path is written. At most 50, claims unique.
CREATE FUNCTION mandate.valid_fact_pairs(p_pairs jsonb) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE WHEN jsonb_typeof(p_pairs) = 'array' THEN COALESCE(
        jsonb_array_length(p_pairs) <= 50
        AND NOT EXISTS (
            SELECT 1 FROM jsonb_array_elements(p_pairs) AS p
            WHERE CASE WHEN jsonb_typeof(p) = 'object' THEN
                NOT (p ? 'claim' AND p ? 'fact')
                OR EXISTS (SELECT 1 FROM jsonb_object_keys(p) AS f WHERE f NOT IN ('claim', 'fact'))
                OR jsonb_typeof(p->'claim') IS DISTINCT FROM 'string' OR NOT mandate.valid_field_path(p->>'claim')
                OR jsonb_typeof(p->'fact') IS DISTINCT FROM 'string' OR NOT mandate.valid_field_path(p->>'fact')
            ELSE true END)
        AND (SELECT count(DISTINCT p->>'claim') = count(*) FROM jsonb_array_elements(p_pairs) AS p),
        false) ELSE false END
$$;

GRANT EXECUTE ON FUNCTION mandate.valid_fact_keys(jsonb), mandate.valid_fact_pairs(jsonb) TO mandate_app;

-- What an owner declares, per action. A checker's address is independent
-- of the connector, so an action not connected yet may have one: a check
-- is read-only. Facts may be declared without a checker; every proposal of
-- the action then waits for a person, with facts_missing.
ALTER TABLE mandate.actions
    ADD COLUMN facts_schema jsonb CHECK (facts_schema IS NULL OR jsonb_typeof(facts_schema) = 'object'),
    ADD COLUMN check_url text CHECK (check_url IS NULL OR (length(check_url) <= 2000 AND check_url ~ '^https?://')),
    -- Who a check is for: drawn by the trigger, apart from the connector's
    -- audience, and again whenever the checker's address changes or the
    -- action is defined anew.
    ADD COLUMN check_audience text CHECK (check_audience IS NULL OR check_audience ~ '^pgm:[0-9a-f-]{36}:[a-z0-9._-]+:[0-9a-f]{16}$'),
    ADD COLUMN fact_keys jsonb NOT NULL DEFAULT '[]' CHECK (mandate.valid_fact_keys(fact_keys)),
    ADD COLUMN fact_pairs jsonb NOT NULL DEFAULT '[]' CHECK (mandate.valid_fact_pairs(fact_pairs)),
    -- How long facts hold for a mandate's decision, and how long a check
    -- may take, retries included. A retry's facts are then fresh when the
    -- execution that follows reads them.
    ADD COLUMN facts_valid_for interval NOT NULL DEFAULT '15 minutes'
        CHECK (facts_valid_for BETWEEN interval '1 minute' AND interval '24 hours'),
    ADD COLUMN check_within interval NOT NULL DEFAULT '5 minutes'
        CHECK (check_within BETWEEN interval '15 seconds' AND interval '1 hour'),
    ADD CONSTRAINT actions_check_within_facts CHECK (check_within <= facts_valid_for),
    -- A checker answers with facts of a declared shape, signed by a key the
    -- owner set: without either, nothing it says could be accepted.
    ADD CONSTRAINT actions_checker_has_facts CHECK (check_url IS NULL OR (facts_schema IS NOT NULL AND jsonb_array_length(fact_keys) > 0)),
    ADD CONSTRAINT actions_check_audience CHECK ((check_url IS NULL) = (check_audience IS NULL)),
    ADD CONSTRAINT actions_pairs_need_facts CHECK (facts_schema IS NOT NULL OR fact_pairs = '[]'::jsonb);

-- As in 0001 (with 0010's fixed path), with the check audience drawn as the
-- connector's is: a new one for a new checker, a checker moved to a new
-- address, or an action defined again after removal.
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
    -- The audience is the database's to draw, never the caller's. A new one
    -- for a new webhook, a webhook moved to a new address, or an action
    -- defined again after removal: the receiver at the old address, or of
    -- the old definition, then accepts nothing meant for the new.
    IF NEW.connector_kind <> 'webhook' THEN
        NEW.connector_audience := NULL;
    ELSIF TG_OP = 'INSERT' OR OLD.connector_kind <> 'webhook'
        OR NEW.connector_url IS DISTINCT FROM OLD.connector_url
        OR (OLD.removed_at IS NOT NULL AND NEW.removed_at IS NULL) THEN
        NEW.connector_audience := 'pgm:' || NEW.tenant_id || ':' || NEW.key || ':' || substr(replace(gen_random_uuid()::text, '-', ''), 1, 16);
    ELSE
        NEW.connector_audience := OLD.connector_audience;
    END IF;
    -- The same for a checker, whose audience is never the connector's.
    IF NEW.check_url IS NULL THEN
        NEW.check_audience := NULL;
    ELSIF TG_OP = 'INSERT' OR OLD.check_url IS NULL
        OR NEW.check_url IS DISTINCT FROM OLD.check_url
        OR (OLD.removed_at IS NOT NULL AND NEW.removed_at IS NULL) THEN
        NEW.check_audience := 'pgm:' || NEW.tenant_id || ':' || NEW.key || ':' || substr(replace(gen_random_uuid()::text, '-', ''), 1, 16);
    ELSE
        NEW.check_audience := OLD.check_audience;
    END IF;
    NEW.updated_by := mandate.current_actor();
    NEW.updated_at := now();
    RETURN NEW;
END
$$;

------------------------------------------------------------------------------
-- A proposal as of a time
------------------------------------------------------------------------------
-- A dry run that replays a past case may ask for the facts as they were
-- at the case's cutoff. The time is the agent's word: set when the
-- proposal is made, only on a dry run's proposal, never after it was made,
-- and never changed.
ALTER TABLE mandate.proposals ADD COLUMN as_of timestamptz;

CREATE FUNCTION mandate.proposals_as_of() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, mandate, pg_temp AS $$
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF NEW.as_of IS DISTINCT FROM OLD.as_of THEN
            RAISE EXCEPTION 'the time a proposal is as of never changes' USING ERRCODE = 'insufficient_privilege';
        END IF;
        RETURN NEW;
    END IF;
    IF NEW.as_of IS NOT NULL AND (NOT NEW.dry_run OR NEW.kind <> 'action') THEN
        RAISE EXCEPTION 'only a dry run''s proposal is as of a time' USING ERRCODE = 'check_violation';
    END IF;
    IF NEW.as_of > NEW.created_at THEN
        RAISE EXCEPTION 'a proposal is as of a time before it was made, never after' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END
$$;

-- Named to run after proposals_insert, which marks a dry run and sets the
-- time the proposal was made.
CREATE TRIGGER proposals_set_as_of BEFORE INSERT ON mandate.proposals
    FOR EACH ROW EXECUTE FUNCTION mandate.proposals_as_of();
CREATE TRIGGER proposals_keep_as_of BEFORE UPDATE ON mandate.proposals
    FOR EACH ROW EXECUTE FUNCTION mandate.proposals_as_of();

------------------------------------------------------------------------------
-- Attestations
------------------------------------------------------------------------------
-- One row per check, failures included: what the checker attested, refused
-- or failed to answer, with the exact bytes it signed, so anyone can verify
-- the facts later without pgmandate. Only the system writes one, for a
-- proposal of its tenant; nothing changes or removes one. A body that
-- failed is never kept, only why.
CREATE TABLE mandate.attestations (
    id             uuid PRIMARY KEY,
    tenant_id      uuid NOT NULL REFERENCES mandate.tenants (id) ON DELETE CASCADE,
    proposal_id    uuid NOT NULL,
    -- The order checks completed in: the newest decides.
    seq            bigint NOT NULL GENERATED ALWAYS AS IDENTITY,
    check_id       uuid NOT NULL UNIQUE,
    -- The digest of the payload the facts were checked for, its canonical
    -- form, as the log names payloads.
    payload_sha256 text NOT NULL CHECK (payload_sha256 ~ '^[0-9a-f]{64}$'),
    as_of          timestamptz,
    source         text CHECK (source IN ('system_of_record', 'replica')),
    -- The database's clock: when the check was sent, and when its answer
    -- was stored.
    requested_at   timestamptz NOT NULL,
    answered_at    timestamptz NOT NULL DEFAULT now(),
    -- The checker's checkedAt, as it signed it.
    checked_at     timestamptz,
    outcome        text NOT NULL CHECK (outcome IN ('attested', 'refused', 'failed')),
    failure        text CHECK (failure IN ('unreachable', 'bad_answer', 'bad_signature', 'unknown_key', 'wrong_check', 'stale', 'too_large', 'schema')),
    -- A checker's refusal reason, shown to people, never to the agent: at
    -- most 4 kB as the checker wrote it, which the service counts. jsonb's
    -- text spaces it out, so the bound here is twice that.
    refusal        jsonb CHECK (refusal IS NULL OR (jsonb_typeof(refusal) = 'object' AND octet_length(refusal::text) <= 8192)),
    facts          jsonb CHECK (facts IS NULL OR jsonb_typeof(facts) = 'object'),
    facts_sha256   text CHECK (facts_sha256 IS NULL OR facts_sha256 ~ '^[0-9a-f]{64}$'),
    key_id         text CHECK (key_id IS NULL OR key_id ~ '^[0-9a-f]{16}$'),
    signed_body    bytea CHECK (signed_body IS NULL OR octet_length(signed_body) <= 16384),
    signature      text CHECK (signature IS NULL OR length(signature) <= 200),
    UNIQUE (tenant_id, id),
    FOREIGN KEY (tenant_id, proposal_id) REFERENCES mandate.proposals (tenant_id, id) ON DELETE CASCADE,
    CHECK (CASE outcome
        WHEN 'attested' THEN failure IS NULL AND refusal IS NULL AND facts IS NOT NULL AND facts_sha256 IS NOT NULL
            AND key_id IS NOT NULL AND source IS NOT NULL AND checked_at IS NOT NULL AND signed_body IS NOT NULL AND signature IS NOT NULL
        WHEN 'refused' THEN failure IS NULL AND facts IS NULL AND facts_sha256 IS NULL AND source IS NULL
            AND key_id IS NOT NULL AND checked_at IS NOT NULL AND signed_body IS NOT NULL AND signature IS NOT NULL
        ELSE failure IS NOT NULL AND refusal IS NULL AND facts IS NULL AND facts_sha256 IS NULL AND source IS NULL
            AND key_id IS NULL AND checked_at IS NULL AND signed_body IS NULL AND signature IS NULL
    END)
);

CREATE INDEX attestations_proposal_idx ON mandate.attestations (tenant_id, proposal_id, seq DESC);

ALTER TABLE mandate.attestations ENABLE ROW LEVEL SECURITY;
CREATE POLICY attestations_scope ON mandate.attestations
    USING (tenant_id = mandate.current_tenant())
    WITH CHECK (tenant_id = mandate.current_tenant());

GRANT SELECT, INSERT ON mandate.attestations TO mandate_app;

CREATE FUNCTION mandate.attestations_guard() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, mandate, pg_temp AS $$
DECLARE
    v_proposal mandate.proposals;
BEGIN
    IF mandate.current_actor_kind() IS DISTINCT FROM 'system' THEN
        RAISE EXCEPTION 'only the system records a check' USING ERRCODE = 'insufficient_privilege';
    END IF;
    SELECT * INTO v_proposal FROM mandate.proposals p
        WHERE p.tenant_id = mandate.current_tenant() AND p.tenant_id = NEW.tenant_id AND p.id = NEW.proposal_id;
    IF NOT FOUND OR v_proposal.kind <> 'action' THEN
        RAISE EXCEPTION 'a check is of a proposal of the tenant' USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF NEW.as_of IS DISTINCT FROM v_proposal.as_of THEN
        RAISE EXCEPTION 'a check is as of the time its proposal is as of' USING ERRCODE = 'insufficient_privilege';
    END IF;
    NEW.answered_at := now();
    IF NEW.requested_at > now() OR NEW.requested_at < v_proposal.created_at THEN
        RAISE EXCEPTION 'a check is sent after its proposal was made, and answered after it was sent' USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF NEW.checked_at > now() + interval '1 minute' THEN
        RAISE EXCEPTION 'facts are not checked in the future' USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
END
$$;

CREATE TRIGGER attestations_guard BEFORE INSERT ON mandate.attestations
    FOR EACH ROW EXECUTE FUNCTION mandate.attestations_guard();
CREATE TRIGGER attestations_append_only BEFORE UPDATE OR DELETE ON mandate.attestations
    FOR EACH ROW EXECUTE FUNCTION mandate.forbid_change();

------------------------------------------------------------------------------
-- The facts hold at an execution
------------------------------------------------------------------------------
-- Whether every claim paired with a fact agrees with it. A pair disagrees
-- when both are present and differ, and when only one of the two is
-- present; both missing agree. Values compare as JSON does: numbers by
-- value (50 and 50.0 agree), strings by their bytes, objects and arrays
-- whole. The service's comparison (mandates.Disagreeing) is the same, and a
-- test runs both on the same cases.
CREATE FUNCTION mandate.fact_pairs_agree(p_pairs jsonb, p_payload jsonb, p_facts jsonb) RETURNS boolean
LANGUAGE plpgsql IMMUTABLE SET search_path = pg_catalog, mandate, pg_temp AS $$
DECLARE
    v_pair  jsonb;
    v_claim jsonb;
    v_fact  jsonb;
BEGIN
    FOR v_pair IN SELECT p FROM jsonb_array_elements(p_pairs) AS p LOOP
        -- A path's keys start with a letter or an underscore, so none is
        -- ever read as an array index.
        v_claim := p_payload #> string_to_array(v_pair->>'claim', '.');
        v_fact := p_facts #> string_to_array(v_pair->>'fact', '.');
        IF v_claim IS NULL AND v_fact IS NULL THEN
            CONTINUE;
        END IF;
        IF v_claim IS NULL OR v_fact IS NULL OR v_claim <> v_fact THEN
            RETURN false;
        END IF;
    END LOOP;
    RETURN true;
END
$$;
GRANT EXECUTE ON FUNCTION mandate.fact_pairs_agree(jsonb, jsonb, jsonb) TO mandate_app;

-- An execution, or a dry run's would_allow, of a proposal whose action
-- declares facts rests on the proposal's newest completed check: one that
-- attested facts, for the payload as proposed and the proposal's own as-of
-- time, signed by a key the action still trusts, fresh by the database's
-- clock (or as of a time, and then only for a dry run), cited by the basis,
-- and with no paired claim that disagrees. A check that could not reach
-- the checker completed nothing, and leaves an earlier one in place. Its
-- own trigger, so proposals_on_update is left as it is. That the facts'
-- signature holds, that they fit the action's facts schema and that the
-- digests are the canonical forms are the service's to check: Postgres has
-- no Ed25519, and the signed bytes are kept so anyone can check them.
CREATE FUNCTION mandate.proposals_facts_hold() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, mandate, pg_temp AS $$
DECLARE
    v_action mandate.actions;
    v_check  mandate.attestations;
BEGIN
    IF OLD.status <> 'pending' OR NEW.status NOT IN ('executed', 'would_allow') THEN
        RETURN NEW;
    END IF;
    SELECT * INTO v_action FROM mandate.actions x WHERE x.tenant_id = OLD.tenant_id AND x.key = OLD.action;
    IF NOT FOUND OR v_action.facts_schema IS NULL THEN
        RETURN NEW;
    END IF;
    SELECT * INTO v_check FROM mandate.attestations a
        WHERE a.tenant_id = OLD.tenant_id AND a.proposal_id = OLD.id
            AND NOT (a.outcome = 'failed' AND a.failure = 'unreachable')
        ORDER BY a.seq DESC
        LIMIT 1;
    IF NOT FOUND
        OR v_check.outcome <> 'attested'
        -- A waiting proposal's payload is the one proposed, and checked;
        -- an edit comes only with a person's approval.
        OR OLD.payload IS DISTINCT FROM OLD.proposed_payload
        OR v_check.as_of IS DISTINCT FROM OLD.as_of
        OR NOT v_action.fact_keys @> jsonb_build_array(jsonb_build_object('kid', v_check.key_id))
        OR (v_check.as_of IS NULL AND least(v_check.checked_at, v_check.answered_at) + v_action.facts_valid_for <= now())
        OR (v_check.as_of IS NOT NULL AND NEW.status <> 'would_allow')
        OR jsonb_typeof(NEW.execution_basis->'facts') IS DISTINCT FROM 'object'
        OR NEW.execution_basis->'facts'->>'attestationId' IS DISTINCT FROM v_check.id::text
        OR NEW.execution_basis->'facts'->>'sha256' IS DISTINCT FROM v_check.facts_sha256
        OR NEW.execution_basis->'facts'->>'keyId' IS DISTINCT FROM v_check.key_id
        OR NOT mandate.fact_pairs_agree(v_action.fact_pairs, OLD.payload, v_check.facts) THEN
        RAISE EXCEPTION 'a proposal of an action that declares facts is executed, or would be allowed, only on its newest check''s facts: attested for its payload and as-of time, signed by a key the action still trusts, fresh (or as of a time, for a dry run), cited by the basis, and agreeing with every claim paired with them'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
END
$$;

CREATE TRIGGER proposals_facts_hold BEFORE UPDATE ON mandate.proposals
    FOR EACH ROW EXECUTE FUNCTION mandate.proposals_facts_hold();

CREATE OR REPLACE FUNCTION mandate.schema_level() RETURNS int
LANGUAGE sql IMMUTABLE AS 'SELECT 14';
