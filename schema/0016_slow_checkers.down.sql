CREATE OR REPLACE FUNCTION mandate.schema_level() RETURNS int
LANGUAGE sql IMMUTABLE AS 'SELECT 15';

-- proposals_facts_hold as 0015 left it.
CREATE OR REPLACE FUNCTION mandate.proposals_facts_hold() RETURNS trigger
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
        IF NEW.execution_basis ? 'facts' THEN
            RAISE EXCEPTION 'a basis cites facts only for an action that declares them' USING ERRCODE = 'insufficient_privilege';
        END IF;
        RETURN NEW;
    END IF;
    SELECT * INTO v_check FROM mandate.attestations a
        WHERE a.tenant_id = OLD.tenant_id AND a.proposal_id = OLD.id
            AND NOT (a.outcome = 'failed' AND a.failure = 'unreachable')
        ORDER BY a.seq DESC
        LIMIT 1;
    IF NOT FOUND
        OR v_check.outcome <> 'attested'
        OR OLD.payload IS DISTINCT FROM OLD.proposed_payload
        OR v_check.as_of IS DISTINCT FROM OLD.as_of
        OR NOT v_action.fact_keys @> jsonb_build_array(jsonb_build_object('kid', v_check.key_id))
        OR (v_check.as_of IS NULL AND least(v_check.checked_at, v_check.answered_at) + v_action.facts_valid_for <= now())
        OR (v_check.as_of IS NOT NULL AND NEW.status <> 'would_allow')
        OR (v_action.facts_from_record AND NOT OLD.dry_run AND v_check.source IS DISTINCT FROM 'system_of_record')
        OR jsonb_typeof(NEW.execution_basis->'facts') IS DISTINCT FROM 'object'
        OR NEW.execution_basis->'facts'->>'attestationId' IS DISTINCT FROM v_check.id::text
        OR NEW.execution_basis->'facts'->>'sha256' IS DISTINCT FROM v_check.facts_sha256
        OR NEW.execution_basis->'facts'->>'keyId' IS DISTINCT FROM v_check.key_id
        OR NOT mandate.fact_pairs_agree(v_action.fact_pairs, OLD.payload, v_check.facts) THEN
        RAISE EXCEPTION 'a proposal of an action that declares facts is executed, or would be allowed, only on its newest check''s facts: attested for its payload and as-of time, signed by a key the action still trusts, fresh (or as of a time, for a dry run), from the system of record where the action requires it, cited by the basis, and agreeing with every claim paired with them'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
END
$$;

DROP FUNCTION mandate.check_completed(text, text);

-- The rows are append-only, so a timeout or checker_error stays as it was
-- written: the old check holds for new rows only. 0.2.0 then reads such a
-- row as a completed failure, so the proposal waits for a person rather
-- than goes on an older attestation.
ALTER TABLE mandate.attestations DROP CONSTRAINT attestations_failure_check;
ALTER TABLE mandate.attestations ADD CONSTRAINT attestations_failure_check
    CHECK (failure IN ('unreachable', 'bad_answer', 'bad_signature', 'unknown_key', 'wrong_check', 'stale', 'too_large', 'schema')) NOT VALID;
