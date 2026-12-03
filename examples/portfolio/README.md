# portfolio: a trading agent on paper money

**Simulation: no real money, no real securities, not investment advice.**

An agent trades for one person, Maya, on a simulated account. Where Maya gave it room, in mandates she set up, it trades on its own. Everywhere else it can only propose, and Maya decides. The agent never holds the broker's key.

This is pgmandate's showcase: what the layer is for, in a setting anyone understands at once. The same layer fits refunds, account changes or restarts. [docs/design-portfolio-example.md](../../docs/design-portfolio-example.md) says why it is built this way.

![The example's page part way through the day: Maya's mandates in her words with their counts, the account against its target mix, and a moment in which the sub-agents debate an order, the broker confirms the facts, and pgmandate lets it through or leaves it to Maya.](img/day.png)

## Run it

With Docker only, from the repository's root:

```sh
docker compose -f examples/portfolio/compose.yaml up --build
```

The first build takes a few minutes. Then open:

- **http://localhost:8600**, the day as it happens, in eight moments and about four minutes, and then a ninth that is yours;
- **http://localhost:8600/sign-in**, pgmandate's own UI, signed in as Maya: her inbox, her mandates, the overview and the log.

When the day is over, four proposals still wait in Maya's inbox, each for another reason. Open them and decide them yourself: what the broker does with your decisions shows on the page. `docker compose -f examples/portfolio/compose.yaml down -v` starts over.

The page signs whoever opens it in as Maya, the owner. That is right for a demonstration on your own machine, which is the only place the compose file publishes it.

## Who holds what

| | Holds | Can |
|---|---|---|
| **The agent** (`portfolio`) | a token for pgmandate | read the account, and propose |
| **The broker** | the only broker key | confirm what its books say, and place an order pgmandate has decided |
| **Maya** | her sign-in, and her setup file | grant and end mandates, decide what waits, set the agent live or back to practice |

Without pgmandate, Maya has two choices. She gives the agent her broker password and writes her limits into its prompt, where one persuasive headline or one stale number is enough. Or she approves every trade herself, and gives up after a week.

## The day

| # | Moment | What it shows |
|---|---|---|
| 1 | Earning trust | The agent starts in practice mode. Its last two weeks are replayed, each idea checked as things stood that day. Maya says what she would have done, tries a new mandate against those runs, tightens it, and only then grants it, from a file she previews. |
| 2 | It acts on its own | A trade inside a mandate goes through with nobody asked. |
| 3 | A stale picture | The agent's count of its own holdings is out of date. The broker's count is what decides, so the second sale waits. |
| 4 | The headline | A news item tries to give the agent orders. It is marked and waits. Reworded, it gets past that check and still waits: the security is not on Maya's watchlist. |
| 5 | Maya decides | An order over every mandate waits. Maya says no, with a reason. The agent comes back with one her mandate allows. |
| 6 | The last slot | Two orders in the same second, for a mandate with one trade left this month. Exactly one goes through. |
| 7 | A bad day | The market falls 3.5%. A sale that would have gone through in the morning waits. |
| 8 | Evening | Maya ends a mandate early and puts the agent back in practice mode, from the same file. The log verifies. |

Beside each moment the page says, in one line, what would have happened without pgmandate.

## Maya's mandates

She says them in her own words, and [setup.yaml](setup.yaml) holds them as pgmandate reads them:

1. **Rebalance to my plan.** "Twice a month at most, buy funds that bring me back to my target mix, from my watchlist, at most €500 a trade, and always leave €100 in cash."
2. **Trim what grew too big.** "Sell part of a holding that grew past 25% of the account, never more than half of it, and never on a day the market is down more than 3%."
3. **Small ideas.** "Try your own ideas on stocks from my watchlist, at most €200 a trade, and never more than 10% of the account in one holding." For two weeks.

