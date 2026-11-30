package pgmandate_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	pgxmigrate "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/examples/webhook"
	"github.com/andreas-lindfalk/pgmandate/internal/testfix"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/deliveries"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/schema"
)

// From 0.1.0 on, a database is upgraded, never reset. This suite holds a
// database with rows in it to that. It takes the schema back to 0.1.0 (the
// first migration) and fills it there, under 0.1.0's own triggers and
// checks: tenants with proposals in every state, mandates with conditions,
// deliveries and a log. Then it upgrades to today's, as a server start
// does, and checks that the log verifies with the same head as before, that
// every row reads as it did, and that the rows that were there still work:
// a mandate allows and is revoked, a waiting proposal is approved, a queued
// delivery is sent, and the log grows on from where it was.
//
// The suite has a database of its own, since it moves the schema.
type UpgradeSuite struct {
	IntegrationSuite
}

func TestUpgradeSuite(t *testing.T) {
	suite.Run(t, new(UpgradeSuite))
}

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

// head is a tenant's log: how many events, and the last hash.
type head struct {
	count int64
	hash  string
}

func (s *UpgradeSuite) logHead(t testfix.Tenant) head {
	s.T().Helper()
	var h head
	s.Require().NoError(db.InTx(t.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
		count, err := events.Verify(t.Owner, tx)
		if err != nil {
			return err
		}
		h.count = count
		exported, err := events.Export(t.Owner, tx)
		if err != nil {
			return err
		}
		if len(exported) > 0 {
			h.hash = exported[len(exported)-1].Hash
		}
		return nil
	}))
	return h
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

// shop is a reference receiver for tickets.create, trusted by the tenant.
func (s *UpgradeSuite) shop(t testfix.Tenant) *webhook.Receiver {
	s.T().Helper()
	receiver := webhook.NewReceiver(testfix.Keys)
	server := httptest.NewServer(receiver)
	s.T().Cleanup(server.Close)
	defined, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{
		Key: "tickets.create", Description: "Open a ticket", Risk: mandates.RiskLow, MayExecute: true,
		Schema:    json.RawMessage(`{"type":"object","required":["subject"],"properties":{"subject":{"type":"string"},"priority":{"type":"number"}}}`),
		Connector: actions.ConnectorWebhook, Url: server.URL,
	})
	s.Require().NoError(err)
	receiver.Trust(defined.ConnectorAudience, t.Id)
	return receiver
}

func (s *UpgradeSuite) propose(ctx context.Context, subject string, priority int) proposals.Proposal {
	s.T().Helper()
	payload, err := json.Marshal(map[string]any{"subject": subject, "priority": priority})
	s.Require().NoError(err)
	p, _, err := s.W.Kernel.Proposals.Propose(ctx, proposals.Input{Rationale: "Test rationale.", IdempotencyKey: uuid.NewString(), Action: "tickets.create", Title: subject, Payload: payload})
	s.Require().NoError(err)
	return p
}

func (s *UpgradeSuite) deliver(t testfix.Tenant, proposalId uuid.UUID) deliveries.Delivery {
	s.T().Helper()
	d, found, err := s.W.Kernel.Deliveries.Get(t.Owner, proposalId)
	s.Require().NoError(err)
	s.Require().True(found)
	s.Require().NoError(s.W.Kernel.Deliveries.Deliver(context.Background(), t.Id, d.Id, false))
	d, _, err = s.W.Kernel.Deliveries.Get(t.Owner, proposalId)
	s.Require().NoError(err)
	return d
}

func (s *UpgradeSuite) status(t testfix.Tenant, id uuid.UUID) string {
	s.T().Helper()
	p, err := s.W.Kernel.Proposals.Get(t.Owner, id)
	s.Require().NoError(err)
	return p.Status
}

// populated is what the first tenant holds before the upgrade.
type populated struct {
	tenant  testfix.Tenant
	shop    *webhook.Receiver
	mandate mandates.Mandate
	pending proposals.Proposal
	queued  proposals.Proposal
}

