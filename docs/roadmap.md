# Roadmap

What comes next, in order, and why. What pgmandate is and is not is in [scope.md](scope.md), and the roadmap stays inside it. Nothing here has a date.

0.1.0 is built and released, 0.1.1 to 0.1.5 followed, then 0.2.0, then 0.3.0, 0.3.1 with limits per key, and 0.4.0 with the try's second round and tests a mandate carries. A pre-pilot evaluated pgmandate on a support agent's past cases and ended in December 2026: its verdict was that pgmandate is promising, and the team does not take it further now, for its low volume and its timing, not for anything in pgmandate. No pilot is planned. From here work goes to `main` as it is ready; a release is cut when someone outside needs a fixed version, not on a schedule. The order follows what makes pgmandate better for the next team that picks it up: what the pre-pilot found, a review of the project and of the field in November 2026, and the feedback from use, each point of which is tracked in [feedback.md](feedback.md); [decisions.md](decisions.md) says what changed and why.

pgmandate has one maintainer, working evenings. What follows is an order and a menu, not a promise.

## The aim

pgmandate should be useful to teams other than its author's. Two milestones, in order:

1. **A first pilot goes live:** one agent's change to one real system goes through pgmandate, with the agent's credential to that system removed.
2. **The measure, as it was: one team outside its author runs an agent through it, with the agent's direct credentials removed.**

