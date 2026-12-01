package schema

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Level is the number of the newest migration this binary carries.
func Level() int {
	level := 0
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		return 0
	}
	for _, entry := range entries {
		number, _, found := strings.Cut(entry.Name(), "_")
		if !found || !strings.HasSuffix(entry.Name(), ".up.sql") {
			continue
		}
		if n, err := strconv.Atoi(number); err == nil && n > level {
			level = n
		}
	}
	return level
}

// ErrSchemaOlder is returned when the database's schema is older than this
// binary: it must be migrated before this version serves.
var ErrSchemaOlder = errors.New("the database's schema is older than this server")

// Querier is what CheckLevel reads with: a pool, a connection or a
// transaction.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// CheckLevel refuses a database whose schema is older than this binary,
// which would answer health checks and fail every write. A newer schema is
// accepted: a server one version older keeps working on it. It returns the
// database's level.
func CheckLevel(ctx context.Context, q Querier) (int, error) {
	var level int
	err := q.QueryRow(ctx, `SELECT mandate.schema_level()`).Scan(&level)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "42883" {
		// Older than the level was kept: 0012 or before.
		level, err = 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read the schema's level: %w", err)
	}
	if level < Level() {
		known := "before 13"
		if level > 0 {
			known = strconv.Itoa(level)
		}
		return level, fmt.Errorf("%w: it is at %s and this server needs %d; run pgmandate migrate before this version serves", ErrSchemaOlder, known, Level())
	}
	return level, nil
}
