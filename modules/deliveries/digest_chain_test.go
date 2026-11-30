package deliveries_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/examples/webhook"
	"github.com/andreas-lindfalk/pgmandate/internal/testfix"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/deliveries"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
)

// What a person approves is what the receiver gets, and the log can show
// it: the digest of the payload proposed, of the payload decided, and of the
// exact body sent, each checked here against what the receiver received.
type DigestChainSuite struct {
	IntegrationSuite
}

func TestDigestChainSuite(t *testing.T) {
	suite.Run(t, new(DigestChainSuite))
}

// ticketHost defines tickets.create as a webhook to a fresh reference
// receiver, and returns the receiver.
func (s *DigestChainSuite) ticketHost(t testfix.Tenant, mayExecute bool) *webhook.Receiver {
	s.T().Helper()
	receiver := webhook.NewReceiver(testfix.Keys)
	server := httptest.NewServer(receiver)
	s.T().Cleanup(server.Close)
	defined, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{
		Key: "tickets.create", Description: "Open a ticket", Risk: mandates.RiskLow, MayExecute: mayExecute,
		Schema: ticketSchema, Connector: actions.ConnectorWebhook, Url: server.URL + "/hooks",
	})
	s.Require().NoError(err)
	receiver.Trust(defined.ConnectorAudience, t.Id)
	return receiver
}

// deliverNow sends a proposal's delivery and returns it as it ends.
func (s *DigestChainSuite) deliverNow(t testfix.Tenant, proposalId uuid.UUID) deliveries.Delivery {
	s.T().Helper()
	d, found, err := s.W.Kernel.Deliveries.Get(t.Owner, proposalId)
	s.Require().NoError(err)
	s.Require().True(found)
	s.Require().NoError(s.W.Kernel.Deliveries.Deliver(context.Background(), t.Id, d.Id, false))
	d, _, err = s.W.Kernel.Deliveries.Get(t.Owner, proposalId)
	s.Require().NoError(err)
	return d
}

// logged is the payload of the latest event of a type about a proposal.
func (s *DigestChainSuite) logged(t testfix.Tenant, subject uuid.UUID, eventType string) map[string]any {
	s.T().Helper()
	var raw []byte
	s.Require().NoError(s.W.Pg.Owner.QueryRow(context.Background(),
		`SELECT payload::text FROM mandate.events WHERE tenant_id = $1 AND subject_id = $2 AND type = $3 ORDER BY seq DESC LIMIT 1`,
		t.Id, subject, eventType).Scan(&raw))
	var payload map[string]any
	s.Require().NoError(json.Unmarshal(raw, &payload))
	return payload
}

func digestOf(s *DigestChainSuite, payload json.RawMessage) string {
	s.T().Helper()
	d, err := events.Digest(payload)
	s.Require().NoError(err)
	return d
}

// A person edits the payload while approving it. The log names the payload
// as proposed on the proposal's creation, the edited one on its approval,
// and the body as sent on its delivery; the receiver gets the edited one,
// and its body hashes to the digest the log holds.
func (s *DigestChainSuite) Test_AnEditedApprovalIsNamedInTheLogAsSent() {
	t := s.W.NewTenant(s.T(), "Acme")
	receiver := s.ticketHost(t, false)
	proposed := json.RawMessage(`{"subject":"Printer jams"}`)
	edited := json.RawMessage(`{"subject":"Printer jams on floor 3"}`)
	p, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{Rationale: "Test rationale.", IdempotencyKey: uuid.NewString(), Action: "tickets.create", Title: "Printer", Payload: proposed})
	s.Require().NoError(err)
	_, err = s.W.Kernel.Proposals.Approve(t.Reviewer, p.Id, proposals.Decision{Payload: edited, Note: "checked"})
	s.Require().NoError(err)
	s.Require().Equal(deliveries.StatusDone, s.deliverNow(t, p.Id).Status)

	received := receiver.Received()
	s.Require().Len(received, 1)
	got := received[0]
	s.Require().True(got.Payload.Decision.Edited)

	s.Require().Equal(digestOf(s, proposed), s.logged(t, p.Id, "proposal.created")["payloadSha256"], "the log names the payload as proposed")
	s.Require().Equal(digestOf(s, edited), s.logged(t, p.Id, "proposal.approved")["payloadSha256"], "the log names the payload as approved")
	s.Require().Equal(digestOf(s, got.Payload.Proposal.Payload), s.logged(t, p.Id, "proposal.approved")["payloadSha256"], "what was received is what was approved")
	s.Require().NotEqual(s.logged(t, p.Id, "proposal.created")["payloadSha256"], s.logged(t, p.Id, "proposal.approved")["payloadSha256"], "an edit shows in the log")
	sum := sha256.Sum256(got.Body)
	s.Require().Equal(hex.EncodeToString(sum[:]), s.logged(t, p.Id, "delivery.done")["bodySha256"], "the log names the exact body sent")
}

// The same for a proposal a mandate allows, with nobody in between.
func (s *DigestChainSuite) Test_AnExecutionUnderAMandateIsNamedInTheLogAsSent() {
	t := s.W.NewTenant(s.T(), "Acme")
	receiver := s.ticketHost(t, true)
	_, err := s.W.Kernel.Mandates.Grant(t.Owner, mandates.Input{Actions: []string{"tickets.*"}, MaxRisk: mandates.RiskLow, BudgetCount: 5, PolicyRef: "P-1", Days: 30})
	s.Require().NoError(err)
	// Spelled with spaces and a key order of its own: the digest is of the
	// value, and the receiver gets the same value.
	proposed := json.RawMessage(`{ "subject" : "Toner" }`)
	p, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{Rationale: "Test rationale.", IdempotencyKey: uuid.NewString(), Action: "tickets.create", Title: "Toner", Payload: proposed})
	s.Require().NoError(err)
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), t.Id, p.Id))
	s.Require().Equal(deliveries.StatusDone, s.deliverNow(t, p.Id).Status)

	received := receiver.Received()
	s.Require().Len(received, 1)
	got := received[0]
	s.Require().Equal("executed", got.Payload.Decision.Status)
	s.Require().False(got.Payload.Decision.Edited)

	created := s.logged(t, p.Id, "proposal.created")["payloadSha256"]
	s.Require().Equal(digestOf(s, proposed), created)
	s.Require().Equal(created, s.logged(t, p.Id, "proposal.executed")["payloadSha256"], "the payload executed is the payload proposed")
	s.Require().Equal(digestOf(s, got.Payload.Proposal.Payload), created, "what was received is what was proposed")
	sum := sha256.Sum256(got.Body)
	s.Require().Equal(hex.EncodeToString(sum[:]), s.logged(t, p.Id, "delivery.done")["bodySha256"], "the log names the exact body sent")
}
