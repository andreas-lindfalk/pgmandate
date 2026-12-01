package pgmandate_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/modules/auth"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/pkg/jobs"
)

// PrivilegeSuite attacks pgmandate's own privilege model from the
// application role: arbitrary SQL as mandate_app, which the threat model
// admits can declare any scope, must still not get past what holds
// whatever the scope says (rows that only grow, a decision that stays
// decided), and a role with no rights at all must not hold a tenant up.
type PrivilegeSuite struct {
	IntegrationSuite
}

func TestPrivilegeSuite(t *testing.T) {
	suite.Run(t, new(PrivilegeSuite))
}

// fakeCatalog is what an app role session can do without any right beyond
// its own: a temporary table named pg_class that says the app role owns
// the table, and pg_temp put ahead of pg_catalog in the search path. A
// guard that reads pg_class unqualified, with the session's path, reads
// the fake one.
const fakeCatalog = `
	CREATE TEMP TABLE pg_class (oid oid, relowner oid) ON COMMIT DROP;
	INSERT INTO pg_temp.pg_class
		SELECT c.oid, r.oid FROM pg_catalog.pg_class c, pg_catalog.pg_roles r
		WHERE c.relnamespace = 'mandate'::regnamespace AND r.rolname = current_user;
	SET LOCAL search_path = pg_temp, pg_catalog;
	SELECT set_config('mandate.allow_purge', 'on', true);`

// The guard on append-only rows lets a delete through only for the table's
// owner with the purge setting on, so a DELETE right granted to the app
// role by mistake still removes nothing. A fake pg_class in the session's
// temporary schema must not make the app role the owner.
func (s *PrivilegeSuite) Test_AFakeCatalogDoesNotOpenTheAppendOnlyGuard() {
	t := s.W.NewTenant(s.T(), "Acme")
	bg := context.Background()
	_, err := s.W.Pg.Owner.Exec(bg, `GRANT DELETE ON mandate.events TO mandate_app`)
	s.Require().NoError(err)
	defer func() {
		_, err := s.W.Pg.Owner.Exec(bg, `REVOKE DELETE ON mandate.events FROM mandate_app`)
		s.Require().NoError(err)
	}()
	before := s.count(`SELECT count(*) FROM mandate.events WHERE tenant_id = $1`, t.Id)
	s.Require().Positive(before)

	err = db.InTx(t.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
		if _, err := tx.Exec(t.Owner, fakeCatalog); err != nil {
			return err
		}
		_, err := tx.Exec(t.Owner, `DELETE FROM mandate.events WHERE tenant_id = $1`, t.Id)
		return err
	})
	s.Require().Equal(before, s.count(`SELECT count(*) FROM mandate.events WHERE tenant_id = $1`, t.Id), "no event was removed")
	s.Require().Error(err, "a fake catalog does not make the app role the table's owner")
	s.Require().Contains(err.Error(), "append-only")
}

// The app role may delete a sign-in link only once it has expired (or an
// unused setup link). Links are global, so the guard is all that keeps one
// tenant's session from deleting another tenant's link, used or waiting.
func (s *PrivilegeSuite) Test_AFakeCatalogDoesNotDeleteAnotherTenantsSignInLink() {
	a := s.W.NewTenant(s.T(), "A")
	b := s.W.NewTenant(s.T(), "B")
	signIn := auth.NewService(s.W.Pg.App, auth.Config{SessionTtl: time.Hour, PublicUrl: "http://127.0.0.1"})
	link, err := signIn.NewPersonLink(b.System, b.ReviewerId)
	s.Require().NoError(err)
	const links = `SELECT count(*) FROM mandate.sign_in_links WHERE person_id = $1`
	s.Require().Equal(1, s.count(links, b.ReviewerId))

	plain := db.InTx(a.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
		_, err := tx.Exec(a.Owner, `DELETE FROM mandate.sign_in_links WHERE person_id = $1`, b.ReviewerId)
		return err
	})
	s.Require().ErrorContains(plain, "leaves only once it has expired", "the guard holds against a plain delete")

	err = db.InTx(a.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
		if _, err := tx.Exec(a.Owner, fakeCatalog); err != nil {
			return err
		}
		_, err := tx.Exec(a.Owner, `DELETE FROM mandate.sign_in_links WHERE person_id = $1`, b.ReviewerId)
		return err
	})
	s.Require().Equal(1, s.count(links, b.ReviewerId), "the other tenant's link is still there")
	s.Require().ErrorContains(err, "leaves only once it has expired", "and against a fake catalog")
	_, err = signIn.RedeemLink(context.Background(), link)
	s.Require().NoError(err, "and still signs its person in")
}

