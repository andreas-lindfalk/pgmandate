package pgmandate_test

import (
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/internal/testfix"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

type GrantCheckSuite struct {
	IntegrationSuite
}

func TestGrantCheckSuite(t *testing.T) {
	suite.Run(t, new(GrantCheckSuite))
}

// A grant that would not allow what it seems to is refused, naming each
// problem, unless the owner grants it anyway; and what does not stop it is
// said beside it.
func (s *GrantCheckSuite) Test_AGrantThatWouldAllowNothingIsRefusedUnlessAnyway() {
	t := s.W.NewTenant(s.T(), "Acme")
	// Actions that declare facts, beside the builtin ones that do not: one
	// with a checker, one held to facts only, and one with no checker.
	checker := testfix.NewChecker(s.T(), 1)
	facts := func(key string, factsOnly bool, checked bool) {
		in := actions.Input{Key: key, Description: key, Risk: mandates.RiskLow, MayExecute: true,
			Connector: actions.ConnectorWebhook, Url: "https://shop.example/hooks", Schema: []byte(`{"type":"object","properties":{"order":{"type":"string"},"amount":{"type":"number"}}}`),
			FactsSchema: []byte(`{"type":"object","properties":{"paid":{"type":"number"}}}`), FactsOnly: factsOnly}
		if factsOnly {
			in.ClaimFields = []string{"order"}
		}
		if checked {
			in.CheckUrl, in.FactKeys = checker.Server.URL, []string{checker.Public}
		}
		_, err := s.W.Kernel.Actions.Define(t.Owner, in)
		s.Require().NoError(err)
	}
	facts("orders.refund", false, true)
	facts("orders.credit", true, true)
	facts("orders.void", false, false)
	input := func(actions []string, risk, condition string) mandates.Input {
		return mandates.Input{AgentId: &t.AgentId, Actions: actions, MaxRisk: risk, BudgetCount: 5, PolicyRef: "P", Days: 30, Condition: condition}
	}
	for name, c := range map[string]struct {
		input mandates.Input
		says  string
	}{
		"a pattern that names nothing": {input([]string{"test.low", "tikets.close"}, mandates.RiskLow, ""), "tikets.close names no action of this tenant"},
		"only actions a person decides": {input([]string{"test.manual", "test.high"}, mandates.RiskMedium, ""),
			"it can allow none of the actions it covers: test.high (a person always decides it), test.manual (a person always decides it)"},
		"risk below every action": {input([]string{"test.medium"}, mandates.RiskLow, ""),
			"it can allow none of the actions it covers: test.medium (medium risk, above the mandate's low)"},
		"a condition that needs facts": {input([]string{"orders.void", "test.low"}, mandates.RiskLow, `facts.paid <= 5`),
			"it can allow none of the actions it covers: orders.void (it is decided on facts, and no checker is set up to confirm them), test.low (the condition needs facts, and it declares none)"},
		"facts, and no checker": {input([]string{"orders.void"}, mandates.RiskLow, ""),
			"orders.void (it is decided on facts, and no checker is set up to confirm them)"},
	} {
		_, _, err := s.W.Kernel.GrantChecked(t.Owner, c.input, false)
		s.Require().Equal(fault.FailedPrecondition, fault.CodeOf(err), name)
		s.Require().ErrorContains(err, c.says, name)
		s.Require().ErrorContains(err, "Grant it anyway if that is what you mean", name)
	}
	var notes []string
	var m mandates.Mandate
	// A condition that reads a field an action held to facts only does not
	// let it read is refused by the grant itself, before these checks.
	_, _, err := s.W.Kernel.GrantChecked(t.Owner, input([]string{"orders.credit"}, mandates.RiskLow, `payload.amount <= 5`), false)
	s.Require().Equal(fault.InvalidArgument, fault.CodeOf(err))
	s.Require().ErrorContains(err, "held to facts only")
	_, notes, err = s.W.Kernel.GrantChecked(t.Owner, input([]string{"orders.refund", "test.low"}, mandates.RiskLow, `facts.paid <= 5`), false)
	s.Require().NoError(err, "for the action that declares facts it holds, so the grant does what it seems to")
	s.Require().Equal([]string{"it allows none of test.low (the condition needs facts, and it declares none)"}, notes, "the rest is said beside it")
	listed, err := s.W.Kernel.Mandates.List(t.Owner, true)
	s.Require().NoError(err)
	s.Require().Len(listed, 1, "nothing else was granted")

	// Anyway, it is granted.
	m, notes, err = s.W.Kernel.GrantChecked(t.Owner, input([]string{"test.medium"}, mandates.RiskLow, ""), true)
	s.Require().NoError(err)
	s.Require().Equal([]string{"test.medium"}, m.Actions)
	s.Require().Equal([]string{"it can allow none of the actions it covers: test.medium (medium risk, above the mandate's low)"}, notes, "granted anyway, and still said")

	// A grant that allows something goes ahead, with what to know beside it.
	_, notes, err = s.W.Kernel.GrantChecked(t.Owner, mandates.Input{Actions: []string{"test.*"}, MaxRisk: mandates.RiskLow, BudgetCount: 5, PolicyRef: "P", Days: 30}, false)
	s.Require().NoError(err, "test.* covers actions it cannot allow too, and some it can")
	s.Require().Equal([]string{
		"it allows none of test.high (a person always decides it), test.manual (a person always decides it), test.medium (medium risk, above the mandate's low)",
		"it covers every agent of the tenant, and they share its budget",
	}, notes)
	dry := s.W.DryRunAgent(s.T(), t)
	_, notes, err = s.W.Kernel.GrantChecked(t.Owner, mandates.Input{AgentId: &dry.Id, Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 5, PolicyRef: "P", Days: 30}, false)
	s.Require().NoError(err)
	s.Require().Equal([]string{"the agent is in dry run: nothing it proposes is carried out until it is live"}, notes)

	// A builtin action whose code this process lacks, as on the command
	// line, is defined, so a grant names it; what it can allow is not
	// judged here.
	_, err = s.W.Kernel.Actions.Define(t.Owner, actions.Input{Key: "host.only", Description: "code in the host", Risk: mandates.RiskMedium, MayExecute: true,
		Connector: actions.ConnectorBuiltin})
	s.Require().NoError(err)
	_, _, err = s.W.Kernel.GrantChecked(t.Owner, input([]string{"host.only"}, mandates.RiskLow, ""), false)
	s.Require().NoError(err, "neither named nothing nor allows nothing")

	// An action not connected yet: its dry runs are judged now, so a grant
	// for it is noted, not refused.
	_, err = s.W.Kernel.Actions.Define(t.Owner, actions.Input{Key: "billing.credit", Description: "credit", Risk: mandates.RiskLow, MayExecute: true,
		Connector: actions.ConnectorNone, Schema: []byte(`{"type":"object"}`)})
	s.Require().NoError(err)
	_, notes, err = s.W.Kernel.GrantChecked(t.Owner, input([]string{"billing.credit"}, mandates.RiskLow, ""), false)
	s.Require().NoError(err)
	s.Require().Equal([]string{"billing.credit is not connected yet: the mandate judges its dry runs now, and allows it once it is connected"}, notes)

	// Grant's own refusals come first: the terms, then the role.
	_, _, err = s.W.Kernel.GrantChecked(t.Owner, mandates.Input{Actions: []string{"tikets.close"}, MaxRisk: mandates.RiskLow, BudgetCount: 0, PolicyRef: "P", Days: 30}, false)
	s.Require().ErrorContains(err, "the budget is 1 to 1,000,000,000 executions a month")
	_, _, err = s.W.Kernel.GrantChecked(t.Reviewer, input([]string{"tikets.close"}, mandates.RiskLow, ""), false)
	s.Require().Equal(fault.PermissionDenied, fault.CodeOf(err), "a reviewer is told they cannot grant, not what the grant lacks")
}
