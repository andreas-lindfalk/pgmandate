# Running pgmandate

From a first tenant on your own machine to a server you run for real, and how a release is made. The front page is the [README](../README.md).

## The demo, step by step

`make demo` sets up a tenant, an owner, an agent, four webhook actions and a mandate, with a small receiver standing in for a helpdesk. The agent then proposes over MCP, exactly as any MCP client would. The demo prints fourteen steps:

1. The setup: tenant, owner, agent, four actions, one mandate for `tickets.*` up to low risk with a budget of three executions a month.
2. The agent asks what it may do.
3. A ticket within the mandate is allowed at once, delivered with a signature the helpdesk verifies, and the helpdesk's answer comes back to the agent. Sent again under the same key, it is a repeat, and nothing is done twice.
4. Closing a ticket is medium risk, above the mandate: it waits for a person, and the reason is recorded.
5. A call-back is outside the mandate, and its action lets a proposal wait only one minute. Nobody will decide it.
6. A ticket whose text matches a known attempt to steer a model is flagged, high risk, and waits.
7. A refund is high risk, and high risk is never delegated: it waits.
8. Two more tickets use up the budget; the next one waits. One delivery is made to fail once, to show the retry.
9. The owner approves one waiting proposal and rejects another.
10. A second agent, new and so in dry run, proposes over MCP: a mandate would allow one proposal, and nothing is delivered or spent; the owner dismisses the other. In the inbox, a person can say what they would have done with either.
11. The call-back's minute is up. The agent reads it as expired, the owner can no longer approve it, and nothing is delivered.
12. Five statements that no rule allows are sent straight to Postgres, as the system, the owner and the agent. Each is refused, with the database's own message.
13. The log verifies.
14. The first decided proposal is shown as it is exported.

It ends with the commands for what to do next:

- `make run`, open http://127.0.0.1:8585, sign in as `alice@acme.example`, and you are in the inbox the demo left behind.
- The demo's receiver stops with the demo. Start the one it prints (`go run ./cmd/pgmandate receiver ...`) in another terminal, so that what you approve has somewhere to land. Without it a delivery retries and then shows as not delivered, and you can send it again before its deadline.
- The token the demo prints connects your own agent ([agents.md](agents.md)). Its budget is spent, so grant a new mandate in the UI to see proposals go through by themselves.

Each `make demo` adds another tenant with the same name; `make reset` starts clean.

`make demo-large` seeds one tenant, *Harbor Analytics*, with a tenant's volume, to try the web UI on: 5,000 proposals from four agents over eight actions, about 20,000 events, and every outcome the record can hold. It takes about three minutes, and runs through the agent contract and a receiver and a checker of its own, which stop when it ends; then `make run` and sign in as `maya@harbor.example` (owner) or `tom@harbor.example` (reviewer). `make test-e2e` runs the browser tests of the lists and the decision panel against that server ([web/e2e](../web/e2e)); CI runs them on the same tenant of 5,000 proposals.

## The quickstart's sign-in

The Docker quickstart's setup link works once, for 30 minutes, and only while nothing is set up; a restart prints a new one. When your session runs out, get back in with a single-use link:

```sh
docker compose -f deploy/quickstart/compose.yaml exec pgmandate /pgmandate sign-in-link -tenant <id> -email <you>
```

`deploy/quickstart/smoke.sh` walks the quickstart through the APIs, a receiver in the container included, and CI runs it.

## Your own agent, your own system

From the repository, as the first owner:

```sh
make up && make migrate                    # Postgres, and the schema and the app role in it
go build -o pgmandate ./cmd/pgmandate      # the command line, as ./pgmandate in any terminal here

./pgmandate tenant create -name Acme -owner alice@acme.example -owner-name Alice
# tenant 7d0c…-…  (Acme)
# owner  …
T=<the tenant id it printed>

# What the agent may ask for, and where it goes. It prints the action's audience.
./pgmandate action define -tenant $T -as alice@acme.example -key tickets.create -risk low -may-execute \
  -url http://127.0.0.1:8586/ -schema '{"type":"object","required":["subject"],"properties":{"subject":{"type":"string"}}}'

./pgmandate agent create -tenant $T -as alice@acme.example -name helpdesk-bot -mode live   # prints the agent id and its token
./pgmandate grant -tenant $T -as alice@acme.example -agent <agent id> -actions 'tickets.*' -max-risk low -budget 20 -policy "AI policy v1"

make run                                   # then connect the agent (agents.md)
./pgmandate receiver -tenant $T -audience pgm:...   # in another terminal, once the server runs: your system, for now
```

Locally the server makes its signing key once, in `.local/signing-key`, and the receiver fetches its public half from the running server.