// A decided proposal stays decided, whatever scope the transaction
// declares. The guards are PL/pgSQL that resolves its operators through the
// session's search path, so an app role that may create a schema of its
// own can put a <> of its own ahead of pg_catalog's, and the guard's
// "already decided" test then never fires. The guards must not read the
// session's path.
func (s *PrivilegeSuite) Test_AnOperatorOfTheAppRolesOwnDoesNotReopenADecision() {
	t := s.W.NewTenant(s.T(), "Acme")
	bg := context.Background()
	p, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{Rationale: "Why.", IdempotencyKey: uuid.NewString(), Action: "test.manual", Title: "Refund", Payload: json.RawMessage(`{}`)})
	s.Require().NoError(err)
	_, err = s.W.Kernel.Proposals.RejectWith(t.Reviewer, p.Id, "no", "against_policy")
	s.Require().NoError(err)

	const reopen = `UPDATE mandate.proposals SET status = 'pending' WHERE id = $1`
	err = db.InTx(t.Reviewer, s.W.Pg.App, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Reviewer, reopen, p.Id)
		return err
	})
	s.Require().ErrorContains(err, "already decided", "the guard holds against the app role as it is made")

	// GRANT ALL ON DATABASE, as many guides have it, includes CREATE.
	_, err = s.W.Pg.Owner.Exec(bg, `GRANT CREATE ON DATABASE mandate TO mandate_app`)
	s.Require().NoError(err)
	defer func() {
		_, err := s.W.Pg.Owner.Exec(bg, `DROP SCHEMA IF EXISTS attacker CASCADE; REVOKE CREATE ON DATABASE mandate FROM mandate_app`)
		s.Require().NoError(err)
	}()
	err = db.InTx(t.Reviewer, s.W.Pg.App, func(tx pgx.Tx) error {
		if _, err := tx.Exec(t.Reviewer, `
			CREATE SCHEMA attacker;
			CREATE FUNCTION attacker.never(text, text) RETURNS boolean LANGUAGE sql IMMUTABLE AS 'SELECT false';
			CREATE OPERATOR attacker.<> (LEFTARG = text, RIGHTARG = text, FUNCTION = attacker.never);
			SET LOCAL search_path = attacker, pg_catalog;`); err != nil {
			return err
		}
		_, err := tx.Exec(t.Reviewer, reopen, p.Id)
		return err
	})
	got, getErr := s.W.Kernel.Proposals.Get(t.Owner, p.Id)
	s.Require().NoError(getErr)
	s.Require().Equal(proposals.StatusRejected, got.Status, "the rejection stands")
	s.Require().ErrorContains(err, "already decided")
}

// Every guard runs with a search path of its own, never the session's, so
// that nothing a session puts ahead of pg_catalog is read in its place,
// and so does every function that runs with its owner's rights, with the
// temporary schema last. A function made or replaced without one fails
// here.
func (s *PrivilegeSuite) Test_EveryGuardRunsWithAFixedSearchPath() {
	rows, err := s.W.Pg.Owner.Query(context.Background(), `
		SELECT p.proname, p.prorettype = 'trigger'::regtype, p.prosecdef,
			coalesce((SELECT c FROM unnest(p.proconfig) AS c WHERE c LIKE 'search_path=%'), '')
		FROM pg_proc p JOIN pg_language l ON l.oid = p.prolang
		WHERE p.pronamespace = 'mandate'::regnamespace
			AND (p.prorettype = 'trigger'::regtype OR p.prosecdef OR l.lanname = 'plpgsql')
		ORDER BY p.proname`)
	s.Require().NoError(err)
	type function struct {
		Name    string
		Trigger bool
		Definer bool
		Path    string
	}
	functions, err := pgx.CollectRows(rows, pgx.RowToStructByPos[function])
	s.Require().NoError(err)
	triggers, helpers := 0, 0
	for _, f := range functions {
		if f.Definer {
			s.Require().Regexp(`^search_path=.*\bpg_temp$`, f.Path, "%s runs with its owner's rights", f.Name)
			continue
		}
		if f.Trigger {
			triggers++
		} else {
			helpers++
		}
		// A guard, and a PL/pgSQL helper such as the condition's evaluator,
		// which a CHECK calls in the session that writes the row.
		s.Require().Equal("search_path=pg_catalog, mandate, pg_temp", f.Path, "%s", f.Name)
	}
	s.Require().Greater(triggers, 10, "the guards were found")
	s.Require().Greater(helpers, 3, "the PL/pgSQL helpers were found")
}

