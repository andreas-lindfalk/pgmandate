package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/andreas-lindfalk/pgmandate"
	"github.com/andreas-lindfalk/pgmandate/internal/setup"
	"github.com/andreas-lindfalk/pgmandate/pkg/actor"
	"github.com/andreas-lindfalk/pgmandate/pkg/jobs"
)

// errDiffers is returned by plan -fail-on-changes when the tenant is not as
// the file says: main exits with 2 for it, apart from an error's 1.
var errDiffers = errors.New("the tenant is not as the file says")

// setupCommand is plan, apply and setup (docs/design-apply-file.md): a
// tenant's actions, agents and mandates as a file, compared with the
// tenant, applied as a person, and written back out.
func setupCommand(ctx context.Context, cfg config, command string, args []string, out io.Writer) error {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	tenant := flags.String("tenant", "", "tenant id; left out, the one tenant the person named with -as belongs to")
	as := flags.String("as", "", "email of the owner applying; for plan and setup, only to find the tenant when -tenant is left out")
	var path *string
	var prune, yes, failOnChanges *bool
	if command != "setup" {
		path = flags.String("f", "", "the setup file")
		prune = flags.Bool("prune", false, "remove the actions and revoke the agents the file does not have; a revoked agent is not brought back")
	}
	switch command {
	case "apply":
		yes = flags.Bool("yes", false, "apply without asking, for a pipeline")
	case "plan":
		failOnChanges = flags.Bool("fail-on-changes", false, "exit with 2 when applying would change anything")
	}
	if err := flags.Parse(args); err != nil {
		return helpOr(err, command, flags, out)
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("%s: %q is not a flag", command, flags.Arg(0))
	}
	if *tenant == "" && *as == "" {
		return fmt.Errorf("%s needs -tenant, the tenant id, or -as, the email of a person who belongs to one tenant", command)
	}
	var err error
	var file setup.File
	if command != "setup" {
		if *path == "" {
			return fmt.Errorf("%s needs -f, the setup file", command)
		}
		// Read before anything is opened: a file that is wrong is said
		// without a database.
		if file, err = setup.Read(*path); err != nil {
			return err
		}
	}
	if command == "apply" && *as == "" {
		return errors.New("apply needs -as, the email of the owner applying: every change is recorded as that person's")
	}

	pool, err := openApp(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	tenantId, err := uuid.Parse(*tenant)
	if *tenant == "" {
		tenantId, err = tenantOf(ctx, pool, *as)
	} else if err != nil {
		err = errors.New("-tenant must be a tenant id")
	}
	if err != nil {
		return err
	}
	queue := jobs.NewQueue(pool)
	kernel := newKernel(pool, queue, cfg.allowPrivate, cfg.publicUrl, nil)
	if err := queue.Init(1); err != nil {
		return err
	}
	reading := actor.AsSystem(ctx, tenantId)
	// The tenant is there: one that is not reads as an empty one, whose
	// plan is everything and whose setup, applied elsewhere, would revoke
	// every mandate.
	t, err := kernel.Tenants.Get(reading)
	if err != nil {
		return fmt.Errorf("tenant %s: %w", tenantId, err)
	}

	if command == "setup" {
		return describeSetup(reading, kernel, out)
	}
	// One apply of a tenant at a time, from the plan it applies to its last
	// call: two at once would each see a mandate as not granted yet. With
	// -yes the plan below is that plan; with the question, the tenant is
	// taken after the answer, and the plan built again.
	if command == "apply" && *yes {
		release, err := setup.Lock(ctx, kernel, tenantId)
		if err != nil {
			return err
		}
		defer unlock(ctx, release)
	}
	now, err := databaseNow(ctx, pool)
	if err != nil {
		return err
	}
	plan, err := setup.Build(reading, kernel, file, now, setup.Options{Prune: *prune})
	if err != nil {
		return err
	}
	// Which tenant, first: it is what is about to change, and its id is
	// what a receiver and a checker are started with.
	fmt.Fprintf(out, "tenant %s (%s)\n", t.Id, t.Name)
	fmt.Fprint(out, plan.Text())
	switch {
	case len(plan.Problems) > 0:
		return fmt.Errorf("%s: %s cannot be applied as written; nothing was changed", command, *path)
	case len(plan.Changes) == 0:
		fmt.Fprintf(out, "Nothing to change: the tenant is as %s says.\n", *path)
		return nil
	}
	if command == "plan" {
		fmt.Fprintf(out, "%s. Nothing was changed: pgmandate apply makes them.\n", countChanges(len(plan.Changes)))
		if *failOnChanges {
			return errDiffers
		}
		return nil
	}

	person, err := kernel.Tenants.FindPerson(reading, *as)
	if err != nil {
		return err
	}
	if !*yes {
		these := "these"
		if len(plan.Changes) == 1 {
			these = "this"
		}
		fmt.Fprintf(out, "Make %s %s as %s? Only yes is taken: ", these, countChanges(len(plan.Changes)), person.Email)
		answer, err := bufio.NewReader(stdin).ReadString('\n')
		if file, isFile := stdin.(*os.File); !isFile || !isTerminal(file) {
			// The answer was not typed at a terminal, so no line ended there.
			fmt.Fprintln(out)
		}
		if err != nil && strings.TrimSpace(answer) == "" {
			// Nobody was there to answer, as in a pipeline: not a "no".
			fmt.Fprintln(out, "Nothing was changed.")
			return errors.New("apply: there was no answer to read; -yes applies without the question")
		}
		if strings.TrimSpace(answer) != "yes" {
			fmt.Fprintln(out, "Nothing was changed.")
			return nil
		}
		// The question may have stood open for any length of time. What is
		// applied is what was shown: if the tenant changed meanwhile, the
		// plan is not the one that was answered. How much a mandate has
		// been used is not part of that: it moves with every execution.
		release, err := setup.Lock(ctx, kernel, tenantId)
		if err != nil {
			return err
		}
		defer unlock(ctx, release)
		if now, err = databaseNow(ctx, pool); err != nil {
			return err
		}
		again, err := setup.Build(reading, kernel, file, now, setup.Options{Prune: *prune})
		if err != nil {
			return err
		}
		if !again.Same(plan) {
			fmt.Fprintf(out, "The tenant changed while the question stood. The plan is now:\n%s", again.Text())
			return errors.New("apply: the plan is no longer the one that was answered; nothing was changed. Run it again")
		}
		plan = again
	}
	result, err := setup.Apply(actor.AsPerson(ctx, tenantId, person.Id), kernel, plan, person.Email)
	for _, change := range result.Done {
		fmt.Fprintf(out, "done  %s %s %s\n", change.Op, change.Kind, change.Name)
	}
	if len(result.Notes) > 0 {
		fmt.Fprintln(out, "\nNext, by hand:")
		for _, note := range result.Notes {
			fmt.Fprintf(out, "  %s\n", note)
		}
	}
	switch {
	case err != nil && result.Failed != nil:
		// Revokes come first and grants last, so what runs without a
		// person now is allowed by the tenant as it was or by the file.
		fmt.Fprintf(out, "\nStopped at %s %s, after %d of %d: the plan run again shows what is left, and apply goes on from there.\n",
			result.Failed.Kind, result.Failed.Name, len(result.Done), len(plan.Changes))
		return err
	case err != nil:
		return fmt.Errorf("nothing was changed: %w", err)
	}
	fmt.Fprintf(out, "\nApplied: %s.\n", countChanges(len(result.Done)))
	return nil
}

// unlock gives an apply's lock back, also when the apply's own context has
// ended, and without waiting on a database that no longer answers.
func unlock(ctx context.Context, release func(context.Context)) {
	within, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	release(within)
}

// isTerminal says whether a file is a terminal, where a typed answer ends
// its own line.
func isTerminal(file *os.File) bool {
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// describeSetup prints the tenant's setup as a file.
func describeSetup(ctx context.Context, kernel *pgmandate.Kernel, out io.Writer) error {
	file, unnamed, err := setup.Describe(ctx, kernel)
	if err != nil {
		return err
	}
	written, err := file.Marshal()
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "# The tenant's setup: its actions, its agents and its mandates (pgmandate setup).")
	fmt.Fprintln(out, "# pgmandate plan -f shows what applying a file would change; pgmandate apply -f makes the changes.")
	fmt.Fprintln(out, "# It holds no secret: no agent token, and no notification address.")
	for _, sentence := range unnamed {
		// A mandate of a revoked agent, or of an agent whose name another
		// shares: a file cannot name it, so applying this file revokes it.
		fmt.Fprintf(out, "# Not in this file, and revoked when it is applied: %s\n", strings.ReplaceAll(sentence, "\n", " "))
	}
	_, err = out.Write(written)
	return err
}

// tenantOf finds the one tenant a person belongs to, by email, as signing
// in does. Several, and it says which, so one can be named with -tenant.
func tenantOf(ctx context.Context, pool *pgxpool.Pool, email string) (uuid.UUID, error) {
	rows, err := pool.Query(ctx, `SELECT tenant_id, tenant_name FROM mandate.tenants_for_sign_in($1, NULL, NULL)`, email)
	if err != nil {
		return uuid.Nil, err
	}
	defer rows.Close()
	var ids []uuid.UUID
	var names []string
	for rows.Next() {
		var id uuid.UUID
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return uuid.Nil, err
		}
		ids, names = append(ids, id), append(names, fmt.Sprintf("%s (-tenant %s)", name, id))
	}
	switch {
	case rows.Err() != nil:
		return uuid.Nil, rows.Err()
	case len(ids) == 0:
		return uuid.Nil, fmt.Errorf("%s belongs to no tenant here", email)
	case len(ids) > 1:
		return uuid.Nil, fmt.Errorf("%s belongs to %d tenants; name one: %s", email, len(ids), strings.Join(names, ", "))
	}
	return ids[0], nil
}

func databaseNow(ctx context.Context, pool *pgxpool.Pool) (time.Time, error) {
	var now time.Time
	err := pool.QueryRow(ctx, `SELECT now()`).Scan(&now)
	return now, err
}

func countChanges(n int) string {
	if n == 1 {
		return "1 change"
	}
	return fmt.Sprintf("%d changes", n)
}
