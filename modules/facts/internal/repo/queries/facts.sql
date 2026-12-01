-- name: CheckTarget :one
-- What a check needs, as the system scoped to the tenant: the proposal and
-- its action's checker as they are now.
SELECT p.id, p.status, p.kind, p.action, p.proposed_payload, p.as_of, p.created_at, p.dry_run,
    x.facts_schema, x.check_url, x.check_audience, x.fact_keys,
    coalesce(extract(epoch FROM x.facts_valid_for), 0)::bigint AS facts_valid_seconds,
    coalesce(extract(epoch FROM x.check_within), 0)::bigint AS check_within_seconds,
    now()::timestamptz AS now
FROM mandate.proposals p
LEFT JOIN mandate.actions x ON x.tenant_id = p.tenant_id AND x.key = p.action AND x.removed_at IS NULL
WHERE p.id = @id;

-- name: CheckDeadline :one
-- When a check of a proposal of the action, started now, must be done.
SELECT (now() + x.check_within)::timestamptz FROM mandate.actions x WHERE x.key = @key AND x.removed_at IS NULL;

-- name: InsertAttestation :one
INSERT INTO mandate.attestations (id, tenant_id, proposal_id, check_id, payload_sha256, as_of, source, requested_at, checked_at,
    outcome, failure, refusal, facts, facts_sha256, key_id, signed_body, signature)
VALUES (@id, @tenant_id, @proposal_id, @check_id, @payload_sha256, sqlc.narg('as_of'), sqlc.narg('source'), @requested_at, sqlc.narg('checked_at'),
    @outcome, sqlc.narg('failure'), sqlc.narg('refusal'), sqlc.narg('facts'), sqlc.narg('facts_sha256'), sqlc.narg('key_id'),
    sqlc.narg('signed_body'), sqlc.narg('signature'))
RETURNING answered_at;

-- name: NewestCompleted :many
-- Each proposal's newest completed check: any but a failure a retry may
-- pass, which completed nothing (mandate.check_completed).
SELECT DISTINCT ON (a.proposal_id) a.*
FROM mandate.attestations a
WHERE a.proposal_id = ANY(@proposal_ids::uuid[]) AND mandate.check_completed(a.outcome, a.failure)
ORDER BY a.proposal_id, a.seq DESC;

-- name: ChecksOf :many
-- Every check of a proposal, newest first.
SELECT * FROM mandate.attestations WHERE proposal_id = @proposal_id ORDER BY seq DESC;

-- name: CheckedProposals :many
-- Which of the proposals have had a check, of any outcome.
SELECT DISTINCT a.proposal_id FROM mandate.attestations a WHERE a.proposal_id = ANY(@proposal_ids::uuid[]);
