-- The audiences are the database's to draw (see actions_guard): they are
-- never written here.

-- name: InsertAction :exec
INSERT INTO mandate.actions (id, tenant_id, key, description, risk, wait_limit, deliver_within, may_execute, schema, connector_kind, connector_url, department, fields,
    facts_schema, check_url, fact_keys, fact_pairs, facts_valid_for, check_within, facts_only, claim_fields, facts_from_record,
    key_field, per_key_count, per_key_window_seconds)
VALUES (@id, @tenant_id, @key, @description, @risk, make_interval(secs => @wait_seconds::bigint), make_interval(secs => @deliver_seconds::bigint), @may_execute, sqlc.narg('schema'), @connector_kind,
        sqlc.narg('connector_url'), sqlc.narg('department'), @fields::jsonb,
        sqlc.narg('facts_schema'), sqlc.narg('check_url'), @fact_keys::jsonb, @fact_pairs::jsonb,
        make_interval(secs => @facts_valid_seconds::bigint), make_interval(secs => @check_within_seconds::bigint),
        @facts_only, @claim_fields::jsonb, @facts_from_record,
        sqlc.narg('key_field'), sqlc.narg('per_key_count'), sqlc.narg('per_key_window_seconds'));

-- name: UpdateAction :exec
UPDATE mandate.actions
SET description = @description, risk = @risk, wait_limit = make_interval(secs => @wait_seconds::bigint), deliver_within = make_interval(secs => @deliver_seconds::bigint), may_execute = @may_execute, schema = sqlc.narg('schema'),
    connector_kind = @connector_kind, connector_url = sqlc.narg('connector_url'), department = sqlc.narg('department'),
    fields = @fields::jsonb, facts_schema = sqlc.narg('facts_schema'), check_url = sqlc.narg('check_url'),
    fact_keys = @fact_keys::jsonb, fact_pairs = @fact_pairs::jsonb,
    facts_valid_for = make_interval(secs => @facts_valid_seconds::bigint), check_within = make_interval(secs => @check_within_seconds::bigint),
    facts_only = @facts_only, claim_fields = @claim_fields::jsonb, facts_from_record = @facts_from_record,
    key_field = sqlc.narg('key_field'), per_key_count = sqlc.narg('per_key_count'), per_key_window_seconds = sqlc.narg('per_key_window_seconds'),
    removed_at = NULL
WHERE id = @id;

-- name: RemoveAction :execrows
UPDATE mandate.actions SET removed_at = now() WHERE key = @key AND removed_at IS NULL;

-- name: GetActionByKey :one
SELECT id, tenant_id, key, description, risk,
    extract(epoch FROM wait_limit)::bigint AS wait_seconds, extract(epoch FROM deliver_within)::bigint AS deliver_seconds, may_execute, schema, connector_kind, connector_url, connector_audience,
    department, fields, created_by, created_at, updated_by, updated_at, removed_at,
    facts_schema, check_url, check_audience, fact_keys, fact_pairs,
    extract(epoch FROM facts_valid_for)::bigint AS facts_valid_seconds, extract(epoch FROM check_within)::bigint AS check_within_seconds,
    facts_only, claim_fields, facts_from_record, key_field, per_key_count, per_key_window_seconds
FROM mandate.actions WHERE key = @key;

-- name: ListActions :many
SELECT id, tenant_id, key, description, risk,
    extract(epoch FROM wait_limit)::bigint AS wait_seconds, extract(epoch FROM deliver_within)::bigint AS deliver_seconds, may_execute, schema, connector_kind, connector_url, connector_audience,
    department, fields, created_by, created_at, updated_by, updated_at, removed_at,
    facts_schema, check_url, check_audience, fact_keys, fact_pairs,
    extract(epoch FROM facts_valid_for)::bigint AS facts_valid_seconds, extract(epoch FROM check_within)::bigint AS check_within_seconds,
    facts_only, claim_fields, facts_from_record, key_field, per_key_count, per_key_window_seconds
FROM mandate.actions
WHERE @include_removed::boolean OR removed_at IS NULL
ORDER BY key;
