-- name: InsertProposal :one
INSERT INTO mandate.proposals (id, tenant_id, agent_id, action, risk, title, payload, flags, idempotency_key, request_hash,
    rationale, evidence, provenance, kind, no_action_reason, as_of, case_ref)
VALUES (@id, @tenant_id, @agent_id, @action, @risk, @title, @payload, @flags::text[], @idempotency_key, @request_hash,
    @rationale::text, @evidence::jsonb, @provenance::jsonb, @kind::text, sqlc.narg('no_action_reason'), sqlc.narg('as_of'),
    sqlc.narg('case_ref'))
ON CONFLICT (tenant_id, agent_id, idempotency_key) DO NOTHING
RETURNING id;

-- name: GetByIdempotencyKey :one
SELECT * FROM mandate.proposals WHERE agent_id = @agent_id AND idempotency_key = @idempotency_key;

-- name: GetProposal :one
SELECT * FROM mandate.proposals WHERE id = @id;

-- name: GetProposalForUpdate :one
SELECT * FROM mandate.proposals WHERE id = @id FOR UPDATE;

-- name: ListProposals :many
-- Newest first, a page at a time: after_created and after_id are the last
-- row of the page before, so rows that arrive meanwhile do not move the
-- page. proposals_order_idx serves the order.
SELECT * FROM mandate.proposals
WHERE (sqlc.narg('status')::text IS NULL OR status = sqlc.narg('status')::text)
    AND (sqlc.narg('agent_id')::uuid IS NULL OR agent_id = sqlc.narg('agent_id')::uuid)
    AND (sqlc.narg('run_id')::text IS NULL OR run_id = sqlc.narg('run_id')::text)
    -- One case's proposals: proposals_case_idx serves it with an agent.
    AND (sqlc.narg('case_ref')::text IS NULL OR case_ref = sqlc.narg('case_ref')::text)
    AND (sqlc.narg('action')::text IS NULL OR action = sqlc.narg('action')::text)
    AND (sqlc.narg('dry_run')::boolean IS NULL OR dry_run = sqlc.narg('dry_run')::boolean)
    -- What a mandate carried out: proposals_executed_idx, partial on
    -- executed, serves it.
    AND (sqlc.narg('mandate_id')::text IS NULL
        OR (status = 'executed' AND execution_basis->>'mandateId' = sqlc.narg('mandate_id')::text))
    AND (sqlc.narg('since')::timestamptz IS NULL OR created_at >= sqlc.narg('since')::timestamptz)
    -- A search reads every proposal in the window it may match, so the
    -- service holds it to one (Filter.Search).
    AND (sqlc.narg('search')::text IS NULL OR title ILIKE sqlc.narg('search')::text OR payload::text ILIKE sqlc.narg('search')::text)
    -- By what became of the delivery (Filter.Delivery): follow_up, what a
    -- person must act on (mandate.delivery_needs_person); not_sent, never
    -- sent and past sending again; refused; unknown.
    -- Read from the deliveries in trouble (deliveries_trouble_idx), not
    -- proposal by proposal.
    AND (sqlc.narg('delivery')::text IS NULL OR id IN (
        SELECT d.proposal_id FROM mandate.deliveries d
        WHERE d.status IN ('unknown', 'refused', 'not_sent')
            AND ((sqlc.narg('delivery')::text = 'follow_up' AND mandate.delivery_needs_person(d.status, d.not_after))
                OR (sqlc.narg('delivery')::text = 'not_sent' AND d.status = 'not_sent' AND NOT mandate.delivery_needs_person(d.status, d.not_after))
                OR (sqlc.narg('delivery')::text IN ('refused', 'unknown') AND d.status = sqlc.narg('delivery')::text))))
    -- What one person decided.
    AND (sqlc.narg('decided_by')::uuid IS NULL OR decided_by = sqlc.narg('decided_by')::uuid)
    -- By how the newest check of its facts ended (Filter.Check): refused, or
    -- failed in another way, on a live proposal already decided, as the
    -- overview counts them.
    AND (sqlc.narg('check_outcome')::text IS NULL OR NOT dry_run AND status <> 'pending' AND EXISTS (
        SELECT 1 FROM (
            SELECT a.outcome FROM mandate.attestations a
            WHERE a.tenant_id = mandate.proposals.tenant_id AND a.proposal_id = mandate.proposals.id
            ORDER BY a.seq DESC LIMIT 1
        ) c
        WHERE CASE sqlc.narg('check_outcome')::text
            WHEN 'refused' THEN c.outcome = 'refused'
            ELSE c.outcome NOT IN ('attested', 'refused') END))
    -- Proposals, unless records of no action are asked for.
    AND kind = coalesce(sqlc.narg('kind')::text, 'action')
    AND (sqlc.narg('after_created')::timestamptz IS NULL
        OR (created_at, id) < (sqlc.narg('after_created')::timestamptz, sqlc.narg('after_id')::uuid))
