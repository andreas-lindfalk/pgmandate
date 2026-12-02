# pgmandate

**Agents propose. A person, or a standing permission a person granted, decides. The server checks the rules, and Postgres checks them again.**

**Where you end up:** your agent acts without a person, within limits you set, on facts your systems confirm. Everything else waits for a person.

pgmandate sits between your AI agents and the systems they change. An agent holds no credentials: it can only *propose* an action, such as a refund. A person approves it in an inbox, or a *mandate* a person granted earlier allows it, within a budget, a risk limit and an end date. Only then does a small *receiver* next to your system, which holds the credential, do the write.

Think of pull requests for agent actions. A proposal is the pull request, a mandate is the branch rule that allows auto-merge, and the log is the history.

![An agent with no credentials proposes to pgmandate, on Postgres. A person decides, or grants mandates that decide. A decided proposal goes, signed, to a receiver that holds the credential and writes to your system. The result goes back to the agent.](docs/img/overview.svg)

Every step is a row in pgmandate's own Postgres. Your systems can run on any database, in any language.

## See it

**A person decides.** A refund is high risk, so it waits in the inbox. Alice reads what pgmandate checked and, set apart, what the agent claims; she approves it with a note, and the receiver next to the helpdesk carries it out. Watch the end: the receiver's answer is kept with the decision.

![The inbox: a waiting refund is opened and approved with a note, and the receiver carries it out; its answer is kept with the decision.](docs/ui-inbox.gif)

**A mandate decides.** A ticket close waits, since no mandate covers it. Alice grants one: closes, up to medium risk, twenty a month, citing the section of her company's AI policy that allows it, and ticks that she is accountable for it. Watch the end: the agent's next close is carried out at once, and the decision names the mandate that allowed it.