The agent's `tickets.create` proposals are now allowed and delivered, twenty a month; everything else waits in the inbox at http://127.0.0.1:8585. Without `-may-execute` a person always decides, and without `-agent` a mandate covers every agent of the tenant. `./pgmandate explain -tenant $T` says, for each agent and action, whether it runs without a person, and if not, why. Defining an action again changes only the flags it is given: every setting left out keeps what the action has, and a new action takes the defaults. To turn delegation off, say so: `-may-execute=false`. `./pgmandate actions -tenant $T -json` prints each action whole. A grant that would allow nothing as written, such as a pattern that names no action or a risk below every action it covers, is refused with the reason, unless you add `-anyway`. Replace the receiver with your own ([receivers.md](receivers.md)).

Once there is a record, `pgmandate try` with a grant's flags, less `-policy`, `-days` and `-department`, says what a mandate would have done to the proposals already made before you grant it, and how that compares with what people decided ([design-trying.md](design-trying.md)). `-since` and `-until` narrow it to a window.

**Examples a mandate carries.** A grant may carry examples: payloads the mandate must allow, and payloads that must wait for a person, each judged as an execution would judge it under this mandate alone ([design-try-second-round.md](design-try-second-round.md#6-tests-a-mandate-carries)). They are a YAML or JSON list, as a setup file writes them. For a mandate over an action whose payload has an order id and an amount:

```yaml
# examples.yaml
- name: the limit itself
  payload: {order_id: O-1, amount: 50}
  expect: allow
- name: a cent over
  payload: {order_id: O-2, amount: 50.01}
  expect: wait
  because: condition_not_met          # left out, any reason to wait will do
```

```sh
./pgmandate grant -tenant $T -as alice@acme.example -actions orders.refund -budget 20 -policy "AI policy v1" \
  -condition 'payload.amount <= 50' -examples examples.yaml
./pgmandate examples -tenant $T -mandate <mandate id>                                          # each, and whether it holds
./pgmandate examples -tenant $T -as alice@acme.example -mandate <mandate id> -f examples.yaml  # set in place; [] removes them
```

An example that does not hold refuses the grant, each printed on its line, and `-anyway` does not pass it: the way on is to change the condition or the example. An example whose payload does not fit the action's schema is refused, whatever it expects. Set with `examples -f`, they replace the mandate's examples in place: it stays in force, and its budget and "at most" keep counting. An action defined again so that an example that must wait would be allowed is refused; one made stricter is defined, and `action define` and `pgmandate mandates` say which examples no longer hold. An `action` may be left out of an example when the mandate covers one action, and `facts` give an action that declares facts its facts, taken as attested now. Every person of the tenant sees the examples, so use made-up ids in them, never a real customer's.

A new agent starts in a dry run unless it is created with `-mode live`: see [a dry run first](agents.md#a-dry-run-first).

**A rule on facts, before a checker exists.** `pgmandate checker` stands in for a checker as `pgmandate receiver` does for your system: it answers each check from a file of records you write ([design-checker-standin.md](design-checker-standin.md)).

```sh
./pgmandate checker key                    # makes its key once, in .local/checker.key, and prints the public key
./pgmandate action define -tenant $T -as alice@acme.example -key refunds.issue -risk low -may-execute \
  -url http://127.0.0.1:8586/ -schema '{"type":"object","required":["order_id","amount_paid"],"properties":{"order_id":{"type":"string"},"amount_paid":{"type":"number"}}}' \
  -facts-schema '{"type":"object","properties":{"order_id":{"type":"string"},"customer_id":{"type":"string"},"amount_paid":{"type":"number"}}}' \
  -check-url http://127.0.0.1:8587/ -fact-keys <the public key> -fact-pairs amount_paid=amount_paid
# prints both audiences, and the two commands below filled in

./pgmandate checker -tenant $T -audience <check audience> -facts facts.json   # in another terminal
# Stop the receiver from before and start it again with both actions' audiences:
./pgmandate receiver -tenant $T -audience <the tickets.create audience>,<the refunds.issue audience>

./pgmandate grant -tenant $T -as alice@acme.example -agent <agent id> -actions refunds.issue -max-risk low -budget 20 -policy "AI policy v1" \
  -condition 'facts.amount_paid <= 50'
```

`facts.json` holds the records per action key, each picked by one field of the payload. This is the quickstart's, [deploy/quickstart/facts/facts.json](../deploy/quickstart/facts/facts.json):

```json
{
  "refunds.issue": {
    "by": "order_id",
    "records": {
      "ORD-1001": { "order_id": "ORD-1001", "customer_id": "C-17", "amount_paid": 240 },
      "ORD-1002": { "order_id": "ORD-1002", "customer_id": "C-18", "amount_paid": 35 },
      "ORD-1003": { "order_id": "ORD-1003", "customer_id": "C-19", "amount_paid": 30 }
    }
  }
}
```

Then propose as the agent, and see the four outcomes:

```sh
./pgmandate propose -token <the agent's token> -action refunds.issue -title "Refund ORD-1002" -rationale "Returned." -payload '{"order_id":"ORD-1002","amount_paid":35}'
# executed: the record agrees with the claim, and 35 is within the mandate's 50
./pgmandate propose -token <the agent's token> -action refunds.issue -title "Refund ORD-1003" -rationale "Returned." -payload '{"order_id":"ORD-1003","amount_paid":25}'
# waits (facts_mismatch): the agent claims 25, the record says 30. Both are within 50: only the pair stops it
./pgmandate propose -token <the agent's token> -action refunds.issue -title "Refund ORD-1001" -rationale "Returned." -payload '{"order_id":"ORD-1001","amount_paid":240}'
# waits (condition_not_met): the claim is true, and 240 is over the limit. The condition reads the record,
# not the claim, so a claim of less would not get past it either
./pgmandate propose -token <the agent's token> -action refunds.issue -title "Refund ORD-9999" -rationale "Returned." -payload '{"order_id":"ORD-9999","amount_paid":20}'
# waits (facts_missing): the file holds no such order, so the stand-in refuses the check
```

The stand-in prints each check and the record it answered, or why it refused. It does not know which claims are paired with which facts, so a mismatch shows as the record it answered: that the claim disagrees is said in the inbox and by `./pgmandate proposals -tenant $T`.

- The file is read on every check, so an edit changes the next answer. A file caught half way through a save answers nothing, and pgmandate asks again. A record or an action written twice is refused, since one of the two would be answered without a word.
- A payload that names no record is refused, and the proposal waits for a person: a record is never filled in from what the agent claims.
- It answers as a replica, never as the system of record, so an action defined with `-facts-from-record` is never allowed, live, on a file.
- It has no history: a check as of a past time is refused, so a `try` or a replay over past proposals gets no facts from it.
- Only `checker key` makes the key. The stand-in started where there is none says so and stops, so it never signs with a key the action does not trust; name the file with `-key-file` when you start it from another folder.
- It fetches pgmandate's keys when it starts: start it again after the server's signing key is rotated.
- It is not a checker for production. When a real one takes over, give the action the real checker's key in place of the stand-in's (`-fact-keys` replaces the list); `pgmandate actions` shows whose keys an action trusts.


## The setup as a file

A tenant's actions, agents and mandates can be kept in one file, reviewed before it applies, and applied as a person ([design-apply-file.md](design-apply-file.md)). It holds no secret and names no tenant, so one file sets up a test tenant and the real one.

```sh
./pgmandate setup -tenant $T > setup.yaml                         # the tenant as it is, as a file
./pgmandate plan  -tenant $T -f setup.yaml                        # what applying would change, in words; nothing is changed
./pgmandate apply -tenant $T -as alice@acme.example -f setup.yaml # the plan, one question, and the changes, as Alice
./pgmandate agent token -tenant $T -as alice@acme.example -agent helpdesk-bot   # apply hands out no token
```

In place of `-tenant`, `-as` finds the one tenant that person belongs to. [deploy/quickstart/setup.yaml](../deploy/quickstart/setup.yaml) is a whole file to start from:

```yaml
version: 1
actions:
  - key: tickets.create
    risk: low
    without_a_person: true          # a mandate may allow it
    url: https://helpdesk.example/hooks/pgmandate
    schema_file: schemas/ticket.json   # or schema: {…} in place
agents:
  - name: helpdesk-bot
    mode: live                      # or dry_run; always said
mandates:
  - agent: helpdesk-bot             # left out: every agent of the tenant
    actions: [tickets.*]
    budget: 20                      # executions a month
    policy: AI policy v1
    until: 2027-03-01               # the last day it holds
```

Limits beside the budget are three more keys, each optional: `key_field` and `per_key` on an action, and `at_most` on a mandate. Here they are in a whole file, for at most one refund per customer in 90 days without a person, and at most 20 refunds in any hour under this mandate:

```yaml
version: 1
actions:
  - key: refunds.issue
    risk: low
    without_a_person: true
    url: https://shop.example/hooks/pgmandate
    schema:
      type: object
      required: [customer_id, order_id]     # the key field must be required
      properties:
        customer_id: {type: string, pattern: "^C-[0-9]+$"}   # a text key gets a pattern: keys are compared exactly
        order_id: {type: string}
    key_field: customer_id                  # whom a proposal is for
    per_key: {at_most: 1, window: 90d}      # the action's cap: it binds every mandate, and a person can still approve
agents:
  - name: refund-bot
    mode: live
mandates:
  - agent: refund-bot
    actions: [refunds.issue]
    budget: 200
    at_most:
      - {count: 20, window: 1h}             # this mandate's own executions, up to three of these
    policy: AI policy v1
    until: 2027-03-01                       # at most 366 days from the grant
```

A mandate may carry `examples`, as `grant -examples` takes them; the plan judges each against the actions as the file will leave them, and says what it would do:

```yaml
mandates:
  - agent: refund-bot
    actions: [refunds.issue]
    budget: 200
    condition: payload.customer_id != "C-1000"
    policy: AI policy v1
    until: 2027-03-01
    examples:                               # made-up ids, never a real customer's
      - name: an ordinary refund
        payload: {customer_id: C-1, order_id: O-1}
        expect: allow
      - name: the house account
        payload: {customer_id: C-1000, order_id: O-2}
        expect: wait
        because: condition_not_met
```

The second refund for a customer within 90 days then waits for a person with `key_limit_reached`, whoever allowed the first, a person included; `pgmandate proposals -status pending` and the inbox say which customer and what was carried out for them. [model.md](model.md#terms) has the terms, and [design-limits-per-key.md](design-limits-per-key.md) what is counted and how.

A window is a whole number and `m`, `h` or `d`, a day being 24 hours. On the command line they are `action define -key-field customer_id -per-key 1/90d`, `grant -at-most 20/1h` and `try -at-most 20/1h`.

- **Every change is the one a person makes by hand:** the same checks, the same events, recorded as the person who applied. Only an owner applies.
- **Mandates are exact.** A mandate in force that the file does not have is revoked. A mandate whose terms changed is revoked and granted anew, and the new one's budget and its "at most" count from zero. The plan says both before anything is done. An action's cap per key is not a mandate's, and what was carried out for a key stays counted.
- **A mandate's examples are not among its terms.** Changed in the file, they are set in place on the mandate in force, which keeps its id, its budget and its "at most"; the plan says which it gains, changes and loses. Payloads and facts are compared as JSON, and the order examples are written in changes nothing. Apply drops the examples the file removes or changes before it changes any action, and sets the file's after the grants, so a file that loosens an action together with the example that said it must not goes through.
- **An example that does not hold stops the apply,** for a mandate granted and for one whose examples are set, and `anyway: true` does not pass it. Examples left as they are on a mandate that stays stop it only when an action the file changes would let one that must wait be allowed, as defining that action would be refused; an action made stricter, so that one that must be allowed would wait, is said under "to know", and applied.
- **Actions and agents the file does not have are left,** and listed. `-prune` removes such actions and revokes such agents; a revoked agent is not brought back.
- **The plan asks the grant's own checks,** over the actions as the file will leave them: a mandate that would allow nothing as written, or a condition its actions' schemas do not fit, stops the apply, unless the mandate says `anyway: true`.
- **A key the file's version does not know is an error,** never ignored: a misspelt `condition` must not grant a mandate without one.
- **It is not all or nothing.** Each call is its own transaction, as by hand. They are made in an order that holds if one fails: every mandate that goes or changes is revoked first, an agent leaving live mode leaves and a lowered limit is lowered next, then actions change, then agents go live and limits are raised, and every mandate that comes or changed is granted last. So whatever runs without a person in between is allowed by the tenant as it was or by the file, never by a mix of the two. A changed mandate's actions wait for a person between its revoke and its grant. The plan run again shows what is left, and apply goes on from there.
- **Inside an entry, a key with nothing after it is an error,** not a key left out: `agent:` with its value commented away would otherwise mean every agent. What an example's `payload` and `facts` hold is theirs, as a schema's is: a `null` there is a value.
- **A condition that starts with `!` goes in quotes:** `condition: '!payload.flagged'`. Unquoted, YAML reads it as a tag with nothing after it, and the file is refused. True and false are written so (not `yes` or `on`), and whole numbers in plain digits.
- **A schema file is beside the setup file or below it.** One named with `..`, from the root, or through a link that leads out is refused: a schema is shown to everyone in the tenant and to its agents.
- **One apply of a tenant at a time.** A second one started meanwhile is refused; run it again when the first is done.
- **What is applied is what was shown.** If the tenant changes while the question stands, apply shows the plan as it is now and does nothing.
- **For a pipeline:** `apply -yes` skips the question, and `plan -fail-on-changes` exits with 2 when the tenant is not as the file says, such as after a change made by hand.
- **Not in the file:** people and sign-in, the notification address, and tokens.

## Running it

One image and one Postgres. Each release is published as **`ghcr.io/andreas-lindfalk/pgmandate:<tag>`**, such as `:v0.3.1`, and `:latest` follows the newest. It is built for linux/amd64 and linux/arm64, with the web app inside. Its entrypoint is the `pgmandate` command, so `docker run --rm ghcr.io/andreas-lindfalk/pgmandate:v0.3.1 version` prints the release; without arguments it serves.

The compose files run that image. A one-off `migrate` container holds the database owner's credentials; the server connects only as the application role:

```sh
export MANDATE_APP_PASSWORD=$(openssl rand -hex 16) MANDATE_OWNER_PASSWORD=$(openssl rand -hex 16)
export MANDATE_SIGNING_KEY=$(openssl rand -base64 32)
export MANDATE_VERSION=v0.3.1                         # the release to run: the image's tag
export MANDATE_OIDC_ISSUER=... MANDATE_OIDC_CLIENT_ID=... MANDATE_OIDC_CLIENT_SECRET=...
docker compose -f deploy/compose.yaml -f deploy/compose.server.yaml up -d   # --build builds this clone instead
```

Keep both passwords and the signing key, in an `.env` file next to the compose files or a secret store: the owner password is fixed when the database volume is first created, and each start of `migrate` sets the app role's password again. This stack has its own database volume, apart from the one `make up` uses. Dev login is refused here, since the server does not listen on loopback. Until a tenant exists, the server prints a single-use setup link to its log, valid for 30 minutes, and whoever opens it makes the first tenant and its owner: create the tenant right away, or open that link yourself. Without a provider, `pgmandate sign-in-link` in the `migrate` service gets a person back in (add `-e MANDATE_PUBLIC_URL=...` when the server is not at `http://127.0.0.1:8585`). A receiver on the same machine is `http://host.docker.internal:<port>` from inside the container, a private address that needs `MANDATE_ALLOW_PRIVATE_CONNECTORS=true`; on Linux the receiver must listen on `0.0.0.0` (`-addr 0.0.0.0:8586`) to be reached that way. Then create a tenant with its first owner:

```sh
docker compose -f deploy/compose.yaml -f deploy/compose.server.yaml run --rm \
  migrate tenant create -name "Acme" -owner alice@acme.example -owner-name Alice
```

The administrative commands act on the database as the application role: through `MANDATE_APP_DATABASE_URL` when it is set, otherwise at the address and with the app password worked out from the owner connection. Here they run in the `migrate` service.

From there the owner works in the UI. Locally the same command is `go run ./cmd/pgmandate tenant create ...`, and `go run ./cmd/pgmandate help` lists the rest.

| variable | meaning |
|---|---|
| `MANDATE_DATABASE_URL` | the owner connection, for `migrate`; defaults to the local Postgres |
| `MANDATE_APP_PASSWORD` | the password of the `mandate_app` role: given to the role `migrate` creates, and set on an existing one only when given. The default, `app`, is refused when the server listens beyond loopback |
| `MANDATE_CREATE_APP_ROLE` | default `true`: `migrate` creates `mandate_app` when it is missing. `false`: a DBA created it, and `migrate` only checks it. On Postgres 16 and later only whoever made a role may set its password, so leave `MANDATE_APP_PASSWORD` unset for a DBA's role |
| `MANDATE_REVOKE_PUBLIC_CREATE` | `true` revokes `CREATE` on the schema `public` from everyone. Off by default: Postgres 15 and later grant none, and a shared database may need it left alone |
| `MANDATE_OWNER_PASSWORD` | compose only: the database owner's password when its volume is first created, default `owner` |
| `MANDATE_AGENT_TOKEN` | the token `pgmandate propose` uses when `-token` is not given |
| `MANDATE_APP_DATABASE_URL` | connect as the app role directly. With it, and without the owner connection, `serve` does not migrate and never holds the owner's credentials. This is how to run it for real: `pgmandate migrate` as a separate step |
| `MANDATE_HTTP_ADDR` | where to listen, default `127.0.0.1:8585`. On Cloud Run, which sets `K_SERVICE` and `PORT`, it listens on that port on every interface when this is unset. A `PORT` anywhere else changes nothing |
| `MANDATE_LOG_FORMAT` | `text` (default) or `json`: one object a line with `severity` and `message`, the keys Cloud Logging reads. An error also carries the type Error Reporting picks up, which has not yet been checked against a live project |
| `MANDATE_PUBLIC_URL` | how the server is reached, for cookies and the sign-in redirect |
| `MANDATE_METRICS_ADDR` | serve the metrics page, for alerts, on this address of its own, such as `127.0.0.1:9585`. Off by default, and never on the address people and agents reach ([Watching it](#watching-it)) |
| `MANDATE_METRICS_TENANTS` | default `true`: the counts are labelled by tenant id, so tenant ids reach the metrics system and its series grow with the tenants. `false` sums them across tenants |
| `MANDATE_OIDC_ISSUER`, `MANDATE_OIDC_CLIENT_ID`, `MANDATE_OIDC_CLIENT_SECRET` | the sign-in provider. A person added by email is bound at their first sign-in to a tenant to the provider's identity for them, and from then on that identity, and no other with the same address, is them there |
| `MANDATE_OIDC_REDIRECT_URL` | default `<public url>/auth/oidc/callback` |
| `MANDATE_DEV_LOGIN` | `true` lets anyone sign in with an email. Refused unless the server listens on loopback, and then it answers only to requests for localhost |
| `MANDATE_SESSION_TTL` | default `168h` |
| `MANDATE_CLIENT_IP_HEADER` | the header trusted reverse proxies write the client's address in, such as `X-Forwarded-For`. Failed sign-ins and token checks are limited to twenty a minute per client address; without this header, behind a proxy every client shares the proxy's address and so one limit, and twenty bad tokens a minute from anyone lock out every person and agent. Set it only behind a proxy that writes it |
| `MANDATE_CLIENT_IP_HOPS` | where the client's address is in that header, counted from the right, default `1`: how many entries trusted proxies append. Anything further left is what the client wrote. Count entries, not proxies: a Google Cloud load balancer appends two, the client's address and then its own, so behind one it is `2` (from Google's documentation, not yet checked on a live deployment). Every request must come through all of them: a way around them, such as a service's own address left open, lets a client choose the address it is counted by |
| `MANDATE_ALLOW_PRIVATE_CONNECTORS` | `true` lets webhook connectors live on local and private addresses, for development and for an on-premise install. Off, a delivery to such an address is never sent, and ends *not sent* |
| `MANDATE_SIGNING_KEY` | the Ed25519 seed deliveries are signed with, 32 bytes in standard base64 (`openssl rand -base64 32`). Never stored in the database. Required unless the server listens only on loopback, where one is made once in `.local/signing-key` |
| `MANDATE_SIGNING_KEY_FILE` | the same, read from a file |
| `MANDATE_SIGNING_KEY_CREATE` | `true` makes the file named by `MANDATE_SIGNING_KEY_FILE` once, when it does not exist, with a new key readable only by its owner, as the quickstart does. Without it a missing file stops the server, so a mistyped path never makes a key receivers do not trust |
| `MANDATE_SIGNING_KEYS_PREVIOUS` | comma separated public keys, in standard base64, that are still published but no longer sign: how a key is rotated |
| `MANDATE_RECEIVER_ADDR` | where `pgmandate receiver` and the demo's receiver listen, default `127.0.0.1:8586` |
| `MANDATE_CHECKER_ADDR` | where `pgmandate checker`, the stand-in checker, listens, default `127.0.0.1:8587` |
| `MANDATE_CHECKER_KEY_FILE` | the file the stand-in checker's own key is kept in, made once by `pgmandate checker key`; default `.local/checker.key`, beside the local signing key, where git and an image build leave it out; the quickstart keeps it in its volume |

### On a managed Postgres

RDS, Aurora, Cloud SQL, AlloyDB, Azure, Supabase and Neon give you an admin role that is no superuser. Point `MANDATE_DATABASE_URL` at that admin, in a database it owns or may create in, and run `pgmandate migrate`. It creates `mandate_app` without the attributes only a superuser may set, or uses one a DBA made beforehand (`MANDATE_CREATE_APP_ROLE=false`). The admin owns the tables; the server connects as `mandate_app` only (`MANDATE_APP_DATABASE_URL`).

`migrate`, and `serve` when it starts, refuse to go on when `mandate_app` could get past the rules: when it may set `session_replication_role`, or is, or through membership can act as, a role that is a superuser, bypasses row level security, creates roles, replicates, is the service's admin (`rds_superuser`, `cloudsqlsuperuser`, `azure_pg_admin` and the like), is one of Postgres's own roles with the server's files or every table (`pg_execute_server_program`, `pg_read_all_data` and the like), or owns pgmandate's schemas or tables, or may truncate or add triggers to them (as `GRANT ALL ON ALL TABLES` allows), or may create a schema (as `GRANT ALL ON DATABASE` allows) or create in a schema other than `public`. The error says which. Each of these gets past row level security or the append-only guard, and a role a DBA set up for convenience often has one. `migrate` also warns when the role may create objects in the schema `public`.

### On Cloud Run

What holds today, and what does not yet:
- **The port** is read from `PORT`. `MANDATE_PUBLIC_URL` is required there, and must be the `https` address people reach the server at; the server refuses to start without it.
- **Logs** as JSON with `MANDATE_LOG_FORMAT=json`, which Cloud Logging reads by severity, the reason a server stopped at start and the setup link included. Errors carry the type Error Reporting picks up; that has not yet been checked against a live project, and while the database is unreachable the job queue logs an error about every half second, which Error Reporting would group. The metrics are on an address of their own ([Watching it](#watching-it)), which Cloud Run does not expose; scrape them with a sidecar, or alert on the WARN logs.
- **Health** at `/health` (and `/healthz`, which Cloud Run may reserve): it answers when the database does. The default startup probe, on the port, is enough: the server listens only once its database and role checks pass.
- **Behind a load balancer,** set `MANDATE_CLIENT_IP_HEADER=X-Forwarded-For` and `MANDATE_CLIENT_IP_HOPS=2` (the two entries the balancer appends; not yet checked on a live deployment), and set the service's ingress to *internal and Cloud Load Balancing*. That closes its own `run.app` address to the internet, though not to callers inside the project, such as Cloud Scheduler or the same VPC, which must go through the balancer too. A request that goes around it carries one entry fewer, and its client picks the address it is counted by. Without the header and the hops, every client shares the balancer's address and one limit on failed tokens.
- **One instance at least, with CPU always allocated.** The job queue sweeps every minute and sends deliveries, so the server cannot scale to zero.
- **Connections:** the pool takes as many as the instance has CPUs, at least four, unless `pool_max_conns` in `MANDATE_APP_DATABASE_URL` says otherwise. The job queue keeps one, and a try against the record takes at most a quarter of them. Size the pool, and Cloud SQL's connection limit, for every instance together.
- **Stopping:** Cloud Run kills a container ten seconds after asking it to stop, so on Cloud Run the server ends requests after two seconds and waits four for them and four for the job queue. A webhook call cut off then ends *unknown*, for a person to settle, as any attempt that may have been sent does.
- **The first tenant from a job,** with `pgmandate tenant create` as the owner, before the server first starts, so no setup link is printed to logs others can read.
- **The image mirrored** into your own registry and deployed by digest, not by tag.
- **Secrets** in Secret Manager, each readable only by the service accounts that need it: the signing key by the server's; the owner's credentials by the migration job's; and the application role's password by both, since the job creates the role with it and the server signs in with it. `migrate` refuses to create the role with the repository's default password on a database beyond the machine it runs on. The server never holds the owner's credentials, and the job never signs. Whoever can read the signing key can sign deliveries every receiver accepts, so deny it to developers' groups with a deny policy.
- **Upgrading:** run the migration job, then deploy the new revision (below). The old revision keeps serving while the job runs.
- **Not yet:** IAM database sign-in for the application role. Today it signs in with a password through the Auth Proxy or a private address. A tested setup with IAM sign-in is on the [roadmap](roadmap.md#before-an-agent-goes-live).

### Upgrading

**Migrate first, then deploy the new version.** `pgmandate migrate` says what it did in one line, such as `schema level 13 → 14` or `schema already at level 14`. A server refuses to start on a schema older than itself, since it would answer health checks and fail every write; it reads the schema's level, `mandate.schema_level()`, and says to run `pgmandate migrate`. A server one version older keeps working on the newer schema, so the old revision serves while the migration runs, and going back to it after migrating works. One thing can happen while both run: when an old and a new server write to the same tenant's log at the same moment, the old one's write is refused as breaking the chain, never written wrong, and the agent or person tries again.

Before migrating, `migrate` checks the application role, and refuses before it changes anything when the role could get past the rules, naming what to revoke; the old servers keep running meanwhile. Migration `0009` builds an index on the proposals table, which blocks writes to proposals while it is built: on a pilot's database a moment, on a large one longer, so run it when traffic is low. Migration `0017` does the same for deliveries and checks of facts: while its two indexes are built, deliveries and checks wait.

From `0019` on, an index on a table that already holds rows is built without blocking writes (`CREATE INDEX CONCURRENTLY`), in a migration of its own: `0019` builds the log's index for the filter by who on *Evidence*, which `0018` built while holding the log, and `0021` the index the cap per key counts over. Such a build that is interrupted leaves an index marked invalid, and the migration that built it marked as failed. Drop the index (`DROP INDEX CONCURRENTLY mandate.<name>`), set `version` in `schema_migrations_mandate` to the migration before it with `dirty` false, and run `pgmandate migrate` again. [schema.md](schema.md) has the rules a migration follows.

### Keeping the log's head

Whoever owns the database can rebuild a tenant's log so that it verifies again. What they cannot rebuild is a hash kept somewhere they cannot reach. `verify` prints the head of the chain, as a sequence number and its hash:

    $ pgmandate verify -tenant ID
    chain intact: 1234 events, head 1234:9f3a…

The Evidence page in the web app shows the same head, with a button to copy it. Keep the head, `1234:9f3a…`, with the tenant's id, somewhere else, such as another account's storage, a ticket or an email, every day or after the decisions that matter. Later, pass it back, with the server's database or with an export:

    $ pgmandate verify -tenant ID -head 1234:9f3a…
    $ pgmandate verify-export -tenant ID -file chain.jsonl -head 1234:9f3a…

The chain must still have that hash at that sequence number, however far it has grown since. A chain changed before that point and rebuilt, or cut short before it, fails. `-head` can be repeated. A head checked against another tenant's chain fails the same way, so keep each head with its tenant. It shows that the log up to a kept head was not rebuilt; it says nothing of events after the last head kept.

### Watching it

**In the web app,** the *Overview* page says what happened in a window: per action and agent, what waits now and why, the deliveries and checks that need a person, and the budgets nearly spent.

**In the logs,** what a person may be paged on is logged at WARN, with the tenant and the action: a delivery attempt that failed, a receiver's refusal, a delivery that ended *not sent* or *unknown*, and a check of facts that did not attest them.

**On the metrics page,** with `MANDATE_METRICS_ADDR` set, in Prometheus' text form. Each metric feeds one alert, and there are no others:

| Metric | Kind | Alert, for example |
|---|---|---|
| `pgmandate_jobs_oldest_seconds{queue,state}` | gauge | over 300: jobs are due and not done, waiting to run (`available`), to be tried again (`retryable`), or running that long (`running`): the queue is stuck |
| `pgmandate_jobs_failed_last_hour{queue,kind}` | gauge | above 0: jobs failed for good, as a tenant's sweep that keeps failing, which is tried again for a moment and then given up |
| `pgmandate_sweep_last_seconds` | gauge | over 300: the sweep has stopped, so nothing expires or is finished. Never absent: with no sweep completed in the last day, it is the time since the server started, so a server that restarts more often than the threshold keeps it low; alert on the server being down, or restarting, for that |
| `pgmandate_deliveries_stuck{tenant,status}` | gauge | above 0: deliveries a person can and must act on: settle one whose outcome is `unknown`, or send again one `not_sent` while it still may be. One never sent past that is final, as a refusal is, and is counted by `delivery_ends_total` instead (migration `0018`, `mandate.delivery_needs_person`) |
| `pgmandate_waiting_oldest_seconds{tenant}` | gauge | over a working day: proposals wait for a person too long |
| `pgmandate_budgets_nearly_spent{tenant}` | gauge | above 0: mandates at 80% of the month's budget, about to stop allowing |
| `pgmandate_db_connections{state}` | gauge | `acquired` at `max` for minutes: the pool is exhausted |
| `pgmandate_delivery_attempt_failures_total{reason}` | counter | a rate above a few a minute: receivers are failing (`no_outcome`, `unreachable`, `timeout`, `blocked`, or `internal`, a fault of the server's) |
| `pgmandate_delivery_ends_total{status}` | counter | any increase: deliveries ended without being done (`refused`, `not_sent`, `unknown`). A delivery whose last attempt failed is counted once in each counter |
| `pgmandate_check_failures_total{failure}` | counter | a rate above a few a minute: checkers are failing |

The counts across tenants come from one database function, `mandate.health_counts()`, which returns counts and tenant ids, never rows. The counters count since the process started, per instance. The main address answers `/metrics` with 404.

### Backup and restore

**What to back up:**
- **The database,** with point-in-time recovery: both schemas, `mandate` and `mandate_river` (the job queue), and the migrations table `public.schema_migrations_mandate`. A dump of the two schemas alone leaves out the migrations table, and the next `migrate` fails.
- **The signing key,** apart from the database and its backups: in your secret store, or the quickstart's `data` volume. Keep the previous public keys too, while receivers may still meet them.
- **The other secrets:** the sign-in provider's client secret and both database passwords.
- **Treat backups as secrets.** They hold payloads, and notifiers' addresses in clear.

**Restoring to a new cluster:** create the `mandate_app` role first, with the same name, then restore, then run `pgmandate migrate`, which checks the role.

**A restore takes everything back to the backup's moment, the rules included.** Before the server serves again:
1. **Revoke again what was revoked since the backup:** agents, their tokens, mandates and people. A revoked token works again after a restore. If you cannot tell what was revoked, rotate every agent's token, and rotate the signing key when it may have leaked since.
2. **Budgets go back too:** a mandate may allow again this month what it already allowed after the backup. Revoke the mandates in force, or grant them again with lower budgets, until you have reconciled with the systems the receivers write to.
3. **Deliveries done after the backup come back as pending,** and the server's job queue sends them again as soon as it starts. That is safe because a receiver keeps the delivery ids it answered and answers a repeat the same way, as [receivers.md](receivers.md) requires. A receiver that lost its records too, or keys on something else, would act twice, and pgmandate cannot start without sending them: keep the server down, and people without the inbox, until the receivers' records are back.
4. **Record the restore point and the new head.** A head kept elsewhere from after the backup no longer matches, so `verify -head` fails for it, as it should: keep the restore's time and the head `verify` prints after it beside the old heads, so an auditor can tell a restore from a rebuilt log.

## Building the image yourself

The quickstart pulls the published image. To try a change of your own in it, build it from the clone instead:

```sh
docker compose -f deploy/quickstart/compose.yaml up --build
```

CI does this on every pull request that touches the server, the web app or `deploy/`, and walks it with `deploy/quickstart/smoke.sh`.

To run a commit that is not released, such as `main` beside a pilot, build its image from the commit alone, as a release does, so uncommitted changes never get in:

```sh
make image REF=main TAG=pgmandate:main   # git archive main | docker build -f deploy/Dockerfile ...
```

The binary reports what `git describe --tags` says of the commit: the tag itself for a release, such as `v0.3.1`, and for any other commit the nearest tag, the commits since and the commit, such as `v0.3.1-3-g1a2b3c4`, so a build is never taken for the release.

## Releasing

Before the tag, set `until` in [deploy/quickstart/setup.yaml](../deploy/quickstart/setup.yaml) about eleven months ahead: a mandate holds at most 366 days, so the quickstart's example dates pass.

When the web UI has changed what the README's three pictures show, take them again: walk [the quickstart](quickstart.md) to its end, and run [web/scripts/readme-shots.mjs](../web/scripts/readme-shots.mjs) with a sign-in link, as its first lines say.

Push a tag, or publish a release on GitHub with a new tag:

```sh
git tag v0.3.1 && git push origin v0.3.1
```

The `release` workflow builds the image for amd64 and arm64, by cross-compiling on the runner, and publishes it as `ghcr.io/andreas-lindfalk/pgmandate:v0.3.1` and `:latest`, reporting `v0.3.1` as its version. The package takes the public repository's visibility, so anyone can pull it; its settings are under your profile's *Packages* tab, *pgmandate*, *Package settings*.
