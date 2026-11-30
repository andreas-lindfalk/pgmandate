package proposals_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/internal/testfix"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

// An action defined before it is connected (connector none): only a dry run
// proposes it, its dry runs are judged as any other, and nothing live of it
// is approved or carried out, by the service or the database
// (docs/design-reviewing.md).
type NotConnectedSuite struct {
	IntegrationSuite
}

func TestNotConnectedSuite(t *testing.T) {
	suite.Run(t, new(NotConnectedSuite))
}

func notConnected(key string) actions.Input {
	return actions.Input{Key: key, Description: "Restore an item", Risk: mandates.RiskLow, MayExecute: true,
		Schema: json.RawMessage(`{"type":"object"}`), Connector: actions.ConnectorNone}
}

func (s *NotConnectedSuite) proposeTo(ctx context.Context, action string) (proposals.Proposal, error) {
	p, _, err := s.W.Kernel.Proposals.Propose(ctx, proposals.Input{Rationale: "Why.", IdempotencyKey: uuid.NewString(), Action: action, Title: "T", Payload: json.RawMessage(`{"item":"a"}`)})
	return p, err
}

func (s *NotConnectedSuite) status(t testfix.Tenant, id uuid.UUID) string {
	s.T().Helper()
	p, err := s.W.Kernel.Proposals.Get(t.Owner, id)
	s.Require().NoError(err)
	return p.Status
}

func (s *NotConnectedSuite) Test_AnOwnerDefinesAnActionBeforeItIsConnected() {
	t := s.W.NewTenant(s.T(), "Acme")
	defined, err := s.W.Kernel.Actions.Define(t.Owner, notConnected("items.restore"))
	s.Require().NoError(err)
	s.Require().Equal(actions.ConnectorNone, defined.ConnectorKind)
	s.Require().Empty(defined.ConnectorUrl)
	s.Require().Empty(defined.ConnectorAudience, "nothing is delivered, so there is no audience")

	withUrl := notConnected("items.restore")
	withUrl.Url = "https://shop.example/hooks"
	_, err = s.W.Kernel.Actions.Define(t.Owner, withUrl)
	s.code(err, fault.InvalidArgument)
	high := notConnected("items.restore")
	high.Risk = mandates.RiskHigh
	_, err = s.W.Kernel.Actions.Define(t.Owner, high)
	s.code(err, fault.InvalidArgument)
	high.MayExecute = false
	_, err = s.W.Kernel.Actions.Define(t.Owner, high)
	s.Require().NoError(err, "a high risk action a person always decides may be defined before it is connected")

	// Agents see it, and are told what it is.
	listed, err := s.W.Kernel.ListActions(t.Agent)
	s.Require().NoError(err)
	found := false
	for _, a := range listed {
		if a.Key == "items.restore" {
			found = true
			s.Require().True(a.NotConnected)
			s.Require().False(a.Applicable())
		}
	}
	s.Require().True(found, "an action not connected is listed for agents, so a dry run can propose it")
}

func (s *NotConnectedSuite) Test_OnlyADryRunProposesItAndAMandateJudgesIt() {
	t := s.W.NewTenant(s.T(), "Acme")
	_, err := s.W.Kernel.Actions.Define(t.Owner, notConnected("items.restore"))
	s.Require().NoError(err)
	dry := s.W.DryRunAgent(s.T(), t)
	_, err = s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{Actions: []string{"items.*"}, MaxRisk: mandates.RiskLow, BudgetCount: 5, PolicyRef: "P", Days: 30})
	s.Require().NoError(err)

	_, err = s.proposeTo(t.Agent, "items.restore")
	s.code(err, fault.InvalidArgument)
	s.Require().ErrorContains(err, "not connected yet")

	p, err := s.proposeTo(dry.Agent, "items.restore")
	s.Require().NoError(err)
	s.Require().True(p.DryRun)
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, p.Id))
	s.Require().Equal(proposals.StatusWouldAllow, s.status(t, p.Id), "a mandate judges a dry run of it as any other")
	s.Require().NotContains(s.W.Applied(), p.Id)
	_, err = s.W.Kernel.Proposals.RecordVerdict(t.Reviewer, p.Id, proposals.VerdictInput{Verdict: proposals.VerdictApprove})
	s.Require().NoError(err)

	// Past the service: the database refuses a live proposal of it, even one
	// that claims to be a dry run, and a dry run below the action's risk.
	s.refused(t.Agent, `INSERT INTO mandate.proposals (id, tenant_id, agent_id, action, risk, title, payload, idempotency_key, request_hash, rationale, dry_run)
		VALUES (gen_random_uuid(), $1, $2, 'items.restore', 'low', 'x', '{}', 'planted', sha256('planted'), 'Why.', true)`, t.Id, t.AgentId)
	medium := notConnected("items.restore")
	medium.Risk = mandates.RiskMedium
	_, err = s.W.Kernel.Actions.Define(t.Owner, medium)
	s.Require().NoError(err)
	insert := `INSERT INTO mandate.proposals (id, tenant_id, agent_id, action, risk, title, payload, idempotency_key, request_hash, rationale)
		VALUES (gen_random_uuid(), $1, $2, 'items.restore', $3, 'x', '{}', $4::text, sha256(convert_to($4::text, 'UTF8')), 'Why.')`
	s.refused(dry.Agent, insert, t.Id, dry.Id, "low", "below")
	s.Require().NoError(s.exec(dry.Agent, insert, t.Id, dry.Id, "medium", "at"), "a dry run at the action's risk is taken")
}

