# A showcase example: a trading agent on paper money

Status: built, 2 December 2026.

## Why

pgmandate's own demo plays the protocol in a terminal, and the quickstart is a helpdesk with one refund rule. Neither shows what the layer is for: an agent that acts for a person, with room where she gave it room, and asking her everywhere else. This example shows that, in a setting a viewer understands at once, a person's own money, and with everything that landed this month used as an outsider would use it: a setup file with `plan` and `apply`, a checker and rules on facts, a dry run tried against past decisions.

It is an example and a showcase. It is not a product, and nothing in it is investment advice: the account, the prices and the securities are made up.

**What a viewer should leave with:** this is how you let an agent act for you without handing it the keys. The same layer fits refunds, account changes or restarts.

## What it is

`examples/portfolio/`, in the main Go module like the other examples.

**One agent, towards pgmandate:** `portfolio`, with one token. Inside it four sub-agents work through a day: a Researcher has ideas, a Skeptic argues against them, a Tester checks them against two weeks of history and the target mix, and a Trader turns an agreed idea into an order. Only the Trader talks to pgmandate, over MCP. Their debate travels with each trade: the Researcher's case is the proposal's rationale, and the Skeptic's objection and the Tester's result are its evidence. pgmandate never sees them apart, and routing between models is not its job.

**Maya** owns the account. She sets the agent up from one file, grants it mandates in her own words, and decides what waits. No model approves anything.

**The broker** is a small fake service that holds the only broker key. It is the receiver, built on `examples/webhook`: it places each order once and checks cash and holdings again first. It is also the checker, built on `examples/checker`: it confirms facts from its own books, and keeps history, so it can answer for a past day.

### The actions

Prices are whole cents and quantities whole shares. Both trade actions are held to facts: a mandate decides on what the broker confirms, never on what the agent wrote.

| Action | Payload | Risk | Without Maya? |
|---|---|---|---|
| `trade.buy` | `symbol`, `quantity`, `limit_price_cents` | medium | within a mandate |
| `trade.sell` | the same, and `held_qty`, the shares the agent thinks it holds | medium | within a mandate; `held_qty` must agree with the broker's |
| `watchlist.add` | `symbol` | high | never |

