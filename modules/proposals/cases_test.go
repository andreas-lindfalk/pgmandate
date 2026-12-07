package proposals_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/actor"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

// A case reference: the agent's name for the request a proposal answers,
// the same in every attempt at it (docs/design-try-second-round.md, 1).
type CaseSuite struct {
	IntegrationSuite
}

func TestCaseSuite(t *testing.T) {
	suite.Run(t, new(CaseSuite))
}

func caseInput(key, action, caseRef string) proposals.Input {
	return proposals.Input{
		Action: action, Title: "Refund", Payload: json.RawMessage(`{"order":"O-1"}`), IdempotencyKey: key,
		Rationale: "The order arrived damaged.", CaseRef: caseRef,
	}
}

func (s *CaseSuite) propose(ctx context.Context, input proposals.Input) proposals.Proposal {
	s.T().Helper()
	p, created, err := s.W.Kernel.Proposals.Propose(ctx, input)
	s.Require().NoError(err)
	s.Require().True(created)
	return p
}

func (s *CaseSuite) recordNone(ctx context.Context, key, caseRef string) proposals.Proposal {
	s.T().Helper()
	input := noAction(key, "test.low", "no_change_needed")
	input.CaseRef = caseRef
	p, created, err := s.W.Kernel.Proposals.RecordNoAction(ctx, input)
	s.Require().NoError(err)
	s.Require().True(created)
	return p
}

func (s *CaseSuite) Test_ACaseIsKeptAsTheAgentNamedItAndLoggedByDigest() {
	t := s.W.NewTenant(s.T(), "Acme")
	dry := s.W.DryRunAgent(s.T(), t)

	p := s.propose(actor.WithRun(t.Agent, "run-1"), caseInput("run-1:1", "test.low", "ticket:48211"))
	s.Require().Equal("ticket:48211", p.CaseRef)
	s.Require().Equal("run-1", p.RunId)
	read, err := s.W.Kernel.Proposals.Get(t.Owner, p.Id)
	s.Require().NoError(err)
	s.Require().Equal("ticket:48211", read.CaseRef)

	// The log names it by digest, never in clear: it names someone else's
	// request.
	digest, err := events.Digest("ticket:48211")
	s.Require().NoError(err)
	logged := s.lastEvent(t.Owner, p.Id, "proposal.created")
	s.Require().Equal(digest, logged["caseRefSha256"])
	s.Require().NotContains(logged, "caseRef")
	raw, err := json.Marshal(logged)
	s.Require().NoError(err)
	s.Require().NotContains(string(raw), "48211")

	// A record of no action names its case the same way.
	none := s.recordNone(dry.Agent, "run-1:2", "ticket:48211")
	s.Require().Equal("ticket:48211", none.CaseRef)
	s.Require().Equal(digest, s.lastEvent(t.Owner, none.Id, "proposal.no_action")["caseRefSha256"])

	// Without one, nothing is said of it.
	plain := s.propose(t.Agent, caseInput("run-1:3", "test.low", ""))
	s.Require().Empty(plain.CaseRef)
	s.Require().NotContains(s.lastEvent(t.Owner, plain.Id, "proposal.created"), "caseRefSha256")
	s.verifyChain(t.Owner)
}

