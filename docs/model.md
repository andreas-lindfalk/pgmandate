# How pgmandate works, on one page

**Where you end up:** your agent acts without a person, within limits you set, on facts your systems confirm. Everything else waits for a person.

You get there a step at a time. On the first day a person decides everything; the last step, facts, is optional. This page is the model; [the quickstart](quickstart.md) is the quickest way to try it, and [scope.md](scope.md) the long description.

## Four nouns

- **An agent** proposes. It holds no credential for your systems, only a token for pgmandate. A new agent starts in *dry run*: what it proposes is recorded and never carried out, until an owner makes it live.
- **An action** is what an agent may ask to have done, such as `refunds.issue`: a payload schema, a risk (low, medium or high), and where a decision is delivered, to a *receiver* next to your system that holds the credential and does the write. An action may run without a person only if its owner says so, and its owner may cap how many run without a person for one *key*, such as one customer.
- **A mandate** is a person's standing permission: this agent (or every agent) may have these actions carried out without a person, up to this risk, at most so many times a month, until this date, citing this section of your policy, and optionally only when a *condition* holds.
- **The inbox** is where a person decides what no mandate allows: approve, with an edit if needed, or reject.

What moves between them is a **proposal**: one request, with the agent's reasons, which pgmandate shows as the agent's claim, never as fact. Every step is written to a **log** that can be checked without the server.

## What happens to a proposal

In this order, the same in the service and in the database:

1. **Is the action one that may run without a person?** It must be defined, connected, allowed to run without a person, not high risk, and the payload must fit its schema and carry nothing that tries to steer a model.
2. **Are the facts confirmed?** Only for an action with a checker: the checker signs what your system holds, fresh, and every claim paired with a fact agrees with it.
3. **Does a mandate allow it?** One of the agent's mandates covers the action, at its risk, and its condition holds.
4. **Is there room left?** The mandate has executions left this month. If it also says "at most 20 in an hour", fewer than 20 ran under it in the last hour. And if the action caps how many run for one key, such as one refund per customer in 90 days, fewer than that were carried out for this proposal's customer in the last 90 days, whoever allowed them.

All four yes: it is carried out at once, and the decision names the mandate. Any no: it waits in the inbox, and says why, in one of five families:

| Family | Said as | Codes |
|---|---|---|
| A person decides | A person always decides this action. | `action_not_executable`, `key_missing` |
| Changed, failed or flagged | It changed, failed or looks wrong. | `flagged`, `action_changed`, `payload_invalid`, `action_removed`, `action_not_connected`, `agent_revoked`, `action_failed`, `execution_failed`, `refused_*` |
| Facts not confirmed | The facts were not confirmed. | `facts_missing`, `facts_stale`, `facts_key_removed`, `facts_mismatch`, `facts_not_from_record` |
| No mandate allows it | No mandate allows it. | `no_mandate`, `risk_above_mandate`, `condition_not_met`, `condition_reads_claims` |
| Limit reached | It would run, and a limit is reached: the month's budget, a window, or the cap for its key. | `budget_spent`, `limit_reached`, `key_limit_reached` |

A high risk proposal waits with `risk_above_mandate` too, and since no mandate can ever allow it, it reads as *A person decides*. The inbox, the command line, chat notifications and the agent all say the family and a sentence; the code stays in the API and the export ([agents.md](agents.md#what-a-proposal-waits-for) lists each).

## Three switches

Nothing runs without a person until all three are on:

1. **The agent is live**, not in dry run.
2. **The action may run without a person** ("Without a person? Yes" in the action form, `-may-execute` on the command line).
3. **A mandate allows the action's risk.** A mandate goes up to low or medium; high always waits for a person.

`pgmandate explain`, and *Without a person* on each agent's card, say for every agent and action whether it runs without a person, and if not, which switch or rule stands in the way. The *Overview* says what happened: per action and agent, what waits now and why, and what needs a person.

## The ladder

| Step | What you set | What you get |
|---|---|---|
| 1. A person decides | An agent, an action, a receiver | Every proposal waits in the inbox; you approve and it is delivered. The agent's credential can go. |
| 2. Mandates with budgets | The three switches, and a mandate | The routine runs without a person, at most so many a month, each decision citing the mandate. Try a mandate against the record before granting it. |
| 3. Conditions | A condition on the mandate, such as `payload.amount <= 50` | The mandate narrows to what the payload says. |
| 4. Facts | A checker beside your system, and conditions over `facts.*` | Mandates decide on what your system holds, not on what the agent wrote. |

A dry run fits on any step: the agent proposes what it is about to do anyway, and pgmandate records what would have happened, so a mandate can be measured before it acts.

## Terms

- **Tenant:** an organisation. One server holds many, kept apart by row level security. Its **owners** define actions and grant mandates; its **reviewers** decide.
- **Risk:** low, medium or high, set on the action. A flagged proposal is high.
- **Justification:** the agent's reasons, evidence and provenance, kept as written.
- **Expiry:** a proposal nobody decides in time expires; nothing is done.
- **Policy reference:** the section of your own policy a mandate rests on, recorded with every decision it allows.
- **Condition:** a CEL expression on the payload (`payload.*`), the action, and facts (`facts.*`). A condition that cannot be evaluated never allows.
- **Budget:** executions a mandate may allow per UTC calendar month. It counts executions, not amounts. A mandate is never changed: changing one grants a replacement and revokes the old one together, and the replacement's budget counts from zero, so a change can give a spent budget a new start this month.
- **At most:** a mandate's budget over another time than the month, up to three: at most so many executions within a rolling window, such as 20 in an hour, or a total over the mandate's life. It counts the mandate's own executions, and starts again with a replacement, as the budget does.
- **Key and cap per key:** an action may name the payload field that says whom or what a proposal is for, its *key field*, such as `customer_id`, and cap how many are carried out for one key within a rolling window without a person, such as one in 90 days. The cap is the action's, so it binds every mandate. It counts every one of the action that was carried out for that key, whether a mandate allowed it or a person approved it. Past the cap, the next one for that key waits in the inbox, which says what was carried out for the key. A person may still approve it: the cap holds mandates, not people.
- **Receiver and delivery:** a decided proposal is delivered, signed with the server's key and addressed to the action's **audience**, to the receiver, which answers *done*, *refused* or *unknown*. The receiver checks the facts it relies on again, against its own records, when it writes.
- **Checker and facts:** a read-only service beside your system that pgmandate asks about each proposal of an action that declares facts, before any mandate decides. It answers with facts signed by its own key, for its own **check audience**.
- **Dry run:** an agent's mode in which nothing is carried out; a person can give each proposal a verdict, so the record can be measured.
- **Log:** every proposal, decision, delivery and refusal, in a chain of hashes; keep its head elsewhere and check it with `pgmandate verify -head`.
