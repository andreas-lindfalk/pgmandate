# Writing a receiver

The service next to your system that carries out a decided proposal. The front page is the [README](../README.md); runnable receivers are in [examples/](../examples/README.md).

## A receiver in Go

A receiver verifies the signature, accepts only its own audience and tenant, does nothing twice and nothing after the deadline. In Go, [examples/webhook](../examples/webhook) does all of that, and what you write is the check of the facts, the write and the answer:

```go
const keysUrl = "https://pgmandate.example/.well-known/pgmandate-keys"
keys, err := sign.Fetch(ctx, http.DefaultClient, keysUrl)
if err != nil {
	log.Fatal(err)
}
receiver := webhook.NewReceiver(keys)
receiver.Refresh = func(ctx context.Context) (sign.KeySet, error) { return sign.Fetch(ctx, http.DefaultClient, keysUrl) } // after a rotation, and every five minutes so a dropped key is revoked
receiver.Trust(audience, tenantId) // what defining the action printed, never taken from the request
receiver.Handle = func(d webhook.Received) (any, error) {
	var refund Refund
	if err := json.Unmarshal(d.Payload.Proposal.Payload, &refund); err != nil {
		return nil, fmt.Errorf("%w: not a refund", webhook.ErrRefused)
	}
	order, ok := shop.Order(refund.OrderId) // the agent's claims, against your records
	if !ok || refund.AmountCents > order.Refundable() {
		return nil, fmt.Errorf("%w: the payload does not match the order", webhook.ErrRefused)
	}
	return shop.Refund(order, refund.AmountCents, d.DeliveryId) // done: the result is kept and shown to the agent
}
http.ListenAndServe(":8586", receiver)
```

Any language works: the contract is plain HTTPS, JSON and Ed25519, with a JSON Schema and a known answer to test against. The rest of this page is the contract, step by step.

## The delivery

A decided proposal is posted to its action's URL, under delivery contract v2:

```
POST <url>
Content-Type: application/json
User-Agent: pgmandate
Mandate-Delivery-Id: <uuid>
Mandate-Timestamp: <unix seconds, by the database's clock>
Mandate-Signature: v2 kid=<key id> sig=<standard base64 Ed25519 signature>

{ "version": 2, "kind": "delivery", "audience", "tenantId", "deliveryId", "correlationId", "createdAt", "notAfter",
  "proposal": { "id", "action", "title", "payload", "risk", "agentId", "runId"?, "proposedAt" },
  "decision": { "status": "approved" | "executed", "decidedAt", "edited", "decidedBy"?, "note"?, "executionBasis"? } }
```

The body is described field by field in [delivery-v2.schema.json](delivery-v2.schema.json), a JSON Schema to validate against or generate types from in any language. Within a version, fields may be added and a list of values may grow, as `executionBasis.budgets` gained the kind `window`: validate against the schema of the release you run, and read `executionBasis` for the record, not to decide. A test holds the server to it. A receiver is configured with two things, neither of them secret: the action's **audience**, which `action define` prints and the UI shows, with its tenant id; and the **keys** it trusts, fetched from `<server>/.well-known/pgmandate-keys` or given by hand. It does these in order:

1. **Verify the signature** over the raw bytes, before parsing anything. The signed bytes are `pgmandate-v2.`, the timestamp header's digits, a `.`, and the raw body as received; the signature is Ed25519 with the public key whose id is `kid`. Read the raw body, not a parsed one: `express.raw({ type: "application/json" })` in Express, `request.get_data()` in Flask. Refuse a key id you do not trust, and a timestamp more than five minutes from your clock. Answer 401 for a signature you cannot verify. In Go, `sign.Verify` does all of it, and `sign.Fetch` reads the published set.
2. **Check it is for you.** `version` is 2, `kind` is `delivery`, `audience` and `tenantId` are the ones you were configured with (never taken from the request), and `deliveryId` equals the header's. Otherwise do nothing and answer 403 without an outcome, so it is retried: an action just moved to you has a new audience you may not have been given yet. In Go, `sign.CheckEnvelope`.
3. **Claim the delivery id, atomically.** A delivery you finished before is answered exactly as then. One still in progress is answered 503, which is retried. Keep the ids where a restart cannot lose them, until at least `notAfter` plus five minutes.
4. **Refuse what comes too late.** A delivery you never started that arrives after `notAfter` by your clock is answered `{"outcome":"refused","refusal":{"reason":"too_late"}}`, and nothing is done.
5. **Check the facts and act, and never commit after `notAfter`.** Read your records when the delivery arrives, not as they were when the agent proposed or a person approved: they may have changed since. Do the check and the write in one transaction. Abort work still under way at `notAfter`; answer `refused` if you are sure nothing took effect, and `unknown` if you are not.
   - **Do a thing once by your own key, too.** The delivery id stops the same delivery twice. Two proposals for the same thing are two deliveries, though, and each can fit your limits alone: two refunds of 50.00 fit an order of 120.00. Key the write on what makes it the same thing in your system, such as the support ticket a refund settles, and refuse a second one. The key must be one your records hold, checked like any other claim: an id the agent makes up would make every request a new one. `examples/refunds` does this with a ticket id.