// A live proposal made while the action was connected waits, once it is not,
// for a person who can only reject it.
func (s *NotConnectedSuite) Test_AWaitingProposalOfAnActionDisconnectedSinceCanOnlyBeRejected() {
	t := s.W.NewTenant(s.T(), "Acme")
	connected := notConnected("items.restore")
	connected.Connector, connected.Url = actions.ConnectorWebhook, "https://shop.example/hooks"
	_, err := s.W.Kernel.Actions.Define(t.Owner, connected)
	s.Require().NoError(err)
	_, err = s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{Actions: []string{"items.*"}, MaxRisk: mandates.RiskLow, BudgetCount: 5, PolicyRef: "P", Days: 30})
	s.Require().NoError(err)
	first, err := s.proposeTo(t.Agent, "items.restore")
	s.Require().NoError(err)
	second, err := s.proposeTo(t.Agent, "items.restore")
	s.Require().NoError(err)
	third, err := s.proposeTo(t.Agent, "items.restore")
	s.Require().NoError(err)
	_, err = s.W.Kernel.Actions.Define(t.Owner, notConnected("items.restore"))
	s.Require().NoError(err)

	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, first.Id))
	s.Require().Equal(proposals.StatusPending, s.status(t, first.Id), "a mandate carries nothing of it out")
	reason, recorded, err := s.W.Kernel.Proposals.SkipReason(t.Owner, first.Id)
	s.Require().NoError(err)
	s.Require().True(recorded)
	s.Require().Equal(proposals.SkipNotConnected, reason)

	action, found, err := s.W.Kernel.Lookup(t.Owner, "items.restore")
	s.Require().NoError(err)
	s.Require().True(found)
	s.Require().Equal(proposals.SkipNotConnected, proposals.WaitReason(action, found, first))
	_, err = s.W.Kernel.Proposals.Approve(t.Reviewer, first.Id, proposals.Decision{})
	s.code(err, fault.FailedPrecondition)
	s.Require().Equal(proposals.StatusPending, s.status(t, first.Id))
	_, err = s.W.Kernel.Proposals.RejectWith(t.Reviewer, first.Id, "not connected", "wrong_action")
	s.Require().NoError(err)

	// Past the service: the database refuses an approval, with its verdict
	// and in one transaction as every other rule wants it, and an execution.
	err = db.InTx(t.Reviewer, s.W.Pg.App, func(tx pgx.Tx) error {
		if _, err := tx.Exec(t.Reviewer, `UPDATE mandate.proposals SET status = 'approved' WHERE id = $1`, second.Id); err != nil {
			return err
		}
		_, err := tx.Exec(t.Reviewer, `INSERT INTO mandate.verdicts (tenant_id, proposal_id, verdict, decided_by) VALUES (mandate.current_tenant(), $1, 'approve', mandate.current_actor())`, second.Id)
		return err
	})
	s.Require().Error(err)
	s.Require().ErrorContains(err, "is not connected yet")
	s.refused(t.System, `UPDATE mandate.proposals SET status = 'executed', execution_basis = '{}' WHERE id = $1`, third.Id)
	s.Require().Equal(proposals.StatusPending, s.status(t, second.Id))

	// Connected again, it is decided as before.
	_, err = s.W.Kernel.Actions.Define(t.Owner, connected)
	s.Require().NoError(err)
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, second.Id))
	s.Require().Equal(proposals.StatusExecuted, s.status(t, second.Id))
}