// The case is part of what an idempotency key names, as as_of is: the
// same key for another case is another request.
func (s *CaseSuite) Test_TheKeyNamesTheCaseToo() {
	t := s.W.NewTenant(s.T(), "Acme")
	first := s.propose(t.Agent, caseInput("run-1:1", "test.low", "ticket:1"))

	again, created, err := s.W.Kernel.Proposals.Propose(t.Agent, caseInput("run-1:1", "test.low", "ticket:1"))
	s.Require().NoError(err)
	s.Require().False(created)
	s.Require().Equal(first.Id, again.Id)

	_, _, err = s.W.Kernel.Proposals.Propose(t.Agent, caseInput("run-1:1", "test.low", "ticket:2"))
	s.code(err, fault.Conflict)
	s.Require().ErrorContains(err, "case_ref")
	_, _, err = s.W.Kernel.Proposals.Propose(t.Agent, caseInput("run-1:1", "test.low", ""))
	s.code(err, fault.Conflict)

	// A key first used without a case, as a server older than cases
	// stores every proposal (its hash is the one before cases, which
	// cases_unit_test.go holds): the retry that names a case gets the first
	// proposal back, which keeps no case. Nothing is done twice.
	plain := s.propose(t.Agent, caseInput("run-1:2", "test.low", ""))
	again, created, err = s.W.Kernel.Proposals.Propose(t.Agent, caseInput("run-1:2", "test.low", "ticket:1"))
	s.Require().NoError(err)
	s.Require().False(created, "a repeat")
	s.Require().Equal(plain.Id, again.Id)
	s.Require().Empty(again.CaseRef, "the proposal keeps what it was stored with")
	// The other way during a deploy: a proposal stored with its case has
	// the hash of the same request without it, which is what a server
	// older than cases computes for the retry it takes, and so it answers
	// with the first proposal too.
	var withCase, without []byte
	s.Require().NoError(s.W.Pg.Owner.QueryRow(context.Background(), `SELECT request_hash FROM mandate.proposals WHERE id = $1`, first.Id).Scan(&withCase))
	s.Require().NoError(s.W.Pg.Owner.QueryRow(context.Background(), `SELECT request_hash FROM mandate.proposals WHERE id = $1`, plain.Id).Scan(&without))
	s.Require().Equal(without, withCase)
	// Only what the case leaves the same: another payload is another
	// request, case or not.
	other := caseInput("run-1:2", "test.low", "ticket:1")
	other.Payload = json.RawMessage(`{"order":"O-2"}`)
	_, _, err = s.W.Kernel.Proposals.Propose(t.Agent, other)
	s.code(err, fault.Conflict)

	// A record of no action likewise.
	dry := s.W.DryRunAgent(s.T(), t)
	s.recordNone(dry.Agent, "run-2:1", "ticket:1")
	input := noAction("run-2:1", "test.low", "no_change_needed")
	input.CaseRef = "ticket:1"
	repeat, created, err := s.W.Kernel.Proposals.RecordNoAction(dry.Agent, input)
	s.Require().NoError(err)
	s.Require().False(created)
	s.Require().Equal("ticket:1", repeat.CaseRef)
	input.CaseRef = "ticket:2"
	_, _, err = s.W.Kernel.Proposals.RecordNoAction(dry.Agent, input)
	s.code(err, fault.Conflict)
	input.CaseRef = ""
	_, _, err = s.W.Kernel.Proposals.RecordNoAction(dry.Agent, input)
	// A record made with a case is never the answer to a request without it.
	s.code(err, fault.Conflict)
	plainNone := s.recordNone(dry.Agent, "run-2:2", "")
	input = noAction("run-2:2", "test.low", "no_change_needed")
	input.CaseRef = "ticket:1"
	repeat, created, err = s.W.Kernel.Proposals.RecordNoAction(dry.Agent, input)
	s.Require().NoError(err)
	s.Require().False(created)
	s.Require().Equal(plainNone.Id, repeat.Id)
	s.Require().Empty(repeat.CaseRef)
}

