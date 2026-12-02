# Setup from a file: plan, then apply

Status: built.

## Why

A tenant's setup is who may propose (agents), what can be carried out (actions) and what runs without a person (mandates). Today it is made by hand, one click or one command at a time. Three things follow:

- **Nobody reviews a change before it takes effect.** A mandate is authority, and the only review it gets is the owner's own tick in the grant dialog. A team that reviews code before it merges has no way to review a mandate the same way.
- **The setup lives only in the database.** There is no place to read what a tenant is set up to do, to compare two tenants, or to bring a test tenant in line with the real one.
- **The first hour is long.** The README's quickstart is six steps of defining, pasting and granting. With a file it is one: write this, look at the plan, apply.

The first-hour review asked for it ([feedback.md](feedback.md#1-december-2026-the-first-hour-from-five-sides): "setup kept in a file, reviewed before it applies"), as did the evaluation of 14 past cases before it (its point 10). It is done before the README is rewritten and before 0.3.0, since it changes what the README's first page says ([decisions.md](decisions.md)).

It adds no concept. Every change it makes is one a person can already make, through the same service, with the same checks and the same events.

## What it does

**1. A file that says what the tenant's setup is.** One file per tenant, in YAML (JSON is YAML, so a JSON file reads too):

```yaml
version: 1

actions:
  - key: refunds.issue
    description: Refund an order
    risk: low
    without_a_person: true            # a mandate may allow it
    schema_file: schemas/refund.json  # or schema: {…} in place
    connector: webhook
    url: https://billing.example/hooks/pgmandate
    wait: 168h
    deliver_within: 1h
    fields:
      - {path: order_id, label: Order, link: "https://shop.example/orders/{value}"}
    facts:
      schema_file: schemas/refund-facts.json
      check_url: https://billing.example/check
      keys: ["7FLxtyyG…"]              # the checker's public keys
      pairs: [{claim: amount_paid, fact: amount_paid}]

agents:
  - name: billing-bot
    mode: live                        # or dry_run, which a new agent is unless told
    limits: {per_minute: 30, per_hour: 300}

mandates:
  - agent: billing-bot                # left out: every agent of the tenant
    actions: [refunds.issue]
    max_risk: low                     # left out, it is low: the least
    budget: 200                       # executions a month
    condition: facts.amount_paid <= 50
    policy: AI-POLICY-2026-01 §4
    until: 2027-03-01
```

- **It holds no secret.** No agent token, no notification address, no key but public ones. It can be kept in a repository and read in a pull request.
- **It names the tenant nowhere.** The tenant is given on the command line, so one file can set up a test tenant and the real one.
- **`version: 1` is required,** and a key the version does not know is an error, never ignored: a misspelt `condition` must not grant a mandate without one.
- **An agent's `mode` and an action's `risk` are always said.** Nothing that widens what runs is left to a default. The one default that decides anything is a mandate's `max_risk`, which is `low`, the least, when left out; the quickstart's file writes it.
- **A schema file is read only from the setup file's own folder and below,** symbolic links included. A schema is stored, and shown to everyone in the tenant and to its agents: a file from anywhere else, such as a pipeline's secret, must not be read into one.
- **A mandate holds until a date,** not for a number of days: a file read a month later still says the same thing.

**2. `pgmandate plan -tenant ID -f setup.yaml`** reads the tenant, compares, and prints what applying would change, in words. It changes nothing and needs no `-as`.

```
actions
  + refunds.issue        defined; a webhook to billing.example, checked at billing.example
  ~ tickets.reply        risk low → medium
agents
  + billing-bot          registered, live
mandates
  + billing-bot may have refunds.issue carried out without a person, up to low risk,
    200 a month, only when facts.amount_paid <= 50, until 1 Mar 2027 (AI-POLICY-2026-01 §4)
  ~ SUP-REPLY-01         budget 2000 → 3000. A mandate is never edited: this one is revoked and
                         a new one granted in its place, whose budget counts from zero this month
  - TRIAL-EXT-01         in force, not in the file: revoked
not in the file, left as they are
  action  credits.grant
  agent   triage-bot
7 changes. Nothing was changed: pgmandate apply -f setup.yaml makes them.
```

- **It says what a change means, not only what differs:** a new audience that a receiver or a checker must be told, a mandate's budget starting again, delegation turned on for an action, an agent going live.
- **It runs the grant's own checks** on every mandate in the file, over the actions as the file will leave them: one that would allow nothing as written (a pattern that names no action, a risk below every action it covers) is an error in the plan, as it is at the grant, unless the mandate says `anyway: true`. A condition its actions' schemas do not fit is always an error.
- **`-fail-on-changes`** exits with 2 when the tenant differs from the file: a scheduled job can then say when someone changed the setup by hand.

**3. `pgmandate apply -tenant ID -as EMAIL -f setup.yaml`** prints the same plan, asks once, and makes the changes as that person, an owner. `-yes` skips the question, for a pipeline; without it, nobody there to answer is an error, not a quiet no.

**4. `pgmandate setup -tenant ID`** prints the tenant's setup as such a file, so a tenant set up by hand starts from what it has. A plan of that file against the same tenant is empty, and a test holds that.

## The rules it follows

**What is what.** An action is its key. An agent is its name, among the agents not revoked. A mandate has no name: one in the file and one in force are the same when every term is the same (agent, actions, risk, budget, condition, policy reference, department, the date).

**Mandates are exact.** The file is the tenant's authority: a mandate in force that the file does not have is revoked, and the plan says so. A changed mandate (the same agent and policy reference, one on each side, other terms differing) is shown as one change: its old one is revoked and a new one granted, whose budget counts from zero. Anything else is a grant, or a revoke. The same mandate twice in the file is refused: granted twice, it would allow twice its budget.

**Agents and actions are added and changed, never removed, unless asked.** One that the file does not have is listed and left. `-prune` removes such actions and revokes such agents: a revoked agent cannot be brought back, so it is never the default.

**Tokens are not its business.** A new agent is registered without a token, and apply prints how to issue one: `pgmandate agent token -agent NAME`, new in this branch, which prints it once. A token in the output of a pipeline would be a secret in a log.

**Two agents with one name cannot be told apart by a file.** If the file names an agent and the tenant has two live ones of that name, the plan stops and says so.

**If it stops half way, nothing runs that neither the tenant before nor the file allows.** Each call is its own transaction, as it is by hand: the services do not take a transaction from outside. So the order is what holds it:

1. every mandate that goes or changes is revoked;
2. an agent that leaves live mode leaves, and a limit that is lowered is lowered;
3. with `-prune`, actions are removed and agents revoked;
4. actions are defined and changed;
5. agents are registered and made live, and a limit that is raised is raised;
6. every mandate that comes or changed is granted.

Until the last step, the mandates in force are only those the tenant and the file both have. An agent becomes live, and a limit is raised, only once every action is as the file says; before that, an action is as it was or as the file says, each on its own. So whatever runs without a person between two calls is allowed by the tenant as it was or by the file, never by a mix that neither has, such as a mandate's old terms meeting an action's new risk, or an agent made live before its limit was lowered. A new agent is registered and then limited, in two calls: it has no token until a person issues one, so it proposes nothing in between. The cost is that a changed mandate is not swapped in one transaction, as *Change* does in the UI: between its revoke and its grant, what it covers waits for a person. A failure leaves that, and the plan run again shows what is left; apply goes on from there.

**A grant counts its days when it is granted,** from the database's time then, not the plan's: a question left open past midnight still ends on the date the file says. Should midnight pass between reading the time and the grant itself, the mandate is taken back and granted again for the days that are left.

**What is applied is what was shown.** After the answer, the plan is built again; if the tenant changed while the question stood, the new plan is shown and nothing is applied. How much a mandate has been used is shown in the plan and left out of that comparison: it moves with every execution.

**One apply of a tenant at a time.** An apply takes a lock of the tenant, in the database, from the plan it applies to its last call; a second apply is refused while it is held, not queued. Two pipelines applying one file, as after two merges in a row, would otherwise each read a mandate as not granted yet and grant it twice.

**Two mandates alike.** Granted by hand, two mandates may be in force with the very same terms. A file cannot say both, so `setup` writes one and names the other in a comment; applying the file keeps one and revokes the other.

**What the file must say for itself.** YAML reads several things as other than what a person wrote, and each is refused where it would change what a mandate allows:

- **A key that is there with nothing after it** is an error, not a key left out: `agent:` with its value commented away would otherwise be every agent, and `condition:` no condition.
- **A value that starts with `!`** is a tag to YAML, with nothing after it: `condition: !payload.flagged`, CEL's "not", would be a mandate with no condition. It is refused with the line, and written in quotes.
- **True and false are written so.** YAML also reads `yes`, `on` and `y` as true, and `anyway`, `without_a_person` and the facts switches each widen what may run.
- **Whole numbers are in plain digits:** a fraction is refused, not cut, and so are `0x10` and `1_000`.
- **A merge key (`<<`) is refused,** in a schema and outside it: its terms would come from an anchor out of view.

An agent is checked in the plan as registering it would check it, limits included.

**A mandate that stays as it is still hears from the plan.** The grant's checks are asked of every mandate in the file, over the setup as it will be. For one that would be granted, a problem stops the apply. For one already in force, it is said under *to know*: an action the same file changes may leave it allowing nothing.

## What it does not do

- **People, sign-in and notifications.** Who the owners and reviewers are is identity, and a notification address is a secret. Both stay where they are.
- **Creating a tenant.** `tenant create` and the setup link do that; the file sets up a tenant that exists.
- **All or nothing.** One transaction around every change would need each service to take a transaction from its caller: a change to the kernel for another branch, if a team needs it.
- **A way to change a mandate that keeps what it has spent.** A changed mandate is a replacement, here as everywhere.
- **Folding `claim_fields` into `facts_only`.** The file names both as an action has them today. `version` is there so the file can change when they do.
- **Limits per key:** the next branch after the README.

## Decided

1. **Mandates are exact.** A mandate in force that the file does not have is revoked. It is the safe direction (less runs without a person), and a file that is not the whole truth about authority is not worth reviewing. Leaving such mandates and only listing them was weighed and left.
2. **No token from apply.** `pgmandate agent token` issues one, by the agent's id or its name. A token in the output of a pipeline would be a secret in a log.
3. **YAML,** which reads well in a pull request and takes comments, such as why a budget is what it is. `go.yaml.in/yaml/v3`, already in the module graph, is a direct dependency now (MIT and Apache-2.0). A JSON file reads too.

**Decided while building:**

- **The tenant may be left out.** `-as EMAIL` in place of `-tenant` finds the one tenant that person belongs to, as signing in does. A newcomer has an email, not a tenant id; the plan prints the id, which a receiver and a checker are started with.
- **The plan asks the grant's checks of the setup as it will be,** not as it is: on a fresh tenant the actions a mandate covers are not defined yet. So `Kernel.CheckGrantOver` and `mandates.Input.CheckOver` take the definitions to judge against, and `actions.Input.AsDefined` says what Define would store. Each is the one implementation the grant and Define themselves use, split so a plan can call it; none is a second copy of a rule.
- **`mode` is always said for an agent.** A file that left it out would take a live agent back to a dry run, or make one live, depending on a default nobody wrote down.
- **An agent's department is not changed,** since no service changes it: a file that says another is a problem in the plan.
- **The example's date passes.** A mandate holds at most 366 days, so `until` in the quickstart's file is set anew before a release; the file says what to do if it has passed, and CI sets a date of its own.

## How it is built

- `internal/setup`: the file's types and its strict reading; the tenant's state read through the services; the comparison, as a list of changes with their sentences; and applying them through the kernel, as the person. Nothing in it writes to the database itself.
- `cmd/pgmandate` gains `plan`, `apply`, `setup` and `agent token`.
- The README's quickstart is the file: apply it, start a receiver, give the agent a token, propose; then add the mandate to the file and review the plan before it applies; then the action decided on facts. The example is [deploy/quickstart/setup.yaml](../deploy/quickstart/setup.yaml), with the later steps as comments to remove. The container reads the quickstart's folder, so the file is edited on the person's own machine.

## How it is measured

- **Integration tests** on a tenant: a file applied to an empty tenant gives the setup it says; applied again, the plan is empty; `setup` printed and planned is empty; each kind of change (an action's URL, an agent's mode, a mandate's budget, a mandate left out) plans as one line and applies as the same service call a person would make, with its event; `-prune`; a reviewer cannot apply; another tenant is not touched.
- **Refusals:** an unknown key, a missing `version`, a mandate that would allow nothing, two agents of one name, a date that has passed or is more than 366 days off.
- **A stop half way:** with the last grant made to fail, what ran is the revokes and the changes before it, nothing the file does not allow, and a second apply completes it.
- **The quickstart in CI** applies the example file in place of its calls one by one.
- **A fresh walker** sets up the README's example from the file and the docs alone, and then changes a budget through a plan: no rescue, and the plan's words are enough to say what will happen before it does.

**Measured, 2 December 2026.** One fresh walker, from the README, running.md, the file's own comments and the command's help: a tenant set up from the quickstart's file, a proposal that waited, the mandate added through a plan, a budget changed through a plan, the tenant printed and planned as nothing to change, and a mistake made on purpose (`agent:` with its value commented out). Every step on the first real attempt, and each outcome said beforehand from the plan alone. What it met went into the branch the same day: the token command apply printed did not run as printed; the plan of a changed mandate did not say how much the old one had used, nor that its actions wait in between; the refusal of an empty `agent:` did not say what leaving it out means. Still open from its report: `pgmandate tenant -h` answers with an error, and a proposal that waited before a mandate was granted still says "no mandate allows it" afterwards, since that is what its last execution recorded.

Two reviews of the code found, and the branch fixed with tests: the order above (a changed mandate was first swapped late, so its old terms could meet an action's new risk if the apply stopped between); a grant that could end a day late; an agent only checked at apply; a present-but-empty `agent:` read as every agent; a plan of a tenant id that does not exist read as an empty tenant; and a plan answered long after it was shown.

## Time box

Five working days. If it runs short, `-fail-on-changes` and `schema_file` are cut first (a schema in place still works), then `-prune`. The file, `plan`, `apply`, `setup` and `agent token` are the branch.
