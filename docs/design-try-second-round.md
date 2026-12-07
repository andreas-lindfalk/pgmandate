# The try, second round, and tests a mandate carries

Status: proposed, 4 December 2026. Steps 1 and 2 are built ([decisions.md](decisions.md#2026-12-04-the-try-counts-the-latest-attempt-at-each-case)); step 3, tests a mandate carries, is next.

Two items of the roadmap's [now](roadmap.md#now) list, in one note because they meet at the same moment, when a person is about to grant a mandate:

- **The try, second round** ([roadmap.md](roadmap.md#for-the-dry-run), items 3 and 5): the latest attempt per case, with a case reference; the comparisons that stood in the way, counted; records of no action in context; and a dry run's *would allow* said for what it is.
- **Tests a mandate carries** (item 3): examples a mandate must allow and examples that must wait, run at the grant and again when what they depend on changes.

The try ([design-trying.md](design-trying.md)) says what a draft would have done to the record. Examples say what it must do to cases the person writes down. The first needs history; the second works on the first day.

## Why

The pre-pilot tried five drafts on its evaluation ([feedback.md](feedback.md#1-december-2026-the-upgrade-the-try-on-the-evaluation-and-a-checker)). The try gave the figures the cases led one to expect, and four things stood in the way of reading them:

- **Retries count twice.** The try counts proposals, not cases. A case run again, as a retry or under a new prompt, is a second proposal under a new idempotency key, so a replay of 14 cases twice reads as 28: coverage and budget use are inflated, and a case the second prompt got right still shows the first prompt's rejection.
- **`condition_not_met` says nothing about which comparison.** Tuning a draft means knowing which comparison to loosen, and when several fail together, that loosening one of them changes nothing.
- **Records of no action read as "0".** The try counts only those a person rejected naming an action the draft covers. How many there were, how many considered such an action, and how many a person agreed with is not said.
- **A dry run's *would allow* and the try disagree on the budget,** by design: a dry run spends nothing, so every one is judged against the same live spend, and many can each show *would allow* against the last place. A reader of the inbox is not told.

And one thing the try cannot do at all: **say anything before there is a record.** A condition with `<` where `<=` was meant, or a field name the payload never has, is found when the first real proposal meets it. Policy engines catch such mistakes with tests a policy carries; a mandate has none.

## What it does

### 1. A case reference

An agent may say which case a proposal answers: `case_ref` on `propose` and `record_no_action`, optional.

```json
{"action": "refunds.issue", "case_ref": "ticket:48211", "run_id": "replay-2026-12-04", "idempotency_key": "replay-2026-12-04/ticket:48211/refund", ...}
```

- **It names the request the agent answers,** such as a ticket's id: the same in every attempt at that case. It is not the idempotency key, which names one request to pgmandate, and changes with each attempt so that a new attempt is not taken for a repeat. It is not the key field of a cap per key ([design-limits-per-key.md](design-limits-per-key.md)), which says whom a proposal is for.
- **It has a run id's form,** `[A-Za-z0-9._:-]`, 1 to 100 characters, and is the agent's word. Nothing that decides reads it: not a mandate, not a condition, not a cap. Like the rationale, it informs people and figures.
- **It is fixed on the proposal when it is made.** The same idempotency key with another case reference, or without the one it was made with, is a conflict, as `as_of` is. A request that names a case does get back a proposal made under its key without one, all else the same: a server older than case references, during a deploy, stores the proposal so, and the agent's retry must still get the first answer.
- **It is an id, and may be personal data,** a pseudonymous one. The log names it by digest, as it does the rationale, so erasure (roadmap item 9) treats it as it treats the payload.
- **Where it shows:**
  - the agent's view of a proposal carries it, and `list_proposals` filters by it, so an agent can read its own earlier attempts at a case;
  - a proposal's page in the inbox names the case and lists its other attempts, newest first, each with its outcome and verdict, and the inbox filters by it, in the address. The attempts are summaries, what tells them apart and what became of them, read in one query, since the page is read again every few seconds while it is open: each one's payload and rationale are on its own page;
  - the export carries `caseRef`, and `earlierAttempt: true` on a proposal with a later attempt at the same case by the same agent, with `latestAttempt`, the id of the agent's newest proposal at the case, which an export narrowed by kind or dry run may not hold.

**An attempt** is the proposals one run of an agent made for one case: the same agent, case reference and run id. A later run's attempt sets aside an earlier run's whatever the actions, since a different action is often what the second attempt corrected. So a case is one request, not a ticket's whole life: an agent that works one ticket over several requests, a reply today and a close next week, names each as a case of its own (`ticket:48211:2`), and is told so. A proposal with a case reference and no run id is an attempt of its own, so two such proposals at one case, such as a reply and then a close, make the first an earlier attempt: an agent that names a case gives a run id too, and is told so. Records of no action are attempts too, so a case first proposed and then, under a new prompt, recorded as needing nothing, has the record as its latest attempt. Live proposals and dry runs are attempts alike: dry run is the agent's mode, so an agent's dry run at a case after its live proposal is the agent trying the case again, and a try, which judges both, would otherwise count the case twice.

**The latest attempt** at a case is the one with the proposal made last. Two runs that answer one case at the same time, interleaved, are rare; where they happen, each proposal with a proposal of another run after it is earlier, so only the proposals after which no other run's came are kept: some of the run that ended last, those it made after the other run's last.

Cases are per agent. Two agents answering one ticket, such as one that triages and one that refunds, do two pieces of work, and neither sets the other aside.

### 2. The try counts the latest attempt at each case

- **By default, a proposal that has a later attempt at the same case is not judged.** It is counted apart, as an *earlier attempt*. A proposal without a case reference is judged as today.
- **Latest within what the try reads.** The agent and the window apply first, so a window over the first replay tries the first replay, and a later one does not set it aside. That is how a person compares two prompt versions: one window each.
- **Every attempt, when asked:** `every_attempt` in the API, `-every-attempt` on the command line, a switch in the web app. Then each proposal is judged, as today.
- **What was set aside is said, with what people thought of it:** how many earlier attempts, and how many of them a person rejected or edited. The case reference is the agent's word, so an agent could, by reusing one, take a rejected proposal out of the figures; the count of objections set aside keeps that in sight.
- **The order stays the order made.** The budget, an "at most" and a cap per key still count the proposals judged in the order they were made, as today. A replay of past cases still counts when it was replayed, and the answer still says so (`Windowed`).
- **What was carried out still counts for its key.** An earlier attempt a person approved or a mandate executed was carried out, so it counts under its action's cap per key, from when it was decided, though the try does not judge it. A live execution of the later attempt counts it too. A proposal the try judges is counted as before: what the draft allowed, and what it left that a person approved.

### 3. The comparisons that stood in the way, counted

For every proposal the draft would leave with `condition_not_met`, the try names the comparisons that did not hold, as `unmet` does for the inbox and the agent, and counts them. Per comparison, written as the condition writes it, such as `payload.amount <= 200`:

| Figure | Meaning |
|---|---|
| failed | proposals it did not hold for |
| alone | of those, proposals that would have met the condition had this comparison alone held: loosening it is enough |
| unknown | of those, proposals where it could not be compared: the field was missing, or of another type, which is the agent's to correct rather than a limit to move |
| approved | of those, proposals a person approved unedited: what the comparison kept from a mandate that people passed anyway |

The comparisons are listed most failed first. One the condition has twice is one term, taken as met everywhere for *alone*.

- **The decision is still the database's.** `condition_holds` says whether the condition held, as today; the terms are named by the service's evaluator, which the differential tests hold to the database's. Should the two ever disagree, the proposal is counted under *the condition as a whole*, not under a term.
- ***alone* is exact, not a guess from the list.** For `a && b` with both false, neither is alone; for `a || b` with both false, each is. The service evaluates the condition again with that one comparison taken as met.
- **The values are not counted,** only the comparisons. The proposals' pages hold the values, and the two lists of the answer link to them.

### 4. Records of no action, in context

The answer says, for the agent and window the draft is tried on, latest attempts only unless every attempt is asked for:

- **records:** how many records of no action there were;
- **considered:** how many considered an action the draft covers;
  - of them, how many a person **agreed** were right not to act, and how many a person **rejected**;
- **missed:** as today, how many a person rejected naming an action the draft covers as the one that should have been proposed, whatever the agent considered.

No rule allows what was never proposed. These say how much of the record the figures above cannot see.

### 5. What a dry run's *would allow* rests on

- **The inbox says it** on every dry run a mandate would allow: *A dry run spends nothing, so each is judged against what live executions have spent: several dry runs can each be allowed the same last place in a budget, an "at most" or a cap. A try counts them in turn.* With a link to try the mandate that would have allowed it, its terms filled in.
- **The export's documentation and `pgmandate proposals`** say the same of `would_allow`.
- **The command line's `try`** prints what the figures rest on, as the web app does: claims or facts, earlier attempts, rolling windows, replays. [design-trying.md](design-trying.md) noted that only the web app did.

### 6. Tests a mandate carries

An owner may give a mandate examples: payloads it must allow, and payloads that must wait for a person.

```yaml
mandates:
  - agent: billing-bot
    actions: [refunds.issue]
    max_risk: low
    budget: 200
    condition: facts.amount_paid <= 50 && payload.reason == "damaged"
    policy: AI-POLICY-2026-01 §4
    until: 2027-03-01
    examples:
      - name: the limit itself
        payload: {order_id: O-1, customer_id: C-1, reason: damaged}
        facts: {amount_paid: 50}
        expect: allow
      - name: a cent over
        payload: {order_id: O-2, customer_id: C-1, reason: damaged}
        facts: {amount_paid: 50.01}
        expect: wait
        because: condition_not_met
      - name: not damaged
        payload: {order_id: O-3, customer_id: C-1, reason: late}
        facts: {amount_paid: 10}
        expect: wait
```

**An example** has a name, an action (which may be left out when the mandate covers one action), a payload, facts when the action declares them, and what is expected: `allow`, or `wait` with, optionally, the reason it must wait for, a skip reason as an execution writes it. Up to 20 per mandate.

**It is judged as an execution would judge a proposal with that payload under this mandate alone,** with the code an execution uses:
- the gate: the action may be executed, the payload fits its schema, the risk the action assesses for it;
- the facts, taken as attested now by a key the action trusts and from the system of record: the pairs, `facts_only`, a condition over facts;
- the mandate: it covers the action at that risk, and the condition holds.

It is judged as the first proposal of its month, so the budget, an "at most" and a cap per key are not part of it, and nor is whether the action is connected: an example tests the rule, not the plumbing or the counts. An example whose payload does not fit the action's schema is refused when it is given, whatever it expects: a *wait* that waits because its payload is malformed tests nothing.

**When they run, and what a failure does:**
- **At the grant,** and at *Check* in the grant form and `plan`, beside the grant's other checks, each with its result: allowed, or the reason it would wait and the comparisons that stood in the way. One that fails refuses the grant. *Grant anyway* does not reach it: the person wrote it to catch exactly this, and the way on is to change the condition or the example.
- **When the examples change.** They may be changed on a mandate in force, in place, by an owner, and the new set must pass. Examples never widen what a mandate allows, so changing them does not replace the mandate, and its budget and "at most" keep counting. The change is logged, with the examples by digest.
- **When an action they read changes.** Defining an action again (in the web app, on the command line or by `apply`) judges the examples of every mandate in force that covers it, against the action as it would be. The two kinds of failure are treated apart, since they point in opposite directions:
  - **a *wait* that would now be allowed refuses the change.** The action has become looser than a person said this mandate may be: a schema that dropped a pattern, a risk lowered, `facts_only` lifted. The refusal names the mandate and the example; the owner changes the example first, or the mandate.
  - **an *allow* that would now wait does not.** The action has become stricter, as in raising its risk during an incident, and nothing may stand in the way of that. The change is made, and the answer, the mandate's page, the mandates list and the overview say that the mandate has an example that no longer holds. That is worked out when it is read, so it needs no state of its own.
- **`apply`** drops the examples the file removes before it changes actions, and sets the file's examples after, so a file that changes an action and its examples together goes through.

**Who sees them:** the people of the tenant, on the mandate. Not the agent: an agent reads its mandates' conditions, and examples add nothing it needs. They are an owner's text, written for the purpose, so the documentation asks for made-up ids in them, never a real customer's.

**The database checks them too,** the part it can evaluate: on every insert and every change of a mandate's examples, each example's action must be one the mandate covers, an `allow` must meet the condition, and a `wait` because of `condition_not_met` must not, with `mandate.condition_holds` over the payload and the facts. The rest of the judgement (the schema, the risk the action assesses, the pairs, `facts_only`) and the run when an action changes are the service's, and [threat-model.md](threat-model.md) lists them as such.

## What it does not do

- **A tally of their own for dry runs,** per mandate and per key, counting the latest attempt per case at the case's time ([design-limits-per-key.md](design-limits-per-key.md#what-it-does-not-do)). The case reference is what makes it possible, and it can be built on this; it changes what a dry run records, under the locks, and gets a note of its own. Until then the try gives the figure, and the inbox says so (5).
- **Judging a case at the case's time.** The try orders by when proposals were made. A replay that states `as_of` could be ordered by it instead, so a window counts as the cases happened; that changes how a try reads the record, which is in pages in the order made, and waits for the tally above.
- **The rest of item 5:** when a person first opens a proposal, refused proposals counted, the export narrowed by version, an audit verdict on what a mandate allowed, and *send back* with `supersedes`. The case reference is what send back will group its versions by.
- **Examples over the counts.** "The 41st this month must wait" is a budget's arithmetic, not a condition's, and is held by the model and the database's tests already.
- **Examples generated from the record.** A try's lists are where a person finds cases worth keeping as examples; turning one into an example is a later convenience.
- **Examples on an action** that hold for every mandate over it. A cap per key is the action's own limit; an example is about one person's grant.

## Decided

- **The case reference is optional.** An agent that sends none is judged as today, and nothing in the contract breaks. Required would refuse every agent that already runs.
- **An attempt is a run, not a proposal.** A case can need two proposals, a refund and a reply; keeping the latest proposal per case would drop one of them. The run id already groups an agent's work, and a replay is a new run.
- **Latest within the window, not overall.** The other way, a window over the first replay would show nothing, and comparing two prompts would need a switch of its own.
- **Cases per agent.** Across agents, a refund agent's attempt would set a triage agent's aside.
- **The case reference in the log by digest,** not in clear as the run id is: a run id is the agent's own name for its work, a case reference names someone else's request.
- **Examples refuse the grant without *grant anyway*.** The grant's other problems are guesses about what the owner meant; a failed example is the owner saying what they meant.
- **Examples change in place.** Replacing the mandate for a change of examples would start its budget again, a trap in `apply`, whose plan shows a changed mandate as revoked and granted.
- **An action change is refused only when it loosens.** Refusing a stricter action to keep an *allow* passing would make an example stand in the way of stopping an agent.

## How it is built

**Migrations:**
- **`0023`:** `proposals.case_ref text`, nullable. No `CHECK`, which would read the whole table under a lock that stops every proposal ([schema.md](schema.md#columns-and-constraints)): a trigger of its own, `proposals_case_ref`, holds its form on insert and refuses any change to it after. `mandate.has_later_attempt` answers the try's question, "is there a later attempt", for a proposal and an optional end, so the service and an export ask the database the one way. Existing proposals have none, and are judged as today. Sets the level to 23.
- **`0024`:** an index `CONCURRENTLY` on `(tenant_id, agent_id, case_ref, created_at, id) WHERE case_ref IS NOT NULL`, alone in its file, for the try's question and for the filters. Every existing row has no case reference, so it builds at once. A file built `CONCURRENTLY` sets no level, and the newest migration must set one, so:
- **`0025`:** sets the level to 25, and nothing else.
- **`0026`:** `mandates.examples jsonb NOT NULL DEFAULT '[]'` with `mandate.valid_examples` (the shape, at most 20, at most 64 KiB in all); `mandates` is small, so the check's read of it is brief. `mandates_guard` replaced ("as in 0001"), so that an owner may change `examples`, on a mandate not revoked, and nothing else but the revocation; `mandates_examples`, the check above, on insert and on a change of `examples`. A new event kind, `mandate.examples_set`. Sets the level to 26.

**A server one version older,** during a deploy, writes proposals without a case reference and mandates without examples, both of which the new schema accepts and reads as today. It cannot change examples, and does not judge them at an action change: an action changed through it in that window is not held to them. Nothing it does allows what it would not have allowed before.

**Contract changes, all new fields:**
- the agent contract: `case_ref` on `propose`, `record_no_action` and `list_proposals`, and in the proposal's view;
- the people's API: `case_ref` on `Proposal` and as a filter of `ListProposals`; `every_attempt` on `TryMandateRequest`, and on its answer the earlier attempts with their objections, the terms, and the records of no action in context; `examples` on a mandate, its grant and `CheckGrant`'s answer; `SetMandateExamples`;
- the export: `caseRef` and `earlierAttempt`;
- the delivery contract: unchanged. Neither reaches a receiver.

**The command line:** `propose -case`, `proposals -case`, `try -every-attempt` with the terms and the notes, `grant -examples FILE`, `examples -mandate ID -f FILE`, and `examples:` in the setup file, compared by `plan`.

**The web app:** the case on a proposal's page with its other attempts, and a filter; the try's terms, its earlier attempts and its records of no action; the note on a dry run's *would allow*; examples in the grant form, judged as they are typed, on the mandate's page, and the mark of one that no longer holds.

## Tests

- **The try, case by case:** two replays of the same cases count once each; a window picks a replay; `every_attempt` counts both; objections set aside are counted; a record of no action as the latest attempt sets aside the proposal before it; a case with two proposals in one run keeps both; a case without a run id is an attempt per proposal; another agent's attempt at the same case sets nothing aside.
- **The terms, from a hand-written table:** `a && b` and `a || b` both failing, with *alone* right for each; a missing field and one of another type counted as *unknown*; a negated comparison; a comparison over facts; and *approved*.
- **The differential test of the try against executions** gains case references and replays: with the latest attempts only, the set the try allows must be the set executed when only those are proposed.
- **Examples against executions (differential):** from a seed, actions, a mandate with a generated condition and generated examples; each example's verdict must be what an execution of a proposal with its payload and facts, under that mandate alone in a tenant with no other, records, reason for reason.
- **Examples, case by case:** a failing example refuses the grant, and *grant anyway* does not pass it; a malformed payload refused whatever it expects; examples changed in place keep the budget's count; an action change that loosens refused, and one that tightens made, with the mandate marked.
- **The database, past the service:** a case reference of the wrong form, or changed after insert, refused; a mandate inserted with an `allow` example its condition refuses, or an example of an action it does not cover, refused; examples changed by a reviewer, or on a revoked mandate, refused; any other column of a mandate still never changes.
- **`model_test.go`:** a mandate's examples never change what it allows.
- **The upgrade test:** 0.1.0's rows read with no case reference and no examples, and the try over them gives the figures it gave before.
- **`web/e2e`:** the inbox filtered by case from the address, and a proposal's page listing its other attempts.
- The API, the command line, the setup file and the agent contract, as for other features.

## Order of building

Each step lands on its own, with its tests.

1. **The case reference** (`0023` to `0025`), on the agent contract, the inbox and the export.
2. **The try, second round:** latest attempts, the terms, records of no action in context, the notes.
3. **Tests a mandate carries** (`0026`).
