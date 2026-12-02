//go:build portfolio

// The golden test of the showcase example: the whole day, without the
// viewer's pacing, against a pgmandate server started from the binary, as
// an outsider would run it. It is behind a build tag, since it builds the
// binary and takes about a minute:
//
//	go test -tags portfolio -timeout 600s ./examples/portfolio/
//	go test -tags portfolio -timeout 600s ./examples/portfolio/ -update    writes the golden file anew
package portfolio_test

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	portfolio "github.com/andreas-lindfalk/pgmandate/examples/portfolio"
	"github.com/andreas-lindfalk/pgmandate/examples/portfolio/day"
	"github.com/andreas-lindfalk/pgmandate/pkg/testkit"
)

var update = flag.Bool("update", false, "write the golden file anew")

// server is a pgmandate to run the day against: where it is, and the
// command and environment an operator of it has.
type server struct {
	url, binary string
	env         []string
}

// startPgmandate builds the binary and serves it on a Postgres of its own.
// With PORTFOLIO_PGMANDATE_URL set it uses the server running there
// instead, with the command in PORTFOLIO_PGMANDATE and this process's
// environment: for working on the example against a server kept running.
func startPgmandate(t *testing.T) server {
	t.Helper()
	if url := os.Getenv("PORTFOLIO_PGMANDATE_URL"); url != "" {
		return server{url: url, binary: os.Getenv("PORTFOLIO_PGMANDATE")}
	}
	ctx := context.Background()
	postgres, owner, err := testkit.StartBarePostgres(ctx)
	require.NoError(t, err)
	t.Cleanup(postgres.Close)

	dir := t.TempDir()
	binary := filepath.Join(dir, "pgmandate")
	build := exec.Command("go", "build", "-o", binary, "../../cmd/pgmandate")
	out, err := build.CombinedOutput()
	require.NoError(t, err, string(out))

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := listener.Addr().String()
	require.NoError(t, listener.Close())
	env := []string{
		"MANDATE_DATABASE_URL=" + owner, "MANDATE_APP_PASSWORD=portfolio-test",
		"MANDATE_HTTP_ADDR=" + addr, "MANDATE_PUBLIC_URL=http://" + addr,
		"MANDATE_SIGNING_KEY_FILE=" + filepath.Join(dir, "signing-key"), "MANDATE_SIGNING_KEY_CREATE=true",
		// The broker is on this machine.
		"MANDATE_ALLOW_PRIVATE_CONNECTORS=true",
	}
	logs, err := os.Create(filepath.Join(dir, "serve.log"))
	require.NoError(t, err)
	serve := exec.Command(binary, "serve")
	serve.Env = append(os.Environ(), env...)
	serve.Stdout, serve.Stderr = logs, logs
	require.NoError(t, serve.Start())
	t.Cleanup(func() {
		_ = serve.Process.Kill()
		_, _ = serve.Process.Wait()
		if t.Failed() {
			if text, err := os.ReadFile(logs.Name()); err == nil {
				t.Logf("pgmandate serve:\n%s", lastLines(string(text), 60))
			}
		}
	})
	return server{url: "http://" + addr, binary: binary, env: env}
}

func lastLines(text string, n int) string {
	count := 0
	for i := len(text) - 1; i >= 0; i-- {
		if text[i] == '\n' {
			if count++; count > n {
				return text[i+1:]
			}
		}
	}
	return text
}

// runDay plays the day once against a server and returns its record.
func runDay(t *testing.T, s server) day.Record {
	t.Helper()
	scenario, err := portfolio.LoadScenario()
	require.NoError(t, err)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	d, err := day.New(day.Config{
		PgmandateUrl: s.url, Binary: s.binary, Env: s.env, BrokerUrl: "http://" + listener.Addr().String(),
		WorkDir: t.TempDir(), Scenario: scenario, Seed: 7,
	})
	require.NoError(t, err)
	broker := &http.Server{Handler: d.BrokerHandler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = broker.Serve(listener) }()
	t.Cleanup(func() { _ = broker.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	record, err := d.Run(ctx)
	if err != nil {
		// What the page would show, to see how far the day came.
		state := d.Feed.State()
		for _, moment := range state.Moments {
			t.Logf("%d %s: %s, %d beats", moment.Number, moment.Title, moment.State, len(moment.Beats))
		}
	}
	require.NoError(t, err)
	return record
}

// TestTheDay holds the day to its golden record: what became of every
// proposal and why, what the broker confirmed and did, what each try
// said, the account at the end, and that the log verifies. It plays the
// day twice, on a tenant each: the record has no ids, times or sentences in
// it, so both must give the same one. The two orders of "the last slot"
// are sent at the same moment, and whichever reaches pgmandate first,
// exactly one goes through.
func TestTheDay(t *testing.T) {
	// A mandate's count starts anew with each month, in UTC: a day that
	// straddles midnight on a month's last day would count its trades in
	// two months.
	now := time.Now().UTC()
	if next := time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.UTC); next.Sub(now) < 5*time.Minute {
		t.Skip("within five minutes of a new month in UTC, when the mandates' counts start anew: run it again after midnight UTC")
	}
	s := startPgmandate(t)
	golden := filepath.Join("testdata", "day.golden.json")
	for run := 1; run <= 2; run++ {
		t.Run(fmt.Sprintf("run=%d", run), func(t *testing.T) {
			record := runDay(t, s)
			require.True(t, record.Verified, "the log verifies")
			got, err := record.MarshalIndent()
			require.NoError(t, err)
			if *update && run == 1 {
				require.NoError(t, os.WriteFile(golden, got, 0o644))
			}
			want, err := os.ReadFile(golden)
			require.NoError(t, err, "run with -update to write the golden file")
			require.JSONEq(t, string(want), string(got), "the day went another way than its golden record: if that is meant, run with -update and read the difference")
		})
	}
}