6. **Answer explicitly**, with a JSON object of at most 4 kB, within 15 seconds:

| Answer | What pgmandate records |
|---|---|
| 2xx `{"outcome":"done","result":{…}}` | done. The result is kept and shown to the agent, so return what it needs, such as the id of what you created |
| any status `{"outcome":"refused","refusal":{…}}` | refused: you did nothing, and that is final. A refusal is always this shape |
| 2xx `{"outcome":"unknown","reason":"…"}` | unknown: you cannot tell, as when your own call timed out. A person settles it |
| anything else: other bodies, redirects (never followed), other 4xx, 5xx, a timeout | nothing final: retried, up to eight attempts and never later than `notAfter` minus 15 seconds |

A proxy's 404 is never read as a refusal. When the attempts run out, a delivery that was possibly sent becomes *unknown*, and one that provably never reached you (it failed before its headers were written) becomes *not sent*. A person may send a delivery that was never sent again, with the same delivery id, until `notAfter` minus 15 seconds. A person settles an unknown one as done or not done, but only from `notAfter` plus 15 seconds plus five minutes, when you can no longer carry it out. After a refusal, or one settled as not done, the agent may propose the same thing again under a new key.

- **Check your verification against a known answer.** The seed `AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=` has the public key `A6EHv/POEL4dcN0Y50vAmWfk1jCbpQ1fHdyGZBJVMbg=` and the key id `56475aa75463474c` (the first 16 hex digits of the SHA-256 of the public key). With the timestamp `1767225600` and the body `{"version":2,"kind":"delivery","deliveryId":"00000000-0000-0000-0000-000000000001"}` it gives `v2 kid=56475aa75463474c sig=RQk5h/yRhlTstIABLiW11fXXFg/5FmlDJtWnmdagCNPieC5C5ZCfUVsT9eXzRY9JlMdqEz1R0g3MLLC7gergCQ==`.
- **Keys and rotation.** The published set holds the key that signs and any previous ones still trusted. A fetched set replaces what you cached; it never adds to it, so dropping a key from the set revokes it. Fetch it over https from an address you were configured with. When the server starts signing with a new key, a receiver that has not fetched it answers 401 and the attempt is retried, so fetch the set again when you meet a key id you do not know (at most once a minute). Fetch it again, too, once what you hold is five minutes old (the `max-age` it is published with), or a key dropped from the set stays trusted for as long as every delivery is signed with a key you know. Until that fetch succeeds, answer 503 rather than verify with what you hold, and fetch with a timeout of your own, not the request's, so that a client that closes its connection cannot cut the fetch short and keep the old set in use.
- **The audience changes** when an action is defined, defined again after removal, or moved to a new URL, so an audience never repeats. Deliveries still waiting, and never possibly sent, move to the new URL and audience; the receiver at the old one gets nothing more, apart from an attempt already under way. A receiver that serves several actions trusts each audience.
- **Check the version.** A field can be added within a version, so ignore fields you do not know. A removed field or a changed meaning is a new version: answer a version you do not know as in step 2, 403 without an outcome, never a refusal.
- **Log the correlation id.** It is the run id the agent gave when it proposed, otherwise the proposal's id, so the agent's logs, pgmandate's log and yours can be joined on one value. A run id is the agent's own word: use it to group, and use `proposal.id` and `agentId` to identify.
- **Times** are RFC 3339 in UTC. The body is the same on every attempt for one audience; the time of an attempt is the `Mandate-Timestamp` header.
- **Act only on** `decision.status` `approved` or `executed`.
- **Plain http only on private addresses.** Unless the operator allows local and private connectors, a connector must be `https`.
- **No ordering.** Two deliveries from the same agent may arrive in either order.
- **The payload fits the action's schema** as the schema was when the decision was made. If the schema changed after the agent proposed and the payload no longer fits, an approval needs an edit that fits and a mandate does not allow it.
- Fields marked `?` are left out when empty: `runId` when the agent gave none, `decidedBy` for an execution, `executionBasis` for an approval.