![A mandate is granted for ticket closes; the agent's next close is carried out without a person, and the inbox shows the mandate, policy and budget that allowed it.](docs/ui-mandate.gif)

**An agent, over MCP, and a webhook.** Below, an agent with no credential proposes over MCP. Above, the receiver next to the helpdesk, which holds the credential. The ticket is allowed under a mandate, so it arrives above as a signed webhook, and the receiver's answer comes back to the agent. The refund is high risk, so it waits for a person, and nothing arrives:

![Below, the agent proposes over MCP; above, the receiver gets the ticket as a signed webhook. The refund waits for a person, and nothing arrives.](docs/terminal.gif)

> **Status: early (0.2.0, Apache-2.0).** It runs, and it is tested against a real Postgres, including the rules with the service bypassed. It has no production users and no external security review. From 0.1.0 a database is upgraded, never reset; before 1.0 the APIs may still change, and a contract whose meaning changes gets a new version. Read [the threat model](docs/threat-model.md) before relying on it.

## How it works

Four nouns ([docs/model.md](docs/model.md) is the whole model, on one page):

- **An agent** proposes. It holds a token for pgmandate and no credential for your systems. A new agent starts in *dry run*: what it proposes is recorded, never carried out, until you make it live.
- **An action** is what an agent may ask to have done, such as `refunds.issue`: a payload schema, a risk (low, medium or high), and the **receiver** next to your system that carries a decision out. You say whether it may ever run without a person.
- **A mandate** is a person's standing permission: these actions, for this agent, without a person, up to this risk, at most so many times a month, until this date, citing the section of your policy it rests on, and optionally only when a **condition** holds.
- **The inbox** is where a person approves, edits or rejects what no mandate allows. Every waiting proposal says why, in plain words.

A **proposal** carries the agent's request and its reasons, which pgmandate shows as the agent's claim, never as fact. Every proposal, decision and delivery is written to a **log**, a chain of hashes you can check without the server.

You take it in steps. First a person decides everything, and the agent's credential can already go. Then mandates with budgets let the routine run without a person; then conditions narrow them; and last, if you want, **facts**: a read-only **checker** beside your system signs what your records hold, and mandates decide on that instead of on what the agent wrote. Nothing runs without a person until three switches are on: the agent is live, the action may run without a person, and a mandate allows its risk. `pgmandate explain` says which one stands in the way.

Agents connect over MCP or as JSON over HTTP; people use the web UI or its API. It is one binary and one Postgres, on your machine, in your cloud or on-premise. The binary is published as a container image, `ghcr.io/andreas-lindfalk/pgmandate`, for amd64 and arm64, with the web app inside. A Go service can also embed it in its own process and database. [docs/design.md](docs/design.md) shows how the parts fit.

## Try it

### With Docker only

This pulls the published image and a Postgres, and serves on http://localhost:8585, on this machine only:

```sh
git clone https://github.com/andreas-lindfalk/pgmandate && cd pgmandate
docker compose -f deploy/quickstart/compose.yaml up
```

Open the setup link the server prints, name your organisation and yourself, and you are its owner. Then, in the UI:

1. **Define an action.** On *Actions*, choose *Define an action*: key `tickets.create`, risk *Low*, *Without a person?* **Yes, under a mandate**, webhook URL `http://127.0.0.1:8586/`, and the schema `{"type":"object","properties":{"subject":{"type":"string"}}}`. When it is saved, the page shows the tenant and the audience a receiver needs.
2. **Start a receiver** that prints what it is sent, inside the container, in another terminal: `docker compose -f deploy/quickstart/compose.yaml exec pgmandate /pgmandate receiver -tenant <tenant> -audience <audience>`. It fetches the server's keys from the public address; if you changed the port in the compose file, add `-keys-url http://localhost:8585/.well-known/pgmandate-keys`.
3. **Register an agent** and tick **Live from the start**. Its token is shown once: copy it.
4. **Propose,** as the agent: [connect it over MCP](#connect-an-agent), or send one request:
   ```sh
   curl -s http://localhost:8585/mandate.agent.v1.AgentService/Propose -H "Authorization: Bearer <token>" -H "Content-Type: application/json" \
     -d '{"action":"tickets.create","title":"Printer jams","idempotencyKey":"try-1","rationale":"Three reports from floor 3.","payloadJson":"{\"subject\":\"Printer jams\"}"}'
   ```
   No mandate covers it yet, so it waits in the *Inbox*, which says why. Approve it, and the receiver prints the signed delivery.
5. **Grant a mandate.** On *Mandates*, grant the agent `tickets.*`, up to *Low* risk, a budget of 10 a month and a policy reference, and tick that you are accountable. Propose again with `"idempotencyKey":"try-2"`: it is carried out at once, and the decision names the mandate. The agent's card on *Agents* says, under *Without a person*, what it may now do on its own, and the *Overview* says what happened: what ran without a person, what waits and why, and what needs you.

6. **Decide on facts,** without writing a checker (from 0.3.0; on a clone ahead of that release, add `--build` to the `up` command above). A stand-in answers from a file of records, [deploy/quickstart/facts/facts.json](deploy/quickstart/facts/facts.json), which you edit on your own machine (on Linux, keep it readable by everyone, `chmod a+r`: the container reads it as another user):
   - Make its key: `docker compose -f deploy/quickstart/compose.yaml exec pgmandate /pgmandate checker key` prints a public key.
   - On *Actions*, define `refunds.issue`: risk *Low*, *Without a person?* **Yes, under a mandate**, webhook URL `http://127.0.0.1:8586/`, and the schema `{"type":"object","required":["order_id","amount_paid"],"properties":{"order_id":{"type":"string"},"amount_paid":{"type":"number"}}}`. Under its facts: the facts schema `{"type":"object","properties":{"order_id":{"type":"string"},"customer_id":{"type":"string"},"amount_paid":{"type":"number"}}}`, the checker URL `http://127.0.0.1:8587/`, the public key, and the claim `amount_paid` paired with the fact `amount_paid`. When it is saved, the page shows its audiences and the stand-in's command.
   - Start the stand-in, in another terminal: `docker compose -f deploy/quickstart/compose.yaml exec pgmandate /pgmandate checker -tenant <tenant> -audience <check audience> -facts /facts/facts.json`. Stop the receiver and start it again with both actions' audiences, separated by a comma.
   - Grant the agent `refunds.issue` with the condition `facts.amount_paid <= 50`, and propose four refunds, each with its own `idempotencyKey`:
     - `{"order_id":"ORD-1002","amount_paid":35}` is carried out: the record agrees, and 35 is within the limit.
     - `{"order_id":"ORD-1003","amount_paid":25}` waits: the record says 30. Both are within the limit, so only the pairing stops it: a claim that differs from the record is never taken on trust.
     - `{"order_id":"ORD-1001","amount_paid":240}` waits: the claim is true, and 240 is over the limit. The condition reads the record, not the claim, so claiming less would not get past it either.
     - `{"order_id":"ORD-9999","amount_paid":20}` waits: the file holds no such order.
   - The stand-in prints each check and what it answered.

The passwords are fixed in the compose file: it is for trying pgmandate out, and CI walks the same path. [docs/running.md](docs/running.md) is how to run it for real, and how to do all of this from the command line.

### Watch the demo

With Go 1.27 and Docker, the demo shows the whole protocol in the terminal in about a minute:

```sh
make up      # Postgres on 127.0.0.1:5433
make demo
```

An agent proposes over MCP, as any MCP client would, and you see what happens to each proposal:
- a ticket goes through under a mandate and is delivered, signed;
- a close and a refund wait for a person;
- the budget runs out;
- a new agent in a dry run is recorded, and nothing is carried out;
- a proposal nobody decides expires;
- and Postgres refuses five changes that no rule allows, sent straight to the database over the server's own role, as the system, the tenant's owner and the agent.

Then `make run` (it also needs Node 22 and pnpm 10) and open http://127.0.0.1:8585 as `alice@acme.example`: the inbox is as the demo left it. [docs/running.md](docs/running.md#the-demo-step-by-step) goes through it step by step.

## Your stack

pgmandate brings its own Postgres. That is the one thing it asks of your stack, and it can be a small managed instance kept for pgmandate alone. Everything else stays as it is:

| Part | What it needs |
|---|---|
| pgmandate | One container, `ghcr.io/andreas-lindfalk/pgmandate`. |
| Its database | A Postgres, tested on 18: a database on a server you already run, or a small managed one (Cloud SQL, RDS, Azure). Setup needs no superuser. |
| Your agents | Any language and framework, over MCP or JSON over HTTP. |
| Your receivers | Any language. The contract is HTTPS, JSON and an Ed25519 signature ([docs/receivers.md](docs/receivers.md)). |
| Your systems | Any database: MySQL, Spanner, Oracle, Postgres or none. Run as a service, pgmandate never touches them; the receivers do. |
| Your people | The web UI, or your own admin tool over the people API. Sign-in is through your OpenID Connect provider. |

Which form fits:

- **Go and Postgres:** run it as a service, or embed it, so that the decision and your own write commit in one transaction.
- **Postgres, another language:** run it as a service, with its database on your Postgres server.
- **No Postgres, any language,** such as Java and MySQL: run it as a service with a small Postgres of its own. A Java team writes its receivers in Java; Ed25519 is in the JDK from version 15. [docs/scope.md](docs/scope.md#on-a-stack-without-postgres-or-go) walks through it.
- **In process, in another language:** not possible. pgmandate is a Go library or a service, and the service is the way in.

## Why Postgres

**Why a database at all.** The decision, the budget it spends, the delivery it records and the log event commit in one transaction, or not at all, so two servers cannot both spend the last of a budget. The rules hold on every path that writes, whether the server, a Go service that embeds pgmandate, or the command line, so a bug in the service cannot record what they refuse. The tests check this by writing to the database directly, past the Go code. And the record of who allowed what is in a database you run, back up and audit yourself. When it is a Postgres kept for pgmandate alone, that record is also apart from your systems' data, out of reach of a bug or a person with access only to them.

**Why Postgres, and not MySQL, Spanner or SQLite.** The second gate is built from features that Postgres has together and the others lack:

- **Row level security.** Thirteen policies keep each tenant's rows apart from the server's own role, not only in its queries. MySQL and SQLite have no row level security.
- **Triggers that can refuse.** Thirty-six triggers in PL/pgSQL check each proposal, decision, mandate, check of facts and log entry, and refuse with their own message. They read who is acting from a scope the transaction declares with `set_config`, which lasts for that transaction and no longer. Spanner has no triggers.
- **The rule, in the database.** A mandate's condition is kept as a plan in `jsonb`. Postgres checks the plan when the mandate is granted, and evaluates it on the payload actually executed and the facts the decision cites.
- **The job queue in the same transaction.** Deliveries are jobs in [River](https://riverqueue.com), a queue built on Postgres, so a delivery's job commits with its decision or not at all.
- **It runs everywhere.** Every cloud offers it managed, setup needs no superuser, and it runs on-premise and in a test container, with no licence to buy.

So the store is not pluggable: the database as a second gate is the point. Nor is pgmandate a Postgres extension. It is a server that keeps its tables in schemas of their own, in a database of yours: on a Postgres server you already run, or on one kept for it.

## What it protects against, and what it does not

It protects against mistakes: a bug in the service, an agent proposing outside its mandate, a decision made twice, and, as long as the receiver keeps its delivery ids and the deadline, a decision carried out twice or too late. It does not protect against:

- **A compromised server.** The database trusts the scope each transaction declares (tenant, actor, the proposal being executed). Whoever can run their own SQL as the server's role can declare any scope.
- **Whoever holds the signing key.** It can make any receiver act. It is kept out of the database, in your secret store.
- **The database owner,** who can change the rules and rebuild the log. Keep the log's head somewhere else and check it with `pgmandate verify -head`, and run the server without the owner's credentials, as [docs/running.md](docs/running.md#running-it) describes.
- **An agent that still has its credentials,** or one whose claims nobody checks. A condition over the payload decides on what the agent wrote; a checker's facts, and the receiver when it writes, check it against your records.
- **A checker that is wrong, or whose key is taken.** Facts are what the checker's records say, signed by a key the action's owner set. Its key is as sensitive as the receiver's credential.

[docs/threat-model.md](docs/threat-model.md) lists what holds, where, and the known gaps.

## Is it for you?

It is for teams that let agents make consequential changes, such as refunds, account changes or messages that leave the company, in any language and with any framework. It is not a gateway, an identity provider, a policy engine or an agent framework; it works next to them. It governs changes, not reads, and suits consequential actions rather than a tight loop of small tool calls.

What it asks of you:

- **One Postgres, for pgmandate.** Managed is fine. Your own systems stay on whatever database they use ([Your stack](#your-stack)).
- **Take the agent's credentials away.** pgmandate means something only when the agent has no other way to act. That is an organisational change, not an install, and the dry run is how to get there.
- **A receiver per system.** It verifies the signature, does nothing twice, checks the facts and writes. [examples/refunds](examples/refunds) does this in about a hundred lines of Go, comments aside.
- **A checker, for rules that decide on facts.** Optional, read-only, and it can stand beside the system before any receiver writes. [examples/checker](examples/checker) does the protocol; you write the function that reads your records.
- **Ids, not personal data, in payloads.** Payloads are kept for the life of the tenant and cannot yet be erased one by one, so refunds, cancellations and other actions on ids make the best first pilot.
- **Budgets count executions, not amounts.** A condition limits each proposal, so a mandate that limits an amount needs a budget that bounds the sum. A budget in money is on the roadmap.
- **It fails closed.** When pgmandate is down, governed changes stop; plan a manual path.
- **Several instances on one database** are tested to hold decisions, budgets, limits and the log between them. There is no guidance yet for high availability.

[Piloting it](docs/scope.md#piloting-it) says what a team does, and when a pilot is done.

## Connect an agent

An agent needs the MCP address and its token. In Claude Code:

```sh
claude mcp add --transport http pgmandate http://127.0.0.1:8585/mcp --header "Authorization: Bearer mnd_..."
```

The server tells the agent how to work with it: list the actions, propose with an idempotency key and its reasons, and read the outcome. `propose` answers at once, or within two seconds when a mandate allows it; a proposal that waits for a person is read again later with `get_proposal`. [docs/agents.md](docs/agents.md) has the rest: other MCP clients, the same contract as JSON over HTTP, limits, the dry run, and how a repeated call is recognised.

## Write a receiver

A receiver verifies the signature, accepts only its own audience and tenant, does nothing twice and nothing after the deadline. In Go, [examples/webhook](examples/webhook) does all of that, and what you write is the check of the facts, the write and the answer:

```go
const keysUrl = "https://pgmandate.example/.well-known/pgmandate-keys"
keys, err := sign.Fetch(ctx, http.DefaultClient, keysUrl)
if err != nil {
	log.Fatal(err)
}
receiver := webhook.NewReceiver(keys)
receiver.Refresh = func(ctx context.Context) (sign.KeySet, error) { return sign.Fetch(ctx, http.DefaultClient, keysUrl) } // after a rotation, and every five minutes so a dropped key is revoked
receiver.Trust(audience, tenantId) // what defining the action printed, never taken from the request
receiver.Handle = func(d webhook.Received) (any, error) {
	var refund Refund
	if err := json.Unmarshal(d.Payload.Proposal.Payload, &refund); err != nil {
		return nil, fmt.Errorf("%w: not a refund", webhook.ErrRefused)
	}
	order, ok := shop.Order(refund.OrderId) // the agent's claims, against your records
	if !ok || refund.AmountCents > order.Refundable() {
		return nil, fmt.Errorf("%w: the payload does not match the order", webhook.ErrRefused)
	}
	return shop.Refund(order, refund.AmountCents, d.DeliveryId) // done: the result is kept and shown to the agent
}
http.ListenAndServe(":8586", receiver)
```

Any language works: the contract is plain HTTPS, JSON and Ed25519, with a JSON Schema and a known answer to test against. [docs/receivers.md](docs/receivers.md) is the contract, step by step.

## Add a checker

A checker lets a mandate decide on what your system holds. Give the action a facts schema, the checker's address and its public key, and pair the claims that must match (`pgmandate action define … -facts-schema '{…}' -check-url https://… -fact-keys <key> -fact-pairs amount=amount_paid`, or the action form in the UI).

**Try it before you write one.** `pgmandate checker` is a stand-in: it verifies each check as a checker must, and answers from a file of records you write, looked up by one field of the payload. `pgmandate checker key` makes its key and prints the public half for `-fact-keys`; defining the action then prints the command that starts it. It is for trying rules on facts, not for production: its facts are a file's, always answered as a replica's, and it has no history. When a real checker takes over, replace the stand-in's key on the action; do not add the new key beside it.

**Then write the real one.** In Go, [examples/checker](examples/checker) verifies each check and signs the answer; what you write is the read:

```go
c, err := checker.New(checker.Config{
	Audiences: map[string]string{"orders.refund": audience}, // what defining the action printed
	TenantId:  tenantId,
	Keys:      keys,   // pgmandate's published keys, as for a receiver
	Signer:    signer, // the checker's own key; its public half is set on the action
	Source:    sign.SourceSystemOfRecord,
	Facts: func(ctx context.Context, check sign.Check) (any, any, error) {
		order, ok := shop.Order(orderIdIn(check.Payload)) // read only, never write
		if !ok {
			return nil, map[string]any{"code": "no_such_order"}, nil // a refusal: a person decides
		}
		return map[string]any{"amount_paid": order.Paid, "order_age_days": order.AgeDays()}, nil, nil
	},
})
```

A mandate can then say `facts.amount_paid <= 50 && facts.order_age_days <= 30`, and an action can be held to facts only. [docs/receivers.md](docs/receivers.md#writing-a-checker) has the contract and what to make a fact.

## Why not an API key and an approval step?

That works for one agent in one framework, but the agent still holds a key it could use without asking. Others close part of the gap:
- **Gateways** such as AWS's AgentCore Policy and the MCP gateways of TrueFoundry and Permit.io decide per call in front of the tool, and some let one approval cover the next minutes.
- **Governance libraries** such as Microsoft's Agent Governance Toolkit run policies, budgets and approvals inside the agent's own process.
- **Credential brokers** such as Auth0's Token Vault keep the key away from the agent.

A mandate is a different kind of permission: one row a named person granted, cited by every decision it allows, on a database the agent cannot reach, which enforces it again, conditions included, and which can decide on facts your own system signs rather than on what the agent claims. A condition that cannot be evaluated never allows. What pgmandate lacks is high availability and, today, a way in that needs no code. [docs/landscape.md](docs/landscape.md) sets out what others ship, as of November 2026.

## Documentation

**Start here**

| | |
|---|---|
| [docs/model.md](docs/model.md) | How it works, on one page: four nouns, what happens to a proposal, the three switches, the steps to take |
| [docs/agents.md](docs/agents.md) | Connecting an agent, the contract, why a proposal waits, the dry run, and doing it once |
| [docs/receivers.md](docs/receivers.md) | Writing a receiver, the delivery contract step by step, and writing a checker |
| [docs/running.md](docs/running.md) | The demo step by step, your own tenant from the command line, running it for real, the settings, managed Postgres, watching it and its alerts, backup and restore, releasing |
| [examples/](examples/README.md) | A reference receiver, a refunds receiver that checks the agent's claims, a reference checker, and a Go service that embeds pgmandate |

**Reference and security**

| | |
|---|---|
| [docs/scope.md](docs/scope.md) | The long description: what it is and is not, [the terms](docs/scope.md#the-terms), the rules on the payload, where it fits, and [piloting it](docs/scope.md#piloting-it) |
| [docs/threat-model.md](docs/threat-model.md) | The rules, what holds them, and what does not |
| [docs/design.md](docs/design.md) | How the parts fit |

**How it came to be**

| | |
|---|---|
| [docs/roadmap.md](docs/roadmap.md) | What comes next |
| [docs/feedback.md](docs/feedback.md) | Feedback from use, point by point, and what became of each |
| [docs/decisions.md](docs/decisions.md) | Why it is built this way, by date |
| [docs/design-facts.md](docs/design-facts.md), [docs/design-plain-setup.md](docs/design-plain-setup.md), [docs/design-overview.md](docs/design-overview.md) and the other design notes | Each larger change, as it was designed and built |

## Contributing

`modules/` holds the domain, `pkg/` the shared plumbing, `schema/` the migrations, `api/` the people's API, `modules/agentapi` the agent contract and `mcp/` its MCP door, and `web/` the UI. [AGENTS.md](AGENTS.md) has the conventions. Questions and pilots start with an issue; security reports go through [SECURITY.md](SECURITY.md).

Andreas Lindfalk. Apache-2.0, see [LICENSE](LICENSE).
