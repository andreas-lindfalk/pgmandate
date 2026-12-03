# Facts a system attests

Status: steps 1 and 2 built, 1 December 2026, in 0.2.0 (below, "Building it in steps"); steps 3 to 5 proposed. Roadmap item 4 ([roadmap.md](roadmap.md#now)). When the code differs from this note, one of them is wrong.

A condition reads the payload, and the agent writes the payload. So today a mandate decides on the agent's claims: an agent that is wrong, or steered by text it read, writes an amount of 40 for an order of 4,000, and a mandate that allows up to 50 allows it. The receiver re-checks before it writes, which keeps the effect safe; the decision, the dry run's figures, a try and a mandate's spend still rest on what the agent wrote. And an action that carries only ids, the narrow pattern a receiver should take, leaves a condition nothing to read at all ([feedback.md](feedback.md#1-december-2026-mandates-should-decide-on-attested-facts)).

This note adds **facts**: values the system that holds the data vouches for, asked for before any mandate decides, signed by that system, kept with the proposal, and read by conditions as `facts.*`.

## Example

An action `orders.refund` takes `{"order": "<id>", "customer": "<id>"}`. Its owner declares the facts its checker answers with:

```json
{"type": "object",
 "required": ["amount_paid", "order_age_days"],
 "properties": {
   "amount_paid": {"type": "number"},
   "order_age_days": {"type": "integer"}}}
```

and a mandate with the condition `facts.amount_paid <= 50 && facts.order_age_days <= 30`.

The agent proposes the two ids. pgmandate asks the checker; the checker reads the order in its own records and answers `{"amount_paid": 40, "order_age_days": 12}`, signed. The mandate decides on those. Had the agent also claimed an amount in its payload, and the action paired that field with `facts.amount_paid`, a claim that differs would hold the proposal for a person.

## What an owner declares, per action

| Field | Meaning |
|---|---|
| `facts_schema` | the JSON schema of the facts a check answers with. An action without one is never checked, and behaves as today |
| `check_url` | where checks go: an absolute `https` URL, held to the same checks as a connector's address (private addresses only when the operator allows them, no redirects followed, the address checked at the connection made). It is **independent of the connector**: an action not connected yet (connector `none`) may have a checker, since a check is read-only. That is how a dry run gets facts before any receiver writes. The database draws a **check audience** for it, `pgm:<tenant>:<key>:<random>`, apart from the connector's audience and redrawn whenever the URL changes, as a connector's is |
| `fact_keys` | the public Ed25519 keys whose signature on facts is accepted, as `kid` and key. Set by the owner, logged by digest when they change, several at once for a rotation. pgmandate never fetches them from the checker, so whoever controls the checker's host cannot change whose facts are believed |
| `fact_pairs` | optional: payload paths paired with fact paths, such as `amount` with `amount_paid`. A pair disagrees when both are present and differ, compared as conditions compare (`50` and `50.0` agree), and when only one of the two is present: an agent that leaves out a paired claim, or a checker that leaves out a paired fact, is not taken on trust. A pair disagreeing holds the proposal for a person. Pair a field only where the agent always claims it, and pair raw facts (an id, a state, an amount as recorded), not worked-out ones (days since, seconds between, earlier counts): a value the agent and the checker work out differently disagrees though neither is wrong, and the share that disagree then measures definitions, not the agent. A worked-out value is the checker's to answer, defined in the facts schema, for conditions over facts to read ([receivers.md](receivers.md#writing-a-checker)) |
| `facts_only` | optional: conditions of mandates covering this action may read `facts.*` and `action`, and the payload fields named in `claim_fields`, nothing else. Refused at the grant, and checked again at every execution, since an owner may set it after a mandate was granted |
| `claim_fields` | under `facts_only`, the payload fields a condition may still read, such as a case reference or a category only the agent can give |
| `facts_valid_for` | how long facts hold for a mandate's decision, 1 minute to 24 hours, 15 minutes by default |
| `check_within` | how long a check may take, retries included, before the proposal is left to a person; 15 seconds to 1 hour, 5 minutes by default, and never longer than `facts_valid_for` |
| `facts_from_record` | optional: a mandate allows a live proposal only on facts the checker answered from the system of record, not from a replica (below). Dry runs may still use a replica's facts, and the try counts those apart |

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
 "facts": {"amount_paid": 40, "order_age_days": 12},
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

A body that fails any of these is never stored or shown, only its failure code: with private connectors allowed, an owner pointing a checker at an internal address would otherwise read what it answers. A checker's refusal reason is kept and shown to people, never to the agent, as a receiver's is. Anything else is a failed check, with a code: `unreachable`, `timeout`, `checker_error`, `bad_signature`, `unknown_key`, `wrong_check`, `stale`, `too_large`, `schema`. A checker may also answer `{"kind": "refused", "reason": {...}}`, signed, for a payload that names nothing it holds: that ends the check as `refused`, and the proposal waits for a person.

**A check is read-only.** The checker must have no effect, however often it is asked. It gets the agent's payload, which is untrusted input, as a receiver does.

**As of a time, for a replay.** A check asks for the facts as they are now. A dry run that replays past cases needs them as they were at the case's cutoff: today's facts would show an order already refunded, and an age counted to today. So a dry run's proposal may carry an `asOf` time, which the agent states on `propose` and which is refused on a live proposal, and refused when it is after the proposal was made: the database holds it, and a checker refuses an `asOf` in its own future. The check request carries it, and the checker answers with the facts as of that time, echoing `asOf` in what it signs, or refuses (`no_as_of`) when it cannot answer for the past. Facts as of a fixed time describe the past and do not go stale, so `facts_valid_for` does not apply to them; in return they may be the basis only of a dry run's *would allow*, never of an execution, which the database holds. The time is the agent's word, and is shown beside the facts; the try reports judgements on as-of facts apart from the rest, since the time they are as of was chosen by the agent.

**Where the facts come from.** A checker may read the system of record, or a copy of it, such as an analytics store that is partly derived. The key says which checker signed; the signed `source`, `system_of_record` or `replica`, says what it read. The reviewer and the export see it. An owner who sets `facts_from_record` has mandates allow live proposals only on facts from the system of record.

**Reaching the checker.** A checker is reached as a receiver is, and has the same trouble behind cloud IAM or on a private network. When deliveries get an ID token, an auth header or an allowlist of private hosts (roadmap item 11), checks get the same.

## When checks run, and the proposal's states

Every proposal of an action that declares facts is checked, live or dry, whatever its mandates read and whether or not a mandate could ever allow it: a reviewer needs the facts most on a high-risk or flagged proposal, and the mismatches, the dry run's figures and a later try all need them. Records of no action are not checked. An action that declares none is not checked, and keeps its speed.

The proposal's status does not change: a proposal waits while its check runs, as it does today. What is new is beside it:

1. **Propose** stores the proposal and, in the same transaction, a check job when the action declares facts, in place of the execution job. The agent's answer says the facts are being checked.
2. **The check job,** on a queue of its own like deliveries, so a slow checker holds up no decisions or deliveries, posts, verifies and stores the result as an attestation (below), retrying a failure that may pass (`unreachable`, `timeout`, `checker_error`) until `check_within` runs out. An attempt waits a third of `check_within` for its answer, at least 15 seconds and at most a minute, so that a checker slow once is tried again in time. Then, in the transaction that stores the result, it queues the execution job, for a proposal that is a candidate, as Propose does today. One check per proposal runs at a time. Tenants share the check queue's workers, as they share delivery's, so a checker that never answers delays other tenants' checks up to its `check_within`, holding a worker up to a minute an attempt; a fair share per tenant comes with delivery's (roadmap, "Scale"). A host that runs the kernel without a queue calls `Kernel.CheckFacts` before `ExecuteProposal`.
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

A proposal's facts are those of its newest completed check, if that check attested them. A newer check that was refused, or failed in a way a retry would not pass, means the proposal has no facts: a checker that withdraws its answer, or a record gone since, is not outvoted by an older answer. Only a check that got no answer (`unreachable`, `timeout`, `checker_error`) completed nothing, and leaves an earlier, still fresh attestation in place. The database says which checks completed in one function, `mandate.check_completed`, which every read of the newest completed check uses; the service's twin is `facts.Completed`. A re-check adds a row; nothing is changed or removed.

**The basis** an execution or a *would allow* records gains `facts: {attestationId, sha256, keyId, checkedAt}`, and its log event carries the same. The record then says: allowed by mandate X, on facts attested by key K at time T. The log names the facts by digest, never by value, as it does the payload.

## Conditions over facts

The CEL subset gains a third root, `facts`: `facts.value <= 100000`, `has(facts.region)`, under the same rules as `payload` (literals only, three-valued logic, only true allows). A plan's path may start with `"facts"`.

- **At the grant,** a condition's `facts.*` fields are checked against the `facts_schema` of the actions it covers, as `payload.*` fields are against the payload schema. Under `facts_only`, a condition that reads a payload field not in `claim_fields` is refused.
- **Both evaluators** read facts: the service's `Plan` and the database's `mandate.condition_holds`, which gains a fourth argument, the facts. A missing `facts` object is unknown, as a missing field is, so a condition over facts never allows a proposal that has none.
- **The differential test and the fuzz targets** generate facts beside payloads, and the try's comparison with real executions runs with checks answered by a fake checker.

## What the database holds

The rules here are checked twice, as every rule is:

- `basis_holds` and `proposals_facts_hold` together (step 2 settles how: `basis_holds` reads the facts of the attestation the basis cites, and `proposals_facts_hold` pins that attestation to the proposal): when the action declares a `facts_schema`, the basis must cite an `attested` attestation of this proposal, checked for the payload being executed (its `payload_sha256`), younger than `facts_valid_for` by the database's clock from the earlier of `checked_at` and `answered_at`, signed by a key still in the action's `fact_keys` (or `host` for an embedded host's action), with the digest the basis cites; the condition is evaluated over the payload and those facts; no pair disagrees (compared as conditions compare, so `50` and `50.0` agree); and under `facts_only` the plan reads no payload path outside `claim_fields`.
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

This section describes the end state, from step 2; step 1's try is set out under "Building it in steps".

The try judges each proposal with the facts a mandate deciding at the time had: those of the check the execution followed, which is the proposal's first completed check, if it attested facts for its payload. Facts checked later, as by *Check again* hours after, are not used, and freshness is not measured against today, or every past proposal would be stale. A proposal whose facts were signed by a key since removed from `fact_keys` is counted apart rather than judged `facts_key_removed`: a key rotation is not a reason a rule would have refused. A proposal of an action that declares facts but has none of that kind (made before checks, or its check failed) is left with `facts_missing`, and the answer counts those apart, so a draft over a record without facts reads as "not measured", not as "would allow nothing". A draft that reads no facts judges such proposals on their payload, as today, and the answer says how many were judged on claims. For an edit, the payload a person approved was never checked, so for an action with facts the try cannot say whether it would have been allowed: the answer is unknown, not no.

## What it does not do

- **Make a claim true.** A fact is what the checker's records say at the time. A checker that is wrong, or compromised, attests wrong facts, and mandates decide on them; its key is as sensitive as the receiver's credential, and usually held by the same service.
- **Replace the receiver's own check.** Facts go stale; the receiver checks again when it writes.
- **Read the agent's prose.** Facts come from records, and the rationale and evidence stay claims.
- **Run without a checker.** An action with a `facts_schema` and no checker leaves every proposal to a person, which is what an owner asks for by declaring facts without saying where they come from.

## Migration

This section describes the end state, after step 2; step 1's migration, `0014`, is set out under "Building it in steps" and leaves `proposals_on_update` as it is. The end state:
- adds the action columns, with the check audience drawn by the actions guard, `mandate.attestations` with its policy, guard and cascade, and an `as_of` column on proposals, set at insert, only on a dry run, and never changed;
- replaces `valid_condition_path` and `valid_condition_node`, so a plan may name `facts` paths and `has` on them, and `condition_value` and `condition_holds`, which gain the facts as a fourth argument, the `has` branch included;
- has the database evaluate a mandate's condition over the facts at an execution: `basis_holds` reads them from the check the basis cites, and step 1's facts trigger pins that check to the proposal, so `proposals_on_update` is left as it is (step 2).

Existing actions declare no facts and behave as before; existing mandates' plans read no facts and stay valid; existing proposals have no attestations, and only matter to a try, which counts them apart. A server one version older survives the migration for every action without facts, since nothing it reads or writes for them changes meaning; an owner declares facts on an action once every server runs the new version, since an older one queues an execution where a check is due, and the database then refuses its basis, leaving the proposal to a person.

## Tests

- The check, end to end against a test checker: facts accepted; each failure code; a refusal; a retry that passes; `check_within` running out; a check answered after the proposal was decided, stored and never a basis; a high-risk proposal checked though no mandate could allow it.
- The newest completed check decides: a newer refusal or failure, other than `unreachable`, `timeout` or `checker_error`, outweighs an older attestation; the service and the database agree on every failure code.
- The gate: `facts_missing`, `facts_stale`, `facts_key_removed`, `facts_mismatch`, each also refused straight against the database; facts checked for another payload, or attached to another proposal, refused as a basis.
- The check protocol: a check signed with the delivery prefix refused by the checker, and a delivery's verifier refusing a check; a check for another audience or another tenant refused by the reference checker, and by the conformance test; a check id answered twice refused; a body over 16 kB, or with a duplicate key anywhere, refused and not stored; facts echoing another proposal, action, payload or `asOf` refused; `t` unequal to `checkedAt` refused.
- As of a time: `asOf` refused on a live proposal, and after the proposal was made; as-of facts never stale for a dry run, and refused by the database as the basis of an execution; a checker's `no_as_of` refusal.
- The source: `facts_from_record` refusing a replica's facts for a live allowance, and the try counting apart the dry runs judged on them.
- Conditions over facts: the hand-written table and the differential and fuzz tests with a `facts` root; `facts_only` at the grant and at an execution after it was turned on.
- The basis: an execution cites facts, a *would allow* cites them, and the database refuses a basis that cites another proposal's facts, stale facts or a wrong digest.
- RLS: another tenant neither reads nor writes an attestation.
- The try with facts, and its comparison with real executions with a fake checker.
- The conformance test: a receiver refuses a check as a delivery, and a checker's facts verify and have no effect, however often asked.
- The model test: a check step, and attempts to write an attestation as an agent, a person and another tenant.

## Building it in steps

Each step lands on `main` on its own, with its tests, and is usable before the next.

### Step 1: the check, the facts and the pairs

**What it gives.** An action's checker answers for every proposal, the facts are kept and exported, and a claim that disagrees with the fact it is paired with holds the proposal for a person. Mandates still read the payload, as today. But where every field a condition reads is paired with a fact, a proposal whose claims disagree never reaches a mandate, so whatever a mandate allows, it allowed on claims that equal what the system holds. For an evaluation whose agent writes its claims out, that is a rule decided on facts, without touching the evaluators. And the share of attested proposals whose claims disagree with their facts, held or not, is the agent's accuracy on facts.

What it does not give: a condition over `facts.*`, so a mandate on an action that carries only ids still has nothing but the ids to read. That is step 2.

**In:**
- **The action's fields:** `facts_schema`, `check_url` (independent of the connector, so an action not connected yet may have one), the check audience the database draws for it, `fact_keys`, `fact_pairs`, `facts_valid_for` and `check_within`. On the people API's action, on `pgmandate action define` (`-facts-schema`, `-check-url`, `-fact-keys`, `-fact-pairs`, `-facts-valid-for`, `-check-within`) and in the web app's action form.
- **As of a time:** `asOf` on `propose`, for a dry run only and never after the proposal is made, kept on the proposal and never changed. It is part of what the idempotency key names, with the action and the payload, so the same key with another `asOf` is a conflict, not a repeat.
- **The check:** the request, signed under `pgmandate-check-v1.<audience>.`; the response, verified against `fact_keys`; every rule of acceptance above; a job on a queue of its own (`checks`, a new River queue in `pkg/jobs`) with retries until `check_within`; one check per proposal at a time; the newest completed check decides. Every attempt is a check of its own, with a new check id and its own row, a failure included, so a checker that keeps the ids it answered never refuses a retry whose first answer was lost. Failed bodies are never stored or shown. `check_within` may not be longer than `facts_valid_for`, so facts a retry brings are fresh when the execution that follows reads them.
- **`Kernel.CheckFacts`,** for a host that runs the kernel without a queue, called before `ExecuteProposal`; without it such a host's proposals would all wait with `facts_missing`.
- **`mandate.attestations`,** with its policy, guard and cascade, as above.
- **The gate:** `facts_missing`, `facts_stale`, `facts_key_removed` and `facts_mismatch`, in the gate `Execute` and the try share, so a try sees them too. The try uses the facts of the proposal's first completed check, the one the execution followed, so it gives the same reasons an execution did; it counts apart the proposals of an action with facts that have none, and those whose facts were signed by a key since removed; and for an edit on an action with facts its answer is unknown, since the edited payload was never checked.
- **The database:** a trigger of its own on proposals, so `proposals_on_update` is left as it is, refuses `executed` or `would_allow` for an action that declares facts unless the basis cites the proposal's newest completed check, which attested facts for this payload and as of the proposal's own `asOf`, signed by a key still in `fact_keys`, fresh (or as of a time, and then only for a dry run), with no pair that disagrees. Two more triggers hold `as_of`: one that runs after `proposals_insert`, once the dry run is known, refusing it on a live proposal and after `created_at`; and one that refuses any change to it, as `proposals_keep_id` does for the id.
- **The basis and the log** carry the facts' digest, key, time and source.
- **What people and the agent see:** the export carries the facts, their digest, key, time, source and `asOf`, the check's outcome and the paths that disagree (`-with-signatures` adds the signed bytes), for every proposal whose facts were attested, whatever else held it, so the share that disagree counts high-risk and flagged proposals too, not only those the gate reached; the inbox shows the facts beside the payload, with the disagreeing paths marked and stale facts marked; the agent reads the facts' state, and that a proposal is held because claims disagree, without which.
- **A reference checker,** `examples/checker`, in Go: verifies a check, reads facts from a function the adopter writes, signs them, keeps the check ids it answered. The tests use it, and an adopter starts from it.
- **Shared code:** the HTTP client that checks a receiver's address at the connection made moves from `modules/deliveries` to `pkg/egress`, so checks and deliveries use the same one. The `sign` package gains both sides of the check: signing and verifying a check, and signing and verifying facts, so `examples/checker` and pgmandate use the same code.

**Where it lives:** a module of its own, `modules/facts`: the attestations, the check job and the verification. Wired in `kernel.go` in both directions, through small interfaces: the proposals module asks it for a proposal's facts, as it asks the actions module for an action, and queues a check where it queued an execution; the facts module queues the execution once a check completes, for a proposal that is a candidate.

**Out, for later steps:** conditions over `facts.*`, `facts_only`, `claim_fields` and `facts_from_record` (step 2); *Check again* and the side-by-side view beyond showing the facts (step 3); the delivery carrying the facts, `facts_changed`, the result per fact, and the receiver kit's check handler with the conformance test (step 4, with roadmap item 6); `Attest` for an embedded host (step 5).

**Migration `0014`:** the action columns, with the check audience drawn by the actions guard (replaced, with the fixed search path every function needs); `mandate.attestations`; `proposals.as_of`, set at insert, only on a dry run, never after `created_at`, never changed; the trigger that holds the facts at an execution or a *would allow*; `mandate.schema_level()` set to 14. Actions without facts behave as before, and a server one version older keeps working for them.

**Contract changes, all new fields:** the agent contract's `propose` gains `asOf`, and its proposal view the facts' state; the people API's Action gains the fact fields and its Proposal the facts; the decisions export gains the fields above. Delivery contract v2 is unchanged in this step.

**Tests:** a pair disagreeing when one side is missing, including a condition over `!has()` of a paired claim; a retry whose first answer was lost; the same key with another `asOf` refused; `as_of` on a live proposal, after `created_at`, and changed, each refused by the database; a host with no queue checking through `Kernel.CheckFacts`; the ones listed above that concern the check, the protocol, as-of times, the newest check deciding, the gate, the database's trigger, RLS on attestations, the export, and the try's freshness rule and its count of proposals without facts; plus the differential test against real executions, with the reference checker answering, so the try and an execution give the same reasons with facts in play; and the model test, with a check step and attempts to write an attestation as the agent, a person and another tenant.

**As built.** Step 1 is built as set out here, with these choices the note left open or that the building settled:
- The modules: `modules/facts` keeps the checks and runs them; the gate is in `modules/proposals` (`factsReason`, beside `executionGate`), the comparison of pairs in `modules/mandates` (`Disagreeing`), and both sides of the signatures in `sign` (`SignCheck`, `VerifyCheck`, `ReadCheck`, `SignFacts`, `VerifyFacts`).
- A check's signature header is `check-v1 kid=<key id> sig=<base64>`, so it is told from a delivery's `v2` at a glance as well as by its prefix.
- A failure code beside those listed: `bad_answer`, for a status other than 200, a body that is not a JSON object, a key that reads two ways, one not of the contract, or a value the database would not keep (a NUL, a number over 1000 digits, a string jsonb refuses). A 5xx, 408, 425 or 429 was `unreachable` and tried again; since migration `0016` it is `checker_error` (below). `t` unequal to `checkedAt` is `bad_signature`.
- The agent and the reviewer read *checking* only while a check may still be under way: the action's `check_within` from the proposal, and a minute for the queue. After that, a proposal with no check completed reads as failed.
- Every check, an unreachable one included, writes `proposal.checked` to the log: its outcome or failure, and for facts that verified their digest, key, time and source, never their values or a refusal's reason. The agent's history shows it.
- The database cannot compute the canonical digest of a payload, so it holds instead that a waiting proposal's payload is the one proposed (an edit comes only with a person's approval), and the service holds that a check's `payload_sha256` is that payload's digest.
- The agent's state is `checking`, `attested` or `failed`; a checker's refusal reads as `failed`, since its reason is for people.
- The try judges a proposal a mandate allowed on the check its basis cited, and any other on its first completed check, which is the one a queued execution follows; a host that checks again before executing, or an execution after the facts went stale, can differ, as design-trying.md says.
- The try's answer counts `WithoutFacts` (left with `facts_missing`), `FactsKeyRemoved` (judged on facts whose key was removed since), and `AsOfJudged` and `AsOfAllowed` (judged on facts as of a time the agent chose), in the API, `pgmandate try` and the web app.
- The reference checker answers for several actions, each under its own audience, since one checker usually stands beside one system with several actions.
- The action form in the web app has a section for facts, and the inbox shows the facts beside the payload, with each disagreeing pair as the claim against the fact. *Check again* is step 3.
- With no queue, `Kernel.CheckFacts` makes one attempt and ends the check; the host calls it again for another.

**Answered by the pre-pilot:** a checker over the copy of the data the agent already reads (an analytics store fed by the system's events) can answer every fact the candidate mandates decide on, as of each case's cutoff, by filtering on event time. The system of record cannot answer as of a month-old cutoff, since it keeps old versions for hours to days. So replays need `asOf` and read a copy (`source: replica`), and a live checker reads the system of record at now. A checker over the copy checks the agent's reading and arithmetic, not the data, which is what the accuracy figure measures. The pre-pilot can stand one up in about a day once this contract is fixed. Nothing in the scope changes.

### Step 2: conditions over facts

**What it gives.** A mandate's condition reads `facts.*` beside `payload.*` and `action`, so a rule decides on what the system holds: `facts.amount_paid <= 50 && facts.order_age_days <= 30`. An action that carries only ids, the narrow pattern a receiver should take, gets something to read. An owner can hold an action to facts only, so no condition of a mandate covering it reads a claim, and can require that live allowances rest on facts from the system of record. With step 1, the idea is complete: a mandate decides on facts, not on what the agent wrote.

**In:**
- **The condition.** The CEL subset gains a third root, `facts`, under the rules of `payload`: a field compared with a literal, `in`, `has()`, literals only, three-valued logic, only true allows. A plan's path may start with `"facts"`. Missing facts are unknown, as a missing field is, so a condition over facts never allows a proposal without them.
- **Both evaluators.** The service's `Plan` evaluates over the action, the payload and the facts; the database's `mandate.condition_holds` gains the facts as a fourth argument, and `condition_value` with it. The three-argument forms stay, calling the new ones with no facts, so a server one version older that calls them keeps working.
- **At the grant.** A condition's `facts.*` fields are checked against the facts schemas of the actions it covers, as `payload.*` fields are against their payload schemas: named by at least one, and of the literal's type. An action the mandate covers without facts then never meets that term, which fails closed.
- **What an owner declares, three more fields:** `facts_only`, `claim_fields` and `facts_from_record`, as the table above has them, each only with a facts schema. On the people API, `action define` (`-facts-only`, `-claim-fields`, `-facts-from-record`) and the action form.
- **`facts_only`** is checked at the grant: a condition that reads a payload field outside `claim_fields` of an action it covers is refused. It is checked again at every execution, since an owner may set it after a mandate was granted: such a mandate is passed over, as one whose condition does not hold, with the reason `condition_reads_claims` when no other mandate allows the proposal.
- **`facts_from_record`**: a live proposal is allowed only on facts with the source `system_of_record`; otherwise it waits, with the reason `facts_not_from_record`. Dry runs may still use a replica's facts. The try judges as an execution does: a past live proposal on a replica's facts is left with `facts_not_from_record`, and a dry run is judged on them and counted apart (`ReplicaJudged`, `ReplicaAllowed`), since live it would have waited.
- **The execution.** The gate passes the facts it judged to the mandates (`Resolve`), which evaluate each condition over them.
- **The database.** `basis_holds` keeps its signature and reads the facts from the attestation the basis cites, of the tenant and attested, and evaluates the condition over the payload and those facts; under `facts_only` it refuses a plan that reads a payload path outside `claim_fields`. `proposals_facts_hold` already pins the cited attestation to the proposal's newest completed check; it gains two refusals: a basis citing facts for an action that declares none, so a mandate's condition can never be evaluated over another proposal's facts, and, under `facts_from_record`, a live allowance on facts that are not from the system of record. `proposals_on_update` is left as it is. This settles what the end state left open (Migration, above).
- **Counts across proposals are not facts.** A checker reads its own records, so it does not see what pgmandate has allowed whose delivery has not landed: two proposals for one customer can each read "no earlier refunds" and each be allowed, minutes apart while the first delivery retries; and dry runs, which never write, all read the same. A limit across proposals ("at most one refund per customer in 90 days") is the action's cap per key ([design-limits-per-key.md](design-limits-per-key.md)), counted under the tenant's log lock; a tally of their own for dry runs waits for the case reference (roadmap item 5); the receiver checking again when it writes (step 4) is the last line. The guidance says so, and the examples count nothing across proposals.
- **A bound relative to a recorded value** ("the amount asked is at most the amount paid") is the checker's to answer: the check carries the payload, and the facts are pinned to its digest, so a checker can answer a fact over the payload, such as `requested_within_paid`, defined in the facts schema, for a condition to read with a literal. Conditions compare a field with a literal only, and stay so. Under `facts_only` such a fact needs no claim field.
- **What the agent is told.** `unmet` names a term over facts as the condition writes it, which the agent can read in its mandates anyway, but never the value the system holds: "facts.amount_paid <= 50 (a fact the system holds does not meet it)". People see the value, in the inbox and the export.
- **The try** evaluates a draft over the facts of the check it already judges by (the one the basis cited, or the first completed), and checks a draft against `facts_only` as a grant is checked.
- **The web app:** the grant form's help says that a condition may read `facts.*`, and the action form gains the three fields.

**As built.** Step 2 is built as set out here. The choices the building settled:
- `has()` reads a fact as it reads a payload field; a condition may not name the facts as a whole.
- `Plan.HoldsWith`, `EvaluateWith` and `UnmetWith` take the facts; the two-argument forms stay, over no facts. `Mandates.ResolveFor` resolves over a `Subject`: the action, the risk, the payload, the facts the gate judged, and the facts-only rule.
- `mandate.plan_reads_only` holds a plan to the claim fields, comparing paths as arrays of keys, so a key with a dot in it (`payload["a.b"]`) is never taken for the path `a.b`: it reads as a claim outside, and is refused. `ReadsOnly` in Go is the same, and a test holds the two together.
- Under `facts_only`, a mandate passed over appears in `unmet` as reading a field the action no longer lets a condition read.
- The differential test moves generated conditions' terms from the payload to the facts and evaluates them over a payload, other facts, or none; the try's comparison with real executions drafts conditions over facts; the model's mandate reads facts for the action that has them.

**Out, for later steps:** *Check again* and the side-by-side view (step 3); the delivery carrying the facts (step 4); `Attest` (step 5). Pairs compared within a tolerance, and keys per checker rather than per action, stay open (below).

**Migration `0015`:** replaces `valid_condition_path` and `valid_condition_node`, so a plan may name `facts` paths and `has` on them; adds the four-argument `condition_value` and `condition_holds`, keeping the three-argument ones; replaces `basis_holds` and `proposals_facts_hold`; adds `facts_only`, `claim_fields` and `facts_from_record` to actions, with their checks; sets `mandate.schema_level()` to 15. Existing mandates' plans read no facts and stay valid; existing actions have none of the three set and behave as before. A server one version older cannot grant a condition over facts (its compiler refuses the root), and under a mandate that has one its evaluator finds the term unknown and leaves the proposal to a person, so nothing it does is wrong, only more cautious. It knows neither `facts_only` nor `facts_from_record`, so where they are set the database refuses its basis rather than it skipping with a reason: set them once every server runs level 15.

**Contract changes, all new fields:** the people API's Action gains the three fields; the agent contract is unchanged, apart from what `unmet` says of a term over facts; the decisions export is unchanged, since the facts are already in it.

**Tests:**
- the hand-written table of conditions with a `facts` root, run by both evaluators, and the differential and fuzz tests generating facts beside payloads, with a missing facts object among them;
- the grant: a `facts.*` field no covered action declares, or of another type, refused; `facts_only` refusing a payload field outside `claim_fields`;
- an execution allowed on facts where the payload carries only ids; a proposal without facts never allowed by a condition over facts; `facts_only` set after the grant passing the mandate over, with `condition_reads_claims`; `facts_from_record` leaving a live proposal on a replica's facts with `facts_not_from_record`, and a dry run allowed on them;
- the database, bypassing Go: a condition over facts evaluated on the cited attestation; a basis citing another proposal's facts, or facts for an action that declares none, refused; `facts_only` and `facts_from_record` held;
- the agent's `unmet` naming a facts term without its value, and the inbox showing it with the value;
- the try with a draft over facts, against real executions in the differential test; the model test with a mandate whose condition reads facts.

**Slow checkers (migration `0016`).** A report from a checker in front of a data warehouse, whose reads can take longer than an attempt, changed three things:
- An attempt waits a third of `check_within`, at least 15 seconds and at most a minute (it was 15 seconds for every action), and never past the check's deadline. The job's timeout covers the longest.
- Two failure codes beside `unreachable`, which now means no connection, or one lost before an answer: `timeout`, for a checker that took the request and did not answer within the attempt, and `checker_error`, for a 5xx, 408, 425 or 429. The record then tells a checker that is down from one that is slow or broken. All three are tried again, complete nothing, and leave an earlier attestation in place. Migration `0016` widens the codes the database keeps and adds `mandate.check_completed`, so the queries and the facts trigger say it once. A server one version older never writes the new codes, and reads one another server wrote as a completed failure: the proposal waits for a person rather than goes on an earlier attestation, which is more cautious, never wrong. Rows written before keep their code, so a 5xx from before reads `unreachable`.
- [receivers.md](receivers.md) says how a slow checker keeps up: it finishes a read after pgmandate hangs up and answers the retry from what it kept; a claim may say where to look, never what is there; and leaving out a fact it cannot read at a bounded cost is right, said in the facts schema's description.

### Later steps

3. **The reviewer's side:** *Check again*, and claims and facts side by side.
4. **The receiver's side:** the delivery carrying the facts, `facts_changed`, the result per fact, and the kit's check handler with the conformance test (roadmap item 6).
5. **`Attest`** for an embedded host.

## Open, for review

- **Keys per action or per checker.** Per action is simplest and logged with the action; a checker serving many actions repeats its key. A tenant-level list of checkers could come later.
- **Pairs compared by equality only.** A tolerance (within 1%) or a direction (the claim may be lower than the fact) may be wanted for amounts; equality first.
- **Whether a person's approval re-checks** when facts are stale, rather than offering it. Offering keeps a person in charge; a pilot will say whether stale approvals happen.
- **Facts are personal data too,** as payloads are; they are erased and retained with them (roadmap item 9).