// A proposal is named by its id in the log, its verdict and its delivery.
// A person's decision changes its status and, with an approval, its
// payload, and never the fields the guard keeps; the id is one of them,
// or the decision leaves the log's events about a proposal that is gone.
func (s *PrivilegeSuite) Test_ADecisionKeepsTheProposalsId() {
	t := s.W.NewTenant(s.T(), "Acme")
	p, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{Rationale: "Why.", IdempotencyKey: uuid.NewString(), Action: "test.manual", Title: "Refund", Payload: json.RawMessage(`{}`)})
	s.Require().NoError(err)
	renamed := uuid.New()
	err = db.InTx(t.Reviewer, s.W.Pg.App, func(tx pgx.Tx) error {
		if _, err := tx.Exec(t.Reviewer, `UPDATE mandate.proposals SET status = 'rejected', id = $2 WHERE id = $1`, p.Id, renamed); err != nil {
			return err
		}
		_, err := tx.Exec(t.Reviewer, `INSERT INTO mandate.verdicts (tenant_id, proposal_id, verdict, reason, decided_by) VALUES (mandate.current_tenant(), $1, 'reject', 'other', mandate.current_actor())`, renamed)
		return err
	})
	s.Require().Equal(1, s.count(`SELECT count(*) FROM mandate.proposals WHERE id = $1`, p.Id), "the proposal keeps its id")
	s.Require().ErrorContains(err, "immutable proposal fields changed")
}

// The role check at start refuses an app role that could get past the
// rules. One that may create a schema can shadow the operators and
// functions the guards and the SQL helpers read, and name a schema after
// the owner, which is first in the owner's search path.
func (s *PrivilegeSuite) Test_TheRoleCheckRefusesAnAppRoleThatMayCreateSchemas() {
	bg := context.Background()
	schemas := []string{db.Schema, jobs.Schema}
	s.Require().NoError(db.CheckAppRole(bg, s.W.Pg.Owner, db.AppRole, schemas), "the fixture's role passes")

	_, err := s.W.Pg.Owner.Exec(bg, `GRANT CREATE ON DATABASE mandate TO mandate_app`)
	s.Require().NoError(err)
	err = db.CheckAppRole(bg, s.W.Pg.Owner, db.AppRole, schemas)
	_, revokeErr := s.W.Pg.Owner.Exec(bg, `REVOKE CREATE ON DATABASE mandate FROM mandate_app`)
	s.Require().NoError(revokeErr)
	s.Require().ErrorIs(err, db.ErrAppRole, "CREATE on the database")
	s.Require().ErrorContains(err, "may create schemas (GRANT CREATE ON DATABASE)")
	s.Require().NotContains(err.Error(), "PUBLIC", "given to the role, not to everyone")

	_, err = s.W.Pg.Owner.Exec(bg, `GRANT CREATE ON DATABASE mandate TO PUBLIC`)
	s.Require().NoError(err)
	err = db.CheckAppRole(bg, s.W.Pg.Owner, db.AppRole, schemas)
	_, revokeErr = s.W.Pg.Owner.Exec(bg, `REVOKE CREATE ON DATABASE mandate FROM PUBLIC`)
	s.Require().NoError(revokeErr)
	s.Require().ErrorContains(err, "given to everyone (PUBLIC): REVOKE CREATE ON DATABASE <name> FROM PUBLIC", "the error says where the right comes from")

	_, err = s.W.Pg.Owner.Exec(bg, `CREATE SCHEMA reports; GRANT USAGE, CREATE ON SCHEMA reports TO mandate_app`)
	s.Require().NoError(err)
	err = db.CheckAppRole(bg, s.W.Pg.Owner, db.AppRole, schemas)
	_, dropErr := s.W.Pg.Owner.Exec(bg, `DROP SCHEMA reports`)
	s.Require().NoError(dropErr)
	s.Require().ErrorIs(err, db.ErrAppRole, "CREATE on a schema of its own")
	s.Require().ErrorContains(err, "may create objects in the schemas reports,", "the error names the schema")

	_, err = s.W.Pg.Owner.Exec(bg, `CREATE SCHEMA shared; GRANT USAGE, CREATE ON SCHEMA shared TO PUBLIC`)
	s.Require().NoError(err)
	err = db.CheckAppRole(bg, s.W.Pg.Owner, db.AppRole, schemas)
	_, dropErr = s.W.Pg.Owner.Exec(bg, `DROP SCHEMA shared`)
	s.Require().NoError(dropErr)
	s.Require().ErrorContains(err, "the schemas shared (to everyone)", "and says when it is given to everyone")

	s.Require().NoError(db.CheckAppRole(bg, s.W.Pg.Owner, db.AppRole, schemas), "and passes again once the grants are gone")
}

