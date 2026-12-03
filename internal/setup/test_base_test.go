package setup_test

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/internal/setup"
	"github.com/andreas-lindfalk/pgmandate/internal/testfix"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
)

// IntegrationSuite starts a real Postgres with the schema and a kernel
// without a job queue. Each test file embeds it in its own suite. The
// suite of the file as a whole is the kernel's (setup_test.go at the
// root); the ones here hold what a file says of limits per key.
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

// until is a date some days from the database's today, as a file writes it.
func (s *IntegrationSuite) until(days int) string {
	s.T().Helper()
	return setup.DateOf(s.dbNow().AddDate(0, 0, days)).String()
}

// dbNow is the database's time, which a mandate's dates are worked out from.
func (s *IntegrationSuite) dbNow() time.Time {
	s.T().Helper()
	var now time.Time
	s.Require().NoError(s.W.Pg.Owner.QueryRow(context.Background(), `SELECT now()`).Scan(&now))
	return now
}

func (s *IntegrationSuite) parse(text string) setup.File {
	s.T().Helper()
	file, err := setup.Parse([]byte(text))
	s.Require().NoError(err, text)
	return file
}

// plan builds the plan as anyone who may read the tenant, without a person.
func (s *IntegrationSuite) plan(t testfix.Tenant, file setup.File, opts setup.Options) setup.Plan {
	s.T().Helper()
	plan, err := setup.Build(t.System, s.W.Kernel, file, s.dbNow(), opts)
	s.Require().NoError(err)
	return plan
}

// apply applies a file as the tenant's owner, and holds that a second plan
// of it finds nothing left to change.
func (s *IntegrationSuite) apply(t testfix.Tenant, file setup.File) setup.Result {
	s.T().Helper()
	plan := s.plan(t, file, setup.Options{})
	s.Require().Empty(plan.Problems)
	result, err := setup.Apply(t.Owner, s.W.Kernel, plan, "owner@test.example")
	s.Require().NoError(err)
	s.Require().Nil(result.Failed)
	again := s.plan(t, file, setup.Options{})
	s.Require().Empty(again.Changes, again.Text())
	s.Require().Empty(again.Problems)
	return result
}

// described is the tenant as `setup` prints it, held to the round trip: a
// plan of that file against the same tenant is empty, even pruned.
func (s *IntegrationSuite) described(t testfix.Tenant) string {
	s.T().Helper()
	file, unnamed, err := setup.Describe(t.System, s.W.Kernel)
	s.Require().NoError(err)
	s.Require().Empty(unnamed)
	written, err := file.Marshal()
	s.Require().NoError(err)
	back := s.plan(t, s.parse(string(written)), setup.Options{Prune: true})
	s.Require().Empty(back.Changes, "the file a tenant is described as changes nothing in it: %s\n%s", back.Text(), written)
	s.Require().Empty(back.Problems, string(written))
	s.Require().Empty(back.Left)
	return string(written)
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