[examples/webhook](../examples/webhook) is a reference handler to mount in your own server, and `pgmandate receiver` runs it locally.

**Check the claims before you act.** The payload is what the agent says, and a mandate's condition decides on what the agent says: `payload.daysSinceDelivery <= 14` is true when the agent wrote 3, whatever the order shows. For an action that moves value, read every fact the payload states from your own records, answer `refused` when one does not match (nothing happens, the delivery is not retried, and a person sees your answer), and carry it out once per proposal. [examples/refunds](../examples/refunds) does that for a refund.

## Writing a checker

A checker answers pgmandate's questions about facts, before any mandate decides ([design-facts.md](design-facts.md)). It stands beside the system that holds the data, reads it, and changes nothing: it can be stood up before any receiver writes, and an action not connected yet may have one. The owner sets the action's check URL, the checker's public key or keys, and which payload fields are paired with which facts; `action define` prints the action's **check audience**, which the checker is configured with, with the tenant id.

**The check.** A `POST` with `Mandate-Timestamp`, `Mandate-Signature: check-v1 kid=<key id> sig=<base64>` and `Mandate-Check-Id`, and the body `{"version":1, "kind":"check", "audience", "tenantId", "checkId", "proposalId", "action", "payload", "payloadSha256", "asOf", "notAfter"}`. The signature is Ed25519, with pgmandate's published keys, over `pgmandate-check-v1.` + the audience + `.` + the timestamp + `.` + the exact body: it verifies only with the checker's own audience, and never as a delivery.

**Before it reads anything,** a checker verifies the signature and the timestamp (within five minutes), and that the kind is `check`, the audience and the tenant are its own, the check id is the header's, `notAfter` has not passed and `asOf`, when set, is not in its future; and it refuses a check id it has answered in the last ten minutes. It refuses anything else without facts, so it never tells its records to whoever can reach it.

**The answer** is a `200` with `{"version":1, "kind":"facts", "checkId", "audience", "tenantId", "proposalId", "action", "payloadSha256", "asOf", "source", "facts": {...}, "checkedAt"}`, echoing the check, with `source` `system_of_record`, or `replica` for a copy such as an analytics store, and the facts as the action's facts schema declares them, as of `asOf` when it is set. It is signed with the checker's own key in `Mandate-Facts-Signature: t=<checkedAt in unix seconds>,kid=<key id>,sig=<base64>`, over `pgmandate-facts-v1.` + `t` + `.` + the exact body. The key id is worked out as for pgmandate's keys: the first 16 hex digits of the SHA-256 of the checker's raw public key, which `pgmandate actions` shows after "signed by". For a payload that names nothing it holds, or a time it cannot answer for, it answers `"kind":"refused"` with a `reason` object, such as `{"code":"no_as_of"}`, signed the same way; the reason is shown to people, never to the agent. An attempt waits a third of the action's `check_within` for the answer, at least 15 seconds and at most a minute, and never past `notAfter`. No connection (`unreachable`), no answer within the attempt (`timeout`), or a 5xx, 408, 425 or 429 (`checker_error`) is tried again until `notAfter`, each time under a new check id, and leaves facts the checker attested earlier for the proposal in place.

pgmandate keeps an answer only when it verifies under a key the action trusts, echoes this check, was checked no more than a minute ahead of pgmandate's clock and no longer ago than the facts hold (unless as of a time), is at most 16 kB, has no key that reads two ways, and its facts fit the facts schema. Anything else is kept as a code only (`unreachable`, `timeout`, `checker_error`, `bad_answer`, `bad_signature`, `unknown_key`, `wrong_check`, `stale`, `too_large`, `schema`), never its body.

**A slow checker.** A read that may take longer than an attempt should go on after pgmandate hangs up. Keep its result for the proposal, the payload digest and `asOf` (not for the check id: a retry comes under a new one) for as long as the action's facts hold, and answer the retry from it: echoing the new check, signed anew, with the `checkedAt` of the read rather than of the retry, so the facts are as fresh as they are. A checker that reads again on every attempt never answers a read slower than the attempt. The reference checker below does that: it reads within the attempt, and stops reading when pgmandate hangs up, so wrap a slow read in such a cache.

