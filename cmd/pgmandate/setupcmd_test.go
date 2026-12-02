package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate/pkg/testkit"
)

// A tenant is set up from a file on the command line: plan says what would
// change and changes nothing, apply asks once and makes the changes as an
// owner, setup writes the tenant back as a file that plans as nothing to
// change, and agent token issues the token apply does not hand out.
func TestATenantIsSetUpFromAFile(t *testing.T) {
	ctx := context.Background()
	pg, err := testkit.StartPostgres(ctx)
	require.NoError(t, err)
	defer pg.Close()
	t.Setenv("MANDATE_DATABASE_URL", pg.OwnerUrl)
	t.Setenv("MANDATE_APP_PASSWORD", "app")
	var out bytes.Buffer
	require.NoError(t, run(ctx, "tenant", []string{"create", "-name", "Co", "-owner", "o@test.example", "-owner-name", "O"}, &out))
	tenant := submatch(t, `tenant ([0-9a-f-]{36})`, out.String())
	require.NoError(t, run(ctx, "person", []string{"add", "-tenant", tenant, "-as", "o@test.example", "-email", "r@test.example", "-name", "R", "-role", "reviewer"}, &out))

	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "schemas"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "schemas", "refund.json"),
		[]byte(`{"type":"object","required":["order_id"],"properties":{"order_id":{"type":"string"},"amount_paid":{"type":"number"}}}`), 0o600))
	until := time.Now().UTC().AddDate(0, 0, 60).Format("2006-01-02")
	file := filepath.Join(dir, "setup.yaml")
	write := func(budget string) {
		require.NoError(t, os.WriteFile(file, []byte(`version: 1
actions:
  - key: refunds.issue
    risk: low
    without_a_person: true
    url: https://billing.example/hooks/pgmandate
    schema_file: schemas/refund.json   # read from beside this file
agents:
  - name: billing-bot
    mode: live
mandates:
  - agent: billing-bot
    actions: [refunds.issue]
    budget: `+budget+`
    condition: payload.amount_paid <= 50
    policy: AI-POLICY-1 §4
    until: `+until+`
`), 0o600))
	}
	write("200")
	do := func(command string, args ...string) (string, error) {
		out.Reset()
		err := run(ctx, command, args, &out)
		return out.String(), err
	}

	// Plan: what would change, and nothing changed.
	got, err := do("plan", "-tenant", tenant, "-f", file)
	require.NoError(t, err)
	require.Contains(t, got, "actions\n  + refunds.issue\n")
	require.Contains(t, got, "agents\n  + billing-bot\n")
	require.Contains(t, got, "mandates\n  + AI-POLICY-1 §4\n      billing-bot may have refunds.issue carried out without a person, up to low risk, 200 a month, only when payload.amount_paid <= 50")
	require.Contains(t, got, "3 changes. Nothing was changed: pgmandate apply makes them.\n")
	_, err = do("plan", "-tenant", tenant, "-f", file, "-fail-on-changes")
	require.ErrorIs(t, err, errDiffers, "a tenant that is not as the file says, for a scheduled check")
	listed, err := do("actions", "-tenant", tenant)
	require.NoError(t, err)
	require.Empty(t, listed)

	// Apply asks once; anything but yes changes nothing.
	stdin = strings.NewReader("y\n")
	defer func() { stdin = os.Stdin }()
	got, err = do("apply", "-tenant", tenant, "-as", "o@test.example", "-f", file)
	require.NoError(t, err)
	require.Contains(t, got, "Make these 3 changes as o@test.example? Only yes is taken: ")
	require.Contains(t, got, "Nothing was changed.")
	listed, _ = do("actions", "-tenant", tenant)
	require.Empty(t, listed)
	// With nobody there to answer, as in a pipeline that forgot -yes, it
	// is an error, not a quiet "no".
	stdin = strings.NewReader("")
	got, err = do("apply", "-tenant", tenant, "-as", "o@test.example", "-f", file)
	require.ErrorContains(t, err, "there was no answer to read; -yes applies without the question")
	require.Contains(t, got, "Nothing was changed.")
	listed, _ = do("actions", "-tenant", tenant)
	require.Empty(t, listed)
	// Who applies is always said, and is an owner.
	_, err = do("apply", "-tenant", tenant, "-f", file, "-yes")
	require.ErrorContains(t, err, "apply needs -as")
	got, err = do("apply", "-tenant", tenant, "-as", "r@test.example", "-f", file, "-yes")
	require.Error(t, err, "a reviewer does not apply")
	require.Contains(t, got, "Stopped at action refunds.issue, after 0 of 3")
	listed, _ = do("actions", "-tenant", tenant)
	require.Empty(t, listed)

	stdin = strings.NewReader("yes\n")
	got, err = do("apply", "-tenant", tenant, "-as", "o@test.example", "-f", file)
	require.NoError(t, err)
	require.Contains(t, got, "done  + action refunds.issue\ndone  + agent billing-bot\ndone  + mandate AI-POLICY-1 §4\n")
	require.Contains(t, got, "Next, by hand:\n  refunds.issue: tell the receiver at billing.example its audience pgm:"+tenant+":refunds.issue:")
	require.Contains(t, got, "issue its token: pgmandate agent token -as o@test.example -agent billing-bot\n", "a command that runs as it is printed")
	require.Contains(t, got, "to try it: pgmandate receiver -tenant "+tenant+" -audience pgm:")
	require.Contains(t, got, "Applied: 3 changes.\n")
	require.NotContains(t, got, "mnd_", "apply prints no token")

	got, err = do("plan", "-tenant", tenant, "-f", file, "-fail-on-changes")
	require.NoError(t, err, "at rest")
	require.Contains(t, got, "Nothing to change: the tenant is as "+file+" says.\n")

	// The token apply does not hand out, by the agent's name.
	got, err = do("agent", "token", "-tenant", tenant, "-as", "o@test.example", "-agent", "billing-bot", "-days", "30")
	require.NoError(t, err)
	require.Regexp(t, `token mnd_\S+\n\nThe token is shown once\.`, got)
	// The tenant may be left out here too, as wherever -as is given.
	got, err = do("agent", "token", "-as", "o@test.example", "-agent", "billing-bot")
	require.NoError(t, err)
	require.Contains(t, got, "token mnd_")
	_, err = do("agent", "token", "-tenant", tenant, "-as", "o@test.example", "-agent", "nobody")
	require.ErrorContains(t, err, `no agent named "nobody"`)
	_, err = do("agent", "token", "-tenant", tenant, "-as", "r@test.example", "-agent", "billing-bot")
	require.Error(t, err, "a reviewer issues no token")

	// The tenant written back is a file that changes nothing in it.
	got, err = do("setup", "-tenant", tenant)
	require.NoError(t, err)
	require.Contains(t, got, "# It holds no secret")
	require.Contains(t, got, "version: 1\n")
	require.Contains(t, got, "until: "+until+"\n")
	require.NotContains(t, got, "mnd_")
	described := filepath.Join(dir, "described.yaml")
	require.NoError(t, os.WriteFile(described, []byte(got), 0o600))
	got, err = do("plan", "-tenant", tenant, "-f", described, "-prune", "-fail-on-changes")
	require.NoError(t, err, got)

	// A changed budget is one line that says what it means.
	write("300")
	got, err = do("apply", "-tenant", tenant, "-as", "o@test.example", "-f", file, "-yes")
	require.NoError(t, err)
	require.Contains(t, got, "  ~ AI-POLICY-1 §4\n      budget 200 → 300 a month\n      A mandate is never edited: this one is revoked and a new one granted in its place; between the two, what it covers waits for a person\n      The new one's budget counts from zero this month\n      The old one has allowed 0 of 200 this month\n")
	require.Contains(t, got, "Applied: 1 change.\n")
	mandates, err := do("mandates", "-tenant", tenant)
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(mandates, "AI-POLICY-1 §4"), "one in force: %s", mandates)

	// What is applied is what was shown: a change made by hand while the
	// question stands is seen, and nothing is applied.
	write("400")
	stdin = &answerAfter{answer: "yes\n", first: func() {
		var quiet bytes.Buffer
		require.NoError(t, run(ctx, "action", []string{"define", "-tenant", tenant, "-as", "o@test.example", "-key", "tickets.close", "-risk", "low", "-connector", "none"}, &quiet))
	}}
	got, err = do("apply", "-tenant", tenant, "-as", "o@test.example", "-f", file)
	require.ErrorContains(t, err, "the plan is no longer the one that was answered; nothing was changed")
	require.Contains(t, got, "Make this 1 change as o@test.example? Only yes is taken: ")
	require.Contains(t, got, "The tenant changed while the question stood. The plan is now:")
	require.Contains(t, got, "action  tickets.close")
	mandates, _ = do("mandates", "-tenant", tenant)
	require.Contains(t, mandates, "300", "the budget is as it was")
	write("300")

	// A file that cannot be applied says why, and nothing is changed.
	require.NoError(t, os.WriteFile(file, []byte("version: 1\nmandates:\n  - actions: [orders.*]\n    budget: 1\n    policy: P\n    until: "+until+"\n"), 0o600))
	got, err = do("apply", "-tenant", tenant, "-as", "o@test.example", "-f", file, "-yes")
	require.ErrorContains(t, err, "cannot be applied as written; nothing was changed")
	require.Contains(t, got, "cannot be applied as written\n  ! mandate P: orders.* names no action of this tenant")
	mandates, _ = do("mandates", "-tenant", tenant)
	require.Equal(t, 1, strings.Count(mandates, "AI-POLICY-1 §4"), "still in force")

	// The tenant may be left out when -as names a person of one tenant.
	got, err = do("setup", "-as", "o@test.example")
	require.NoError(t, err)
	require.Contains(t, got, "key: refunds.issue")
	_, err = do("plan", "-as", "nobody@test.example", "-f", described)
	require.ErrorContains(t, err, "nobody@test.example belongs to no tenant here")
	require.NoError(t, run(ctx, "tenant", []string{"create", "-name", "Second", "-owner", "o@test.example", "-owner-name", "O"}, &out))
	_, err = do("plan", "-as", "o@test.example", "-f", described)
	require.ErrorContains(t, err, "o@test.example belongs to 2 tenants; name one: Co (-tenant "+tenant+"), Second (-tenant ")
	_, err = do("plan", "-tenant", "acme", "-f", described)
	require.ErrorContains(t, err, "-tenant must be a tenant id")
	// A tenant that is not there is not an empty one: its plan would be
	// everything, and its setup a file that revokes every mandate elsewhere.
	missing := "7d0c1e2f-0000-4000-8000-000000000000"
	_, err = do("plan", "-tenant", missing, "-f", described)
	require.ErrorContains(t, err, "tenant "+missing)
	got, err = do("setup", "-tenant", missing)
	require.ErrorContains(t, err, "tenant "+missing)
	require.NotContains(t, got, "version: 1")

	// What the command needs is said before a database is opened.
	_, err = do("plan", "-f", file)
	require.ErrorContains(t, err, "plan needs -tenant, the tenant id, or -as")
	_, err = do("plan", "-tenant", tenant)
	require.ErrorContains(t, err, "plan needs -f")
	require.NoError(t, os.WriteFile(file, []byte("version: 1\nmandates:\n  - actions: [a.b]\n    budget: 1\n    policy: P\n    until: "+until+"\n    conditions: payload.x == 1\n"), 0o600))
	_, err = do("plan", "-tenant", tenant, "-f", file)
	require.ErrorContains(t, err, "field conditions not found", "a misspelt key is never ignored")
}

