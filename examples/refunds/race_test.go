package refunds_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate/examples/refunds"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// The tests here answer what a reader asked of the receiver: does it act on
// its records as they are when the delivery arrives, or on a copy; and does
// a write approved once happen once, however it arrives.

// refundOf is a refund for a ticket of its own, opened in the shop.
func refundOf(store *refunds.Store, cents int64) map[string]any {
	return refundFor(store.OpenTicket("A-1"), cents)
}

func refundFor(ticket string, cents int64) map[string]any {
	return map[string]any{"orderId": "A-1", "ticketId": ticket, "amountCents": cents, "currency": "EUR", "daysSinceDelivery": 3}
}

// sent is what one delivery got back, sent from a goroutine that must not
// fail the test itself.
type sent struct {
	status int
	answer map[string]any
	err    error
}

// sendAsync sends a signed delivery like deliver, but reports a failure to
// send instead of failing the test, so that it can run beside others.
func sendAsync(server *httptest.Server, deliveryId, proposalId uuid.UUID, payload map[string]any) sent {
	body, err := json.Marshal(map[string]any{
		"version": 2, "kind": "delivery", "audience": audience, "tenantId": tenantId, "deliveryId": deliveryId,
		"correlationId": proposalId.String(), "createdAt": now, "notAfter": time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
		"proposal": map[string]any{"id": proposalId, "action": refunds.Action, "title": "Refund", "payload": payload, "risk": "medium", "agentId": uuid.New(), "proposedAt": now},
		"decision": map[string]any{"status": "executed", "decidedAt": now, "edited": false},
	})
	if err != nil {
		return sent{err: err}
	}
	request, err := http.NewRequest(http.MethodPost, server.URL, bytes.NewReader(body))
	if err != nil {
		return sent{err: err}
	}
	timestamp := time.Now().Unix()
	request.Header.Set(sign.HeaderTimestamp, strconv.FormatInt(timestamp, 10))
	request.Header.Set(sign.HeaderSignature, signer.Sign(timestamp, body))
	request.Header.Set(sign.HeaderDeliveryId, deliveryId.String())
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return sent{err: err}
	}
	defer response.Body.Close() //nolint:errcheck
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		return sent{err: err}
	}
	var answer map[string]any
	_ = json.Unmarshal(raw, &answer)
	return sent{status: response.StatusCode, answer: answer}
}

func newOrder() refunds.Order {
	return refunds.Order{Id: "A-1", PaidCents: 12_000, Currency: "EUR", DeliveredAt: now.Add(-3 * 24 * time.Hour)}
}

// A refund is approved, then the records change before it arrives: the
// receiver reads them again, and decides on what they are now.
func TestARecordThatChangedAfterTheDecisionIsReadAgain(t *testing.T) {
	store := refunds.NewStore(newOrder())
	server := receiver(store)
	defer server.Close()

	// Approved for 50.00 when 120.00 was left; then 80.00 is refunded in
	// the back office. 40.00 is left, so the 50.00 no longer fits.
	require.True(t, store.RefundElsewhere("A-1", 8_000))
	status, answer := deliver(t, server, uuid.New(), uuid.New(), refundOf(store, 5_000))
	require.Equal(t, http.StatusUnprocessableEntity, status)
	require.Contains(t, refusedFor(answer), "more than is left to refund")
	order, _ := store.Order("A-1")
	require.Equal(t, int64(8_000), order.RefundedCents, "the refused delivery moves nothing")

	// One that still fits what is left now is carried out, on top of it.
	status, answer = deliver(t, server, uuid.New(), uuid.New(), refundOf(store, 4_000))
	require.Equal(t, http.StatusOK, status, answer)
	order, _ = store.Order("A-1")
	require.Equal(t, int64(12_000), order.RefundedCents)
}

// Two proposals for the same order, each fine alone and too much together,
// arrive at once: one is carried out and the others are refused. None of
// them acts on a copy of the order read before another one's write.
func TestProposalsForTheSameOrderAtOnceCannotAllPass(t *testing.T) {
	for round := range 20 {
		store := refunds.NewStore(newOrder())
		server := receiver(store)
		t.Cleanup(server.Close)
		const racers = 8
		payloads := make([]map[string]any, racers)
		for i := range payloads {
			payloads[i] = refundOf(store, 7_000)
		}
		var wg sync.WaitGroup
		results := make([]sent, racers)
		start := make(chan struct{})
		for i := range racers {
			wg.Go(func() {
				<-start
				results[i] = sendAsync(server, uuid.New(), uuid.New(), payloads[i])
			})
		}
		close(start)
		wg.Wait()

		done := 0
		for _, r := range results {
			require.NoError(t, r.err, "round %d", round)
			switch r.status {
			case http.StatusOK:
				done++
			case http.StatusUnprocessableEntity:
				require.Contains(t, refusedFor(r.answer), "more than is left to refund", "round %d", round)
			default:
				t.Fatalf("round %d: unexpected answer %d %v", round, r.status, r.answer)
			}
		}
		require.Equal(t, 1, done, "round %d: exactly one refund of 70.00 fits 120.00", round)
		order, _ := store.Order("A-1")
		require.Equal(t, int64(7_000), order.RefundedCents, "round %d: the order shows one change", round)
	}
}

