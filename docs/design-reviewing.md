# What a reviewer sees, and what they would have done

Two items from the roadmap's [Next](roadmap.md#for-the-dry-run), built together since both are about the person in front of a proposal: a request they can read, and a verdict that says what they decided or would have decided, with a reason a program can read.

## Fields a reviewer can read

Payloads carry ids, by design, and a list of ids is hard to judge. An owner gives an action a list of fields to show:

- **path**: where the value is in the payload, as dotted keys (`order.id`). Each key starts with a letter or `_` and holds letters, digits and `_`, at most 64 characters; at most 8 keys deep. Paths are unique within an action.
- **label**: what a person calls it, 1 to 80 characters (`Order`).
- **link**, optional: where a person looks the value up, such as the order's page in a back office: `https://shop.example/admin/orders/{value}`.

An action has at most 50 fields.

**The link is the owner's; only one part of it is the agent's.** A link pattern is an absolute `http` or `https` URL with exactly one `{value}`. The placeholder comes after the first `/` that follows the host, so it falls in the path or the query, never in the scheme, the host, the port or the user part. A pattern holds only the characters a URL allows, with `%` only as an escape of two hex digits; it has no fragment (`#`) and no other braces, and is at most 2000 characters. The database checks the same rule (`mandate.valid_fields`), and a test holds the service and the database to the same answer on generated patterns.

A link is filled only from a value that is a string or a number. In the path it is encoded as one path segment, so `/` becomes `%2F`; in the query, as one query value. A value of `.` or `..` in the path makes no link, since a browser would read it as a step up. An agent chooses the value and never where the link goes.

**What is shown.** A proposal's page shows the fields in the owner's order: the label, the value, and the link when there is one. A value that is not a string or a number is shown as compact JSON, without a link; a field the payload does not have is not shown. The whole payload is still shown below. The fields are an aid to reading it, not a replacement.

**Defining an action replaces its fields**, as it does every other part of the definition. On the command line, `action define` without `-fields` keeps the fields the action has, and `-fields '[]'` clears them; the web app always sends them.

**What fields are not.** A mandate, a condition, an execution and a delivery never read them. They are taken from the action as it is now, not fixed on the proposal, since changing them changes nothing that was decided. The action's event in the log records a digest of them, as it does of the schema. The agent contract is unchanged: fields are for people.

## A verdict

A dry run tells a team what its mandates would allow, and until now nothing about what its people would have said: a person could only set a dry run aside. A live rejection said no without saying why. A **verdict** is a person's view of a proposal:

- **approve**, **edit** (approve, with changes), or **reject**;
- by whom, and when;
- a **reason** from a short list, for an edit or a rejection;
- an optional note, at most 1000 characters.

Each proposal has at most one, kept in a table of its own, `mandate.verdicts`. It is never changed or removed, except with its tenant.

### Where verdicts come from

- **A live decision writes its own**, in the same transaction: a proposal approved as proposed is *approve*, one approved with an edit is *edit*, a rejected one is *reject*. An edit or a rejection may carry a reason, and the web app asks for one; an approval that changes nothing takes none. Decisions made before this were filled in by the migration, without a reason.
- **On a dry run, a person records what they would have done.** On one that waits, the verdict also sets it aside, as dismissing does. On one a mandate would have allowed, it stays *would allow* and gains the verdict, which is what a rule is later set against: what a mandate would have allowed that a person would have rejected or edited. An edit or a rejection needs a reason. Nothing is carried out, and nothing is delivered. A dry run can still be dismissed without a verdict.

An edited payload is not kept for a dry run; the note says what would change. A verdict is not a decision a mandate reads, and a mandate's spend does not move.

### Reasons

| Reason | Meaning |
|---|---|
| `wrong_facts` | The proposal states something that is not so. |
| `wrong_amount` | The amount, quantity or size is wrong. |
| `wrong_action` | Something else was needed, or nothing. |
| `against_policy` | The facts are right, and it is still not what we do. |
| `needs_info` | Not enough to decide on. |
| `duplicate` | Already done, or already asked for. |
| `other` | None of these; the note says what. |

The list is short on purpose: a reason is for a program to count, and the note is for a person. A new reason is added to the list, never repurposed.

### What the database holds

- Only a person of the tenant writes a verdict, and as themselves: the database sets who and when.
- A verdict agrees with its proposal. On a live proposal it is written by the person who decided it, in the transaction that decided it, and matches the decision: an approval as proposed is *approve*, an approval with an edit is *edit*, a rejection is *reject*. On a dry run the proposal is *would allow*, or was set aside by the same person in the same transaction.
- An edit or a rejection of a dry run has a reason; an approval never does.
- One verdict per proposal. No update, no delete, except a tenant's purge.
- A person's decision on a live proposal does not commit without its verdict: a check at commit refuses it.

### In the log and to the agent

- `proposal.rejected` carries the reason. A verdict on a dry run appends `proposal.verdict`, with the action, the verdict, the reason and the length of the note.
- The agent reads the reason on its rejected proposals, and its verdicts on its dry runs. An agent can then tell "wrong amount" from "not our policy". These are new fields within the same contract version; nothing changes meaning.
- *Export decisions* carries each proposal's verdict and reason. Asked to (`export -dry-runs`, or `include_dry_runs`), it also holds the dry runs a mandate would have allowed or a person gave a verdict on, marked `dryRun`, so a dry run's record can be read as a labelled set. They are left out unless asked for, so a reader that looks only at `outcome` never takes a dry run for a decision.

## Dry runs for an evaluation

A dry run was made for a team starting out: the agent keeps its credential, proposes what it is about to do, and does it itself. An evaluation replays past cases through an agent that must never act, and asks two things of a dry run: what a person would have said, and what a rule would have allowed, before any receiver exists. Three changes serve it.

- **An agent that only proposes.** An owner sets, per agent, whether in a dry run it *acts itself* (the default, as before) or *only proposes*. The answer that makes a dry run tells the first to do the work itself, once, and the second that nothing is carried out and nothing more is to be done. The MCP server's instructions say the same: in a dry run, the agent does only what that answer's next says. Every later answer about a dry run says only that nothing was carried out and that nothing is to be done because of it, which holds for both. The setting changes what the agent is told, never what the database allows: a dry run stays a dry run.
- **An action not connected yet.** An action's connector may be *none*: defined, with its schema, risk and fields, and no receiver. A dry run of it is judged as any other, so a mandate may say it *would allow* it. A live proposal of it is refused, and a waiting one cannot be approved or carried out, by the service and by the database: nothing could carry it out. Its dry runs are held to its risk as a webhook action's are. A delivery still waiting when a webhook action is disconnected ends unsent if it is attempted while the action is not connected, and goes to the new webhook if the action is connected again first; the web app warns of it. Connecting it later is defining it again with a webhook.
- **Times in the export.** Each line of the decisions export carries when it was proposed (`proposedAt`) and when its verdict was recorded (`verdictAt`), so how long each waited for a verdict can be read. That is not the time a person spent on it: a proposal waits unseen too.

## Not in this note

- Trying a draft mandate against the record, and a mandate's states: the next item, built on the verdicts this one records.
- Figures per agent, model and version.
- What a person changed when they edited, beyond the edit itself.