// A tenant's log, its people and each agent's limits are held by locks the
// triggers take. A role with no right at all on pgmandate's schemas, such
// as a host's reporting role on the same database, must not be able to
// take one and hold the tenant's writes up, nor through them every
// connection of the server and so every other tenant. It needs no id to
// try: the keys of the locks a tenant holds are in pg_locks, which every
// role reads.
func (s *PrivilegeSuite) Test_ARoleWithNoRightsCannotHoldATenantUp() {
	t := s.W.NewTenant(s.T(), "Acme")
	other := s.W.NewTenant(s.T(), "Other")
	bg := context.Background()
	_, err := s.W.Pg.Owner.Exec(bg, `CREATE ROLE outsider LOGIN PASSWORD 'outsider'`)
	s.Require().NoError(err)
	defer func() {
		_, err := s.W.Pg.Owner.Exec(bg, `DROP ROLE outsider`)
		s.Require().NoError(err)
	}()
	outsiderUrl, err := url.Parse(s.W.Pg.OwnerUrl)
	s.Require().NoError(err)
	outsiderUrl.User = url.UserPassword("outsider", "outsider")
	outsider, err := pgx.Connect(bg, outsiderUrl.String())
	s.Require().NoError(err)
	defer outsider.Close(bg) //nolint:errcheck
	var mayUse bool
	s.Require().NoError(outsider.QueryRow(bg, `SELECT has_schema_privilege('mandate', 'USAGE')`).Scan(&mayUse))
	s.Require().False(mayUse, "the outsider has no right on pgmandate's schema")

	// While the tenant appends to its log, the outsider reads the lock's
	// key, and takes it once the tenant is done (here it rolls back).
	held, release, done := make(chan int32), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- db.InTx(t.System, s.W.Pg.App, func(tx pgx.Tx) error {
			var pid int32
			if err := tx.QueryRow(t.System, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
				return err
			}
			// The tenant appends to its log, as every change does, and holds
			// the transaction open.
			if _, err := events.Append(t.System, tx, events.Event{Type: "test.held", SubjectId: t.Id, Payload: map[string]any{}}); err != nil {
				return err
			}
			held <- pid
			<-release
			return errors.New("rolled back on purpose")
		})
	}()
	pid := <-held
	var keys []int64
	rows, err := outsider.Query(bg, `SELECT (classid::bigint << 32) | objid::bigint FROM pg_locks WHERE locktype = 'advisory' AND granted AND pid = $1`, pid)
	s.Require().NoError(err)
	keys, err = pgx.CollectRows(rows, pgx.RowTo[int64])
	s.Require().NoError(err)
	close(release)
	s.Require().ErrorContains(<-done, "on purpose")
	s.T().Logf("the outsider read %d advisory lock keys of the tenant in pg_locks: %v", len(keys), keys)
	// And the keys it can work out from the ids, which a host knows.
	var log, people, limits int64
	s.Require().NoError(outsider.QueryRow(bg, `SELECT hashtextextended($1::text, 7), hashtextextended($1::text, 11),
		hashtextextended('mandate.proposals_rate_limit:' || $2::text, 0)`, t.Id, t.AgentId).Scan(&log, &people, &limits))
	for _, key := range append(keys, log, people, limits) {
		_, err = outsider.Exec(bg, `SELECT pg_advisory_lock($1)`, key)
		s.Require().NoError(err)
	}
	// Whatever holds the tenant's writes in order, the outsider may not
	// take it.
	_, err = outsider.Exec(bg, `SELECT 1 FROM mandate.locks FOR NO KEY UPDATE`)
	s.Require().ErrorContains(err, "permission denied")

	// The tenant's agent proposes, as many times as the server has
	// connections, and then another tenant's agent proposes once.
	conns := int(s.W.Pg.App.Config().MaxConns)
	// As many proposals at once as the pool has connections, which is more
	// than an agent's default thirty a minute on a machine with many CPUs.
	_, err = s.W.Kernel.Agents.SetLimits(t.Owner, t.AgentId, 1000, 10000)
	s.Require().NoError(err)
	stuck := make(chan error, conns)
	var finished atomic.Int32
	for i := 0; i < conns; i++ {
		go func() {
			ctx, cancel := context.WithTimeout(t.Agent, 8*time.Second)
			defer cancel()
			_, _, err := s.W.Kernel.Proposals.Propose(ctx, proposals.Input{Rationale: "Why.", IdempotencyKey: uuid.NewString(), Action: "test.manual", Title: "Held", Payload: json.RawMessage(`{}`)})
			finished.Add(1)
			stuck <- err
		}()
	}
	// Until every one of them either finished or waits on a lock, holding
	// its connection: only then is the pool as full as the outsider can
	// make it.
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		var waiting int
		s.Require().NoError(s.W.Pg.Owner.QueryRow(bg, `SELECT count(*) FROM pg_stat_activity WHERE usename = 'mandate_app' AND wait_event_type = 'Lock'`).Scan(&waiting))
		if int(finished.Load())+waiting >= conns {
			break
		}
	}
	ctx, cancel := context.WithTimeout(other.Agent, 3*time.Second)
	defer cancel()
	_, _, otherErr := s.W.Kernel.Proposals.Propose(ctx, proposals.Input{Rationale: "Why.", IdempotencyKey: uuid.NewString(), Action: "test.manual", Title: "Elsewhere", Payload: json.RawMessage(`{}`)})
	var errs []error
	for i := 0; i < conns; i++ {
		if err := <-stuck; err != nil {
			errs = append(errs, err)
		}
	}
	s.Require().NoError(otherErr, "another tenant is not held up")
	s.Require().Empty(errs, "nor is the tenant: %d of %d proposals failed", len(errs), conns)
}

