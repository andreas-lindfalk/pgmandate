# A plain setup: understanding, configuring and explaining pgmandate

Status: built.

## Why

The engine is enough to bring value; taking it into use is too hard. On 1 December five reviewers ran pgmandate for real (a newcomer, the UI, operations, the owner, the integrator), and the pre-pilot's session graded a stranger's first hour C+ and overview and monitoring C−. They agreed: the weight is not in the engine but around it. There are about 50 concepts before anything runs, settings that silently do nothing, reasons a proposal waits that only an engineer reads, and no place that says what an agent may do without a person ([feedback.md](feedback.md#1-december-2026-the-first-hour-from-five-sides)).

What the walkthrough measured, on `main` before this branch and on it after, says where it helps and where it does not. On `main`, both walkers set up in about six minutes without a rescue: basic setup was not the measured problem for model walkers, who read faster and guess better than people, so the README and model.md are unmeasured for people. The measured gains are elsewhere: on the facts stretch nobody was held up by the check audience, and one of two needed no rescue; what waits and why was read off the list in plain words; what a revoke would stop came from `explain` in one step. Watching still fails "found in one place" for counts per action, failed deliveries and each agent's record, which is the next branch's work.

This branch takes away what the surface adds, without losing a safety property. It adds no concept: each change makes an existing one easier to see, set or read. Watching what happened (an overview page, the inbox, metrics and a restore runbook) is the next branch.

## What it does

**1. One model, one path.**
- `docs/model.md` is the one page a newcomer, a colleague or an auditor reads first. It opens with where you end up: an agent acts without a person, within limits you set, on facts your systems confirm. Then four nouns (agent, action, mandate, inbox), the order a proposal is checked in, the five families of reasons, and a ladder: a person decides everything; mandates with budgets; conditions; facts.
- The README opens with the same line, keeps "How it works" to the model, and puts "Try it" first among the how-tos, with Docker first. The quickstart is a walk-through in the order the UI asks for things, and it names the three switches that decide whether anything runs without a person: the agent is live, the action may run without a person, and the mandate allows its risk. Facts and checkers are the last rung, marked as optional. The documentation table is grouped by purpose; no file moves, so links hold.

**2. Reasons in plain words.** Every code for why a proposal waits for a person belongs to one of five families, each with a sentence:

| Family | Codes | Said as |
|---|---|---|
| `person_decides` | `action_not_executable` | A person always decides this action. |
| `no_mandate` | `no_mandate`, `risk_above_mandate`, `condition_not_met`, `condition_reads_claims` | No mandate allows it. |
| `budget_spent` | `budget_spent` | The mandate's budget is spent. |
| `facts` | `facts_missing`, `facts_stale`, `facts_key_removed`, `facts_mismatch`, `facts_not_from_record` | The facts were not confirmed. |
| `attention` | `flagged`, `action_changed`, `payload_invalid`, `action_removed`, `action_not_connected`, `agent_revoked`, `action_failed`, `execution_failed`, `refused_*` | It changed, failed or looks wrong. |

One table in Go holds each code's family and its sentence for a person and for the agent. The people's API, the web app, notifications and the agent's answers read it, in place of the three copies kept today. The API returns the family and the sentence beside the code; the codes stay as they are in the API, the export and the log. The CLI's `proposals` says why each waits.

**3. What runs without a person, said in one place.** `pgmandate explain`, `ExplainAgents` in the API and a panel per agent in the web app say, for each agent and each action: whether it runs without a person, and if not, which family of reason stands in the way; which mandates cover it, with the budget left and any condition; and the agent's mode. It is the logic the agent's `list_actions` already uses, taken out so both say the same.

**4. Settings that do what they say.**
- `action define` on the command line keeps every setting it is not given, as it already does for facts. A definition that changes only the description no longer turns delegation off.
- `grant` refuses a grant that cannot allow anything as the owner meant it, unless the owner passes `-anyway` (the UI asks again): action patterns that match no action; patterns that cover only actions a person always decides; a condition that reads `facts.*` for an action covered that declares no facts. It says so, and still grants, for an agent in dry run.
- In the web app's action form, "May it run without a person?" is the first question after the risk, the check audience is shown when the action is saved, and the department, which limits nothing yet, is out of the form.
- `pgmandate actions -json` prints each action whole, its schemas, description, time to deliver and department included.

**5. What misled.** A delivery that ends after its receiver failed keeps that failure as its error, not "the deadline came before the delivery could be sent". The budget sentence names sharing only for a mandate every agent shares. The inbox says where an approval goes only while one may still go there. The agent learns, when a payload object was sent as `payload` over HTTP, that the field is `payloadJson`. The CLI prints the keys address of the server it was told about. Every subcommand prints its usage on `-h`.

## As built

As set out above, with these choices made while building:
- The table of reasons is `proposals.ReasonOf` and `proposals.FamilyLabel`; the try's counts carry the sentence too (`TryReason.text`, `TriedProposal.reason_text`), with the try's own wording kept where a reason reads differently of the past.
- What runs without a person is `proposals.AutonomyOf`, and the owner's view of it `Kernel.Explain`. It says whether a mandate can carry an action out, and notes when every mandate that would has spent its budget this month; an agent in dry run carries nothing out, and its explanation says what would run once it is live.
- The grant's checks are `Kernel.CheckGrant`, run after Grant's own checks so a grant wrong in its terms or made by a reviewer is told that first. Whether the grant can allow an action is asked of `proposals.AutonomyOf` with the draft mandate alone, so the grant, `explain` and the agent's `list_actions` follow one set of rules, in the execution's order. A grant that allows some of what it covers goes ahead, and names the rest in a note; granted anyway, its problems come back as notes. "A condition that needs facts" is decided conservatively (`Plan.NeedsFacts`): an and with a term over facts, an or all of whose terms need them, or not of a comparison over facts. Anything less sure is let through, since it is a check to refuse a grant that can never allow, not one to rely on.
- The agent's form loses its department field too, beside the action's; a department already set is kept and shown.
- Registering an agent issues a token for 90 days. Another is issued on its card, as before.
- `action define` keeps what it is not given, except what a setting given rules out: a connector other than a webhook drops the kept address, and `-risk high` turns a kept delegation off. A removed action defined again starts from the defaults. A grant's check knows the tenant's builtin definitions this process has no code for, as on the command line, and does not judge what they can allow. An action whose risk is assessed per payload counts as waiting on its budget only when every mandate covering it is spent.
- What runs without a person follows the execution's own steps, so it never says an action runs when the execution would hold it back: an action that declares facts runs only on facts a checker confirms, and not at all without a checker (`facts_missing`); a mandate the execution passes over allows nothing (for an action held to facts only, one whose condition reads other payload fields; for an action without facts, one whose condition needs them); and with the budgets known, an action runs on the mandates with budget left, conditions included.
- A high risk proposal waits with `risk_above_mandate`, and no mandate can ever allow it, so it reads in the family *A person decides* (`proposals.ReasonFor`); the code is unchanged.
- A grant on an action not connected yet is a note, not a problem: mandates judge its dry runs now. A delivery's final error names the last failure recorded, never the end of an earlier round. `explain` from the command line names the builtin actions it cannot judge. The reason in a chat notification is escaped, as every value is.
- **Two changes break scripts,** and the release notes name them: `action define` keeps a left-out `-may-execute` (the command says so; `-may-execute=false` turns it off), and a grant that allows nothing as written answers `FailedPrecondition` unless `anyway` is set.
- The agent learns, of a proposal waiting on a spent budget, when a mandate that would allow it is shared by every agent. `explain` for one agent says so when it is revoked or not there, rather than print nothing.

## What it does not do

- Setup from a file (`apply -f` with `plan`), and folding `claim_fields` into `facts_only`: after the web UI overhaul and the stand-in checker ([decisions.md](decisions.md)).
- An overview page, a new inbox, metrics, a restore runbook: the next branch.
- A conformance test for receivers: roadmap item 6.

## How it is measured

The first-hour walkthrough ([feedback.md](feedback.md#1-december-2026-the-first-hour-from-five-sides)): a fixed scenario, setting up and watching, walked by fresh agents that read no code. It ran on `main` before this branch, and runs again on it. Tests cover each change; the reason table is held complete by a test, as the codes already are.
