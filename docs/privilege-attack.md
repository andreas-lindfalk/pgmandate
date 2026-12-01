# An attack on its own privilege model

The roadmap's fifth item of evidence. The threat model ended with "no independent person has tried to break it". Until one does, the author tried, in December 2026, from two places: the application role (`mandate_app`) running SQL of its own, and a role with no right at all on pgmandate's schemas, such as a host's reporting role on the same database.

The threat model already admits that the application role running arbitrary SQL can declare any scope: any tenant, any actor, the system. So the question was narrower. Does anything get past the rules that hold *whatever the scope says*: rows that only grow, a decision that stays decided, a proposal that keeps its identity, and one tenant that cannot stop another?

Each finding has a test that failed before its fix and passes after (`privilege_test.go`). The fixes are migrations `0010` to `0012` and a stricter check of the application role at start.

## Found and fixed

### A catalog of its own opened the append-only guard

The guard on append-only rows lets a delete through only for the table's owner with the purge setting on. It asked who owns the table by reading `pg_class`, unqualified, through the session's search path. A session of the application role needs no right to create a temporary table called `pg_class` that names itself the owner, put the temporary schema first in its path, and turn the purge setting on, which any role may set. The guard then let the delete through.

- **With today's grants:** any session could delete any tenant's sign-in links, used or waiting. A waiting link then stopped working.
- **With a delete right granted by mistake:** log events and other append-only rows went too. The threat model said such a right "still removes nothing".

**Fix:** every trigger function now runs with a search path of its own: the catalog, then pgmandate's schema, then the temporary schema last, where it can shadow nothing (`0010`). A test lists every trigger function and fails on one without it, so a guard written later without one fails CI.

### An operator of its own reopened a decided proposal

The same path problem, for operators. A role that may create a schema can define `<>` on text to always answer false, put its schema ahead of the catalog, and update a rejected proposal back to waiting. The guard's "already decided" test used that `<>` and never fired.

The application role pgmandate makes cannot create a schema. But the check at start accepted one that could, and `GRANT ALL ON DATABASE`, which many guides recommend, gives exactly that.

**Fix:** the same pinned path (`0010`), and the check at start now also refuses an application role that may create a schema, or create in any schema but `public` (`CheckAppRole`). `public` keeps its warning at setup.

### A role with no rights could freeze a tenant, and then every tenant

A tenant's log, its people and each agent's limits were held by advisory locks. Any role that can connect may take an advisory lock, and the keys a tenant holds are listed in `pg_locks`, which every role can read.

A role with only the right to connect read a tenant's key while it wrote, took the lock, and held it. The tenant's writes then waited with no end, each holding one of the server's connections. Once the pool was full, another tenant's proposal failed too.

The docs claimed nothing about availability against other database roles, so this was a gap, not a broken claim. It was the question the roadmap asked.

**Fix:** the locks are now rows, one per tenant and name, locked `FOR NO KEY UPDATE` (`mandate.lock_tenant`, `0011`). Locking a row needs a right on its table, which only the application role has, and row level security keeps each tenant to its own row. They are taken where and in the order the advisory locks were, so no new deadlock order comes of it.

The cost, measured with `BenchmarkDecisions` before and after on the same laptop, three runs each, in decisions a second:

| | Before | After |
|---|---|---|
| One tenant, one worker | 107–111 | 94–110 |
| One tenant, eight workers | 339–354 | 297–337 |
| Eight tenants, one worker each | 478–521 | 499–514 |

One tenant with one worker, and eight tenants, are within the laptop's noise. One tenant with eight workers is slower: about 8% in the first version, and between about 3% and 9% across runs once the existing row is locked first and inserted only the first time; the table's run is the slower one. Measured on a laptop with other work running, so the figures are for comparison, not a promise.

### A decision could give a proposal a new id

The guard on a person's decision lists the fields a decision keeps, and the id was not among them. A reviewer's session could reject a proposal and change its id in the same statement, with the verdict written for the new id. The log's events, which name the proposal by id, were then about a proposal that no longer existed, and the chain still verified.

**Fix:** a proposal keeps its id, whoever changes it (`0012`).

## Admitted, and confirmed

- The application role may set the purge setting, and any other `mandate.*` setting, itself. Alone that deletes nothing: it has no delete right on the log or on tenants, and the guard checks the current user.
- Any scope can be declared, the system's while executing a named proposal included, and `notifier_of` answers under a declared system scope.
- Sessions and sign-in links are global tables without row level security, so arbitrary SQL can list or insert them.
- The application role with arbitrary SQL can still hold a tenant's locks, after declaring its scope.

## Tried, and held

- The application role calling `purge_tenant`: refused, and it has no right to execute it. With the purge setting on, a delete from the log or from tenants: refused, for want of a grant.
- No cascade on delete or update leads from a table the application may delete from (sessions, sign-in links, the job queue) into an append-only table.
- Every function that runs with its owner's rights (`resolve_agent_token`, `person_for_session`, `tenants_for_sign_in`, `purge_tenant`, `all_tenant_ids`, `tenants_with_due_work`, `notifier_of`):
  - has a fixed search path with the temporary schema last;
  - is not executable by `PUBLIC`, only by the application role (`purge_tenant` by the owner alone);
  - is refused to a role with no rights;
  - and writes nothing, so none can be borrowed to delete as the owner.
- Abusing their arguments: lookups are exact matches and return ids or a single row.
- The application role cannot take on the owner's role, set `session_replication_role`, create a trigger on pgmandate's tables, create in pgmandate's schema, create a schema, or create in `public` (Postgres 15 and later).
- A person of one tenant, declared in another tenant's scope, cannot decide its proposals. In their own scope, an update to the other tenant's proposal finds no row.
- An execution by the system without a basis: refused. `may_write_for` under one tenant's system scope, naming another tenant's proposal: false.
- A verdict naming another person as its author is written as the session's person. An actor kind outside person, agent and system cannot write an event.
- A fork of the log from a stale snapshot is refused by the key on tenant and sequence.
- Every check that relies on a lock takes the lock inside the trigger itself, so no path skips it.
- The receiver's address:
  - it is checked at the address actually dialled, after the name is looked up, so a name that resolves inward, or rebinds, is refused;
  - decimal, hex and octal forms of loopback are refused, as are IPv4 addresses inside IPv6, link-local addresses and cloud metadata addresses;
  - redirects are never followed, and no proxy setting is read.

  The older ways of wrapping IPv4 in IPv6 (`::/96`, `::ffff:0:0:0/96`) and two reserved ranges were not refused. Nothing showed them reachable, and they are refused now.

## Still open

- First-time setup is held by an advisory lock, which a role with no rights can still take. Held, it stops only the setup of the first tenant.
- The service sets no lock timeout, so a lock the application role itself holds, as arbitrary SQL can, holds every write waiting on it.
- SQL functions (`may_write_for`, and the checks written in SQL) resolve names in the session's path. Pinning that path would stop a policy inlining them. The PL/pgSQL helpers, such as the condition's evaluator and the plan's check, which a CHECK constraint calls in the writing session, run with the fixed path too, since PL/pgSQL is never inlined. Only a role that may create a schema can shadow them, and the start refuses such a role. On Postgres 14 and older, `public` is open to every role, which setup warns about.
- A role that may create a schema could name one after the owner, which comes first in the owner's search path during migrations. This was not shown to work, and the start now refuses such a role anyway.

None of this replaces an outside review.
