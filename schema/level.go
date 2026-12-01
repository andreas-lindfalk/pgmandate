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

// Levels a database may report besides a migration's number.
const (
	// LevelNone is a database with no pgmandate schema yet.
	LevelNone = -1
	// LevelUnrecorded is a schema from before the level was kept: older
	// than 13.
	LevelUnrecorded = 0
)

// ReadLevel reads a database's schema level: a migration's number,
// LevelUnrecorded for a schema from before the level was kept, or
// LevelNone when there is no schema yet.
func ReadLevel(ctx context.Context, q Querier) (int, error) {
	var exists bool
	if err := q.QueryRow(ctx, `SELECT to_regclass('mandate.proposals') IS NOT NULL`).Scan(&exists); err != nil {
		return 0, fmt.Errorf("read the schema's level: %w", err)
	}
	if !exists {
		return LevelNone, nil
	}
	var level int
	err := q.QueryRow(ctx, `SELECT mandate.schema_level()`).Scan(&level)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "42883" {
		return LevelUnrecorded, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read the schema's level: %w", err)
	}
	return level, nil
}

// DescribeChange says what a migration did to the level, in one line, for
// an operator who migrates first and deploys after.
func DescribeChange(before, after int) string {
	switch before {
	case LevelNone:
		return fmt.Sprintf("schema created at level %d", after)
	case after:
		return fmt.Sprintf("schema already at level %d", after)
	case LevelUnrecorded:
		return fmt.Sprintf("schema level older than 13 (none recorded) → %d", after)
	}
	return fmt.Sprintf("schema level %d → %d", before, after)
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
		known := "older than 13 (no schema level recorded)"
		if level > 0 {
			known = "at " + strconv.Itoa(level)
		}
		return level, fmt.Errorf("%w: it is %s and this server needs %d; run pgmandate migrate before this version serves", ErrSchemaOlder, known, Level())
	}
	return level, nil
}