func (s *CaseSuite) Test_ACaseReferenceHasARunIdsForm() {
	t := s.W.NewTenant(s.T(), "Acme")
	dry := s.W.DryRunAgent(s.T(), t)
	for _, bad := range []string{"ticket 1", "ticket/1", "#1", "tíck", strings.Repeat("a", 101), "a\n"} {
		_, _, err := s.W.Kernel.Proposals.Propose(t.Agent, caseInput("run-1:"+uuid.NewString(), "test.low", bad))
		s.code(err, fault.InvalidArgument)
		s.Require().ErrorContains(err, "case reference")

		input := noAction("run-1:"+uuid.NewString(), "test.low", "other")
		input.CaseRef = bad
		_, _, err = s.W.Kernel.Proposals.RecordNoAction(dry.Agent, input)
		s.code(err, fault.InvalidArgument)

		// A filter by a case no proposal can have is a mistake, not an
		// empty case.
		_, err = s.W.Kernel.Proposals.List(t.Owner, proposals.Filter{CaseRef: bad})
		s.code(err, fault.InvalidArgument)
		_, err = s.W.Kernel.Proposals.CountBy(t.Owner, proposals.Filter{CaseRef: bad})
		s.code(err, fault.InvalidArgument)
		_, _, err = s.W.Kernel.Proposals.Attempts(t.Owner, t.AgentId, bad)
		s.code(err, fault.InvalidArgument)
	}
	_, _, err := s.W.Kernel.Proposals.Attempts(t.Owner, t.AgentId, "")
	s.code(err, fault.InvalidArgument)

	// The longest and the widest it may be.
	for _, good := range []string{strings.Repeat("a", 100), "A-z_0.9:x"} {
		s.Require().Equal(good, s.propose(t.Agent, caseInput("run-1:"+uuid.NewString(), "test.low", good)).CaseRef)
	}
	var stored int
	s.Require().NoError(db.InTx(t.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
		return tx.QueryRow(t.Owner, `SELECT count(*) FROM mandate.proposals`).Scan(&stored)
	}))
	s.Require().Equal(2, stored, "nothing refused was stored")
}

// The database holds the form on insert and keeps a case reference from
// ever changing, past the service.
func (s *CaseSuite) Test_TheDatabaseHoldsTheCaseReference() {
	t := s.W.NewTenant(s.T(), "Acme")
	insert := `INSERT INTO mandate.proposals (id, tenant_id, agent_id, action, risk, title, payload, idempotency_key, request_hash, rationale, case_ref)
		VALUES ($1, $2, $3, 'test.low', 'low', 'x', '{}', $4, decode(repeat('ab', 32), 'hex'), 'Why.', $5)`
	for _, bad := range []string{"", "ticket 1", strings.Repeat("a", 101), "a\n"} {
		s.invalid(t.Agent, insert, uuid.New(), t.Id, t.AgentId, uuid.NewString(), bad)
	}
	s.Require().NoError(s.exec(t.Agent, insert, uuid.New(), t.Id, t.AgentId, uuid.NewString(), "ticket:1"))

	named := s.propose(t.Agent, caseInput("run-1:1", "test.low", "ticket:1"))
	unnamed := s.propose(t.Agent, caseInput("run-1:2", "test.low", ""))
	for _, ctx := range []context.Context{t.Owner, t.Agent, t.System} {
		for _, change := range []struct {
			statement string
			id        uuid.UUID
		}{
			{`UPDATE mandate.proposals SET case_ref = 'ticket:2' WHERE id = $1`, named.Id},
			{`UPDATE mandate.proposals SET case_ref = NULL WHERE id = $1`, named.Id},
			{`UPDATE mandate.proposals SET case_ref = 'ticket:2' WHERE id = $1`, unnamed.Id},
		} {
			s.refused(ctx, change.statement, change.id)
			s.Require().ErrorContains(s.exec(ctx, change.statement, change.id), "case reference never changes", "refused by its own rule")
		}
	}
	// The rule is asked only when a statement names the column, which is
	// the only way to change it: not at every change of a proposal's status.
	var definition string
	s.Require().NoError(s.W.Pg.Owner.QueryRow(context.Background(),
		`SELECT pg_get_triggerdef(oid) FROM pg_trigger WHERE tgname = 'proposals_case_ref'`).Scan(&definition))
	s.Require().Contains(definition, "BEFORE INSERT OR UPDATE OF case_ref ON mandate.proposals")
	// What may change still does: a decision keeps the case.
	_, err := s.W.Kernel.Proposals.Reject(t.Owner, named.Id, "No.")
	s.Require().NoError(err)
	read, err := s.W.Kernel.Proposals.Get(t.Owner, named.Id)
	s.Require().NoError(err)
	s.Require().Equal("ticket:1", read.CaseRef)
}

