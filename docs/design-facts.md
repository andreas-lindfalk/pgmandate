# Facts a system attests

Status: proposed, 1 December 2026. Roadmap item 4 ([roadmap.md](roadmap.md#for-the-dry-run)). Not built. When the code differs from this note, one of them is wrong.

A condition reads the payload, and the agent writes the payload. So today a mandate decides on the agent's claims: an agent that is wrong, or steered by text it read, writes an amount of 40 for an order of 4,000, and a mandate that allows up to 50 allows it. The receiver re-checks before it writes, which keeps the effect safe; the decision, the dry run's figures, a try and a mandate's spend still rest on what the agent wrote. And an action that carries only ids, the narrow pattern a receiver should take, leaves a condition nothing to read at all ([feedback.md](feedback.md#1-december-2026-mandates-should-decide-on-attested-facts)).

This note adds **facts**: values the system that holds the data vouches for, asked for before any mandate decides, signed by that system, kept with the proposal, and read by conditions as `facts.*`.

## Example

An action `orders.refund` takes `{"order": "<id>", "customer": "<id>"}`. Its owner declares the facts its checker answers with:

```json
{"type": "object",
 "required": ["amount_paid", "order_age_days", "earlier_refunds"],
 "properties": {
   "amount_paid": {"type": "number"},
   "order_age_days": {"type": "integer"},
   "earlier_refunds": {"type": "integer"}}}
```

and a mandate with the condition `facts.amount_paid <= 50 && facts.order_age_days <= 30 && facts.earlier_refunds == 0`.

The agent proposes the two ids. pgmandate asks the checker; the checker reads the order and the customer's history in its own records and answers `{"amount_paid": 40, "order_age_days": 12, "earlier_refunds": 0}`, signed. The mandate decides on those. Had the agent also claimed an amount in its payload, and the action paired that field with `facts.amount_paid`, a claim that differs would hold the proposal for a person.

## What an owner declares, per action

| Field | Meaning |
|---|---|
| `facts_schema` | the JSON schema of the facts a check answers with. An action without one is never checked, and behaves as today |
| `check_url` | where checks go: an absolute `https` URL, held to the same checks as a connector's address (private addresses only when the operator allows them, no redirects followed, the address checked at the connection made). It is **independent of the connector**: an action not connected yet (connector `none`) may have a checker, since a check is read-only. That is how a dry run gets facts before any receiver writes. The database draws a **check audience** for it, `pgm:<tenant>:<key>:<random>`, apart from the connector's audience and redrawn whenever the URL changes, as a connector's is |
| `fact_keys` | the public Ed25519 keys whose signature on facts is accepted, as `kid` and key. Set by the owner, logged by digest when they change, several at once for a rotation. pgmandate never fetches them from the checker, so whoever controls the checker's host cannot change whose facts are believed |
| `fact_pairs` | optional: payload paths paired with fact paths, such as `amount` with `value`. A claim that disagrees with its fact holds the proposal for a person |
| `facts_only` | optional: conditions of mandates covering this action may read `facts.*` and `action`, and the payload fields named in `claim_fields`, nothing else. Refused at the grant, and checked again at every execution, since an owner may set it after a mandate was granted |
| `claim_fields` | under `facts_only`, the payload fields a condition may still read, such as a case reference or a category only the agent can give |
| `facts_valid_for` | how long facts hold for a mandate's decision, 1 minute to 24 hours, 15 minutes by default |
| `check_within` | how long a check may take, retries included, before the proposal is left to a person; 15 seconds to 1 hour, 5 minutes by default |
| `facts_from_record` | optional: a mandate allows a live proposal only on facts the checker answered from the system of record, not from a replica (below). Dry runs and the try may still use a replica's facts, marked so |

An embedded host may register an `Attest` function with a builtin action instead of a `check_url`: it reads the host's own records inside pgmandate's transaction, and its facts are recorded as attested by the host, without a signature, since the host is trusted as its `Apply` already is.

## The check

**pgmandate asks.** A `POST` to the action's `check_url`, signed with the server's key, with `Mandate-Timestamp`, `Mandate-Signature` and `Mandate-Check-Id` headers and this body:

```json
{"version": 1, "kind": "check", "audience": "<the action's check audience>", "tenantId": "...",
 "checkId": "...", "proposalId": "...", "action": "orders.refund",
 "payload": {"order": "o-1", "customer": "c-9"}, "payloadSha256": "...", "asOf": null, "notAfter": "..."}
```

**A check can never be taken for a delivery,** three ways over:
- it is signed under a prefix of its own that names the check audience, `pgmandate-check-v1.<audience>.`, not the delivery's `pgmandate-v2.`, so a delivery's signature check fails on it whatever the body says, and a checker can verify a check only with its own configured audience: one pointed at by another tenant's action cannot accept it by skipping a comparison;
- its `kind` is `check`, which a receiver following delivery contract v2 refuses;
- it carries no `Mandate-Delivery-Id` and no `deliveryId`, and the check audience is not the connector's.

The conformance test holds a receiver to refusing one.

**The checker verifies the request** before it reads anything, and keeps the check ids it has answered for the five minutes a check is valid, so a captured request is not answered twice: the signature, under pgmandate's published keys with the check prefix, and the timestamp within five minutes; `kind` is `check`; the audience and the tenant are the ones it was configured with, never taken from the request; the check id equals the header's; `notAfter` has not passed. It refuses anything else without answering facts, so it never tells its records to whoever can reach it.

**The checker answers** `200` with a body it signs with its own key:

```json
{"version": 1, "kind": "facts", "checkId": "...", "audience": "...", "tenantId": "...",
 "proposalId": "...", "action": "orders.refund", "payloadSha256": "...", "asOf": null, "source": "system_of_record",
 "facts": {"amount_paid": 40, "order_age_days": 12, "earlier_refunds": 0},
 "checkedAt": "2026-12-01T12:00:03Z"}
```

and a header `Mandate-Facts-Signature: t=<checkedAt unix>,kid=<kid>,sig=<base64>` over `pgmandate-facts-v1.` + the timestamp + `.` + the exact body bytes. The prefix keeps a checker's signature from ever being read as one over anything else. The body echoes the proposal, the action and the payload's digest, so signed facts say which payload they were checked for: kept apart from pgmandate, they still cannot be moved to another proposal or another payload and verify.

**pgmandate accepts the facts only when:**
- the signature verifies under a key in the action's `fact_keys`, and `t` equals `checkedAt`;
- the check id, audience, tenant, proposal, action and payload digest are this check's;
- `checkedAt` is no more than a minute ahead of the database's clock, and no older than `facts_valid_for`;
- the body is at most 16 kB, counted while it is read, not after;
- every key of the body, not only of the facts, is one a reader reads one way (the payload's rule), so pgmandate and someone checking the signed bytes later cannot read two different proposals out of them;
- the facts fit `facts_schema`.

A body that fails any of these is never stored or shown, only its failure code: with private connectors allowed, an owner pointing a checker at an internal address would otherwise read what it answers. A checker's refusal reason is kept and shown to people, never to the agent, as a receiver's is. Anything else is a failed check, with a code: `unreachable`, `bad_signature`, `unknown_key`, `wrong_check`, `stale`, `too_large`, `schema`. A checker may also answer `{"kind": "refused", "reason": {...}}`, signed, for a payload that names nothing it holds: that ends the check as `refused`, and the proposal waits for a person.

**A check is read-only.** The checker must have no effect, however often it is asked. It gets the agent's payload, which is untrusted input, as a receiver does.

**As of a time, for a replay.** A check asks for the facts as they are now. A dry run that replays past cases needs them as they were at the case's cutoff: today's facts would show an order already refunded, and an age counted to today. So a dry run's proposal may carry an `asOf` time, which the agent states on `propose` and which is refused on a live proposal, and refused when it is after the proposal was made: the database holds it, and a checker refuses an `asOf` in its own future. The check request carries it, and the checker answers with the facts as of that time, echoing `asOf` in what it signs, or refuses (`no_as_of`) when it cannot answer for the past. Facts as of a fixed time describe the past and do not go stale, so `facts_valid_for` does not apply to them; in return they may be the basis only of a dry run's *would allow*, never of an execution, which the database holds. The time is the agent's word, and is shown beside the facts; the try reports judgements on as-of facts apart from the rest, since the time they are as of was chosen by the agent.

**Where the facts come from.** A checker may read the system of record, or a copy of it, such as an analytics store that is partly derived. The key says which checker signed; the signed `source`, `system_of_record` or `replica`, says what it read. The reviewer and the export see it. An owner who sets `facts_from_record` has mandates allow live proposals only on facts from the system of record.

**Reaching the checker.** A checker is reached as a receiver is, and has the same trouble behind cloud IAM or on a private network. When deliveries get an ID token, an auth header or an allowlist of private hosts (roadmap item 11), checks get the same.

## When checks run, and the proposal's states

Every proposal of an action that declares facts is checked, live or dry, whatever its mandates read and whether or not a mandate could ever allow it: a reviewer needs the facts most on a high-risk or flagged proposal, and the mismatches, the dry run's figures and a later try all need them. Records of no action are not checked. An action that declares none is not checked, and keeps its speed.

The proposal's status does not change: a proposal waits while its check runs, as it does today. What is new is beside it:

1. **Propose** stores the proposal and, in the same transaction, a check job when the action declares facts, in place of the execution job. The agent's answer says the facts are being checked.
2. **The check job,** on a queue of its own like deliveries, so a slow checker holds up no decisions or deliveries, posts, verifies and stores the result as an attestation (below), retrying a failure that may pass (`unreachable`, a 5xx) until `check_within` runs out. Then, in the transaction that stores the result, it queues the execution job, for a proposal that is a candidate, as Propose does today. One check per proposal runs at a time. Tenants share the check queue's workers, as they share delivery's, so a checker that never answers delays other tenants' checks up to its `check_within`; a fair share per tenant comes with delivery's (roadmap, "Scale"). A host that runs the kernel without a queue calls `Kernel.CheckFacts` before `ExecuteProposal`.
3. **The execution** asks the mandates as today, with the facts. The gate (the one `Execute` and the try share) leaves the proposal to a person, with a reason the inbox and the agent read:
   - `facts_missing`: the action declares facts and none were attested for this payload (the check failed, was refused, or has not answered);
   - `facts_stale`: the newest facts are older than `facts_valid_for`, counted from the earlier of the checker's `checkedAt` and pgmandate's `answered_at`;
   - `facts_key_removed`: the key that signed them is no longer in the action's `fact_keys`, so removing a leaked key stops its facts at once;
   - `facts_mismatch`: a claim differs from the fact it is paired with.
4. **A person** sees the facts beside the claims and decides as today. Stale facts do not block a person, who is the judge, but are shown as stale with a *Check again* button, which runs a new check, refused while one runs. An approval with an edit changes the payload, so the facts no longer hold for it: they are shown as checked for the payload as proposed, the delivery carries none, and the receiver works from its own records. The receiver checks again when it writes, whoever decided.

A dry run runs the same steps, and *would allow* is decided on its facts.

## What is kept

A table of its own, **`mandate.attestations`**, one row per check, append-only, scoped by tenant with row level security, removed with its tenant:

| Column | |
|---|---|
| `proposal_id`, `check_id` | which proposal, which check |
| `payload_sha256` | the digest of the payload the facts were checked for |
| `as_of`, `source` | the time the facts are as of, for a replay, or none for now; and whether the checker read the system of record or a replica |
| `requested_at`, `answered_at` | the database's clock |
| `checked_at` | the checker's `checkedAt`, as it signed it, so freshness is counted without reading the signed body |
| `outcome` | `attested`, `refused` or `failed`, with the failure's code |
| `facts`, `facts_sha256` | the facts as `jsonb`, and the digest of their canonical form |
| `key_id` | the key that signed, or `host` for an embedded host's facts |
| `signed_body`, `signature` | the exact bytes the checker signed, and the header, so anyone can verify the facts later without pgmandate |

A proposal's facts are those of its newest completed check, if that check attested them. A newer check that was refused, or failed for any reason but `unreachable`, means the proposal has no facts: a checker that withdraws its answer, or a record gone since, is not outvoted by an older answer. Only a check that could not reach the checker leaves an earlier, still fresh attestation in place. A re-check adds a row; nothing is changed or removed.

**The basis** an execution or a *would allow* records gains `facts: {attestationId, sha256, keyId, checkedAt}`, and its log event carries the same. The record then says: allowed by mandate X, on facts attested by key K at time T. The log names the facts by digest, never by value, as it does the payload.

## Conditions over facts

The CEL subset gains a third root, `facts`: `facts.value <= 100000`, `has(facts.region)`, under the same rules as `payload` (literals only, three-valued logic, only true allows). A plan's path may start with `"facts"`.

- **At the grant,** a condition's `facts.*` fields are checked against the `facts_schema` of the actions it covers, as `payload.*` fields are against the payload schema. Under `facts_only`, a condition that reads a payload field not in `claim_fields` is refused.
- **Both evaluators** read facts: the service's `Plan` and the database's `mandate.condition_holds`, which gains a fourth argument, the facts. A missing `facts` object is unknown, as a missing field is, so a condition over facts never allows a proposal that has none.
- **The differential test and the fuzz targets** generate facts beside payloads, and the try's comparison with real executions runs with checks answered by a fake checker.

## What the database holds

The rules here are checked twice, as every rule is:

- `basis_holds` gains the proposal and the facts: when the action declares a `facts_schema`, the basis must cite an `attested` attestation of this proposal, checked for the payload being executed (its `payload_sha256`), younger than `facts_valid_for` by the database's clock from the earlier of `checked_at` and `answered_at`, signed by a key still in the action's `fact_keys` (or `host` for an embedded host's action), with the digest the basis cites; the condition is evaluated over the payload and those facts; no pair disagrees (compared as conditions compare, so `50` and `50.0` agree); and under `facts_only` the plan reads no payload path outside `claim_fields`.
- Only the system writes an attestation, for a proposal of its tenant, and an `attested` row has facts, a digest and a key; nothing updates or deletes one. An answer that arrives after its proposal was decided is still stored, as what the checker said, and is never a basis: a basis is checked only for a pending proposal.

**Only in the service:** the signature, since Postgres has no Ed25519; that the facts fit `facts_schema`; and that the digests are the canonical forms. The signed bytes are kept so that anyone can check the signature outside the database. The threat model will say so when this is built, and that a session that declares itself the system could write an attestation, as it can open a delivery's attempt today; the signed bytes are how such a row is caught.

## Delivery, and the receiver checking again

A delivery's body gains `facts: {sha256, keyId, checkedAt, values}`, the facts the decision rested on, so a receiver compares without asking again. Delivery contract v2 gains the field; nothing changes meaning.

The receiver reads its records again when it writes. When they moved beyond what the decision rested on, it refuses, final, with `{"outcome": "refused", "refusal": {"code": "facts_changed", ...}}`. Its answer may carry a result per fact, `{"amount_paid": "same", "order_age_days": "changed"}`, which pgmandate keeps with the delivery and exports.

## Who sees what

- **The reviewer** sees the facts beside the claims, the pairs that disagree marked, the key that signed and when, and whether they are stale. Facts are the system's own data and are shown, escaped, as the payload is. They are never sent to a chat channel.
- **The agent** reads whether its proposal's facts were attested, failed or are being checked, and that a proposal is held because its claims disagree with the facts, but not which: told the path, an agent could try value after value until no mismatch is reported, and learn a fact from records it may not read. Proposals held for a mismatch count among its refusals (roadmap item 5), so probing shows.
- **The export** gives each proposal its facts, their digest, key, time, source and `asOf`, the check's outcome, and the paths that disagreed. `-with-signatures` adds the signed bytes and signature. The share of proposals whose claims disagreed with their facts, per action, agent and model, is the agent's accuracy on facts, without a hand-built answer key. It counts only claims paired with a fact: a claim no pair names is never compared. An evaluation that wants the figure pairs every field the agent claims and the checker can answer for.

## The try

The try judges each proposal with the facts a mandate deciding at the time would have had: the newest attestation answered within `facts_valid_for` after the proposal was made, checked for its payload. Facts checked later, as by *Check again* hours after, are not used, and freshness is measured against the time of the proposal, not today, or every past proposal would be stale. A proposal of an action that declares facts but has none of that kind (made before checks, or its check failed) is left with `facts_missing`, and the answer counts those apart, so a draft over a record without facts reads as "not measured", not as "would allow nothing". A draft that reads no facts judges such proposals on their payload, as today, and the answer says how many were judged on claims. For an edit, the payload a person approved was never checked, so a draft that reads facts cannot say whether it would have been allowed.

## What it does not do

- **Make a claim true.** A fact is what the checker's records say at the time. A checker that is wrong, or compromised, attests wrong facts, and mandates decide on them; its key is as sensitive as the receiver's credential, and usually held by the same service.
- **Replace the receiver's own check.** Facts go stale; the receiver checks again when it writes.
- **Read the agent's prose.** Facts come from records, and the rationale and evidence stay claims.
- **Run without a checker.** An action with a `facts_schema` and no checker leaves every proposal to a person, which is what an owner asks for by declaring facts without saying where they come from.

## Migration

A new migration:
- adds the action columns, with the check audience drawn by the actions guard, `mandate.attestations` with its policy, guard and cascade, and an `as_of` column on proposals, set at insert, only on a dry run, and never changed;
- replaces `valid_condition_path` and `valid_condition_node`, so a plan may name `facts` paths and `has` on them, and `condition_value` and `condition_holds`, which gain the facts as a fourth argument, the `has` branch included;
- adds a `basis_holds` that takes the proposal, and replaces `proposals_on_update`, which calls it.

Existing actions declare no facts and behave as before; existing mandates' plans read no facts and stay valid; existing proposals have no attestations, and only matter to a try, which counts them apart. A server one version older survives the migration for every action without facts, since nothing it reads or writes for them changes meaning; an owner declares facts on an action once every server runs the new version, since an older one queues an execution where a check is due, and the database then refuses its basis, leaving the proposal to a person.

## Tests

- The check, end to end against a test checker: facts accepted; each failure code; a refusal; a retry that passes; `check_within` running out; a check answered after the proposal was decided, stored and never a basis; a high-risk proposal checked though no mandate could allow it.
- The newest completed check decides: a newer refusal or failure, other than `unreachable`, outweighs an older attestation.
- The gate: `facts_missing`, `facts_stale`, `facts_key_removed`, `facts_mismatch`, each also refused straight against the database; facts checked for another payload, or attached to another proposal, refused as a basis.
- The check protocol: a check signed with the delivery prefix refused by the checker, and a delivery's verifier refusing a check; a check for another audience or another tenant refused by the reference checker, and by the conformance test; a check id answered twice refused; a body over 16 kB, or with a duplicate key anywhere, refused and not stored; facts echoing another proposal, action, payload or `asOf` refused; `t` unequal to `checkedAt` refused.
- As of a time: `asOf` refused on a live proposal, and after the proposal was made; as-of facts never stale for a dry run, and refused by the database as the basis of an execution; a checker's `no_as_of` refusal.
- The source: `facts_from_record` refusing a replica's facts for a live allowance, and the try and dry runs marking them.
- Conditions over facts: the hand-written table and the differential and fuzz tests with a `facts` root; `facts_only` at the grant and at an execution after it was turned on.
- The basis: an execution cites facts, a *would allow* cites them, and the database refuses a basis that cites another proposal's facts, stale facts or a wrong digest.
- RLS: another tenant neither reads nor writes an attestation.
- The try with facts, and its comparison with real executions with a fake checker.
- The conformance test: a receiver refuses a check as a delivery, and a checker's facts verify and have no effect, however often asked.
- The model test: a check step, and attempts to write an attestation as an agent, a person and another tenant.

## Order of building

1. **The check and the facts,** with the action fields, the table, the gate and the basis: a dry run gets facts, and *would allow* rests on them.
2. **Conditions over facts,** in both evaluators, with `facts_only`.
3. **What people and the agent see,** the export and its accuracy figure.
4. **The try with facts.**
5. **The receiver side:** the delivery carrying the facts, `facts_changed`, the result per fact, and the kit's check handler with the conformance test (roadmap item 6).
6. **`Attest`** for an embedded host.

The first step alone lets the pre-pilot point a read-only checker at its data and see its dry runs decided on facts.

## Open, for review

- **Keys per action or per checker.** Per action is simplest and logged with the action; a checker serving many actions repeats its key. A tenant-level list of checkers could come later.
- **Pairs compared by equality only.** A tolerance (within 1%) or a direction (the claim may be lower than the fact) may be wanted for amounts; equality first.
- **Whether a person's approval re-checks** when facts are stale, rather than offering it. Offering keeps a person in charge; a pilot will say whether stale approvals happen.
- **Facts are personal data too,** as payloads are; they are erased and retained with them (roadmap item 9).
