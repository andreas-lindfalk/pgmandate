-- Facts a system attests, step 2 (docs/design-facts.md): a mandate's
-- condition reads facts.* beside payload.* and action. Both evaluators read
-- the facts: the service's Plan and the database's condition_holds, which
-- gains them as a fourth argument. An owner may hold an action to facts
-- only, with the payload fields a condition may still read, and may require
-- that a live allowance rests on facts from the system of record.

-- A plan's path: ["action"], or ["payload", key, ...], or ["facts", key, ...].
CREATE OR REPLACE FUNCTION mandate.valid_condition_path(p_path jsonb) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE WHEN jsonb_typeof(p_path) = 'array' THEN COALESCE(
        jsonb_array_length(p_path) BETWEEN 1 AND 11
        AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(p_path) AS s
            WHERE jsonb_typeof(s) IS DISTINCT FROM 'string' OR octet_length(s #>> '{}') NOT BETWEEN 1 AND 200)
        AND ((p_path->>0 IN ('payload', 'facts') AND jsonb_array_length(p_path) >= 2)
            OR (p_path->>0 = 'action' AND jsonb_array_length(p_path) = 1)), false)
        ELSE false END
$$;

-- As in 0004, with has() on a fact as on a payload field.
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
    v_keys := ARRAY(SELECT k FROM jsonb_object_keys(p_node) AS k ORDER BY k COLLATE "C");
    IF v_op IN ('and', 'or', 'not') THEN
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
            AND p_node->'path'->>0 IN ('payload', 'facts'), false);
    END IF;
    RETURN false;
END
$$;

-- The value a plan's path names, over the action, the payload and the
-- facts: every step an object, so a key is never read as an array index.
-- NULL when there is no such value, and for any fact when there are no
-- facts.
CREATE FUNCTION mandate.condition_value(p_path jsonb, p_action text, p_payload jsonb, p_facts jsonb) RETURNS jsonb
LANGUAGE plpgsql IMMUTABLE SET search_path = pg_catalog, mandate, pg_temp AS $$
DECLARE
    v_current jsonb;
BEGIN
    IF jsonb_typeof(p_path) IS DISTINCT FROM 'array' OR jsonb_array_length(p_path) = 0
        OR jsonb_typeof(p_path->0) IS DISTINCT FROM 'string' THEN
        RETURN NULL;
    END IF;
    IF p_path->>0 = 'action' THEN
        RETURN CASE WHEN jsonb_array_length(p_path) = 1 THEN to_jsonb(p_action) END;
    END IF;
    IF p_path->>0 NOT IN ('payload', 'facts') OR jsonb_array_length(p_path) < 2 THEN
        RETURN NULL;
    END IF;
    v_current := CASE WHEN p_path->>0 = 'payload' THEN p_payload ELSE p_facts END;
    FOR i IN 1 .. jsonb_array_length(p_path) - 1 LOOP
        IF jsonb_typeof(v_current) IS DISTINCT FROM 'object' OR jsonb_typeof(p_path->i) IS DISTINCT FROM 'string' THEN
            RETURN NULL;
        END IF;
        v_current := v_current -> (p_path->>i);
    END LOOP;
    RETURN v_current;
END
$$;