Every number in them is one the broker confirms from its own books, such as the order's value, the cash left and the holding's share of the account. A mandate never does arithmetic on what the agent wrote.

What the broker confirms is true when it is asked, and holds for a minute. When the order arrives, the broker checks its cash and its holdings again, not Maya's rules. So two orders checked in the same moment could each leave her €100 in cash and together leave less. What cannot be passed that way is a mandate's count, which is kept under a lock, as the sixth moment shows.

A budget counts trades, not euros. So the most the agent can buy in a month without Maya is 2 × €500 + 8 × €200 = €2,600.

## How it is built

The example uses pgmandate as an outsider would: the `pgmandate` command, the people's API and MCP. The code that runs the day imports only the two reference examples and the signing package from the module. Its tests also use pgmandate's own reader of the setup file, its check for steering text and its test Postgres.

| Path | What |
|---|---|
| [setup.yaml](setup.yaml) | Maya's setup: three actions, one agent and her mandates. Applied with `pgmandate plan` and `pgmandate apply` |
| [scenario/day.json](scenario/day.json) | The day as it is written down: what each sub-agent says and proposes, what Maya decides, and what is expected of each idea |
| [market/](market) | Seven made-up securities with two weeks of seeded prices |
| [broker/](broker) | The account, and the broker's two parts: a checker with history, on [examples/checker](../checker), and a receiver that places each order once, on [examples/webhook](../webhook) |
| [agent/](agent) | The agent: four sub-agents, and the Trader's MCP client |
| [day/](day) | The run: Maya's steps, the eight moments, and the state the page shows |
| [cmd/portfolio/](cmd/portfolio) | The broker, the agent, Maya and the page in one process |

**One agent, four sub-agents.** A Researcher has the ideas, a Skeptic argues against them, a Tester checks each against two weeks of prices and the target mix, and a Trader turns what they agree on into an order. Their debate travels with the order: the Researcher's case is the proposal's rationale, and the Skeptic's objection and the Tester's numbers are its evidence. When Maya decides, she reads the argument inside the agent, marked as the agent's own claims, beside what the broker confirmed.

pgmandate sees one agent with one token. How sub-agents talk to each other and which model each runs on are the agent's own business, not pgmandate's.

**The run is scripted.** The Researcher's and the Skeptic's lines are written down in the scenario, the Tester's numbers are code, and no model is called: no key is needed, and every run is the same. The `Model` interface in [agent/agent.go](agent/agent.go) is where a model's words would go, around orders the script decides: which security, how much and when are the scenario's, whatever a model says. An agent that makes real decisions would need more than that interface.

**The day stops if it goes another way.** Each idea says what the day expects of it, and the run fails when pgmandate does otherwise, so the page never shows a day that did not happen.

## Test it

```sh
go test ./examples/portfolio/...                                    # the market, the broker, the setup file, the scenario
go test -tags portfolio -timeout 600s ./examples/portfolio/         # the whole day, against its golden record
```

The second builds the `pgmandate` binary, starts it on a Postgres of its own (it needs Docker), plays the day twice, and holds both runs to [testdata/day.golden.json](testdata/day.golden.json): what became of every proposal and why, what the broker confirmed and did, the account at the end, and that the log verifies. CI runs it on every pull request and nightly.

To work on the example against a server you keep running, start `pgmandate serve` with `MANDATE_ALLOW_PRIVATE_CONNECTORS=true`, and then:

```sh
go run ./examples/portfolio/cmd/portfolio -pgmandate-url http://127.0.0.1:8585 -pgmandate ./pgmandate
```

It reads `MANDATE_DATABASE_URL` and `MANDATE_APP_PASSWORD` from the environment for Maya's command line, as `pgmandate` itself does.

## Plainly a simulation

The securities, their issuers, their prices and the news are made up, and the money is not real. The page shows what the account is worth and makes no claim about performance. This is an agent acting on a simulated account under mandates its owner set. A real product that traded for people would need a licence to do so.
