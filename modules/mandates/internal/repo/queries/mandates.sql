-- name: InsertMandate :exec
-- A grant holds at once, by the clock of the database, which every check of
-- it reads. Its days are counted in hours, so a daylight saving change in
-- the time zone of the session never makes them an hour longer or shorter.
INSERT INTO mandate.mandates (id, tenant_id, agent_id, actions, max_risk, budget_count, policy_ref, department, valid_from, valid_until, condition, condition_plan, at_most, examples)
VALUES (@id, @tenant_id, sqlc.narg('agent_id'), @actions::text[], @max_risk, @budget_count, @policy_ref, sqlc.narg('department'),
    now(), now() + @lasts::interval, sqlc.narg('condition'), sqlc.narg('condition_plan'), @at_most::jsonb, @examples::jsonb);

-- name: SetExamples :execrows
-- A mandate's examples, changed in place while it is in force: they never
-- widen what it allows, so its budget keeps counting.
UPDATE mandate.mandates SET examples = @examples::jsonb
WHERE id = @id AND revoked_at IS NULL AND valid_until > now();

-- name: LockLiveCovering :many
-- The mandates in force, for any agent, that cover the action: those whose
-- examples a change of the action is judged against. Locked to share, after
-- the action's row the change holds, so a change of their examples under
-- way commits first and is read as it is then, as it locks the actions its
-- examples name before the mandate.
SELECT * FROM mandate.mandates
WHERE mandate.covers(actions, @action::text)
    AND revoked_at IS NULL AND valid_from <= now() AND valid_until > now()
ORDER BY created_at, id
FOR SHARE;

-- name: LockActionsToShare :exec
-- The tenant's definitions of the actions, those it has, locked to share
-- as an execution locks its action: a change of them waits for the
-- transaction, which judges examples against them as they are.
SELECT 1 FROM mandate.actions WHERE key = ANY(@keys::text[]) ORDER BY key FOR SHARE;

-- name: LockMandate :one
-- Takes the mandate's row lock, which an execution under it takes before
-- the tenant's log: a grant that replaces it takes them in that order too.
SELECT id FROM mandate.mandates WHERE id = @id FOR UPDATE;

-- name: GetMandate :one
SELECT * FROM mandate.mandates WHERE id = @id;

-- name: ListMandates :many
SELECT * FROM mandate.mandates
WHERE @include_ended::boolean OR (revoked_at IS NULL AND valid_until > now())
ORDER BY created_at DESC, id;

-- name: RevokeMandate :execrows
UPDATE mandate.mandates SET revoked_at = now() WHERE id = @id AND revoked_at IS NULL;

-- name: ListLiveForAgent :many
-- Mandates that hold now, by the database's clock, for the agent and cover
-- the action, locked so that two executions under the same mandate count the
-- budget one after the other. Only covering mandates are locked, so an
-- execution never waits on one for another action.
SELECT * FROM mandate.mandates
WHERE (agent_id IS NULL OR agent_id = @agent_id::uuid)
    AND mandate.covers(actions, @action::text)
    AND revoked_at IS NULL AND valid_from <= now() AND valid_until > now()
ORDER BY max_risk DESC, created_at, id
FOR UPDATE;

-- name: GrantedSince :one
-- Whether a mandate that covers the action for the agent was granted after
-- this transaction began: not revoked, and in force from a time later than
-- now(), which is the transaction's start, and no later than the clock
-- says it is. Such a mandate is not in force for this transaction, and is
-- for one that begins now. One written past the service to hold from a
-- time still ahead is not: running the execution again would not find it.
SELECT EXISTS (
    SELECT 1 FROM mandate.mandates
    WHERE (agent_id IS NULL OR agent_id = @agent_id::uuid)
        AND mandate.covers(actions, @action::text)
        AND revoked_at IS NULL AND valid_from > now() AND valid_from <= clock_timestamp() AND valid_until > now()
)::boolean;

-- name: SpentCount :one
-- How many executions a mandate has allowed this month, as the database
-- counts it (the same function the execution trigger uses).
SELECT mandate.spent_count(@mandate_id::uuid)::bigint;

-- name: SpentWithin :one
-- How many executions a mandate has allowed within the window that ends
-- now, as the database counts it for an "at most".
SELECT mandate.spent_within(@mandate_id::uuid, @window_seconds::bigint)::bigint;

-- name: SpentWithinFor :many
-- For each "at most" of each mandate, in the mandate's order, how many
-- executions it has allowed within that window now.
SELECT m.id, t.i::int AS position, mandate.spent_within(m.id, (t.l->>'windowSeconds')::bigint)::bigint AS spent
FROM mandate.mandates m, jsonb_array_elements(m.at_most) WITH ORDINALITY AS t(l, i)
WHERE m.id = ANY(@ids::uuid[])
ORDER BY m.id, t.i;

-- name: SpentCountFor :many
SELECT id, mandate.spent_count(id)::bigint AS spent FROM mandate.mandates WHERE id = ANY(@ids::uuid[]);

-- name: AgentState :one
-- Whether the agent exists in the tenant in scope, and is live.
SELECT (revoked_at IS NULL)::boolean AS live FROM mandate.agents WHERE id = @id;

-- name: CoveredActions :many
-- The defined actions that patterns cover, removed ones included (a
-- removed definition hides a builtin action of the same key), for checking
-- a condition at the grant.
SELECT key, schema, (removed_at IS NOT NULL)::boolean AS removed, facts_schema, facts_only, claim_fields FROM mandate.actions
WHERE mandate.covers(@patterns::text[], key);

-- name: ListLiveForAgentToRead :many
-- As ListLiveForAgent, without the lock: for explaining, not deciding.
SELECT * FROM mandate.mandates
WHERE (agent_id IS NULL OR agent_id = @agent_id::uuid)
    AND revoked_at IS NULL AND valid_from <= now() AND valid_until > now()
ORDER BY max_risk DESC, created_at, id;

-- name: ListLiveForAgentsToRead :many
-- ListLiveForAgentToRead for many agents in one read; a mandate for every
-- agent (agent_id NULL) comes once and counts for each.
SELECT * FROM mandate.mandates
WHERE (agent_id IS NULL OR agent_id = ANY(@agent_ids::uuid[]))
    AND revoked_at IS NULL AND valid_from <= now() AND valid_until > now()
ORDER BY max_risk DESC, created_at, id;