-- A condition's plan over the action, the payload and the facts: true,
-- false, or NULL when it cannot be evaluated. Only true allows. The
-- service's evaluation (mandates.Plan) is the same, case for case, and a
-- test runs both on the same cases.
CREATE FUNCTION mandate.condition_holds(p_plan jsonb, p_action text, p_payload jsonb, p_facts jsonb) RETURNS boolean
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
        FOR v_arg IN SELECT a FROM jsonb_array_elements(p_plan->'args') AS a LOOP
            v_result := mandate.condition_holds(v_arg, p_action, p_payload, p_facts);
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
        RETURN NOT mandate.condition_holds(p_plan->'args'->0, p_action, p_payload, p_facts);
    ELSIF v_op IN ('==', '!=', '<', '<=', '>', '>=') THEN
        RETURN mandate.condition_compare(v_op, mandate.condition_value(p_plan->'path', p_action, p_payload, p_facts), p_plan->'value');
    ELSIF v_op = 'in' THEN
        v_value := mandate.condition_value(p_plan->'path', p_action, p_payload, p_facts);
        IF v_value IS NULL OR jsonb_typeof(p_plan->'values') IS DISTINCT FROM 'array' OR jsonb_array_length(p_plan->'values') = 0 THEN
            RETURN NULL;
        END IF;
        v_result := false;
        FOR v_arg IN SELECT a FROM jsonb_array_elements(p_plan->'values') AS a LOOP
            IF jsonb_typeof(v_arg) IS DISTINCT FROM jsonb_typeof(v_value) THEN
                RETURN NULL;
            END IF;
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
        IF v_length < 2 OR p_plan->'path'->>0 NOT IN ('payload', 'facts')
            OR jsonb_typeof(p_plan->'path'->(v_length - 1)) IS DISTINCT FROM 'string' THEN
            RETURN NULL;
        END IF;
        -- The parent of a top level field is the payload, or the facts.
        v_parent := CASE
            WHEN v_length > 2 THEN mandate.condition_value((p_plan->'path') - (v_length - 1), p_action, p_payload, p_facts)
            WHEN p_plan->'path'->>0 = 'payload' THEN p_payload
            ELSE p_facts END;
        IF jsonb_typeof(v_parent) IS DISTINCT FROM 'object' THEN
            RETURN NULL;
        END IF;
        RETURN v_parent ? (p_plan->'path'->>(v_length - 1));
    END IF;
    RETURN NULL;
END
$$;

-- The forms of 0001, over no facts, for a server one version older that
-- calls them.
CREATE OR REPLACE FUNCTION mandate.condition_value(p_path jsonb, p_action text, p_payload jsonb) RETURNS jsonb
LANGUAGE sql IMMUTABLE AS 'SELECT mandate.condition_value($1, $2, $3, NULL::jsonb)';
CREATE OR REPLACE FUNCTION mandate.condition_holds(p_plan jsonb, p_action text, p_payload jsonb) RETURNS boolean
LANGUAGE sql IMMUTABLE AS 'SELECT mandate.condition_holds($1, $2, $3, NULL::jsonb)';

GRANT EXECUTE ON FUNCTION mandate.condition_value(jsonb, text, jsonb, jsonb), mandate.condition_holds(jsonb, text, jsonb, jsonb) TO mandate_app;

-- The payload paths a plan reads, each without its root, as a jsonb array
-- of keys: what facts_only holds to claim_fields.
CREATE FUNCTION mandate.plan_payload_paths(p_plan jsonb) RETURNS SETOF jsonb
LANGUAGE sql IMMUTABLE AS $$
    SELECT DISTINCT (n->'path') - 0 FROM jsonb_path_query(p_plan, 'strict $.**') AS n
    WHERE jsonb_typeof(n) = 'object' AND jsonb_typeof(n->'path') = 'array' AND n->'path'->>0 = 'payload'
$$;

-- Whether every payload path a plan reads is one of the claim fields,
-- dotted paths as a field's path is written.
CREATE FUNCTION mandate.plan_reads_only(p_plan jsonb, p_claim_fields jsonb) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
    SELECT NOT EXISTS (
        SELECT 1 FROM mandate.plan_payload_paths(p_plan) AS f(path)
        WHERE NOT EXISTS (SELECT 1 FROM jsonb_array_elements_text(p_claim_fields) AS c
            WHERE to_jsonb(string_to_array(c, '.')) = f.path))
$$;

GRANT EXECUTE ON FUNCTION mandate.plan_payload_paths(jsonb), mandate.plan_reads_only(jsonb, jsonb) TO mandate_app;

