# A web UI that holds up in daily use

Status: built.

## Why

The overview made "what happened" one page. The rest of the web UI looks finished, but it is not yet a tool to work in every day. Each page was built with its feature, and checked by source tests, API tests and the walkthrough's questions. Nobody used it with a tenant's real volume, or looked at it for friction. A review of every page on 2 December 2026, at 1280 and 390 pixels, found the same few patterns on most pages:

- **Long lists do not scale.** The inbox's *History* shows every proposal as a tall card: 23 proposals make a page 3,800 pixels long. It has no paging and no search, and stops at 200. *Evidence* shows the newest 200 events, oldest first, so past 200 the newest are at the bottom. It has no paging, and filters only by a full subject id.
- **Ids where people think in names.** *Evidence* shows the first 8 characters of a subject. Typing them into the filter answers "invalid subject id". Mandates show a short id, and actions show their audiences in full (`pgm:<tenant>:<action>:<hash>`).
- **What matters is far down, or hard to tell apart.** Each card in an inbox list leads with the action's description, so the same headline repeats down the list. The agent's summary, which tells the cards apart, sits below it in smaller text. On a waiting proposal, *Approve* is about 1,750 pixels down, below the payload, the facts, the checks and the agent's claims.
- **Few links between things.** The overview's rows per action and per agent link nowhere, though the inbox can filter by both. A mandate does not link to what it allowed, and an agent does not link to its proposals.
- **Setup pages show everything at once.** *Agents & actions* opens on the form for a new agent. Each agent's card shows its tokens, rate limits and buttons to revoke them, all at once.
- **Small faults.** The *Filter* button sits lower than the field beside it. Times and names wrap in the overview's tables. Opening an event's details in *Evidence* makes the whole table jump. Choosing a tenant goes to the inbox, not to the overview.

This branch fixes the patterns, not each fault on its own. It keeps the look, the design tokens (`web/src/index.css`) and the six pages. It adds no concept.

## What it does

**1. One way to show a long list.** *Evidence* and the inbox's *History* show their lists the same way:
- newest first;
- one compact row each;
- a page at a time, read from where the last page ended, so new rows coming in do not move the page;
- a line that says whether there are more;
- filters kept in the address, so a link opens the list as it was meant.

*Needs you* stays oldest first, since it is a queue. It gets the same compact rows, and pages the same way: a large tenant can have hundreds waiting.

**2. Evidence that can be searched.**
- **Filters** by what happened (the kind of event, grouped as the table names them), by who (a person, an agent or pgmandate), by which proposal, agent, mandate or action, and by when.
- **Picked, not typed.** Names are not unique: two agents may share one, and so may two mandates' policy references. A picker shows each match with what tells it apart (its id's start, its actions, when it began), and the filter holds the id it resolved to. A full id pasted in still works.
- **Names before ids.** A subject shows its name, or a proposal's title. The full id is one click away, to copy.
- **Details** open as a full-width row under the event, so the columns stay where they are.
- **Server side:** `ListEvents` gains these filters and pages from a `before_seq`, newest first. `events` has two indexes today (by subject, and approvals by actor). Every index added is paid on every write to the log, so migration `0018` adds only those a filter cannot do without, each named in the migration with the filter it serves. A filter that an index already serves, or that narrows a page already read by `seq`, gets none.

