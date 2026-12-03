CREATE OR REPLACE FUNCTION mandate.schema_level() RETURNS int
LANGUAGE sql IMMUTABLE AS 'SELECT 20';

DROP TRIGGER proposals_per_key ON mandate.proposals;
DROP FUNCTION mandate.proposals_per_key();

-- As in 0015.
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

DROP FUNCTION mandate.spent_within(uuid, bigint);
DROP FUNCTION mandate.key_count(uuid, text, text, jsonb, bigint);