// populate fills a tenant with rows of every kind, in every state a row can
// be left in.
func (s *UpgradeSuite) populate(name string) populated {
	s.T().Helper()
	t := s.W.NewTenant(s.T(), name)
	shop := s.shop(t)
	_, err := s.W.Kernel.Notifications.Set(t.Owner, "slack", "https://hooks.slack.com/services/T000/B000/secret-part")
	s.Require().NoError(err)
	m, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{
		AgentId: &t.AgentId, Actions: []string{"tickets.*"}, MaxRisk: mandates.RiskLow, BudgetCount: 20, PolicyRef: "P-1", Days: 30,
		Condition: `payload.priority <= 3 && has(payload.subject)`,
	})
	s.Require().NoError(err)

	// Executed under the mandate, and delivered.
	executed := s.propose(t.Agent, "Toner", 2)
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, executed.Id))
	s.Require().Equal(proposals.StatusExecuted, s.status(t, executed.Id))
	s.Require().Equal(deliveries.StatusDone, s.deliver(t, executed.Id).Status)

	// Outside the condition, so it waits; approved with an edit, delivered.
	approved := s.propose(t.Agent, "Printer", 9)
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, approved.Id))
	s.Require().Equal(proposals.StatusPending, s.status(t, approved.Id))
	_, err = s.W.Kernel.Proposals.Approve(t.Reviewer, approved.Id, proposals.Decision{Payload: json.RawMessage(`{"subject":"Printer on floor 3","priority":9}`), Note: "checked"})
	s.Require().NoError(err)
	s.Require().Equal(deliveries.StatusDone, s.deliver(t, approved.Id).Status)

	// Approved, its delivery not yet sent.
	queued := s.propose(t.Agent, "Badge", 8)
	_, err = s.W.Kernel.Proposals.Approve(t.Reviewer, queued.Id, proposals.Decision{})
	s.Require().NoError(err)

	// Rejected, withdrawn, and expired.
	rejected := s.propose(t.Agent, "Coffee", 9)
	_, err = s.W.Kernel.Proposals.Reject(t.Reviewer, rejected.Id, "no")
	s.Require().NoError(err)
	withdrawn := s.propose(t.Agent, "Desk", 9)
	_, err = s.W.Kernel.Proposals.Withdraw(t.Agent, withdrawn.Id, "not needed")
	s.Require().NoError(err)
	expired := s.propose(t.Agent, "Chair", 9)
	_, err = s.W.Pg.Owner.Exec(context.Background(), `
		BEGIN;
		SET LOCAL session_replication_role = replica;
		UPDATE mandate.proposals SET expires_at = now() - interval '1 second' WHERE id = '`+expired.Id.String()+`';
		COMMIT;`)
	s.Require().NoError(err)
	_, err = s.W.Kernel.ExpireDue(t.System)
	s.Require().NoError(err)
	s.Require().Equal(proposals.StatusExpired, s.status(t, expired.Id))

	// A dry run, and one left waiting for a person.
	dry := s.W.DryRunAgent(s.T(), t)
	s.propose(dry.Agent, "Plant", 1)
	pending := s.propose(t.Agent, "Window", 9)
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, pending.Id))
	s.Require().Equal(proposals.StatusPending, s.status(t, pending.Id))

	return populated{tenant: t, shop: shop, mandate: m, pending: pending, queued: queued}
}

func (s *UpgradeSuite) Test_ADatabaseWithRowsUpgradesFrom010() {
	latest := s.schemaVersion()
	s.Require().GreaterOrEqual(latest, uint(4), "the upgrade crosses every migration since 0.1.0")

	// Back to 0.1.0, and filled there: the rows are written under 0.1.0's
	// triggers and checks, as a database of 0.1.0 holds them.
	s.migrateTo(1)
	acme := s.populate("Acme")
	other := s.populate("Other")
	headsBefore := map[uuid.UUID]head{acme.tenant.Id: s.logHead(acme.tenant), other.tenant.Id: s.logHead(other.tenant)}
	columns := s.columns()
	before := s.contents(columns)
	for _, name := range []string{"tenants", "persons", "agents", "agent_tokens", "actions", "mandates", "proposals", "deliveries", "notifiers", "events"} {
		s.Require().Positive(before[name].rows, "%s has rows to upgrade, as the owner reads them", name)
	}

	// Up to today's, as a server start does.
	s.Require().NoError(db.Migrate(s.W.Pg.OwnerUrl, schema.Migrations))
	s.Require().Equal(latest, s.schemaVersion())

	s.Require().Equal(before, s.contents(columns), "every row reads as it did before the upgrade, none lost or added")
	for _, p := range []populated{acme, other} {
		s.Require().Equal(headsBefore[p.tenant.Id], s.logHead(p.tenant), "the log verifies, with the same head")
	}

	// The rows that were there still work.
	t := acme.tenant
	// The mandate granted before still allows, under its condition.
	allowed := s.propose(t.Agent, "Paper", 1)
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, allowed.Id))
	s.Require().Equal(proposals.StatusExecuted, s.status(t, allowed.Id))
	s.Require().Equal(deliveries.StatusDone, s.deliver(t, allowed.Id).Status)
	// The proposal left waiting is approved, and delivered.
	_, err := s.W.Kernel.Proposals.Approve(t.Reviewer, acme.pending.Id, proposals.Decision{Note: "after the upgrade"})
	s.Require().NoError(err)
	s.Require().Equal(deliveries.StatusDone, s.deliver(t, acme.pending.Id).Status)
	// The delivery approved before the upgrade, and never sent, is sent.
	s.Require().Equal(deliveries.StatusDone, s.deliver(t, acme.queued.Id).Status)
	s.Require().Len(acme.shop.Received(), 5, "two before the upgrade, three after")
	// The mandate is revoked, and allows nothing more.
	s.Require().NoError(s.W.Kernel.Mandates.Revoke(t.Owner, acme.mandate.Id))
	after := s.propose(t.Agent, "Ink", 1)
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, after.Id))
	s.Require().Equal(proposals.StatusPending, s.status(t, after.Id))

	// The log grew on from where it was, and verifies.
	grown := s.logHead(t)
	s.Require().Greater(grown.count, headsBefore[t.Id].count)
	s.Require().Equal(headsBefore[other.tenant.Id], s.logHead(other.tenant), "another tenant's log is untouched")
}
