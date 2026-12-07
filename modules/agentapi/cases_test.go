package agentapi_test

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"

	agentv1 "github.com/andreas-lindfalk/pgmandate/gen/go/mandate/agent/v1"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
)

// The case reference on the agent contract, over both doors
// (docs/design-try-second-round.md, 1): an agent names the case, and finds
// its attempts at it again.
func (s *AgentApiSuite) Test_AnAgentNamesTheCaseAndFindsItsAttemptsAgain() {
	t := s.W.NewTenant(s.T(), "Acme")
	dry := s.W.DryRunAgent(s.T(), t)

	// Over HTTP.
	status, body := s.post(bearer{token: dry.Token}, "Propose", `{"action":"test.manual","title":"Refund","idempotencyKey":"run-1:1",
		"rationale":"Damaged.","payloadJson":"{\"order\":\"O-1\"}","runId":"run-1","caseRef":"ticket:48211"}`)
	s.Require().Equal(http.StatusOK, status, string(body))
	var first agentv1.ProposeResponse
	s.Require().NoError(protojson.Unmarshal(body, &first))
	s.Require().Equal("ticket:48211", first.GetProposal().GetCaseRef())

	// Over MCP, a second attempt under a new key, and a repeat of the
	// first, which keeps its case.
	second := s.mcpCall(dry.Token, "propose", map[string]any{
		"action": "test.manual", "title": "Refund", "idempotency_key": "run-2:1", "rationale": "Damaged, again.",
		"payload": map[string]any{"order": "O-1"}, "run_id": "run-2", "case_ref": "ticket:48211",
	})
	s.Require().Contains(second, `"caseRef":"ticket:48211"`)
	repeat := s.mcpCall(dry.Token, "propose", map[string]any{
		"action": "test.manual", "title": "Refund", "idempotency_key": "run-1:1", "rationale": "Damaged.",
		"payload": map[string]any{"order": "O-1"}, "run_id": "run-1", "case_ref": "ticket:48211",
	})
	s.Require().Contains(repeat, `"repeat":true`)

	// A record of no action names the case too.
	none := s.mcpCall(dry.Token, "record_no_action", map[string]any{
		"idempotency_key": "run-3:1", "action": "test.manual", "reason": "already_done", "title": "Done",
		"rationale": "Refunded already.", "run_id": "run-3", "case_ref": "ticket:48211",
	})
	s.Require().Contains(none, `"caseRef":"ticket:48211"`)

	// list_proposals finds the agent's attempts at the case, both ways;
	// records of no action are left out, as they always are there.
	listed := s.mcpCall(dry.Token, "list_proposals", map[string]any{"case_ref": "ticket:48211"})
	var answer struct {
		Proposals []struct {
			ProposalId string `json:"proposalId"`
			CaseRef    string `json:"caseRef"`
		} `json:"proposals"`
	}
	s.Require().NoError(json.Unmarshal([]byte(listed), &answer))
	s.Require().Len(answer.Proposals, 2)
	for _, p := range answer.Proposals {
		s.Require().Equal("ticket:48211", p.CaseRef)
	}
	status, body = s.post(bearer{token: dry.Token}, "ListProposals", `{"caseRef":"ticket:48211"}`)
	s.Require().Equal(http.StatusOK, status, string(body))
	var overHttp agentv1.ListProposalsResponse
	s.Require().NoError(protojson.Unmarshal(body, &overHttp))
	s.Require().Len(overHttp.GetProposals(), 2)
	status, body = s.post(bearer{token: dry.Token}, "ListProposals", `{"caseRef":"ticket:1"}`)
	s.Require().Equal(http.StatusOK, status, string(body))
	s.Require().NoError(protojson.Unmarshal(body, &overHttp))
	s.Require().Empty(overHttp.GetProposals())

	// Another agent of the tenant sees none of them.
	answer.Proposals = nil
	s.Require().NoError(json.Unmarshal([]byte(s.mcpCall(t.Token, "list_proposals", map[string]any{"case_ref": "ticket:48211"})), &answer))
	s.Require().Empty(answer.Proposals)

	// The call log keeps the case's length, never the case: it names
	// someone else's request.
	s.Require().NoError(db.InTx(t.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
		logged, err := events.List(t.Owner, tx, &dry.Id, 0)
		calls := 0
		for _, e := range logged {
			s.Require().NotContains(string(e.Payload), "48211", e.Type)
			var payload struct {
				Tool      string         `json:"tool"`
				Arguments map[string]any `json:"arguments"`
			}
			if e.Type == "agent.tool_called" && json.Unmarshal(e.Payload, &payload) == nil && payload.Tool != "list_proposals" {
				s.Require().EqualValues(len("ticket:48211"), payload.Arguments["caseRefChars"], payload.Tool)
				calls++
			}
		}
		s.Require().Equal(4, calls, "two proposals, a repeat and a record")
		return err
	}))
}

// A case reference of another form is refused on every call that takes
// one, with the form and without the value, and stores nothing.
func (s *AgentApiSuite) Test_ACaseReferenceOfAnotherFormIsRefused() {
	t := s.W.NewTenant(s.T(), "Acme")
	dry := s.W.DryRunAgent(s.T(), t)
	bad := "ticket 48211/ä"
	for _, call := range []struct{ method, body string }{
		{"Propose", `{"action":"test.manual","title":"T","idempotencyKey":"k1","rationale":"Why.","payloadJson":"{}","caseRef":"` + bad + `"}`},
		{"RecordNoAction", `{"action":"test.manual","reason":"other","title":"T","idempotencyKey":"k2","rationale":"Why.","caseRef":"` + bad + `"}`},
		{"ListProposals", `{"caseRef":"` + bad + `"}`},
		{"Propose", `{"action":"test.manual","title":"T","idempotencyKey":"k3","rationale":"Why.","payloadJson":"{}","caseRef":"` + strings.Repeat("a", 101) + `"}`},
	} {
		status, body := s.post(bearer{token: dry.Token}, call.method, call.body)
		s.Require().Equal(http.StatusBadRequest, status, string(body))
		s.Require().Contains(string(body), "case_ref", call.method)
		s.Require().Contains(string(body), "such as ticket:48211", "the form, so the agent can correct it")
		s.Require().NotContains(string(body), "ä", "never the value")
	}
	var stored int
	s.Require().NoError(db.InTx(t.Owner, s.W.Pg.App, func(tx pgx.Tx) error {
		return tx.QueryRow(t.Owner, `SELECT count(*) FROM mandate.proposals`).Scan(&stored)
	}))
	s.Require().Zero(stored, "nothing was stored")
}
