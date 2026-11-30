-- name: InsertProposal :one
INSERT INTO mandate.proposals (id, tenant_id, agent_id, action, risk, title, payload, flags, idempotency_key, request_hash,
    rationale, evidence, provenance, kind, no_action_reason)
VALUES (@id, @tenant_id, @agent_id, @action, @risk, @title, @payload, @flags::text[], @idempotency_key, @request_hash,
    @rationale::text, @evidence::jsonb, @provenance::jsonb, @kind::text, sqlc.narg('no_action_reason'))
ON CONFLICT (tenant_id, agent_id, idempotency_key) DO NOTHING
RETURNING id;

-- name: GetByIdempotencyKey :one
SELECT * FROM mandate.proposals WHERE agent_id = @agent_id AND idempotency_key = @idempotency_key;

-- name: GetProposal :one
SELECT * FROM mandate.proposals WHERE id = @id;

-- name: GetProposalForUpdate :one
SELECT * FROM mandate.proposals WHERE id = @id FOR UPDATE;

-- name: ListProposals :many
SELECT * FROM mandate.proposals
WHERE (sqlc.narg('status')::text IS NULL OR status = sqlc.narg('status')::text)
    AND (sqlc.narg('agent_id')::uuid IS NULL OR agent_id = sqlc.narg('agent_id')::uuid)
    AND (sqlc.narg('run_id')::text IS NULL OR run_id = sqlc.narg('run_id')::text)
    AND (sqlc.narg('dry_run')::boolean IS NULL OR dry_run = sqlc.narg('dry_run')::boolean)
    -- Proposals, unless records of no action are asked for.
    AND kind = coalesce(sqlc.narg('kind')::text, 'action')
ORDER BY (CASE WHEN @oldest_first::boolean THEN created_at END) ASC, created_at DESC, id
LIMIT @max_rows;

-- name: CountProposals :one
SELECT count(*) FROM mandate.proposals
WHERE (sqlc.narg('status')::text IS NULL OR status = sqlc.narg('status')::text)
    AND (sqlc.narg('dry_run')::boolean IS NULL OR dry_run = sqlc.narg('dry_run')::boolean)
    AND kind = coalesce(sqlc.narg('kind')::text, 'action');

-- name: ListDecided :many
-- What people and mandates decided: not what was withdrawn or expired.
-- dry_runs 'decided' adds what a mandate would have allowed or a person
-- gave a verdict on; 'all' adds every dry run, whatever became of it.
SELECT * FROM mandate.proposals p
WHERE (p.kind = 'action' OR @no_actions::boolean)
    AND ((NOT p.dry_run AND p.status IN ('approved', 'rejected', 'executed'))
        OR (p.dry_run AND @dry_runs::text = 'all')
        OR (p.dry_run AND @dry_runs::text = 'decided' AND (p.status = 'would_allow'
            OR (p.status = 'dismissed' AND EXISTS (SELECT 1 FROM mandate.verdicts v WHERE v.proposal_id = p.id)))))
ORDER BY coalesce(p.decided_at, p.created_at), p.id;

-- name: DecideProposal :exec
UPDATE mandate.proposals
SET status = @status, title = @title, payload = @payload, risk = @risk, decision_note = sqlc.narg('decision_note')
WHERE id = @id;

-- name: ExecuteProposal :exec
-- executed for a live proposal, would_allow for a dry run: the same basis,
-- held to the same rules, and only executed counts against the budget.
UPDATE mandate.proposals SET status = CASE WHEN dry_run THEN 'would_allow' ELSE 'executed' END, execution_basis = @basis WHERE id = @id;

-- name: DismissProposal :execrows
UPDATE mandate.proposals SET status = 'dismissed', decision_note = sqlc.narg('note') WHERE id = @id AND status = 'pending' AND dry_run;

-- name: LastSkips :many
-- The reason of the newest execution_skipped event per proposal.
SELECT DISTINCT ON (subject_id) subject_id::uuid AS subject_id, coalesce(payload->>'reason', '')::text AS reason
FROM mandate.events
WHERE type = 'proposal.execution_skipped' AND subject_id = ANY(@subject_ids::uuid[])
ORDER BY subject_id, seq DESC;

-- name: CountRecentApprovals :one
SELECT count(*) FROM mandate.events
WHERE type = 'proposal.approved' AND actor_id = @actor_id AND created_at > now() - interval '1 minute';

-- name: WithdrawProposal :execrows
UPDATE mandate.proposals SET status = 'withdrawn', decision_note = sqlc.narg('note') WHERE id = @id AND status = 'pending';

-- name: ListDueForExpiry :many
-- Waiting proposals past their deadline, locked for the sweep; a row another
-- transaction holds is left for the next sweep.
SELECT id FROM mandate.proposals WHERE status = 'pending' AND expires_at <= now()
ORDER BY expires_at, id
LIMIT @max_rows
FOR UPDATE SKIP LOCKED;

-- name: ExpireProposal :execrows
UPDATE mandate.proposals SET status = 'expired' WHERE id = @id AND status = 'pending';

-- name: PastDeadline :one
-- Whether a proposal's deadline has passed by the database's clock, the
-- same now() the update trigger compares with.
SELECT (now() >= expires_at)::boolean FROM mandate.proposals WHERE id = @id;

-- name: LockAgent :one
-- Whether the agent is live, its row locked until the transaction ends: a
-- revocation, or a change of mode, waits for what runs on the agent's word
-- now, and what starts after one waits for it and reads it.
SELECT (revoked_at IS NULL)::boolean AS live FROM mandate.agents WHERE id = @id FOR SHARE;

-- name: LockAction :exec
-- The tenant's definition of the action, if it has one, locked until the
-- transaction ends, so that a change to it or its removal waits for an
-- execution already running. Read it after this: under read committed a
-- statement sees what committed before it began.
SELECT 1 FROM mandate.actions WHERE key = @key FOR SHARE;

-- name: InsertVerdict :exec
-- Who and when are the database's to set (verdicts_guard).
INSERT INTO mandate.verdicts (tenant_id, proposal_id, verdict, reason, note, payload, expected_action, decided_by)
VALUES (mandate.current_tenant(), @proposal_id, @verdict, sqlc.narg('reason'), sqlc.narg('note'), sqlc.narg('payload')::jsonb,
    sqlc.narg('expected_action'), mandate.current_actor());

-- name: VerdictsByProposals :many
SELECT proposal_id, verdict, reason, note, payload, expected_action, decided_by, decided_at
FROM mandate.verdicts
WHERE proposal_id = ANY(@proposal_ids::uuid[]);

-- name: HasVerdict :one
SELECT EXISTS (SELECT 1 FROM mandate.verdicts WHERE proposal_id = @proposal_id)::boolean;

-- name: AgentSettings :one
-- Read after LockAgent, so a change of mode is wholly before this proposal
-- or wholly after it.
SELECT mode = 'dry_run' AS dry_run, only_proposes FROM mandate.agents WHERE id = @id;

-- name: PayloadAsProposed :one
-- Whether a payload says what the proposal's does, compared as jsonb, as
-- verdicts_guard compares it: numbers by value.
SELECT p.payload = @edited::jsonb FROM mandate.proposals p WHERE p.id = @id;
