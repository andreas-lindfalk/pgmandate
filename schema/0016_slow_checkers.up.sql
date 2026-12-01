-- A slow checker (docs/design-facts.md): two failures more, beside
-- unreachable, that a retry may pass. timeout is a checker that took the
-- request and did not answer within the attempt; checker_error is one that
-- answered a 5xx, or 408, 425 or 429 ("not now"), which were unreachable
-- before. Like unreachable, they complete nothing: they are tried again,
-- and leave an earlier attestation in place. What completed nothing is said
-- once, in mandate.check_completed, which every read of a proposal's newest
-- completed check uses; the service's twin is facts.Completed, and a test
-- holds the two together.

ALTER TABLE mandate.attestations DROP CONSTRAINT attestations_failure_check;
ALTER TABLE mandate.attestations ADD CONSTRAINT attestations_failure_check
    CHECK (failure IN ('unreachable', 'timeout', 'checker_error', 'bad_answer', 'bad_signature', 'unknown_key', 'wrong_check', 'stale', 'too_large', 'schema'));

-- Whether a check completed: any but a failure a retry may pass.
CREATE FUNCTION mandate.check_completed(p_outcome text, p_failure text) RETURNS boolean
LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT coalesce(NOT (p_outcome = 'failed' AND p_failure IN ('unreachable', 'timeout', 'checker_error')), true)
$$;
GRANT EXECUTE ON FUNCTION mandate.check_completed(text, text) TO mandate_app;

-- As in 0015, reading the newest completed check through check_completed.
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
            AND mandate.check_completed(a.outcome, a.failure)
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

CREATE OR REPLACE FUNCTION mandate.schema_level() RETURNS int
LANGUAGE sql IMMUTABLE AS 'SELECT 16';