// stageOf removes the "# " from the lines under each comment of the
// quickstart's file that starts with the marker, down to the next empty
// line: what the README asks a person to do, and what smoke.sh does.
func stageOf(text, marker string) string {
	var out []string
	on := false
	for _, line := range strings.Split(text, "\n") {
		switch {
		case strings.Contains(line, "# "+marker+":"):
			on = true
		case on && strings.TrimSpace(line) == "":
			on = false
		case on:
			line = strings.Replace(line, "# ", "", 1)
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// The quickstart's own file applies stage by stage, as the README walks
// it: as it is shipped, then with its mandate, then with the action
// decided on facts and the stand-in checker's key.
func TestTheQuickstartsFileAppliesStageByStage(t *testing.T) {
	ctx := context.Background()
	pg, err := testkit.StartPostgres(ctx)
	require.NoError(t, err)
	defer pg.Close()
	t.Setenv("MANDATE_DATABASE_URL", pg.OwnerUrl)
	t.Setenv("MANDATE_APP_PASSWORD", "app")
	var out bytes.Buffer
	require.NoError(t, run(ctx, "tenant", []string{"create", "-name", "Co", "-owner", "o@test.example", "-owner-name", "O"}, &out))
	shipped, err := os.ReadFile("../../deploy/quickstart/setup.yaml")
	require.NoError(t, err)
	dir := t.TempDir()
	out.Reset()
	require.NoError(t, run(ctx, "checker", []string{"key", "-key-file", filepath.Join(dir, "checker.key")}, &out))
	key := submatch(t, `public key  (\S+)`, out.String())
	// A date within a year, whatever the shipped one is by now.
	dated := regexp.MustCompile(`until: \S+`).ReplaceAllString(string(shipped), "until: "+time.Now().UTC().AddDate(0, 0, 300).Format("2006-01-02"))
	apply := func(name, text string) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
		out.Reset()
		require.NoError(t, run(ctx, "apply", []string{"-as", "o@test.example", "-f", path, "-yes"}, &out), out.String())
		return out.String()
	}

	got := apply("1.yaml", dated)
	require.Contains(t, got, "done  + action tickets.create\ndone  + agent helpdesk-bot\n")
	require.Contains(t, got, "Applied: 2 changes.")
	require.Contains(t, got, "tickets.create: tell the receiver at 127.0.0.1:8586 its audience pgm:")

	withMandate := stageOf(dated, "Mandate")
	got = apply("2.yaml", withMandate)
	require.Contains(t, got, "helpdesk-bot may have tickets.* carried out without a person, up to low risk, 10 a month, until ")
	require.Contains(t, got, "Applied: 1 change.")

	withFacts := strings.Replace(stageOf(withMandate, "Facts"), "PUT THE PUBLIC KEY HERE", key, 1)
	got = apply("3.yaml", withFacts)
	require.Contains(t, got, "done  + action refunds.issue\ndone  + mandate AI-POLICY-2026-01 §5\n")
	require.Contains(t, got, "refunds.issue: tell the checker at 127.0.0.1:8587 its audience pgm:")
	require.Contains(t, got, "only when facts.amount_paid <= 50")
	// The shipped file says a date a person can still use, or how to fix it.
	require.Contains(t, string(shipped), "if the date has passed, set one within a year")
}

// answerAfter is a person who answers once something has happened: first
// runs before the answer is read.
type answerAfter struct {
	answer string
	first  func()
	read   bool
}

func (a *answerAfter) Read(p []byte) (int, error) {
	if a.read {
		return 0, io.EOF
	}
	a.read = true
	a.first()
	return copy(p, a.answer), nil
}