-- An action's claim fields: at most 50 dotted paths, unique.
CREATE FUNCTION mandate.valid_claim_fields(p_fields jsonb) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE WHEN jsonb_typeof(p_fields) = 'array' THEN COALESCE(
        jsonb_array_length(p_fields) <= 50
        AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(p_fields) AS f
            WHERE jsonb_typeof(f) IS DISTINCT FROM 'string' OR NOT mandate.valid_field_path(f #>> '{}'))
        AND (SELECT count(DISTINCT f) = count(*) FROM jsonb_array_elements(p_fields) AS f), false)
        ELSE false END
$$;
GRANT EXECUTE ON FUNCTION mandate.valid_claim_fields(jsonb) TO mandate_app;

ALTER TABLE mandate.actions
    -- Conditions of mandates covering it read facts, the action, and the
    -- payload fields named in claim_fields, nothing else.
    ADD COLUMN facts_only boolean NOT NULL DEFAULT false,
    ADD COLUMN claim_fields jsonb NOT NULL DEFAULT '[]' CHECK (mandate.valid_claim_fields(claim_fields)),
    -- A live proposal is allowed only on facts read from the system of
    -- record, not from a replica.
    ADD COLUMN facts_from_record boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT actions_facts_rules_need_facts CHECK (facts_schema IS NOT NULL OR (NOT facts_only AND NOT facts_from_record AND claim_fields = '[]'::jsonb)),
    ADD CONSTRAINT actions_claim_fields_with_facts_only CHECK (facts_only OR claim_fields = '[]'::jsonb);

-- The facts a basis cites: those of the tenant's attested check it names.
-- That the check is the proposal's newest completed one is held by
-- proposals_facts_hold, beside it.
CREATE FUNCTION mandate.basis_facts(p_tenant uuid, p_basis jsonb) RETURNS jsonb
LANGUAGE sql STABLE AS $$
    SELECT a.facts FROM mandate.attestations a
    WHERE a.tenant_id = p_tenant AND a.outcome = 'attested'
        -- Compared as a uuid, so the key finds it, once it has the form of one.
        AND a.id = CASE WHEN p_basis->'facts'->>'attestationId' ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
            THEN (p_basis->'facts'->>'attestationId')::uuid END
$$;
GRANT EXECUTE ON FUNCTION mandate.basis_facts(uuid, jsonb) TO mandate_app;

-- As in 0001, with the condition evaluated over the payload and the facts
-- the basis cites, and an action held to facts only refusing a condition
-- that reads a payload path outside its claim fields.
CREATE OR REPLACE FUNCTION mandate.basis_holds(p_tenant uuid, p_agent uuid, p_action text, p_payload jsonb, p_basis jsonb) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT EXISTS (
        SELECT 1 FROM mandate.mandates m
        JOIN mandate.agents a ON a.id = p_agent AND a.tenant_id = p_tenant AND a.revoked_at IS NULL
        WHERE m.id = (p_basis->>'mandateId')::uuid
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
            AND (m.condition_plan IS NULL
                OR mandate.condition_holds(m.condition_plan, p_action, p_payload, mandate.basis_facts(p_tenant, p_basis)) IS TRUE)
            -- A defined action must allow execution and not be removed, and
            -- one held to facts only takes no condition that reads a claim
            -- outside its claim fields.
            AND NOT EXISTS (
                SELECT 1 FROM mandate.actions x
                WHERE x.tenant_id = p_tenant AND x.key = p_action
                    AND (NOT x.may_execute OR x.removed_at IS NOT NULL
                        OR (x.facts_only AND m.condition_plan IS NOT NULL AND NOT mandate.plan_reads_only(m.condition_plan, x.claim_fields))))
    )
$$;

-- As in 0014, and two refusals more: a basis that cites facts for an action
-- that declares none, so a condition is never evaluated over another
-- proposal's facts; and, for an action that requires facts from the system
-- of record, a live allowance on facts from a replica.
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

CREATE OR REPLACE FUNCTION mandate.schema_level() RETURNS int
LANGUAGE sql IMMUTABLE AS 'SELECT 15';
