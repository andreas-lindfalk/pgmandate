# pgmandate

**Approvals and standing permissions for what AI agents change. Agents propose. A person, or a mandate a person granted, decides. Postgres checks the rules again.**

pgmandate sits between your AI agents and the systems they change. An agent holds no credential for those systems: it can only *propose* an action, such as a refund. A person approves it in an inbox, or a *mandate* a person granted earlier allows it, within a budget, a risk limit and an end date. Only then does a small *receiver* next to your system, which holds the credential, do the write. 

Think of pull requests for agent actions: a proposal is the pull request, a mandate is the branch rule that allows auto-merge, and the log is the history.

![An agent with no credentials proposes to pgmandate, on Postgres. A person decides, or grants mandates that decide. A decided proposal goes, signed, to a receiver that holds the credential and writes to your system. The result goes back to the agent.](docs/img/overview.svg)

It is a service with a web UI and a Postgres of its own, not a Postgres extension. Your agents and your systems can use any language and any database.

> **Status: early (0.3.1, Apache-2.0).** One maintainer, no production users and no outside security review. It runs, and it is tested against a real Postgres, including the rules with the service bypassed. Read [the threat model](docs/threat-model.md) before relying on it.

## What it looks like

**What no mandate allows waits for a person,** and the inbox says why. Here are three refunds: one where the agent's claim differs from the shop's records, one over the mandate's limit, and one for an order the records do not hold.

![The inbox, with three refunds that need a person. Each row leads with what would run, the order and the amount, and ends with why it waits.](docs/img/readme-1-waiting.png)

**The person decides on what the system confirms,** not on the agent's word. The agent claims 25 was paid, and the shop's records say 30.

