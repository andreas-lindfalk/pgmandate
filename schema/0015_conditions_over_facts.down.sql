CREATE OR REPLACE FUNCTION mandate.schema_level() RETURNS int
LANGUAGE sql IMMUTABLE AS 'SELECT 14';

-- The definitions 0015 replaced, as 0001, 0004 and 0014 left them, with
-- 0010's fixed path on the PL/pgSQL ones.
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

CREATE OR REPLACE FUNCTION mandate.basis_holds(p_tenant uuid, p_agent uuid, p_action text, p_payload jsonb, p_basis jsonb) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT EXISTS (
        SELECT 1 FROM mandate.mandates m
        JOIN mandate.agents a ON a.id = p_agent AND a.tenant_id = p_tenant AND a.revoked_at IS NULL
        WHERE m.id = (p_basis->>'mandateId')::uuid
            -- The id as text must be the canonical form, since the spend is
            -- counted by comparing it as text.
            AND p_basis->>'mandateId' = m.id::text
            AND m.tenant_id = p_tenant
            AND (m.agent_id IS NULL OR m.agent_id = p_agent)
            AND m.revoked_at IS NULL
            AND now() >= m.valid_from AND now() < m.valid_until
            AND m.max_risk = p_basis->>'maxRisk'
            AND m.policy_ref = p_basis->>'policyRef'
            AND jsonb_typeof(p_basis->'budgets') = 'array'
            AND jsonb_array_length(p_basis->'budgets') = 1
            AND p_basis->'budgets'->0->>'kind' = 'count'
            AND jsonb_typeof(p_basis->'budgets'->0->'limit') = 'number'
            AND jsonb_typeof(p_basis->'budgets'->0->'spent') = 'number'
            AND (p_basis->'budgets'->0->>'limit')::numeric = m.budget_count
            AND (p_basis->'budgets'->0->>'spent')::numeric = mandate.spent_count(m.id)
            AND mandate.spent_count(m.id) < m.budget_count
            AND mandate.covers(m.actions, p_action)
            AND m.condition IS NOT DISTINCT FROM p_basis->>'condition'
            AND (m.condition_plan IS NULL OR mandate.condition_holds(m.condition_plan, p_action, p_payload) IS TRUE)
            -- A defined action must allow execution and not be removed.
            AND NOT EXISTS (
                SELECT 1 FROM mandate.actions x
                WHERE x.tenant_id = p_tenant AND x.key = p_action AND (NOT x.may_execute OR x.removed_at IS NOT NULL))
    )
$$;

CREATE OR REPLACE FUNCTION mandate.condition_value(p_path jsonb, p_action text, p_payload jsonb) RETURNS jsonb
LANGUAGE plpgsql IMMUTABLE SET search_path = pg_catalog, mandate, pg_temp AS $$
DECLARE
    v_current jsonb := p_payload;
BEGIN
    IF jsonb_typeof(p_path) IS DISTINCT FROM 'array' OR jsonb_array_length(p_path) = 0
        OR jsonb_typeof(p_path->0) IS DISTINCT FROM 'string' THEN
        RETURN NULL;
    END IF;
    IF p_path->>0 = 'action' THEN
        RETURN CASE WHEN jsonb_array_length(p_path) = 1 THEN to_jsonb(p_action) END;
    END IF;
    IF p_path->>0 <> 'payload' OR jsonb_array_length(p_path) < 2 THEN
        RETURN NULL;
    END IF;
    FOR i IN 1 .. jsonb_array_length(p_path) - 1 LOOP
        IF jsonb_typeof(v_current) IS DISTINCT FROM 'object' OR jsonb_typeof(p_path->i) IS DISTINCT FROM 'string' THEN
            RETURN NULL;
        END IF;
        v_current := v_current -> (p_path->>i);
    END LOOP;
    RETURN v_current;
END
$$;

CREATE OR REPLACE FUNCTION mandate.condition_holds(p_plan jsonb, p_action text, p_payload jsonb) RETURNS boolean
LANGUAGE plpgsql IMMUTABLE SET search_path = pg_catalog, mandate, pg_temp AS $$
DECLARE
    v_op      text := p_plan->>'op';
    v_arg     jsonb;
    v_result  boolean;
    v_unknown boolean := false;
    v_value   jsonb;
    v_parent  jsonb;
    v_length  int;
