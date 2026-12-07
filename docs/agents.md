# Agents

How an agent connects, what it is told, and what whoever runs it should know. The front page is the [README](../README.md); the terms are in [scope.md](scope.md#the-terms).

## Connecting an agent

An agent needs the MCP address and its token, which is shown once when it is issued (in the UI under *Agents*, or by `pgmandate agent create`). In Claude Code:

```sh
claude mcp add --transport http pgmandate http://127.0.0.1:8585/mcp --header "Authorization: Bearer mnd_..."
```

Any other MCP client takes the same in its configuration:

```json
{ "mcpServers": { "pgmandate": { "type": "http", "url": "http://127.0.0.1:8585/mcp",
    "headers": { "Authorization": "Bearer mnd_..." } } } }
```

The server tells the agent how to work with it. In short: call `list_actions`, then `propose` with an `idempotency_key` made from its run and step and a `rationale`, its account for the person who decides of what it found and why this action follows, with `evidence` the person can check (where it looked, an id to find it again, what it showed). The answer is `{"created", "repeat"?, "accountIgnored"?, "proposal": {…}}`, and the proposal's `outcome` and `next` say whether it was allowed, carried out, or waits for a person and why. This justification is kept with the proposal as written, shown in the inbox as the agent's claim, and named in the log by digest. A mandate never reads it. Each answer is both text for a model and structured content for code, and an error carries a code (`invalid_argument`, `conflict`, `permission_denied`, `not_found`, `rate_limited`, `unauthenticated`, `canceled`, `internal`). After `internal` or `canceled` a proposal may have been stored: the same call under the same key returns it.

### What a proposal waits for

A waiting proposal says why it waits as a code in `skipped`, for code that branches on it: what the last execution attempt recorded, or what rules out executing it. Its `outcome` says the same in a sentence. People read each code in one of five families, with the same sentence in the inbox, the command line and chat notifications ([model.md](model.md#what-happens-to-a-proposal)); the people's API returns the family in `skip_family` and the sentence in `skip_text`.

| Code | Why it waits |
|---|---|
| `no_mandate` | None of the agent's mandates covers the action |
| `risk_above_mandate` | A mandate covers the action, but not at this risk; a high-risk proposal always waits |
| `budget_spent` | The mandate's budget for the period is used up |
| `limit_reached` | Every mandate that would allow it has allowed as many as it may within one of its rolling windows (`atMost`); it clears as the window moves |
| `key_limit_reached` | As many of the action as it allows without a person were already carried out for this proposal's key, such as its customer, within the action's window, whoever allowed them. Not the agent's to fix: do not propose the same thing again for the same key |
| `key_missing` | The action caps what is carried out per key, and this proposal has no key: it was made before the action named its key field |
| `condition_not_met` | The mandates cover it, but the payload fails their conditions; `get_proposal` names what stood in the way in `unmet` |
| `flagged` | Its text matches a known attempt to steer a model |
| `action_not_executable` | The action may never be carried out under a mandate, or nothing is set up to carry it out |
| `action_not_connected` | The action is not connected to any system yet: a proposal made before it was disconnected, which a person can only reject |
| `action_changed` | The action's risk was raised after the agent proposed |
| `payload_invalid` | The payload no longer fits the action's schema, which changed after the agent proposed |
| `agent_revoked` | The agent's access was revoked |
| `action_failed` | The action itself failed when it was carried out |
| `execution_failed` | Carrying it out kept failing before the action ran |
| `action_removed` | The action is no longer registered; a person can only reject it |
| `facts_missing` | The action names a checker, and no facts were attested for this payload: the check failed, was refused, or did not answer in time |
| `facts_stale` | The facts are older than the action lets them hold for a mandate |
| `facts_key_removed` | The facts were signed by a key the action no longer trusts |
| `facts_mismatch` | A claim in the payload differs from the fact the system holds. Which claim is not said: check your facts before you propose again |
| `facts_not_from_record` | The action is allowed without a person only on facts from the system of record, and these came from a copy |
| `condition_reads_claims` | The action is decided on facts only, and the mandates that would allow it read the payload: granted before the action was held to facts, they are passed over |
| `refused_<code>` | The database refused it on its own rules, such as a mandate revoked at the same moment; the database's error code follows, as in `refused_permission_denied` |

Codes may be added in a later version: treat one you do not know as "waits for a person".

**Limits.** Beside a mandate's budget for the month, two limits leave a proposal for a person ([design-limits-per-key.md](design-limits-per-key.md)), and `list_actions` says both. An action's `keyField` names the payload field that says whom or what a proposal is for, such as `customer_id`; when the action caps how many are carried out for one key without a person, `perKeyCount` and `perKeyWindowSeconds` say how many within how long, and its `autonomy` says the cap in words. A mandate's `atMost` lists its bounds within rolling windows, such as `20 in 1h`, beside its budget. What an agent does about each reason:

- **`key_limit_reached` is not the agent's to fix.** Enough was carried out for that key within the window, by this agent, another, or a person's approval, and a person decides this one. The agent does not propose the same thing again for the same key, under a new idempotency key or in another payload. It is told the reason and never when the window has room: that would say when something was last carried out for the key, by anyone.
- **`limit_reached` clears as the mandate's window moves.** The proposal that waits stays with the person; a later proposal is allowed again once the window has room. A mandate every agent shares counts their executions too, and the outcome says so.
- **`key_missing` only meets proposals made before the action named its key field.** A proposal made after carries its key, since the action's schema requires the field.

**Waiting.** `propose` answers within about two seconds, with the decision when a mandate made one in that time. `get_proposal` with `wait_seconds` (`waitSeconds` over HTTP, at most 50) waits for what comes next, so an agent reads once where it would read in a loop:

- **A call that starts before it is known why the proposal waits ends when that is known:** an execution was tried and recorded its reason, or, for a proposal no mandate could allow, the check of its facts ended. This is the wait after a `propose` that answered while `facts` said `checking`. It ends at a decision too, and when the wait is up.
- **A call that starts after that waits for a decision** and its delivery, or until the wait is up.
- **A dry run is never decided,** so a call for one waits only for its answer, `would_allow` or the reason a person would have decided it, and answers at once when it has it.
- A proposal past its deadline answers at once: nobody can decide it any more.

**Facts.** An action may name a checker: a read-only service beside the system that holds the data, which pgmandate asks for the facts behind every proposal before a mandate decides ([design-facts.md](design-facts.md)). A proposal of such an action says in `facts` whether its facts are `checking`, `attested` or `failed`; a refusal by the checker reads as `failed`. A mandate's condition may read the facts (`facts.amount_paid <= 50`), and `unmet` names such a term when it does not hold, never the value the system holds. The agent never reads the facts, the checker's reasons, or which claim disagreed. A dry run that replays a past case gives the case's cutoff as `as_of` (RFC 3339 over MCP, a timestamp over HTTP), so the facts are the ones of that time; a live proposal with `as_of` is refused, and so is a time after now. `as_of` is part of what the key names: the same key with another time, or without one, is a conflict.

The same contract is served as JSON over HTTP, for an agent or a script that does not speak MCP. It is defined in [proto/mandate/agent/v1/agent.proto](../proto/mandate/agent/v1/agent.proto). Payloads, results and refusals travel as JSON text (`payloadJson`), so every digit of a number is kept; over MCP they are objects. A payload object sent over HTTP as `payload`, as over MCP, is not read, and the answer says the field is `payloadJson`. Errors use the Connect codes, with `already_exists` for a key used for another request, `failed_precondition` for withdrawing what no longer waits, and `resource_exhausted` with the seconds to wait. Only an agent's token opens it: a person's session is refused.

```sh
curl -s http://127.0.0.1:8585/mandate.agent.v1.AgentService/Propose \
  -H "Authorization: Bearer mnd_..." -H "Content-Type: application/json" \
  -d '{"action":"tickets.create","title":"Printer jams","idempotencyKey":"run-7:1","runId":"run-7",
       "rationale":"Three reports from floor 3.","payloadJson":"{\"subject\":\"Printer jams\"}"}'
```

For whoever runs the agent:

- **Give each run a run id**, in the prompt or the task: 1 to 100 letters, digits and `. _ : -`. Keys are made from it, and a run that reuses one gets the earlier run's answers. An agent given none takes `suggestedRunId` from `list_actions`.
- **Name the case when there is one**, with `case_ref`: the request the proposal answers, such as the id of the ticket, order or incident it is about, in the run id's form, such as `ticket:48211`. A case is one request, not a ticket's whole life: a later run's attempt at it sets aside what earlier runs proposed for it, whatever the action, since a different action is often the correction. When a ticket brings a new request, such as the customer's next message, name that as a case of its own, such as `ticket:48211:2`. It is optional, on `propose` and `record_no_action`, and part of what the key names: the same key with another case, or without the case it was made with, is a conflict (save a retry that names a case of a proposal made without one, [Doing it once](#doing-it-once)). Give a run id with it: an attempt is what one run made for the case, and proposals without a run id are each an attempt of their own. The inbox lists the agent's attempts at a case on each of them and marks those tried again later, `list_proposals` finds the agent's own by case, the export carries it (`caseRef`, with `earlierAttempt` and `latestAttempt`), and a try of a draft mandate judges only the latest attempt at each case unless asked for every attempt, so a replay of the same cases counts once. A case is the agent's own: another agent's attempts at the same id are not among its attempts. It is kept as written, logged only by digest, and never read by a mandate.
- **Allow tool calls at least five seconds.** `propose` waits up to two seconds for a mandate's decision, and `get_proposal` waits as long as it is asked to, up to 50 seconds ([Waiting](#what-a-proposal-waits-for)); some clients give up sooner by default.
- An agent's calls are limited to five a second per token, over MCP and HTTP together, with bursts of thirty, in each server instance; its proposals to 30 a minute and 300 an hour unless an owner sets other limits, which the database holds across instances. An agent sees its limits in `list_actions`, and whether it is in dry run and only proposes (`dryRun`, `onlyProposes`), and a refusal says when to try again.
- **Withdrawing.** An agent can take back its own waiting proposal with `withdraw_proposal`, as when it proposes a corrected version; a person then never approves both.
- **Notifications.** An owner can have a Slack or Discord channel told when a proposal waits for a person (in the UI under *People*, or `pgmandate notify set`). The message names the action, its risk, the agent and why it waits, and links to the inbox; nothing the agent wrote goes to the channel.

To try an action without an agent, propose from the command line, over MCP like any client:

```sh
go run ./cmd/pgmandate propose -token mnd_... -action tickets.create -title "Printer jams" -rationale "Three reports from floor 3." -payload '{"subject":"Printer jams"}'
```

It prints the answer and the run and key it used; the same `-run` and `-key` again is a repeat.

## A dry run first

A new agent starts in a **dry run**, unless it is created live (*Live from the start* in the UI, `-mode live` on the command line). That is how a team starts before it takes the agent's credential away:

- The agent keeps its own credential and goes on acting with it. It proposes what it is about to do, and every answer says `dryRun: true`. The answer that made the proposal tells it to do it itself, once; a repeat or a later read never asks it to act again.
- **An agent that only proposes**, as in an evaluation that replays past cases, is set so by an owner (`-only-proposes`, or *Only propose* in the UI). Its answers say that nothing is carried out, by pgmandate or by it, and that nothing more is to be done. Only what it is told changes; its proposals are dry runs like any other.
- **An action not connected yet** (connector `none`) is listed with `autonomy` saying so. Only an agent in dry run may propose it; a live agent's proposal of it is refused. Its dry runs are judged by the mandates as any other.
- pgmandate records what a mandate would have allowed (*would allow*, with the basis) and what would have waited for a person. Nothing of a dry run is ever carried out: the database refuses to approve, execute or deliver one, to count it in a budget, or to let it open an embedded host's table. A waiting dry run sends no chat notice. A person records what they would have done with it (`verdict`: approve, edit or reject, and a `reason` for an edit or a rejection), or dismisses it; a dry run a mandate would have allowed may get a verdict too. The agent reads both, as data: they never ask it to act again.
- **A decision not to act.** When an agent looks at a case and proposes nothing, it says so with `record_no_action`: the action it considered, or `none` when none fits, a reason (`no_change_needed`, `already_done`, `no_action_fits`, `needs_info`, `against_policy` or `other`), its rationale and evidence, under the key it would have proposed under. In a dry run it is kept for a person, who says whether not acting was right or what the agent should have proposed (`expectedAction`); it is never carried out and never expires. A live agent has the same tool and is answered `recorded: false`, without an error: in live use nobody reviews such records. It counts against the agent's limits like a proposal, so an evaluation may need higher ones.
- The inbox keeps waiting dry runs in a tab of their own, out of the queue a person works, and the log tags each of their events with `dryRun: true`. The decisions export leaves them out unless asked for: `export -dry-runs` holds those a mandate would have allowed or a person gave a verdict on, and `-all-dry-runs` every dry run, whatever became of it, each marked `dryRun`, with the verdict, the payload a person would have approved on an edit, and who wrote it. `-with-account` adds the agent's rationale and evidence, and `-no-actions` the records of no action among those dry runs, with an empty `action` and the one considered in `consideredAction`. [design-reviewing.md](design-reviewing.md#in-the-log-and-to-the-agent) lists every field.
- An owner makes the agent live (`pgmandate agent mode -mode live`, or *Make live* in the UI) once the record shows what the mandates would do. Proposals made before keep what they were.

## One proposal per change

A proposal is one action with one payload, decided as a whole. An agent with several changes in mind, such as a set of configuration changes, proposes each as its own proposal, each with its own key. A person then approves one and rejects another, a mandate allows the low-risk ones and leaves the rest, and each receiver call can be refused or repeated on its own. A change that only makes sense with another belongs in one action whose receiver carries out both, not in two proposals that must both be approved.

An action is one typed operation, with a schema of its own, such as one per admin call. A generic action that calls any method gives a person, a mandate and a receiver nothing to judge but a method name in a payload.

## Doing it once

Agents repeat themselves: a tool call times out and is sent again, or a model is not sure a step went through. Each hop has one name for the work, so a repeat is recognised and nothing is done twice.

| Hop | Name | What a repeat gets |
|---|---|---|
| Agent to pgmandate | `idempotency_key`, required on every `propose`, unique per agent | The first proposal, as it stands now: waiting, decided, delivered, with its result. `created` is false |
| Proposal to decision | The proposal's id | A proposal is decided once. A second approval, rejection or execution is refused |
| pgmandate to receiver | `deliveryId`, one per proposal, the same on every attempt | The receiver's first answer, if the receiver remembers the id |

- **No key, no proposal.** The table refuses a proposal without one, not only the service. A key is 1 to 200 printable ASCII characters without spaces, such as `run-9:step-3`.
- **The key names one request.** The same key with another action, payload, `as_of` or `case_ref` is refused, with one exception: a request that names a case gets back a proposal made under its key without one, as a server older than case references stores it during a deploy, and that proposal keeps no case. Otherwise it is refused, so a reused key cannot quietly return an old answer to a new question. What was asked for is kept as a hash, so the repeat is still recognised after a person has edited the proposal, and after the action has changed or been removed.
- **Keys are the agent's to choose, and used once per agent, ever.** Its host should give each run a run id to make them from; `list_actions` offers `suggestedRunId` to an agent given none. Make them from the work, such as the run id and the step, and reuse them only for a retry of the same request. A key that comes back next week, such as `weekly-report`, returns last week's proposal: the answer then says `repeat: true` and that nothing new was done. An agent that makes up a new key for a retry has made a new request, and pgmandate cannot tell; the budget and the person are what is left then.
- **The receiver must remember delivery ids durably.** Use the id as the idempotency key of whatever you call next, or store it in the same transaction as the work. [examples/webhook](../examples/webhook) keeps them in memory, which is enough for a demonstration and not for a restart.