ORDER BY created_at DESC, id DESC
LIMIT @max_rows;

-- name: ListProposalsOldestFirst :many
-- Oldest first, as a queue is worked, a page at a time as ListProposals.
SELECT * FROM mandate.proposals
WHERE (sqlc.narg('status')::text IS NULL OR status = sqlc.narg('status')::text)
    AND (sqlc.narg('agent_id')::uuid IS NULL OR agent_id = sqlc.narg('agent_id')::uuid)
    AND (sqlc.narg('run_id')::text IS NULL OR run_id = sqlc.narg('run_id')::text)
    -- One case's proposals: proposals_case_idx serves it with an agent.
    AND (sqlc.narg('case_ref')::text IS NULL OR case_ref = sqlc.narg('case_ref')::text)
    AND (sqlc.narg('action')::text IS NULL OR action = sqlc.narg('action')::text)
    AND (sqlc.narg('dry_run')::boolean IS NULL OR dry_run = sqlc.narg('dry_run')::boolean)
    -- What a mandate carried out: proposals_executed_idx, partial on
    -- executed, serves it.
    AND (sqlc.narg('mandate_id')::text IS NULL
        OR (status = 'executed' AND execution_basis->>'mandateId' = sqlc.narg('mandate_id')::text))
    AND (sqlc.narg('since')::timestamptz IS NULL OR created_at >= sqlc.narg('since')::timestamptz)
    -- A search reads every proposal in the window it may match, so the
    -- service holds it to one (Filter.Search).
    AND (sqlc.narg('search')::text IS NULL OR title ILIKE sqlc.narg('search')::text OR payload::text ILIKE sqlc.narg('search')::text)
    -- By what became of the delivery (Filter.Delivery): follow_up, what a
    -- person must act on (mandate.delivery_needs_person); not_sent, never
    -- sent and past sending again; refused; unknown.
    -- Read from the deliveries in trouble (deliveries_trouble_idx), not
    -- proposal by proposal.
    AND (sqlc.narg('delivery')::text IS NULL OR id IN (
        SELECT d.proposal_id FROM mandate.deliveries d
        WHERE d.status IN ('unknown', 'refused', 'not_sent')
            AND ((sqlc.narg('delivery')::text = 'follow_up' AND mandate.delivery_needs_person(d.status, d.not_after))
                OR (sqlc.narg('delivery')::text = 'not_sent' AND d.status = 'not_sent' AND NOT mandate.delivery_needs_person(d.status, d.not_after))
                OR (sqlc.narg('delivery')::text IN ('refused', 'unknown') AND d.status = sqlc.narg('delivery')::text))))
    -- What one person decided.
    AND (sqlc.narg('decided_by')::uuid IS NULL OR decided_by = sqlc.narg('decided_by')::uuid)
    -- By how the newest check of its facts ended (Filter.Check): refused, or
    -- failed in another way, on a live proposal already decided, as the
    -- overview counts them.
    AND (sqlc.narg('check_outcome')::text IS NULL OR NOT dry_run AND status <> 'pending' AND EXISTS (
        SELECT 1 FROM (
            SELECT a.outcome FROM mandate.attestations a
            WHERE a.tenant_id = mandate.proposals.tenant_id AND a.proposal_id = mandate.proposals.id
            ORDER BY a.seq DESC LIMIT 1
        ) c
        WHERE CASE sqlc.narg('check_outcome')::text
            WHEN 'refused' THEN c.outcome = 'refused'
            ELSE c.outcome NOT IN ('attested', 'refused') END))
    -- Proposals, unless records of no action are asked for.
    AND kind = coalesce(sqlc.narg('kind')::text, 'action')
    AND (sqlc.narg('after_created')::timestamptz IS NULL
        OR (created_at, id) > (sqlc.narg('after_created')::timestamptz, sqlc.narg('after_id')::uuid))
ORDER BY created_at, id
LIMIT @max_rows;