BEGIN
    IF jsonb_typeof(p_plan) IS DISTINCT FROM 'object' THEN
        RETURN NULL;
    END IF;
    IF v_op IN ('and', 'or') THEN
        IF jsonb_typeof(p_plan->'args') IS DISTINCT FROM 'array' OR jsonb_array_length(p_plan->'args') = 0 THEN
            RETURN NULL;
        END IF;
        -- false decides and, true decides or, whatever else is unknown.
        FOR v_arg IN SELECT a FROM jsonb_array_elements(p_plan->'args') AS a LOOP
            v_result := mandate.condition_holds(v_arg, p_action, p_payload);
            IF v_result IS NULL THEN
                v_unknown := true;
            ELSIF v_result = (v_op = 'or') THEN
                RETURN v_result;
            END IF;
        END LOOP;
        RETURN CASE WHEN v_unknown THEN NULL ELSE v_op = 'and' END;
    ELSIF v_op = 'not' THEN
        IF jsonb_typeof(p_plan->'args') IS DISTINCT FROM 'array' OR jsonb_array_length(p_plan->'args') <> 1 THEN
            RETURN NULL;
        END IF;
        RETURN NOT mandate.condition_holds(p_plan->'args'->0, p_action, p_payload);
    ELSIF v_op IN ('==', '!=', '<', '<=', '>', '>=') THEN
        RETURN mandate.condition_compare(v_op, mandate.condition_value(p_plan->'path', p_action, p_payload), p_plan->'value');
    ELSIF v_op = 'in' THEN
        v_value := mandate.condition_value(p_plan->'path', p_action, p_payload);
        IF v_value IS NULL OR jsonb_typeof(p_plan->'values') IS DISTINCT FROM 'array' OR jsonb_array_length(p_plan->'values') = 0 THEN
            RETURN NULL;
        END IF;
        v_result := false;
        FOR v_arg IN SELECT a FROM jsonb_array_elements(p_plan->'values') AS a LOOP
            IF jsonb_typeof(v_arg) IS DISTINCT FROM jsonb_typeof(v_value) THEN
                RETURN NULL;
            END IF;
            -- Values of a kind that does not compare (null, objects, arrays)
            -- make the answer unknown, never a plain no.
            CASE mandate.condition_compare('==', v_value, v_arg)
                WHEN true THEN v_result := true;
                WHEN false THEN NULL;
                ELSE RETURN NULL;
            END CASE;
        END LOOP;
        RETURN v_result;
    ELSIF v_op = 'has' THEN
        IF jsonb_typeof(p_plan->'path') IS DISTINCT FROM 'array' THEN
            RETURN NULL;
        END IF;
        v_length := jsonb_array_length(p_plan->'path');
        IF v_length < 2 OR p_plan->'path'->>0 IS DISTINCT FROM 'payload'
            OR jsonb_typeof(p_plan->'path'->(v_length - 1)) IS DISTINCT FROM 'string' THEN
            RETURN NULL;
        END IF;
        -- The parent of a top level field is the payload itself.
        v_parent := CASE WHEN v_length = 2 THEN p_payload
            ELSE mandate.condition_value((p_plan->'path') - (v_length - 1), p_action, p_payload) END;
        IF jsonb_typeof(v_parent) IS DISTINCT FROM 'object' THEN
            RETURN NULL;
        END IF;
        RETURN v_parent ? (p_plan->'path'->>(v_length - 1));
    END IF;
    RETURN NULL;
END
$$;

