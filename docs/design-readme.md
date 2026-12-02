# A README that is easier to take in

Status: built, 2 December 2026.

## Why

The README is the first thing anyone sees of pgmandate, and it has grown back into a manual. It is about 4,000 words in 14 sections. A visitor meets:

- **Four openings before a picture:** a slogan, "where you end up", a paragraph and an analogy, each saying what pgmandate is in other words.
- **Three films that show a UI that is gone.** They were recorded before the web UI was rebuilt: the grant dialog has three steps now, *Agents & actions* is two pages, and the inbox looks different. They weigh 4.6 MB.
- **A quickstart of six long steps,** one of them a nested list of its own, in the middle of the page.
- **Reference material on the front page:** the stack table, why Postgres in five points, the threat model's summary, a receiver and a checker in code, and a comparison with other tools. All of it is true, and all of it is somewhere in `docs/` as well, or should be.

The first rewrite ([decisions.md](decisions.md#2026-11-26-the-readme-as-a-front-door-and-the-demo-shows-expiry)) set the rule: the README is the front page, not the manual. This branch holds it to that again, after four branches that each added to it.

## What it does

**1. One page.** About 1,500 words where there were 4,000, with headings in plain words a search would use, in this order:

1. **What it is:** the slogan, one paragraph, the diagram. One opening, not four.
   - The paragraph keeps the line readers took in fastest: pull requests for agent actions.
   - It uses the words people search for, which the first screen lacks today: approvals and standing permissions for what AI agents change.
   - It says in a clause that pgmandate is a service with a Postgres of its own, not a Postgres extension, since the name suggests one.
2. **What it looks like:** three still pictures that tell one story, each with a caption that says what to notice:
   1. a proposal waiting in the inbox, with why it waits;
   2. its decision card, with what the system confirmed beside what the agent claims;
   3. the mandate that would have allowed it.
3. **How it works:** the four nouns, each in a sentence, and the steps a team takes. [model.md](model.md) is the page after this one. One small piece of code stays here: what an agent's proposal looks like, as one call. Agent builders recognise the idea there first.
4. **Try it:** start it with Docker, apply the setup file, propose, see it wait, add a mandate through a plan. Five short steps that fit on a screen.
5. **Why not an API key and an approval step?** Two or three lines, since it is what every reader asked first: a standing grant a named person makes, enforced again by the database, deciding on facts your system signs. A gateway can sit in front of pgmandate's MCP endpoint. [landscape.md](landscape.md) has the comparison.
6. **Is it for you:** who it is for, and what it asks of you, one line each, since these are what a team decides before adopting it:
   - take the agent's credentials away;
   - a receiver per system;
   - ids, not personal data, in payloads, until erasure exists;
   - it fails closed;
   - no guidance yet for high availability.

   Then what it does not protect against, in three lines that name the largest limits: a compromised server can declare any scope; whoever holds the signing key can make any receiver act; the database owner can change the rules and rebuild the log. And the status: 0.3.0, one maintainer, no outside security review, no production use.
7. **Where to read on:** the documents a reader uses, by what they want to do. How it was decided (the decision log, the feedback, the design notes) is one link, not rows in that list.

**2. Nothing is lost, it moves.** Each section that leaves the README goes where a reader looks for it, and the README links there:

| Leaves the README | Goes to |
|---|---|
| The quickstart's facts step, and each step's detail | `docs/quickstart.md`, new: the whole walk, as CI runs it |
| *Your stack*, and which form fits | [scope.md](scope.md), where the forms already are |
| *Why Postgres* | [design.md](design.md) |
| *What it protects against*, beyond three lines | [threat-model.md](threat-model.md), which has it |
| *Connect an agent* | [agents.md](agents.md), which has it |
| *Write a receiver*, *Add a checker* | [receivers.md](receivers.md), which has both; the code moves if it is not there |
| *Why not an API key and an approval step?*, beyond three lines | [landscape.md](landscape.md) |

Before a section is cut, the place it goes to is read: what is not already there is moved, not dropped.

**3. Stills in place of films.** The three GIFs are removed. Three screenshots take their place, each with alt text, made by a script (`web/scripts/readme-shots.mjs`, beside the review screenshots' script) from a tenant seeded for them, so they can be made again when the UI changes. They are of a tenant that has walked the quickstart to its end, so a reader who walks it sees the same screens. A still does not go out of date in the middle, and the three weigh a sixth of the films.

**4. The status says 0.3.0,** since the release follows this branch.

## What it does not do

- **New claims, or a new description of what pgmandate is.** The words that say what it is are [scope.md](scope.md)'s, shortened.
- **A film.** If the portfolio example gets one, it is weighed for the top of the README then, by a blind test ([decisions.md](decisions.md)).
- **A rewrite of the documents the sections move to.** They gain what the README had and they lacked, and no more.

## Decided

1. **The films' tooling went with the films:** the three GIFs, `web/scripts/record-ui.mjs`, `docs/film/` and the two make targets (`demo-ui-gifs`, `demo-terminal-gif`). The UI recorder drove a UI that no longer exists. The history keeps them.
2. **Three stills,** of the quickstart's tenant rather than the large demo tenant: three refunds that wait, each for another reason, tell the story in one inbox.
3. **The quickstart's detail is a document of its own,** [quickstart.md](quickstart.md), with five short steps left in the README.

## How it is measured

- **Fresh readers.** Readers who have never seen pgmandate get only the README, old or new, six for each, and answer in their own words:
  - what it is;
  - who holds the credential for the system that is changed;
  - whether a mandate can allow high risk;
  - what a budget counts;
  - what they would have to build themselves;
  - why not their gateway, or a rule in the prompt;
  - what they would do first to try it.

  Counted: right answers, and misreadings, such as "an approval inbox", "a gateway" or "a Postgres extension". The new page should do at least as well on every question in well under half the words. The readers here are models of one family at three sizes, which is what this branch can run; the test across model families that is agreed for the portfolio film uses the same questions, so the two can be compared.
- **Nothing lost.** Every link in the README and in the documents it points to resolves, and each claim that left the README is found in the document it moved to.
- **The quickstart cannot drift from CI.** A test reads the commands the README's quickstart and `docs/quickstart.md` name, and fails when one of them is not a command the smoke test runs.

**Measured, 2 December 2026.**

- **Fresh readers,** six for each page (two each of three sizes of one model family), nine questions: the seven above, what is installed and where, and what was least clear.
  - *Whether a mandate can allow high risk:* none of six got it from the old page (four answered yes or probably, two that it does not say); six of six from the new one, which says it in a sentence.
  - *Every other question:* six of six on both pages. Nobody on either page took pgmandate for a Postgres extension, a gateway or an approval inbox alone. Two readers of the old page would have edited the setup file before applying it; none of the new one.
  - *Least clear, on the new page:* how a receiver knows a delivery is genuine (three readers), what limits an amount when a budget counts executions (two), whether the quickstart brings its own Postgres (one), and what a tenant and an audience are to a receiver (one). Each got a sentence, after which the page was 1,500 words.
  - The readers are one model family, as said above; the questions are kept for the test across families.
- **Nothing lost:** every link and anchor in the README, the documents and the examples resolves, and each claim that left the README was found in the document it moved to before the cut. What a document lacked moved into it: a receiver and a checker in Go, why Postgres, the stack table, and the long answer to why not an API key.
- **The quickstart cannot drift from CI:** `TestTheQuickstartInTheDocsIsTheOneCIWalks` (in `cmd/pgmandate`). It found one gap when written: the README proposes with `pgmandate propose`, which the smoke test never ran. The smoke test now makes its first proposal that way. A review of the branch found a second: the facts step tells a person to start one receiver again with both actions' audiences, where the smoke test started a second receiver on a port of its own. It now does as the page says. It passed on an image built from this branch.
- **The quickstart was walked by hand** from [quickstart.md](quickstart.md) for the stills, to its end, on an image built from this branch: each step did what the page says.

## Time box

One evening. If it runs short, the stills are cut first (the diagram stays), then `docs/quickstart.md` is the old steps moved as they are, without polish.