// An attempt is what one run made for one case; the latest is the one with
// the proposal made last. Records of no action are attempts too, a
// proposal without a run id is an attempt of its own, and cases are per
// agent.
func (s *CaseSuite) Test_AttemptsAtACase() {
	t := s.W.NewTenant(s.T(), "Acme")
	dry := s.W.DryRunAgent(s.T(), t)
	run1, run2 := actor.WithRun(dry.Agent, "run-1"), actor.WithRun(dry.Agent, "run-2")

	// Run 1 answers case X with two proposals, and case Y with one.
	x1 := s.propose(run1, caseInput("run-1:x1", "test.low", "X"))
	x2 := s.propose(run1, caseInput("run-1:x2", "test.medium", "X"))
	y1 := s.propose(run1, caseInput("run-1:y1", "test.low", "Y"))
	// Run 2 answers X again, and decides Y needs nothing.
	x3 := s.propose(run2, caseInput("run-2:x1", "test.low", "X"))
	x4 := s.propose(run2, caseInput("run-2:x2", "test.medium", "X"))
	y2 := s.recordNone(run2, "run-2:y1", "Y")
	// Without a run id, each proposal is an attempt of its own.
	z1 := s.propose(dry.Agent, caseInput("z1", "test.low", "Z"))
	z2 := s.propose(dry.Agent, caseInput("z2", "test.low", "Z"))
	// Another agent answering X does other work, and sets nothing aside.
	other := s.propose(actor.WithRun(t.Agent, "run-9"), caseInput("run-9:x", "test.low", "X"))
	// No case: never an attempt at one.
	plain := s.propose(run1, caseInput("run-1:plain", "test.low", ""))

	attempts, more, err := s.W.Kernel.Proposals.Attempts(t.Owner, dry.Id, "X")
	s.Require().NoError(err)
	s.Require().False(more)
	s.Require().Equal([]uuid.UUID{x4.Id, x3.Id, x2.Id, x1.Id}, attemptIds(attempts), "the agent's own, newest first")
	s.Require().Equal([]bool{false, false, true, true}, earlierFlags(attempts), "both of the latest run's are its attempt")

	attempts, _, err = s.W.Kernel.Proposals.Attempts(t.Owner, dry.Id, "Y")
	s.Require().NoError(err)
	s.Require().Equal([]uuid.UUID{y2.Id, y1.Id}, attemptIds(attempts), "a record of no action among them")
	s.Require().Equal([]bool{false, true}, earlierFlags(attempts), "the record is the latest attempt")

	attempts, _, err = s.W.Kernel.Proposals.Attempts(t.Owner, dry.Id, "Z")
	s.Require().NoError(err)
	s.Require().Equal([]bool{false, true}, earlierFlags(attempts))

	attempts, _, err = s.W.Kernel.Proposals.Attempts(t.Owner, t.AgentId, "X")
	s.Require().NoError(err)
	s.Require().Equal([]uuid.UUID{other.Id}, attemptIds(attempts))
	s.Require().Equal([]bool{false}, earlierFlags(attempts), "the other agent's latest")

	earlier, err := s.W.Kernel.Proposals.EarlierAttempts(t.Owner, []proposals.Proposal{x1, x2, x3, x4, y1, y2, z1, z2, other, plain})
	s.Require().NoError(err)
	s.Require().Equal(map[uuid.UUID]uuid.UUID{x1.Id: x4.Id, x2.Id: x4.Id, y1.Id: y2.Id, z1.Id: z2.Id}, earlier,
		"each earlier attempt with the newest proposal at its case, the agent's own")

	// The filters: the agent's proposals of one case, and its records.
	list, err := s.W.Kernel.Proposals.List(t.Owner, proposals.Filter{AgentId: &dry.Id, CaseRef: "X"})
	s.Require().NoError(err)
	s.Require().Equal([]uuid.UUID{x4.Id, x3.Id, x2.Id, x1.Id}, proposalIds(list))
	count, err := s.W.Kernel.Proposals.CountBy(t.Owner, proposals.Filter{CaseRef: "X"})
	s.Require().NoError(err)
	s.Require().EqualValues(5, count, "every agent's")
	list, err = s.W.Kernel.Proposals.List(t.Owner, proposals.Filter{CaseRef: "Y", NoActions: true})
	s.Require().NoError(err)
	s.Require().Equal([]uuid.UUID{y2.Id}, proposalIds(list))
	list, err = s.W.Kernel.Proposals.List(t.Owner, proposals.Filter{CaseRef: "nothing"})
	s.Require().NoError(err)
	s.Require().Empty(list)

	// Another tenant reads none of it.
	elsewhere := s.W.NewTenant(s.T(), "Other")
	attempts, _, err = s.W.Kernel.Proposals.Attempts(elsewhere.Owner, dry.Id, "X")
	s.Require().NoError(err)
	s.Require().Empty(attempts)
	earlier, err = s.W.Kernel.Proposals.EarlierAttempts(elsewhere.Owner, []proposals.Proposal{x1})
	s.Require().NoError(err)
	s.Require().Empty(earlier)
	count, err = s.W.Kernel.Proposals.CountBy(elsewhere.Owner, proposals.Filter{CaseRef: "X"})
	s.Require().NoError(err)
	s.Require().Zero(count)
}

