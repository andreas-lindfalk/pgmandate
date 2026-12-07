# Trying a mandate before it is granted

Status: the try is built, and so is its second round ([design-try-second-round.md](design-try-second-round.md)): the latest attempt at each case, the comparisons that stood in the way, and the records of no action in context. Suspending and lifting a mandate wait behind facts a system attests (roadmap item 4); shadow is on the roadmap's menu.

The roadmap's third item for the dry run ([roadmap.md](roadmap.md#for-the-dry-run)). A person about to grant a mandate sees what it would have done to the proposals already made, and how that compares with what people decided, or said they would have. Nothing is granted and nothing is written.

The second half settles a mandate's states, which the roadmap puts in the same note. They are settled here, and built in the order at the end.

## What is tried

**A draft** has the terms of a grant that decide something: the agent (one, or every agent of the tenant), the actions (keys, prefixes or `*`), the risk limit (low or medium), the budget (a count a month) and an optional condition. It is checked as a grant is, the condition against the schemas of the actions it covers included, so a draft that would be refused is refused here too. The policy reference and the number of days decide nothing, and a draft has neither.

**The record** is every proposal in the tenant:
- made by the agent the draft names, or by any agent of the tenant, one revoked since included, since the question is about the rule and not about the agent today (a draft that names a revoked agent is refused, as its grant would be);
- of an action the draft covers;
- of the kind *action*, whatever became of it: waiting, decided, executed, withdrawn, expired, or a dry run of any status;
- optionally only those proposed in a window, `since` and `until`. Without one, the whole record;
- the latest attempt at each case the agent named, within the window: a proposal the agent made a later attempt at the same case after, in another run, is counted apart as an earlier attempt, unless every attempt is asked for ([design-try-second-round.md](design-try-second-round.md), 2).

The rest are not part of the answer. Records of no action are counted apart (below).

## How each proposal is judged

As an execution would judge it had the draft been granted when the proposal was made, and been the only mandate. The steps, in order, each with the code an execution uses:

| Step | Leaves it to a person with | Where it is decided |
|---|---|---|
| The action as it is now: still defined, may be executed, connected (unless a dry run), the payload fits its schema, its risk not raised above the proposal's; nothing flagged, risk below high | `action_not_executable`, `action_not_connected`, `payload_invalid`, `action_changed`, `flagged`, `risk_above_mandate` | the gate `Proposals.Execute` runs before it asks the mandates, taken out into one function both call |
| The draft covers the action at the proposal's risk | `risk_above_mandate` | `mandate.covers`, `mandate.risk_rank` |
| The condition holds for the payload as proposed | `condition_not_met` | `mandate.condition_holds`, the evaluation the execution trigger has the last word with |
| Room in the budget | `budget_spent` | a count per UTC calendar month, `mandates.Period`, in the order the proposals were made |
| Room within each "at most" of the draft | `limit_reached` | what the draft would have allowed within the window, by when each proposal was made |
| Room under the action's cap per key, as the action is now | `key_missing`, `key_limit_reached` | for the proposal's key: what the draft would have allowed, by when each was made, and what the draft leaves that a person in fact approved, by when it was decided and under the key approved ([design-limits-per-key.md](design-limits-per-key.md)) |

The reasons are the skip reasons an execution writes, so the answer reads as the inbox does.

Three choices follow from "as if granted then":
- **The order made is `created_at`, then the id.** Two proposals made in the same microsecond are ordered by their ids, which are random, so where one place is left in a month's budget the try may give it to the other of the two than an execution did. The two would have run as two jobs, in no fixed order either.
- **Every proposal counts against the budget, dry runs included,** as though it had been live. Today a dry run spends nothing, so many can each show *would allow* against the last place in a budget. The try does not repeat that.
- **The payload as proposed,** never one a person edited: the mandate would have acted before any person saw it.

The action is taken as it is now, not as it was. An action's earlier definitions are in the log by digest, not as rows, and the grant being considered would meet the action as it is now.

## What a person had to say

Each proposal judged is matched to the person's view of it: the verdict, *approve*, *edit* or *reject*, written by a live decision or recorded on a dry run; or none, when nobody gave one (it waited, expired, was withdrawn, set aside without a verdict, or a mandate decided it).

