package pgmandate_test

import (
	"context"
	"database/sql"
	"os"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	pgxmigrate "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/deliveries"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/actor"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/schema"
)

// From 0.1.0 on, a database is upgraded, never reset. This suite holds a
// database that 0.1.0 wrote to that. testdata/upgrade/v0.1.0.sql is the
// rows the release's own code wrote: its demo, and an approval with an
// edit. The suite takes the schema back to 0.1.0, loads those rows as they
// were, and upgrades to today's, as a server start does. Then:
//
//   - every row reads as it did, none lost or added;
//   - the log verifies, with the same head;
//   - the decisions made under 0.1.0 have their verdicts, without reasons;
//   - the rows still work: the sweep expires the proposal left waiting and
//     finishes the delivery never sent, a person gives the dry run a
//     mandate would have allowed a verdict, an owner gives an old action
//     fields to show, and the log grows on from where it was.
//
// Today's code cannot write under 0.1.0's schema, so the rows come from the
// release, not from a test. The suite has a database of its own, since it
// moves the schema.
type UpgradeSuite struct {
	IntegrationSuite
}

func TestUpgradeSuite(t *testing.T) {
	suite.Run(t, new(UpgradeSuite))
}

// What the fixture holds, by the ids 0.1.0 gave it.
var (
	v010Tenant     = uuid.MustParse("e9c8aa3b-2cb1-43f5-8cd7-38e0122ad580")
	v010Owner      = uuid.MustParse("16e7ba37-7e6b-41f3-b7c2-a1e74e078d84")
	v010Approved   = uuid.MustParse("bbbdda48-729c-4a26-8d7b-8d08a89c5645")
	v010Edited     = uuid.MustParse("0ce16177-fa46-42be-b7f8-227daa429680")
	v010Rejected   = uuid.MustParse("bd26fa9e-f537-4bed-9064-e6dc3d623d13")
	v010Waiting    = uuid.MustParse("8f2d9d60-b6fc-41a2-817f-cc6361c8aeca")
	v010WouldAllow = uuid.MustParse("551a091c-788b-4212-abbc-dc2cdd365cf2")
	v010NeverSent  = uuid.MustParse("b020bf89-ad68-421f-b0f7-21f1d90803d3")
)

const v010Proposals = 10

// migrateTo moves pgmandate's own schema to a version, down or up, as the
// migrations table records it.
func (s *UpgradeSuite) migrateTo(version uint) {
	s.T().Helper()
	sqlDb, err := sql.Open("pgx", s.W.Pg.OwnerUrl)
	s.Require().NoError(err)
	defer sqlDb.Close() //nolint:errcheck
	driver, err := pgxmigrate.WithInstance(sqlDb, &pgxmigrate.Config{MigrationsTable: "schema_migrations_" + schema.Migrations.Name})
	s.Require().NoError(err)
	source, err := iofs.New(schema.Migrations.Fs, schema.Migrations.Dir)
	s.Require().NoError(err)
	m, err := migrate.NewWithInstance("iofs", source, "pgx5", driver)
	s.Require().NoError(err)
	s.Require().NoError(m.Migrate(version))
	now, dirty, err := m.Version()
	s.Require().NoError(err)
	s.Require().False(dirty)
	s.Require().Equal(version, now)
}

func (s *UpgradeSuite) schemaVersion() uint {
	s.T().Helper()
	var version int64
	s.Require().NoError(s.W.Pg.Owner.QueryRow(context.Background(), `SELECT version FROM schema_migrations_mandate`).Scan(&version))
	return uint(version) //nolint:gosec // a migration number
}

// load writes the rows 0.1.0 wrote, as they were: as the owner, with the
// triggers set aside, on a connection of its own, since the dump sets the
// session's search path.
func (s *UpgradeSuite) load(path string) {
	s.T().Helper()
	dump, err := os.ReadFile(path)
	s.Require().NoError(err)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, s.W.Pg.OwnerUrl)
	s.Require().NoError(err)
	defer conn.Close(ctx) //nolint:errcheck
	_, err = conn.Exec(ctx, `SET session_replication_role = replica`)
	s.Require().NoError(err)
	_, err = conn.Exec(ctx, string(dump))
	s.Require().NoError(err)
}

// logHead is a tenant's log, verified: where it ends.
func (s *UpgradeSuite) logHead(tenantId uuid.UUID, kept ...events.Head) events.Head {
	s.T().Helper()
	scoped := actor.AsSystem(context.Background(), tenantId)
	var head events.Head
	s.Require().NoError(db.InTx(scoped, s.W.Pg.App, func(tx pgx.Tx) error {
		var err error
		head, err = events.VerifyHolding(scoped, tx, kept)
		return err
	}))
	return head
}