// Not connected says it all, even for an action a mandate may never allow:
// the agent is not told to wait for an approval that cannot come.
func (s *NotConnectedSuite) Test_NotConnectedComesBeforeEveryOtherReason() {
	t := s.W.NewTenant(s.T(), "Acme")
	manual := notConnected("items.restore")
	manual.Connector, manual.Url, manual.MayExecute = actions.ConnectorWebhook, "https://shop.example/hooks", false
	_, err := s.W.Kernel.Actions.Define(t.Owner, manual)
	s.Require().NoError(err)
	p, err := s.proposeTo(t.Agent, "items.restore")
	s.Require().NoError(err)
	disconnected := notConnected("items.restore")
	disconnected.MayExecute = false
	_, err = s.W.Kernel.Actions.Define(t.Owner, disconnected)
	s.Require().NoError(err)
	action, found, err := s.W.Kernel.Lookup(t.Owner, "items.restore")
	s.Require().NoError(err)
	s.Require().Equal(proposals.SkipNotConnected, proposals.WaitReason(action, found, p))
}

// A reason an execution recorded before the action was disconnected gives
// way to "not connected": the agent and the inbox are not told to wait for
// an approval that cannot come.
func (s *NotConnectedSuite) Test_NotConnectedOverridesAReasonRecordedBefore() {
	t := s.W.NewTenant(s.T(), "Acme")
	connected := notConnected("items.restore")
	connected.Connector, connected.Url = actions.ConnectorWebhook, "https://shop.example/hooks"
	_, err := s.W.Kernel.Actions.Define(t.Owner, connected)
	s.Require().NoError(err)
	p, err := s.proposeTo(t.Agent, "items.restore")
	s.Require().NoError(err)
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, p.Id))
	reasons, err := s.W.Kernel.WaitReasons(t.Owner, []proposals.Proposal{p})
	s.Require().NoError(err)
	s.Require().Equal(mandates.SkipNoMandate, reasons[p.Id], "no mandate, recorded by the execution")

	_, err = s.W.Kernel.Actions.Define(t.Owner, notConnected("items.restore"))
	s.Require().NoError(err)
	reasons, err = s.W.Kernel.WaitReasons(t.Owner, []proposals.Proposal{p})
	s.Require().NoError(err)
	s.Require().Equal(proposals.SkipNotConnected, reasons[p.Id], "without another execution")
}

// Past the service, the database refuses to mark a dry run would allow once
// its action, not connected, is riskier than when it was proposed, as it does
// for a webhook action. The execution here is the system's own, with a basis
// that holds in every other way.
func (s *NotConnectedSuite) Test_TheDatabaseHoldsADryRunToItsActionsRisk() {
	t := s.W.NewTenant(s.T(), "Acme")
	_, err := s.W.Kernel.Actions.Define(t.Owner, notConnected("items.restore"))
	s.Require().NoError(err)
	dry := s.W.DryRunAgent(s.T(), t)
	_, err = s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{AgentId: &dry.Id, Actions: []string{"items.*"}, MaxRisk: mandates.RiskMedium, BudgetCount: 5, PolicyRef: "P", Days: 30})
	s.Require().NoError(err)
	first, err := s.proposeTo(dry.Agent, "items.restore")
	s.Require().NoError(err)
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, first.Id))
	s.Require().Equal(proposals.StatusWouldAllow, s.status(t, first.Id))
	var basis []byte
	s.Require().NoError(db.InTx(t.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
		return tx.QueryRow(t.Owner, `SELECT execution_basis FROM mandate.proposals WHERE id = $1`, first.Id).Scan(&basis)
	}))
	second, err := s.proposeTo(dry.Agent, "items.restore")
	s.Require().NoError(err)
	third, err := s.proposeTo(dry.Agent, "items.restore")
	s.Require().NoError(err)

	allow := func(id uuid.UUID) error {
		return db.InTx(t.System, s.W.Pg.App, func(tx pgx.Tx) error {
			if _, err := tx.Exec(t.System, `SELECT set_config('mandate.executing_proposal', $1, true)`, id.String()); err != nil {
				return err
			}
			_, err := tx.Exec(t.System, `UPDATE mandate.proposals SET status = 'would_allow', execution_basis = $2 WHERE id = $1`, id, basis)
			return err
		})
	}
	s.Require().NoError(allow(second.Id), "the same basis, at the same risk, is taken")

	riskier := notConnected("items.restore")
	riskier.Risk = mandates.RiskMedium
	_, err = s.W.Kernel.Actions.Define(t.Owner, riskier)
	s.Require().NoError(err)
	err = allow(third.Id)
	s.Require().Error(err)
	s.Require().ErrorContains(err, "riskier than when this was proposed")
	s.Require().Equal(proposals.StatusPending, s.status(t, third.Id))
}