![A waiting refund, opened: why it waits, where the agent's claim disagrees with what the system holds, the payload that would run, and the buttons to approve or reject.](docs/img/readme-2-decide.png)

**A mandate is the standing permission that lets the routine through:** this agent, these actions, up to this risk, only under this condition, so many times a month, until a date.

![The mandates page, with two mandates in force. Each says in a sentence what it lets the agent have carried out without a person, with its budget this month and how long it holds.](docs/img/readme-3-mandate.png)

## How it works

Four nouns. [docs/model.md](docs/model.md) is the whole model on one page.

- **An agent** proposes. It holds a token for pgmandate and no credential for your systems. A new agent starts in *dry run*: what it proposes is recorded and never carried out, until you make it live.
- **An action** is what an agent may ask for, such as `refunds.issue`: a payload schema, a risk, and the **receiver** that carries a decision out. It may cap how many run without a person for one customer, such as one refund in 90 days.
- **A mandate** is a person's standing permission: these actions, for this agent, up to low or medium risk, so many times a month, until this date, and optionally only when a **condition** holds, such as `amount_paid <= 50`. High risk always waits for a person. A budget counts executions, not amounts, so a condition is what limits each one.
- **The inbox** is where a person approves, edits or rejects what no mandate allows.

An agent's side of it is one call. Over MCP:

```json
{ "action": "refunds.issue",
  "title": "Refund order ORD-1002",
  "rationale": "The customer returned the item, and the carrier confirmed it.",
  "payload": { "order_id": "ORD-1002", "amount_paid": 35 },
  "idempotency_key": "run-812:1" }
```

It gets back what became of it: carried out under a mandate, or waiting for a person, with the reason. The same call goes as JSON over HTTP ([docs/agents.md](docs/agents.md)).

A decision reaches the receiver as a webhook that pgmandate signs. The receiver checks the signature against the keys pgmandate publishes, checks that the delivery is addressed to it, carries it out once, and answers with the result ([docs/receivers.md](docs/receivers.md)).

You take it in steps. First a person decides everything, and the agent's credential can already go. Then mandates let the routine run without a person. Then conditions narrow them. Last, if you want, **facts**: a read-only *checker* beside your system signs what your records hold, and a mandate decides on that instead of on what the agent wrote. Every proposal, decision and delivery is written to a log you can verify without the server.

## Try it

With Docker only. This starts pgmandate and a Postgres for it, and serves on http://localhost:8585, on this machine:

```sh
git clone https://github.com/andreas-lindfalk/pgmandate && cd pgmandate
docker compose -f deploy/quickstart/compose.yaml up
```

On a clone that is ahead of the latest release, add `--build`. Open the setup link it prints, and you are the owner. Then, with `pgm` standing for `docker compose -f deploy/quickstart/compose.yaml exec pgmandate /pgmandate`:

1. **Apply the setup,** one file that says what can be carried out and who proposes: `pgm apply -as <your email> -f /quickstart/setup.yaml`. It prints the next two commands, filled in.
2. **Start a receiver** that prints what it is sent: `pgm receiver -tenant <tenant> -audience <audience>`. A receiver accepts only what is addressed to its tenant and its audience, an id for each action.
3. **Give the agent a token:** `pgm agent token -as <your email> -agent helpdesk-bot`.
4. **Propose,** as the agent: `pgm propose -token <token> -action tickets.create -title "Printer jams" -rationale "Three reports." -payload '{"subject":"Printer jams"}'`. No mandate covers it, so it waits in the inbox, which says why. Approve it, and the receiver prints the signed delivery.
5. **Add a mandate, and review it first.** Uncomment it in [the setup file](deploy/quickstart/setup.yaml). `pgm plan -as <your email> -f /quickstart/setup.yaml` says what would change, and `pgm apply` makes the change. Propose again, and it is carried out at once.

**Or watch a whole day of it.** [examples/portfolio](examples/portfolio) is an agent that trades for one person on paper money: it acts on its own where she granted a mandate, and asks her everywhere else. One command, and a page follows the day as it happens:

```sh
docker compose -f examples/portfolio/compose.yaml up --build
```

![The example's page: Maya's permissions in her own words with their counts, and one moment of the day, in which the agent's sub-agents argue for a large buy, the broker confirms the facts, and the order waits for Maya because it is over what she allowed.](examples/portfolio/img/day.png)

[docs/quickstart.md](docs/quickstart.md) is the same walk with each step explained, and goes on to a mandate that decides on facts. With Go and Docker, `make up && make demo` plays the whole protocol in a terminal in about a minute ([docs/running.md](docs/running.md#the-demo-step-by-step)).

## Why not an API key and an approval step?

That works for one agent in one framework, but the agent still holds a key it could use without asking, and a rule in a prompt is a sentence a model can talk its way past. A mandate is another kind of permission: a row a named person granted, in a database the agent cannot reach, which enforces it a second time and can decide on facts your own system signs. If you run a gateway, agents can reach pgmandate through it. [docs/landscape.md](docs/landscape.md) sets out what others ship.

## Is it for you?

It is for teams that let agents make changes that matter, such as refunds, account changes or messages that leave the company. It governs changes, not reads. What it asks of you:

- **Take the agent's credentials away.** pgmandate means something only when the agent has no other way to act.
- **Write a receiver per system.** A couple of hundred lines, in any language: [examples/refunds](examples/refunds) is one in Go.
- **Run one Postgres for it.** A small managed one is fine. Your own systems stay on whatever they use.
- **Keep ids, not personal data, in payloads.** What is kept cannot yet be erased piece by piece.
- **Plan for it being down.** It fails closed: nothing is carried out while it is away. There is no guidance yet for high availability.

It protects against mistakes: a bug in the service, an agent proposing outside its mandate, a decision made twice. It does not protect against a compromised server, which can declare any scope to the database; against whoever holds the signing key, who can make any receiver act; or against the database's owner, who can change the rules and rebuild the log. [docs/threat-model.md](docs/threat-model.md) lists what holds, where, and the known gaps.

## Documentation

| To | Read |
|---|---|
| Understand the model | [docs/model.md](docs/model.md), one page |
| Try it, step by step | [docs/quickstart.md](docs/quickstart.md) |
| See what it is for, in one example | [examples/portfolio](examples/portfolio): a trading agent on paper money |
| Connect an agent | [docs/agents.md](docs/agents.md) |
| Write a receiver or a checker | [docs/receivers.md](docs/receivers.md), [examples/](examples/README.md) |
| Run it for real | [docs/running.md](docs/running.md): settings, managed Postgres, alerts, backup |
| Keep the setup in a file | [docs/running.md](docs/running.md#the-setup-as-a-file) |
| Judge whether it fits | [docs/scope.md](docs/scope.md): what it is and is not, where it fits, [piloting it](docs/scope.md#piloting-it) |
| Judge its security | [docs/threat-model.md](docs/threat-model.md) |
| See how the parts fit, and why Postgres | [docs/design.md](docs/design.md) |
| See what comes next | [docs/roadmap.md](docs/roadmap.md) |

How it was decided, by date, with the feedback behind it: [docs/decisions.md](docs/decisions.md).

## Contributing

`modules/` holds the domain, `pkg/` the shared plumbing, `schema/` the migrations, `api/` the people's API, `modules/agentapi` the agent contract with `mcp/` as its MCP door, and `web/` the UI. [AGENTS.md](AGENTS.md) has the conventions, and [docs/schema.md](docs/schema.md) how to change the schema without stopping a tenant. Questions and pilots start with an issue; security reports go through [SECURITY.md](SECURITY.md).

Andreas Lindfalk. Apache-2.0, see [LICENSE](LICENSE).
