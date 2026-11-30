# refunds: check the claims, then pay once

A receiver for `refunds.issue`, built on [webhook](../webhook). It shows what every receiver of an action that moves value must do: the payload is what the agent says, so the receiver checks each fact in it against its own records before it acts.

A mandate's condition such as `payload.amountCents <= 5000 && payload.daysSinceDelivery <= 14` decides on the agent's claim, and Postgres checks the condition on that same claim. Neither knows whether the claim is true. Only the system that holds the order does.

## Try it

```sh
go test ./examples/refunds/
```

The tests sign deliveries themselves, as pgmandate does, and need no server. To use it with one, define the action with `refunds.Schema`, mount `Store.Receiver` at its URL, and give it the server's keys, the action's audience and the tenant id: `action define` prints the audience, and the UI shows all three.

## Reading it

1. The package comment in [refunds.go](refunds.go): why a claim is not a fact.
2. `Schema` and `Request`: the payload, and which of its fields are claims.
3. `Apply`, top to bottom:
   - a proposal already paid is answered as before;
   - nothing is paid once `notAfter` has passed, checked just before the write;
   - then the order, the ticket, its currency, the days since delivery, as of when the agent proposed, and what is left to refund.
   - The ticket is the shop's own key for "the same refund". The delivery id stops the same delivery twice and the proposal id the same proposal twice, but two proposals for one refund are two of each, and two refunds of 50.00 fit an order of 120.00. One ticket is settled by one refund.

   A mismatch answers *refused*, which is final: nothing happens, the delivery is not retried, and a person sees why.
4. `ErrMismatch`: the refusal names the claim that failed, never what the records hold, so an agent cannot read the records by trying claims.
5. [refunds_test.go](refunds_test.go): every claim checked, claims checked as of the proposal, and nothing moved when it is too late or not for this receiver.
6. [race_test.go](race_test.go): the records read again when the delivery arrives, deliveries for the same order at once, the same delivery at once and after a restart, and one ticket settled once.

## Before you copy it

- **`Store` stands in for your own system.** Its orders and refunds live in memory. In yours, the check and the write belong in one transaction, keyed by the proposal or delivery id, so a retry finds the refund already made.
- It inherits the webhook example's memory of delivery ids, with the same warning.
- **The ticket must tie the refund to the case,** not only to the order. Here any open ticket on the order passes, and the ids are sequential. In yours, bind the ticket to the customer or conversation the proposal is about, and use ids an agent cannot guess.
- **`ticketId` is required.** A refund decided under an action defined without it is refused. Define the action again with `refunds.Schema`, and let deliveries decided before the change finish first.
