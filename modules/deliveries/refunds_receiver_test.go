package deliveries_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/examples/refunds"
	"github.com/andreas-lindfalk/pgmandate/internal/testfix"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/deliveries"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
)

// The whole way, with a receiver that keeps records: a person approves a
// refund in pgmandate, the shop's records change, and only then does the
// delivery worker carry the decision to the shop's receiver
// (examples/refunds). These tests answer, end to end, whether the receiver
// acts on its records as they are when the delivery arrives, and whether a
// write approved once changes the records once however often it is sent.
type RefundsReceiverSuite struct {
	IntegrationSuite
}

func TestRefundsReceiverSuite(t *testing.T) {
	suite.Run(t, new(RefundsReceiverSuite))
}

// shop is the shop's records and its receiver, behind an address that can
// lose an answer on its way back.
type shop struct {
	store *refunds.Store
	// loseAnswers.Store(n) drops the next n answers after the receiver has
	// carried the request out, as a connection that breaks on the way back
	// would.
	loseAnswers atomic.Int32
	calls       atomic.Int32
}

func (s *RefundsReceiverSuite) openShop(t testfix.Tenant) *shop {
	s.T().Helper()
	sh := &shop{store: refunds.NewStore(refunds.Order{
		Id: "A-1", PaidCents: 12_000, Currency: "EUR", DeliveredAt: time.Now().Add(-3 * 24 * time.Hour),
	})}
	var handler http.Handler
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sh.calls.Add(1)
		if sh.loseAnswers.Add(-1) >= 0 {
			handler.ServeHTTP(httptest.NewRecorder(), r)
			http.Error(w, "the connection broke", http.StatusBadGateway)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	s.T().Cleanup(server.Close)
	defined, err := s.W.Kernel.Actions.Define(t.Owner, actions.Input{
		Key: refunds.Action, Description: "Refund an order", Risk: mandates.RiskMedium, MayExecute: true,
		Schema: json.RawMessage(refunds.Schema), Connector: actions.ConnectorWebhook, Url: server.URL,
	})
	s.Require().NoError(err)
	handler = sh.store.Receiver(testfix.Keys, defined.ConnectorAudience, t.Id)
	return sh
}

// approvedRefund has the agent propose a refund and a person approve it,
// and returns its delivery, not yet sent.
func (s *RefundsReceiverSuite) approvedRefund(t testfix.Tenant, sh *shop, cents int64) deliveries.Delivery {
	s.T().Helper()
	payload, err := json.Marshal(refunds.Request{OrderId: "A-1", TicketId: sh.store.OpenTicket("A-1"), AmountCents: cents, Currency: "EUR", DaysSinceDelivery: 3})
	s.Require().NoError(err)
	p, _, err := s.W.Kernel.Proposals.Propose(t.Agent, proposals.Input{
		Action: refunds.Action, Title: "Refund A-1", Payload: payload, IdempotencyKey: uuid.NewString(), Rationale: "The parcel arrived damaged.",
	})
	s.Require().NoError(err)
	_, err = s.W.Kernel.Proposals.Approve(t.Reviewer, p.Id, proposals.Decision{Note: "ok"})
	s.Require().NoError(err)
	d, found, err := s.W.Kernel.Deliveries.Get(t.Owner, p.Id)
	s.Require().NoError(err)
	s.Require().True(found)
	s.Require().Equal(deliveries.StatusPending, d.Status)
	return d
}

func (s *RefundsReceiverSuite) deliveryNow(t testfix.Tenant, proposalId uuid.UUID) deliveries.Delivery {
	s.T().Helper()
	d, found, err := s.W.Kernel.Deliveries.Get(t.Owner, proposalId)
	s.Require().NoError(err)
	s.Require().True(found)
	return d
}

func (s *RefundsReceiverSuite) refunded(sh *shop) int64 {
	order, _ := sh.store.Order("A-1")
	return order.RefundedCents
}

// Approved when 120.00 was left; 80.00 is refunded in the back office
// before the delivery is sent. The receiver reads the order again, and the
// 50.00 that no longer fits ends refused, with nothing moved.
func (s *RefundsReceiverSuite) Test_ARecordChangedAfterTheApprovalIsReadAgain() {
	t := s.W.NewTenant(s.T(), "Acme")
	sh := s.openShop(t)
	d := s.approvedRefund(t, sh, 5_000)

	s.Require().True(sh.store.RefundElsewhere("A-1", 8_000))
	s.Require().NoError(s.W.Kernel.Deliveries.Deliver(context.Background(), t.Id, d.Id, false))

	after := s.deliveryNow(t, d.ProposalId)
	s.Require().Equal(deliveries.StatusRefused, after.Status)
	s.Require().Contains(string(after.Result), "more than is left to refund", "the refusal is kept, for the person and the agent")
	s.Require().Equal(int64(8_000), s.refunded(sh), "the approved refund moved nothing")
	s.Require().Contains(s.eventTypes(t.Owner, d.ProposalId), "delivery.refused")
}

// The receiver carries a refund out, and its answer is lost on the way
// back. The worker sends the same delivery again: the order shows one
// change, and the delivery ends done with the first answer.
func (s *RefundsReceiverSuite) Test_AnApprovedRefundSentAgainChangesTheRecordOnce() {
	t := s.W.NewTenant(s.T(), "Acme")
	sh := s.openShop(t)
	d := s.approvedRefund(t, sh, 5_000)

	sh.loseAnswers.Store(1)
	s.Require().Error(s.W.Kernel.Deliveries.Deliver(context.Background(), t.Id, d.Id, false), "a lost answer is retried")
	s.Require().Equal(deliveries.StatusPending, s.deliveryNow(t, d.ProposalId).Status)
	s.Require().Equal(int64(5_000), s.refunded(sh), "the receiver did the work before the answer was lost")

	s.Require().NoError(s.W.Kernel.Deliveries.Deliver(context.Background(), t.Id, d.Id, false))
	after := s.deliveryNow(t, d.ProposalId)
	s.Require().Equal(deliveries.StatusDone, after.Status)
	var result refunds.Refund
	s.Require().NoError(json.Unmarshal(after.Result, &result))
	s.Require().Equal(refunds.Refund{RefundId: "RF-" + d.ProposalId.String()[:8], OrderId: "A-1", AmountCents: 5_000}, result, "the result of the one refund, as first carried out")
	s.Require().Equal(int64(5_000), s.refunded(sh), "the order shows one change")
	s.Require().Equal(int32(2), sh.calls.Load(), "sent twice")

	// A finished delivery is not sent again.
	s.Require().NoError(s.W.Kernel.Deliveries.Deliver(context.Background(), t.Id, d.Id, false))
	s.Require().Equal(int32(2), sh.calls.Load())
	s.Require().Equal(int64(5_000), s.refunded(sh))
}

// Two refunds, each approved while 120.00 was left and together too much,
// are delivered at once by two workers. One is carried out and the other is
// refused: neither acts on a copy of the order read before the other's
// write.
func (s *RefundsReceiverSuite) Test_TwoApprovedRefundsForTheSameOrderAtOnce() {
	for round := range 5 {
		t := s.W.NewTenant(s.T(), "Acme")
		sh := s.openShop(t)
		first, second := s.approvedRefund(t, sh, 7_000), s.approvedRefund(t, sh, 7_000)

		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make([]error, 2)
		for i, d := range []deliveries.Delivery{first, second} {
			wg.Go(func() {
				<-start
				errs[i] = s.W.Kernel.Deliveries.Deliver(context.Background(), t.Id, d.Id, false)
			})
		}
		close(start)
		wg.Wait()
		for _, err := range errs {
			s.Require().NoError(err, "round %d", round)
		}

		statuses := []string{s.deliveryNow(t, first.ProposalId).Status, s.deliveryNow(t, second.ProposalId).Status}
		s.Require().ElementsMatch([]string{deliveries.StatusDone, deliveries.StatusRefused}, statuses, "round %d", round)
		for _, d := range []deliveries.Delivery{first, second} {
			if after := s.deliveryNow(t, d.ProposalId); after.Status == deliveries.StatusRefused {
				s.Require().True(strings.Contains(string(after.Result), "more than is left to refund"), "round %d: %s", round, after.Result)
			}
		}
		s.Require().Equal(int64(7_000), s.refunded(sh), "round %d: the order shows one change", round)
	}
}

// Two workers pick up the same delivery at once, as a retry and a stale
// job can. The receiver is called once, one attempt is counted, and the
// order shows one change.
func (s *RefundsReceiverSuite) Test_TwoWorkersOnOneDeliverySendItOnce() {
	for round := range 5 {
		t := s.W.NewTenant(s.T(), "Acme")
		sh := s.openShop(t)
		d := s.approvedRefund(t, sh, 5_000)

		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make([]error, 4)
		for i := range errs {
			wg.Go(func() {
				<-start
				errs[i] = s.W.Kernel.Deliveries.Deliver(context.Background(), t.Id, d.Id, false)
			})
		}
		close(start)
		wg.Wait()

		// One worker sends it. The others find its attempt open and are told
		// to try later, which the queue does, or find it finished already.
		for _, err := range errs {
			if err != nil {
				s.Require().ErrorIs(err, deliveries.ErrLater, "round %d", round)
			}
		}
		after := s.deliveryNow(t, d.ProposalId)
		s.Require().Equal(deliveries.StatusDone, after.Status, "round %d: %v", round, errs)
		s.Require().Equal(int32(1), sh.calls.Load(), "round %d: the receiver is called once", round)
		s.Require().Equal(1, after.AttemptsStarted, "round %d: one attempt is counted", round)
		s.Require().Equal(int64(5_000), s.refunded(sh), "round %d: the order shows one change", round)
	}
}
