package events

import (
	"context"
	"encoding/hex"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate/pkg/actor"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/testkit"
)

// Whoever owns the database rewrites an event, with the triggers set aside,
// and recomputes every hash after it. The chain verifies in the database as
// before; it does not hold a head kept from after the change, and it still
// holds one kept from before it. Cut short, it does not reach a head kept
// from its old end.
func TestAChainRebuiltInTheDatabaseDoesNotHoldAKeptHead(t *testing.T) {
	if testing.Short() {
		t.Skip("starts Postgres")
	}
	ctx := context.Background()
	pg, err := testkit.StartPostgres(ctx)
	require.NoError(t, err)
	t.Cleanup(pg.Close)
	tenantId := uuid.New()
	_, err = pg.Owner.Exec(ctx, `INSERT INTO mandate.tenants (id, name) VALUES ($1, 'Acme')`, tenantId)
	require.NoError(t, err)
	scoped := actor.AsSystem(ctx, tenantId)
	for i := range 5 {
		require.NoError(t, db.InTx(scoped, pg.App, func(tx pgx.Tx) error {
			_, err := Append(scoped, tx, Event{Type: "proposal.created", SubjectId: uuid.New(), Payload: map[string]any{"n": i + 1}})
			return err
		}))
	}
	verifyHolding := func(kept ...Head) (Head, error) {
		var head Head
		err := db.InTx(scoped, pg.App, func(tx pgx.Tx) error {
			var err error
			head, err = VerifyHolding(scoped, tx, kept)
			return err
		})
		return head, err
	}
	headAt := func(seq int64) Head {
		var hash []byte
		require.NoError(t, pg.Owner.QueryRow(ctx, `SELECT hash FROM mandate.events WHERE tenant_id = $1 AND seq = $2`, tenantId, seq).Scan(&hash))
		return Head{Seq: seq, Hash: hex.EncodeToString(hash)}
	}
	end, err := verifyHolding()
	require.NoError(t, err)
	require.Equal(t, headAt(5), end)
	before, after := headAt(1), headAt(3)

	// The rebuild, as the owner.
	tx, err := pg.Owner.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx) //nolint:errcheck
	_, err = tx.Exec(ctx, `SET LOCAL session_replication_role = replica`)
	require.NoError(t, err)
	_, err = tx.Exec(ctx, `UPDATE mandate.events SET payload = '{"n": 20}' WHERE tenant_id = $1 AND seq = 2`, tenantId)
	require.NoError(t, err)
	rows, err := tx.Query(ctx, `SELECT seq, type, actor_kind, actor_id, subject_id, run_id, payload, created_at
		FROM mandate.events WHERE tenant_id = $1 AND seq >= 2 ORDER BY seq`, tenantId)
	require.NoError(t, err)
	stored, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Stored, error) {
		var s Stored
		err := row.Scan(&s.Seq, &s.Type, &s.ActorKind, &s.ActorId, &s.SubjectId, &s.RunId, &s.Payload, &s.CreatedAt)
		return s, err
	})
	require.NoError(t, err)
	prev, err := hex.DecodeString(before.Hash)
	require.NoError(t, err)
	for _, s := range stored {
		s.Payload, err = canonicalJson(s.Payload)
		require.NoError(t, err)
		hash, err := chainHash(tenantId, prev, s)
		require.NoError(t, err)
		_, err = tx.Exec(ctx, `UPDATE mandate.events SET prev_hash = $3, hash = $4 WHERE tenant_id = $1 AND seq = $2`, tenantId, s.Seq, prev, hash)
		require.NoError(t, err)
		prev = hash
	}
	require.NoError(t, tx.Commit(ctx))

	rebuilt, err := verifyHolding()
	require.NoError(t, err, "the rebuilt chain verifies on its own")
	require.NotEqual(t, end, rebuilt)
	_, err = verifyHolding(after)
	require.ErrorIs(t, err, ErrHeadNotHeld)
	require.ErrorContains(t, err, "at seq 3")
	_, err = verifyHolding(end)
	require.ErrorIs(t, err, ErrHeadNotHeld)
	_, err = verifyHolding(before)
	require.NoError(t, err, "a head kept from before the change is still held")

	// Cut short by the owner: the chain no longer reaches a head kept at its end.
	_, err = pg.Owner.Exec(ctx, `BEGIN; SET LOCAL session_replication_role = replica;
		DELETE FROM mandate.events WHERE tenant_id = '`+tenantId.String()+`' AND seq = 5; COMMIT;`)
	require.NoError(t, err)
	_, err = verifyHolding()
	require.NoError(t, err)
	_, err = verifyHolding(rebuilt)
	require.ErrorIs(t, err, ErrHeadNotHeld)
	require.ErrorContains(t, err, "the chain ends at seq 4, before the kept head at seq 5")
}