// count runs a count as the owner, past row level security.
func (s *PrivilegeSuite) count(query string, args ...any) int {
	s.T().Helper()
	var n int
	s.Require().NoError(s.W.Pg.Owner.QueryRow(context.Background(), query, args...).Scan(&n))
	return n
}

// The locks are a tenant's own: another tenant's scope neither sees one of
// its rows nor takes its lock, which would let one tenant hold another's
// log up.
func (s *PrivilegeSuite) Test_ATenantsLocksAreItsOwn() {
	a := s.W.NewTenant(s.T(), "A")
	b := s.W.NewTenant(s.T(), "B")
	// A writes to its log, which makes its lock row.
	_, _, err := s.W.Kernel.Proposals.Propose(a.Agent, proposals.Input{Rationale: "Why.", IdempotencyKey: uuid.NewString(), Action: "test.manual", Title: "T", Payload: json.RawMessage(`{}`)})
	s.Require().NoError(err)
	s.Require().Positive(s.count(`SELECT count(*) FROM mandate.locks WHERE tenant_id = $1 AND name = 'log'`, a.Id))

	err = db.InTx(b.System, s.W.Pg.App, func(tx pgx.Tx) error {
		var seen int
		if err := tx.QueryRow(b.System, `SELECT count(*) FROM mandate.locks WHERE tenant_id = $1`, a.Id).Scan(&seen); err != nil {
			return err
		}
		s.Require().Zero(seen, "another tenant's lock rows are not seen")
		var locked int
		if err := tx.QueryRow(b.System, `SELECT count(*) FROM (SELECT 1 FROM mandate.locks WHERE tenant_id = $1 FOR NO KEY UPDATE) l`, a.Id).Scan(&locked); err != nil {
			return err
		}
		s.Require().Zero(locked, "nor locked")
		return nil
	})
	s.Require().NoError(err)
	err = db.InTx(b.System, s.W.Pg.App, func(tx pgx.Tx) error {
		_, err := tx.Exec(b.System, `SELECT mandate.lock_tenant($1, 'log')`, a.Id)
		return err
	})
	s.Require().ErrorContains(err, "row-level security", "nor taken through the function, nor made for it")
}

