package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate/internal/setup"
	"github.com/andreas-lindfalk/pgmandate/pkg/testkit"
)

// An owner gives a mandate examples from the command line: at the grant,
// where one that does not hold refuses it whatever -anyway says, and in
// place on a mandate in force. examples prints them as a file it takes
// back; mandates and action define say when one no longer holds.
func TestTheCommandLineGivesAMandateExamples(t *testing.T) {
	ctx := context.Background()
	pg, err := testkit.StartPostgres(ctx)
	require.NoError(t, err)
	defer pg.Close()
	t.Setenv("MANDATE_DATABASE_URL", pg.OwnerUrl)
	t.Setenv("MANDATE_APP_PASSWORD", "app")
	var out bytes.Buffer
	text := func(command string, args ...string) (string, error) {
		out.Reset()
		err := run(ctx, command, args, &out)
		return out.String(), err
	}
	got, err := text("tenant", "create", "-name", "Co", "-owner", "o@test.example", "-owner-name", "O", "-json")
	require.NoError(t, err)
	tenant := oneJsonLine(t, got)["tenantId"].(string)
	got, err = text("tenant", "create", "-name", "Other", "-owner", "p@test.example", "-owner-name", "P", "-json")
	require.NoError(t, err)
	otherTenant := oneJsonLine(t, got)["tenantId"].(string)
	as := []string{"-tenant", tenant, "-as", "o@test.example"}
	define := func(args ...string) (string, error) {
		return text("action", append(append([]string{"define"}, as...), append([]string{"-key", "refunds.issue"}, args...)...)...)
	}
	_, err = define("-may-execute", "-url", "https://shop.example/hooks", "-schema", refundSchema)
	require.NoError(t, err)

	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
		return path
	}
	examples := write("examples.yaml", `
- name: a customer of ours
  payload: {customer_id: C-1, account_id: A-1}
  expect: allow
- name: not a customer id
  payload: {customer_id: C-2, account_id: A-2}
  expect: wait
  because: condition_not_met
`)
	grant := append(slices.Clone(as), "-actions", "refunds.issue", "-budget", "10", "-policy", "REFUNDS-1")

	// A condition on the account where the customer was meant: the second
	// example says so, and -anyway does not pass it.
	for _, anyway := range [][]string{nil, {"-anyway"}} {
		got, err = text("grant", append(append(slices.Clone(grant), "-condition", `payload.account_id != "A-9"`, "-examples", examples), anyway...)...)
		require.ErrorContains(t, err, "-anyway does not grant past an example")
		require.Equal(t, "An example does not hold:\n"+
			`  the example "not a customer id" expects to wait for condition_not_met, and would be allowed`+"\n", got)
	}
	got, err = text("mandates", "-tenant", tenant)
	require.NoError(t, err)
	require.Empty(t, got, "nothing was granted")

	got, err = text("grant", append(slices.Clone(grant), "-condition", `payload.customer_id == "C-1"`, "-examples", examples)...)
	require.NoError(t, err)
	require.Contains(t, got, "  2 examples, each holds\n")
	id := submatch(t, `mandate ([0-9a-f-]{36}):`, got)

	// Printed as a file examples -f takes back, each saying whether it
	// holds.
	got, err = text("examples", "-tenant", tenant, "-mandate", id)
	require.NoError(t, err)
	require.Contains(t, got, "# The examples of mandate "+id+" (REFUNDS-1); pgmandate examples -f sets them.\n")
	require.Contains(t, got, `# holds: the example "a customer of ours" expects to be allowed, and would be allowed`+"\n- name: a customer of ours\n  payload:\n")
	require.NotContains(t, got, "action:", "left out: the mandate covers one action")
	printed, err := setup.ParseExamples([]byte(got))
	require.NoError(t, err)
	require.Len(t, printed, 2)
	require.Equal(t, "not a customer id", printed[1].Name)

	// Set in place: the same mandate.
	changed := write("changed.json", `[{"name": "another customer", "payload": {"customer_id": "C-3", "account_id": "A-3"}, "expect": "wait"}]`)
	got, err = text("examples", "-tenant", tenant, "-as", "o@test.example", "-mandate", id, "-f", changed)
	require.NoError(t, err)
	require.Equal(t, "mandate "+id+` carries 1 example; it stays in force, and its budget and "at most" keep counting`+"\n"+
		`  holds  the example "another customer" expects to wait, and would wait for condition_not_met (payload.customer_id == "C-1" (payload.customer_id is "C-3"))`+"\n", got)
	wrong := write("wrong.yaml", "- {name: C-3 allowed, payload: {customer_id: C-3, account_id: A-3}, expect: allow}\n")
	got, err = text("examples", "-tenant", tenant, "-as", "o@test.example", "-mandate", id, "-f", wrong)
	require.ErrorContains(t, err, "they were not set")
	require.Contains(t, got, `  the example "C-3 allowed" expects to be allowed, and would wait for condition_not_met`)
	_, err = text("examples", "-tenant", tenant, "-mandate", id, "-f", changed)
	require.ErrorContains(t, err, "examples -f needs -as")
	_, err = text("examples", "-tenant", otherTenant, "-mandate", id)
	require.Error(t, err, "another tenant's mandate is not found")

	// Made stricter, the action is defined, and says which mandate now
	// carries an example that no longer holds; the list marks it.
	_, err = text("examples", "-tenant", tenant, "-as", "o@test.example", "-mandate", id, "-f", examples)
	require.NoError(t, err)
	got, err = define("-risk", "medium")
	require.NoError(t, err)
	require.Contains(t, got, `note: mandate REFUNDS-1 (`+id[:8]+`) has an example that no longer holds: the example "a customer of ours" expects to be allowed, and would wait for risk_above_mandate`+"\n")
	got, err = text("mandates", "-tenant", tenant)
	require.NoError(t, err)
	require.Contains(t, got, `  ! an example no longer holds: the example "a customer of ours" expects to be allowed, and would wait for risk_above_mandate`+"\n")
	require.NotContains(t, got, "each holds")

	// An action an embedded host carries out in its own code is not
	// judged by a process without that code, and says so.
	_, err = text("action", append(append([]string{"define"}, as...), "-key", "tickets.close", "-connector", "builtin", "-may-execute")...)
	require.NoError(t, err)
	got, err = text("grant", append(slices.Clone(as), "-actions", "tickets.close", "-budget", "10", "-policy", "TICKETS-1")...)
	require.NoError(t, err)
	builtin := submatch(t, `mandate ([0-9a-f-]{36}):`, got)
	got, err = text("examples", "-tenant", tenant, "-as", "o@test.example", "-mandate", builtin, "-f", write("builtin.yaml", "- {name: any ticket, payload: {}, expect: allow}\n"))
	require.NoError(t, err)
	require.Contains(t, got, `  not judged  the example "any ticket" expects to be allowed, and is not judged here`)
	require.NotContains(t, got, "  holds  ")

	// [] removes them.
	got, err = text("examples", "-tenant", tenant, "-as", "o@test.example", "-mandate", id, "-f", write("none.yaml", "[]\n"))
	require.NoError(t, err)
	require.Contains(t, got, "carries 0 examples")
	got, err = text("examples", "-tenant", tenant, "-mandate", id)
	require.NoError(t, err)
	require.Contains(t, got, "# It carries none.\n[]\n")

	// Each flag only where it is read; a file that does not read is said
	// before anything is opened.
	_, err = text("try", append(slices.Clone(grant[:len(grant)-2]), "-examples", examples)...)
	require.ErrorContains(t, err, "try: -examples is for grant")
	_, err = text("grant", append(slices.Clone(grant), "-f", examples)...)
	require.ErrorContains(t, err, "grant: -f is for examples")
	_, err = text("grant", append(slices.Clone(grant), "-examples", write("bad.yaml", "- {name: a, payload: {}, expect: allow, colour: red}\n"))...)
	require.ErrorContains(t, err, "grant: -examples: ")
	_, err = text("examples", "-tenant", tenant, "-mandate", "nope")
	require.ErrorContains(t, err, "-mandate must be a mandate id")
}
