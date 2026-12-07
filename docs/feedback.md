# Feedback from use

What people running pgmandate reported, and what became of each point. Every point gets a line here, whatever the answer, so none is lost between rounds. The order of work is the [roadmap](roadmap.md); the reasons are in [decisions.md](decisions.md).

The status of each point is one of:
- **Built:** in the code, with where.
- **Roadmap:** placed in the roadmap, with where.
- **Decided:** answered without building, with why.
- **Open:** not yet placed.

## 4 December 2026: the pre-pilot's conclusion

The pre-pilot, an evaluation of pgmandate on a support agent's past cases run locally, came to an end.

| Point | Status |
|---|---|
| The results were positive, and pgmandate is promising for the agent it was tried with | Decided: recorded here; the pre-pilot's earlier rounds below hold its points one by one |
| The team does not take it into use now: the volume of cases is low, and the timing is not right. Nothing in pgmandate was the reason | Decided: no pilot is planned, and the roadmap no longer waits for one ([decisions.md](decisions.md#2026-12-04-the-roadmap-no-longer-waits-on-a-pilot)) |

## 3 December 2026: a cap per customer, from the documents alone

A fresh walker, given the README, model.md, quickstart.md, running.md, agents.md, receivers.md and scope.md, the command line's help, a running server and nothing else, set "at most one refund per customer in 90 days without a person" in a setup file ([design-limits-per-key.md](design-limits-per-key.md)). It reached all four goals with no failed command and no rescue: the first refund carried out, the second for the same customer waiting with the reason, one for another customer carried out, and what the owner is told. Its stumbles:

| Point | Status |
|---|---|
| The family *Budget spent* was said of a cap per customer, while the mandate showed 2 of 100 used | Built: the family reads *Limit reached*; its code stays `budget_spent` |
| The command line said "for this key" and never which key, nor what was carried out for it, though model.md says the inbox does | Built: `proposals` prints the key, how many were carried out within the window, and when the window has room |
| running.md's snippet for the limits was a fragment: no `policy`, no `until`, the action cut short | Built: a whole file, with a pattern on the key and what a second refund then meets |
| Three sentences read twice: model.md's step on room left, its line on what the cap counts, and the agent's "for the one this proposal is for" | Built: each rewritten |
| A text key without a pattern is noted by `plan`, and said beside `key_field` in no user document, only in receivers.md | Built: the running guide's file gives the key a pattern and says why |
| `apply`'s line for a stand-in receiver has no `-addr` when the action's URL names another port than the stand-in's own | Open |
| The setup file's keys are listed in no user document, only in a design note; `setup` prints a file to start from | Open |
| A mandate's longest life, 366 days, is said only under *Releasing* in running.md | Built here for the file: the example says it beside `until` |
| The help writes `plan -tenant ID` and the quickstart `plan -as EMAIL`; both work | Open: the help could say that `-as` finds the tenant |
| `propose -url` is in the help and in no document | Open |

## 2 December 2026: the portfolio example, as an outsider

[examples/portfolio](../examples/portfolio) uses pgmandate only through its doors: the command line, the people's API and MCP ([design-portfolio-example.md](design-portfolio-example.md)). What landed this month held on first use: a setup file with facts and pairs, `plan` and `apply`, a replay as of past days against a checker with history, a try against verdicts, and two proposals for a mandate's last unit. What it met:

| Point | Status |
|---|---|
| An agent whose action has a checker cannot wait to be told why its proposal waits: `propose` answers while the facts are still being checked, and `get_proposal` waits only for a decision. So it reads again and again, and at more than five calls a second it is refused (correctly, with `rate_limited` and how long to wait) | Built: a `get_proposal` call that starts before the reason is known ends when it is; one that starts after waits for a decision, as before; a dry run's read waits for its answer ([agents.md](agents.md)) |
| The commands a program around Maya needs print for people only: `tenant create`, `agent token`, `sign-in-link` and `try` have no `-json`. The example reads the tenant, the token and the link with patterns, and asks the people's API for the try. `actions -json` was exactly what it needed for the audiences | Built: `-json` on `tenant create`, `agent create`, `agent token`, `sign-in-link` and `try`; the example reads them, and asks the command line for the try |
| A waiting proposal marked as steering says "The flagged text is in this payload" when the text is in the agent's account, and the payload is a symbol and two numbers | Built, as far as the UI can know: the note names both places. The server keeps that a proposal is marked, not where the text was found; saying exactly where is open |

## 2 December 2026: every page of the web UI

After the overview, every page was looked at for friction, at 1280 and 390 pixels, and then on a tenant with 5,000 proposals (`make demo-large`). The pre-pilot's session reviewed the plan ([design-ui-overhaul.md](design-ui-overhaul.md)). The points:

| Point | Status |
|---|---|
| *History* shows every proposal as a tall card, with no paging or search, and stops at 200 | Built: compact rows, a page at a time, a search over titles and payloads held to a window |
| *Evidence* shows the newest 200 events oldest first, filters only by a full subject id, and an 8-character id typed into it is refused | Built: newest first a page at a time, filters by what happened, who, what it is about (picked by name) and when, all in the address |
| Opening an event's details made the table jump | Built: details open as a full-width row under the event |
| A row's headline repeated the action's description; the agent's title told rows apart | Built: a row leads with what would run, through the owner's fields; the agent's title comes under it, marked as the agent's, so it cannot frame its own request |
| *Approve* sat about 1,750 pixels down a waiting proposal | Built: the proposal opens on *What you decide*, with why it waits, whether the facts were confirmed and the payload that would run in the same card |
| Few links between things | Built: overview rows, mandates, agents, actions and decisions open the inbox filtered to them |
| *Agents & actions* opened on the form for a new agent, and showed every token, limit and audience at once | Built: a new agent starts from a button; an agent is a summary with its tokens and limits on demand; audiences are under *Technical details*; agents and actions then got a page each |
| The grant dialog showed every term, the try and the accountability at once, and a condition had to be written blind: an invalid one was found only on *Grant* | Built: three steps; the condition is asked for on purpose, lists the fields of the chosen actions' schemas, and is checked as it is typed |
| It was hard to see what a mandate does, and there was no way to change one but to grant another and revoke the first by hand | Built: each mandate says what it lets happen in one sentence; *Change* grants a replacement and revokes the old one in one transaction |
| A last review of *Mandates*, *Agents* and *Actions* against the ui-ux-pro-max rules: Grant disabled with no reason, an invalid number of days blocking it silently, field rows without labels, *Make live* in one click, a long draft lost to a stray click, focus lost between steps and after a revoke, small targets on phones, headings that skip | Built: each fixed, with browser tests. Not changed: compact sizes still follow the width, not the pointer, across the whole UI; Escape still closes a dialog |
| Two agents can share a name, and the UI showed them alike | Built: told apart by the start of their id and their mode wherever they are named or picked |
| The *Filter* button sat below its field; times wrapped in the overview's tables; the overview's table scrolled sideways on a small laptop | Built: the filter bar was redone; the overview shows cards until its table fits |
| On the large tenant the overview's list of what needs attention ran to 250 items | Built: the first eight, the stuck first, the rest a click away |
| Choosing a tenant opened the inbox, not the overview | Built |
| A search reads every proposal in its window | Decided: held to a window, the last 30 days unless widened; about 3 ms over 5,000 proposals, so no trigram index yet |
| *Needs attention* was mostly "stuck" deliveries nobody could act on: 125 never delivered past their deadline, beside 12 a person could settle; clicking one led to an "approved" proposal with no next step | Built: stuck is what a person can and must act on (one rule in SQL, for the overview, the inbox and the alert); the overview groups what to follow up and what went wrong; the inbox has *Follow up*; a proposal opens on *What you do now* |
| Closing a delivery never sent past its deadline ("handled outside pgmandate") | Decided: not as a delivery state, since nothing was uncertain. Roadmap if a team asks: an acknowledgement with a note, in the log |
| After one receiver outage, hundreds to send again one by one | Roadmap: a bulk *Send again* per receiver, with one event per proposal, when a team meets an outage; it does not jump the agreed order (the stand-in checker, `apply -f`, limits per key), since its evidence is a seeded tenant. A bulk settle is not planned: it would record checks nobody made |
| Nothing told an unknown outcome's reviewer what to look up, and settling was one click and final | Built: the delivery id with a copy button, and a confirmation |
| A revoked agent's proposals still waited and could be approved, unmarked | Built: marked on the row and in the decision card; the revoke says its proposals stay for a person |
| A proposal no mandate allows offered no next step | Built: the wait card says a new mandate applies to proposals made after it, and offers an owner the grant, filled in |
| A new mandate, or a new month, does not take up proposals already waiting; failed deliveries use up a budget | Decided: said where it matters for now; re-running waiting proposals changes the model, and counting failures apart is a rule change, both later |
| A check that failed cannot be asked again | Roadmap: step 3 of [design-facts.md](design-facts.md) |
| The claim and the fact were printed through JSON.parse, so two values differing in the 17th digit read alike | Built: printed as written (`rawValueAt`), with a test |
| Second round (a walker, B; a review: layout C, hierarchy C+, accessibility B, consistency C−, next steps C): badges spilled out of their border; *What you do now* put its buttons before what was sent; where an approval goes, and why Approve was disabled, came after or nowhere | Built: badges grow with their text; what was sent comes first; the decision card says where an approval goes, and a disabled Approve says what it waits for |
| A status, and a delivery's outcome, had different names and colours in a list, on a proposal, on the overview and in Evidence | Built: one status badge and one name per outcome, everywhere |
| Who decided what could be found only in Evidence; "See them" on refused checks listed every check | Built: People link to what each person decided, a *decided by* filter in History, and a filter by how a check of facts ended |
| A spent budget offered only Revoke; an action whose proposals all expired was never flagged | Built: a spent mandate offers a replacement with a higher budget, keeping its condition and department; the overview flags an action most of whose proposals expire |
| *Needs you* cannot be filtered by why proposals wait | Built in the third round: a filter by family, among the newest 500 waiting, as the overview counts them, with *For you to decide* on the overview linking to each |
| A filtered Evidence list has no total | Roadmap: counting a filtered log reads all of it |
| Third round (B−; layout B+, hierarchy C+, accessibility B+, consistency C+, next steps B−): *Needs attention* left out the decisions; *went wrong* counted a proposal twice when its check and its delivery both failed; an unreachable receiver was not named; the proposal scrolled inside a scrolling page | Built: *For you to decide* by reason; deliveries counted apart from checks; "could not be reached" names the receiver and links to its action; the inbox's two panes scroll on their own |

## 1 December 2026: the first hour from five sides

The pre-pilot's session graded a stranger's first hour C+ and overview and monitoring C−, and found the surface, not the engine, to be the weight. Five reviewers then ran pgmandate for real, each from one side (a newcomer, the UI, operations, the owner, the integrator), and a scripted walkthrough (setting up, then watching a seeded history) ran on `main` as a baseline. The newcomer got an agent working under a mandate on the first try; both walkers set up in about six minutes and both needed a rescue at the same place, the check audience; watching, their answers were right but put together from many screens. The points, checked against the code:

| Point | Status |
|---|---|
| No single page, about 50 concepts before anything runs, and the README's "Try it" below most of them | Built: [model.md](model.md), one page; the README opens with where you end up, keeps "How it works" to four nouns, and puts a step-by-step "Try it" first among the how-tos ([design-plain-setup.md](design-plain-setup.md)) |
| Three switches decide whether anything runs without a person, and the README named none | Built: named in the README, model.md and the action form ("Without a person?") |
| Nothing says what an agent may do without a person | Built: `pgmandate explain`, `ExplainAgents`, and *Without a person* on each agent's card |
| Why a proposal waits is 20 engineers' codes, worded three times | Built: five families and one table of sentences, read by the inbox, the CLI, notifications and the agent; the API returns `skip_family` and `skip_text` |
| `action define` reset core flags it was not given, and kept facts flags | Built: it keeps every setting it is not given |
| `grant` took a pattern that names no action, a risk below every action covered, a condition needing facts an action does not declare | Built: refused with the reason unless `-anyway` (the UI asks again); an agent in dry run, and a mandate every agent shares, are noted |
| The check audience was shown nowhere after saving | Built: shown on save, on the action's card, and by `pgmandate actions` |
| Registering an agent issued no token | Built: registering issues one, shown once |
| A delivery that ran out after its receiver refused it said "could not be sent" | Built: the last attempt's failure stays in the error |
| An object sent over HTTP as `payload` read as no payload | Built: the answer says the field is `payloadJson` |
| `actions` printed no audiences and no machine-readable form; `-h` was an error | Built: audiences and description shown, `-json`, and `-h` on every command |
| No overview of what happened, no counts per action or agent, no list of failed or stuck deliveries | Built: the overview, the first page, and an inbox of two views with filters ([design-overview.md](design-overview.md)) |
| Backup and restore undocumented (a restore brings back what was revoked after the backup), failures logged at INFO without the tenant, no metrics | Built: a backup and restore runbook ([running.md](running.md#backup-and-restore)), failures at WARN with tenant and action, and metrics for the alerts on an address of their own ([running.md](running.md#watching-it)) |
| Setup kept in a file, reviewed before it applies | Built: `pgmandate setup`, `plan` and `apply` ([design-apply-file.md](design-apply-file.md)) |
| A budget is per calendar month only; a total cap and a cap per key are asked for | Built: a mandate's "at most" within a window, which can be its whole life, and an action's cap per key ([design-limits-per-key.md](design-limits-per-key.md)) |
| Watching, measured again on the overview's branch with the same seed | Built: both walkers answered from the overview, counts per action and the budgets on one screen and the failed deliveries and checks in one list; one of two still read past the facts mismatch in that list |
| A checker needs code: there is no stand-in checker on the command line, as there is a receiver, nor a generated checker configuration; a checker's key id was defined only for pgmandate's keys | Built: the key id is defined in the checker's section ([receivers.md](receivers.md#writing-a-checker)). Built: `pgmandate checker`, a stand-in that answers from a file of records, with `checker key` for its key and the command to start it printed where the check audience is ([design-checker-standin.md](design-checker-standin.md)). A generated configuration for a real checker is not built: the stand-in's command line is the configuration a person needs first |
| The "changed, failed or flagged" family mixes harmless changes with failures | Decided: families are for reading; alerts, in the next branch, read the codes |

The same walkthrough on the branch, with fresh walkers and the same seed: both set up in four to five minutes, and on the facts stretch one needed no rescue and one a rescue at a new place, a checker's key id, since documented. Nobody was held up by the check audience. Watching, what waits and why was read off the list in plain words, and what a revoke would stop came from `explain` in one step; counts per action and agent, failed deliveries in one place and each agent's record are still put together by hand, which is the next branch's work. A refused check that read like a confirmed one in the history, budgets counted as left in one place and used in another, and `budgets.spent` on an execution's basis (the count before it) were fixed or documented on the branch.

## 1 December 2026: a checker in front of a data warehouse

The pre-pilot's session wrote a checker that reads a data warehouse, where one read can take longer than an attempt waited. Its three points and a follow-up, checked against the code:

| Point | Status |
|---|---|
| An attempt waited 15 seconds whatever the action's `check_within`, so a read slower than that failed on every attempt until the time ran out | Built: an attempt waits a third of `check_within`, at least 15 seconds and at most a minute (`facts.AttemptTimeout`); a slower checker finishes after the hang-up and answers the retry from what it kept ([receivers.md](receivers.md#writing-a-checker)) |
| The record could not tell a checker that is down from one that is slow: both were `unreachable` | Built: `timeout` for a checker that took the request and did not answer in time, beside `unreachable` (migration `0016`) |
| What a checker may take from the payload, and what to do with a fact it cannot read cheaply, was not written down | Built, as guidance: a claim may say where to look, never what is there, and a miss is refused as not found; a fact left out is right when the schema does not require it, said in its description ([receivers.md](receivers.md#writing-a-checker)) |
| Follow-up: a 5xx or a "not now" status is neither down nor slow | Built: `checker_error`, retried like the other two. The three complete nothing, said once in `mandate.check_completed` and in its twin `facts.Completed`, with a test holding them together |

## 1 December 2026: a review of step 2's design

The pre-pilot's session reviewed the design of conditions over facts against refunds, account changes, configuration and incident remediation, and found it held. Two points, checked against the code:

| Point | Status |
|---|---|
| Facts about history race each other: a checker cannot see allowances whose delivery has not landed, nor dry runs, so two proposals can both read "no earlier refunds" and both be allowed, and the design's example taught that pattern | Built: the example counts nothing across proposals; [receivers.md](receivers.md#writing-a-checker), [design-facts.md](design-facts.md#step-2-conditions-over-facts) and the [threat model](threat-model.md#what-it-does-not-protect-against) say a count across proposals belongs in limits per key (roadmap item 7) |
| A condition cannot compare two fields ("requested amount at most the amount paid") | Built, as guidance: the check carries the payload and the facts are signed for it, so the checker answers the comparison as a fact, read with a literal ([receivers.md](receivers.md#writing-a-checker)). Conditions stay field against literal |

## 1 December 2026: a review of facts step 1

The pre-pilot's session reviewed the branch with facts step 1 from an adopter's side, and found no correctness bug. Its five points, each checked against the code:

| Point | Status |
|---|---|
| Pairs on worked-out values (days since, seconds between, earlier counts) report differences of definition as the agent's errors, and spoil the accuracy figure | Built: guidance to pair raw facts and leave worked-out ones to the checker, for conditions over facts ([receivers.md](receivers.md#writing-a-checker), [design-facts.md](design-facts.md#what-an-owner-declares-per-action)) |
| Dry runs made before an action had a checker cannot be measured on facts: only a waiting proposal is checked, as of its own time, and a decided one or a past cutoff not at all | Proposed, the simplest: run the cases again, as dry runs with `as_of` and new keys, which needs no code; a check made after the decision only if that is not enough |
| The try's counts of proposals without facts and judged on a removed key were in no answer, and the split of judgements on as-of facts was not built | Built: in the API, `pgmandate try` and the web app, with as-of judgements counted apart |
| The reference checker serves one action, and a checker beside one system usually answers several | Built: it takes each action's audience. The audience was already printed by `action define`, the API and the action form. Keys per checker rather than per action: for step 2's note |
| The record proves facts signed by a key the owner set, not that the system of record said so | Built: said in the [threat model](threat-model.md#what-it-does-not-protect-against) |

## 1 December 2026: the upgrade, the try on the evaluation, and a checker

The pre-pilot upgraded to `main` at `4e4f403`, tried five draft mandates on its 14 cases, and answered whether it could run a checker. Its database had been rebuilt from a dump and the 14 decisions sent again from the run's exact inputs; 17 verdicts come from its answer key, not from a person's review.

The upgrade worked as designed: `migrate` ran while the old server served, the old server kept working on the new schema, the new server started, and a new server against an older schema refused with the advice to migrate. Each of the five drafts gave the figures the cases lead one to expect, a condition naming a field no schema declares was refused before any figures, and the note that figures rest on claims was there.

| Point | Status |
|---|---|
| `migrate` prints nothing; one line such as `schema 8 → 13`, or `already at 13`, tells the operator it did something | Built: `migrate` says `schema level 13 → 14`, `schema already at level 14`, or `schema created at level 14` ([running.md](running.md)) |
| "it is at before 13" reads oddly | Built: "it is older than 13 (no schema level recorded)" |
| `make image` labels a build `v0.1.5@4e4f403`, which reads like the release; `git describe --tags` gives `v0.1.5-2-g4e4f403` | Built: `make image` labels a build as `git describe --tags` says it, `v0.1.5-3-g4e4f403`, and a tagged commit as the tag ([running.md](running.md#building-the-image-yourself)) |
| The try counts attempts, not cases: a case run twice, as a retry or a new prompt, is two proposals, so retries inflate coverage and budget use. Count the latest attempt per case reference, with an option to count every attempt | Built: the try judges the latest attempt at each case within its window, counts the earlier attempts apart with the rejections and edits among them, and judges every attempt when asked (`every_attempt`, `-every-attempt`, a switch in the web app) ([design-try-second-round.md](design-try-second-round.md), 2) |
| No terms behind `condition_not_met`: when tuning a draft, which comparison to loosen, and when several fail together, that loosening one changes nothing | Built: per comparison, as the condition writes it, how many proposals it failed, for how many it alone stood in the way, how many could not compare it, and how many of them a person approved (section 3) |
| Records of no action show as "0" with no context: how many there were, how many considered an action the draft covers, how many a person agreed with | Built: the records, those that considered an action the draft covers, and of them those a person agreed with and rejected, latest attempts only (section 4) |
| A dry run's *would allow* and the try disagree on the budget, by design; a reader of the inbox sees every dry run "would allow" | Built: the inbox says it on every dry run a mandate would allow, with a link to try that mandate, filled in; `pgmandate proposals` and the export's usage say it too; `pgmandate try` prints what its figures rest on (section 5) |
| Which facts a checker would answer with, for each action the evaluation used | Answered, kept outside the repository: every field the candidate mandates decide on. [design-facts.md](design-facts.md#step-1-the-check-the-facts-and-the-pairs) is unchanged by it, and step 1 is now built: an action names its checker, keys and pairs, and the reference checker ([examples/checker](../examples/checker)) is where one starts |
| As of each case's cutoff: from the analytics copy, yes; from the system of record, no, since it keeps old versions only for hours to days | Built: `as_of` on a dry run's `propose`, carried in the check and echoed in the signed facts, never stale, and only ever the basis of a *would allow* |
| Copy or system of record: replays read the copy, which has had ingestion gaps and is the same source the agent read; a live checker should read the system of record at now; signed facts must say which | Built: the signed `source`, `system_of_record` or `replica`, shown beside the facts and in the export |
| Could a checker be stood up: yes, locally, a small read-only service with fixed queries over the copy, about a day once step 1's contract is fixed | Answered |

## 1 December 2026: five more, and a shorter roadmap

The pre-pilot's last points, beyond the facts review, checked against the roadmap and this file first, and a general suggestion.

| Point | Status |
|---|---|
| People as proposers, with budgets: the one real demand a demand check found was a person with production rights and a monthly limit kept by hand, not an agent. Proposals made in the web app under a person's own sign-in, mandates for a person or a group, and refusing approval of one's own proposal | Decided: not in scope. pgmandate governs an agent's writes; a person's access and limits are what admin tools and approval workflows serve, and making people proposers would make pgmandate one of those, at the cost of new identity rules for every proposal. The case is served inside the scope: the team's own admin tool registers as an agent and proposes for its users, and "requested by" (point 28) names the person and keeps them from approving their own request. Under [deliberately not](roadmap.md#deliberately-not) |
| A second person to grant a mandate, above a risk or budget the owner sets; and re-certification: a mandate due for review shows its figures since the grant, and lapses unless renewed | Roadmap: with suspending and lifting a mandate, item 3, from the menu |
| Tests a mandate carries: examples that must be allowed and examples that must wait, run at the grant and whenever the action's schema or the mandate changes | Built: examples on a mandate, judged as an execution would judge them under that mandate alone, at the grant, when they change and when an action they read changes; in the grant form, on the mandate, `grant -examples`, `pgmandate examples` and the setup file ([decisions.md](decisions.md#2026-12-07-tests-a-mandate-carries)) |
| Send back instead of reject: a verdict that returns a proposal to the agent with a note, and a `supersedes` link on the agent's next proposal | Roadmap: item 5, with the case reference, from the menu |
| One switch that stops everything: every mandate of a tenant suspended and every waiting delivery held, with one button to resume | Roadmap: with suspending and lifting a mandate, item 3, from the menu |
| The roadmap is long for one maintainer: the items that decide whether pgmandate is the right layer are attested facts (with `asOf`), the receiver kit and limits per key; most of the rest can wait for a user who needs it | Roadmap: reshaped. A [now](roadmap.md#now) list of four (those three, and tests a mandate carries); everything else is a menu. Items keep their numbers |

## 1 December 2026: a review of the try and the privilege fixes

The pre-pilot reviewed the branch with the try, the privilege fixes and [design-facts.md](design-facts.md), read only. Its verdict: ready to merge; the try shares the gate with execution and matches its design, and the privilege fixes are sound. One gap to settle before facts are built, and four smaller points.

| Point | Status |
|---|---|
| No "as of" in a check: a dry run that replays past cases needs the facts as they were at each case's cutoff, not as they are now | Roadmap: item 4, settled in [design-facts.md](design-facts.md): an optional `asOf` on a dry run's proposal, carried in the check, signed into the facts; a checker that cannot answer for the past refuses; as-of facts never stale, and never the basis of an execution |
| Where facts come from: a checker may read a replica, partly derived, rather than the system of record | Roadmap: item 4, settled in the design: a signed `source`, `system_of_record` or `replica`, shown and exported; an owner may require the system of record for live allowances (`facts_from_record`) |
| Reaching the checker: it inherits the private-network trouble receivers have | Roadmap: item 4, settled in the design: when deliveries get an ID token, an auth header or a private-host allowlist (roadmap item 11), checks get the same |
| Accuracy needs pairs: only claims paired with a fact are compared | Roadmap: item 4, settled in the design: said in the export section, with the advice to pair every field the agent claims |
| `MANDATE_LOG_FORMAT=json` logs at info while text logs at warn | Built: the premise was half right. `serve` logs from info up in both formats; only the demo logs at warn, and it ignored the JSON setting, which it now follows |

## 1 December 2026: mandates should decide on attested facts

A paper from the pre-pilot asking to reconsider point 7. A condition reads the payload, and the agent writes it, so a mandate decides on claims. Re-checking at the receiver makes the effect safe, not the decision sound. And once actions carry only ids, the narrow pattern of point 14, a condition has nothing to read but what the agent typed beside them. In the evaluation, every field the candidate mandates decided on was the agent's own claim.

The status of point 7 is changed: attested facts come first, roadmap item 4, ahead of the receivers, with a design note, [design-facts.md](design-facts.md). A check is read-only, so a checker can stand beside the system before any receiver writes, and a dry run gets facts now. One nuance: a mandate on an ids-only action is not empty without them, since the agent, the risk limit, the budget and limits per key still bound it. What it cannot bound is how much, unless the bound sits in receiver code rather than in a granted, logged mandate.

| Point | Status |
|---|---|
| The decision rests on claims, so an audit cannot tell a sound allowance from a lucky one | Roadmap: item 4, [for the dry run](roadmap.md#for-the-dry-run); the basis and its log event carry the facts' digest and the key that signed them |
| A dry run's coverage is measured on claimed facts, the figure a team decides on | Roadmap: item 4; dry runs and the try decide on the checked facts. An action may have a checker before it is connected, so the dry run has facts too. Proposals without facts (made before checks, or whose check failed) are counted apart by the try. Until then, [design-trying.md](design-trying.md#what-it-is-not) says the try's figures rest on what the agent wrote |
| Budgets and limits count proposals allowed on false facts | Roadmap: item 4; where an action pairs a payload field with a fact, a claim that disagrees holds the proposal for a person, so it never reaches a mandate's count. A budget in money reads only an attested amount ([expected by adopters](roadmap.md#expected-by-adopters)). A mandate that reads an unpaired payload field, on an action not held to facts only, still counts claims |
| Narrow, ids-only actions leave a mandate nothing to decide on | Roadmap: item 4, before the receivers' narrow pattern (item 6), so mandates on narrow actions have facts to read |
| The flow: a read-only, signed check before the mandate; facts in a declared schema, signed by the receiver; conditions over `facts.*`; an owner may require facts only; a failed check goes to a person, never to the claims; checked again at delivery, with `facts_changed` | Roadmap: item 4, settled in [design-facts.md](design-facts.md); checking again at delivery and `facts_changed` are the receiver's side, item 6 |
| Dry runs run the check too | Roadmap: item 4; a checker may stand before any receiver does |
| Claims and attested facts side by side for the reviewer, mismatches marked | Roadmap: item 4 |
| The rate of mismatches between claims and facts as a measure of the agent's accuracy, without an answer key | Roadmap: item 4, exported per action, agent and model |
| It completes "paths the agent could not verify" | Roadmap: that item stays [not yet common](roadmap.md#not-yet-common), and now points to attested facts as the half that lets a proposal through |
| Costs: a check endpoint per receiver, a state while checking, a key set per receiver, a `facts.` namespace in both evaluators, freshness, mixed actions | Roadmap: item 4, each settled in [design-facts.md](design-facts.md): a checker per action, with keys the owner registers; no new status, a check job beside it; `facts.*` in both evaluators and their tests; facts valid for a set time for a mandate, offered for a new check when a person decides later, and checked again at delivery; claim-only fields read, under facts only, where the owner names them. Every proposal of an action that declares facts is checked; an action that declares none is not. The check handler and the conformance test are item 6 |

## 1 December 2026: fitting into an existing agent setup

A second round, after the evaluation below. Four reviewers looked at how pgmandate would fit an organisation's existing setup: agent runtimes (background jobs, an advisor service, coding-agent platforms, people's own sessions), a connectors gateway that exposes tools under a person's identity, receivers in a Go backend on Kubernetes, and a platform on Google Cloud with Cloud SQL signed into by IAM only and an OpenID Connect provider. Numbers continue from the first round.

It fits background agents proposing writes to a system agents cannot write to today: the agent's own code proposes over HTTP, and the model never sees the token. It fits poorly, for now, as a governor of writes agents can already make, or of people's own sessions: agents are static tokens bound to no person, and there is no identity to carry out a write with hours later. Standing it up takes an estimated three to five days.

| # | Point | Status |
|---|---|---|
| 19 | IAM database sign-in for the application role; Cloud SQL's memberships for IAM users against the role check; migrations by a separate owner identity | Roadmap: [before an agent goes live](roadmap.md#before-an-agent-goes-live), item 11. [running.md](running.md#on-cloud-run) says what works today |
| 20 | Behind a load balancer the limit on failed tokens counted the balancer's address, so twenty bad tokens a minute from anyone locked out everyone | Built: `MANDATE_CLIENT_IP_HOPS`, the client's address that many entries from the right (`pkg/authlimit`); entries across header lines count in order, and fewer entries than proxies falls back to the connection's address. It trusts the path, so [running.md](running.md#on-cloud-run) says to close the service's own address |
| 21 | Logs nothing cloud error reporting reads; no metrics; `/healthz` only pings the database | Built: `MANDATE_LOG_FORMAT=json`, with `severity`, `message`, and on an error the type Error Reporting takes an entry by (not yet checked against a live project). Roadmap: metrics, and a health check that covers the job queue, item 11 |
| 22 | Retention: drop payloads and justifications after N days, keeping digests | Roadmap: with erasure, [before an agent goes live](roadmap.md#before-an-agent-goes-live), item 9 |
| 23 | The signing key is a raw seed anyone with access to its secret can forge deliveries with; the owner can rebuild the log | Built: [running.md](running.md#on-cloud-run) says how to keep it from everyone but the server, with a deny policy. Roadmap: a KMS signer under [expected by adopters](roadmap.md#expected-by-adopters). The owner's power over the log is admitted in the threat model, and a head kept elsewhere is the check |
| 24 | Receivers behind cloud IAM: an ID token or an auth header per connector, and an allowlist of private hosts; the delivery transport ignores proxies | Roadmap: item 11, both. Ignoring proxies is on purpose, since the receiver's address is checked at the connection made; an egress proxy the operator sets is in item 11 with that check kept |
| 25 | Upgrades without an outage when revisions overlap; the server cannot scale to zero | Built: [running.md](running.md#on-cloud-run) gives the upgrade with a short stop, and the minimum of one instance with CPU always on. Roadmap: migrations a server one version older survives, item 11 |
| 26 | Cloud Run: read `PORT`; the first tenant from a job; a recipe; the image mirrored and pinned by digest | Built: `PORT` is read on Cloud Run, and [running.md](running.md#on-cloud-run) covers the first tenant, the image, ingress, secrets and upgrading. Roadmap: the end-to-end recipe for Cloud Run and Cloud SQL, item 11, once IAM sign-in is tested |
| — | Points 7, 11 and 16 of the first round come before a first live write | Roadmap: 7 is attested facts first, item 4, and the receiver, item 6; 16's role for delivering is [before an agent goes live](roadmap.md#before-an-agent-goes-live), item 10; 11 is item 5 |
| — | An outside security review (point 16) before a first live write | Decided: wanted before a live write that matters, and kept under [Evidence](roadmap.md#evidence-alongside); it is not the author's to schedule. Until one happens, the author's own attack is written up ([privilege-attack.md](privilege-attack.md)) |
| — | Point 6, conditions with the time of the decision, before a first live write | Decided: after the pilot until a pilot's action needs it. The receiver's narrow pattern, which works out dates itself, covers the case meanwhile, and the change touches both evaluators, so it gets a design note of its own |
| 27 | Agent identity from the organisation's identity provider, not static tokens | Roadmap: [expected by adopters](roadmap.md#expected-by-adopters) |
| 28 | Who an agent acts for: "requested by", set by a trusted caller, carried in the delivery, and refused as approver | Roadmap: expected by adopters |
| 29 | A groups claim mapped to tenant roles | Roadmap: expected by adopters |
| 30 | Sessions that end with the identity provider: a default of ten hours or less, and back-channel logout | Roadmap: item 8, [before an agent goes live](roadmap.md#before-an-agent-goes-live) |
| 31 | A connectors gateway as a trusted proposer that carries writes out on signed deliveries | Roadmap: [when a team has the need](roadmap.md#when-a-team-has-the-need), with a design note first; it is not the decision endpoint under "Deliberately not", since nothing runs without a signed delivery |
| 32 | The generated Go client as a module of its own | Roadmap: expected by adopters, with the other clients |
| 33 | Callbacks or MCP Tasks instead of polling | Roadmap: already there, "waiting without polling", [expected by adopters](roadmap.md#expected-by-adopters) |
| 34 | Limits per hour or per day beside the month | Built: a mandate's "at most" within a rolling window ([design-limits-per-key.md](design-limits-per-key.md)) |
| 35 | Proposals that bundle several actions, or guidance on one per item | Built: [agents.md](agents.md#one-proposal-per-change) asks for one proposal per change. Roadmap: bundles [later, when someone needs it](roadmap.md#later-when-someone-needs-it) |
| 36 | A before-and-after view for configuration changes | Roadmap: with the reviewer's experience, [expected by adopters](roadmap.md#expected-by-adopters) |
| 37 | Environments as a field of their own | Roadmap: [later, when someone needs it](roadmap.md#later-when-someone-needs-it) |
| — | Fits well: new, consequential actions on a system agents cannot write today, carrying ids a receiver re-checks; an advisor's proposals as typed actions, one per admin call, not one generic "call any method" | Built: [agents.md](agents.md#one-proposal-per-change) says an action is one typed operation, not a way to call anything |
| — | Fits well, later: a few unattended high-risk writes by machine identities | Decided: high risk is never delegated to a mandate ([scope](scope.md)), so these wait for a person today; two approvers for high risk are on the roadmap, and agent identity from the provider (27) comes first |
| — | Fits poorly: high-volume self-scoped writes, large bodies, interactive writes a person already watches, writes already governed downstream | Decided: agreed, and within the [scope](scope.md): pgmandate is for consequential changes, where a decision is worth a row. Payloads kept for good are retention, point 22 |
| — | The estimate: three to five days to stand up, about $120 a month on Cloud Run with Cloud SQL | Decided: nothing to change; kept for the case study's figures |

## 1 December 2026: an evaluation of 14 past cases

An adopter replayed 14 past cases through `main` at `90afc3c`. A read-only agent ran in a dry run, only proposing, against actions not yet connected and two candidate mandates. Five reviewers then went through it: security and control, platform cost, reviewer workflow and evaluation, the market, and the adopter's own assessment.

The loop worked unaided: dry runs, records of no action, verdicts, and the export of every dry run. All five reviews found it not ready for production writes, for maturity, for the cost of hosting a new Postgres system, and because the real control is a receiver the adopter writes. The design was not the reason.

| # | Point | Status |
|---|---|---|
| — | Release `main` as it stands, with point 4 first, and the try in a release of its own | Decided: no releases on a schedule while the author is the only user; work goes to `main` and the pilot runs from a commit ([decisions.md](decisions.md#2026-12-01-the-pre-pilots-second-round-placed)). Point 4 is built |
| — | Nothing live was tested: every field a mandate decided on was the agent's own claim | Roadmap: facts a system attests, item 4, which make the decision rest on what the system holds, and the receiver's narrow pattern, item 6, which makes the effect safe (points 7 and 14, and the paper on attested facts above) |
| — | Against an in-house build (a proposals table, an approval page, typed receivers), pgmandate wins only on standing grants with budgets and the audit chain; at low volume, a plain admin API with a person clicking is enough | Decided: agreed, and said where pgmandate is described (point 18); it pays off when review of each case is the bottleneck |
| 1 | Review effort can't be measured: record when a person first opens a proposal, per person, and export it | Roadmap: [what an evaluation reads](roadmap.md#for-the-dry-run), item 5 |
| 2 | A case reference across attempts, on `propose` and `record_no_action`, shown with the case's earlier items and exported | Built: `case_ref`, optional, on both, and on `list_proposals`; a proposal's page lists the agent's attempts at its case and marks those a later run tried again; the export carries `caseRef` and `earlierAttempt` ([decisions.md](decisions.md#2026-12-04-a-case-reference)) |
| 3 | Narrow the export by the agent's version and a window | Roadmap: item 5 |
| 4 | A record of no action for `none` exported risk `low`, which reads as assessed | Built: it is shown, exported and logged with no risk; `low` stays in the table as its floor (`Proposal.ShownRisk`). Log events written before keep `low`, since the log only grows |
| 5 | Count refused proposals per agent, action and code, without the payload, and export them | Roadmap: item 5 |
| 6 | Conditions that compare a timestamp in the payload with the time of the decision | Roadmap: [after the pilot](roadmap.md#expected-by-adopters), needs a design note of its own, since both evaluators and their tests change |
| 7 | Claims a receiver re-checks, with a result per claim in the delivery answer, before going live; of "facts a receiver has attested" and "paths the agent could not verify", the first a precondition for a live pilot | Roadmap: attested facts first, item 4 ([design-facts.md](design-facts.md)); re-checked claims with the receiver, [before an agent goes live](roadmap.md#before-an-agent-goes-live), item 6; paths the agent could not verify stay [not yet common](roadmap.md#not-yet-common). Changed on 1 December, after the paper on attested facts (above): it first kept attested facts after the pilot, reasoning that a receiver that re-checks makes the effect safe. That holds for the effect, not for the decision, and with ids-only actions a mandate has nothing else to read. Attested facts now come first, item 4, ahead of the receivers (item 6), and the receiver still checks again when it writes, answering with a result per fact |
| 8 | Labels from a known outcome, kept apart from a person's verdict | Decided: scoring stays outside pgmandate, as the report leaned; it took about 150 lines, and pgmandate stays smaller |
| 9 | Building the image from a checkout isn't documented | Built: `make image`, in [running.md](running.md#building-the-image-yourself) |
| 10 | `-json` output, and an `apply -f` that sets up a tenant from one file | Built, the second half: `pgmandate apply -f`, with `plan` and `setup` ([design-apply-file.md](design-apply-file.md)). `-json` is on `actions` and `explain` |
| 11 | Live mode loses the evaluation: an audit verdict on what a mandate allowed, with a sampled queue; records of no action kept in live mode | Roadmap: item 5 |
| 12 | Cloud SQL and AlloyDB with IAM sign-in: a tested, documented setup | Roadmap: moved to [before an agent goes live](roadmap.md#before-an-agent-goes-live), item 11, with point 19 of the next round; needs a real instance, and probably a new dependency |
| 13 | Erasure of personal data from payloads before a live pilot about end users | Roadmap: moved to [before an agent goes live](roadmap.md#before-an-agent-goes-live) |
| 14 | Receivers: lead with the narrow pattern, a receiver that takes ids and works out every fact itself | Roadmap: the first pattern of the receiver kit, [before an agent goes live](roadmap.md#before-an-agent-goes-live) |
| 15a | Edit per field, using the owner's fields, not raw JSON | Roadmap: [after the pilot](roadmap.md#expected-by-adopters), with a reviewer who is not an engineer |
| 15b | Evidence references a reviewer can follow, from link patterns an owner sets per source | Roadmap: after the pilot; it reuses the fields' link rule |
| 15c | The chat notice may carry the owner's field values, never the agent's text | Roadmap: after the pilot |
| 15d | Verdict reasons an owner can label | Roadmap: after the pilot |
| 16 | An outside review, a stability promise, a runbook for high availability, a second maintainer; a separate role for delivering and sessions tied to the provider; a pilot run by someone else counts for more | Roadmap: the role for delivering moved to [before an agent goes live](roadmap.md#before-an-agent-goes-live), where sessions tied to the provider already were; the outside review stays under [Evidence](roadmap.md#evidence-alongside); a stability promise, a runbook, a second maintainer and a pilot run by someone else are under [later, when someone needs it](roadmap.md#later-when-someone-needs-it) |
| 17 | `landscape.md` is incomplete for late 2026 | Roadmap: [being found](roadmap.md#being-found); each source is checked before it is written in, since the scan was not verified |
| 18 | Lead with "standing, bounded grants for agent writes, tried against the record before granting"; for the dry run, export to an evaluation platform's format, or say plainly that *would allow* is its own value | Roadmap: [being found](roadmap.md#being-found), both halves: the lead, and that a dry run's own value is *would allow*; the export in an evaluation dataset's format is under [later, when someone needs it](roadmap.md#later-when-someone-needs-it) |
| — | Already on the roadmap, and confirmed: the try, limits per key, routing by case | The try is built ([design-trying.md](design-trying.md)); limits per key stay [before an agent goes live](roadmap.md#before-an-agent-goes-live); routing follows the case reference (2) |

The privilege attack ([privilege-attack.md](privilege-attack.md)) ran in the same days, and was not part of this feedback.

## 30 November 2026: what the evaluation's first plan and first run asked for

The first plan for the evaluation, and its first run against 0.1.4, asked for these. Each is in [decisions.md](decisions.md), in the entries of that date.

| Point | Status |
|---|---|
| An agent that only proposes, and is told to do nothing itself | Built (`-only-proposes`) |
| An action defined before it is connected | Built (connector `none`) |
| Times in the export: proposed, and judged | Built (`proposedAt`, `verdictAt`) |
| Every dry run in the export, whatever became of it | Built (`-all-dry-runs`) |
| Who wrote each proposal: client, model, agent version | Built |
| Why a waiting proposal waits, and what stood in each condition's way | Built (`skipped`, `waited`, `unmet`) |
| The agent's account in the export, when asked | Built (`-with-account`) |
| The payload a person would have approved on a dry run's edit | Built |
| Whether the agent is in a dry run, and only proposes, before its first proposal | Built (`list_actions`) |
| A record that the agent looked at a case and proposed nothing | Built (`record_no_action`) |
| Paths the agent could not verify | Roadmap: [not yet common](roadmap.md#not-yet-common) |
| Conditions that compare with now | Roadmap: after the pilot (1 December, point 6) |
