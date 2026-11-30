package proposals_test

import (
	"encoding/json"
	"io/fs"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/schema"
)

// Migration 0008 added records of no action. Going back refuses while any
// exist, since they would turn into proposals, and a database of 0.1.x
// with an action named none upgrades and keeps it. This suite has a
// database of its own, since it takes the migration back for a moment.
type NoActionMigrationSuite struct {
	IntegrationSuite
}

func TestNoActionMigrationSuite(t *testing.T) {
	suite.Run(t, new(NoActionMigrationSuite))
}

func (s *NoActionMigrationSuite) migration(name string) error {
	sql, err := fs.ReadFile(schema.Migrations.Fs, name)
	s.Require().NoError(err)
	_, err = s.W.Pg.Owner.Exec(s.T().Context(), string(sql))
	return err
}

// backdate puts a proposal past its deadline, with the triggers set aside,
// as a test's stand-in for the clock.
func (s *NoActionMigrationSuite) backdate(id uuid.UUID) {
	s.T().Helper()
	tx, err := s.W.Pg.Owner.Begin(s.T().Context())
	s.Require().NoError(err)
	defer tx.Rollback(s.T().Context()) //nolint:errcheck
	_, err = tx.Exec(s.T().Context(), `SET LOCAL session_replication_role = replica`)
	s.Require().NoError(err)
	_, err = tx.Exec(s.T().Context(), `UPDATE mandate.proposals SET expires_at = now() - interval '1 second' WHERE id = $1`, id)
	s.Require().NoError(err)
	s.Require().NoError(tx.Commit(s.T().Context()))
}

func (s *NoActionMigrationSuite) columns() int {
	s.T().Helper()
	var n int
	s.Require().NoError(s.W.Pg.Owner.QueryRow(s.T().Context(),
		`SELECT count(*) FROM information_schema.columns WHERE table_schema = 'mandate'
			AND (table_name, column_name) IN (('proposals', 'kind'), ('proposals', 'no_action_reason'), ('verdicts', 'expected_action'))`).Scan(&n))
	return n
}

func (s *NoActionMigrationSuite) Test_GoingBackAndForth() {
	t := s.W.NewTenant(s.T(), "Acme")
	dry := s.W.DryRunAgent(s.T(), t)
	_, _, err := s.W.Kernel.Proposals.RecordNoAction(dry.Agent, noAction("run-1:case-1", "test.low", "already_done"))
	s.Require().NoError(err)

	s.Require().ErrorContains(s.migration("0008_no_action.down.sql"), "records of no action")
	s.Require().Equal(3, s.columns(), "a refused step back changes nothing")

	// Once the tenant is purged, it goes back, and forward again past a
	// name 0.1.x allowed.
	s.Require().NoError(s.W.Pg.PurgeTenant(s.T().Context(), t.Id))
	other := s.W.NewTenant(s.T(), "Other")
	s.Require().NoError(s.migration("0008_no_action.down.sql"))
	s.Require().Zero(s.columns())
	s.Require().NoError(s.exec(other.Owner, `INSERT INTO mandate.actions (id, tenant_id, key, description, risk, connector_kind) VALUES (gen_random_uuid(), $1, 'none', '', 'high', 'builtin')`, other.Id),
		"0.1.x allowed it")
	// Proposals of it 0.1.x took, two waiting.
	legacy := []uuid.UUID{uuid.New(), uuid.New()}
	for _, id := range legacy {
		s.Require().NoError(s.exec(other.Agent, `INSERT INTO mandate.proposals (id, tenant_id, agent_id, action, risk, title, payload, idempotency_key, request_hash, rationale)
			VALUES ($1, $2, $3, 'none', 'high', 'x', '{}', gen_random_uuid()::text, sha256('x'), 'Why.')`, id, other.Id, other.AgentId))
	}
	s.Require().NoError(s.migration("0008_no_action.up.sql"), "a database holding the name upgrades")
	s.Require().Equal(3, s.columns())
	s.invalid(other.Owner, `UPDATE mandate.actions SET description = 'x' WHERE key = 'none'`)
	// A waiting proposal of it from before is decided, and expires, as any.
	_, err = s.W.Kernel.Proposals.Reject(other.Reviewer, legacy[0], "no")
	s.Require().NoError(err, "an old proposal of none is still decided")
	s.backdate(legacy[1])
	expired, err := s.W.Kernel.ExpireDue(other.System)
	s.Require().NoError(err, "the sweep is not stopped by it")
	s.Require().Equal(1, expired)
	// Agents are not offered it: the name means that no action fits.
	listed, err := s.W.Kernel.ListActions(other.Agent)
	s.Require().NoError(err)
	for _, a := range listed {
		s.Require().NotEqual(proposals.NoneFits, a.Key)
	}
	// A record that no action fits is never read against it.
	dry = s.W.DryRunAgent(s.T(), other)
	p, _, err := s.W.Kernel.Proposals.RecordNoAction(dry.Agent, noAction("run-1:case-1", proposals.NoneFits, "no_action_fits"))
	s.Require().NoError(err)
	s.Require().Equal(proposals.KindNoAction, p.Kind)
	s.Require().Equal("low", p.Risk, "not the old action's risk")
	s.Require().NoError(s.W.Kernel.Actions.Remove(other.Owner, "none"), "it can still be removed")
	removed, err := s.W.Kernel.Actions.Get(other.Owner, "none")
	s.Require().NoError(err)
	s.Require().NotNil(removed.RemovedAt)
	s.invalid(other.Owner, `UPDATE mandate.actions SET removed_at = NULL WHERE key = 'none'`)

	// Nor against it removed.
	_, _, err = s.W.Kernel.Proposals.RecordNoAction(dry.Agent, noAction("run-1:case-2", proposals.NoneFits, "no_action_fits"))
	s.Require().NoError(err)
	// A live proposal of none is still refused, by the service and the
	// database.
	_, _, err = s.W.Kernel.Proposals.Propose(other.Agent, proposals.Input{Rationale: "Why.", IdempotencyKey: "run-1:p", Action: "none", Title: "T", Payload: json.RawMessage(`{}`)})
	s.Require().Error(err)
}