-- name: CountProposals :one
SELECT count(*) FROM mandate.proposals
WHERE (sqlc.narg('status')::text IS NULL OR status = sqlc.narg('status')::text)
    AND (sqlc.narg('agent_id')::uuid IS NULL OR agent_id = sqlc.narg('agent_id')::uuid)
    AND (sqlc.narg('run_id')::text IS NULL OR run_id = sqlc.narg('run_id')::text)
    -- One case's proposals: proposals_case_idx serves it with an agent.
    AND (sqlc.narg('case_ref')::text IS NULL OR case_ref = sqlc.narg('case_ref')::text)
    AND (sqlc.narg('action')::text IS NULL OR action = sqlc.narg('action')::text)
    AND (sqlc.narg('dry_run')::boolean IS NULL OR dry_run = sqlc.narg('dry_run')::boolean)
    -- What a mandate carried out: proposals_executed_idx, partial on
    -- executed, serves it.
    AND (sqlc.narg('mandate_id')::text IS NULL
        OR (status = 'executed' AND execution_basis->>'mandateId' = sqlc.narg('mandate_id')::text))
    AND (sqlc.narg('since')::timestamptz IS NULL OR created_at >= sqlc.narg('since')::timestamptz)
    -- A search reads every proposal in the window it may match, so the
    -- service holds it to one (Filter.Search).
    AND (sqlc.narg('search')::text IS NULL OR title ILIKE sqlc.narg('search')::text OR payload::text ILIKE sqlc.narg('search')::text)
    -- By what became of the delivery (Filter.Delivery): follow_up, what a
    -- person must act on (mandate.delivery_needs_person); not_sent, never
    -- sent and past sending again; refused; unknown.
    -- Read from the deliveries in trouble (deliveries_trouble_idx), not
    -- proposal by proposal.
    AND (sqlc.narg('delivery')::text IS NULL OR id IN (
        SELECT d.proposal_id FROM mandate.deliveries d
        WHERE d.status IN ('unknown', 'refused', 'not_sent')
            AND ((sqlc.narg('delivery')::text = 'follow_up' AND mandate.delivery_needs_person(d.status, d.not_after))
                OR (sqlc.narg('delivery')::text = 'not_sent' AND d.status = 'not_sent' AND NOT mandate.delivery_needs_person(d.status, d.not_after))
                OR (sqlc.narg('delivery')::text IN ('refused', 'unknown') AND d.status = sqlc.narg('delivery')::text))))
    -- What one person decided.
    AND (sqlc.narg('decided_by')::uuid IS NULL OR decided_by = sqlc.narg('decided_by')::uuid)
    -- By how the newest check of its facts ended (Filter.Check): refused, or
    -- failed in another way, on a live proposal already decided, as the
    -- overview counts them.
    AND (sqlc.narg('check_outcome')::text IS NULL OR NOT dry_run AND status <> 'pending' AND EXISTS (
        SELECT 1 FROM (
            SELECT a.outcome FROM mandate.attestations a
            WHERE a.tenant_id = mandate.proposals.tenant_id AND a.proposal_id = mandate.proposals.id
            ORDER BY a.seq DESC LIMIT 1
        ) c
        WHERE CASE sqlc.narg('check_outcome')::text
            WHEN 'refused' THEN c.outcome = 'refused'
            ELSE c.outcome NOT IN ('attested', 'refused') END))
    -- Proposals, unless records of no action are asked for.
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