// columns are the columns of every table of pgmandate's, by table.
func (s *UpgradeSuite) columns() map[string][]string {
	s.T().Helper()
	rows, err := s.W.Pg.Owner.Query(context.Background(), `
		SELECT c.table_name::text, array_agg(c.column_name::text ORDER BY c.column_name)
		FROM information_schema.columns c
		JOIN pg_tables t ON t.schemaname = c.table_schema AND t.tablename = c.table_name
		WHERE c.table_schema = 'mandate' AND c.table_name NOT LIKE 'schema_migrations%'
		GROUP BY c.table_name`)
	s.Require().NoError(err)
	columns := map[string][]string{}
	for rows.Next() {
		var table string
		var names []string
		s.Require().NoError(rows.Scan(&table, &names))
		columns[table] = names
	}
	s.Require().NoError(rows.Err())
	return columns
}

// table is what a table holds: how many rows, and a digest of them.
type table struct {
	rows   int64
	digest string
}

// contents reads every table through the columns given, as they were
// before the upgrade, so that a column a migration adds does not count and
// a value it changes does.
func (s *UpgradeSuite) contents(columns map[string][]string) map[string]table {
	s.T().Helper()
	contents := map[string]table{}
	for name, cols := range columns {
		var t table
		s.Require().NoError(s.W.Pg.Owner.QueryRow(context.Background(), `
			SELECT count(*), coalesce(md5(string_agg(r, E'\n' ORDER BY r)), '')
			FROM (SELECT (SELECT jsonb_object_agg(key, value) FROM jsonb_each(to_jsonb(x)) WHERE key = ANY($1))::text AS r
			      FROM `+pgx.Identifier{"mandate", name}.Sanitize()+` x) rows`, cols).Scan(&t.rows, &t.digest), name)
		contents[name] = t
	}
	return contents
}

// backdate moves a time by the owner with the triggers set aside, as a
// test's stand-in for the clock.
func (s *UpgradeSuite) backdate(statement string, id uuid.UUID) {
	s.T().Helper()
	s.Require().NoError(s.W.Pg.Tamper(context.Background(), statement, id))
}