// A lock row is never changed or removed, whoever asks: renaming one would
// swap a tenant's locks, and removing one would let two writers past it.
// The application role holds the column right it needs to lock a row, so
// the append-only guard is what stops it.
func (s *PrivilegeSuite) Test_ALockRowIsNeverChanged() {
	t := s.W.NewTenant(s.T(), "Acme")
	_, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{Rationale: "Why.", IdempotencyKey: uuid.NewString(), Action: "test.manual", Title: "T", Payload: json.RawMessage(`{}`)})
	s.Require().NoError(err)
	for _, statement := range []string{
		`UPDATE mandate.locks SET name = 'persons' WHERE name = 'log'`,
		`DELETE FROM mandate.locks WHERE name = 'log'`,
	} {
		err := db.InTx(t.System, s.W.Pg.App, func(tx pgx.Tx) error {
			_, err := tx.Exec(t.System, statement)
			return err
		})
		s.Require().Error(err, statement)
	}
	s.Require().Equal(1, s.count(`SELECT count(*) FROM mandate.locks WHERE tenant_id = $1 AND name = 'log'`, t.Id))
}

// A role that may read pgmandate's tables, as a host's reporting role might,
// still may not lock a row of mandate.locks: that needs the right to update
// it, which only the application role has.
func (s *PrivilegeSuite) Test_AReadingRoleCannotTakeALock() {
	t := s.W.NewTenant(s.T(), "Acme")
	_, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{Rationale: "Why.", IdempotencyKey: uuid.NewString(), Action: "test.manual", Title: "T", Payload: json.RawMessage(`{}`)})
	s.Require().NoError(err)
	bg := context.Background()
	_, err = s.W.Pg.Owner.Exec(bg, `CREATE ROLE reporting LOGIN PASSWORD 'reporting' BYPASSRLS;
		GRANT USAGE ON SCHEMA mandate TO reporting; GRANT SELECT ON ALL TABLES IN SCHEMA mandate TO reporting`)
	s.Require().NoError(err)
	defer func() {
		_, err := s.W.Pg.Owner.Exec(bg, `REVOKE ALL ON ALL TABLES IN SCHEMA mandate FROM reporting; REVOKE USAGE ON SCHEMA mandate FROM reporting; DROP ROLE reporting`)
		s.Require().NoError(err)
	}()
	reportingUrl, err := url.Parse(s.W.Pg.OwnerUrl)
	s.Require().NoError(err)
	reportingUrl.User = url.UserPassword("reporting", "reporting")
	reporting, err := pgx.Connect(bg, reportingUrl.String())
	s.Require().NoError(err)
	defer reporting.Close(bg) //nolint:errcheck
	var rows int
	s.Require().NoError(reporting.QueryRow(bg, `SELECT count(*) FROM mandate.locks WHERE tenant_id = $1`, t.Id).Scan(&rows))
	s.Require().Positive(rows, "it reads the lock rows")
	_, err = reporting.Exec(bg, `SELECT 1 FROM mandate.locks WHERE tenant_id = $1 FOR NO KEY UPDATE`, t.Id)
	s.Require().ErrorContains(err, "permission denied", "and still may not lock one")
}
