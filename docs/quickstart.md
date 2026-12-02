# The quickstart, step by step

Twenty minutes with only Docker: a tenant set up from one file, an agent that proposes, a person who decides, a mandate that then decides in her place, and a rule that rests on what a system confirms. CI walks the same path on every change (`deploy/quickstart/smoke.sh`).

It is for trying pgmandate out. The database passwords are fixed in the compose file, which is safe only because Postgres is reachable from that compose network alone. [running.md](running.md) is how to run it for real, and how to do all of this without Docker.

## Start it

```sh
git clone https://github.com/andreas-lindfalk/pgmandate && cd pgmandate
docker compose -f deploy/quickstart/compose.yaml up
```

This pulls the published image and a Postgres, and serves the UI on http://localhost:8585, on this machine only. The quickstart needs the image of 0.3.0 or later; on a clone that is ahead of the latest release, add `--build` to build the image from the clone.

Open the setup link the server prints, name your organisation and yourself, and you are its owner.

Every command below runs inside the container. `pgm` stands for:

```sh
docker compose -f deploy/quickstart/compose.yaml exec pgmandate /pgmandate
```

The two files you edit are on your own machine, in `deploy/quickstart/`: the container reads that folder as `/quickstart`. On Linux, keep them readable by everyone (`chmod a+r`), since the container reads them as another user.

## 1. Apply the setup

The setup is one file, [deploy/quickstart/setup.yaml](../deploy/quickstart/setup.yaml): what can be carried out, who proposes, and what runs without a person.

```sh
pgm apply -as <your email> -f /quickstart/setup.yaml
```

It prints what it will change, an action `tickets.create` and an agent `helpdesk-bot`, asks once, and makes the changes as you. Under *Next, by hand* it prints the next two commands, filled in. Everything it does can also be done by hand in the UI, on *Actions* and *Agents*.

## 2. Start a receiver

A receiver is the small service next to your system that holds its credential and carries a decision out. This one stands in for it and prints what it is sent. In another terminal:

```sh
pgm receiver -tenant <tenant> -audience <audience>
```

A receiver accepts only deliveries for its tenant and its audience, which is why apply prints both.

## 3. Give the agent a token

```sh
pgm agent token -as <your email> -agent helpdesk-bot
```

The token is shown once. It is all the agent holds: a token for pgmandate, and no credential for the helpdesk.

## 4. Propose, and decide

As the agent, [connect an MCP client](agents.md#connecting-an-agent), or send one request:

```sh
pgm propose -token <token> -action tickets.create -title "Printer jams" \
  -rationale "Three reports from floor 3." -payload '{"subject":"Printer jams"}'
```

The same over HTTP, from your own machine:

```sh
curl -s http://localhost:8585/mandate.agent.v1.AgentService/Propose -H "Authorization: Bearer <token>" -H "Content-Type: application/json" \
  -d '{"action":"tickets.create","title":"Printer jams","idempotencyKey":"try-1","rationale":"Three reports from floor 3.","payloadJson":"{\"subject\":\"Printer jams\"}"}'
```

Over HTTP, every proposal needs an `idempotencyKey` of its own, such as `try-2` for the next one: the same key again returns the first proposal, as it stands now, and proposes nothing. `pgm propose` makes a new key each time.

No mandate covers it yet, so it waits in the *Inbox*, which says why. Approve it there, and the receiver prints the signed delivery.

## 5. Add a mandate, and review it before it applies

In the setup file, remove the `# ` from the lines under *Mandate*. Then look before you apply:

```sh
pgm plan -as <your email> -f /quickstart/setup.yaml
```

The plan says in words what would change, and changes nothing: one mandate, for `tickets.*`, up to low risk, 10 a month.

```sh
pgm apply -as <your email> -f /quickstart/setup.yaml
```

Propose again. It is carried out at once, and the decision names the mandate that allowed it. The *Overview* says what happened: what ran without a person, what waits and why, and what needs you.

## 6. Decide on facts

A mandate so far decides on what the agent wrote. A **checker** beside your system signs what your records hold, and a mandate can decide on that instead. A stand-in checker answers from a file of records, [deploy/quickstart/facts/facts.json](../deploy/quickstart/facts/facts.json), so this can be tried without writing one.

1. Make the stand-in's key. It prints a public key:
   ```sh
   pgm checker key
   ```
2. In the setup file, remove the `# ` from the lines under both *Facts* comments, put the public key in, and apply. The plan shows an action `refunds.issue`, checked on facts, and a mandate that allows a refund only when `facts.amount_paid <= 50`.
   ```sh
   pgm apply -as <your email> -f /quickstart/setup.yaml
   ```
3. Start the stand-in, in another terminal:
   ```sh
   pgm checker -tenant <tenant> -audience <check audience> -facts /quickstart/facts/facts.json
   ```
   Stop the receiver and start it again with both actions' audiences, separated by a comma.
4. Propose four refunds with `-action refunds.issue`, each with its own title (and, over HTTP, its own `idempotencyKey`):

   | Payload | What happens |
   |---|---|
   | `{"order_id":"ORD-1002","amount_paid":35}` | Carried out: the record agrees, and 35 is within the limit. |
   | `{"order_id":"ORD-1003","amount_paid":25}` | Waits: the record says 30. Both are within the limit, so only the pairing stops it: a claim that differs from the record is never taken on trust. |
   | `{"order_id":"ORD-1001","amount_paid":240}` | Waits: the claim is true, and 240 is over the limit. The condition reads the record, not the claim, so claiming less would not get past it either. |
   | `{"order_id":"ORD-9999","amount_paid":20}` | Waits: the file holds no such order. |

The stand-in prints each check and what it answered. It is for trying rules on facts, not for production: [receivers.md](receivers.md#writing-a-checker) is how to write a real one.

## Where next

- [model.md](model.md): the whole model on one page.
- [agents.md](agents.md): connecting your own agent.
- [receivers.md](receivers.md): writing a receiver and a checker.
- [running.md](running.md): your own tenant from the command line, and running it for real.