// Two runs answering one case at the same time, interleaved: each proposal
// with a proposal of another run after it is earlier, so only the run that
// ended last keeps any.
func (s *CaseSuite) Test_InterleavedRunsKeepTheProposalsAfterWhichNoOtherRunCame() {
	t := s.W.NewTenant(s.T(), "Acme")
	runA, runB := actor.WithRun(t.Agent, "run-a"), actor.WithRun(t.Agent, "run-b")
	a1 := s.propose(runA, caseInput("a1", "test.manual", "X"))
	b1 := s.propose(runB, caseInput("b1", "test.manual", "X"))
	a2 := s.propose(runA, caseInput("a2", "test.manual", "X"))
	a3 := s.propose(runA, caseInput("a3", "test.manual", "X"))

	attempts, _, err := s.W.Kernel.Proposals.Attempts(t.Owner, t.AgentId, "X")
	s.Require().NoError(err)
	s.Require().Equal([]uuid.UUID{a3.Id, a2.Id, b1.Id, a1.Id}, attemptIds(attempts))
	s.Require().Equal([]bool{false, false, true, true}, earlierFlags(attempts))
}

// The attempts at a case are summaries, read with the columns that tell
// them apart and say what became of them: a proposal's page reads them
// every few seconds while it is open, and each one's own page has the rest.
func (s *CaseSuite) Test_TheAttemptsAtACaseAreSummaries() {
	t := s.W.NewTenant(s.T(), "Acme")
	first := s.propose(actor.WithRun(t.Agent, "run-1"), caseInput("run-1:1", "test.manual", "X"))
	_, err := s.W.Kernel.Proposals.Approve(t.Reviewer, first.Id, proposals.Decision{
		Payload: json.RawMessage(`{"order":"O-2"}`), Reason: "wrong_amount",
	})
	s.Require().NoError(err)
	second := s.propose(actor.WithRun(t.Agent, "run-2"), caseInput("run-2:1", "test.manual", "X"))

	attempts, _, err := s.W.Kernel.Proposals.Attempts(t.Owner, t.AgentId, "X")
	s.Require().NoError(err)
	s.Require().Equal([]uuid.UUID{second.Id, first.Id}, attemptIds(attempts))
	for _, a := range attempts {
		s.Require().Empty(a.Proposal.Payload, "the payload is on its own page")
		s.Require().Empty(a.Proposal.ProposedPayload)
		s.Require().Empty(a.Proposal.Rationale)
		s.Require().Empty(a.Proposal.IdempotencyKey)
		s.Require().Equal("X", a.Proposal.CaseRef)
		s.Require().Equal("test.manual", a.Proposal.Action)
		s.Require().Equal(proposals.KindAction, a.Proposal.Kind)
		s.Require().NotNil(a.Proposal.Flags)
		s.Require().False(a.Proposal.PastDeadline)
	}
	decided := attempts[1].Proposal
	s.Require().Equal("run-1", decided.RunId)
	s.Require().Equal(proposals.StatusApproved, decided.Status)
	s.Require().True(decided.Edited, "what became of it")
	s.Require().NotNil(decided.DecidedAt)
	s.Require().Equal(first.CreatedAt, decided.CreatedAt)
	waiting := attempts[0].Proposal
	s.Require().Equal(proposals.StatusPending, waiting.Status)
	s.Require().Nil(waiting.DecidedAt)
	s.Require().Equal(second.ExpiresAt, waiting.ExpiresAt, "so one past its deadline shows as expired")
}