CREATE OR REPLACE FUNCTION mandate.valid_condition_path(p_path jsonb) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE WHEN jsonb_typeof(p_path) = 'array' THEN COALESCE(
        jsonb_array_length(p_path) BETWEEN 1 AND 11
        AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(p_path) AS s
            WHERE jsonb_typeof(s) IS DISTINCT FROM 'string' OR octet_length(s #>> '{}') NOT BETWEEN 1 AND 200)
        AND ((p_path->>0 = 'payload' AND jsonb_array_length(p_path) >= 2)
            OR (p_path->>0 = 'action' AND jsonb_array_length(p_path) = 1)), false)
        ELSE false END
$$;

CREATE OR REPLACE FUNCTION mandate.valid_condition_node(p_node jsonb, p_depth int) RETURNS boolean
LANGUAGE plpgsql IMMUTABLE SET search_path = pg_catalog, mandate, pg_temp AS $$
DECLARE
    v_op    text;
    v_keys  text[];
    v_arg   jsonb;
    v_kind  text;
BEGIN
    IF p_depth > 64 OR jsonb_typeof(p_node) IS DISTINCT FROM 'object' OR jsonb_typeof(p_node->'op') IS DISTINCT FROM 'string' THEN
        RETURN false;
    END IF;
    v_op := p_node->>'op';
    -- The fields a node carries, to hold against the fields of its op.
    v_keys := ARRAY(SELECT k FROM jsonb_object_keys(p_node) AS k ORDER BY k COLLATE "C");
    IF v_op IN ('and', 'or', 'not') THEN
        -- The length is asked only of what is known to be an array: the
        -- order in which an OR is evaluated is not promised.
        IF v_keys <> ARRAY['args', 'op'] OR jsonb_typeof(p_node->'args') IS DISTINCT FROM 'array' THEN
            RETURN false;
        END IF;
        IF jsonb_array_length(p_node->'args') NOT BETWEEN 1 AND 100
            OR (v_op = 'not' AND jsonb_array_length(p_node->'args') <> 1) THEN
            RETURN false;
        END IF;
        FOR v_arg IN SELECT a FROM jsonb_array_elements(p_node->'args') AS a LOOP
            IF mandate.valid_condition_node(v_arg, p_depth + 1) IS NOT TRUE THEN
                RETURN false;
            END IF;
        END LOOP;
        RETURN true;
    ELSIF v_op IN ('==', '!=', '<', '<=', '>', '>=') THEN
        IF v_keys <> ARRAY['op', 'path', 'value'] THEN
            RETURN false;
        END IF;
        v_kind := jsonb_typeof(p_node->'value');
        RETURN COALESCE(mandate.valid_condition_path(p_node->'path')
            AND v_kind IN ('number', 'string', 'boolean')
            AND (v_kind <> 'boolean' OR v_op IN ('==', '!='))
            AND (p_node->'path'->>0 <> 'action' OR (v_kind = 'string' AND v_op IN ('==', '!='))), false);
    ELSIF v_op = 'in' THEN
        IF v_keys <> ARRAY['op', 'path', 'values'] OR NOT mandate.valid_condition_path(p_node->'path')
            OR jsonb_typeof(p_node->'values') IS DISTINCT FROM 'array' THEN
            RETURN false;
        END IF;
        IF jsonb_array_length(p_node->'values') NOT BETWEEN 1 AND 100 THEN
            RETURN false;
        END IF;
        v_kind := jsonb_typeof(p_node->'values'->0);
        RETURN COALESCE(v_kind IN ('number', 'string', 'boolean')
            AND (p_node->'path'->>0 <> 'action' OR v_kind = 'string')
            AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(p_node->'values') AS v WHERE jsonb_typeof(v) <> v_kind), false);
    ELSIF v_op = 'has' THEN
        RETURN COALESCE(v_keys = ARRAY['op', 'path'] AND mandate.valid_condition_path(p_node->'path')
            AND p_node->'path'->>0 = 'payload', false);
    END IF;
    RETURN false;
END
$$;

DROP FUNCTION mandate.condition_holds(jsonb, text, jsonb, jsonb);
DROP FUNCTION mandate.condition_value(jsonb, text, jsonb, jsonb);
DROP FUNCTION mandate.basis_facts(uuid, jsonb);
DROP FUNCTION mandate.plan_reads_only(jsonb, jsonb);
DROP FUNCTION mandate.plan_payload_paths(jsonb);

ALTER TABLE mandate.actions
    DROP CONSTRAINT actions_claim_fields_with_facts_only,
    DROP CONSTRAINT actions_facts_rules_need_facts,
    DROP COLUMN facts_from_record,
    DROP COLUMN claim_fields,
    DROP COLUMN facts_only;

DROP FUNCTION mandate.valid_claim_fields(jsonb);