**3. An inbox to work in.**
- **Rows lead with what would run, never with the agent's words.** A title and a summary are the agent's: as a headline they let it frame its own request, so "small refund" over a payload of 500 reads as small. A row leads with the action and the payload's key values, read through the owner's fields for the action ([design-reviewing.md](design-reviewing.md)). An action with no fields set leads with the action and the payload as compact JSON, cut short; never with the agent's title. The agent's summary comes under it, marked as the agent's. The risk and the agent are tags, and why it waits is one line.
- **History** can be searched by the title and the payload, in any case. `ListProposals` gains a page cursor and that search. A search over text reads every proposal in its window, so it is held to the window chosen (the last 30 days unless widened). No trigram index was added: on the large tenant a search over all its 5,000 proposals answers in about 3 ms, so one is worth its cost on every write only when a tenant's history is some hundred times larger.
- **A proposal: the decision comes early, never on its own.**
  - At the top, in one card, *What you decide*: why it waits, whether the facts were confirmed, what would run (the owner's fields and the payload, with any edit), what pgmandate found wrong, where an approval goes, and the decision.
  - From 1280 pixels the inbox fills the window like a mail client: the list and the proposal each scroll on their own, and the page does not. A proposal that stayed in view by a scroll of its own inside a scrolling page was built first and dropped: the two scrolls handed over to each other half way.
  - For a high risk proposal, the whole payload is in view before *Approve* can be pressed.
  - Below: the facts in full, the checks, and the agent's claims, marked as the agent's.
  - The proposal's history starts closed.

**4. Names and links everywhere.**
- An overview row opens the inbox, filtered to it.
- A mandate opens what it allowed: `ListProposals` gains a filter by mandate.
- An agent opens its proposals and its overview row.
- An action opens its proposals.
- A decided proposal links to the mandate that allowed it.
- Choosing a tenant opens the overview.
- Ids are shown only where they are the point: in a token, in a command to copy, or under *Technical details*.

**5. Setup that shows what you need first.**
- *Agents & actions*: each agent is one line, with:
  - its name;
  - whether it is live or in a dry run;
  - what it may do without a person;
  - when it was last seen.
  
  Its tokens, limits and buttons open on demand. A new agent starts from a button, as a new action does. An action's audiences and addresses sit under *Technical details*, each with a copy button.
- *Agents* and *Actions* are two pages: who proposes, and what can be carried out. A link kept from when they were one (`/agents#action-<key>`) opens the action on its page.
- *Mandates*: each mandate says in one sentence what it lets happen (who, what, up to which risk, under which condition), then its budget this month and how long it holds, and links to what it allowed (part 4).
- **Changing a mandate.** A mandate is never edited in place: *Change* opens the grant on its terms, and the grant replaces it. `GrantMandate` gains `replaces`: the new mandate is granted and the old one revoked in one transaction, so there is no moment with both or with neither, and each event names the other. The new one's budget counts from zero this month; the dialog says so before it is granted.
- **A grant in three steps:** what it covers (the agent and the actions), its limits (risk, budget, days and a condition, asked for on purpose), then trying it against the record and granting. While a condition is written, the fields of the chosen actions' schemas are listed, each to put in with a click, with an example; `MandateService.CheckCondition` checks it as a grant would, against those schemas, and says what is wrong as it is typed. It reads nothing from the record and writes nothing.

**6. Phone, keyboard and screen readers.**
- Every page works at 390 pixels without scrolling sideways: tables turn into stacked rows.
- Lists work by keyboard, as *Needs you* does today.
- Focus can be seen everywhere.
- Text and colours meet WCAG AA contrast.

**Found on the way.** On the large tenant the overview's list of what needs attention ran to 250 items, about 28,000 pixels. It shows the first eight, the stuck first, then the newest, with the rest a click away; the stuck come first in the server's query too, so a list it cuts short keeps them. A decided proposal names the mandate that allowed it by its policy reference and links to everything that mandate allowed.

**Decided with a review panel.** Once it was built, three reviewers looked again, each from one side: product and operations, UI and UX (against the ui-ux-pro-max rules), and the patterns other apps use (21st.dev's catalog and review). They decided:

- **Stuck means a person can and must act:** every delivery whose outcome is unknown, and one never sent while it may still be sent again. One never sent past that is final, as a refusal is: nothing was done, and the agent is told it may propose it again. The rule is said once, in SQL (`mandate.delivery_needs_person`, migration `0018`), and read by the overview, the inbox and the alert, which counted every delivery never sent in the last day before, most of them nobody's to act on.
- **No new state for a delivery.** Closing one never sent past its deadline as settled would record that a person resolved what was never uncertain. If a team asks, an acknowledgement with a note goes in the log, without a delivery state.
- **The overview says what to do next:** *For you to follow up* (settle, send again), grouped by what to do and the receiver, and *Went wrong, nothing left to do here*, one line per kind, action and receiver, however many proposals one outage left behind, each linking to them. Both are counted in SQL, without a limit. A check of facts on a proposal that still waits is the inbox's, and is not counted twice.
- **The inbox has a third view, *Follow up*:** the deliveries to settle or send again, oldest first. A proposal with one opens on *What you do now*, with the delivery id the receiving system keys its records on, and settling asks once more, since it is final.
- **Dead ends closed in words or a link:** a revoked agent's proposals are marked; a wait card says what to do next, and one no mandate allows offers an owner the grant, filled in; the checker's answer and what disagrees are in the decision card, each value as written; *Where it goes* says what became of the delivery; a confirmation says what revoking or removing does.
- **No bulk actions here.** A bulk *Send again*, per receiver, needs a write of its own with one event per proposal; it is on the roadmap for when a team meets an outage, and does not jump the order agreed for the next branches. A bulk settle would record checks nobody made, and is not planned.

## What it does not do

- A new look, a dark theme, charts, or new pages.
- Saved searches, or exports beyond the two *Evidence* has.
- Changes to the command line. Its agent ids are a separate fault.
- The stand-in checker: that is the next branch.

## How it is built

- **The design system stays.** We build on our own components (`web/src/components/ui`: Radix, Tailwind and our tokens). Code from elsewhere comes in only under a licence that fits Apache-2.0 (MIT or Apache), with its source noted.
- **The checks are ones anyone can run:** WCAG AA contrast and keyboard use, every page at 390 pixels without scrolling sideways, and the screenshot review below. Any tool that runs them will do. This branch uses a design-rules checklist and a hosted UI review; a hosted review sends the code it reviews to an outside service, which is acceptable for this public repository and for nothing private.
- **Browser tests in CI** (Playwright, against the server and Postgres) for the lists and the decision panel only: paging, filters in the address, keyboard use, and that a high risk payload is in view before *Approve* can be pressed. The other web tests stay source tests; those that pin markup which changes are rewritten. The API gains tests for paging that stays stable while rows arrive, for each filter, and for a name shared by two agents.

## How it is measured

- **A large tenant to try it on:** `make demo-large` (`pgmandate demo -large`) seeds one tenant through the agent contract over HTTP and the kernel's services, with a receiver and a checker beside them, in about three minutes:
  - 5,000 proposals from four agents over eight actions, two of the agents sharing a name;
  - about 20,000 events;
  - every outcome the record can hold: allowed, approved, edited, rejected, waiting in every family, expired, withdrawn, dry runs, deliveries done, refused, never sent and unknown, checks attested, refused and disagreeing.
- **Screenshots of every page** at 390, 1024 and 1440 pixels, taken by a script (`web/scripts/shoot.mjs`), which also says when a page scrolls sideways, and reviewed before the branch is called done. They are not checked in.
- **The walkthrough's watching part, on the large tenant:**
  - each answer found in one place, as today;
  - a given event found in *Evidence*, by filters, within a minute;
  - a given proposal found in *History* the same way.

  The large tenant is seeded in real time, with no backdating, so all of it lands within minutes: the 7 and 30 day windows and the filter by time show the same there. Only the filters without time are measured on it; the filter by time is held by the API tests.
- **A review with fresh eyes:** the design-rules checklist, the hosted review and a separate review of the screenshots. What they find is fixed, or named in the PR.

## Time box

Ten working days from the start. It is the last new scope on taking pgmandate into use ([decisions.md](decisions.md)); after it come the stand-in checker, `apply -f` and limits per key. Parts 1, 2, 3 and 6, the browser tests and the large tenant are the branch. If the time runs short, the rest is cut in this order and noted in [feedback.md](feedback.md), not carried on:

1. Part 5, setup that shows what you need first.
2. The search in *History* (the filters stay).
3. Of part 4, the links from an agent and from an action (the links from the overview and from a mandate stay).