func (s *UpgradeSuite) Test_ADatabaseThatVersion010WroteUpgrades() {
	ctx := context.Background()
	latest := s.schemaVersion()
	s.Require().GreaterOrEqual(latest, uint(5), "the upgrade crosses every migration since 0.1.0")

	s.migrateTo(1)
	s.load("testdata/upgrade/v0.1.0.sql")
	headBefore := s.logHead(v010Tenant)
	s.Require().Positive(headBefore.Seq)
	columns := s.columns()
	before := s.contents(columns)
	for _, name := range []string{"tenants", "persons", "agents", "agent_tokens", "actions", "mandates", "proposals", "deliveries", "events"} {
		s.Require().Positive(before[name].rows, "%s has rows to upgrade, as the owner reads them", name)
	}
	s.Require().Equal(int64(v010Proposals), before["proposals"].rows)

	// Up to today's, as a server start does.
	s.Require().NoError(db.Migrate(s.W.Pg.OwnerUrl, schema.Migrations))
	s.Require().Equal(latest, s.schemaVersion())
	s.Require().Equal(before, s.contents(columns), "every row reads as it did before the upgrade, none lost or added")
	s.Require().Equal(headBefore, s.logHead(v010Tenant), "the log verifies, with the same head")

	// The decisions 0.1.0 recorded have their verdicts, by the person who
	// decided, without a reason. Nothing else has one.
	owner := actor.AsPerson(ctx, v010Tenant, v010Owner)
	var ids []uuid.UUID
	rows, err := s.W.Pg.Owner.Query(ctx, `SELECT id FROM mandate.proposals WHERE tenant_id = $1`, v010Tenant)
	s.Require().NoError(err)
	for rows.Next() {
		var id uuid.UUID
		s.Require().NoError(rows.Scan(&id))
		ids = append(ids, id)
	}
	s.Require().NoError(rows.Err())
	s.Require().Len(ids, v010Proposals)
	verdicts, err := s.W.Kernel.Proposals.VerdictsOf(owner, ids)
	s.Require().NoError(err)
	s.Require().Len(verdicts, 3)
	for id, want := range map[uuid.UUID]string{v010Approved: proposals.VerdictApprove, v010Edited: proposals.VerdictEdit, v010Rejected: proposals.VerdictReject} {
		p, err := s.W.Kernel.Proposals.Get(owner, id)
		s.Require().NoError(err)
		v, ok := verdicts[id]
		s.Require().True(ok, p.Title)
		s.Require().Equal(want, v.Verdict, p.Title)
		s.Require().Empty(v.Reason)
		s.Require().NotNil(p.DecidedBy)
		s.Require().Equal(*p.DecidedBy, v.DecidedBy)
	}

	// No proposal 0.1.0 wrote names a case, so none is an earlier attempt
	// at one: an export or a try reads them all, as before.
	var named int
	s.Require().NoError(s.W.Pg.Owner.QueryRow(ctx, `SELECT count(*) FROM mandate.proposals WHERE case_ref IS NOT NULL`).Scan(&named))
	s.Require().Zero(named)
	stored := make([]proposals.Proposal, 0, len(ids))
	for _, id := range ids {
		p, err := s.W.Kernel.Proposals.Get(owner, id)
		s.Require().NoError(err)
		s.Require().Empty(p.CaseRef)
		stored = append(stored, p)
	}
	earlier, err := s.W.Kernel.Proposals.EarlierAttempts(owner, stored)
	s.Require().NoError(err)
	s.Require().Empty(earlier)
	// A try over them judges every proposal, as it did before attempts:
	// the figures are the same with every attempt and without.
	everything := mandates.Draft{Actions: []string{"*"}, MaxRisk: mandates.RiskMedium, BudgetCount: 100}
	latestOnly, err := s.W.Kernel.TryMandate(owner, everything, pgmandate.TryWindow{})
	s.Require().NoError(err)
	everyAttempt, err := s.W.Kernel.TryMandate(owner, everything, pgmandate.TryWindow{EveryAttempt: true})
	s.Require().NoError(err)
	s.Require().Equal(everyAttempt, latestOnly)
	s.Require().Positive(latestOnly.Judged)
	s.Require().Zero(latestOnly.EarlierAttempts)

	// The mandates 0.1.0 granted carry no examples, and read as such: none
	// is marked, and the overview has nothing to say of them.
	var withExamples int
	s.Require().NoError(s.W.Pg.Owner.QueryRow(ctx, `SELECT count(*) FROM mandate.mandates WHERE examples <> '[]'`).Scan(&withExamples))
	s.Require().Zero(withExamples)
	granted, err := s.W.Kernel.Mandates.List(owner, true)
	s.Require().NoError(err)
	s.Require().NotEmpty(granted)
	for _, m := range granted {
		s.Require().Empty(m.Examples, m.PolicyRef)
	}
	judged, err := s.W.Kernel.JudgeExamples(owner, granted)
	s.Require().NoError(err)
	for id, results := range judged {
		s.Require().Empty(results, id)
	}

	// The rows still work. Time passes for the proposal left waiting and the
	// delivery never sent, and the sweep ends them as it would have.
	s.backdate(`UPDATE mandate.proposals SET expires_at = now() - interval '1 second' WHERE id = $1`, v010Waiting)
	s.backdate(`UPDATE mandate.deliveries SET not_after = now() - interval '1 hour' WHERE id = $1`, v010NeverSent)
	_, err = s.W.Kernel.ExpireDue(ctx)
	s.Require().NoError(err)
	_, err = s.W.Kernel.FinishDue(ctx)
	s.Require().NoError(err)
	waiting, err := s.W.Kernel.Proposals.Get(owner, v010Waiting)
	s.Require().NoError(err)
	s.Require().Equal(proposals.StatusExpired, waiting.Status)
	neverSent, found, err := s.W.Kernel.Deliveries.Get(owner, v010Edited)
	s.Require().NoError(err)
	s.Require().True(found)
	s.Require().Equal(v010NeverSent, neverSent.Id)
	s.Require().Equal(deliveries.StatusNotSent, neverSent.Status, "never attempted, so never sent")

	// A person gives the dry run a mandate would have allowed a verdict.
	dry, err := s.W.Kernel.Proposals.RecordVerdict(owner, v010WouldAllow, proposals.VerdictInput{Verdict: proposals.VerdictReject, Reason: "wrong_facts", Note: "after the upgrade"})
	s.Require().NoError(err)
	s.Require().Equal(proposals.StatusWouldAllow, dry.Status)

	// An owner gives an action 0.1.0 defined fields to show, and they read
	// from a payload 0.1.0 stored.
	old, err := s.W.Kernel.Actions.Get(owner, "tickets.create")
	s.Require().NoError(err)
	s.Require().Empty(old.Fields)
	_, err = s.W.Kernel.Actions.Define(owner, actions.Input{
		Key: old.Key, Description: old.Description, Risk: old.Risk, WaitLimit: old.WaitLimit, DeliverWithin: old.DeliverWithin,
		MayExecute: old.MayExecute, Schema: old.Schema, Connector: old.ConnectorKind, Url: old.ConnectorUrl, Department: old.Department,
		Fields: []actions.Field{{Path: "subject", Label: "Subject"}},
	})
	s.Require().NoError(err)
	edited, err := s.W.Kernel.Proposals.Get(owner, v010Edited)
	s.Require().NoError(err)
	defined, err := s.W.Kernel.Actions.Get(owner, "tickets.create")
	s.Require().NoError(err)
	s.Require().Equal([]actions.Shown{{Path: "subject", Label: "Subject", Value: "Coffee machine on floor 2 is empty"}},
		actions.Show(defined.Fields, edited.Payload))

	// The log grew on from where it was, verifies, and holds the head 0.1.0
	// left.
	grown := s.logHead(v010Tenant, headBefore)
	s.Require().Greater(grown.Seq, headBefore.Seq)
}
