# Limits per key

Status: built, 3 December 2026.

The roadmap's item 7 ([roadmap.md](roadmap.md#before-an-agent-goes-live)), and the last of the items that decide whether pgmandate is the right layer for an agent's writes. Three small points from the showcase example ride along ([below](#three-small-things-from-the-showcase)).

## Why

A mandate's budget counts all of its executions in a calendar month, whoever they are for. It cannot say "at most one refund per customer in 90 days", so:

- **One customer can use a whole budget.** A mandate with a budget of 200 allows 200 refunds to the same customer as readily as one each to 200.
- **One mistake repeats.** An agent that proposes the same thing again for the same account, under a new idempotency key each time, is allowed every time until the month's budget is gone.
- **A month says little about a burst.** For actions such as restarts, 300 a month and 300 in ten minutes are different things, and the budget cannot tell them apart.
- **A checker cannot do it instead.** A fact such as "earlier refunds for this customer" does not see allowances still on their way to the receiver, so two proposals minutes apart can each read 0 ([design-facts.md](design-facts.md#step-2-conditions-over-facts)). Three documents already say that such a count "belongs in limits per key". This branch builds what they point at.

## What it does

**1. An action names its key field:** the payload field that says whom or what a proposal is for, such as `customer_id`.

- **It is an id the receiver acts on,** or a field paired with a fact (`pairs`). The agent then cannot dodge a limit by naming another customer: naming another customer refunds that customer, or disagrees with the checker and waits. `action define` says so when an action with facts has a key field that is not paired.
- **Keys are compared exactly,** so `C-1`, `c-1` and `C-1` with a space before it are three keys. An id in one fixed form is a good key; an email address or a name is not. `action define` warns when a string key field has no `pattern` or `enum` in the schema, and [receivers.md](receivers.md) says a receiver refuses an id that is not in its one form.
- **The schema must require it,** as a string or an integer, so a key field on an action without a schema is refused. A proposal without its key is then refused when it is proposed, with the schema's reason, and the agent can correct it at once.
- **The database reads the key itself** and trusts no check made before it: a string of at most 200 characters or a whole number is a key, and anything else is none. An integer is stored in one form, so 42 and 42.0 are one key, large ids keep every digit, and a string never equals a number.
- **A window is in whole minutes,** as a person writes it; the database takes any number of seconds from 60.
- **It is fixed on the proposal when it is made:** the field's name and its value. An owner who changes the action's key field afterwards changes nothing for a proposal already waiting. A person's edit that changes the field's value changes the proposal's key with it, since the count is of what is carried out.
- **A proposal can be without a key:** one made before its action named a key field, and one of an action that exists only in code.

**2. An action may cap what is carried out per key without a person.**

```yaml
actions:
  - key: refunds.issue
    key_field: customer_id
    per_key: {at_most: 1, window: 90d}
```

It reads: no mandate allows a proposal of this action while one has been carried out for the same key within 90 days. One cap per action.

- **It is the action's, so it binds every mandate:** an agent's own, one for every agent, and one that covers `*`. A cap on one mandate would be passed by the next mandate that covers the action, and two mandates over one action are common.
- **A person is not held to it.** A person may always approve, and the proposal says what was carried out for the key.
- **It is read when a proposal is executed,** as the action's risk and its other settings are. An owner who tightens it tightens it for what waits.
- **A proposal without a key waits for a person** while its action has a cap.
- **Changing the key field starts the counts again:** what was carried out under the old field is named by it. `action define` and `plan` say so.

**3. What the cap counts** is everything carried out of that action for that key within the window:

- executions under any mandate;
- proposals a person approved.

So "one per customer in 90 days" means that after anything was carried out for a customer, the next for that customer within 90 days reaches a person, whoever allowed the first. The count does not follow a mandate, so it does not start again when a mandate is replaced, which *Change* in the web UI and `apply` of a changed file both do.

It counts decisions, as the budget does: a delivery that failed still counts. It does not count:
- what was rejected, withdrawn or expired, or still waits;
- what was decided before the action named its key field, so a cap's first window starts empty;
- what happened outside pgmandate. A receiver's own cap is still the last line ([receivers.md](receivers.md)).

**4. A mandate may say "at most" over another time than the month,** up to three times:

```yaml
mandates:
  - agent: helpdesk-bot
    actions: [refunds.issue]
    budget: 200
    at_most:
      - {count: 20, window: 1h}
```

- **It is the budget with another window:** at most `count` executions under this mandate within the window, counted as the budget is, the mandate's own, under the mandate's lock. An hour bounds a burst. A window as long as the mandate lasts is a cap on its total.
- **It is a term of the mandate,** fixed at the grant like the rest, and starts again when the mandate is replaced, as the budget does.
- **Mandates are tried in the order they are today,** the highest risk limit first, then the oldest. The first with room in its budget and in each of these allows.

The file and the command line say `at_most`, since `limits` is already an agent's proposals a minute and `-limit` already caps a list.

**A window is rolling,** in both: from one minute to 366 days, written `30m`, `1h` or `90d`, a day being 24 hours. "One in 90 days" then holds across any 90 days, where a calendar quarter would allow one on its last day and one on the next. The budget stays as it is, a count per calendar month.

**5. The database counts, under a lock.**

- **A mandate's "at most"** is counted under the mandate's row lock, where the budget is counted today. No new lock.
- **An action's cap** is counted under the tenant's log lock. Every decision appends to the tenant's log and takes that lock to do so. For an action with a cap, an execution and a person's approval take it before the status changes, and an execution counts after it has it. So no mandate allows a proposal while the cap's number is already carried out for its key, whether the earlier ones came from the same mandate, from another, or from a person a moment before. An approval that commits after an execution is one more than the cap, by a person's decision.
- **What it costs is measured, not assumed.** Executions of an action with a cap hold the log's lock for a few statements more than one without. `BenchmarkExecutions` (`bench_log_test.go`) runs both under one mandate, over a hundred keys: with eight workers in one tenant, about 155 executions a second with a cap against about 185 without; with one worker, no difference beyond the run's own spread (57 to 78). A laptop's figures, for comparison with each other. A sixth fewer at eight workers is not worth a lock per key yet; if a tenant needs it, the lock becomes one of 64, chosen by the key.
- **The order of locks is one:** the proposal, the action, the agent, the mandates, the log. A grant that replaces a mandate takes the log before the old mandate today, the other way round, and can deadlock with an execution under that mandate. It is turned in this branch, since the setup file makes replacing routine.
- **The basis lists what was counted,** beside the budget: each "at most" of the mandate, and the action's cap with the key's field. The database holds each figure to its own count, as it does the budget's today. The basis never holds the key's value: that is in the payload, which the log names by digest.
- **During an upgrade,** a server one version old writes neither into a basis, so the database refuses its execution where a cap or an "at most" applies, and the proposal waits for a person with `refused_permission_denied`. Nothing is carried out that should not be. A cap or an "at most" is set once every server is the new version.

**6. Why a proposal waits** gains three reasons:

| Reason | Means | Family |
|---|---|---|
| `key_limit_reached` | enough of this action has been carried out for this key within the window | budget spent |
| `limit_reached` | every mandate that would allow it has allowed its number within a window | budget spent |
| `key_missing` | the action has a cap per key, and this proposal has no key | a person decides |

The cap is asked last, after a mandate is found with room, so `key_limit_reached` says that everything else would have let the proposal through.

- **The agent is told the reason, not the time.** When a key's window next has room says when something was last carried out for that key, by anyone, and an agent could ask it of any key.
- **A person sees,** on the proposal: the cap in a sentence, how many were carried out for the key within the window, when the window next has room, and a link to those, within the window only.

**7. A dry run is held to the same and spends nothing,** as it is held to the budget today. Its *would allow* says that a mandate would allow it as things stand, counting what was carried out live. The figure across many dry runs is the try's.

**8. The try counts them.** A draft may carry "at most" (`-at-most 20/1h`), and the cap is the action's as it is now, as the rest of the action is in a try. It judges as today, in the order the proposals were made, every proposal counting as though it were live:

| | What the try counts |
|---|---|
| A draft's "at most" | what the draft would have allowed within the window, by when each was made |
| An action's cap | for the proposal's key: what the draft would have allowed, by when each was made; and what the draft would have left that a person in fact approved, by when it was decided and under the key approved. A proposal is never counted twice |

It differs from an execution in three ways, which the answer says:
- **It reads the draft's agent only,** when the draft names one, so what other agents had carried out for a key is not counted.
- **The count starts empty** where the try's window starts.
- **A replay counts when it was replayed,** not at its `as_of`. A year of past cases replayed in one evening is judged as one evening, so a cap leaves more of them to a person than it would have over the year.

**9. Where it shows.**

- **The setup file:** `key_field` and `per_key` on an action, `at_most` on a mandate, in `plan`, `apply` and `setup`.
- **The command line:** `action define -key-field customer_id -per-key 1/90d`, `grant -at-most`, `try -at-most`; `actions`, `mandates` and `explain` print them.
- **The web UI:** the action form asks what a proposal is for and how many per key; an action's card says its cap; the grant dialog's terms step takes "at most", and a mandate's sentence says it; the wait card, as in 6.
- **The agent:** `list_actions` names an action's key field and its cap, and the three reasons reach it as the others do.
- **The showcase,** if the days allow: Maya lets the agent trim any one holding at most once a day, and the day gains a moment where a second trim of the same holding waits for her.

### Three small things from the showcase

From [feedback.md](feedback.md#2-december-2026-the-portfolio-example-as-an-outsider), both open points, and one sentence:

- **An agent can wait to be told why its proposal waits.** `get_proposal` with `wait_seconds` waits only for a decision, and a dry run's read does not wait at all, so an agent whose action has a checker reads again and again while the facts are checked. A call that starts before the reason is known now ends when it is; a call that starts after waits for a decision, as today. A dry run's read waits for its answer the same way.
- **`-json` on the commands a program reads:** `tenant create`, `agent create`, `agent token`, `sign-in-link` and `try`, one object a line, as `actions -json` prints. The showcase then drops the patterns it reads those commands with, which is the test that the output is enough.
- **The showcase's README says what its `Model` interface is:** where a model's words would go, around orders the script decides. Not "where a real model goes".

## What it does not do

- **A tally of their own for dry runs,** which the roadmap's item names. A tally per key has no way to tell a second replay of the same cases from a second request for the same customer, so the second replay would wait on the first, and a pilot replays its cases under each new version of its agent. It needs the case reference (roadmap item 5), and is built with it: the latest attempt per case, counted at the case's time. Until then a dry run spends nothing, as today, and the try gives the figure.
- **A cap per key on one mandate,** stricter than the action's, for one agent. It can be added beside the action's when a team needs agents held apart.
- **A cap across actions,** such as buys and sells of one holding together. Each action counts its own.
- **A key that is a fact.** A narrow action may carry an order and leave the customer to the checker. Until a key can be read from the facts, such an action carries both ids and pairs the customer with the fact.
- **Budgets in money.** They build on this: a mandate's `at_most` gains an entry whose count is a sum over a fact the action names, per currency, and the basis lists it as another kind ([roadmap.md](roadmap.md#expected-by-adopters)). Whether an action also caps a sum per key is decided with it. Built when a team needs it.
- **Calendar windows,** a day or a quarter by the calendar.
- **A change to the budget:** it stays per calendar month and counts the mandate's own executions. That a budget, and an "at most", start again when a mandate is replaced is as today; following a replacement is a change of its own.
- **Counts of what happened outside pgmandate.** A refund made in the back office is not seen. The receiver's own cap, and a fact, are what see it.
- **A retry of every deadlock** in the service's transactions. The one known cause is removed; a general retry is a change to every transaction and gets a note of its own if another cause shows.

## Decided

On 2 December 2026, as proposed. Two reviews of this note's first version, one by a fresh reader of the code and one by the pre-pilot's session, are behind 1 and 3.

1. **The cap per key is the action's, not a mandate's.** The roadmap's item put it on a mandate. Both reviews found the same fault in that: a cap on one mandate is passed by any other mandate that covers the action, such as one for every agent beside an agent's own. On the action it binds them all. The cost is that two agents cannot have different caps for one action; a cap on a mandate can be added beside it later.
2. **The cap counts what people approved too,** not only what mandates allowed. "After one refund, the next for this customer needs a person" is what an owner means, also when a person approved the first.
3. **The dry run's own tally waits for the case reference** (above), where the roadmap's item had it in this branch. Built now, it would make the second replay of a pilot's cases wait on the first.
4. **The three small things stay in this branch.** The pre-pilot's session would have given them a branch of their own, since the change to `get_proposal` is a change to the agent's contract. They are kept apart from the rest in the work.

## How it is built

- **One migration, `0019`:**
  - `actions.key_field` and the action's cap, refused without a schema that requires the field;
  - `proposals.key_field` and `proposals.key_value`, set by the insert trigger from the action, and by the update trigger when a person's edit changes the value;
  - `mandates.at_most`, checked by a function as a condition's plan is;
  - the counting functions, with an index for decisions per action and key and one for executions per mandate by time. A window's count has no upper bound in time, so a decision by a transaction that began later is still counted;
  - the proposals' update trigger, which takes the log's lock for an action with a cap and counts, and `basis_holds`, which holds the basis to the counts.

  Existing mandates have no "at most", existing actions no key field and no cap, and existing proposals no key.
- **`modules/mandates`:** "at most" on a grant and a draft, the resolution, the reason, and the replace's lock order.
- **`modules/proposals`:** the cap in an execution and in the try, the basis, the wait reasons, and what a person is shown.
- **`modules/actions`, `internal/setup`, `cmd/pgmandate`, `api/`, `modules/agentapi`, `web/`:** as in 9.
- **The documents:**
  - [model.md](model.md), [scope.md](scope.md), [design.md](design.md), [running.md](running.md) and [agents.md](agents.md);
  - [receivers.md](receivers.md), [design-facts.md](design-facts.md) and the [threat model](threat-model.md), which say today that a count across proposals belongs here, "on the mandate" and "under the mandate's lock". The threat model also names the stored key beside the payload, as data that erasure must reach;
  - the roadmap, where the dry run's tally moves to item 5;
  - `model_test.go`, since this changes what runs without a person.

## How it is measured

- **The rules, case by case,** as integration tests:
  - a key's last place taken and the next one waiting; the window passing, with the earlier decisions set back in time by the test;
  - an approval by a person counted; an execution under another mandate counted; a replaced mandate changing nothing; an every-agent mandate held to the cap as an agent's own is;
  - an edit that changes the key; a proposal without a key; the key field changed on the action;
  - a key field refused on an action without a schema, and warned about without a pattern; 42 and 42.0 as one key, a string and a number kept apart, an id of 19 digits kept whole, and a key of 201 characters as none;
  - a mandate's "at most" filling and its window passing, beside its budget.
- **Races:**
  - two executions for one key's last place, under one mandate and under two: exactly the cap's number are carried out;
  - an execution against a person's approval: the execution never goes through after the approval has;
  - a grant that replaces a mandate against executions under it: no deadlock.
- **Past the service:** written to the database directly, a basis that misstates a count, leaves out the cap or an "at most", or names another key field is refused.
- **The try against real executions:** the differential test gains caps and "at most" that fill up, with people's approvals between the executions. A window passing is tested on the try's own counting.
- **The cost:** the log's benchmark with and without a cap, with the figure in section 5.
- **The upgrade:** a database at `0018` with mandates, actions and waiting proposals is migrated, and each behaves as before.
- **As an outsider:** a fresh walker, from the documents alone, sets "one per customer in 90 days" in the quickstart's setup file, sees the second proposal wait with the reason, and sees one for another customer allowed, with no rescue. And the showcase's day, if it gains its cap, by its golden test.
- **The three small things:** an agent that waits once for a reason where it read in a loop, with the showcase's agent as the test; each `-json` command read by the showcase in place of a pattern.

**Measured, 3 December 2026.**

- **The rules and the races:** `PerKeySuite` in `modules/proposals`, twelve tests, run three times in a row. The key's last place under two mandates and a person's approval at once: twelve proposals, never more than the cap's three executed, and each execution's basis says how many were carried out before it, in the order of the log. A hundred executions under a mandate replaced 25 times: no deadlock.
- **The try against real executions:** `Test_TheTryAgreesWithExecutionsUnderLimits`, twelve generated cases in a normal run, and 450 from three other seeds: the try allowed exactly what was executed, and left the rest for the reason the execution recorded, with caps, "at most", budgets, conditions, approvals and approvals under another key in between.
- **The model** (`model_test.go`) holds the mandate's hour and the action's cap at every step of every sequence, across replaced mandates and passing hours, and three direct writes to the database that must change nothing.
- **The cost:** in section 5.
- **The upgrade:** `upgrade_test.go` upgrades what 0.1.0 wrote through `0022`, the two indexes built without blocking included.
- **Found while building, and fixed:** a grant that replaces a mandate could deadlock with an execution under it, on `main`; with the deadlock gone, such an execution found no mandate, since the replacement is in force only for a transaction that begins after its grant, so it reads again and, where the grant began after it did, runs again; a spent-budget sentence in the web UI would have been said of a full window too; `explain` and `list_actions` said *runs* while a mandate's window was full.
- **A review of the whole change** found ten things, each fixed with a test or a corrected sentence: the published delivery schema did not know a budget within a window or the cap, so a receiver holding deliveries to it would have refused them; a number written `3600.0` passed the database's check of "at most" and failed every reader; an agent could read how many were carried out for any key from its proposal's history; and seven smaller ones.
- **A second review, of the fixes the first led to,** found six more, none of which let through an execution that should not run, each fixed with a test: a mandate written past the service to hold from later made executions run again in vain; an "at most" with a misnamed key passed the database's check; a window of very many days wrapped around into one that looked in range; the test of the delivery contract did not look inside lists, and the facts a basis carries were not in the schema; and a dry run was told on the command line that a person may approve it.
- **As an outsider:** a fresh walker, from the user documents and the command line's help alone, set "at most one refund per customer in 90 days" in a setup file and reached all four goals with no failed command and no rescue: the first refund carried out, the second for the same customer waiting with `key_limit_reached`, one for another customer carried out, and what the owner is told. Its ten stumbles are in [feedback.md](feedback.md#3-december-2026-a-cap-per-customer-from-the-documents-alone); six are built, among them the command line saying which key and what was carried out for it.
- **In a browser:** the 106 browser tests against a server with the large demo tenant, two of them new (the grant's "at most", and an action's key field and cap), at desktop and phone widths: 102 passed, 4 skipped as written.
- **Not built:** the showcase's own cap, the first thing the time box cuts. The showcase's agent waits once for a reason where it read in a loop, and its day reads the command line's JSON.

## Time box

Five working days. If they run short, cut in this order: the showcase's cap, the link to earlier proposals on the wait card, the cap and "at most" in the web UI's forms (the UI still shows them; the setup file and the command line set them). The key field, the cap, a mandate's "at most", the try and their tests are the branch.
