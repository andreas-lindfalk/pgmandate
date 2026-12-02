# A stand-in checker on the command line

Status: built.

## Why

A mandate that decides on facts needs a checker: a small service beside the system that holds the data, which answers pgmandate's checks with facts it signs ([design-facts.md](design-facts.md)). Today a checker is code. `examples/checker` does the protocol, but someone still writes a Go program around it, makes a key, and wires the two together before they have seen a single fact decide anything.

A receiver has no such gap: `pgmandate receiver` stands in for one from the first minute. The first-hour walkthrough showed the difference ([feedback.md](feedback.md#1-december-2026-the-first-hour-from-five-sides)). Setup took four to five minutes without a rescue. The facts stretch is where walkers were rescued: first at the check audience, then, once that was fixed, at the checker's key.

This branch lets a person try rules on facts without writing code. It is the last step before 0.3.0 ([decisions.md](decisions.md)).

## What it does

**1. `pgmandate checker`** runs the reference checker locally and answers from a file of facts. It is to a checker what `pgmandate receiver` is to a receiver, with the same flags where they mean the same:

    pgmandate checker -tenant <tenant> -audience <check audience>[,…] -facts facts.json

- It verifies each check exactly as a real checker must: the signature with pgmandate's published keys, the audience and tenant it was given, the check id, `notAfter`. It is `examples/checker` with one function filled in.
- It prints each check it answers and what it answered, as the receiver prints deliveries (`-brief` for one line each).
- Its own key lives in a file (`-key-file`, or `MANDATE_CHECKER_KEY_FILE`; default `.local/checker.key`, beside the local signing key, where git and an image build leave it out; mode 0600). Only `checker key` makes it: the stand-in started where there is no key says so and stops, since a key made silently would be one no action trusts.
- It listens on `127.0.0.1:8587` unless told otherwise (`-addr`, `MANDATE_CHECKER_ADDR`), as the receiver listens on loopback.
- Several actions can point at one stand-in: `-audience` takes a list, and each audience names its action (`pgm:<tenant>:<action>:<random>`), which is how a check finds its part of the facts file. An audience of another tenant than `-tenant` is refused at start.
- When it starts it says what it is, and prints its key id: the one `pgmandate actions` shows after "signed by".

**2. `pgmandate checker key`** makes that key file if it is missing and prints the public key to set on the action. The order is then one a person can follow without knowing the protocol:

1. `pgmandate checker key` prints the public key.
2. `pgmandate action define … -check-url http://127.0.0.1:8587/ -fact-keys <public key>` prints the check audience.
3. `pgmandate checker -tenant … -audience … -facts facts.json` answers.

`action define` prints step 3's line, filled in, whenever it prints a check audience, and the stand-in receiver's line with the receiver's audience. The *Tell the checker* card on the Actions page shows the same line to copy.

**3. The facts file** is records a person writes, per action, looked up by one field of the payload:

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

- **The payload says where to look, never what is there** ([receivers.md](receivers.md#writing-a-checker)): the value of `by` in the payload picks a record, and the record is the facts. `by` is a dotted path (`order.id`), and its value a string or a number, matched as it is written in the payload. No record, no such field, or a value that is an object or an array: the check is refused as `not_found`, and the proposal waits for a person.
- **A record is answered as it is written.** Its JSON is passed on untouched, never through a float: a large integer keeps every digit, and what is signed is what the person wrote. (A pair still compares numbers by value, so 240 and 240.0 agree.)
- **A key written twice in one object is refused,** an action or a record among them: a file read into a map would answer one of the two and say nothing.
- **The file is read on every check,** so editing it changes the next answer without a restart. A file that does not parse, such as one read half way through a save, or an action it does not name, is not a refusal: the stand-in answers an error, says why on the terminal, and pgmandate asks again until the check's time runs out. Fixing the file recovers the check.
- **A record that does not fit the action's facts schema** is not caught by the stand-in, which does not know the schema. pgmandate refuses the answer and keeps why, and the proposal waits with its facts not confirmed.
- **It has no history,** so a check as of a time is refused (`no_as_of`), as a checker without history must. A try or a replay over past proposals therefore gets no facts from the stand-in.

**4. The path in the docs.** The README's *Add a checker* starts with the stand-in, then says what a real checker adds, and that going on to a real checker means replacing the stand-in's key on the action, not adding a key beside it. [receivers.md](receivers.md) and [running.md](running.md) name the command. The quickstart gains the facts steps: a facts file, the three commands, a mandate with `facts.amount_paid <= 50`, one proposal it allows, one that waits only because the claim disagrees with the record (both within the limit), one whose true claim is over the limit, and one that waits because the order is not found.

**5. The Docker quickstart.** There the stand-in runs inside the server's container, as the receiver does, and the image has no shell or editor and keeps nothing outside its volume. So the quickstart's compose file:
- sets `MANDATE_CHECKER_KEY_FILE` to `/data/checker.key`, beside the signing key, so a container made again keeps the key the action trusts;
- mounts `deploy/quickstart/` from the clone, read-only, as `/quickstart` (first only its `facts/` folder, as `/facts`; the whole folder since the setup file is read from it too), with an example `facts.json` in the repository. A person edits it on their own machine, and the next check reads it.

## What it does not do

- **A checker for production.** Its facts are a file a person wrote, it keeps the check ids it answered in memory, and it has no history. It says so when it starts, and the docs say so where they name it.
- **Facts filled in from the agent's claim.** A mode that answers "whatever the payload says" would make every pair agree and every demo pass, and would attest the agent's word. A record is in the file or the check is refused.
- **A checker driven by configuration against a real system** (an SQL query or an HTTP call per fact). That is a product of its own, with credentials and a query language; a real checker stays code around `examples/checker`.
- **A change to the check contract, the schema or the kernel.** No migration.
- Setup from a file (`apply -f`): the next branch.

## Decided

1. **Stand-in facts are a replica's, always.** An answer carries a `source`, `system_of_record` or `replica`, and neither is true of a file; `replica` is the one that claims less, and the contract stays as it is. It has teeth already: an action with `facts_from_record` allows a live proposal only on facts from the system of record ([design-facts.md](design-facts.md)), so an action that goes live with it can never be allowed by a file. The quickstart's action leaves it unset, on purpose, so the path can be tried. A third source, `stand_in`, was weighed and left: more exact in the log, but a change to a versioned contract for a tool meant for trying.
2. **The stand-in may answer live proposals,** since trying a full path includes one. The risk is a key left behind: an action's fact keys are a list, so adding a real checker's key without removing the stand-in's leaves a file able to sign facts for live proposals. So the docs say to replace the key, `checker key` and the stand-in's start say whose key it is, and `pgmandate actions` shows whose keys an action trusts. Answering only for agents in a dry run would need the check to say so, again a contract change.

The pre-pilot's session reviewed the note before it was built; its points are in the text above (the Docker quickstart, numbers as written, a file caught mid-save, what picks a record).

## How it is built

- `cmd/pgmandate` gains `checker` and `checker key`, beside `receiver`. The key file holds a 32-byte Ed25519 seed in base64, readable only by its owner (0600), and is never overwritten.
- The stand-in itself is `internal/standin`: `examples/checker` (already part of the module, and used by `demo -large` and the tests) with the one function an adopter writes filled in from the facts file, and a report of what became of each request, for the terminal. It has unit tests for the file, the lookup and the audiences.
- It fetches pgmandate's keys once, when it starts: after the server's signing key is rotated it is started again.
- `action define` and the Actions page print the stand-in's line from the values they already show.

## How it is measured

- **Integration tests**, with the command's handler in front of the kernel:
  - facts that agree allow under a mandate; a claim that disagrees waits (`facts_mismatch`); no record waits (`facts_missing`, refused `not_found`);
  - a check for another audience or tenant is refused without facts; two actions behind one stand-in each get their own records;
  - the file edited between two checks changes the answer; a file that does not parse answers an error, and the same check succeeds once it is fixed;
  - a record with a large integer is attested digit for digit, and 240 against a claim of 240.0 agrees;
  - a `by` value that is an object is refused; a record that does not fit the facts schema leaves the proposal waiting, with a reason a person can read;
  - a check as of a time is refused; the key file is made once, 0600, and kept; with `facts_from_record` set, a live proposal is not allowed on the stand-in's facts.
- **The quickstart in CI** (`deploy/quickstart/smoke.sh`) walks the facts steps inside the container, as it walks the rest, and makes the container again in between: the key and the facts file must both survive it.
- **The first-hour walkthrough's facts stretch,** with fresh walkers on the same seed: a rule on facts set up and seen to allow, to wait on a mismatch and to wait on a missing record, with no code written and no rescue. Before this branch one of two needed a rescue, at the checker's key.

**Measured, 2 December 2026.** One fresh walker, from the README, running.md and the command's help alone, on the command line: all three outcomes on the first attempt, nine commands and one file, no code and no rescue. What it had to piece together went into the docs the same day: running.md's block had no receiver, no proposals and a facts file with one record, and `action define` filled in the stand-in checker's command but not the receiver's. Still open from its report: on the command line a person does not see why a checker refused (the code is in the stand-in's output and the web UI, not in `proposals` or `events`), and the stand-ins print local time where the record prints UTC.

## Time box

Three working days. If it runs short, the Actions page's line is cut first, then the quickstart's facts steps in CI (the README keeps them). The command, the key, the facts file and their tests are the branch.
