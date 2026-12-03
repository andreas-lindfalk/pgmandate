-- Limits per key (docs/design-limits-per-key.md), last of three: the
-- counts, and the rules that hold an execution to them.

-- How many of an action were carried out for a key within the window that
-- ends now: executions under any mandate and approvals by a person, by when
-- each was decided. There is no upper bound in time, so a decision by a
-- transaction that began later than this one is counted too.
CREATE FUNCTION mandate.key_count(p_tenant uuid, p_action text, p_field text, p_value jsonb, p_window_seconds bigint) RETURNS bigint
LANGUAGE sql STABLE AS $$
    SELECT count(*)::bigint FROM mandate.proposals p
    WHERE p.tenant_id = p_tenant AND p.action = p_action
        AND p.key_field = p_field AND p.key_value = p_value
        AND p.status IN ('executed', 'approved')
        AND p.decided_at > now() - make_interval(secs => p_window_seconds)
$$;
GRANT EXECUTE ON FUNCTION mandate.key_count(uuid, text, text, jsonb, bigint) TO mandate_app;

-- How many executions a mandate has allowed within the window that ends
-- now, as spent_count counts the month. No upper bound in time.
CREATE FUNCTION mandate.spent_within(p_mandate uuid, p_window_seconds bigint) RETURNS bigint
LANGUAGE sql STABLE AS $$
    SELECT count(*)::bigint FROM mandate.proposals p
    WHERE p.tenant_id = (SELECT m.tenant_id FROM mandate.mandates m WHERE m.id = p_mandate)
        AND p.status = 'executed' AND p.execution_basis->>'mandateId' = p_mandate::text
        AND p.decided_at > now() - make_interval(secs => p_window_seconds)
$$;
GRANT EXECUTE ON FUNCTION mandate.spent_within(uuid, bigint) TO mandate_app;

-- As in 0015, with the basis's budgets held to the mandate's "at most" as
-- well: after the month's count, one entry for each, in the mandate's
-- order, with its count and window as granted, what the database counts
-- within the window, and room for one more.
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
            AND jsonb_array_length(p_basis->'budgets') = 1 + jsonb_array_length(m.at_most)
            AND p_basis->'budgets'->0->>'kind' = 'count'
            AND jsonb_typeof(p_basis->'budgets'->0->'limit') = 'number'
            AND jsonb_typeof(p_basis->'budgets'->0->'spent') = 'number'
            AND (p_basis->'budgets'->0->>'limit')::numeric = m.budget_count
            AND (p_basis->'budgets'->0->>'spent')::numeric = mandate.spent_count(m.id)
            AND mandate.spent_count(m.id) < m.budget_count
            AND NOT EXISTS (
                SELECT 1 FROM jsonb_array_elements(m.at_most) WITH ORDINALITY AS t(l, i)
                CROSS JOIN LATERAL (SELECT p_basis->'budgets'->(t.i::int) AS b) AS cited
                WHERE NOT coalesce(
                    cited.b->>'kind' = 'window'
                    AND jsonb_typeof(cited.b->'limit') = 'number'
                    AND jsonb_typeof(cited.b->'spent') = 'number'
                    AND jsonb_typeof(cited.b->'windowSeconds') = 'number'
                    AND (cited.b->>'limit')::numeric = (t.l->>'count')::numeric
                    AND (cited.b->>'windowSeconds')::numeric = (t.l->>'windowSeconds')::numeric
                    AND (cited.b->>'spent')::numeric = mandate.spent_within(m.id, (t.l->>'windowSeconds')::bigint)
                    AND mandate.spent_within(m.id, (t.l->>'windowSeconds')::bigint) < (t.l->>'count')::bigint,
                    false))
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

------------------------------------------------------------------------------
-- The action's cap, held when a proposal is carried out
------------------------------------------------------------------------------
-- A proposal of an action with a cap is executed, or would be allowed,
-- only while fewer than the cap were carried out for its key within the
-- window, and its basis says what was counted. Every decision that counts,
-- an execution and a person's approval, first takes the tenant's log lock,
-- which it takes anyway to write its event, so the count an execution
-- makes is of everything decided before it: two executions cannot both
-- take a key's last place, nor an execution slip past an approval made a
-- moment before. A person is not held to the cap.
CREATE FUNCTION mandate.proposals_per_key() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, mandate, pg_temp AS $$
DECLARE
    v_action mandate.actions;
    v_spent  bigint;
BEGIN
    IF OLD.status <> 'pending' OR NEW.status NOT IN ('executed', 'would_allow', 'approved') THEN
        RETURN NEW;
    END IF;
    SELECT * INTO v_action FROM mandate.actions x WHERE x.tenant_id = OLD.tenant_id AND x.key = OLD.action;
    IF NOT FOUND OR v_action.per_key_count IS NULL THEN
        IF NEW.status <> 'approved' AND NEW.execution_basis ? 'perKey' THEN
            RAISE EXCEPTION 'a basis cites a cap per key only for an action that has one' USING ERRCODE = 'insufficient_privilege';
        END IF;
        RETURN NEW;
    END IF;
    PERFORM mandate.lock_tenant(OLD.tenant_id, 'log');
    IF NEW.status = 'approved' THEN
        RETURN NEW;
    END IF;
    -- The count follows the lock, which holds only when each statement
    -- sees what committed before it.
    IF current_setting('transaction_isolation') <> 'read committed' THEN
        RAISE EXCEPTION 'a proposal is executed under read committed isolation only, so the cap is counted after the lock'
            USING ERRCODE = 'feature_not_supported';
    END IF;
    IF OLD.key_value IS NULL OR OLD.key_field IS DISTINCT FROM v_action.key_field THEN
        RAISE EXCEPTION 'a proposal without its action''s key waits for a person while the action has a cap per key'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    v_spent := mandate.key_count(OLD.tenant_id, OLD.action, OLD.key_field, OLD.key_value, v_action.per_key_window_seconds);
    IF v_spent >= v_action.per_key_count
        OR jsonb_typeof(NEW.execution_basis->'perKey') IS DISTINCT FROM 'object'
        OR NEW.execution_basis->'perKey'->>'field' IS DISTINCT FROM v_action.key_field
        OR jsonb_typeof(NEW.execution_basis->'perKey'->'limit') IS DISTINCT FROM 'number'
        OR jsonb_typeof(NEW.execution_basis->'perKey'->'windowSeconds') IS DISTINCT FROM 'number'
        OR jsonb_typeof(NEW.execution_basis->'perKey'->'spent') IS DISTINCT FROM 'number'
        OR (NEW.execution_basis->'perKey'->>'limit')::numeric <> v_action.per_key_count
        OR (NEW.execution_basis->'perKey'->>'windowSeconds')::numeric <> v_action.per_key_window_seconds
        OR (NEW.execution_basis->'perKey'->>'spent')::numeric <> v_spent THEN
        RAISE EXCEPTION 'a proposal of an action with a cap per key is executed, or would be allowed, only while fewer than the cap were carried out for its key within the window, with a basis that says what was counted'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
END
$$;

CREATE TRIGGER proposals_per_key BEFORE UPDATE ON mandate.proposals
    FOR EACH ROW EXECUTE FUNCTION mandate.proposals_per_key();

CREATE OR REPLACE FUNCTION mandate.schema_level() RETURNS int
LANGUAGE sql IMMUTABLE AS 'SELECT 22';
