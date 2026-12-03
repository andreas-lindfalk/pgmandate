# Changing the schema

Read this before adding or changing a file in `schema/`. The rules that bind are in [AGENTS.md](../AGENTS.md); this page is how to follow them without stopping a running tenant.

## What a migration holds while it runs

A migration file is sent to Postgres as one string, so all its statements run in one transaction, and every lock one of them takes is held until the last has finished. A server applies the migrations when it starts, while an older server may still be serving. So a statement that takes a strong lock on a busy table stops that table for as long as the whole file takes.

The busy tables are `proposals`, `events`, `deliveries` and `attestations`. `actions`, `mandates`, `agents` and `persons` are small and seldom written.

## Indexes

- **An index on a table that already exists is built `CONCURRENTLY`,** which does not stop writes:

  ```sql
  CREATE INDEX CONCURRENTLY IF NOT EXISTS proposals_key_idx ON mandate.proposals (…) WHERE …;
  ```

  - It cannot run in a transaction, so it is **the only statement in its file** ([0021](../schema/0021_proposals_key_index.up.sql)). Comments are fine.
  - Such a file cannot set `mandate.schema_level()`, so it is **never the newest file.** Put it before the migration that needs the index, or follow it with one that only sets the level.
  - Its down file is `DROP INDEX CONCURRENTLY IF EXISTS`, alone as well.
  - A build that fails halfway leaves an index marked invalid, which `IF NOT EXISTS` then skips. Drop it and run the migration again ([running.md](running.md)).
- **An index on a table made in the same file** is a plain `CREATE INDEX`.
- **Every index costs on every write.** Add one for a query that needs it, say which in a comment, and make it partial where the query is (`WHERE status = 'pending'`).
- **Lead with `tenant_id`,** then what the query is selective on, then what it sorts or ranges over.

## Columns and constraints

- **A new column is nullable or has a constant default.** Both change only the catalogue. A default that is computed per row rewrites the table.
- **A `CHECK`, a `NOT NULL` or a foreign key added to a busy table reads all of it under a lock that stops everything.** Either:
  - leave it out where a trigger is the only writer of the column, and say so in a comment ([0020](../schema/0020_keys_and_at_most.up.sql)); or
  - add it `NOT VALID` in one file and `VALIDATE CONSTRAINT` in the next, which reads the table without stopping writes.
- **A column's type is not changed in place.** Add a column, write both, move the readers, drop the old one, each in its own release.
- **No backfill of a busy table in a migration.** A new column starts empty, and the rule that reads it says what an empty one means. A proposal made before its action named a key field has no key, and the cap says what then.

## Functions and triggers

- **Every trigger function says `SET search_path = pg_catalog, mandate, pg_temp`,** and names what it reads with its schema. `privilege_test.go` fails on one that does not.
- **A function that is replaced says where it came from:** "As in 0015, with …", and its down file holds the earlier text whole.
- **A count that a rule rests on is made after a lock,** in a statement of its own, under read committed: the mandate's row for what the mandate allowed, the tenant's log lock for what was carried out for a key. The trigger refuses any other isolation level.
- **Locks are taken in one order:** the proposal, the action, the agent, the mandates, the tenant's log. A path that takes two of them the other way round can deadlock with an execution.
- **A rule lives in three places:** the service, which answers with a reason a person can read; the trigger, which has the last word; and a test that writes to the database past the service.

## A new table

The same migration decides ([AGENTS.md](../AGENTS.md)):

- `tenant_id`, with `REFERENCES mandate.tenants (id) ON DELETE CASCADE`, and a row level security policy on it;
- the grants to `mandate_app`, column by column where only some may change;
- a trigger with `mandate.forbid_change()` where rows must never change;
- a test that another tenant cannot see or write the row.

## The files

- **`NNNN_name.up.sql` and `.down.sql`,** the next number, one set for all modules.
- **The newest file sets `mandate.schema_level()` to its own number,** and so does every file that can: all but one that only builds an index. `schema/level_test.go` holds it.
- **A migration that has reached `main` is never changed.** A change is a new file. The one exception is recorded in [decisions.md](decisions.md): the index 0018 built in its transaction moved to 0019.
- **`upgrade_test.go` upgrades what 0.1.0 wrote.** A migration that needs existing rows to be a certain way says what it does with those that are not.
- **A server one version older may run beside the new schema** during a deploy. What it writes must still be accepted, or be refused so that nothing is carried out wrongly: an execution the database refuses waits for a person. Say in the design note which it is.

## Before you hand over

- [ ] No plain `CREATE INDEX` on a table that already exists.
- [ ] No constraint that reads a busy table in the same file that adds it.
- [ ] No rewrite and no backfill of a busy table.
- [ ] Every trigger function sets its search path; a replaced function says where it came from, and the down file restores it.
- [ ] The newest file sets the level, and `go test ./schema/ .` passes, the upgrade test included.
- [ ] A new table has its policy, its grants, its cascade and its test from another tenant.
- [ ] A changed rule is in the service, the trigger, a test past the service, and `model_test.go`.
