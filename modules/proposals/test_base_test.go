package proposals_test

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/internal/testfix"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

// IntegrationSuite starts a real Postgres with the schema and a kernel
// without a job queue. Each test file embeds it in its own suite.
type IntegrationSuite struct {
	suite.Suite
	W *testfix.World
}

func (s *IntegrationSuite) SetupSuite() {
	w, err := testfix.Start(context.Background(), false)
	s.Require().NoError(err)
	s.W = w
}

func (s *IntegrationSuite) TearDownSuite() {
	s.W.Close()
}

// code asserts an error's code.
func (s *IntegrationSuite) code(err error, want fault.Code) {
	s.T().Helper()
	s.Require().Error(err)
	s.Require().Equal(fault.Name(want), fault.Name(fault.CodeOf(err)), err.Error())
}

// eventTypes lists the types of the events about a subject, in order.
func (s *IntegrationSuite) eventTypes(ctx context.Context, subject uuid.UUID) []string {
	s.T().Helper()
	var list []events.Stored
	s.Require().NoError(db.InTx(ctx, s.W.Pg.App, func(tx pgx.Tx) error {
		var err error
		list, err = events.List(ctx, tx, &subject, 0)
		return err
	}))
	types := make([]string, 0, len(list))
	for _, e := range list {
		types = append(types, e.Type)
	}
	return types
}

// verifyChain recomputes the tenant's chain.
func (s *IntegrationSuite) verifyChain(ctx context.Context) {
	s.T().Helper()
	s.Require().NoError(db.InTx(ctx, s.W.Pg.App, func(tx pgx.Tx) error {
		_, err := events.Verify(ctx, tx)
		return err
	}))
}

// exec runs one statement as the app role in the scope of ctx.
func (s *IntegrationSuite) exec(ctx context.Context, statement string, args ...any) error {
	return db.InTx(ctx, s.W.Pg.App, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, statement, args...)
		return err
	})
}

// invalid asserts that the database refused a statement with a check or
// a foreign key violation.
func (s *IntegrationSuite) invalid(ctx context.Context, statement string, args ...any) {
	s.T().Helper()
	err := s.exec(ctx, statement, args...)
	s.Require().Error(err, statement)
	s.Require().Equal(fault.Name(fault.InvalidArgument), fault.Name(fault.CodeOf(fault.FromDb(err))), err.Error())
}

// refused asserts that the database refused a statement with a trigger's
// or a policy's insufficient privilege (SQLSTATE 42501).
func (s *IntegrationSuite) refused(ctx context.Context, statement string, args ...any) {
	s.T().Helper()
	err := s.exec(ctx, statement, args...)
	s.Require().Error(err, statement)
	s.Require().Equal(fault.Name(fault.PermissionDenied), fault.Name(fault.CodeOf(fault.FromDb(err))), err.Error())
}

// changeAtOnce runs one statement as the actor in ctx and waits for no
// row lock: it fails with lock_not_available when another transaction
// holds a row the statement changes.
func (s *IntegrationSuite) changeAtOnce(ctx context.Context, statement string, args ...any) error {
	return db.InTx(ctx, s.W.Pg.App, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '300ms'`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, statement, args...)
		return err
	})
}

// held asserts that a statement gave up waiting for a row lock.
func (s *IntegrationSuite) held(err error, what string) {
	s.T().Helper()
	var pgErr *pgconn.PgError
	s.Require().ErrorAs(err, &pgErr, what)
	s.Require().Equal("55P03", pgErr.Code, what)
}

// within waits for a channel to close, or fails the test.
func (s *IntegrationSuite) within(c <-chan struct{}, what string) {
	s.T().Helper()
	select {
	case <-c:
	case <-time.After(10 * time.Second):
		s.Require().FailNow("timed out waiting: " + what)
	}
}

// waitingOnALock waits until a statement that writes to the table is
// waiting for a lock, so a test knows the change it started is blocked, not
// merely not yet run.
func (s *IntegrationSuite) waitingOnALock(table, what string) {
	s.T().Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var waiting int
		s.Require().NoError(s.W.Pg.Owner.QueryRow(context.Background(),
			`SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'
				AND wait_event IN ('tuple', 'transactionid') AND query ILIKE '%' || $1 || '%'`, table).Scan(&waiting))
		if waiting > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.Require().FailNow("timed out waiting for " + what + " to wait on a lock")
}

// lastEvent is the newest event of a type about a proposal.
func (s *IntegrationSuite) lastEvent(ctx context.Context, id uuid.UUID, eventType string) map[string]any {
	s.T().Helper()
	var found map[string]any
	s.Require().NoError(db.InTx(ctx, s.W.Pg.App, func(tx pgx.Tx) error {
		list, err := events.List(ctx, tx, &id, 0)
		for _, e := range list {
			if e.Type == eventType {
				found = map[string]any{}
				s.Require().NoError(json.Unmarshal(e.Payload, &found))
			}
		}
		return err
	}))
	s.Require().NotNil(found, "no %s about %s", eventType, id)
	return found
}