// The case index serves the question of a later attempt, and the inbox
// narrowed to a case with no agent named, rather than reading every
// proposal of the tenant until a page of the case is found.
func (s *CaseSuite) Test_TheCaseIndexServesACaseWithOrWithoutItsAgent() {
	t := s.W.NewTenant(s.T(), "Acme")
	s.propose(actor.WithRun(t.Agent, "run-1"), caseInput("run-1:1", "test.manual", "X"))
	plan := func(query string, args ...any) string {
		s.T().Helper()
		var lines []string
		s.Require().NoError(db.InTx(t.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
			// A test's table is so small that reading it all would be
			// cheapest; the plan in question is the one for a large table.
			if _, err := tx.Exec(t.Owner, `SET LOCAL enable_seqscan = off`); err != nil {
				return err
			}
			rows, err := tx.Query(t.Owner, "EXPLAIN "+query, args...)
			if err != nil {
				return err
			}
			lines, err = pgx.CollectRows(rows, pgx.RowTo[string])
			return err
		}))
		return strings.Join(lines, "\n")
	}
	// The count the inbox makes of a list narrowed to a case, on every page.
	byCase := plan(`SELECT count(*) FROM mandate.proposals WHERE case_ref = $1`, "X")
	s.Require().Contains(byCase, "proposals_case_idx", byCase)
	s.Require().Regexp(`Index Cond: .*case_ref = `, byCase)
	later := plan(`SELECT 1 FROM mandate.proposals q WHERE q.tenant_id = $1 AND q.agent_id = $2 AND q.case_ref = $3
		AND (q.created_at, q.id) > ($4, $5) LIMIT 1`, t.Id, t.AgentId, "X", time.Unix(0, 0), uuid.Nil)
	s.Require().Contains(later, "proposals_case_idx", later)
	s.Require().Regexp(`Index Cond: .*agent_id = .*case_ref = |Index Cond: .*case_ref = .*agent_id = `, later)
}

// The database's own answer, with the end of a window: a later attempt
// made at or after it does not count, so a try over a window keeps the
// latest attempt within it (step 2 reads it so).
func (s *CaseSuite) Test_ALaterAttemptCountsOnlyBeforeTheWindowsEnd() {
	t := s.W.NewTenant(s.T(), "Acme")
	first := s.propose(actor.WithRun(t.Agent, "run-1"), caseInput("run-1:1", "test.manual", "X"))
	second := s.propose(actor.WithRun(t.Agent, "run-2"), caseInput("run-2:1", "test.manual", "X"))
	s.Require().True(second.Id != first.Id)

	later := func(id uuid.UUID, until *time.Time) bool {
		s.T().Helper()
		var answer bool
		s.Require().NoError(db.InTx(t.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
			return tx.QueryRow(t.Owner, `SELECT mandate.has_later_attempt(tenant_id, agent_id, case_ref, run_id, created_at, id, $2)
				FROM mandate.proposals WHERE id = $1`, id, until).Scan(&answer)
		}))
		return answer
	}
	var secondAt time.Time
	s.Require().NoError(db.InTx(t.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
		return tx.QueryRow(t.Owner, `SELECT created_at FROM mandate.proposals WHERE id = $1`, second.Id).Scan(&secondAt)
	}))
	s.Require().True(later(first.Id, nil))
	s.Require().False(later(second.Id, nil))
	s.Require().True(later(first.Id, new(secondAt.Add(time.Microsecond))), "made before the end")
	s.Require().False(later(first.Id, &secondAt), "made at the end: outside the window")
}

