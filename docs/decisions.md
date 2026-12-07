# Decisions

Newest first. A decision that changes the rules also changes `AGENTS.md`. A decision that changes what pgmandate is also changes [scope.md](scope.md).

## 2026-12-08: 0.4.0

- **0.4.0 is cut with the try's second round,** the three entries below: a case reference on a proposal, a try that judges the latest attempt at each case and names the comparisons that stood in the way, and tests a mandate carries. With it, [design-try-second-round.md](design-try-second-round.md) is built as a whole.
- **A minor release, not a patch,** although what is added changes no shape a client or a receiver relies on: a try of a record whose agents name cases now judges the latest attempt at each, so the figures it gives change by default (`every_attempt` gives the old ones), and a mandate's examples can now refuse a grant and a definition that 0.3.1 made.
- **Four migrations since 0.3.1** (`0023` to `0026`). A database is upgraded when the server starts. `0024` builds an index without blocking writes; [running.md](running.md#upgrading) says what to do if it is interrupted.
- **Give mandates examples once every server runs 0.4.0.** A 0.3.1 server beside the new schema reads and grants mandates as before, without examples, and writes proposals without a case reference. It cannot change examples, and does not judge them when an action is defined through it, so a definition made there is not held to them ([threat-model.md](threat-model.md)).
- **The README's three pictures are taken again,** from the quickstart walked to its end: the mandates page now offers an owner examples on each mandate. The script takes them in UTC, as the setup file's dates are, so a mandate's last day reads as the file says wherever they are taken.

## 2026-12-07: tests a mandate carries

Built as the third and last part of [design-try-second-round.md](design-try-second-round.md#6-tests-a-mandate-carries) sets out, with `0026`.

- **An example is judged with the execution's code, in its order:** the gate (`WhyNotCandidate`, the payload as the schema keeps it, the risk the action assesses, the steering-text tripwire over the payload's strings), the facts as attested now by a key the action trusts and from the system of record, then the mandate alone: it covers the action, at that risk, and its condition holds. A seeded test (`examples_random_test.go`) proposes each generated example's payload under a mandate of the same terms, has the checker attest the example's facts, executes it, and requires the reason the execution records, reason for reason; and requires that the database keeps an example saying what happened and that the service refuses one saying the opposite.
- **What an agent could not propose, an owner cannot give:** a payload off the action's schema, facts for an action that declares none, and facts off its facts schema are refused when given, as invalid, whatever the example expects. A wait may name the reason it waits for only from the reasons an example can meet (`mandates.ExampleReasons`); the budget, an "at most", a cap and a connection are counts and plumbing, not the rule.
- **A builtin action whose code this process does not have,** an embedded host's when the binary serves its tenant, is not judged here. Such an example counts as holding and says it was not judged, rather than failing every grant made from the command line or the web app of a server without the host's code.
- **Judged as they are typed** through a call of their own, `CheckExamples`, open to any person of the tenant as a try is; the grant form and `plan` judge the same way. A failing example refuses the grant with *failed precondition*, and *grant anyway* does not pass it.
- **Changed in place** by an owner, through `SetMandateExamples`, on a mandate in force: the database's guard lets an owner change the examples column and nothing else with it, and only while the mandate is not revoked. Setting the examples a mandate has is allowed, so a file applied again goes through, and is logged as any change (`mandate.examples_set`, with the count and a digest). A revoked mandate keeps its examples and is not judged.
- **The race between examples and a definition** is closed by the lock order: a grant or a change of examples locks the actions its examples name, `FOR SHARE`, before the mandate; a definition holds its action's row and then locks the mandates in force over its key, `FOR SHARE`. The first definition of an action has no row to lock, and [threat-model.md](threat-model.md) says what that leaves.
- **An example that no longer holds is worked out when read,** on the mandate, in the list, on the overview and in the answer to the definition that made it so, and never stored, as the design note said.
- **The database bounds the examples' size at 128 KiB of its own text** where the service holds the compact JSON to 64 KiB: `jsonb` writes its text with spaces the compact form has not, so the database's bound is a limit on what reaches the table, not the same figure computed twice.
- **Agents never see examples:** the agent contract's view of a mandate names its fields, and examples are not among them.
- **The model test sets a mandate's examples beside its steps,** drawn from a generator of their own, so every sequence is the one it was without them; that it passes unchanged is the claim that examples never change what a mandate allows.

## 2026-12-04: the try counts the latest attempt at each case

Built as the second part of [design-try-second-round.md](design-try-second-round.md) sets out. No migration: `mandate.has_later_attempt` from `0023` answers the try's question with the try's end.

- **A try judges the latest attempt at each case within its window,** and counts the earlier ones apart, with how many of them a person rejected or edited. *Every attempt* judges them all, as before. A proposal without a case is judged as before, so a record without case references gives the figures it gave.
- **A later attempt sets an earlier one aside whatever the actions,** as the design note decided, and a case is therefore one request, not a ticket's whole life. The review asked whether only a later proposal of the same action, or a record of no action, should; but a second attempt that picks another action is most often the correction the try is meant to credit, and with the same action only, the first attempt's rejection would still count. An agent is told instead to name a ticket's next request as a case of its own.
- **An earlier attempt that was carried out still counts under an action's cap for its key,** whether a person approved it or a mandate executed it. The try does not judge it, but it happened, the cap is about what happened to a customer, whichever attempt it was, and a live execution of the later attempt counts it. The review found the first version counting only a person's approval, which let the try allow a second refund to a customer a mandate had already refunded; a test now holds the try to the live execution there. A proposal the try judges stays counted by the draft: a mandate's execution the draft would not have allowed is not counted, since under the draft it would not have happened.
- **A dry run is an attempt as a live proposal is.** The review asked whether a dry run should set a live proposal aside. Dry run is the agent's mode, not a proposal's choice, so it happens only when an agent put back in dry run replays a case it proposed live: it tried the case again, and the live proposal's page says so. Keeping the two apart would make a try, which judges both, count that case twice.
- **Records of no action are latest attempts too,** in what the try says of them and in the count of proposals the agent should have made. A record a person rejected and a later attempt set aside, which may or may not have corrected it, is counted apart (`earlier_missed`), as rejections set aside are, so that reusing a case never takes a miss out of sight.
- **The comparisons that stood in the way are named by the service's evaluator** (`mandates.TermReader`), as the condition writes them and never with a value, on the proposals the database left with `condition_not_met`. *Alone* evaluates the condition again with that comparison taken as met everywhere the condition has it, so a comparison written twice is one term. A proposal where the service's evaluator names nothing is counted under the condition as a whole; the differential test of the try against executions, which gained cases and replays, holds that count at zero.
- **The terms are listed most failed first,** then by how many each alone stood in the way of, then by their text: a person tuning a draft reads the comparison most in the way first.
- **A try link opens a try for anyone of the tenant** (`/mandates?try=1&…`), and for an owner too: the mandate it comes from, such as the one a dry run would be allowed under, may be in force already, and a grant from it would be a second one.
- **The note on a dry run's *would allow*** is on the inbox's card of the mandate that would allow it, in `pgmandate proposals` whenever it lists one, and in the export's usage. `pgmandate try` prints what its figures rest on, as the web app does.
- **One mandate is read by its id** (`MandateService.GetMandate`), ended or not, by any person of its tenant, as the list has it. The note's link reads the mandate it fills in that way, and so does the inbox narrowed to one mandate, rather than reading every mandate the tenant ever had.

## 2026-12-04: a case reference

Built as the first part of [design-try-second-round.md](design-try-second-round.md) sets out. Migrations `0023` to `0025`.

- **An agent may name the case a proposal or a record of no action is about** (`case_ref`), in a run id's form. It is optional, and nothing that decides reads it.
- **The key names the case too, compared beside the request's hash, not in it.** The hash is what it was before cases, so a key an agent used under 0.3.x is still the same request, and during a deploy a server of either release recognises a repeat: an older one that takes the retry of a proposal a newer one stored with its case computes the same hash, and answers with the first proposal. The same key with another case, or without the one it was made with, is a conflict on a server that knows cases. A test holds the old hashes. (A first version put the case in the hash; the review found that it broke a retry in that direction of a deploy.)
- **A retry that names a case gets back a proposal made without one,** under the same key and with all else the same. During a deploy a server older than case references takes the request, drops the case and stores the proposal without it; the agent's retry then reaches a new server. Refusing it would break "done once", the principle that a repeat returns the first answer; accepting it does nothing twice, and the proposal keeps no case. The other way stays a conflict.
- **The export names the latest attempt** (`latestAttempt`) beside `earlierAttempt`, since an export without records of no action, or without some dry runs, may not hold the attempt that set one aside.
- **A case is the agent's own.** Two agents that name the same ticket make two cases, since each attempt is judged by that agent's mandates and an evaluation is per agent.
- **An attempt is a run's.** A proposal is an earlier attempt when a proposal or record of no action of another run, at the same case by the same agent, came after it; one made without a run id is a run of its own. Order is by when it was made, then by id, so two made in the same instant are still ordered. The database answers the question (`mandate.has_later_attempt`), for the export now and for the try next.
- **It stays off the permanent log,** which holds its digest; the call log holds its length. It can name a customer's ticket, so it is treated as the payload's ids are.
- **A proposal's page lists at most 50 attempts,** the newest, and says when there are more; the inbox filters by case from the address, in every view. The agent's `list_proposals` finds its own by case and leaves out records of no action, as it always has.
- **The index is built `CONCURRENTLY`, and a file that does that sets no level,** so `0025` sets the level alone. Tests a mandate carries take `0026`.

## 2026-12-04: the roadmap no longer waits on a pilot

- **The pre-pilot ended.** It evaluated pgmandate on a support agent's past cases, and its verdict was that pgmandate is promising. The team does not take it further now, for its low volume and its timing; nothing in pgmandate was the reason ([feedback.md](feedback.md#4-december-2026-the-pre-pilots-conclusion)).
- **No pilot is planned, and work does not wait for one.** The roadmap had a checkpoint after a pilot's dry run, whose figures were to decide what is built next, and items marked "when a user needs it". Without a pilot in sight that would stop the work, though the evidence so far says the design is right. The aim and its measure stay: a team outside its author runs an agent through pgmandate. What gets built is what is most worth building next, with the pre-pilot's findings as the best evidence of what a team needs; a team that pilots later reorders the list.
- **The order of the now list stands:** the try's second round with tests a mandate carries ([design-try-second-round.md](design-try-second-round.md)), then the receiver kit and its conformance test.
- **Two headings of the roadmap are renamed,** *Next: what a team needs* and *After that: a list to choose from*. No link from outside the roadmap pointed at them.

## 2026-12-03: 0.3.1

- **0.3.1 is cut with limits per key,** the entry below, a day after 0.3.0: the last of the items that decide whether pgmandate is the right layer for an agent's writes, and the fix for a deadlock between a replaced mandate and an execution under it, which 0.3.0 has.
- **A patch release, since nothing a client or a receiver relies on changes shape.** What is added: fields in the people's API and the agent contract, three reasons a proposal waits, a budget kind and the cap in a delivery's basis, and `-json` on five commands. An agent's `get_proposal` wait may now end sooner than at a decision, when the reason a proposal waits becomes known.
- **Four migrations since 0.3.0** (`0019` to `0022`). A database is upgraded when the server starts. Two of them build an index without blocking writes; [running.md](running.md#upgrading) says what to do if one is interrupted.
- **Set a cap or an "at most" once every server runs 0.3.1.** A 0.3.0 server beside the new schema works as before, except that an execution it makes under one of them is refused by the database and waits for a person.
- **A check, or a delivery, whose deadline had just passed was ended minutes late.** Its job asked to be retried at the deadline; when the last attempt ended a few milliseconds after it, the queue took no retry time behind it and backed off as it does by default, about four minutes after four errors. The retry is now set a second ahead, where the job finds its time up and ends. In 0.3.0 too; found when CI's large demo timed out waiting for one such check.
- **The README's three pictures stand:** none of them shows what changed.

## 2026-12-03: limits per key

Built as [design-limits-per-key.md](design-limits-per-key.md) sets out, after two reviews of its first version. Migrations `0019` to `0022`.

- **An action names its key field,** the payload field that says whom or what a proposal is for, and may cap how many are carried out for one key within a rolling window without a person. The database reads the key itself and fixes it on the proposal.
- **The cap is the action's, not a mandate's,** where the roadmap's item had it on a mandate. On one mandate it would be passed by any other mandate that covers the action, such as one for every agent beside an agent's own. On the action it binds them all, and it outlives a mandate that is replaced.
- **The cap counts what people approved too.** After anything was carried out for a customer, the next for that customer within the window reaches a person, whoever allowed the first. A person is not held to it.
- **A mandate may say "at most"** within a rolling window, up to three times, beside the month's budget: an hour for a burst, or its whole life for a total. It counts the mandate's own executions, under the mandate's lock, as the budget does.
- **The cap is counted under the tenant's log lock,** which every decision takes anyway. An execution and a person's approval of an action with a cap take it before the status changes. The locks are taken in one order: the proposal, the action, the agent, the mandates, the log.
- **A grant that replaces a mandate could deadlock with an execution under it,** on `main` until now: it wrote to the log before it locked the old mandate. It locks the mandate first now. An execution that meets a replacement then reads the mandates again, and where the grant began after the execution did, is run again in a new transaction: a mandate holds from its grant's start, and the database's clock in a transaction is that transaction's start. A proposal is not left to a person for having been executed while its mandate was replaced.
- **The delivery contract's basis gained a budget of kind `window` and the cap per key, within version 2** ([delivery-v2.schema.json](delivery-v2.schema.json)). Fields were added and one list of values grew; nothing a receiver must read changed. A receiver that validates deliveries against the schema takes this release's schema before its tenant sets an "at most".
- **A dry run is held to both and spends nothing,** as with the budget. The roadmap's tally of their own for dry runs is not built: a tally per key cannot tell a second replay of the same cases from a second request for the same customer. It moves to roadmap item 5, with the case reference.
- **The try counts them,** in the order the proposals were made. It says where its figures differ from an execution's: a replay counts when it was replayed, the counts start empty where its window starts, and with one agent named it does not see what other agents had carried out.
- **Three small things from the showcase:** an agent's `get_proposal` wait ends when the reason its proposal waits is known; `tenant create`, `agent create`, `agent token`, `sign-in-link` and `try` print JSON with `-json`; and the showcase's README says what its model interface is.
- **An index on a table that exists is built without blocking, in a file of its own.** [schema.md](schema.md) is the guide to changing the schema without stopping a tenant, and [AGENTS.md](../AGENTS.md) points to it.
- **One migration that had reached `main` was changed,** against the rule, on the maintainer's word: `0018` built an index on the log inside its transaction, which held every write to the log until it was done. The index moved to `0019`, built `CONCURRENTLY`. No database but the maintainer's own and the pre-pilot's had run `0018`, and one that had keeps its index. The rule stands for every other migration.

## 2026-12-02: 0.3.0

- **0.3.0 is cut** now that taking pgmandate into use is done as a whole, as decided below. It holds everything since 0.2.0: checks that hold up against slow checkers, a plain setup (one model page, reasons in plain words, `explain`), the overview and the operational minimum, the web UI overhaul, a stand-in checker on the command line, a tenant's setup as a file with `plan` and `apply`, the README as one page with the quickstart held to CI, and the showcase example.
- **Three migrations since 0.2.0** (`0016` to `0018`: slow checkers, the overview, the lists). A database is upgraded when the server starts, as from every release since 0.1.0.
- **The quickstart pulls this image.** Before it, the quickstart's text said to build from the clone; that sentence now matters only on a clone ahead of the release.
- **Next is limits per key,** as before.

## 2026-12-02: a showcase example, a trading agent on paper money

Built as [design-portfolio-example.md](design-portfolio-example.md) sets out, from the plan the pre-pilot's session wrote and this side reviewed. No change to pgmandate but one sentence in the web UI, which said steering text was in a payload when it was in the agent's account.

- **`examples/portfolio` is the showcase:** one agent, made of four sub-agents, trades for one person on a simulated account. Where she granted a mandate it trades on its own; the rest waits for her. It is what pgmandate is for, shown in a setting anyone follows, and it says on every screen that nothing in it is real.
- **It uses pgmandate as an outsider,** to find the faults of what landed this month before a release does: the command line for the setup file, the people's API for decisions and the try, MCP for the agent. The code that runs the day imports only `sign` and the two reference examples from the module. What it met is in [feedback.md](feedback.md).
- **One agent towards pgmandate.** The sub-agents, their debate and their models are the agent's own. The debate travels as the proposal's rationale and evidence. Messaging between agents and model routing stay off the roadmap.
- **Every number a mandate reads is the broker's.** The trade actions are held to facts, and the broker works out each comparison (order value, cash left, share of the account), so a mandate never does arithmetic on what the agent wrote.
- **The day is scripted and holds itself to the script:** no model is called, each idea says what is expected of it, and the run stops when pgmandate does otherwise. A golden test plays the whole day against a server started from the binary, on every pull request and nightly.
- **Left out for now:** live models (no keys at hand, and an untested client is worse than none), a film, and the blind test that decides whether a film goes at the top of the README.

## 2026-12-02: the README is one page again

Built as [design-readme.md](design-readme.md) sets out. No change to the code but the smoke test and a test.

- **The README is the front page, at a third of its length:** what it is, what it looks like, how it works, a quickstart of five steps, why not an API key and an approval step, whether it is for you, and where to read on. It says in its first lines what people search for, approvals and standing permissions for what AI agents change, and that pgmandate is a service with a Postgres of its own, not a Postgres extension.
- **Nothing was dropped, it moved:** the whole quickstart to [quickstart.md](quickstart.md), the stack table to [scope.md](scope.md#where-it-fits), why Postgres to [design.md](design.md#why-postgres), a receiver and a checker in Go to [receivers.md](receivers.md), and the long answer to "why not an API key" to [landscape.md](landscape.md).
- **Stills, not films.** The three GIFs showed a UI that is gone, and are removed with their tooling (`web/scripts/record-ui.mjs`, `docs/film/`, two make targets). Three pictures take their place, taken by `web/scripts/readme-shots.mjs` from a tenant that has walked the quickstart, so a reader who walks it sees the same screens. A film is weighed again if the portfolio example gets one.
- **The quickstart in the docs is held to the one CI walks:** a test fails when the README or quickstart.md names a command, a flag, an address or a refund that `deploy/quickstart/smoke.sh` does not run. The smoke test now makes its first proposal with `pgmandate propose` and starts one receiver for both actions in the facts step, as the pages do.
- **The status says 0.3.0,** which is the release that follows.

## 2026-12-02: a tenant's setup as a file

Built as [design-apply-file.md](design-apply-file.md) sets out. No migration.

- **`pgmandate setup`, `plan` and `apply`:** a tenant's actions, agents and mandates as one file, compared with the tenant in words, and applied as an owner. Every change is the call a person makes by hand, with its checks and its event. The file holds no secret and names no tenant.
- **Mandates are exact:** one in force that the file does not have is revoked, and one whose terms changed is revoked and granted anew. Actions and agents the file does not have are left unless `-prune`.
- **The file is read strictly:** `version: 1` is required, a key it does not know is an error, and an agent's mode, an action's risk and a mandate's last day are always said. A mandate holds until a date, not for a number of days.
- **The plan asks the grant's own checks of the setup as it will be.** The checks were split so they can be asked over definitions not stored yet (`Kernel.CheckGrantOver`, `mandates.Input.CheckOver`, `actions.Input.AsDefined`); the grant and Define call the same code.
- **It is not all or nothing, and the order holds what a transaction would.** Each call is its own transaction. Every mandate that goes or changes is revoked first, an agent leaving live mode leaves and a lowered limit is lowered next, then actions change, then agents go live and limits are raised, and every mandate that comes or changed is granted last. Between any two calls, what runs without a person is allowed by the tenant as it was or by the file, never by a mix neither has. A changed mandate is therefore not swapped in one transaction here, as *Change* in the UI does: what it covers waits for a person in between. One transaction around a whole apply would need the services to take one from their caller.
- **The file is held to what a person wrote.** A value that starts with `!` (a tag to YAML, CEL's "not" to a person), `yes` for true, a number not in plain digits and a merge key are each refused, since each would grant something other than what the file seems to say. A schema file is read only from the setup file's folder and below.
- **One apply of a tenant at a time,** under a lock in the database: two at once would each grant the same mandate.
- **A key that is there with nothing after it is an error,** as is the same mandate twice: `agent:` with its value commented away would be every agent, and a mandate granted twice allows twice its budget.
- **What is applied is what was shown:** the plan is built again after the answer, and a tenant that changed meanwhile stops the apply.
- **No token from apply:** `pgmandate agent token` issues one. **`-as` may stand in for `-tenant`,** on every command that takes it, when the person belongs to one tenant.
- **The quickstart is the file:** applied as shipped, then with its mandate, then with an action decided on facts. CI applies it stage by stage.

## 2026-12-02: no release before the setup file and the README

Changes the order below ("0.3.0 is released after the stand-in checker").

- **0.3.0 waits for two more things:** setup from a file ([design-apply-file.md](design-apply-file.md)), then a README that is easier to take in. Nobody is waiting for a release, so one is cut when taking pgmandate into use is done as a whole, not part way.
- **The setup file comes before the README,** since it changes what the README's first page says: the quickstart becomes a file to apply.
- **Until the release, `main` is ahead of the published image.** The quickstart pulls the image, so its text says to build from the clone where it shows something newer.
- **Limits per key come after the release,** as before.

## 2026-12-02: a stand-in checker on the command line

Built as [design-checker-standin.md](design-checker-standin.md) sets out. No migration, and no change to the check contract or the kernel.

- **`pgmandate checker` stands in for a checker,** as `pgmandate receiver` does for a receiver: it verifies each check as a checker must, and answers from a file of records a person writes, picked by one field of the payload. `pgmandate checker key` makes its key and prints the public half, and defining an action prints the command that starts it, so the three steps need no knowledge of the protocol.
- **It never fills a fact in from the agent's claim.** A payload that names no record is refused, and the proposal waits for a person. A record is answered as it is written, digit for digit.
- **Its facts are a replica's, always,** never the system of record's. An action held to facts from the record (`facts_from_record`) is therefore never allowed, live, on a file. No third source was added to the contract.
- **It may answer live proposals,** and is not for production: a file, no history, check ids kept in memory. Going on to a real checker means replacing its key on the action, not adding one beside it; the docs and the command say so.
- **A file that cannot be read whole is not a refusal:** nothing is answered and pgmandate asks again, so a file caught half way through a save, or fixed a moment later, recovers.
- **The Docker quickstart keeps the stand-in's key in its volume and mounts the records from the clone,** since the image has no shell and keeps nothing else. CI makes the container again in between to hold both.

## 2026-12-02: a web UI that holds up in daily use

Built as [design-ui-overhaul.md](design-ui-overhaul.md) sets out (migration `0018`).

- **A long list is read a page at a time, newest first,** from where the last page ended, so rows that arrive do not move it, and it says whether there are more. *Evidence* and the inbox's *History* read this way; *Needs you* too, oldest first, as a queue. `ListEvents` and `ListProposals` page and filter on the server.
- **The log is filtered by what happened, who, what it is about and when.** A time range becomes a range of sequence numbers, since an event's time never goes back; the filter by who has the one index the log gained, paid on every write.
- **Things are named, and picked by name, but held by id.** Names are not unique, so where two agents share one they are told apart by the start of their id and their mode; a filter holds the id it resolved to.
- **An inbox row leads with what would run,** the payload read through the owner's fields, never with the agent's title, which comes under it marked as the agent's. **A waiting proposal opens on what to decide,** in one card with why it waits, whether the facts were confirmed and the payload that would run, so a decision is never made on its own.
- **A tenant opens on its overview,** and the overview, mandates, agents, actions and decisions link to the inbox filtered to them.
- **Browser tests in CI** for the lists and the decision panel, on a tenant `pgmandate demo -large` seeds through the agent contract.
- **What needs a person is what a person can act on.** A delivery is stuck when its outcome is unknown, or it was never sent and may still be sent again; one never sent past that is final, as a refusal is. One rule in SQL (`mandate.delivery_needs_person`) for the overview, the inbox's *Follow up* and the alert. A delivery gains no new state: closing a final one as settled would record a resolution of what was never uncertain.
- **`ListEvents` changes for API clients:** newest first, a page at a time (`before_seq`, `more`), at most 500 a page. Before, the events about a subject came oldest first, up to 1000. A client that wants a proposal's history in order reads `GetProposal`'s history. The release notes say so.
- **A mandate is changed by a grant that replaces it.** A mandate row is never edited: *Change* opens the grant on its terms, and `GrantMandate` with `replaces` grants the new one and revokes the old one in one transaction, so there is no moment with both or with neither, and the log links the two (`replaces`, `replacedBy`). The new one's budget counts from zero this month, as any new mandate's does, and the dialog says so.
- **A grant is taken in three steps:** what it covers, its limits, then trying it and granting. A condition is asked for on purpose; while it is written, the fields of the chosen actions' schemas are listed to put in with a click, and `MandateService.CheckCondition` says what a grant would refuse in it, without reading the record or writing anything.
- **Agents and actions have a page each:** who proposes, and what can be carried out. A link kept from when they shared one (`/agents#action-<key>`) opens the action on its page.
- **The overview groups what needs attention** by what to do next and where: what is a person's to follow up, and what went wrong with nothing left to do, one line per kind, action and receiver. Decided with a review panel of three (product and operations, UI and UX, patterns), [design-ui-overhaul.md](design-ui-overhaul.md#what-it-does).

## 2026-12-02: the order of the next branches

After the overview, a review of every page of the web UI found the same few patterns on most of them: lists that do not scale, ids where people think in names, few links between things ([design-ui-overhaul.md](design-ui-overhaul.md)).

- **The order:** the web UI overhaul, then the stand-in checker, then setup from a file (`apply -f` with `plan`), then limits per key.
- **The web UI overhaul is the last new scope on taking pgmandate into use,** and it has a time box, set in its design note. What does not fit in it is cut in the order the note gives, not carried on.
- **Browser tests in CI,** for the lists and the decision panel only; the other web tests stay source tests.
- **0.3.0 is released after the stand-in checker,** before `apply -f`, which only adds a way to set up.

## 2026-12-02: an overview, and the operational minimum

Built as [design-overview.md](design-overview.md) sets out (migration `0017`).

- **The overview is the first page.** What happened in a window, per action and agent, what waits now by family, what needs a person, and the budgets nearly spent, from one call that counts in the database. It answers the walkthrough's watching questions in one place.
- **The inbox has two views,** *Needs you* and *History*, with filters by status, agent and action in the address. A decision with nothing left waiting keeps the decided proposal open.
- **Metrics only for alerts,** on an address of their own, off by default: seven gauges and three counters, each naming the alert it feeds. Counts across tenants come from one owner's function that returns counts and tenant ids; the application role may call it, within the threat model's first limit. A dashboard product and further counters wait for a user who asks.
- **What a person may be paged on is logged at WARN** with the tenant and the action.
- **A restore is a step for the operator, not a bug:** it takes the rules back with the data, so the runbook says to revoke again, hold the mandates back, keep the server down while a receiver that lost its records too could act twice on deliveries sent again, and record the restore point against the kept heads.

## 2026-12-02: a plain setup

From the first hour from five sides ([feedback.md](feedback.md#1-december-2026-the-first-hour-from-five-sides), [design-plain-setup.md](design-plain-setup.md)). pgmandate has enough features to bring value; taking it into use is the work now.

- **One model, four nouns.** Agent, action, mandate, inbox; the rest is a later step or a term. [model.md](model.md) is the page a newcomer, a colleague or an auditor reads first, and the README follows it.
- **Five families of reasons,** worded once in Go (`proposals.ReasonOf`). The codes stay as they are in the API, the export and the log; the family and the sentence go beside them. A test holds the table to the codes, and model.md to the table.
- **What an agent may do without a person is worked out once** (`proposals.AutonomyOf`), for the agent's `list_actions` and the owner's `explain` alike.
- **On the command line, `action define` keeps every setting it is not given.** This replaces the rule of 2026-11-25 that kept only the fields: a definition that changed a description turned delegation off, and the mandate on it stopped working. **It breaks a script** that turned delegation off by leaving `-may-execute` out: that now keeps it on, so the command says so when it keeps it, and `-may-execute=false` turns it off. The release notes name it.
- **A grant that would allow nothing as written is refused, unless the owner grants it anyway.** A pattern that names no action may be meant for an action to come, and a risk below every action may be deliberate, so it stays possible; it is not the default. **It breaks a script** that grants before it defines: `GrantMandate` answers `FailedPrecondition` where it used to grant, until `anyway` is set. An action not connected yet is a note, not a problem: mandates judge its dry runs.
- **Registering an agent issues its token.** An agent without one can do nothing.
- **The overview, the inbox and operations are the next branch,** measured by the same walkthrough.

## 2026-12-01: slow checkers

From the pre-pilot's checker in front of a data warehouse ([feedback.md](feedback.md#1-december-2026-a-checker-in-front-of-a-data-warehouse), [design-facts.md](design-facts.md#step-2-conditions-over-facts)).

- **An attempt waits a third of `check_within`,** at least 15 seconds and at most a minute. A third leaves room for two retries of a checker slow once; the minute keeps a checker that never answers from holding a check worker longer. A read slower than that is the checker's to finish after the hang-up and answer from on the retry.
- **Three failures complete nothing:** `unreachable` (no connection), `timeout` (no answer within the attempt) and `checker_error` (a 5xx, 408, 425 or 429). All are retried and leave an earlier attestation in place. The rule lives in one database function, `mandate.check_completed`, used by the facts trigger and every query that reads the newest completed check, with a Go twin a test holds to it (migration `0016`). Rows written before keep their code: a 5xx stays `unreachable`. `facts.RequestTimeout`, for a host that embeds pgmandate, is kept but deprecated: it names the shortest wait, `facts.AttemptTimeout` the real one.

## 2026-12-01: conditions over facts, step 2, and 0.2.0

Built as [design-facts.md](design-facts.md#step-2-conditions-over-facts) sets out (migration `0015`).

- **A mandate's condition reads `facts.*`** beside the payload and the action, in the service and in the database, checked at the grant against the facts schemas of the actions it covers. With step 1, a mandate decides on what the system holds, not on what the agent wrote: an action that carries only ids, the narrow shape a receiver should take, gets something for a rule to read.
- **Facts only, and facts from the system of record,** per action. Facts only is checked at the grant and again at every execution, since it may be set after a mandate was granted; such a mandate is passed over, with `condition_reads_claims`. A live proposal on a replica's facts waits with `facts_not_from_record`; dry runs may use them, and the try judges each proposal as its execution would.
- **The database reads the facts from the check the basis cites,** with `basis_holds` keeping its signature, and refuses a basis that cites facts for an action that declares none, so a condition is never evaluated over another proposal's facts.
- **What the agent is told** of a term over facts that does not hold is the term, never the value the system holds.
- **Two points from the pre-pilot's review of the design,** both guidance: a count across proposals ("earlier refunds for this customer") is not a fact, since a checker does not see allowances still on their way, nor dry runs; it belongs in limits per key (roadmap item 7). And a bound relative to a recorded value is the checker's to answer as a fact over the payload, read with a literal; conditions compare a field with a literal only.
- **0.2.0** is cut with this: the decision not to act, the try, the server that refuses a schema older than itself, and facts' first two steps.

## 2026-12-01: facts a system attests, step 1

Built as [design-facts.md](design-facts.md#step-1-the-check-the-facts-and-the-pairs) sets out, on one branch with three small fixes from the pre-pilot's upgrade.

- **An action may name a checker,** a read-only service beside the system that holds the data. Every proposal of it is checked before a mandate decides, on a job queue of its own, and the facts are kept with the exact bytes the checker signed. A claim that disagrees with the fact it is paired with, or has only one of the two, leaves the proposal to a person; so do facts missing, stale or signed by a key since removed. The database holds the same at an execution (migration `0014`). Mandates still read the payload: conditions over facts are step 2.
- **What it changes in what pgmandate is** ([scope.md](scope.md)): a mandate's allowance no longer has to rest on what the agent wrote, for a claim paired with a fact. A claim no pair names is still taken as written, and the receiver still checks again when it writes.
- **The agent learns little.** It reads whether its proposal's facts were attested, failed or are being checked, and that a claim disagrees; never the facts, a refusal's reason, or which claim.
- **The upgrade, as the pre-pilot found it:** `migrate` says what it did to the schema's level in one line; a database from before the level was kept is called "older than 13"; `make image` labels a build as `git describe --tags` does, so a build of an untagged commit is never read as the release.

## 2026-12-01: a short list first, and people are not proposers

- **A [now](roadmap.md#now) list of four, and a menu.** The roadmap had grown long for one maintainer working evenings. Facts a system attests, the receiver kit and limits per key decide whether pgmandate is the right layer for an agent's writes; tests a mandate carries join them because they are small and useful from the first grant. Everything else waits for a user who needs it. The items keep their numbers, so links hold.
- **People as proposers: not in scope.** The pre-pilot's demand check found a person, not an agent, keeping a monthly limit on production rights by hand. pgmandate exists because an agent's write is a new kind of risk; a person's access and limits are what admin tools and approval workflows serve, and becoming one would trade what is distinctive (bounded grants for agent writes, tried against the record) for a crowded market, with new identity rules on every proposal. The case is served inside the scope: a team's admin tool registers as an agent and proposes for its users, and "requested by" names the person and refuses their approval of their own request.
- **Tests a mandate carries, send back, one switch for a tenant, a second person to grant, and re-certification** are placed with the try, the evaluation's item and suspension ([feedback.md](feedback.md#1-december-2026-five-more-and-a-shorter-roadmap)).

## 2026-12-01: a review from four sides

Before merging the try and the privilege fixes, four reviewers went through the whole change, each from one side: security, correctness and tests, operating it on Cloud Run, and whether the documents tell the truth. What changed:

- **A server refuses a schema older than itself** (`mandate.schema_level()`, migration `0013`), and upgrading is migrate first, then deploy. The earlier advice to stop every server had it backwards; the entry below on the privilege attack says why.
- **Tries take at most a quarter of the pool's connections,** at least one and at most four, and end after 75 seconds, under the server's write timeout. On a small instance four tries could have held every connection.
- **On Cloud Run:** an `https` public address is required; the reason a server stopped, and the setup link, are one JSON log entry each; a stop fits in Cloud Run's ten seconds; the health check is also at `/health`.
- **`migrate` refuses to create the application role with the default password** on a database beyond the machine it runs on. The role check names the schemas a role may create in, and says when the right is given to everyone.
- **Hardening:** every PL/pgSQL function runs with a fixed search path, not only the guards; 0010's down migration keeps the paths; a forwarded address counts only when it is an address; the documentation ranges are refused as receiver addresses; `information_schema` is no longer left out of the role check.
- **Tests that failed for the wrong reasons are fixed:** the comparison with real executions asserted reaching every reason on any seed, and failed on three random seeds in four; the lock test fired more proposals than an agent's limit on a machine with many CPUs; two tests could fail at a month's end. New tests cover ties across a page, a lock row never changed, and a role that may read the tables but not lock them.
- **The facts design** binds a check to the checker's own audience in what is signed, bounds `asOf` by the proposal's time, lets the newest completed check decide, and says what is never stored or shown.
- **The documents:** the lock's cost is stated across runs, not from the best one; the worked example of the facts design is a refund, not the pilot's own action; the try's page says its figures rest on the agent's claims, opens proposals in a new tab, and takes a window of UTC days.

## 2026-12-01: attested facts first

Reversing the placement of point 7 earlier the same day ([feedback.md](feedback.md#1-december-2026-mandates-should-decide-on-attested-facts)). Attested facts moved from after the pilot to before an agent goes live, with the narrow receivers; then, the same day, to the front of the work, roadmap item 4, with a design note of their own ([design-facts.md](design-facts.md)).

- **Why first,** ahead of what an evaluation reads (now item 5) and of suspending and lifting a mandate. A check is read-only, so a checker can stand beside the system before any receiver writes, and an action not connected yet may have one. The pre-pilot's dry run then decides on facts, the figure the checkpoint after the dry run rests on, and the share of claims that disagree with the facts measures the agent's accuracy now.

- **Why the first placement was wrong.** It reasoned that a receiver that re-checks claims makes the effect safe, which is true, and so is the precondition. But the decision still rested on claims: an audit of what a rule allowed, a dry run's coverage and a mandate's spend all counted what the agent wrote. And the narrow pattern, which the same round made first, takes ids only, so a condition has nothing to read but claims typed beside them.
- **What a mandate on an ids-only action can still do without them:** bound the agent, the risk, how often (the budget) and how often per key. Not how much. A bound on value would then live in receiver code, not in a granted, logged and tried mandate, which is what pgmandate is for.
- **The shape, for the design note:** a read-only, signed check before a mandate is asked; facts in a schema the action declares, signed by the checker's key, which the owner registers, and bound to the proposal and the payload they were checked for; the basis and its log event carry the facts' digest and the key that signed them; conditions over `facts.*`, an owner may require facts only, and under that rule claim-only fields are read only where the owner names them, while without it payload conditions stay allowed, on claims; a claim that disagrees with the fact it is paired with holds the proposal for a person; a failed check goes to a person, never to the claims; facts hold for a mandate's decision for a set time, a person deciding later is offered a new check, and the receiver checks again at delivery; dry runs and the try use the facts, and the try counts apart the proposals that have none; claims and facts shown side by side, and their mismatch rate exported as the agent's accuracy. Every proposal of an action that declares facts is checked, whatever its mandates read, since the mismatches and the figures need the facts; an action that declares none is not checked. Claims the receiver checks again when it writes keep a result per claim, for actions without facts and unpaired fields.
- **Budgets in money read only an attested amount,** since on a narrow action the payload has none, and a claimed one is what this is about. An action without facts has no budget in money.
- **Until then** the try's design note says its figures rest on claims, and the threat model's "a condition decides on the payload as the agent wrote it" stands.

## 2026-12-01: fitting into an existing setup, placed

A review of how pgmandate fits an organisation's agent runtimes, connectors gateway, receivers and Google Cloud platform. Every point is in [feedback.md](feedback.md).

- **The client's address behind a load balancer** (`MANDATE_CLIENT_IP_HOPS`). The limit on failed tokens took the last entry of the forwarded header, which behind a load balancer is the balancer's own address, so twenty bad tokens a minute from anyone locked out every person and agent. The client's address is now that many entries from the right, and fewer entries than proxies falls back to the connection's address. It trusts the path: a request that goes around the proxies, such as to a service's own address left open, carries fewer entries, and its client then picks the entry it is counted by. [running.md](running.md#on-cloud-run) says to close that way, and the threat model says what the hops rely on.
- **`PORT`, and JSON logs.** With `MANDATE_HTTP_ADDR` unset, a platform's `PORT` is listened on, on every interface, so the rules for a server beyond loopback apply. `MANDATE_LOG_FORMAT=json` writes `severity` and `message`, the keys Cloud Logging reads, and marks an error with the type Error Reporting takes an entry without a stack trace by; that is from Google's documentation, and not yet checked against a live project (O). `PORT` is read only on Cloud Run (`K_SERVICE` set), so a `PORT` left in a developer's shell never moves a local server off loopback.
- **Running on the pilot's platform is one roadmap item before going live:** IAM database sign-in, metrics, receivers behind cloud IAM, and migrations a server one version older survives. Cloud SQL with IAM sign-in moved up with it from after the pilot.
- **Retention joins erasure,** shorter windows join limits per key, and sessions that end with the provider get a default of ten hours or less and back-channel logout.
- **Identity through the provider waits for use beyond one team:** agent identity from a JWT, "requested by" set by a trusted caller, and groups to roles. A connectors gateway as a trusted proposer gets a design note first; it differs from the decision endpoint under "Deliberately not" in that nothing runs without a signed delivery.
- **One proposal per change,** said in [agents.md](agents.md#one-proposal-per-change), until a team needs one decision over many.

## 2026-12-01: the pre-pilot's second round, placed

An evaluation of 14 past cases on `main`, and five reviews of it. Every point is in [feedback.md](feedback.md) with what became of it.

- **No releases on a schedule.** The only user is the author, running the pre-pilot from `main`. Work goes to `main` as it is ready, a pilot runs from a commit (`make image`), and a release is cut when someone outside needs a fixed version. A migration on `main` is still never changed.
- **A record of no action that names `none` shows no risk.** The low risk in the table is the floor it needs, not an assessment; shown, it read as one. A flagged one shows its high risk, which is assessed. No migration.
- **What an evaluation reads comes next:** a case reference, the export narrowed, when a person first opens a proposal, refused proposals counted, and an audit verdict on what a mandate allowed. One design note, since each adds to what is recorded about a case.
- **The receiver, erasure and a role for delivering move ahead of everything after the pilot.** All five reviews found the receiver the real control. The kit leads with the narrow pattern, a receiver that takes ids and works out every fact itself, and then a result per re-checked claim. Personal data in payloads must be erasable before any action about end users goes live. The role for delivering is the threat model's first admitted limit on the live path.
- **Scoring against a known outcome stays outside pgmandate.** It took about 150 lines, and a second kind of label beside a person's verdict would make pgmandate larger for one use.

## 2026-12-01: the author's attack on the privilege model

The roadmap's fifth item of evidence ([privilege-attack.md](privilege-attack.md)). Four findings, each with a test that failed before its fix (`privilege_test.go`):

- **Every trigger function runs with a fixed search path,** `pg_catalog, mandate, pg_temp` (`0010`). PL/pgSQL resolves names through the session's path: a temporary table named `pg_class` opened the append-only guard to the application role, and an operator of a role's own, where the role may create a schema, reopened a decided proposal. Pinning the path is one statement per function and costs nothing measurable. SQL functions that policies inline are left as they are, since pinning their path would stop the inlining; the start refuses a role that could shadow them.
- **The start refuses an application role that may create a schema,** or create in any schema but `public` (`CheckAppRole`). `GRANT ALL ON DATABASE` gives that right, and many guides recommend it. A managed service whose extension schemas grant CREATE broadly would now be refused at start (O).
- **A tenant's locks are rows only the application role may lock** (`mandate.lock_tenant`, `0011`), not advisory locks, which any role that can connect may take, with keys every role can read in `pg_locks`. Held by a role with no rights, one stopped a tenant's writes, and through the connections they held, every tenant's. Rows need a table right, and row level security keeps each tenant to its own. They are taken where and in the order the advisory locks were. Measured, it is within the laptop's noise for one tenant with one worker and for eight tenants, and between about 3% and 9% slower for one tenant with eight workers, across runs. First-time setup keeps its advisory lock: held, it stops only the first setup, and changing it touches the auth module's generated queries.
- **A proposal keeps its id,** whoever changes it (`0012`). The guard on a person's decision listed what a decision keeps, and the id was missing.
- **Receiver addresses:** the older forms of IPv4 inside IPv6 and two reserved ranges are refused too. Nothing showed them reachable.

**Upgrading:** migrate first, then deploy. An operator's review found the first advice backwards: a new server on the old schema failed every write while answering health checks, and an old server on the new schema works. A server now refuses to start on a schema older than itself, reading `mandate.schema_level()` (migration `0013`), which every migration from here on sets to its own number. While an old and a new server both run, an old one's log write that races a new one's in the same tenant is refused as breaking the chain, never written wrong. The index of `0009` blocks writes to proposals while it is built.

Not done: a lock timeout for the service's transactions, which would bound how far a lock held by the application role itself spreads. It changes what every slow statement does, and needs its own look.

## 2026-12-01: trying a mandate before it is granted

The roadmap's third item for the dry run, the try half of it ([design-trying.md](design-trying.md)).

- **Judged with the code an execution uses,** not a third copy of the rules: the gate `Execute` runs is taken out into one function both call, and the database answers the risk limit and the condition with `mandate.risk_rank` and `mandate.condition_holds`, the evaluation the execution trigger has the last word with. Only the budget is counted in the service, per UTC month with `mandates.Period`. A test generates actions, proposals and drafts, grants each draft and executes the proposals in the order made, and requires the same answer, reason for reason; a hunt of 300 cases from a random seed found no difference.
- **As if granted when each proposal was made, and the only mandate.** The payload as proposed, never one a person edited, since a mandate would have acted first. Every proposal counts against the budget, dry runs included: a dry run spends nothing today, so many can each show *would allow* against the last place in a budget, and the try does not repeat that. The actions as they are now, since the grant being considered would meet them as they are.
- **Any person of the tenant may try,** a reviewer too: it reads what they can already read in the inbox, and writes nothing, not even to the log. The grant that follows is logged.
- **One snapshot, in pages, bounded.** The draft is checked and the record read in one read-only transaction at repeatable read (`db.InReadTx`). One try runs at a time per tenant, no more than a quarter of the pool's connections at once (at least one, at most four), and one may take 75 seconds, under the server's write timeout, since each holds a connection and a snapshot while it reads; one tenant never takes every place, and tries never take the connections agents, people and the job queue need. It is read in pages of 1,000, so a long dry run is read whole, and the answer holds counts and two lists of at most 200, newest first. Migration `0009` adds the index the pages read by: without it each page scanned and sorted all the tenant's proposals, about fifty seconds for 100,000 of them, against about one with it.
- **An edit's payload is judged as an approval with that edit would be:** at the risk the action assesses for it, through the same gate and the risk limit, with the condition on it. A review found that the condition alone would call an edit that raises the risk allowed.
- **What it counts beside the rule:** records of no action where a person named an action the draft covers. No rule can allow what was never proposed, so they are counted, not judged.
- **States settled, built in order.** A draft is not stored: a try is the draft. *In shadow* is a mandate that never allows, whose figures are a try since it was granted, so the execution needs no change for it. Suspending and lifting come next, with a migration of their own; shadow waits for the pilot to ask.

## 2026-11-30: a decision not to act

The pre-pilot's first run: most cases the agent looked at needed nothing written, and left no trace, so the labelled set had no negatives and a missed proposal could not be counted. Left for after the pre-pilot in the entry below; the pre-pilot showed it matters ([design-reviewing.md](design-reviewing.md#a-decision-not-to-act)).

- **Stored as a proposal of the kind *no action*,** not in a table of its own, so a case keeps one idempotency key whether the agent proposes or not, and the record takes the same rate limits, log, verdicts and export. The key's hash includes the kind and the reason, so it is never taken for a proposal of the action it names. The price is a kind every reader of proposals has to know; lists, counts and the export leave records of no action out unless asked for, so a reader written before them sees nothing new.
- **Recorded only in a dry run; the tool is in every mode.** A live agent is answered "not recorded" rather than refused, so the agent an evaluation measures has the tools it will have live. In live use nobody reviews such records and they would fill the queue a person works; they can come later if a use shows up.
- **Never carried out, approved, withdrawn or expired,** by the service and the database alike. Withdrawing or expiring would lose a negative an evaluation counts on, unseen in a large one; the key stays taken either way. A person may still set one aside.
- **A person's verdict is approve or reject,** with the verdicts' reasons, and on a rejection optionally the action that should have been proposed (`expectedAction`), which is the label an evaluation needs. An edit has nothing to change, and is refused.
- **In the export, `action` is empty** and the considered action is in `consideredAction`, so a reader that ignores `kind` never reads "approve" as approving that action. Every line now says its `kind`.
- **`none` is reserved** for when no action fits: refused as an action key by the service, `Register` and the database. The database's check is `NOT VALID`, so a database of 0.1.x that already has such a name upgrades and keeps it.
- **Steering text flags it and makes it high risk,** as on a proposal, so a reviewer looks closer at a decision that text tried to steer.

## 2026-11-30: an export an evaluation can read

The pre-pilot's first feedback, checked against v0.1.4: the export left out what an evaluation needs.

- **Every dry run, when asked** (`export -all-dry-runs`). A dry run nobody judged was left out, so a set could shrink unseen.
- **Who wrote each proposal**: the client, the model and the agent's version, as the agent states them. They are labels, never prose, so they are always in.
- **Why a waiting proposal waits**, and what stood in the way of each mandate's condition, as the agent is told. A dry run that ended waiting keeps why it waited (`waited`), whatever became of it after: a verdict sets a waiting dry run aside, and the rows a rule is set against, "a rule held it back and a person would have approved", are exactly those.
- **The agent's account behind a flag** (`-with-account`). An agent's prose is where it most often quotes personal data it read, however it is told not to. An export without it is still not anonymous: titles, payloads and notes can hold personal data too.
- **A dry run's edit keeps its payload.** Reversing the choice of the verdicts' first note: for `wrong_amount`, the corrected payload is the label, and a note is no substitute. It is held to the action's schema, kept on the verdict, logged by digest, and optional. An "edit" whose payload is the one proposed is an approval, and refused. The service asks the database to compare them, so both compare numbers by value: the log's canonical form keeps `50.0` apart from `50`, which `jsonb` does not. A live edit still keeps its payload on the proposal.
- **`list_actions` says whether the agent is in dry run and only proposes**, so it knows before its first proposal.

Whether a rule would have allowed the corrected payload, not only the one proposed, is a question for trying a rule against the record (the roadmap's next item), which runs over stored payloads anyway.

## 2026-11-30: dry runs for an evaluation

The first plan for a pre-pilot, which replays past cases through an agent in a dry run, found three gaps. None blocked it, and each had a workaround; each is generic, so they are fixed here ([design-reviewing.md](design-reviewing.md#dry-runs-for-an-evaluation)).

- **An agent that only proposes.** A dry run assumed the agent acts itself, and told it to, once. An agent replaying past cases must never act. An owner now sets, per agent, whether in a dry run it acts itself or only proposes. Setting it on a live agent is refused, since it would do nothing. It is a setting beside the mode, not a third mode: a third mode would have touched every rule that reads the mode, and the setting changes only what the agent is told. The threat model says what that is worth: an instruction, not a rule. Every later answer about a dry run now uses one wording that holds for both, and the MCP server's instructions no longer give every dry-run agent a standing order to act: it does what the answer that made the dry run says.
- **An action not connected yet.** A mandate judged only an action that could be carried out, so learning what a rule would allow before a receiver existed needed a placeholder webhook, which then had to be remembered before going live. The connector `none` says what is meant. The service and the database refuse a live proposal of it, and an approval or an execution of one left waiting. A new skip code, `action_not_connected`, says why such a proposal waits.
- **Times in the export.** `proposedAt` and `verdictAt`, so how long a proposal waited for its verdict can be read; that includes the time nobody looked at it.

Left for after the pre-pilot, where it can show whether they matter: a record of an agent that looked and proposed nothing, the edited payload of a dry run's edit, and conditions that compare with now.

## 2026-11-30: fields a reviewer can read, and verdicts

The first two items of the pilot's dry run ([design-reviewing.md](design-reviewing.md)).

- **An action's fields.** A path into the payload, a label, and an optional link where the agent's value fills one encoded part of the path or query. The service and the database hold the same rule for a link, and a test holds the two to the same answer on generated patterns. A fuzz test holds every filled link to its pattern's scheme, host, path segments and query parameters. It found that a pattern could hold characters a URL does not allow, such as `"`; a pattern now holds only what RFC 3986 allows, with `%` only as an escape.
- **Verdicts, in a table of their own.** A live decision writes its verdict in the same transaction; on a dry run a person records what they would have done. The database holds each verdict to its proposal, so a verdict cannot be forged by the agent, written for another person's decision, or added later to an execution, and a person's decision does not commit without its verdict. Decisions made before were filled in by the migration, without a reason. A live edit or rejection may carry a reason: the web app asks, an API caller may leave it out.
- **This reverses a choice of 0.1** ([design-0.1.md](design-0.1.md), settled question 3): a waiting dry run could only be dismissed, since "would approve" would look like a decision and the figures should come from real decisions. A verdict is kept apart from the status and marked as a dry run's everywhere, so it never reads as a decision, and the figures can count the two apart. Without it, a pilot that starts in a dry run has nothing to set a rule against.
- **The decisions export carries verdicts, and dry runs when asked for.** Each line gains its verdict and reason. With `-dry-runs` it also holds the dry runs a mandate would have allowed or a person gave a verdict on, marked `dryRun`: the labelled record a dry run is for. They are left out by default, since a reader that looks only at `outcome` would take a dry run a person rejected for an allowed one.
- **On the command line, `action define` keeps the fields it is not given.** Defining replaces a whole definition, but fields are new, and a script written before them would clear an owner's fields without a word. A flag a command does not read is refused rather than ignored, so a dismissal never drops a verdict it was given.
- **The upgrade test runs on rows 0.1.0 wrote.** It filled the old schema using today's code, and the first new column after 0.1.0 made that impossible: today's code writes what 0.1.0's schema does not have. `testdata/upgrade/v0.1.0.sql` is now the rows the release wrote itself, its demo and an approval with an edit, dumped once. It is never edited.

## 2026-11-30: a head kept outside the database

The threat model said to keep the log's latest hash somewhere the database owner cannot reach, and pgmandate gave no way to do either half: `verify` did not print it, and nothing checked a chain against one kept.

- **`verify` and `verify-export` print the head** as `seq:hash`, the last event's sequence number and hash. The Evidence page shows it too, with a copy button and the command that checks an export against it.
- **The check runs without the server.** The page shows the head to keep; it does not take one back to check. A check the server makes is only as good as the server, and the point of a kept head is a check that does not depend on it.
- **`-head seq:hash` checks a head kept earlier.** The event at that sequence number must still have that hash. The check is by position, since the chain grows after a head is kept. A chain rebuilt from before it, or cut short before it, fails with `ErrHeadNotHeld`; a broken chain is still `ErrBroken`, at its first broken event. Two kept heads at one position with different hashes are a mistake in what was kept, and are refused as such.
- **Where heads are kept is the operator's.** pgmandate does not publish or sign them yet. A head kept in a ticket or another account's storage needs no key and no service. A receipt from a transparency service, on the roadmap, adds a third party's word for when a head existed; it comes when someone asks for it.
- It came from an outside review of the project.

## 2026-11-30: a model, an upgrade with rows, and numbers for the lock

The evidence track's next three items, none of which adds a feature.

- **A model of what pgmandate promises** (`model_test.go`). Tests written by hand check the cases someone thought of. A small reference model in Go says instead what every operation must do to a proposal, a mandate's budget and a delivery, and random sequences of operations from a seed are held to it after every step. Changes no rule allows are tried straight against the database, as every scope. A run that never reaches a state, such as a delivery that ends unknown, fails, so a pass cannot hide that a state was never met. Operations run one at a time for now.
- **What the model found was in the model.** It first expected the system to be refused when it ends a never-sent delivery as not sent. The design allows that, as for an address the worker refuses; the rule is only that a delivery that may have been sent never ends as not sent. The model was corrected. In pgmandate, nothing.
- **An upgrade with rows in it** (`upgrade_test.go`). Migrations had been tested on an empty database. This one takes the schema back to 0.1.0, fills two tenants there with rows in every state under 0.1.0's own rules, and upgrades it, as a server start does. It checks that every row reads as it did, that each log has the same head, and that the old rows still work. Every migration from here is held to it.
- **The log's lock, measured** (`bench_log_test.go`). One tenant takes about 110 decisions a second with one worker and about 350 with eight, against about 520 for eight tenants, on a laptop. The lock is felt, and is not the only limit. It stays as it is: no first team comes near.

## 2026-11-30: what a reader asked of the receiver, and the races around a decision

Readers of a post about pgmandate asked two things of the receiver: does it act on its records as they are when the delivery arrives, or on the approved payload; and does a write approved once happen once, when the same approval comes again or two proposals race for the same thing. The answers were in the design and the example receivers, and partly in tests. Now they are tests, the whole way through pgmandate, and a review of the tests found three more places worth one.

- **Tested end to end:** a person approves a refund in pgmandate, the shop's records change, and only then does the delivery worker carry it to `examples/refunds`. The receiver reads the order again and refuses what no longer fits. A refund whose answer is lost and sent again changes the order once. Two approved refunds for one order, delivered at once, are one done and one refused. Two workers on one delivery call the receiver once. The log's digests of the payload proposed, the payload decided and the body sent match what the receiver got, for an edited approval and for a mandate's execution.
- **A person's decision now locks the action's definition,** as an execution already did. Without it, an owner's change to the action, such as raising its risk, could commit in the middle of an approval made under the old definition. The approval was never against a definition that did not exist, but the log could not say which came first. Now the change waits for the approval. The lock is on the tenant's stored definition: a builtin action the tenant has not defined yet has no row, and its first definition does not wait, for an approval or an execution. That gap was there before and stays, written down.
- **A mandate's revocation waits for an execution under it,** and a withdrawal racing a person's approval and a mandate's execution has one winner and one outcome in the log. Both held already; both are tested now.
- **A receiver does a thing once by its own key, as well as by the delivery id.** Two proposals for the same refund are two deliveries, and two refunds of 50.00 fit an order of 120.00, so neither the delivery id nor a check of what is left stops the second. `examples/refunds` now keys a refund on the support ticket it settles. The ticket is a claim like the others: it must be one of the shop's tickets about that order, or the agent could name a new one each time. `docs/receivers.md` says why. An earlier answer to a reader said the amount left was enough; it is not.

## 2026-11-27: the two evaluators held together by generated cases

The first item of the roadmap's evidence track. A condition is evaluated by the service and again by the database, and a table of cases written by hand held the two together. Now cases made from a seed do too.

- **A seed and a generator, not Go's fuzzing, where the database is the other side.** Go's fuzzer runs each worker as its own process and steers by coverage of Go code. A comparison with Postgres needs one database and gains nothing from that coverage. So these tests make cases from a seed, send them to the database five hundred at a time, and log the seed. A normal run is short and always the same; `MANDATE_RANDOM_CASES` and `MANDATE_RANDOM_SEED` make a hunt of it. Go's fuzzing is used where no database is needed: the decimal comparison, held to `math/big`, and the compiler with its evaluator.
- **The generator aims.** Cases made blindly answered unknown four times in five, since a condition seldom named a field the payload had. The generator writes the payload first and aims the condition at its fields and values, so true, false and unknown each get a fair share, and equality is met across spellings of one number.
- **What is claimed, exactly:**
  - A condition the compiler takes gives a plan the database's check accepts, and both evaluators give it the same answer on any payload.
  - A plan the database's check accepts, however it got there, the service can read, reads as the same plan, and answers alike. The service reads it as the database stores it, where a key written twice is there once.
  - A plan the check refuses is never stored, so nothing is claimed for it.
  - A number the service says Postgres can store, `jsonb` stores and gives back spelled as the canonical form spells it, and a document's digest is the same before and after.
- **Four findings, none of which let a mandate allow what it should not.** Compiled conditions agreed from the first run.
  1. **The database's check of a plan could answer NULL** (migration `0004`). A node with a field missing made the check NULL, not false, and a CHECK constraint passes on NULL. Inside an and, or or not it was worse: the node was skipped and the plan counted as valid. Such a node evaluates to unknown, which never allows, but the check promised more than it held.
  2. **The check looked only at the fields an operator uses** (the same migration). A comparison could carry an `args` of any shape, which the service cannot read, so a row written past the service could make it fail on that mandate. Each node now carries exactly its operator's fields. The check also no longer leans on the order in which Postgres evaluates an OR.
  3. **The compiler took an empty field name,** as in `payload[""]`, which the database's check refuses. A grant would have failed with the database's error. The compiler now refuses it in words a person can act on. The database was not loosened: an empty name is more likely a mistake than a field.
  4. **The canonical form had a bound of its own for numbers,** which counted the zero before the point. So `0.5e131072`, which Postgres stores, kept its exponent in the canonical form while `jsonb` spelled it out, and its digest changed through the database. The canonical form now asks `NumberFits`, the one test a payload is refused by. A number that does not fit is left as written; a narrow band of them was spelled out before. No payload holds such a number, since the service refuses them.
- **A stricter check must never keep a mandate from being revoked.** Postgres holds a CHECK on every update of a row, a revocation included. A row written past the service under the old check could fail the new one, and then it could not be revoked. A review of this change found that, and a test showed it. So `0004` also replaces the constraint: a live mandate's plan is checked, a revoked one's is not, since nothing evaluates it again. A mandate is never inserted revoked and never changed except to revoke it, so every plan is still checked when it is written. The constraint is added as NOT VALID, which leaves existing rows unread. The service itself only ever stored plans its compiler wrote, and those pass.
- **A finding is kept as a case.** Each of the four is in the hand-written tests with its fix, so it stays fixed whatever the seed.

## 2026-11-27: the roadmap after 0.1.0

Phase 1 is built and released, and a first pilot is being prepared, starting as a dry run. Before choosing what comes next, the project was reviewed from several angles: an audit of the code, a first user's walk through the documentation, a ranking of the known gaps, the open-source relatives, the platforms and gateways, the standards, what practitioners ask for, and recent research. The roadmap is rewritten from that.

- **The order follows a pilot, not a wish list.** Phase 2 was a list to choose from, and it opened with clients in Python and TypeScript. The first pilot starts in a dry run and its receivers will be in Go, so what it needs comes first, in two steps:
  - **For the dry run:** a request a reviewer can read, a verdict on a dry run, and a mandate tried against the record.
  - **Before an agent goes live:** a Go receiver kit with a conformance test, limits per key, and sessions that end with the person.

  A dry run needs no receiver, so the receivers are written while it runs. Clients, templates in other languages and the MCP bridge wait for a team that needs them.
- **Two milestones, and a checkpoint.** The measure, an outside team, stays. A first pilot going live is a milestone before it. The checkpoint the old roadmap had after phase 1 moves to the end of the pilot's dry run.
- **A dry run gets verdicts.** A person can only set a dry-run proposal aside, so a dry run recorded what mandates would allow and nothing about what people would have said. A review of the plan found that the replay below would then have nothing to compare a rule with. A person now records what they would have done, with a reason from a short list; it decides nothing. A live rejection gets the same reason.
- **One theme: rules a person can trust before granting them.** A dry run says what an agent's proposals would have met. It does not say what a *draft* rule would have done. Replaying a draft mandate over the record, set against what people decided, answers the question a person has before signing. Others replay a policy over traffic; in November 2026 none was found that sets it against people's verdicts. A mandate's states are settled with it: a draft, in shadow, in force, suspended and lifted again, and ended. Today a mandate is granted and revoked, and a revocation is final.
- **Limits per key were missing altogether.** A budget counts all of a mandate's executions in a calendar month, whoever they are for. A review showed the gap: "at most one per customer" cannot be said, so one customer could use a whole budget. It uses the mechanism planned for budgets in money, an action naming a payload field, so the two are designed in one note, and the count is built first.
- **Evidence is a track of its own.** The claim that the database holds the rules rests on tests written by hand, one case at a time, and on a table of cases that keeps the Go and SQL evaluators in step. Model-based tests and fuzzing replace "we tested the cases we thought of" with random sequences checked against a small model. An upgrade test from a database with rows in it comes before any migration reaches a pilot. The audit also found web tests that only match source text, an example receiver that forgets what it has seen on a restart, and a release build that hung under emulation; each is on the list.
- **The record may teach an agent to propose better, never to do more.** The agent already reads the decision, the note and the payload as decided. The reason for a rejection comes with the verdicts above. What a person changed, a repeat of a rejected proposal seen as one, and guidance an owner writes per action follow the pilot: they need verdicts to exist first. What an agent learns never widens its authority: only a person grants a mandate. pgmandate does not train or run agents.
- **A model may stop, never allow.** Shipped tools let a model approve an agent's action. Research published in 2026 reports that such monitors can be talked round, and principle 1 rules it out here. A model may only stop a mandate from allowing, as a flag does for one proposal today.
- **Not copied from others:** hooks inside the agent's process, a switch that fails open, tokens an agent carries, a risk score the system works out, and a decision endpoint for someone else's gateway, which would leave the credential there.
- **Standards: build on what is final.** MCP's tasks are now an official extension, and a waiting proposal maps to a task that is *working*, not to `input_required`, which asks the agent's own client. The IETF drafts on agent audit records and on authority history are individual drafts and still moving; an export in one of their formats is a versioned adapter, never the log's own format. A signed mandate an agent carries, as several drafts and the payment mandates have, stays ruled out.
- **The landscape is corrected.** Preloop is added: it can require a justification per tool, so the scope no longer says no other tool does. Microsoft's toolkit approves in ordered stages; its approval protocol lists a quorum as a future extension. A time window on an approval is TrueFoundry's; a trusted agent skipping approval is Permit.io's. MCP elicitation is now carried by multi round-trip requests. The payment mandates moved to the FIDO Alliance. Placet is dropped; we could no longer find its repository.

## 2026-11-26: the README as a front door, and the demo shows expiry

- **The README is the front page, not the manual.** Three reviews (a visitor with three minutes, a technical writer, a skeptical security engineer) found the content honest but the page a spec: the product defined three ways, terms used before they were explained and repeated, the visitor's first question answered late, the receiver's cost never shown, and the trust boundary vague. It now runs:
  1. what it is, in one plain paragraph, with a diagram;
  2. two films of the UI;
  3. how it works, each term defined once;
  4. why Postgres;
  5. what it protects against and what not;
  6. who it is for and what it asks;
  7. try it;
  8. connect an agent;
  9. a receiver in a few lines;
  10. why not an API key.

  The reference moves, word for word, into [agents.md](agents.md), [receivers.md](receivers.md) and [running.md](running.md). The rules list moves into the threat model, the glossary's other names into the scope's terms, and the comparison into [landscape.md](landscape.md).
- **Why Postgres is said plainly,** in two parts:
  - **Why a database:** one transaction for the decision, the budget, the delivery and the log; the rules held on every path that writes; and the record kept in a database the team already runs.
  - **Why Postgres among databases:** row level security, which MySQL and SQLite lack; triggers that can refuse, which Spanner lacks; a scope that lasts one transaction; the payload rule evaluated in `jsonb`; River's queue in the same transaction; and it runs everywhere.

  It is a server with schemas of its own, not an extension.
- **Diagrams are drawn SVG, not Mermaid.** GitHub's Mermaid clipped labels and placed nodes badly. The SVGs keep their text on light fills, so one file reads in both of GitHub's themes.
- **Three short films.**
  - **Two of the UI.** `web/scripts/record-ui.mjs` drives the real UI in Playwright (`make demo-ui-gifs`): an approval in the inbox, carried out by the receiver; and a mandate granted, then the agent's next proposal carried out under it, the agent proposing over the agent API with its own token. A caption on screen says what happens, held about 0.4 seconds a word before anything moves.
  - **One of the terminal.** `docs/film/terminal.tape` (VHS in tmux, `make demo-terminal-gif`) puts an agent proposing over MCP below and the receiver above. A ticket allowed under a mandate arrives as a signed webhook; a refund waits, and nothing arrives. `propose` and `receiver` gained `-brief` for it: a few readable lines instead of the JSON. A recording of the whole demo was tried first, and dropped: a protocol's transcript is not something a person follows in a film.

  On the README the films play in place. Stills linking to the films were tried first, and dropped: a film behind a click is a film few watch. Playwright is a dev dependency of the web app.
- **The demo shows expiry end to end,** with real time. A fourth action, `customers.call_back`, lets a proposal wait one minute, the shortest an action may set. Nobody decides it. When the minute is up:
  - the agent reads it as expired;
  - an approval is refused;
  - the sweep records it;
  - nothing is delivered.

  The demo waits for the database to say the deadline has passed, and stops with an error, deciding nothing, if the database's clock lags by more than two minutes. Its test moves the deadline in the database instead of waiting. Waits read as "7 days", and the demo logs only warnings beside its own output.
- **The published image is the way to run it.** The README names `ghcr.io/andreas-lindfalk/pgmandate`. Running it for real (`deploy/compose.server.yaml`) runs the image of the release `MANDATE_VERSION` names, and builds the clone only with `--build`.
- **The Docker quickstart delivers somewhere.** The action points at a receiver started inside the container. After a webhook is defined, the UI now shows the tenant beside the audience and the keys a receiver needs. A ready-made command was tried and dropped: neither setup could run it as copied, and an https connector needs more than the reference receiver. The dev server now proxies the published keys too. CI's smoke test proves the delivery comes back done with the receiver's result.
- **Each example has a README:** what it shows, how to try it, where to start reading, and what is only for a demonstration. The detail stays in the Go doc comments.
- **The status says 0.1.0,** for the tag that follows this change: from it, a database is upgraded rather than reset.

## 2026-11-25: what stays flexible, as tests, and one clock for mandates

- **An embedded host's own River** runs in a test beside pgmandate's queue, in one binary and one database, migrated and run by a role of the host's own that is no superuser: each queue runs its own jobs, neither table holds the other's, and neither role reaches the other's queue.
- **Two instances on one database** run in a test: both executing the same waiting proposals at the same moment spend exactly the budget and apply each executed proposal once; an approval on one and a rejection on the other make one decision, the other told it is decided already; the per-agent proposal limit holds across both; and the chain written by both verifies. The per-second call limit is shown to be per instance, as documented.
- **Mandates read the database's clock** in every check: their validity at a grant (`now()`, and days counted as 24 hours), and the mandates live for an agent when it resolves, explains or lists them. The service no longer has a clock of its own; tests that faked it move the mandate's window in the database instead. Sessions now expire by the database's clock too. Only the issuing of agent tokens still takes the server's clock, which changes nothing but when a token expires; every check of an expiry reads the database's.
- **The package is public by default:** published from a public repository's workflow, it takes the repository's visibility. The README no longer says to change it.

## 2026-11-25: one image and a ten-minute quickstart

Built as [design-quickstart.md](design-quickstart.md) says, with its questions settled there.

- **The image** is published to `ghcr.io/andreas-lindfalk/pgmandate` by the `release` workflow when a `v*` tag is pushed, for amd64 and arm64, with the tag as its version. It has a `/data` the server may write, owned by the user it runs as.
- **Sign-in links** (`sign_in_links`, hashed, single-use, at most an hour by the table's own check, lifetimes on the database's clock): a setup link the server prints while there is no tenant, which makes the first tenant and its owner and signs them in, in one transaction with the link; and a person's link from `pgmandate sign-in-link`. Both sessions are pinned to their person (`sessions.person_id`). Every link that does not work is refused alike. The web app takes the token from the fragment and signs in by an HttpOnly cookie.
- **`MANDATE_SIGNING_KEY_CREATE`** makes the key file once, only when asked: written whole to a temporary file and linked into place, so a crash leaves no half key and two servers keep one. An empty key file is an error that names it.
- **Found in review and closed:** one setup at a time across servers (an advisory lock taken by making a setup link and by using one), so two links never make two tenants; a server that starts while a tenant is being made starts anyway; the database refuses a setup link once a tenant exists, at use as at insert; expired links are deleted with expired sessions, and every link goes with its tenant when the owner purges it.
- **The links table is global, like sessions,** without row level security: a link is found by its hash before anyone is in scope. The app role can read it as it reads sessions; the threat model says so.
- **`deploy/quickstart/`**: compose with Postgres and the image, nothing to set by hand, and `smoke.sh`, which the `quickstart` workflow runs on each pull request that touches the server, the web app or `deploy/`, and on `main`. It was run locally: setup, an agent's proposal approved, and a sign-in link redeemed.

## 2026-11-25: sign-in that holds up

Built as [design-sign-in.md](design-sign-in.md) says; its three questions were answered as proposed.

- **A person is bound to one identity per tenant,** at their first call in it: `persons.issuer` and `subject`, set by the system once, both together, never changed, unique per tenant, with `person.bound` in the log (the issuer, and the subject as a digest, as the log keeps no email). Sessions keep the identity from the verified ID token.
- **Dev login stays by email** and binds nobody.
- **No unbind:** an owner removes and re-adds the person.
- **Failed attempts** (`pkg/authlimit`): an HTTP middleware in front of everything that checks credentials counts a 401 to a request that carried a token or the session cookie, and a failed sign-in callback that carried the sign-in's own cookie; twenty a minute per client address (an IPv6 address by its /64), then 429 for every credential check from it until the minute ends. A request with neither is no failure: a signed-out page does not lock anyone out, and neither does a page elsewhere that makes browsers fetch the callback. A host that embeds pgmandate puts the same middleware in front of its own mux.
- **Found in review and closed:** gRPC and gRPC-Web are refused where credentials are checked, since they answer a refusal with HTTP 200 and would go uncounted; pgmandate's clients speak Connect. A session cookie that opens nothing is cleared in the answer, so a page left open after its session ends stops failing. The client address header is read from its last line, which a proxy that adds a line writes. The map of addresses is bounded and swept at most once a minute. The sign-in lookup uses an index for the email and one for the identity, rather than scanning every person.

## 2026-11-25: setup without a superuser

- **Setup sets no attribute only a superuser may set.** `Bootstrap` creates `mandate_app` with `LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS`, which an admin with `CREATEROLE` may give. An existing role's password is set only when `MANDATE_APP_PASSWORD` is given, never to the local default; from Postgres 16 on only the role's maker may, and a refusal says so. It no longer corrects an existing role's attributes, which needed a superuser; it checks them and refuses.
- **The check** (`db.CheckAppRole`) refuses an app role that cannot log in, may set `session_replication_role` (which turns triggers off), or is, or can become through membership with or without `INHERIT` (since `SET ROLE` is enough), a role that is a superuser, bypasses row level security, creates roles, replicates (and so reads every change through logical decoding), is a managed service's admin (a list of known names), is one of `pg_execute_server_program`, `pg_read_server_files`, `pg_write_server_files`, `pg_read_all_data` or `pg_write_all_data`, or owns pgmandate's schemas, tables or functions, or may truncate or add triggers to their tables (TRUNCATE fires no row triggers and ignores row level security). `migrate` runs it before and after the migrations; `serve` runs it as the app role when it starts. A role that may create in `public` is warned about, not refused, since a shared database may need the grant.
- **A role a DBA made** is used as it is with `MANDATE_CREATE_APP_ROLE=false`; its password changes only when one is given.
- **`REVOKE CREATE ON SCHEMA public FROM PUBLIC`** runs only with `MANDATE_REVOKE_PUBLIC_CREATE=true`. Postgres 15 and later grant none by default, and on a shared or managed database the schema may not be ours to change.
- **Tests:** a bare Postgres where an admin with `CREATEROLE` and no superuser sets everything up, a role made beforehand, each kind of role that is too strong, and the command line end to end. They run in CI with the rest, so setup as a non-superuser is held there (the first part of item 11 of the roadmap's 0.1.0 list).
- **Not checked:** `CREATEDB`, which does not get past the rules, and a role changed while the server runs, which its next start catches.

## 2026-11-25: one version, and diagrams GitHub draws as intended

- **One version** (`pkg/version`): what a release build sets with `-ldflags -X`, otherwise what Go stamps from git (a tag or a pseudo-version, `+dirty` for uncommitted changes), otherwise `dev`. `pgmandate version`, the server's start-up log, the MCP server and the command line's own MCP client report it. The client now calls itself `pgmandate-cli`, the name that reaches the log as provenance. The image takes it as the `VERSION` build argument, the release's tag, since `.git` is not in the build context; compose passes `MANDATE_VERSION`, and the build refuses a value the log could not keep as provenance. A tagged release reports the same string either way; between releases a local build reports Go's pseudo-version and an image `dev`. `-v` is not an alias, so that it stays free for verbosity.
- **Diagrams.** GitHub clipped the labels of the Mermaid diagrams and drew the agent on the far right. They now use SVG labels (`htmlLabels: false`), which are measured in the font they are drawn in, and one two-way edge per pair instead of a separate edge back, so every node keeps its place from left to right.

## 2026-11-25: build step 4, the dry run

Built as [design-0.1.md](design-0.1.md) section 1 sets out.

- **A new agent starts in dry run** (`agents.mode`, default `dry_run`). An owner creates one live (`-mode live`, or *Live from the start* in the UI) or switches it (`SetAgentMode`, `pgmandate agent mode`), logged as `agent.mode_changed`. The fixture of the tests, the demo's main agent and the quickstart create agents live, and say so.
- **The database holds it.** The insert trigger sets `proposals.dry_run` from the agent's mode, whatever the insert says, and the update trigger never lets it change. Two table checks and the update trigger keep a dry run from becoming approved, rejected or executed, and a live proposal from becoming *would allow* or *dismissed*. *Would allow* is held to the same checks as an execution (the mandate locked, `basis_holds`); only `executed` counts against a budget. `may_write_for` opens a host's table only for a live proposal it can see, so it fails closed, and the deliveries guard refuses a delivery for a dry run. `may_write_for` moved below the proposals table it now reads, and stays plain SQL.
- **The execution job runs a dry run as far as the decision**, records *would allow* with the basis, and stops: nothing is applied, nothing delivered.
- **The person's side.** `DismissProposal` and `pgmandate dismiss`; approving or rejecting a dry run is `failed_precondition`. A waiting dry run sends no chat notice.
- **The agent's side.** Every answer of the agent contract carries `dryRun`, false included. Only the answer that made a dry run tells the agent to do it itself, once; a repeat or a later read says not to do it again, so a framework that resends cannot make the agent act twice. `get_proposal` does not wait for a dry run, since nobody decides it.
- **The inbox keeps dry runs apart.** Waiting dry runs have their own tab and are not in the *Waiting* queue or its count (`dry_run` filter on `ListProposals`), so they cannot crowd out what a person must decide.
- **The record.** Every event of a dry run carries `dryRun: true`; the evidence page marks them. The decisions export already took only approved, rejected and executed, so dry runs stay out. There are no agreement figures yet to keep them out of.
- **The demo** gains a step: a second agent in dry run, a *would allow* with nothing delivered or spent, and a dismissal.

## 2026-11-25: build step 3, the agent contract

Built as [design-0.1.md](design-0.1.md) section 5 sets out.

- **One service, two doors.** `modules/agentapi` implements `mandate.agent.v1` as a Connect handler. `mcp/` calls it in process, so the rate limit per token (shared by both doors), the waits, the guidance texts and the record of each call in the log exist once. The log records the door, `via: mcp` or `via: http`.
- **The answer is the contract's message.** Over MCP, each answer is the message's JSON with every `*Json` text field turned into the object it holds, under the name without `Json` (`mcp.Structured`). So `propose` answers `{"created", "repeat", "accountIgnored", "proposal": {…}}` rather than one flat object, and a test holds the two doors to the same answer.
- **Zero is said where it means something.** `created`, a mandate's `remaining`, a budget's `spent` and a delivery's `attempts` are `optional`, so they are in the JSON at zero; other empty fields and lists are left out, as protojson does. Counts are `int32`, so they are JSON numbers, not strings; only an event's `seq` stays `int64`.
- **A caller that leaves is still recorded.** The call goes into the log with a context that is not cancelled, and the caller is told `canceled` or `deadline_exceeded` (MCP: `canceled`), which, like `internal`, may have stored a proposal.
- **The fix the review found:** the kernel's execution job read `Conflict` as "decided meanwhile". With the new code it reads `FailedPrecondition`, so a proposal decided or expired under it gets no false `execution_skipped` and no notification.
- **Provenance over HTTP** is what the agent sends; over MCP the client's own introduction replaces it.
- **A new code, `FailedPrecondition`,** for a change to a proposal that no longer waits: decided, withdrawn or expired. It replaces `Conflict` there for people too (`failed_precondition` in the people's API, where `already_exists` was). MCP keeps its readable name, `conflict`, for both that and a reused key.
- **Other refusals of a state keep `already_exists` for people,** as 0.1.0 answers them: send again of a delivery that is not *not sent* or is past its deadline, settle of one that is not *unknown* or not yet settleable, and an approval after the action's schema changed. Their text says what to do (until when, or edit the payload to fit), so the UI shows the server's text for `already_exists` and keeps "reload" only for when there is none.
- **Found on the way: a grant could start in the database's future.** A mandate's `valid_from` was the server's clock, and `basis_holds` checks it against the database's. With the database's clock behind, an execution right after a grant was refused; on Docker for Mac this made `Test_ApplyFailureLeavesItPending` fail now and then, on `main` too. A grant now starts at the earlier of the two clocks, with its length kept. The rest of the mandates' reads still use the server's clock, which tests fake; moving them onto the database's clock is a change of its own.

## 2026-11-25: build step 2, delivery contract v2

Built as [design-0.1.md](design-0.1.md) sections 3 and 4 set out. v1 and its shared secrets are gone, with nothing kept compatible.

- **The signing key lives outside the database.** `MANDATE_SIGNING_KEY` or `MANDATE_SIGNING_KEY_FILE`, or, on loopback only, one made once in `.local/signing-key`. Beyond loopback a missing key stops the server. `MANDATE_SIGNING_KEYS_PREVIOUS` are published at `/.well-known/pgmandate-keys` and never sign. The compose stack requires the key.
- **The audience replaces the connector secret.** The actions guard draws it on insert, on a move, on a switch back to webhook, and on redefinition after removal, and ignores whatever a caller writes. `connector_of` is gone: the address and audience are not secret, and the application role reads them like the rest of the row.
- **The database holds the delivery's states.** Seven states and every transition in the design note's table, in `deliveries_guard`, with tests that bypass the Go code. An attempt is opened in its own committed transaction before the call, and proven unsent only when the request's headers were never written.
- **A late answer is a conflict.** An explicit answer that arrives after its attempt was closed is logged as `delivery.conflict` and changes nothing.
- **The sweep finishes deliveries** past `not_after − 15 s` with no attempt open, and closes attempts left open longer than 45 seconds, which stay counted as possibly sent. A host without a queue calls `Kernel.FinishDue`.
- **The person's side:** `SettleDelivery` in the API and `pgmandate settle` on the command line; `RedeliverProposal` and `redeliver` send again only a delivery never sent, before its deadline. The inbox shows each state, offers "send again" only while it is allowed and "settle" only once it is.
- **The agent is told what to do per state.** An unknown outcome tells it not to propose again; a refusal, a delivery settled as not done, or one never sent past its deadline tell it that it may, under a new key.
- **The reference receivers** (`examples/webhook`, `examples/refunds`, `pgmandate receiver`) follow the receiver's order in the note, including 503 for a delivery still in progress and `too_late` before acting.
- **Rotation is by restart.** The new key signs at once. A receiver that meets a key id it does not know fetches the published set again, at most once a minute (`sign.Fetch`, and `Refresh` in `examples/webhook`); until it has, it answers 401 and the attempt is retried. Publishing a next key before it signs was not needed for 0.1.0.
- **A body for an audience the receiver does not know is retried, not refused.** A delivery that moves with its action carries the new audience before anyone can have told the receiver at the new address, so a final refusal would lose approved work over a configuration step. The reference receiver answers 403 without an outcome.

## 2026-11-25: build step 1, the fresh schema and expiry

- **One fresh migration.** 0001 to 0008 are folded into one `0001_init`. Before the step's own changes, the fold was checked against the old chain: the two schema dumps differ only in the order of two equivalent check constraints' generated names. A local database from before is reset with `make reset`.
- **Budgets count executions.** `budget_units` is `budget_count`, and actions and proposals no longer carry a cost. The basis cites `budgets: [{kind: "count", limit, spent}]`, and `basis_holds` accepts exactly that one budget, with the spend the database counts and room for one more. Delivery contract v1 carries the same list until v2 replaces it.
- **Proposal expiry**, as the design note says: a deadline and a delivery window fixed on each proposal from its action, a trigger that allows nothing but the system's expiry from the deadline on, and a sweep every minute on River's leader. A host without a queue calls `Kernel.ExpireDue`.
- **River in its own schema**, `mandate_river`. The application role is given nothing of River's in `public`.
- **What "the action changed" means now:** a payload that no longer fits the schema, or a webhook action's raised risk.
- **Found on the way:** an execution can take up to about a second to start, because River fetches on an interval when it is not woken. `main` behaves the same. The agent-facing tests that wait two seconds for an execution can therefore fail on a loaded machine. That is worth a look of its own; this step does not change it.

## 2026-11-25: the design of what 0.1.0 freezes

[design-0.1.md](design-0.1.md) designs proposal expiry, the dry run, delivery contract v2 and the agent contract together. Two reviews (protocol and security, and fit with the code) shaped it. The choices that matter:

- **Only an explicit answer from a receiver is final.** `done`, `refused` and `unknown` must be said. A proxy's 404, a redirect or a timeout is never read as "nothing was done".
- **The worker writes ahead.** It records that an attempt started before calling. A crash then ends as *unknown*, never *not sent*.
- **Retries stop before `notAfter`.** An unknown delivery is settled by a person only once the work can no longer happen. A delivery is sent again only from *not sent*.
- **An audience has a random part,** drawn again on every definition or move, so it never repeats.
- **A result reported later is left out of 0.1.0.** It brought a token that is hard to keep both stable and secret, an extra endpoint and races. It is additive, so it can come later.
- **One periodic sweep on River's leader** expires proposals and finishes deliveries, tenant by tenant. An embedded host without a queue calls it itself.
- **Payloads in the agent contract are JSON text,** so numbers keep every digit.
- **A new agent starts in dry run.** It changes nothing until an owner makes it live, and an owner may create it live. A waiting dry run can only be dismissed, never marked as "would approve".

## 2026-11-25: the roadmap follows a first team

Three critical readings of the scope and the roadmap each came back "go, with changes". These are the changes. They revise the roadmap order in the entry below.

- **A first team, not more features, is the critical path.** Finding one is a track of its own from the start, with a checkpoint when phase 1 is done. Phase 1 makes pgmandate easy to try, safe to pilot, and fixes its contracts. Phase 2 becomes a list to choose from, ordered by what the first team runs into.
- **Pulled into phase 1:**
  - expiry of waiting proposals
  - a dry run as the way in, since no team removes an agent's credentials on day one. A dry run delivers nothing, since a receiver that ignores an unknown field would otherwise carry it out. It is recorded on the proposal by the database, kept out of budgets and the decisions export (the log keeps it, tagged), and named in the scope as the one exception to its first principle
  - people identified by subject id, and limits on failed sign-ins and bad tokens
- **Contracts before anything is built on them.** Delivery contract v2 comes before any receiver template, and must hold phase 2 without a v3. It carries:
  - signing with Ed25519, with the key outside the database, a key id and an audience. Key-pair signing has to change receivers' code once, so it happens before there are receivers.
  - a budget block with a kind, so that money is an addition
  - `notAfter`, so an expired decision is not carried out late
  - the *outcome unknown* status
  - a result reported later, authenticated by a single-use token per delivery (revised 2026-11-25: left out of 0.1.0, see above)

  The agent's operations become one Connect contract that MCP, HTTP and the clients share.
- **River in a schema of its own.** Queue names alone would not separate pgmandate's jobs from a host's, and its tables live in the host's `public` schema today.
- **A framework adapter must govern, not just approve.** Answering a framework's approval hook pauses a tool that still runs with the agent's credential. That is recorded approval. A governed tool's body proposes and waits for the receiver's result. The scope says so.
- **Budgets:**
  - **Phase 1:** a budget counts executions; "units" and an action's fixed cost go.
  - **Phase 2:** money, as a second limit beside the count, an amount per currency with no exchange between them. The database reads the cost from the payload itself, so the second gate holds for budgets too, and the cost field must be the one the receiver carries out.
  - Money does not stop an agent splitting a request; the scope now says it caps the splitting at the month's budget instead of closing the gap.
- **The MCP bridge waits for a team that needs it.** It depends on outcome unknown and upstream OAuth. It proposes mappings and an owner confirms them, so the bridge cannot raise its own authority. It reports what it called, so the log shows it.
- **No compatibility before 0.1.0.** Nobody runs pgmandate, so until 0.1.0:
  - the schema, the migrations and the contracts change freely
  - migrations may be folded into one fresh first migration
  - a 0.0.1 database is reset, not upgraded

  The rule that a migration on `main` is never changed applies from 0.1.0 on. A pilot starts on 0.1.0. This replaces the "only new files" rule of 2026-11-24 for the time before 0.1.0, and makes the migration 0008 approach optional rather than required.
- **A design note before code.** The roadmap says what each item must achieve and must not break. Before an item is built, a short note in `docs/` gives its states, migration, contract changes and tests, and is reviewed like code. Expiry, the dry run, contract v2 and the agent contract are designed together, since contracts and migrations cannot be changed once they ship. The roadmap carries the constraints the readings found:
  - a dry run never becomes *executed*, and the database refuses to deliver it, count it as spend, or open a host's table for it
  - an audience assigned per tenant and connector
  - budgets as a list
  - from 0.1.0 on, rows that exist at an upgrade get a stated treatment, and data changes that write to the log run as a Go step, never in SQL
  - a result deadline (`resultBy`) for work a receiver finishes later, so "not done" never comes while the work can still happen, and a late-result token stored only as a hash
  - identity as issuer and subject together
  - one outcome per delivery
  - River moved without losing a job
- **Scope for a pilot.** The scope says what a first team does with 0.0.1, how a Python agent uses it today, what changes in 0.1.0, and plainly that personal data in a payload cannot be erased yet. The comparison with other tools moves to [landscape.md](landscape.md).
- **Durable execution and evaluation named.** Where a team runs Temporal or Restate, the adapter's natural form is an activity that proposes, with the decision arriving as a signal. The decisions export is a labelled set for evaluation tools.
- **A correction to the threat model.** It listed the log's digests as enforced by the database. The database checks that each event continues the chain and carries its session's actor. The hash, the digests, and whether a decision writes an event at all are the service's, and are now listed so.
- **Moved to later:**
  - embedding beyond the River and setup fixes, which phase 1 keeps so that "embeddable" is true
  - more notification channels and routing, except a plain webhook notifier, which stays in phase 2
  - typed tools
  - the regulatory mapping

  Phase 1 turns the assumptions under *What stays flexible* into CI tests, so they are checked rather than stated.
- **The callback is owner-registered,** signed under an audience of its own so it can never pass for a delivery, and says only that a proposal changed. An agent never chooses where pgmandate calls.

## 2026-11-25: the scope, written down

Its roadmap order was revised the same day; see the entry above.

- **The aim is to be useful to other teams, not to be a product.** pgmandate stays an open-source project with no company behind it. Being useful means being tried, embedded and run by teams other than its author's. "Reference implementation" is no longer how it describes itself: it is meant to be used, and its status says how far along it is.
- **[scope.md](scope.md) is the canonical description.** It covers what pgmandate is and is not, the terms, where it fits, what it brings and who it is for. The README, AGENTS.md, the other documents, the UI and the help texts follow it. The contradictions found when it was written are fixed in the same change:
  - the number of MCP tools
  - whether an agent can withdraw
  - "no code path around this package"
  - "adopted policy document"
  - task and run
  - the old name in prose
- **Positioning: between agents and the systems they change, next to gateways and frameworks.** pgmandate does not compete with gateways, identity providers, policy engines or the approval steps in agent frameworks; it works with them. It leads with what is particular to it:
  - the mandate as a bounded permission a named person grants
  - Postgres as the second gate
  - approval bound to what runs, with a receiver that checks the claims it is given

  It does not lead with the hash-chained log or with asking a person, which are common by now.
- **The tagline says what the database does.**
  - "Postgres is the last gate" was the thesis behind the name, and it holds for the decision. But the receiver acts after Postgres, so the tagline overstated it. It now reads: *Agents propose. A person, or a standing permission a person granted, decides. Postgres enforces the rules a second time.*
  - "The database decides" leaves the UI and the command line, since a person or a mandate decides.
  - The scope also states the limits of the principles: which rules only the service holds, that the log is tamper-evident only to someone who keeps its latest hash elsewhere, and that the database guards against bugs in the service, not against a compromised one.
- **Every deployment shape stays open.** The shapes are its own service (the main one), embedded in a Go service, behind a gateway or framework, and hosted for several organisations. Hosted is not built, but nothing may close it. Credentials to customers' systems live with receivers, so a hosted pgmandate would hold none of them. It would still hold the secrets receivers trust until deliveries are signed with a key pair (revised above: key-pair signing is now part of delivery contract v2, in phase 1).
- **Postgres is required, in any language.** The database as the second gate is the point, so it is not pluggable. That pgmandate is written in Go matters only to a host that embeds it.
- **It comes with a UI, and the API is the contract.** The web UI uses only the people API, so a team can build its own UI or wire an existing admin tool to the same API.
- **One repository.** Clients, framework adapters, receiver templates and the MCP bridge live here, under their own directories.
- **Budgets in money or as a count, not units.** A person granting a mandate must understand what they grant. An amount of money, as with prepaid API credit, or a number of executions does that; "units" does not. An action's cost becomes a fixed amount or a payload field with its currency. A cost that cannot be read waits for a person. Planned, not built. (Revised above: a count of executions in phase 1, and money from the payload as a second limit in phase 2.)
- **Reversed: pgmandate will not sit in front of MCP servers.** It gets a bridge instead: a receiver, run next to the system, that calls an existing MCP server's tools once a proposal is decided. The goal of the earlier decision stays, an existing MCP server governed in ten minutes with no code, and so do its design points (mapping, a hash of each tool's definition, at most once with an outcome that can be unknown, no reads). Why:
  - The upstream credential stays next to the system instead of in pgmandate's database, for every tenant.
  - pgmandate stays out of the gateway market, where others are ahead.
  - The groundwork the front needed first is no longer a precondition: encrypted upstream credentials, upstream OAuth, and a separate sending role. The sending role stays a known gap in the threat model and is listed under later.

  What the bridge gives up: it has no records of its own and cannot check the agent's claims. Bridged actions therefore default to a person deciding. The roadmap carries the rest: at most once with an outcome that can be unknown, least privilege upstream, and untrusted results.
- **The append-only guard is tightened (migration 0008).** A security reading of the scope found that the guard let a delete through whenever the session setting `mandate.allow_purge` was on, a setting any role can set. Nothing was exposed, since the application role holds no delete right on those tables, but a grant added later would have opened them. Now the statement must also run as the table's owner, as `purge_tenant` does. The fix is a new migration rather than an edit to 0001, so databases that already ran 0001 get it too.
- **The roadmap is rewritten in that light.** Phase 1 makes pgmandate tryable and embeddable. Phase 2 meets agents and systems where they are: HTTP, Python and TypeScript, framework adapters, receiver templates, money budgets and the bridge. The rest waits until someone needs it. (Revised above: the HTTP agent API is now phase 1, through the agent contract, and phase 2 follows a first team.)

## 2026-11-25: conditions, the part the database can check

- **Built now, ahead of the order below**, on a branch: a mandate can carry a condition on the payload, such as `payload.amount <= 500 && payload.currency in ["EUR", "SEK"]`. The MCP front and its groundwork keep their place after it.
- **One language, from the start.** Conditions are written in CEL, but only the part the database can check is accepted: payload fields and the action compared with literal values, `in` a list, `&&`, `||`, `!` and `has()`. Anything else is refused at the grant with what and where. The person granting writes one condition; there is no second form to keep in step.
- **One plan, two evaluators.** The service compiles the condition to a plan at the grant and stores both. The service and the database evaluate the same plan, and a test runs both over the same cases, malformed plans included. The execution's basis cites the condition; the database checks that it is the mandate's own and that the plan holds for the payload executed.
- **Exact, and stricter than CEL.** Numbers compare as decimals, not doubles: `500` equals `500.0`, and `0.1` is `0.1`. Strings compare by their bytes. A missing field, a field of another type than the literal (`"500"` against `500`) and anything else that cannot be evaluated is unknown, and unknown never allows; plain CEL would call `"5" != 5` true.
- **The grant catches mistakes it can see**: a payload field no covered action's schema declares, a literal of a type the schema never gives the field, and an action the condition requires that the mandate does not cover. When a covered action has no schema, the fields cannot be checked and are not.
- **Rolling back the migration is refused** while a mandate with a condition still holds: without its condition it would allow more than was granted.
- **Not yet:** a cost taken from the payload, a refused outcome, and the rest of CEL for what comparisons cannot say.

## 2026-11-25: a review round, with a pilot in mind

Six fresh reviews (security, Postgres, the agent's contract, the person's interface, a pilot's fitness, the market) found these, all fixed with tests:

- **A key a receiver could read as another is refused.** A payload with `amountCents` and `amountcents` passed a condition on one and could be carried out on the other by a decoder that ignores case. The service and the database refuse such payloads.
- **A condition plan is checked by the database**, not only produced by the service: known operators, paths and literal kinds, bounded depth and size. `in` over values that do not compare is unknown, not false.
- **Counts are made under read committed only.** The budget, the agent's limits and the last owner rely on a lock that a repeatable-read snapshot sees past; such transactions are refused, and `db.InTx` begins read committed whatever the server's default. The limit's count uses its index.
- **A receiver's refusal is kept and shown**, to the person and to the agent, which is told not to resend it unchanged. The reference receiver tells a refusal (422) from a failure (500) and remembers only what it did.
- **An agent can withdraw its own waiting proposal**, so a correction never leaves two versions for a person to approve.
- **The agent is told more and asked for less**: what a condition missed, its limits, that a repeat kept the first account, never to bend facts or split an action to meet a condition, and to keep personal data and credentials out of what it writes. Labels with spaces are made labels rather than refused.
- **The inbox shows what will happen first**, then what pgmandate checked, then the agent's account folded and marked as its claim; flagged text is hidden until asked for. A link from a chat notification survives sign-in. Notifications can be tested.
- **The comparison is brought up to date** with AWS AgentCore Policy, Microsoft's Agent Governance Toolkit, LangSmith's Tool Gateway and DigitalOcean's Action Gateway, all of which decide on a call's arguments too.

## 2026-11-25: what a first pilot needs

- **Every proposal carries the agent's account.** A person cannot decide well on a title and a payload, and a record without the agent's reasoning says little about what agents are up to. The rationale is required, like the idempotency key; evidence (a source, a reference to find it again, a summary) and provenance (the client, the model, the agent's version) are optional. They are kept as written and never edited, the log holds their digests and the provenance labels, and they are not part of the request a key names, so a retry in other words is the same request. A mandate never reads them.
- **Why a proposal waits is spelled out.** When a condition stopped it, the inbox names the comparison that failed and what the payload had instead. Conditions can be written in the grant dialog.
- **A chat channel is told when something waits**, through a Slack or Discord incoming webhook an owner sets, one per tenant. The message carries nothing the agent wrote, so a proposal cannot post into the channel or put personal data into the chat tool. Its address is a secret, kept like a connector's. Approving from the chat is not built: the link opens the inbox.
- **Limits per agent**, 30 proposals a minute and 300 an hour by default, held by a trigger so they hold across instances. This was phase 0 item 5 of the roadmap.
- **A receiver checks the claims it is given.** A condition decides on what the agent wrote; a receiver of an action that moves value reads each fact from its own records and refuses a mismatch. `examples/refunds` shows it, and the reference receiver can now carry out a delivery and refuse it with a 422.

## 2026-11-25: the name, and what goes before the first push

- **Renamed to pgmandate.** "Mandate" became the common word for agent authority this year (an IETF draft on agent mandates, Google's payment mandates, several projects), and a search for the project found everything else. pgmandate keeps the concept and names the thesis: Postgres is the last gate. A *mandate* stays the word for a standing grant.
- **A 401 is retried.** After a secret is rotated, the receiver answers 401 until it has the new one; the delivery should survive that. A 403 stays final: it means "never for me".
- **Connector secrets are not readable by the application.** The app role has no right to the column; only a transaction scoped as the system gets a secret, together with the address it belongs to, and sends there. A delivery found behind a moved action is moved before it is sent.
- **Agents get what they need to repeat safely:** a suggested run id when their host gave none, a repeat that says it is one and keeps the original guidance, structured answers and error codes, and a `propose` command for trying it without an agent.
- **Groundwork before the MCP front is only what the front needs**: encrypted credentials, a separate role for the part that sends, upstream calls at most once, expiry with a callback, per-agent limits, and how pgmandate authenticates upstream. The rest waits.

## 2026-11-25: groundwork first, then the MCP front, then conditions

- **Order changed.** Taking adoption cost out comes before expressive rules: a first outside user is blocked by having to write a receiver, not by missing conditions. This replaces the order in "conditions next" below.
- **Conditions start where the database can check them**: comparisons on payload fields and a cost from a payload field, compiled into the check of a mandate's basis. CEL comes after, for what those cannot say, and is a rule the service holds.
- **Signed mandates an agent carries are dropped.** They would give the agent a credential again and cannot be counted against a budget offline.
- **The pitch is narrower.** The README leads with a reference implementation of write authority with Postgres as the last gate, and names the tools that do much of the same. "One record of every agent action" moves to "What a product would need".
- **More rules in the database:** a delivery only in the transaction that decides; no execution when the action's cost or risk changed since the proposal; times in the log from the database's clock, never going back; triggers that filter by tenant themselves.
- **The log names what was decided.** Digests of the payload proposed, approved and executed, of the body delivered and where it went, of the connector an approval was made against, and of an action's URL and schema. The proposed payload is kept beside an edit.
- **Smaller corrections:** a payload over MCP keeps every digit; a moved connector gets a new secret and takes its waiting deliveries along; removing a person from one tenant no longer signs them out of the others; the command line's default cost is one unit; a high risk webhook action cannot be marked delegable; deliveries have their own job queue; the deploy example runs the server with the application role only and refuses the default password beyond loopback.

## 2026-11-25: in front of existing MCP servers

Its order and its choke-point list were revised the same day; see the entry above.

- **Reversed:** pgmandate will sit in front of an existing MCP server. The roadmap said this was for the gateways. A receiver written for every protected system will not be adopted, and a single record of every agent action is only worth having if bringing a system in costs almost nothing.
- **Still true:** the agent holds no credentials. In front of an MCP server, the credential for that server is pgmandate's, and a change is a proposal decided as any other.
- **The measure:** an existing MCP server governed in ten minutes, with no code.
- **A choke point is designed out, not accepted:** failing closed for changes, several instances, a latency budget, and signed mandates that let low risk actions continue when the service is down. The roadmap lists it.
- **The roadmap is in phases:** adoptable (conditions, the MCP front, an HTTP connector, decisions in chat tools, expiry), every kind of agent (HTTP clients, framework hooks, OpenTelemetry, two approvers), and the record paying for itself (inventory, suggested mandates, exports, an anchored log).

## 2026-11-24: conditions next

- **Mandates get conditions**, in CEL, over the payload and the context of the request, with cost from the payload and a refused outcome. Built on a branch after the first version is on `main`. The design is in the roadmap.
- **Why.** A mandate today sees the action, its risk, its cost and the budget, never the content. People should see what they need to and nothing else; that needs rules about the content.
- **What it costs.** The rule that let a proposal through is evaluated by the service, not the database. The database still checks which rule was cited.

## 2026-11-24: done once

- **Every proposal has an idempotency key**, required by the service and by the table, unique per agent. Agents repeat requests, and a layer in front of side effects has to make that safe rather than leave it to the caller's goodwill.
- **A repeat returns the first proposal**, whatever has happened to it or to the action since: it is looked up before anything is checked against the action as it is today. The same key with another action or payload is refused.
- **What was asked for is kept as a hash** beside the key. A person's edit changes the payload and not the hash, so a repeat after an edit is the same request and not a conflict.
- **No guessing from content.** Two proposals with the same content and different keys are two requests. Treating them as one would be a guess, and two identical orders can be meant.
- **One name per hop:** the key from agent to pgmandate, the proposal's id for the decision, the delivery id from pgmandate to the receiver.

## 2026-11-24: the delivery contract

- **A published body.** The body of a delivery is described by `docs/delivery-v1.schema.json`, and a test fails if the server sends a field the file does not name.
- **A version.** The body carries `version`. Fields may be added within a version; a removed field or a changed meaning is a new one. A receiver refuses a version it does not know.
- **A correlation id.** The agent's run id when it gave one, otherwise the proposal's id, so there is one value to join logs on and it is always there. `runId` stays beside it, so a receiver can tell which of the two it got. A run id is chosen by the agent: it groups, it does not identify.
- **The schema as it is at the decision.** A payload is checked when it is proposed, when it is edited, and again when it is approved or allowed by a mandate. A proposal made before the schema changed needs an edit that fits, or a rejection; a mandate leaves it for a person (`payload_invalid`).
- **Times.** When the proposal was made, when it was decided and when the delivery was recorded, the same on every attempt. The time of an attempt stays in the header, where the signature covers it.
- **A webhook action needs a payload schema**, in the service and in the table. An owner can still write a schema that accepts anything, and then that is a stated choice.
- **Still untyped:** the connector's answer. It is any JSON object of at most 4 kB.

## 2026-11-24: claims in line with the code, rules in the database

The first version was read from six seats (staff engineer, security, agent developer, interface design, positioning, a first-time user) before it went public. What I changed:

- **Claims brought in line with the code.** The README no longer says the log maps onto regulation, that no code path can do what the database refuses, or that steering text is detected. It says what is true: evidence that supports certain controls, protection against bugs in the service, and a tripwire. The threat model is its own document.
- **Rules moved into the database.** A proposal cannot understate the risk or cost of a defined action, a defined action that is not delegable is never allowed by a mandate, an edit exists only as part of an approval, a delivery goes only to its action's connector, and every log event carries its session's actor and must continue the chain.
- **People can be removed.** Removal is final, ends the person's sessions, and never applies to the last owner. The system creates only the first person of a tenant.
- **The agent learns what happened.** The connector's answer is kept as the result and returned. "Allowed" and "delivered" are told apart. A waiting proposal says what the agent should do, and `get_proposal` can wait.
- **Deliveries.** Connectors on local and private addresses are refused unless the operator allows them, redirects are not followed, errors are recorded without addresses, a 4xx is not retried, and a person can send a failed delivery again.
- **The server.** It can run with the application role only. It finishes running jobs on shutdown. With dev login on, it answers only to localhost.
- **Position.** The nearest neighbours are MCP gateways and governance proxies, which are easier to adopt. pgmandate is the smaller, stricter option: it removes the agent's access. The roadmap says so.
- **Scope.** A reference implementation and a demonstration, not a product. No hosted service.

## 2026-11-24: names and layout

- **Action**, not effect, for what an agent asks to have done: the word the field uses. A glossary in the README maps the rest.
- **Mandate** stays, although Google's Agent Payments Protocol uses the word for payment authorisations. The README says the two are unrelated.
- **Layout.** `modules/` for the domain and `pkg/` for shared plumbing. `kernel.go` and `sign/` stay at the root because outsiders import them. One migration set, since the triggers span all tables.

## 2026-11-24: a service, not a library

- **Standalone service first.** Local, hosted and on-premise from one image. Embedding the Go library stays possible for a host that shares the database.
- **Actions are data.** An owner defines an action with a connector: a signed webhook, or code in an embedded host.
- **Deliveries.** The decision is final in the database first; a job then calls the connector. The proposal's status never depends on the connector.
- **People sign in.** Sessions, dev login locally, OpenID Connect otherwise. A Connect API and a web UI.
- **Compliance is not the product.** The log is evidence that can support oversight and logging controls. No reports, no control library.
- **Tenant is the organisation.** Department is an optional label.

## 2026-11-24: the start

- **Thesis.** Agents propose; a person, or a person's standing permission, decides. Mandates are rows; the policy, the risk limit, the budget and the evidence live in Postgres, enforced by row level security and triggers as well as by the service.
- **Cornerstone.** *AI changes nothing that a person has not approved, either the proposal or the policy that allows it.*
- **Scope.** Small on purpose. Not an agent framework, not a gateway, not an orchestrator.
- **License.** Apache-2.0. Contributions are signed off under the Developer Certificate of Origin.
- **Language.** English everywhere: code, docs, commits.
- **Tenancy from the first day.** Every table with tenant data has `tenant_id` and a policy; the application role never bypasses row level security. Sessions are the exception: they are global, by email.
- **Risk.** Three levels. A mandate allows low or medium; high is never delegated.
- **Budget.** Per mandate, per UTC calendar month, in the tenant's own units. Counted from allowed proposals under that mandate, with the mandate rows locked, so two executions cannot both fit in the last unit.
- **Policy reference.** A mandate must name the policy document it rests on. pgmandate does not store the document; the reference is what the log and the basis carry.
- **Execution is a job**, inserted in the transaction that stores the proposal, so it exists if and only if the proposal does.
- **Agents only propose.** Every non-human proposer is an agent with a token. One actor kind, one rule.
- **The schema before the first push.** Until the schema has been pushed, the initial migration is edited in place. After that, every change is a new numbered migration, and a local database from before needs `make reset`.