For an edit, the try also asks whether the draft would have allowed the payload the person approved: the payload decided on a live edit, the payload kept on a dry run's edit when the person gave one. It is judged as an approval with that edit would be: at the risk the action assesses for it, if that is higher than the proposal's, through the same gate and the draft's risk limit, and with the condition the database evaluates on it. The budget is left aside, since the edit takes the proposal's place. With no payload kept, it is not known.

## The answer

- **How many** proposals were judged; how many the draft would have **allowed**; how many it would have **left to a person**, by reason.
- **Against the people**, a table: allowed or left, by verdict (approve, edit, reject, none).
- **Allowed, and a person rejected or edited:** the count, and the proposals, newest first, each with its verdict, reason and, for an edit, whether the payload the person approved would also have been allowed. This is the number a rule is judged by: what it would have let through that a person would not have.
- **Left to a person, and a person approved unedited:** the count by reason, and the proposals. This is what the rule leaves to people that they pass anyway: where it could be wider.
- **Proposals the agent should have made:** records of no action, by an agent the draft names, that a person rejected naming an expected action the draft covers. No rule can allow what was never proposed, so these are only counted, beside the rest, to say what the figures above cannot see. Beside them, the records of no action in all, those that considered an action the draft covers, and of those, how many a person agreed with and rejected.
- **What stood in the way of the condition:** per comparison, how many proposals it failed, for how many it alone stood in the way, how many could not compare it, and how many of them a person approved.
- **Earlier attempts:** how many were set aside, and how many of them a person rejected or edited.

Each list holds at most 200 proposals, and says how many it left out. The counts are always whole.

## What it is not

- **Not what would have happened.** An agent that acts under a mandate may propose differently; a mandate already granted might have allowed a proposal first; the action has changed since. The try answers one question: what this draft, alone, would have said to these proposals.
- **Not proof that a rule is right.** An approval is not evidence that a proposal was correct. Rejections and edits are the signal; an approval only shows that nobody objected.
- **Not a measure on facts.** A condition reads the payload as the agent wrote it, so the try's figures rest on the agent's claims: a rule that allows a claimed amount of 40 allows it whatever the order holds. For an action with a checker ([design-facts.md](design-facts.md)), a claim paired with a fact is judged against the facts a mandate deciding at the time had: the check its basis cited, for a proposal a mandate allowed, and otherwise its first completed check, the one a queued execution follows. Freshness is not measured, since a past proposal is not judged against today; so a proposal whose execution ran after its facts went stale, or that a host without a queue checked again before executing, may be judged otherwise than it was. A claim that disagrees is left with `facts_mismatch`, a proposal without facts with `facts_missing` and counted apart (`WithoutFacts`), facts signed by a key removed since are judged and counted apart (`FactsKeyRemoved`), and an edit's answer is unknown, since the payload a person approved was never checked. A draft may read `facts.*`, over the facts of that same check, and one that reads a claim on an action held to facts only is refused, as a grant is. The web app says what the figures rest on under every result, and the command line after its figures; the API gives the counts. All three give the counts of proposals without facts, judged on a removed key, and judged on facts as of a time the agent chose.
- **Not a record.** A try writes nothing and is not logged. The grant that follows it is.

## Who, and how