// An agent's attempts at one case are read at most 50 at a time.
func (s *CaseSuite) Test_AttemptsAreReadAtMostFiftyAtATime() {
	t := s.W.NewTenant(s.T(), "Acme")
	_, err := s.W.Kernel.Agents.SetLimits(t.Owner, t.AgentId, 1000, 10000)
	s.Require().NoError(err)
	var last proposals.Proposal
	for i := range proposals.MaxCaseAttempts + 1 {
		last = s.propose(t.Agent, caseInput("k"+strings.Repeat("x", i), "test.manual", "X"))
	}
	attempts, more, err := s.W.Kernel.Proposals.Attempts(t.Owner, t.AgentId, "X")
	s.Require().NoError(err)
	s.Require().True(more)
	s.Require().Len(attempts, proposals.MaxCaseAttempts)
	s.Require().Equal(last.Id, attempts[0].Proposal.Id, "the newest")
}

// The export carries the case, and whether a later attempt at it exists,
// so an evaluation can keep the latest attempt of each case.
func (s *CaseSuite) Test_TheExportCarriesTheCaseAndItsEarlierAttempts() {
	t := s.W.NewTenant(s.T(), "Acme")
	dry := s.W.DryRunAgent(s.T(), t)
	first := s.propose(actor.WithRun(dry.Agent, "run-1"), caseInput("run-1:1", "test.low", "ticket:7"))
	latest := s.recordNone(actor.WithRun(dry.Agent, "run-2"), "run-2:1", "ticket:7")
	plain := s.propose(dry.Agent, caseInput("plain", "test.low", ""))

	exported, err := s.W.Kernel.ExportDecisions(t.Owner, pgmandate.ExportOptions{DryRuns: proposals.DryRunsAll, NoActions: true})
	s.Require().NoError(err)
	byId := map[uuid.UUID]proposals.Exported{}
	for _, e := range exported {
		byId[e.ProposalId] = e
	}
	s.Require().Equal("ticket:7", byId[first.Id].CaseRef)
	s.Require().True(byId[first.Id].EarlierAttempt)
	s.Require().Equal(&latest.Id, byId[first.Id].LatestAttempt, "the attempt that made it earlier")
	s.Require().Equal("ticket:7", byId[latest.Id].CaseRef)
	s.Require().False(byId[latest.Id].EarlierAttempt)
	s.Require().Nil(byId[latest.Id].LatestAttempt)
	s.Require().Empty(byId[plain.Id].CaseRef)

	line, err := json.Marshal(byId[first.Id])
	s.Require().NoError(err)
	s.Require().Contains(string(line), `"caseRef":"ticket:7"`)
	s.Require().Contains(string(line), `"earlierAttempt":true`)
	s.Require().Contains(string(line), `"latestAttempt":"`+latest.Id.String()+`"`)
	line, err = json.Marshal(byId[plain.Id])
	s.Require().NoError(err)
	s.Require().NotContains(string(line), "caseRef", "left out when there is none")
	s.Require().NotContains(string(line), "earlierAttempt")
	s.Require().NotContains(string(line), "latestAttempt")

	// An export without records of no action still says the first was
	// tried again, and names the record it does not hold, so a reader
	// keeping the latest attempt per case does not lose the case unseen.
	exported, err = s.W.Kernel.ExportDecisions(t.Owner, pgmandate.ExportOptions{DryRuns: proposals.DryRunsAll})
	s.Require().NoError(err)
	s.Require().Len(exported, 2)
	for _, e := range exported {
		s.Require().NotEqual(latest.Id, e.ProposalId)
		if e.ProposalId == first.Id {
			s.Require().Equal(&latest.Id, e.LatestAttempt)
		}
	}
}

func attemptIds(attempts []proposals.Attempt) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(attempts))
	for _, a := range attempts {
		ids = append(ids, a.Proposal.Id)
	}
	return ids
}

func earlierFlags(attempts []proposals.Attempt) []bool {
	flags := make([]bool, 0, len(attempts))
	for _, a := range attempts {
		flags = append(flags, a.EarlierAttempt)
	}
	return flags
}

func proposalIds(list []proposals.Proposal) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(list))
	for _, p := range list {
		ids = append(ids, p.Id)
	}
	return ids
}
