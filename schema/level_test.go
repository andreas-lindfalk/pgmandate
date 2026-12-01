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
	require.Equal(t, 13, schema.Level(), "the newest migration this binary carries; bump mandate.schema_level() with every migration")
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
	require.ErrorContains(t, err, "run pgmandate migrate before this version serves")

	// One a migration behind.
	_, err = pg.Owner.Exec(ctx, `CREATE FUNCTION mandate.schema_level() RETURNS int LANGUAGE sql IMMUTABLE AS 'SELECT 12';
		GRANT EXECUTE ON FUNCTION mandate.schema_level() TO mandate_app`)
	require.NoError(t, err)
	_, err = schema.CheckLevel(ctx, pg.App)
	require.ErrorContains(t, err, "it is at 12 and this server needs 13")

	// A newer one is accepted: a server one version older keeps working.
	_, err = pg.Owner.Exec(ctx, `CREATE OR REPLACE FUNCTION mandate.schema_level() RETURNS int LANGUAGE sql IMMUTABLE AS 'SELECT 14'`)
	require.NoError(t, err)
	level, err = schema.CheckLevel(ctx, pg.App)
	require.NoError(t, err)
	require.Equal(t, 14, level)
}