- **Any person of the tenant** may try a draft: it reads only what they can already read in the inbox. Agents cannot.
- **The service** checks the draft and reads the record in one read-only transaction at `REPEATABLE READ`, so the check and the pages it reads are one snapshot, in pages of 1,000 in the order proposed. Nothing is held in memory but the counts, the lists and one page. The database answers the coverage, risk and condition of each proposal in the query that reads the page; the service runs the gate and counts the budget.
- **Bounded.** A try holds a connection and a snapshot while it reads, so one runs at a time per tenant, and at once on a server no more than a quarter of the database pool's connections, at least one and at most four; another is told to try again in a moment. One that takes longer than 75 seconds, under the server's write timeout, is ended, with a message to narrow it to one agent or a window. Building the index on a large table blocks writes to proposals while it is built, once, at the upgrade.
- **The API:** `MandateService.TryMandate`, with the draft and the window, answering the figures and the lists.
- **The command line:** `pgmandate try -tenant ID -as EMAIL [-agent ID] -actions a.b,c.* [-max-risk low|medium] -budget N [-condition CEL] [-at-most 20/1h] [-since DATE] [-until DATE] [-every-attempt] [-limit N] [-json]`, the grant's flags without the policy, the days and the department, which it refuses. `-limit` caps each list it prints; `-every-attempt` judges an earlier attempt at a case too.
- **The web app:** the grant form gets *Try against the record*, and a reviewer, who grants nothing, gets *Try a mandate* with the same terms and no grant. It shows the figures and the two lists, each proposal linked to its page, and the grant stays one button further. A result is shown only for the terms it was tried with.
- **One migration, an index** (`0009`): the tenant's proposals in the order made, so a page is a range of the index. Without it, each page of a draft for every agent scanned and sorted all the tenant's proposals: on 100,000 of them, about half a second a page and fifty seconds for the whole record, against about a hundredth of a second a page with it. The functions it calls exist and the application role may call them.

## Tests

- **The rules, case by case:** each reason above, the person's view in each form, an edit's payload allowed and not, the window, an agent revoked since, the budget filling up within a month and starting again in the next, a dry run counted against it, records of no action counted only when a person named an action the draft covers, the lists' limit, and another tenant's proposals never read.
- **Against real executions (differential).** From a seed: actions with schemas, risks and `may_execute` in different settings, live proposals with generated payloads, flags and risks, and a draft with a generated condition. The draft is tried; then it is granted as a mandate in a tenant with no other, and each proposal is executed in the order made. The set the try allows must be the set executed, and each proposal left must carry the skip reason the execution recorded. A second run does the same for dry runs, with a budget large enough that it never fills: what the try allows must be what became *would allow*.
- The API, the command line and the web app, as for other features.

## A mandate's states

Today a mandate is granted, holds until its end, and may be revoked, finally. The roadmap asks for more: a draft that is tried, a mandate *in shadow*, one in force, suspended and lifted again, and ended.

- **A draft** is not stored. A try is the draft: the form keeps its terms until the person grants it or leaves. A stored draft would be a second kind of row that decides nothing.
- **In shadow** is a mandate granted to watch, not to act: it never allows anything, and its figures are a try of its terms over the proposals made since it was granted. It needs no change to the execution, since the try already judges every proposal as an execution would. Bringing it into force is granting the same terms, which ends the shadow in the same transaction, and the log links the two. A row is never changed from shadow to in force, so a basis can never cite a mandate that was a shadow when it was cited.
- **In force** is a mandate as it is today.
- **Suspended** is a mandate a person has stopped without ending it. It allows nothing until a person lifts it; both are logged, with a note. The database holds it: `mandate.basis_holds` refuses a suspended mandate, so an execution under way when a suspension commits is refused, as for a revocation. A suspended mandate may still be revoked, and a revoked one is never lifted. A suspension sends everything to people; it never refuses a proposal. It is what [a mandate that stops itself](roadmap.md#not-yet-common) will set, later, on its own triggers.
- **Ended** is revoked, or past its end, as today. Both are final.

Suspending and lifting change a mandate row, which the database today lets change only once, to revoke it. A migration (the next free number; `0009` to `0012` are taken) adds `suspended_at`, `suspended_by` and a note, replaces `mandates_guard` so that these columns, and the revocation, are the only ones that ever change, and replaces `basis_holds`. Shadow adds a column `shadow` and the link from a grant to the shadow it ends; a shadow is never cited by a basis, which `basis_holds` checks too.

## Order of building

1. **The try,** as above, with its index.
2. **Suspend and lift,** with a migration: small, and the step toward a mandate that stops itself. It waits behind facts a system attests (roadmap item 4), which a dry run needs first.
3. **Shadow,** when it is the most useful next thing. Until then, a person who wants a shadow's figures tries the draft again with `-since` the day they first tried it.

## Not in this note

- What stood in the way of a condition, per proposal with its values, as the inbox shows for one waiting: the try counts the comparisons, and the proposal's page has the values.
- Trying several drafts at once, or a draft together with the mandates already granted.
- Figures per agent, model and version.