**Claims as locators.** The payload is the agent's, so a claim may tell a checker where to look, never what is there. Read a fact only from records that match the ids the payload names, such as the order and the customer; when none matches, refuse (`{"code":"not_found"}`) rather than fill a fact in from the claim. A fact copied from the payload would attest the agent's word, and a pair would always agree.

**What it cannot read at a bounded cost.** Leaving out a fact the checker cannot read cheaply, for this record or at this time, is right, when the facts schema does not require it: a condition that reads a missing fact is unknown, which never allows, so the proposal goes to a person. Say in that fact's `description` in the facts schema when it is left out, so whoever writes a mandate knows when it will be.

**What to pair.** A pair compares the agent's claim with the checker's fact by equality, so the two must mean the same thing. Pair raw facts: an id, a state, an amount as the system records it. Leave a worked-out claim unpaired, such as whole days since an event, seconds between two, or a count of earlier corrections: the agent and the checker would have to work it out the same way (which events, which clock, rounded or floored), and a claim worked out another way would read as a wrong one, so the share that disagree would no longer measure the agent. Have the checker answer such a value as a fact, defined in the facts schema's `description`, and let the mandate's condition read it (`facts.order_age_days <= 30`). Pair one only when its definition is written into both the facts schema and the agent's instructions.

**What not to make a fact: a count across proposals.** A checker reads its own records, so it does not see what pgmandate has allowed whose delivery has not landed yet, nor dry runs, which write nothing. "Earlier refunds for this customer" reads 0 for two proposals minutes apart if the first is still on its way, and for every dry run of the same case. A limit across proposals is the action's cap per key ([design-limits-per-key.md](design-limits-per-key.md)), which the database counts under a lock, over everything carried out for the key; your receiver checking again when it writes is the last line.

**An id has one form.** The cap compares keys exactly, so `C-1`, `c-1` and `C-1` with a space before it are three keys. A receiver refuses an id that is not in the form its system writes, rather than looking it up loosely: otherwise an agent passes a cap by changing the form.

**A bound relative to what is recorded.** A condition compares a fact with a literal, never with another field. For "the amount asked is at most the amount paid", or "the new limit is at most twice the current one", answer the comparison as a fact: the check carries the payload, and the facts are signed for its digest, so `requested_within_paid: true` or `requested_ratio: 1.4` can be answered, defined in the facts schema's `description`, and read with a literal (`facts.requested_within_paid == true`). An action held to facts only needs no claim field for the amount, unless a condition also caps the raw request.

**Before you write one,** `pgmandate checker` stands in for a checker: it does the verifying above and answers from a file of records, looked up by one field of the payload ([running.md](running.md#your-own-agent-your-own-system)). It is for trying an action's facts schema, its pairs and a mandate's condition, and it holds to the rules here that a file can hold to: no record is a refusal, never a fact filled in from the claim, and its answers are a replica's. It keeps no history and no answered check ids across a restart, so it is not a checker to run for real.

**In Go.** In Go, [examples/checker](../examples/checker) verifies each check and signs the answer; what you write is the read:

```go
c, err := checker.New(checker.Config{
	Audiences: map[string]string{"orders.refund": audience}, // what defining the action printed
	TenantId:  tenantId,
	Keys:      keys,   // pgmandate's published keys, as for a receiver
	Signer:    signer, // the checker's own key; its public half is set on the action
	Source:    sign.SourceSystemOfRecord,
	Facts: func(ctx context.Context, check sign.Check) (any, any, error) {
		order, ok := shop.Order(orderIdIn(check.Payload)) // read only, never write
		if !ok {
			return nil, map[string]any{"code": "no_such_order"}, nil // a refusal: a person decides
		}
		return map[string]any{"amount_paid": order.Paid, "order_age_days": order.AgeDays()}, nil, nil
	},
})
```

A mandate can then say `facts.amount_paid <= 50 && facts.order_age_days <= 30`, and an action can be held to facts only.

[examples/checker](../examples/checker) is a reference checker in Go: it does all of the above for one or more actions, each under its own audience, and calls one function you write to read the facts. When an action's check URL changes, or it is defined again after removal, its audience is drawn anew, and the checker answers nothing for it until it is given the new one.
