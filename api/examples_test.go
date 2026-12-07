package api_test

import (
	"connectrpc.com/connect"

	mandatev1 "github.com/andreas-lindfalk/pgmandate/gen/go/mandate/v1"
)

// Examples over the people's API: judged as they are typed, carried by a
// grant, changed in place by an owner, and marked on the mandate, the
// overview and the answer to a definition once one no longer holds
// (docs/design-try-second-round.md, 6).
func (s *ApiSuite) Test_AMandatesExamplesGoThroughTheApi() {
	t := s.W.NewTenant(s.T(), "Acme")
	owner := as(s.login("owner-"+t.Id.String()[:8]+"@test.example"), t.Id.String())
	reviewer := as(s.login("reviewer-"+t.Id.String()[:8]+"@test.example"), t.Id.String())
	schema := `{"type":"object","required":["order","amount"],"properties":{"order":{"type":"string"},"amount":{"type":"number"}}}`
	define := func(risk string) *mandatev1.DefineActionResponse {
		s.T().Helper()
		defined, err := s.actions.DefineAction(owner, &mandatev1.DefineActionRequest{
			Key: "refunds.issue", Description: "Refund", Risk: risk, MayExecute: true, SchemaJson: schema, Connector: "webhook", ConnectorUrl: "https://shop.example/hooks",
		})
		s.Require().NoError(err)
		return defined
	}
	define("low")
	limit := &mandatev1.MandateExample{Name: "the limit itself", PayloadJson: `{"order":"O-1","amount":50}`, Expect: "allow"}
	over := &mandatev1.MandateExample{Name: "a cent over", PayloadJson: `{"order":"O-2","amount":50.01}`, Expect: "wait", Because: "condition_not_met"}

	// Judged as they are typed, by any person of the tenant.
	checked, err := s.mandates.CheckExamples(reviewer, &mandatev1.CheckExamplesRequest{
		AgentId: t.AgentId.String(), Actions: []string{"refunds.issue"}, MaxRisk: "low", Condition: "payload.amount < 50",
		Examples: []*mandatev1.MandateExample{limit, over},
	})
	s.Require().NoError(err)
	s.Require().Len(checked.GetResults(), 2)
	first := checked.GetResults()[0]
	s.Require().False(first.GetHolds())
	s.Require().True(first.GetJudged())
	s.Require().Equal("refunds.issue", first.GetAction(), "filled in")
	s.Require().Equal("condition_not_met", first.GetReason())
	s.Require().NotEmpty(first.GetReasonText())
	s.Require().Equal([]string{"payload.amount < 50 (payload.amount is 50)"}, first.GetUnmet())
	s.Require().Contains(first.GetText(), `the example "the limit itself" expects to be allowed`)
	s.Require().True(checked.GetResults()[1].GetHolds())
	for name, bad := range map[string]*mandatev1.MandateExample{
		"a payload that is not JSON": {Name: "a", PayloadJson: `{`, Expect: "allow"},
		"facts that are not JSON":    {Name: "a", PayloadJson: `{"order":"O","amount":1}`, FactsJson: `[`, Expect: "allow"},
		"a payload off the schema":   {Name: "a", PayloadJson: `{"order":"O"}`, Expect: "wait"},
	} {
		_, err = s.mandates.CheckExamples(reviewer, &mandatev1.CheckExamplesRequest{
			Actions: []string{"refunds.issue"}, MaxRisk: "low", Examples: []*mandatev1.MandateExample{bad},
		})
		s.Require().Equal(connect.CodeInvalidArgument, connect.CodeOf(err), name)
	}
	_, err = s.mandates.CheckExamples(as("", ""), &mandatev1.CheckExamplesRequest{Actions: []string{"refunds.issue"}, MaxRisk: "low"})
	s.code(err, connect.CodeUnauthenticated)

	// A grant with one that fails is refused, anyway or not.
	grant := &mandatev1.GrantMandateRequest{
		AgentId: t.AgentId.String(), Actions: []string{"refunds.issue"}, MaxRisk: "low", BudgetCount: 10, PolicyRef: "REFUNDS-1", Days: 30,
		Condition: "payload.amount < 50", Examples: []*mandatev1.MandateExample{limit, over}, Anyway: true,
	}
	_, err = s.mandates.GrantMandate(owner, grant)
	s.code(err, connect.CodeFailedPrecondition)
	s.Require().ErrorContains(err, "an example of the mandate does not hold")
	grant.Condition = "payload.amount <= 50"
	granted, err := s.mandates.GrantMandate(owner, grant)
	s.Require().NoError(err)
	m := granted.GetMandate()
	s.Require().Len(m.GetExamples(), 2)
	s.Require().Equal("refunds.issue", m.GetExamples()[0].GetAction())
	s.Require().JSONEq(`{"order":"O-1","amount":50}`, m.GetExamples()[0].GetPayloadJson())
	s.Require().Len(m.GetExampleResults(), 2)
	for _, r := range m.GetExampleResults() {
		s.Require().True(r.GetHolds(), r.GetText())
	}

	// Changed in place by an owner: the same mandate.
	set, err := s.mandates.SetMandateExamples(owner, &mandatev1.SetMandateExamplesRequest{Id: m.GetId(), Examples: []*mandatev1.MandateExample{limit}})
	s.Require().NoError(err)
	s.Require().Equal(m.GetId(), set.GetMandate().GetId())
	s.Require().Len(set.GetMandate().GetExamples(), 1)
	_, err = s.mandates.SetMandateExamples(reviewer, &mandatev1.SetMandateExamplesRequest{Id: m.GetId()})
	s.code(err, connect.CodePermissionDenied)
	_, err = s.mandates.SetMandateExamples(owner, &mandatev1.SetMandateExamplesRequest{Id: m.GetId(),
		Examples: []*mandatev1.MandateExample{{Name: "over", PayloadJson: `{"order":"O-2","amount":51}`, Expect: "allow"}}})
	s.code(err, connect.CodeFailedPrecondition)
	_, err = s.mandates.SetMandateExamples(owner, &mandatev1.SetMandateExamplesRequest{Id: "not-an-id"})
	s.code(err, connect.CodeInvalidArgument)
	elsewhere := s.W.NewTenant(s.T(), "Other")
	outsider := as(s.login("owner-"+elsewhere.Id.String()[:8]+"@test.example"), elsewhere.Id.String())
	_, err = s.mandates.SetMandateExamples(outsider, &mandatev1.SetMandateExamplesRequest{Id: m.GetId()})
	s.code(err, connect.CodeNotFound)

	// The action made stricter: the definition is made, and says so; the
	// mandate and the overview mark the example that no longer holds.
	defined := define("medium")
	s.Require().Len(defined.GetNotes(), 1)
	s.Require().Contains(defined.GetNotes()[0], "mandate REFUNDS-1 ("+m.GetId()[:8]+") has an example that no longer holds")
	read, err := s.mandates.GetMandate(reviewer, &mandatev1.GetMandateRequest{Id: m.GetId()})
	s.Require().NoError(err)
	s.Require().False(read.GetMandate().GetExampleResults()[0].GetHolds())
	s.Require().Equal("risk_above_mandate", read.GetMandate().GetExampleResults()[0].GetReason())
	listed, err := s.mandates.ListMandates(reviewer, &mandatev1.ListMandatesRequest{})
	s.Require().NoError(err)
	s.Require().Len(listed.GetMandates(), 1)
	s.Require().False(listed.GetMandates()[0].GetExampleResults()[0].GetHolds())
	overview, err := s.props.GetOverview(reviewer, &mandatev1.GetOverviewRequest{})
	s.Require().NoError(err)
	s.Require().Len(overview.GetExamplesNotHolding(), 1)
	s.Require().Equal(m.GetId(), overview.GetExamplesNotHolding()[0].GetMandateId())
	s.Require().Equal("REFUNDS-1", overview.GetExamplesNotHolding()[0].GetPolicyRef())
	s.Require().Len(overview.GetExamplesNotHolding()[0].GetExamples(), 1)

	// The other way, looser than the owner said: refused.
	_, err = s.mandates.SetMandateExamples(owner, &mandatev1.SetMandateExamplesRequest{Id: m.GetId(),
		Examples: []*mandatev1.MandateExample{{Name: "medium waits", PayloadJson: `{"order":"O-1","amount":5}`, Expect: "wait", Because: "risk_above_mandate"}}})
	s.Require().NoError(err)
	_, err = s.actions.DefineAction(owner, &mandatev1.DefineActionRequest{
		Key: "refunds.issue", Description: "Refund", Risk: "low", MayExecute: true, SchemaJson: schema, Connector: "webhook", ConnectorUrl: "https://shop.example/hooks",
	})
	s.code(err, connect.CodeFailedPrecondition)
	s.Require().ErrorContains(err, `the example "medium waits", which must wait, would be allowed`)

	// Once revoked, nothing is judged, and nothing is changed.
	_, err = s.mandates.RevokeMandate(owner, &mandatev1.RevokeMandateRequest{Id: m.GetId()})
	s.Require().NoError(err)
	read, err = s.mandates.GetMandate(reviewer, &mandatev1.GetMandateRequest{Id: m.GetId()})
	s.Require().NoError(err)
	s.Require().Len(read.GetMandate().GetExamples(), 1)
	s.Require().Empty(read.GetMandate().GetExampleResults())
	_, err = s.mandates.SetMandateExamples(owner, &mandatev1.SetMandateExamplesRequest{Id: m.GetId()})
	s.code(err, connect.CodeFailedPrecondition)
}