// The same delivery, sent many times at once and again afterwards, as a
// retry after a lost answer would: the order shows one change, and every
// final answer is the same one.
func TestTheSameDeliveryAtOnceChangesTheRecordOnce(t *testing.T) {
	for round := range 20 {
		store := refunds.NewStore(newOrder())
		server := receiver(store)
		t.Cleanup(server.Close)
		delivery, proposal := uuid.New(), uuid.New()
		payload := refundOf(store, 5_000)
		const copies = 8
		var wg sync.WaitGroup
		results := make([]sent, copies)
		start := make(chan struct{})
		for i := range copies {
			wg.Go(func() {
				<-start
				results[i] = sendAsync(server, delivery, proposal, payload)
			})
		}
		close(start)
		wg.Wait()

		var first map[string]any
		for _, r := range results {
			require.NoError(t, r.err, "round %d", round)
			if r.status != http.StatusOK {
				// A copy that arrives while the first is being carried out is
				// asked to come back later; it is never run beside it.
				require.Equal(t, http.StatusServiceUnavailable, r.status, "round %d: %v", round, r.answer)
				require.Nil(t, r.answer["outcome"], "round %d: a copy in progress is not given an outcome: %v", round, r.answer)
				continue
			}
			if first == nil {
				first = r.answer
			}
			require.Equal(t, first, r.answer, "round %d: every copy gets the same answer", round)
		}
		require.NotNil(t, first, "round %d: one copy is carried out", round)
		// Afterwards, as a retry: the same answer, and still one change.
		status, again := deliver(t, server, delivery, proposal, payload)
		require.Equal(t, http.StatusOK, status)
		require.Equal(t, first, again)
		order, _ := store.Order("A-1")
		require.Equal(t, int64(5_000), order.RefundedCents, "round %d: the order shows one change", round)
	}
}

// The receiver restarts between two copies of the same delivery, and
// forgets the deliveries it had answered. The shop's records still hold the
// refund by its proposal, so the copy after the restart is answered with the
// same refund, and the order shows one change.
func TestADeliveryAfterAReceiverRestartChangesTheRecordOnce(t *testing.T) {
	store := refunds.NewStore(newOrder())
	delivery, proposal := uuid.New(), uuid.New()
	payload := refundOf(store, 5_000)

	before := receiver(store)
	status, first := deliver(t, before, delivery, proposal, payload)
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, "RF-"+proposal.String()[:8], result(first)["refundId"], "the refund was carried out")
	before.Close()

	after := receiver(store)
	defer after.Close()
	status, again := deliver(t, after, delivery, proposal, payload)
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, result(first), result(again), "the same refund, answered again")
	order, _ := store.Order("A-1")
	require.Equal(t, int64(5_000), order.RefundedCents, "the order shows one change")
}

// Two proposals for the same refund, each a refund of 50.00 for the same
// ticket, fit the order together: 120.00 was paid. The delivery id and the
// proposal id differ, so neither stops the second. The ticket does: it is
// settled once, and the second refund is refused, in turn and at once.
func TestATicketIsSettledByOneRefund(t *testing.T) {
	store := refunds.NewStore(newOrder())
	server := receiver(store)
	defer server.Close()
	ticket := store.OpenTicket("A-1")
	status, _ := deliver(t, server, uuid.New(), uuid.New(), refundFor(ticket, 5_000))
	require.Equal(t, http.StatusOK, status)
	status, answer := deliver(t, server, uuid.New(), uuid.New(), refundFor(ticket, 5_000))
	require.Equal(t, http.StatusUnprocessableEntity, status)
	require.Contains(t, refusedFor(answer), "already settled")
	order, _ := store.Order("A-1")
	require.Equal(t, int64(5_000), order.RefundedCents, "one refund for one ticket")

	// Another ticket on the same order is another refund.
	status, _ = deliver(t, server, uuid.New(), uuid.New(), refundOf(store, 5_000))
	require.Equal(t, http.StatusOK, status)

	// A ticket the shop does not have, made up or spelled another way, is
	// refused: it would make every refund a new one.
	for _, made := range []string{"T-999", "", " ", ticket + " ", "t-1", "T-01"} {
		status, answer = deliver(t, server, uuid.New(), uuid.New(), refundFor(made, 100))
		require.Equal(t, http.StatusUnprocessableEntity, status, made)
		require.Contains(t, refusedFor(answer), "not one of the order's", made)
	}
	order, _ = store.Order("A-1")
	require.Equal(t, int64(10_000), order.RefundedCents, "nothing more moved")

	for round := range 20 {
		store := refunds.NewStore(newOrder())
		server := receiver(store)
		t.Cleanup(server.Close)
		ticket := store.OpenTicket("A-1")
		var wg sync.WaitGroup
		results := make([]sent, 6)
		start := make(chan struct{})
		for i := range results {
			wg.Go(func() {
				<-start
				results[i] = sendAsync(server, uuid.New(), uuid.New(), refundFor(ticket, 1_000))
			})
		}
		close(start)
		wg.Wait()
		done := 0
		for _, r := range results {
			require.NoError(t, r.err, "round %d", round)
			if r.status == http.StatusOK {
				done++
			} else {
				require.Contains(t, refusedFor(r.answer), "already settled", "round %d: %v", round, r.answer)
			}
		}
		require.Equal(t, 1, done, "round %d: one refund settles the ticket", round)
		order, _ := store.Order("A-1")
		require.Equal(t, int64(1_000), order.RefundedCents, "round %d", round)
	}
}