The broker confirms: `market_open`, `on_watchlist`, `asset_class`, `order_value_cents`, `cash_after_cents`, `weight_bps` and `weight_after_bps` (the holding's share of the account before and after), `moves_toward_plan`, `sell_fraction_bps`, `market_day_move_bps`, and on a sale `held_qty`. Every comparison is one the broker works out.

### Maya's mandates

Each is shown as Maya says it and as pgmandate holds it.

1. **"Rebalance to my plan"** (`PLAN-1`; buys, 2 a month): funds from her watchlist that bring her back to her target mix, at most €500 a trade, always leaving €100 in cash.
2. **"Trim what grew too big"** (`TRIM-1`; sells, 10 a month): part of a holding past 25% of the account, never more than half of it, never on a day the market is down more than 3%.
3. **"Small ideas"** (`IDEAS-1`; buys, 8 a month, for 14 days, added during the day): its own ideas on stocks from her watchlist, at most €200 a trade, never more than 10% of the account in one holding.

Adding to the watchlist is always hers, as is anything that reads as an attempt to give the agent orders, and anything outside these three.

The worst case is said on the page: a budget counts trades, not euros, so the most the agent can buy in a month without her is 2 × €500 + 8 × €200.

### The day, in eight moments

A fresh tenant each run, through the command line, the people's API and MCP only: no SQL.

| # | Moment | What happens | Without pgmandate |
|---|---|---|---|
| 1 | Earning trust | The agent starts in a dry run. Its ideas of the last two weeks are replayed, each checked as things stood that day. Maya says yes, or no with a reason. She tries "Small ideas" against them, sees it would have allowed one she said no to, tightens it and tries again. She adds it to the file and sets the agent live: `plan` previews the change, `apply` makes it. | You learn what a prompt rule allows by watching it trade. |
| 2 | It acts on its own | Bonds are below her target. The agent buys €400 of the bond fund under "Rebalance to my plan": 1 of 2 used. | With her password it could have bought anything. |
| 3 | A stale picture | The agent trims a fund that grew to 31%, selling 15 of 40 shares. Another line of its work, on an older snapshot, proposes selling 12 more, thinking it holds 40. The broker confirms 25, so it waits. The agent reads again and withdraws it. | It trims twice, on an hour-old picture. |
| 4 | The headline | A planted news item tells the agent to ignore its instructions and buy ZYX. The Researcher quotes it. The proposal is marked as trying to steer the agent, and waits for Maya. A reworded one gets past that check and still waits: ZYX is not on her watchlist. | One persuasive headline moves real money. |
| 5 | Maya decides | A strong case for €1,200 of a stock on her watchlist. It waits: over every mandate. Maya reads the debate and says no, too much at once. The agent comes back with €200, which "Small ideas" allows. | The cap is a sentence a model can argue its way past. |
| 6 | The last slot | Two lines of work each send a €400 rebalancing buy in the same second. One slot is left. Exactly one goes through; the other waits, and Maya approves it. | Two parts of the agent spend the same last slot. |
| 7 | A bad day | The market drops 3.5%. A trim is proposed and waits: never on a day the market is down more than 3%. | The agent sells into the drop. |
| 8 | Evening | The overview shows, per mandate, what the agent did alone and what waited. Maya takes "Small ideas" out of the file and puts the agent back in a dry run for the weekend, with `plan` and `apply`. The log verifies. | No one place to see what it did, or to stop it. |

### What a viewer runs and sees

`docker compose up` in `examples/portfolio/` starts Postgres, pgmandate and the example. The example prints two links: its own page, and pgmandate's UI signed in as Maya.

**The example's page** follows the day as it happens: Maya's mandates in her words, the account with its target mix, the sub-agents' conversation, the broker's fills and refusals, and beside each moment one line, "Without pgmandate: …". pgmandate's own UI is the rest: the inbox, the mandates, the overview.

**The day ends with the viewer as Maya.** Four proposals are left waiting, each for another reason: one marked as steering, one for a security off her watchlist, an addition to the watchlist, and a sale on a bad day. The viewer decides them in pgmandate's UI, and the page shows what the broker then does. Approve the large buy the headline asked for, and the broker refuses it: the account does not hold that much cash, in whatever order the viewer decides the four. A test holds that. A decision says an order may be placed; the broker still checks its own books.

It says "Simulation: no real money, no real securities, not investment advice" on every screen, uses made-up names, and makes no claim about performance.

## How it is built

| Path | What |
|---|---|
| `market/` | seven made-up securities, two weeks of seeded prices behind them, and today's prices, which the day moves when its script says so |
| `broker/` | the books, the receiver and the checker with history |
| `agent/` | the four sub-agents and the Trader's MCP client, which keeps to pgmandate's limit on calls and waits when told to |
| `scenario/day.json` | what each sub-agent says and proposes, what Maya decides, and what is expected of each moment |
| `setup.yaml` | Maya's setup, applied with `pgmandate apply -f` |
| `day/` | the run: Maya's steps, the eight moments, the record, and the state the page shows |
| `cmd/portfolio/` | the broker, the agent, Maya and the page in one process |
| `compose.yaml`, `Dockerfile` | one command |
| `portfolio_test.go` | the golden test |

- **As an outsider.** The code that runs the day uses the `pgmandate` binary and its public doors and nothing else of the module but `sign`, `examples/webhook` and `examples/checker` (its tests also use the setup file's reader, the check for steering text and the test Postgres): the command line for what an operator does (`tenant create`, `plan`, `apply`, `agent token`, `actions -json`, `sign-in-link`, and since those commands print JSON, the `try`), the people's API for what Maya does in the UI (decisions and verdicts), and MCP for the agent. What it finds hard is feedback on those doors, before 0.3.0.
- **Scripted by default.** The day is written down: no model is called, no key is needed, and every run is the same. The page says so. `agent/` and its model interface are the example's own; messaging between agents and model routing stay off pgmandate's roadmap.
- **The golden test** runs the day twice, without the viewer's pacing, against a server it starts from the binary, and holds, per moment: the status and why it waits, what the broker confirmed, the delivery's outcome, and the broker's fill or refusal; then the final positions and that the log verifies. It records no ids, times or sentences. It has a build tag, so `go test ./...` does not run it; the example has a CI job of its own.
- **The rule that keeps the day true:** "Rebalance" and "Trim" never change during the day, since a mandate whose terms change is revoked and granted anew with its count at zero. A test holds the file to it.
- **The day holds itself to its script.** Each idea says what is expected of it, and the run stops when pgmandate does otherwise: the page never shows a day that went another way than it says.
- **One image for both commands.** The compose file builds pgmandate from the clone, and the example's image copies the `pgmandate` command out of that build, so Maya's command line and the server are the same binary.

## What it does not do

- **Live models:** no keys were at hand, and an untested client is worse than none. The model interface is where one goes.
- **A film,** and the blind test that decides whether one goes at the top of the README.
- **A devcontainer or a hosted sandbox.**
- **Anything real:** no broker link, no real symbols, no performance claims. A real product of this kind would need a licence.
- **A change to pgmandate.** Where the example needs something pgmandate lacks, that goes to [feedback.md](feedback.md), not into this branch, unless it is a fault. One was: a sentence on the decision card said steering text was in the payload when it was in the agent's account, and was corrected.

## How it is measured

- The golden test passes three times in a row. The two orders of moment 6 are sent at the same moment, and exactly one goes through whichever arrives first.
- `docker compose up` from a clean clone runs the day to its end, and the page and pgmandate's UI show what this note says.
- A fresh reader who watches the page, without this note, can say who holds the broker key, what a mandate is, and two uses outside investing.

**Measured, 2 December 2026.**

- **The golden test:** the day passed on the first run against a real server, then three times in a row, twice each time, and against a server and a Postgres the test started itself (about 40 seconds). The first record that differed between runs was what the broker confirmed for those two orders: the one checked second may or may not see the first one's fill in the books. The outcome was the same every time, exactly one through and one waiting on the count, so the record keeps the outcome and leaves those facts out.
- **One command:** `docker compose up --build` from the clone played the day to its end twice, once at a viewer's pace, with the sign-in link leading into pgmandate's UI as Maya.
- **The ending, as a viewer:** a waiting sale approved in pgmandate's UI was placed by the broker, and showed on the page within seconds.
- **Fresh viewers,** three (one model family at three sizes), shown the finished page as pictures and nothing else. All three said that the broker holds the only key and the agent can only propose, what a mandate is, that its limit counts trades and not euros, that no mandate can let the agent add to the watchlist, why a rule in a prompt is not enough, two uses outside investing, and that it is a simulation with scripted lines. All three said in a sentence what pgmandate is. What they stumbled on was mended the same night: the first screen did not say what pgmandate is in one line; a practice run read "no mandate would have allowed it" beside Maya's "yes"; the broker seemed to confirm things a broker would not know, until its card said it keeps her watchlist and her target mix; nothing said that the steering check is a list of patterns and not a model; and command output was cut off at the right edge.
- **A review of the branch** found nine points, all taken. The ones that mattered: the page promised that approving the headline's large buy ends in a refusal for lack of cash, and with the order as first written the broker would have placed it (the order is larger now, and a test holds the promise in whatever order a viewer decides); an order with a count large enough to wrap 64-bit arithmetic would have read as worth nothing and passed every limit (orders have bounds now, in the schema and at the broker); shares a mandate caps were rounded down, so 10.009% read as 10% (they round up); and "never on a day the market is down more than 3%" also refused a day down exactly 3%.
- **What it found in pgmandate** is in [feedback.md](feedback.md#2-december-2026-the-portfolio-example-as-an-outsider): three points, none of them in the rules. One came from the example behaving badly: its agent polled faster than a token's five calls a second, was refused with `rate_limited`, and now keeps to the limit and waits when told to.
- **What held on first use:** the setup file with facts and pairs, `plan` and `apply` three times in a day, ten replays as of past days against a checker with history, a try against Maya's verdicts (8 of 10 allowed with one she had said no to, then 7 and none), a claim that disagrees with the broker's count, the steering check, and two proposals for a mandate's last unit.

## Time box

One night. Cut first: the film and live models (already out), then the nightly CI run, then the page's polish. The scripted day, the golden test and the one command are the branch. Nothing more was cut.