-- name: TryPage :many
-- One page of the record a draft mandate is tried against, in the order
-- proposed: proposals of the kind action, by the agent the draft names (or
-- any), of an action it covers, in the window. The database answers the
-- draft's risk limit and condition with the functions an execution uses.
-- The payload a person approved with an edit (decided on a live proposal,
-- kept on a dry run's verdict) comes with whether the condition holds for
-- it, both NULL when there is none. The facts are those of the check its
-- basis cited, for one a mandate allowed, and otherwise of its first
-- completed check, the one a queued execution follows: one that could not
-- reach the checker completed nothing. A proposal the agent made a later
-- attempt at the case after, within the window, is an earlier attempt,
-- which the try sets aside unless every attempt is asked for
-- (docs/design-try-second-round.md, 2).
SELECT p.id, p.agent_id, p.action, p.risk, p.title, p.flags, p.proposed_payload, p.dry_run, p.status, p.kind, p.created_at, p.as_of,
    coalesce(p.case_ref, '')::text AS case_ref,
    (NOT @every_attempt::boolean AND mandate.has_later_attempt(p.tenant_id, p.agent_id, p.case_ref, p.run_id, p.created_at, p.id,
        sqlc.narg('until')::timestamptz))::boolean AS earlier_attempt,
    -- The key, for an action's cap: the field fixed on the proposal, the
    -- key of the payload as proposed, which the draft judges, and the key
    -- of the payload decided, which a person's approval counts under.
    coalesce(p.key_field, '')::text AS key_field,
    coalesce(mandate.key_of(p.key_field, p.proposed_payload)::text, '')::text AS proposed_key,
    coalesce(p.key_value::text, '')::text AS decided_key, p.decided_at,
    v.verdict, v.reason AS verdict_reason,
    coalesce(f.outcome, '')::text AS first_check_outcome, f.facts AS first_check_facts, f.key_id AS first_check_key_id,
    coalesce(f.payload_sha256, '')::text AS first_check_payload_sha256, f.as_of AS first_check_as_of,
    coalesce(f.source, '')::text AS first_check_source,
    (mandate.risk_rank(p.risk) <= mandate.risk_rank(@max_risk::text))::boolean AS risk_allowed,
    (sqlc.narg('plan')::jsonb IS NULL
        OR mandate.condition_holds(sqlc.narg('plan')::jsonb, p.action, p.proposed_payload,
            -- Facts only for an action that declares them now, as an
            -- execution would read them.
            CASE WHEN f.outcome = 'attested' AND EXISTS (SELECT 1 FROM mandate.actions x
                WHERE x.tenant_id = p.tenant_id AND x.key = p.action AND x.facts_schema IS NOT NULL AND x.removed_at IS NULL)
            THEN f.facts END) IS TRUE)::boolean AS condition_holds,
    (CASE WHEN v.verdict = 'edit' THEN CASE WHEN p.dry_run THEN v.payload ELSE p.payload END END)::jsonb AS approved_payload,
    CASE WHEN v.verdict = 'edit' AND (NOT p.dry_run OR v.payload IS NOT NULL) THEN
        (sqlc.narg('plan')::jsonb IS NULL OR mandate.condition_holds(sqlc.narg('plan')::jsonb, p.action,
            CASE WHEN p.dry_run THEN v.payload ELSE p.payload END) IS TRUE)
    END AS edit_condition_holds
FROM mandate.proposals p
LEFT JOIN mandate.verdicts v ON v.tenant_id = p.tenant_id AND v.proposal_id = p.id
LEFT JOIN LATERAL (
    SELECT a.outcome, a.facts, a.key_id, a.payload_sha256, a.as_of, a.source FROM mandate.attestations a
    WHERE a.tenant_id = p.tenant_id AND a.proposal_id = p.id AND mandate.check_completed(a.outcome, a.failure)
    ORDER BY a.id::text IS DISTINCT FROM p.execution_basis->'facts'->>'attestationId', a.seq
    LIMIT 1) f ON true
WHERE p.kind = 'action'
    AND (sqlc.narg('agent_id')::uuid IS NULL OR p.agent_id = sqlc.narg('agent_id')::uuid)
    AND mandate.covers(@actions::text[], p.action)
    AND (sqlc.narg('since')::timestamptz IS NULL OR p.created_at >= sqlc.narg('since')::timestamptz)
    AND (sqlc.narg('until')::timestamptz IS NULL OR p.created_at < sqlc.narg('until')::timestamptz)
    AND (p.created_at, p.id) > (@after_at::timestamptz, @after_id::uuid)
ORDER BY p.created_at, p.id
LIMIT @page_size;

-- name: TryNoActions :one
-- The records of no action by the agent the draft names (or any), in the
-- window, the latest attempts at their cases only unless every attempt is
-- asked for: how many there were; how many considered an action the draft
-- covers, and of them how many a person agreed with and how many a person
-- rejected; and how many a person rejected naming an expected action the
-- draft covers, whatever the agent considered. earlier_missed counts those
-- last among the records set aside as earlier attempts: a later attempt
-- may or may not have corrected them, and an agent could reuse a case to
-- take a miss out of the figures.
SELECT count(*) FILTER (WHERE NOT r.earlier)::bigint AS records,
    count(*) FILTER (WHERE NOT r.earlier AND r.considered)::bigint AS considered,
    count(*) FILTER (WHERE NOT r.earlier AND r.considered AND r.verdict = 'approve')::bigint AS agreed,
    count(*) FILTER (WHERE NOT r.earlier AND r.considered AND r.verdict = 'reject')::bigint AS rejected,
    count(*) FILTER (WHERE NOT r.earlier AND r.missed)::bigint AS missed,
    count(*) FILTER (WHERE r.earlier AND r.missed)::bigint AS earlier_missed
FROM (
    SELECT v.verdict,
        (p.action <> 'none' AND mandate.covers(@actions::text[], p.action)) AS considered,
        (v.verdict = 'reject' AND v.expected_action IS NOT NULL AND mandate.covers(@actions::text[], v.expected_action)) IS TRUE AS missed,
        (NOT @every_attempt::boolean AND mandate.has_later_attempt(p.tenant_id, p.agent_id, p.case_ref, p.run_id, p.created_at, p.id,
            sqlc.narg('until')::timestamptz)) AS earlier
    FROM mandate.proposals p
    LEFT JOIN mandate.verdicts v ON v.tenant_id = p.tenant_id AND v.proposal_id = p.id
    WHERE p.kind = 'no_action'
        AND (sqlc.narg('agent_id')::uuid IS NULL OR p.agent_id = sqlc.narg('agent_id')::uuid)
        AND (sqlc.narg('since')::timestamptz IS NULL OR p.created_at >= sqlc.narg('since')::timestamptz)
        AND (sqlc.narg('until')::timestamptz IS NULL OR p.created_at < sqlc.narg('until')::timestamptz)
) r;

-- name: KeyCount :one
-- How many of an action were carried out for a key within the window that
-- ends now, as the database counts it for the action's cap: executions
-- under any mandate and approvals by a person. Read after the tenant's log
-- lock, so it counts every decision made before this one.
SELECT mandate.key_count(mandate.current_tenant(), @action::text, @key_field::text, @key_value::jsonb, @window_seconds::bigint)::bigint;

-- name: KeyRoomAt :one
-- When an action's cap per key next has room for a key: the time the
-- oldest of the newest @count carried out within the window leaves it.
-- No row when fewer than @count are within the window.
SELECT (p.decided_at + make_interval(secs => @window_seconds::bigint))::timestamptz AS room_at
FROM mandate.proposals p
WHERE p.tenant_id = mandate.current_tenant() AND p.action = @action::text
    AND p.key_field = @key_field::text AND p.key_value = @key_value::jsonb
    AND p.status IN ('executed', 'approved')
    AND p.decided_at > now() - make_interval(secs => @window_seconds::bigint)
ORDER BY p.decided_at DESC
OFFSET @nth::bigint LIMIT 1;

-- name: CaseAttempts :many
-- What one agent proposed, or recorded it would not, for one case: newest
-- first, both kinds, each with whether a later attempt at the case exists.
-- proposals_case_idx serves it. A summary of each, what tells them apart
-- and what became of them: a proposal's page reads it every few seconds
-- while open, and each attempt's payload and rationale are on its own page.
SELECT p.id, p.agent_id, p.run_id, p.action, p.kind, p.risk, p.flags, p.title, p.status, p.dry_run, p.edited,
    p.decided_at, p.created_at, p.expires_at, p.case_ref,
    mandate.has_later_attempt(p.tenant_id, p.agent_id, p.case_ref, p.run_id, p.created_at, p.id, NULL)::boolean AS earlier_attempt
FROM mandate.proposals p
WHERE p.agent_id = @agent_id AND p.case_ref = @case_ref::text
ORDER BY p.created_at DESC, p.id DESC
LIMIT @max_rows;

-- name: EarlierAttempts :many
-- Of the proposals given, those with a later attempt at their case
-- (mandate.has_later_attempt), over the whole record, each with the newest
-- of the agent's proposals at the case, which is part of the latest
-- attempt. proposals_case_idx serves both.
SELECT p.id, (
        SELECT q.id FROM mandate.proposals q
        WHERE q.tenant_id = p.tenant_id AND q.agent_id = p.agent_id AND q.case_ref = p.case_ref
        ORDER BY q.created_at DESC, q.id DESC
        LIMIT 1
    )::uuid AS latest_id
FROM mandate.proposals p
WHERE p.id = ANY(@ids::uuid[]) AND p.case_ref IS NOT NULL
    AND mandate.has_later_attempt(p.tenant_id, p.agent_id, p.case_ref, p.run_id, p.created_at, p.id, NULL);