Neither can be scheduled from here: they wait for a team with the volume and the moment for it. Work does not wait for them. What a team would need, and what makes pgmandate worth its trouble, is built in the order of what it is worth, with what the pre-pilot found as the best evidence of what a team needs. The work is in four parts:
- **[What a team needs](#next-what-a-team-needs):** for a dry run, and then to go live. A short list comes [now](#now); the rest follows in turn.
- **[Evidence](#evidence-alongside):** tests and reviews that turn the project's claims into things anyone can check. It adds no features, and runs alongside.
- **[Being found](#being-found):** a write-up for each thing that ships.
- **[After that](#after-that-a-list-to-choose-from):** a list to choose from, by what is most worth building next.

[Later](#later-when-someone-needs-it) and [Deliberately not](#deliberately-not) are lists kept so that nothing done earlier closes a door, or opens one that should stay shut.

One theme holds the first part together: **rules a person can trust before granting them.** A mandate lets an agent act without a person, so a person must be able to see what a rule would have done, and what bounds it, before signing it.

**No checkpoint waits on a pilot.** An item once marked "when a user needs it" is built when it is the most useful next thing. When a team pilots, its figures reorder the list; until then, the pre-pilot's are the evidence. A dry run before its actions have checkers (item 4) measures rules on what the agent claimed, which can overstate what they would allow; its *would allow* figures are read with that in mind, and against people's verdicts.

**How an item is built.** The roadmap says what each item must achieve and what it must not break. Before any code, an item gets a short design note in `docs/`, reviewed like code. The note covers its states, its migration, its contract changes and its tests.

**Compatibility, from 0.1.0 on:**
- **Migrations.** A migration that has reached `main` is never changed.
- **Existing rows.** Rows that already exist at an upgrade get a stated, fixed treatment, never whatever a new column defaults to.
- **Data changes that write to the log** run as a step in Go after the schema migration. Such a step runs as the system, can be run again safely, and has a test that the chain still verifies after the upgrade. A SQL migration cannot write a correct log event.
- **Contracts.** The agent contract and delivery contract v2 gain fields; a change in meaning is a new version.

## Built: ready for a first team (0.1.0)

Where an item has a design note, it is linked; [decisions.md](decisions.md) has the reasoning.

| | Item | Note |
|---|---|---|
| 1 | One image and a ten-minute quickstart that needs only Docker | [design-quickstart.md](design-quickstart.md) |
| 2 | The README as a front door, with films of the UI and of MCP | |
| 3 | Database setup without a superuser, for managed Postgres | [running.md](running.md) |
| 4 | One version everywhere: the binary, the MCP server and the client | |
| 5 | Proposal expiry, with `notAfter` on deliveries | [design-0.1.md](design-0.1.md) |
| 6 | A dry run, as the way in | [design-0.1.md](design-0.1.md) |
| 7 | Sign-in by issuer and subject, bound per tenant | [design-sign-in.md](design-sign-in.md) |
| 8 | Delivery contract v2: Ed25519, an audience, a deadline, and only an explicit answer is final | [design-0.1.md](design-0.1.md), [receivers.md](receivers.md) |
| 9 | One agent contract, over MCP and as JSON over HTTP | [design-0.1.md](design-0.1.md), [agents.md](agents.md) |
| 10 | The job queue in a schema of its own | [design-0.1.md](design-0.1.md) |
| 11 | Three shapes held by tests: an owner that is not a superuser, an embedded host with its own River, two instances on one database | |

0.1.1 followed with the fixes from a review of the whole code base, among them two guards in the database (migrations `0002` and `0003`). 0.1.2 followed with what generated tests and a review of the races around a decision found: a stricter check of a condition's plan (migration `0004`), a number the canonical form spelled differently from `jsonb`, and a decision that now locks its action. 0.1.3 brought the first two items of [Next](#for-the-dry-run), fields a reviewer can read and verdicts (migration `0005`), the check of the log against a head kept outside the database, and the evidence below: an upgrade test on rows 0.1.0 wrote, a model of the rules, and numbers for the log's lock. 0.1.4 brought what planning the pilot's dry run asked for: an agent set to only propose, actions defined before they are connected (migration `0006`), and times in the decisions export. 0.1.5 brought what the pilot's first evaluation asked for: an export of every dry run with who wrote it and why it waited, and the payload a person would have approved on a dry run's edit (migration `0007`). 0.2.0 brings a decision not to act (migration `0008`), trying a mandate against the record before granting it, a server that refuses a schema older than itself (migrations `0009` to `0013`), and facts a system attests, item 4's first two steps: a checker beside the system that answers for every proposal, claims paired with its facts, and conditions that read them (migrations `0014` and `0015`). 0.3.0 brings what it takes to take pgmandate into use: checks that hold up against slow checkers (migration `0016`), a plain setup with `explain`, the overview and the lists (migrations `0017` and `0018`), the web UI overhaul, a stand-in checker, a tenant's setup as a file, a one-page README with the quickstart held to CI, and a showcase example. 0.3.1 brings limits per key: a cap per key on an action and an "at most" on a mandate (migrations `0019` to `0022`). 0.4.0 brings the try's second round: a case reference on a proposal, a try that judges the latest attempt at each case and counts the comparisons that stood in the way (migrations `0023` to `0025`), and examples a mandate carries (migration `0026`).

## Next: what a team needs

### Now

The roadmap had grown long for one maintainer working evenings. These come first, because they decide whether pgmandate is the right layer for an agent's writes at all: whether a rule can rest on facts rather than claims, whether a receiver can be written safely, and whether a rule can bound a write per customer as well as in all. Everything else below is a menu, taken in turn.

- **Taking it into use, first,** in this order: the web UI overhaul ([design-ui-overhaul.md](design-ui-overhaul.md)) and a stand-in checker on the command line ([design-checker-standin.md](design-checker-standin.md)), setup from a file ([design-apply-file.md](design-apply-file.md)), a README that is easier to take in ([design-readme.md](design-readme.md)), and a showcase example that uses all of it as an outsider would ([design-portfolio-example.md](design-portfolio-example.md)), all built, and released as 0.3.0; then limits per key ([design-limits-per-key.md](design-limits-per-key.md)), built.
- **Facts a system attests,** with as-of times for replays: item 4. Steps 1 and 2 are built ([design-facts.md](design-facts.md#building-it-in-steps)): the check, the facts and the pairs, and conditions that read the facts. Steps 3 to 5 are on the menu; step 4 comes with item 6.
- **The try, second round,** from the pre-pilot ([feedback.md](feedback.md#1-december-2026-the-upgrade-the-try-on-the-evaluation-and-a-checker)): the latest attempt per case with the case reference (item 5), the terms that failed counted per term, the records of no action given context, and a dry run's *would allow* marked as not counting the budget. With item 3 ([design-try-second-round.md](design-try-second-round.md)). Built ([decisions.md](decisions.md#2026-12-04-the-try-counts-the-latest-attempt-at-each-case)).
- **Tests a mandate carries:** with the try, item 3, in the same note. Small, and useful from the first grant, before there is any history to try against. Built ([decisions.md](decisions.md#2026-12-07-tests-a-mandate-carries)).
- **The receiver kit and its conformance test:** item 6.
- **Limits per key:** item 7, built ([design-limits-per-key.md](design-limits-per-key.md)).

The items keep their numbers, so links to them hold. A dry run needs no receiver, so items 1 to 5 serve the dry run, and the receivers are written while it runs. Until an action has a checker (item 4), its dry runs are judged on what the agent wrote; with one, a claim paired with a fact is judged against the fact, and the try counts apart the proposals without facts ([design-trying.md](design-trying.md#what-it-is-not) says what a try's figures rest on).

### For the dry run

1. **A request a reviewer can read.** Built ([design-reviewing.md](design-reviewing.md)). Payloads carry ids, by design, and a list of ids is hard to judge.
   - An owner gives an action fields: a payload path, a label, and where it helps a link pattern, such as the order's page in the back office. A proposal's page shows the label, the value and the link, with the link's host beside it.
   - The label and the pattern are the owner's. The agent's value fills one encoded part of the path or the query, never the scheme or the host. The database holds the same rule, a test holds the two to the same answer on generated patterns, and a fuzz test holds every filled link to its pattern's host.
2. **A verdict on a dry run, with a reason a program can read.** Built ([design-reviewing.md](design-reviewing.md)). A person could only set a dry run aside, so a dry run told a team what its mandates would allow, and nothing about what its people would have said.
   - A person records what they would have done with a dry run, waiting or one a mandate would have allowed: approve, edit or reject, with a reason from a short list and an optional note. It decides nothing, and nothing is carried out.
   - A live decision writes its verdict too, and a rejection may carry the same reason. An agent, and the figures, can then tell "wrong amount" from "not our policy". The decisions export carries the verdicts, and the dry runs when asked for.
   - The next item sets a rule against these verdicts.
   - **A decision not to act.** Built ([design-reviewing.md](design-reviewing.md#a-decision-not-to-act)). An agent in a dry run records that it looked at a case and proposed nothing, with the action it considered and why; a person says whether that was right, and what should have been proposed. An evaluation then has its negatives, and a missed proposal can be counted.
3. **A mandate tried against the record before it is granted.** The try is built ([design-trying.md](design-trying.md)); suspending and lifting a mandate wait behind item 4. A person about to grant a mandate sees what it would have done.
   - A draft mandate (agent, actions, risk, budget, condition) is tried over the tenant's past proposals, dry runs included, the whole record or a window of it. Nothing is granted and nothing is written. Any person of the tenant may try one: in the web app from the grant form, or *Try a mandate* for a reviewer, and `pgmandate try` on the command line.
   - The answer sets the rule against what people decided, or said they would have: how many it would have allowed, how many it would have left to a person and why, and which it would have allowed that a person rejected or edited. For an edit, it also says whether the rule would have allowed the payload the person approved. Records of no action where a person named an action the draft covers are counted beside it.
   - Each proposal is judged with the code an execution uses: the same gate, and the database's own functions for the risk and the condition. A test generates actions, proposals and drafts, grants each draft and executes the proposals, and requires the same answer, reason for reason.
   - **Tests a mandate carries.** Built ([decisions.md](decisions.md#2026-12-07-tests-a-mandate-carries)). An owner attaches examples to a mandate: payloads, with facts where the action declares them, that it must allow, and examples that must wait. They run at the grant, where a failure refuses it, *grant anyway* or not; when they are changed, in place; and whenever an action they read is defined again, which is refused when it would allow an example that must wait, and made when it would make an allowed one wait, with the mandate marked. A condition with `<` where `<=` was meant, or a field that is missing, is caught before any real proposal meets it, as policy tests catch it in a policy engine. It works on the first day, when there is no history to try against, and costs little beside the try.
   - **A mandate's states are settled in the same note:** a draft is not stored, since a try is the draft; *in shadow* is a mandate that never allows, whose figures are a try over the proposals since it was granted; suspended by a person, allowing nothing until a person lifts it, with the database refusing it too; and ended, as today. Suspending and lifting wait behind item 4, with a migration. Shadow is on the menu. Built with suspension, from the menu:
     - **One switch that stops everything:** every mandate of a tenant suspended at once and every waiting delivery held, logged, with one button to resume. It is the first thing an operator asks for in an incident.
     - **A second person to grant:** above a risk or a budget the owner sets, a grant waits for a second owner, both recorded. A mandate is where a person hands authority to a rule, the highest-stakes act in pgmandate; this is "two approvers for high risk" applied to grants.
     - **Re-certification:** a mandate due for review after a number of days shows its figures since the grant (allowed, objected to by people, refused by receivers), a try over that time, and lapses unless it is renewed.
   - What it is not: proof that a rule is right. An approval is not evidence that a proposal was correct; rejections and edits are the signal.

4. **Facts a system attests, which mandates decide on** ([design-facts.md](design-facts.md); steps 1 and 2 built, 3 to 5 proposed). A condition reads the payload, which the agent writes, so today a mandate decides on claims, and an action that carries only ids, the narrow pattern a receiver should take, leaves it nothing to read ([feedback.md](feedback.md#1-december-2026-mandates-should-decide-on-attested-facts)). First, because a check is read-only: a dry run gets facts before any receiver writes.
   - Before any mandate is asked, pgmandate asks the action's checker, a read-only endpoint beside the system, for the facts its records hold; the checker signs them with a key the owner registered. An action not connected yet may have a checker.
   - Built in step 1: the check, the facts kept with the signed bytes, the pairs, the gate (`facts_missing`, `facts_stale`, `facts_key_removed`, `facts_mismatch`) in an execution, a try and the database, as-of times for dry runs, the export, the inbox and the agent's state, and a reference checker.
   - Built in step 2: conditions read `facts.*` beside `payload.*`, in both evaluators; an owner may hold an action to facts only, and require facts from the system of record for a live allowance.
   - A failed check, stale facts, or a claim that disagrees with the fact it is paired with leaves the proposal to a person, never to the claims.
   - The basis and the log name the facts by digest and the key that signed them. The reviewer sees claims and facts side by side; the export carries both, and the share that disagree is the agent's accuracy on facts, without an answer key.
   - Dry runs and the try decide on the facts, and the try counts apart the proposals that have none. A dry run that replays past cases asks for the facts as of each case's cutoff, and the checker says whether it read the system of record or a copy.

5. **What an evaluation reads, from the pre-pilot's second round** ([feedback.md](feedback.md#1-december-2026-an-evaluation-of-14-past-cases), points 1, 2, 3, 5 and 11). From the menu; the case reference comes first, with the try ([design-try-second-round.md](design-try-second-round.md)). One design note, since each adds to what is recorded about a case and to the export.
   - **A case reference** on `propose` and `record_no_action`: the request the agent answers, optional, set by the agent. Built ([decisions.md](decisions.md#2026-12-04-a-case-reference)). The same case tried twice, as a retry or under a new prompt version, is then one case in the inbox and the export, and "a repeat is seen" and a host's routing have something to go on. It is not the per-key field of item 7, which says whom a proposal is for.
   - **A tally of their own for dry runs,** per mandate and per key, counting the latest attempt per case at the case's time, so that many dry runs do not each show *would allow* against the same last place. It needs the case reference: without it a second replay of the same cases would wait on the first ([design-limits-per-key.md](design-limits-per-key.md#what-it-does-not-do)).
   - **The export narrowed** by the agent's stated version and by a window, as the try is.
   - **When a person first opens a proposal,** per person, exported, so review effort can be measured; the wait until the verdict says nothing of it.
   - **Refused proposals counted** per agent, action and code (a payload that fails the schema, a rate limit), without the payload, and exported: a quality signal, and a sign of probing.
   - **An audit verdict on what a mandate allowed,** live or dry, which decides nothing, with a sampled queue: once rules act without a person, a sample of what they let through is the check a team needs most. And records of no action kept in live mode, as a setting per agent.
   - **Send back instead of reject:** a verdict that returns a proposal to the agent with a note, for "the right action, fix one fact" or "find out more", and a `supersedes` link on the agent's next proposal. The inbox shows one case with its versions, with the case reference, and the record keeps "returned, then approved" apart from "rejected".

### Before an agent goes live

The pre-pilot's reviews put these ahead of everything that follows: the receiver is the real control, and personal data must be erasable before any action about end users goes live. Items 6 and 7 are on the [now](#now) list; items 8 to 11 follow in turn, and a team that plans a live write brings them forward.

6. **The receiver: a kit in Go, and a test any receiver can run.** The receiver is the work every system needs, and where a mistake does damage. It builds on facts a system attests (item 4): an action that carries only ids leaves a condition nothing to read but facts.
   - **The narrow pattern first:** a receiver that takes ids only and works out every fact and amount itself from its own records, such as "refund order O for customer C", where the receiver reads O, works out what was paid, and refuses a second refund of O or one past a cap per customer. A wrong or injected claim from the agent then cannot change the effect. It leads `receivers.md` and the kit's example.
   - **The receiver checks the facts again when it writes,** since they go stale: a delivery carries the facts the decision rested on, the receiver refuses with `facts_changed` when they moved beyond them, and answers with a result per fact.
   - **Claims the receiver checks again when it writes,** for an action without facts and for fields not paired with one: it reads the named claims in its own records, refuses on a mismatch, and answers with a result per claim, which pgmandate stores, shows and exports.
   - **The kit:** a check handler beside the delivery handler, signing its facts with the receiver's key. `examples/webhook` keeps the ids it has seen in memory, so a restart forgets them. The kit keeps them behind a small store interface, with a durable example. It also shows the two guards a receiver owes itself:
     - doing a thing once by the system's own fact, such as the order refunded, not only by the delivery id, since two proposals for the same thing are two deliveries;
     - its own caps per day and per key, which hold whatever was approved.
   - **The conformance test** sends a receiver, in any language, what it must refuse and what it must not repeat:
     - a bad signature, an unknown key id, another audience, another tenant
     - a delivery past `notAfter`
     - a repeated delivery, which must have no second effect
     - a refusal shaped so pgmandate keeps it, and outcome unknown
     - a check sent where a delivery is expected, which it must refuse; from a checker, a check for another audience or tenant, which it must refuse, and facts that fit the action's schema, signed with its key, and no effect, however often it is asked

     A test from outside cannot see an effect, or make a receiver refuse. So the receiver under test carries one test action that counts its calls and answers as asked.
7. **Limits per key.** Built ([design-limits-per-key.md](design-limits-per-key.md)). A budget counts all of a mandate's executions in a calendar month, whoever they are for, so one customer, or one agent's mistake, could use all of it.
   - An action names the payload field that says whom or what a proposal is for, and may cap how many are carried out for one key within a rolling window without a person. The cap is the action's, so it binds every mandate, and it counts what people approved too.
   - A mandate may say "at most" within a rolling window, beside the month: an hour for a burst, or its life for a total.
   - The database counts both, the cap under the tenant's log lock, and holds the basis to its counts.
   - Still to come: a tally of their own for dry runs, with the case reference (item 5); a key read from the facts, for a narrow action that carries an order and leaves the customer to the checker; and [budgets in money](#expected-by-adopters), which build on a mandate's "at most".
8. **Sessions that end with the person.** A session lasts a week by default and is not checked against the sign-in provider, so a person disabled there keeps their access until it runs out, and logging out of the provider leaves pgmandate's session alive.
   - For a pilot: `MANDATE_SESSION_TTL` set to a working day.
   - A default of ten hours or less, under a typical sign-on session, and the provider's back-channel logout ending pgmandate's session too.
   - The design note settles the rest. pgmandate keeps no token from the provider today, so tying a session to it means either keeping one or sending the person through the provider again, unseen. The threat model's line on sessions is restated with it.
9. **Erasure and retention of personal data in payloads while the log still verifies.** Ids are personal data too, pseudonymous ones, so a person's request to be erased reaches every proposal and rationale that names their id; today only purging the whole tenant erases anything. Digests in the log become keyed per proposal; erasing drops the key and the payload. Retention is the same done by age: payloads and justifications dropped after a number of days an owner sets, their digests kept, so the log still verifies. It changes the log's format, so its design note must say what happens to rows that exist. Needed before any live pilot whose actions are about end users.
10. **A database role of its own for the part that delivers.** Today any session of the application role can declare itself the system, the threat model's first admitted limit on the live path. A separate role narrows that, and is the first step toward a scope the application cannot declare for itself.
11. **Running on the pilot's own platform** ([feedback.md](feedback.md#1-december-2026-fitting-into-an-existing-agent-setup), points 19 to 26). Built already: the port read from `PORT`, JSON logs, the client's address behind a load balancer, and a Cloud Run section in [running.md](running.md#on-cloud-run). Still to do:
    - **IAM database sign-in** for the application role: an IAM user acting as a role without a password, made by the owner (`MANDATE_CREATE_APP_ROLE=false`), or a role name that is set rather than fixed; Cloud SQL's memberships for IAM users checked against the role check at start; the Auth Proxy, or the Go connector as an option; migrations run by a separate owner identity, as a job before each deploy. Tested against a real instance, Cloud SQL and AlloyDB.
    - **Metrics,** OpenTelemetry or Prometheus: proposals waiting, delivery outcomes (an *unknown* or a *not sent* above all), job failures, and refusals by the limits on sign-in and on proposals. And a health check that says whether the job queue runs, not only whether the database answers.
    - **Receivers behind cloud IAM:** an optional ID token, or a configured auth header, per connector, so a receiver can sit behind IAP or a private service; and an allowlist of private hosts in place of the one switch for every connector.
    - **An egress proxy, where a platform requires one.** Deliveries ignore proxy settings on purpose, since the receiver's address is checked at the connection actually made. A proxy the operator configures needs that check kept, on the address asked for before the proxy is.
    - **Upgrades with revisions that overlap:** migrations a server one version older survives, so a rolling deploy works, as a rule from here on, or a documented maintenance mode where it cannot be kept.
    - **A recipe for Cloud Run and Cloud SQL** in [running.md](running.md#on-cloud-run), end to end, once IAM sign-in is tested: the services, the migration job, the secrets, ingress, and an upgrade.

## Evidence, alongside

Claims the project makes, turned into tests and write-ups. None of it adds a feature. In this order:

1. **The two evaluators fuzzed against each other.** Built. A condition is evaluated in Go and again in SQL, and the log's numbers are written in Go and read as `jsonb`. Tests make conditions, plans, payloads and numbers from a seed, run each through both sides, and fail on any difference; two fuzz targets cover the logic that needs no database. A normal run is short, and a hunt runs millions of cases. The first runs found four things, each fixed with its case kept in the tests ([decisions.md](decisions.md)):
   - the database's check of a plan answered NULL for a plan with a field missing, and a CHECK constraint passes on NULL
   - the same check took a plan with a field of another operator, which the service cannot read
   - the compiler took an empty field name, which the database's check refuses
   - the canonical form left one kind of number unexpanded that `jsonb` spells out, so its digest changed through the database

   None let a mandate allow what it should not. Compiled conditions agreed between the two evaluators from the first run.
2. **Model-based tests against the database.** Built, one operation at a time (`model_test.go`). A small reference model in Go says what each operation must do to a proposal, a mandate's budget and a delivery. Random sequences, made from a seed, run against the kernel, and changes no rule allows are tried straight against the database as the agent, a person, the owner, the system and another tenant. After each step the database must agree with the model, and these must hold:
   - a decided proposal stays decided
   - a mandate's spend never passes its budget
   - a delivery that may have been sent never becomes *not sent*
   - a dry run is never carried out or delivered
   - the chain verifies

   A run must reach every state of a proposal and a delivery, or it fails. A hunt of 150 sequences, 9,000 steps and about 1,000 attempts at a forbidden change found nothing in pgmandate. Two at once is the hard part, and comes next; the races tested by hand are in `modules/proposals/races_test.go`.
3. **An upgrade test from a database with rows in it.** Built (`upgrade_test.go`). `testdata/upgrade/v0.1.0.sql` holds the rows the 0.1.0 release wrote itself: its demo, and an approval with an edit. The schema is taken back to 0.1.0, those rows are loaded as they were, and the schema is upgraded to today's. Every row reads as it did, the log verifies with the same head, the decisions get their verdicts, and the rows still work: the sweep ends the proposal and the delivery left waiting, a dry run gets a verdict, an old action gets fields, and the log grows on. Every new migration is held to it.
4. **Numbers for the log's lock.** Measured (`bench_log_test.go`, and [design.md](design.md#throughput)). One tenant takes about 100 decisions a second with one worker and about 320 with eight; eight tenants side by side take about 500. The lock is felt, and is far from the limit a first pilot meets. Making the lock a row, after the attack under 5, cost up to about 9% for one tenant with eight workers, and nothing measurable otherwise.
5. **An attack on its own privilege model, written up.** Done ([privilege-attack.md](privilege-attack.md)). The author attacked the rules from the application role and from a role with no rights: the setting that allows a purge, the functions that run with their owner's rights, advisory locks any session can take, the check on a receiver's address. It found four things, each fixed with a test that failed before its fix:
   - a temporary table named like the catalog opened the append-only guard;
   - an operator of a role's own reopened a decided proposal, where the role may create a schema;
   - a role with no rights could hold a tenant's locks, and with them every tenant;
   - a decision could give a proposal a new id.

   The guards now run with a search path of their own, the start refuses an application role that may create a schema, the locks are rows only the application role may lock, and a proposal keeps its id. First-time setup is still held by an advisory lock. An outside review still comes after.
6. **Web tests that exercise behaviour.** Most of the web app's tests match the source text. They are replaced by tests that render a component or drive a browser, a page at a time, as pages are touched.

**Upkeep, done:** the release image is built by cross-compiling, without an emulator, and the build has a time limit. A release build hung under emulation once. Every pull request that touches the image now builds it for both architectures, as a release does.

## Being found

The project is of use only to teams that know it exists and can judge it quickly. Writing loses to code unless it is tied to it, so each thing that ships gets its write-up:
1. **The fuzz and the model-based tests:** what they found, and how a claim became a test.
2. **The try:** setting a rule against people's verdicts before granting it.
3. **A pilot,** when there is one, as a short case study with its figures, such as how often people agreed with the agent unedited and what share a rule would have covered, whatever they show, and where the team agrees to it.

Beside those:
- **Leading with what is still its own:** standing, bounded grants for agent writes, tried against the record before they are granted, with the database as a second gate. Signed delivery to a receiver that checks again is the right design, and no longer unique. For a dry run, its own value is *would allow*, worked out by the code that would enforce it; an evaluation platform is the substitute for the rest.
- **The landscape brought up to date for late 2026:** agent gateways with identity and default-deny policy, action layers that hold tool credentials, signed single-use authorisation receipts, evaluation platforms, and gateways with an approval mode. Each source is checked before it is written in, and an entry is called a substitute where it is one for a small team.
- **The design written up:** the database as a second gate and the mandate as a bounded grant, for people who will never run it.
- **How it was built:** with AI coding agents, and how their work was checked.
- **The contracts as a short specification** of their own: the mandate as a grant, and the delivery contract with its test vectors. A reader should be able to build a receiver, or a second implementation, from it.
- **Experience fed back to the standards work,** where a running implementation is useful input: the IETF's individual drafts on agent audit records and on the history of an agent's authority, and MCP's work on tool risk annotations. pgmandate builds against a standard once it is final, and exports to a draft's format only as a versioned adapter.

## After that: a list to choose from

Each item has a reason to exist. Which ones get built, and when, follows what is most worth building next, and what any team that uses pgmandate runs into.

### Not yet common

Ideas from research and practice that fit the scope's [principles](scope.md#principles). In November 2026 they were found in papers and prototypes, or shipped in a form where a model decides, as in the coding agents' automatic approval modes.

- **The record as feedback.** An agent should not propose what people reject, over and over. The record may make an agent's *proposals* better; it never widens what the agent *may do*. Only a person does that.
  - **Its own outcomes, in a form to learn from.** The agent already reads the decision, the note, the payload as decided, and the reason and verdict a person gave ([verdict](#for-the-dry-run)). On a dry run's edit, the payload the person would have approved is kept and exported; on a live edit, the agent reads the payload as decided.
  - **A repeat is seen.** A proposal that matches one a person rejected is marked as such for the agent and for the reviewer, with the earlier note.
  - **Guidance per action, written by an owner,** returned with the action list. It is the owner's text, so the agent may trust it.
  - **Figures per agent, model and version:** approved unedited, edited, rejected. They are for the team that tunes the agent.
  - **What it must not become:**
    - pgmandate does not train or run agents.
    - Notes go back to the agent and its model provider, so they keep to ids.
    - An agent reads only its own outcomes, unless an owner shares an action's.
    - An agent that learns what gets approved can learn to persuade, which is why an owner can hold an action's mandates to facts a system attests (item 4) rather than the agent's claims, and why a receiver checks again when it writes.
- **A mandate that stops itself.** An owner sets what suspends a mandate: receivers refusing its deliveries, people rejecting or editing what it would have covered, or a monitor's alarm. A suspended mandate allows nothing until a person lifts it, and both are logged. It is the suspended state a person can set by hand.
  - A model may be one of the monitors. It can only stop a mandate, never allow a proposal. A flag works the same way today: it keeps a mandate from allowing the one proposal it is on.
  - Someone who can trigger a suspension can stop work, so the thresholds are the owner's, and a suspension sends everything to people rather than refusing it.
- **A hold, and a declared reverse.**
  - An action may set a hold: what a mandate allows waits that long before it is delivered, and a person may cancel it meanwhile.
  - An action may name the action that reverses it. "Undo" then makes a linked proposal, decided like any other.
  - An owner can keep an action with no reverse from every mandate.
  - A reverse is a second action, not an erasure, and the documentation says so.
- **Paths the agent could not verify.** A payload cannot say that a value is a guess. An agent could mark the payload paths it could not check, such as an amount it estimated: a condition that reads one never allows, so the proposal waits for a person, who sees which values are unconfirmed. It is the agent's own word, so it may only hold a proposal back, never let one through; facts a system attests, item 4 [for the dry run](#for-the-dry-run), are what let one through. Raised by the pre-pilot's first run.
- **The log's latest hash, receipted outside the database.** The database's owner could rebuild the log. A signed statement of the latest hash, registered with a transparency service (the IETF's SCITT), and the receipt kept, lets anyone show that the log they see is the one that was. The first step is built: `verify` prints the head, and `-head` checks a head kept anywhere outside. A receipt adds a third party's word for when a head existed, which is worth its key when someone asks for it.
- **Figures on the reviewing itself:** time to decide, how often a proposal is edited, the share carried out without a person. They show a team whether its review is real. They are about the tenant's process, and what is shown per person is the owner's choice and subject to workplace rules.
- **Suggested mandates from past decisions,** never a one-click grant. The try under [Next](#for-the-dry-run) is what a suggestion is shown with.

### Expected by adopters

- **Waiting without polling.**
  - **A callback when a proposal is decided**, so a run that suspended resumes without polling:
    - An owner registers the address per agent; an agent never chooses where pgmandate calls. The address is held to the same checks as a connector's.
    - It is signed with the deployment's key, under an audience of its own, so a callback can never pass for a delivery.
    - It carries only "proposal X changed"; the host reads the rest with its own token.
  - **As an MCP Task.** Tasks are now an official MCP extension. `propose` can return a task that is *working* until the proposal is decided, with the expiry as its lifetime, and cancelling it withdraws the proposal. A proposal that waits for a reviewer is not `input_required`: that is for input from the agent's own client.
  - **The MCP server checked against the 2026-07-28 specification,** whose core is stateless: the client's information, which provenance is read from, now comes with each request, or not at all.
- **Clients in Python and TypeScript**, generated from the agent contract, and **the Go client as a module of its own** (`gen/` and `sign`), so a host that imports it does not pull River, pgx, testcontainers and CEL into its own module graph.
- **One framework adapter, for the first team's framework, in a form that governs.**
  - The governed tool's body proposes and waits for the receiver's result. The agent's process never holds the system's credential.
  - Waiting hours for a person is what durable execution does well. Where a team runs Temporal or Restate, the natural form is an activity that proposes, with the decision arriving as a signal through the callback above.
  - An adapter that only answers a framework's approval hook (`needsApproval`, `canUseTool`, `interrupt`) pauses a tool that then runs with the agent's own credential. That is recorded approval, not governance, and it is offered, if at all, under that name.
- **Receiver templates in Python and TypeScript,** held to the conformance test above.
- **Deciding from a phone.**
  - A decide page that reads well on a phone, reached from the notice's link.
  - A reminder before a proposal expires, and a second person told when the first has not decided.
  - **A plain webhook notifier**, so any chat tool or paging system hears when something waits. It still carries none of the agent's text.
- **Notifier addresses encrypted** under a key outside the database. They are bearer capabilities, and they sit in every backup today.
- **Budgets in money**, as a second limit beside the count.
  - The limit is an amount per currency, with no exchange between currencies.
  - An action names the facts that carry its cost and currency, as its checker attests them (item 4). Only facts: a cost read from the payload would be the agent's claim, the very thing a budget in money must not rest on, and a narrow action carries none. An action without facts has no budget in money. Those names are fixed on the proposal when it is made, so an owner cannot remap them before a decision. The database reads them as it does a condition.
  - A cost that is missing, negative, not a number, or in a currency the mandate has no budget for waits for a person.
  - The cost must be what the receiver carries out. The conformance test checks it, and the threat model gains a line of its own: an agent cannot understate the cost.
  - It caps an agent splitting a large request into small ones at the month's budget. It does not stop the splitting.
- **Two approvers for high risk:** two different people, each recorded. A second person to grant a mandate is the same rule applied to grants, with suspension (item 3).
- **The signing key in a key management service,** as an option, such as Cloud KMS where its Ed25519 keys suit. No cloud becomes required. Until then, [running.md](running.md#on-cloud-run) says how to keep the key from everyone but the server.
- **Agents and people through the organisation's identity provider:**
  - **Agent identity from the provider:** a JWT from a configured issuer, its client or subject mapped to an agent, and optionally a cloud workload identity directly, in place of a long-lived `mnd_` token an owner issues.
  - **Who an agent acts for:** a "requested by" on a proposal, set only by a trusted caller such as a gateway that names the person, shown in the inbox and carried in the delivery; a person never approves what was requested in their name.
  - **Groups to roles:** a groups claim from the provider mapped to a tenant's roles, in place of adding each person by email.
- **Conditions that compare with the time of the decision.** "Within 30 days of the order" today rests on a number the agent worked out, which ages while the proposal waits. A condition may compare a timestamp field in the payload with the time of the decision, by the database's clock. Both evaluators and their differential tests change, so it gets a design note of its own.
- **For a reviewer who is not an engineer:**
  - an edit field by field, from the action's fields, instead of raw JSON;
  - evidence references a reviewer can follow: an owner sets a link pattern per evidence source, under the fields' rule, so the agent fills one value and never the host;
  - a chat notice that may carry the owner's field values, such as ids and links, still with none of the agent's text;
  - verdict reasons an owner can label in the team's own words; the stored codes stay as they are;
  - a change to configuration shown as before and after: the receiver's answer to a check, or evidence the reviewer reads as a diff.
- **The command line for scripts:** `-json` output on every command that lists. Setup from one file is built ([design-apply-file.md](design-apply-file.md)).

### When a team has the need

- **A bridge to an existing MCP server,** built when a team has a remote MCP server to govern. It is a receiver, run next to the system, that carries out decided proposals by calling the server's tools with a credential only the bridge holds. What it needs:
  - **Outcome unknown, from contract v2.** Upstream tools take no idempotency key, so a call is made once. The bridge records a delivery id durably before it calls. A delivery it has seen but not finished, or a call that timed out, is outcome unknown.
  - **Upstream authorization,** usually OAuth.
  - **Its own identity.** An owner issues the bridge a credential of its own, which can read actions and propose mappings, and nothing else.
  - **Mapping.** The bridge reads the server's tools and *proposes* a mapping. An owner confirms it in pgmandate: key, risk, and the tool's input schema as the payload schema.
    - The database keeps a bridged action from being delegated until an owner says otherwise, so the bridge cannot raise its own authority.
    - A hash of each mapped tool's definition is kept. A tool whose definition changes upstream is refused until it is mapped again.
    - The bridge refuses tools that are not mapped. The documentation asks for an upstream credential scoped to the mapped tools.
  - **No reads.** Passing reads through would let the credential holder make calls with no decision behind them.
  - **What it reports.** The bridge returns the tool's name, its definition hash and a digest of the arguments with the result, so the log shows what was called, not only that a delivery went out. Upstream descriptions and results are untrusted text.
  - **Mandates on bridged actions.** The bridge cannot check claims, since it has no records of its own. A mandate on a bridged action therefore rests on what the agent wrote, which is why bridged actions start with a person deciding.
- **A connectors gateway as a trusted proposer,** the bridge placed in a gateway a team already runs. For a governed write tool, the gateway calls `propose` instead of its handler, keeping its own tool schemas, and carries the write out only on a signed delivery, as a receiver. It is not the decision endpoint ruled out below, since nothing runs without a decided, signed delivery. It needs agent identity from the provider and "requested by" (above), and a way to carry out a write hours later: the gateway acting as a machine, or as the approver, or with a credential stored per person. A design note comes before anyone builds it.

## Later, when someone needs it

Each of these is real, but none blocks a first outside team. They are listed so that nothing done earlier closes them off.

- **What a platform review asks for, once a team outside depends on it:** a stability promise (1.0, or a supported minor line with upgrade notes), a runbook for high availability and on-call, and a second maintainer or adopter. A pilot run by someone other than the author counts for more as evidence than one the author runs.
- **Proposals that bundle several actions,** such as an advisor's set of configuration changes. Until a team needs one decision over many changes, [agents.md](agents.md#one-proposal-per-change) asks for one proposal per change.
- **Environments as a field of their own,** so the same action against a test environment and production can be told apart by a mandate and a reviewer, not only by a payload field.
- **Embedding:**
  - the server as an importable package
  - creating a tenant with the host's own id
  - a hook for the host's own session variables
  - the application role as a group role; this needs care, since a host's whole application would then act with pgmandate's rights
- **People:**
  - more channels: Microsoft Teams and email
  - routing by action or department
  - approving from the chat, bound to the payload's digest, never tied to a person by name
  - the inbox as a triage tool: grouped by why proposals wait, filters, a "mine" view, and no bulk approve
  - departments as scopes
  - passkeys
  - an idempotency key on the people API, so a grant sent twice is one mandate
- **Conditions:**
  - the rest of CEL, evaluated by the service, with the database checking that the condition cited is the mandate's own
  - a *refused* outcome for what must never happen
  - a condition built from the action's schema, field by field, for owners who do not write CEL
- **Agents:** typed tools, each action offered as its own MCP tool. Action keys contain dots, which some clients refuse in tool names, and the payload must sit under a field of its own so it cannot collide with the rationale or the idempotency key.
- **The record:**
  - an inventory: every agent, what it may do, what it spent, how much ran without a person
  - exports as an evaluation dataset. Every decision is a person's verdict on an agent's proposal: approved unedited, edited, or rejected, by model and version. That is a labelled set for evaluation tools such as Langfuse, Arize Phoenix or Braintrust.
  - a feed for security monitoring
  - an export in the format of an IETF agent audit draft, as a versioned adapter; the drafts are individual and still moving, so none becomes the log's own format
  - the database checking that each decision writes its event, and the event's hash
- **Scale, and not a choke point:**
  - Failing closed is right for changes, and reads never pass through pgmandate. It stays optional per system: a team sends through it only the changes worth governing.
  - several instances with a replicated Postgres, and a latency budget
  - pagination and streaming exports
  - a narrower lock on the log, once it is measured
  - a fair share of delivery workers per tenant
  - per-agent call limits held across instances
  - a Helm chart
  - written guidance on TLS, connection poolers (River needs a direct connection or poll mode), backup and restore (the role first) and upgrades
- **Hosted for several organisations:**
  - sign-in per organisation
  - sign-up
  - a signing key per tenant
  - a way for receivers behind a firewall to fetch decided proposals instead of being called; the signed body does not depend on how it travels
- **Other integrations:**
  - a policy engine hook, so a mandate can also ask Cedar, OPA or Cerbos
  - a bridge for REST APIs described by OpenAPI, on the terms of the MCP bridge
- **Documentation:** a mapping to the EU AI Act's articles on logging and human oversight (12, 14 and 26) and to the OWASP top 10 for agentic applications, as practice that supports those controls, not as a compliance claim.

## Deliberately not

- **People as proposers.** pgmandate governs an agent's writes: an actor with no judgement, steerable by what it reads, whose credentials are taken away and replaced by rules a person can trust. A person with production rights and a limit to keep has an access and approval problem that admin tools and approval workflows already serve; making people proposers would make pgmandate one of those, a crowded market, and costs new identity rules for every proposal. The case is served inside the scope: a team's own admin tool registers as an agent and proposes for its users, and "requested by" ([expected by adopters](#expected-by-adopters)) names the person and keeps them from approving their own request.
- **A gateway or proxy in pgmandate itself.** Putting pgmandate in front of MCP servers was the plan until November 2026. The bridge replaces it: the credential stays next to the system, and pgmandate stays out of the gateway market, where others are ahead. See [decisions](decisions.md).
- **A decision endpoint for someone else's gateway.** Answering a gateway's "is this call allowed?" would leave the credential at the gateway. By the scope's own terms that is recorded approval, not governance.
- **A model that approves.** A model may stop a mandate, and its output may be shown to a person as a claim. It never allows a proposal, and it never widens a mandate. A track record may suggest a wider mandate; a person grants it.
- **A switch that fails open.** When pgmandate cannot be reached, a governed change does not happen.
- **A risk score worked out by the system.** Risk is what an owner set on the action, so a person can say why a proposal waited.
- **Storage other than Postgres, and a Postgres extension.** The database as the second gate is the point. Plain migrations run on managed Postgres; extensions often do not.
- **Signed mandates an agent carries.** They would give the agent a credential again, and they cannot be revoked at once or counted against a shared budget offline.
- **Infrastructure for running agents:** sandboxes for agent code, agent memory, training, messaging between agents, caching and model routing. pgmandate governs what agents change.
