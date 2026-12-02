package schema_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate/pkg/testkit"
	"github.com/andreas-lindfalk/pgmandate/schema"
)

// The schema's level is the newest migration's number, every migration
// keeps it so, and a server refuses a database older than itself.
func TestTheSchemasLevel(t *testing.T) {
	require.Equal(t, 17, schema.Level(), "the newest migration this binary carries; bump mandate.schema_level() with every migration")
	ctx := context.Background()
	pg, err := testkit.StartPostgres(ctx)
	require.NoError(t, err)
	defer pg.Close()

	level, err := schema.CheckLevel(ctx, pg.App)
	require.NoError(t, err, "a migrated database is at this binary's level, as the app role reads it")
	require.Equal(t, schema.Level(), level, "the newest migration sets mandate.schema_level() to its own number")

	// A database from before the level was kept.
	_, err = pg.Owner.Exec(ctx, `DROP FUNCTION mandate.schema_level()`)
	require.NoError(t, err)
	_, err = schema.CheckLevel(ctx, pg.App)
	require.ErrorIs(t, err, schema.ErrSchemaOlder)
	require.ErrorContains(t, err, "it is older than 13 (no schema level recorded) and this server needs 17; run pgmandate migrate before this version serves")
	read, err := schema.ReadLevel(ctx, pg.App)
	require.NoError(t, err)
	require.Equal(t, schema.LevelUnrecorded, read)

	// One a migration behind.
	_, err = pg.Owner.Exec(ctx, `CREATE FUNCTION mandate.schema_level() RETURNS int LANGUAGE sql IMMUTABLE AS 'SELECT 16';
		GRANT EXECUTE ON FUNCTION mandate.schema_level() TO mandate_app`)
	require.NoError(t, err)
	_, err = schema.CheckLevel(ctx, pg.App)
	require.ErrorContains(t, err, "it is at 16 and this server needs 17")

	// A newer one is accepted: a server one version older keeps working.
	_, err = pg.Owner.Exec(ctx, `CREATE OR REPLACE FUNCTION mandate.schema_level() RETURNS int LANGUAGE sql IMMUTABLE AS 'SELECT 18'`)
	require.NoError(t, err)
	level, err = schema.CheckLevel(ctx, pg.App)
	require.NoError(t, err)
	require.Equal(t, 18, level)
	read, err = schema.ReadLevel(ctx, pg.App)
	require.NoError(t, err)
	require.Equal(t, 18, read)
}

// What migrate says it did, in one line.
func TestDescribeChange(t *testing.T) {
	require.Equal(t, "schema created at level 14", schema.DescribeChange(schema.LevelNone, 14))
	require.Equal(t, "schema already at level 14", schema.DescribeChange(14, 14))
	require.Equal(t, "schema level older than 13 (none recorded) → 14", schema.DescribeChange(schema.LevelUnrecorded, 14))
	require.Equal(t, "schema level 13 → 14", schema.DescribeChange(13, 14))
}
