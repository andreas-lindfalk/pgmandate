package agents_test

import (
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/modules/agents"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

// An agent that only proposes in a dry run, as in an evaluation: set by an
// owner when the agent is registered or with its mode, and written to the
// log.
type OnlyProposesSuite struct {
	IntegrationSuite
}

func TestOnlyProposesSuite(t *testing.T) {
	suite.Run(t, new(OnlyProposesSuite))
}

func ptr(b bool) *bool { return &b }

func (s *OnlyProposesSuite) Test_AnOwnerSetsAnAgentToOnlyPropose() {
	t := s.W.NewTenant(s.T(), "Acme")
	evaluator, err := s.W.Kernel.Agents.CreateWith(t.Owner, agents.NewAgent{Name: "evaluator", OnlyProposes: true})
	s.Require().NoError(err)
	s.Require().Equal(agents.ModeDryRun, evaluator.Mode, "an empty mode is a dry run")
	s.Require().True(evaluator.OnlyProposes)
	read, err := s.W.Kernel.Agents.Get(t.Owner, evaluator.Id)
	s.Require().NoError(err)
	s.Require().True(read.OnlyProposes)

	plain, err := s.W.Kernel.Agents.Create(t.Owner, "plain", "", "")
	s.Require().NoError(err)
	s.Require().False(plain.OnlyProposes, "an agent acts itself in a dry run unless an owner says otherwise")

	// Changed with the mode; SetMode alone keeps it.
	changed, err := s.W.Kernel.Agents.SetModeWith(t.Owner, plain.Id, agents.ModeDryRun, ptr(true))
	s.Require().NoError(err)
	s.Require().True(changed.OnlyProposes)
	live, err := s.W.Kernel.Agents.SetMode(t.Owner, plain.Id, agents.ModeLive)
	s.Require().NoError(err)
	s.Require().True(live.OnlyProposes, "kept for when the agent is put in dry run again")
	_, err = s.W.Kernel.Agents.SetModeWith(t.Owner, plain.Id, agents.ModeLive, nil)
	s.Require().NoError(err)
	s.Require().Equal([]string{"agent.created", "agent.mode_changed", "agent.mode_changed"}, s.eventTypes(t.Owner, plain.Id), "nothing changed, nothing logged")

	// Turned on for a live agent it would do nothing, so it is refused, at
	// registration and with the mode; turning it off is not.
	_, err = s.W.Kernel.Agents.SetModeWith(t.Owner, plain.Id, agents.ModeLive, ptr(true))
	s.code(err, fault.InvalidArgument)
	_, err = s.W.Kernel.Agents.CreateWith(t.Owner, agents.NewAgent{Name: "live-one", Mode: agents.ModeLive, OnlyProposes: true})
	s.code(err, fault.InvalidArgument)
	cleared, err := s.W.Kernel.Agents.SetModeWith(t.Owner, plain.Id, agents.ModeLive, ptr(false))
	s.Require().NoError(err)
	s.Require().False(cleared.OnlyProposes)
	_, err = s.W.Kernel.Agents.SetModeWith(t.Owner, plain.Id, agents.ModeDryRun, ptr(true))
	s.Require().NoError(err)

	// The log says what was set.
	var list []events.Stored
	s.Require().NoError(db.InTx(t.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
		var err error
		list, err = events.List(t.Owner, tx, &plain.Id, 0)
		return err
	}))
	var first map[string]any
	s.Require().NoError(json.Unmarshal(list[1].Payload, &first))
	s.Require().Equal(map[string]any{"from": "dry_run", "to": "dry_run", "onlyProposes": true}, first)
	var created map[string]any
	s.Require().NoError(json.Unmarshal(list[0].Payload, &created))
	s.Require().Equal(false, created["onlyProposes"])

	// Only an owner.
	_, err = s.W.Kernel.Agents.SetModeWith(t.Reviewer, plain.Id, agents.ModeDryRun, ptr(false))
	s.code(err, fault.PermissionDenied)
	s.refused(t.Reviewer, `UPDATE mandate.agents SET only_proposes = false WHERE id = $1`, plain.Id)
	_, err = s.W.Kernel.Agents.CreateWith(t.Reviewer, agents.NewAgent{Name: "x", OnlyProposes: true})
	s.code(err, fault.PermissionDenied)

	// Past the service, an owner may change it on an agent that is not
	// revoked, as the mode; never on a revoked one.
	s.Require().NoError(s.exec(t.Owner, `UPDATE mandate.agents SET only_proposes = false WHERE id = $1`, plain.Id))
	s.Require().NoError(s.W.Kernel.Agents.Revoke(t.Owner, plain.Id))
	s.refused(t.Owner, `UPDATE mandate.agents SET only_proposes = true WHERE id = $1`, plain.Id)
}
