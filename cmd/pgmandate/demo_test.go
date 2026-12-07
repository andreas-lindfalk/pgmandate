package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate"
	"github.com/andreas-lindfalk/pgmandate/examples/webhook"
	"github.com/andreas-lindfalk/pgmandate/internal/testfix"
	"github.com/andreas-lindfalk/pgmandate/modules/auth"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/pkg/testkit"
	"github.com/andreas-lindfalk/pgmandate/pkg/version"
	"github.com/andreas-lindfalk/pgmandate/schema"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// demoTenant finds the tenant id the demo printed.
func demoTenant(t *testing.T, text string) string {
	t.Helper()
	m := regexp.MustCompile(`tenant   ([0-9a-f-]{36})`).FindStringSubmatch(text)
	require.NotNil(t, m)
	return m[1]
}

func TestTheServerAnswersOnlyToThisMachineWhenDevLoginIsOn(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	get := func(cfg config, host string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/mandate.v1.AuthService/DevLogin", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		harden(next, cfg).ServeHTTP(rec, req)
		return rec
	}
	dev := config{devLogin: true, publicUrl: "http://127.0.0.1:8585"}
	require.Equal(t, http.StatusNoContent, get(dev, "127.0.0.1:8585").Code)
	require.Equal(t, http.StatusNoContent, get(dev, "localhost:8585").Code)
	require.Equal(t, http.StatusNoContent, get(dev, "[::1]:8585").Code)
	require.Equal(t, http.StatusForbidden, get(dev, "evil.example:8585").Code, "a rebound name does not reach the dev login")
	require.Equal(t, http.StatusForbidden, get(dev, "mandate.example").Code, "nor does a reverse proxy in front of it")

	hosted := config{publicUrl: "https://mandate.example"}
	rec := get(hosted, "mandate.example")
	require.Equal(t, http.StatusNoContent, rec.Code)
	require.Contains(t, rec.Header().Get("Content-Security-Policy"), "default-src 'self'")
	require.NotEmpty(t, rec.Header().Get("Strict-Transport-Security"))
	require.Equal(t, "DENY", rec.Header().Get("X-Frame-Options"))
	require.Empty(t, get(dev, "localhost").Header().Get("Strict-Transport-Security"))

	require.True(t, loopback("127.0.0.1:8585"))
	require.True(t, loopback("localhost:8585"))
	require.False(t, loopback("0.0.0.0:8585"))
	require.False(t, loopback(":8585"))
	require.True(t, loopback("[::1]:8585"))
	require.False(t, loopback("localhost"), "an address without a port is not one to listen on")
	require.False(t, loopback("[::1]"))
	// The listen address and the Host header are judged by the same check.
	for _, addr := range []string{"127.0.0.1:8585", "127.1.2.3:8585", "localhost:8585", "[::1]:8585", "0.0.0.0:8585", "[::]:8585", "evil.example:8585", ":8585"} {
		host, _, err := net.SplitHostPort(addr)
		require.NoError(t, err)
		require.Equal(t, loopbackHost(host), loopback(addr), addr)
		require.Equal(t, loopbackHost(addr), loopback(addr), addr)
	}
}

// A database whose clock is behind this machine's has not passed the
// deadline when the demo's own wait ends. The demo waits for it, and stops
// rather than decide the proposal while it can still be approved.
func TestTheDemoWaitsForTheDatabasesDeadline(t *testing.T) {
	ctx := context.Background()
	pg, err := testkit.StartPostgres(ctx)
	require.NoError(t, err)
	defer pg.Close()

	var out bytes.Buffer
	behind := func(context.Context, uuid.UUID, time.Time) error { return nil }
	err = runDemo(ctx, pg.AppUrl, "127.0.0.1:0", testfix.Signer, &out, demoOptions{waitUntil: behind, clockSlack: time.Second})
	require.ErrorContains(t, err, "is the database's clock behind?")
	require.Contains(t, out.String(), "11. Nobody decided the call-back")
	require.NotContains(t, out.String(), "HOLE")
	require.NotContains(t, out.String(), "Alice approves it", "nothing is decided before the database says the deadline has passed")
}

func TestTheDemoWaitsForTheDeadline(t *testing.T) {
	start := time.Now()
	require.NoError(t, sleepUntil(context.Background(), uuid.New(), start.Add(-time.Second)), "a deadline that has passed is not waited for")
	require.NoError(t, sleepUntil(context.Background(), uuid.New(), start.Add(200*time.Millisecond)))
	require.GreaterOrEqual(t, time.Since(start), 200*time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.ErrorIs(t, sleepUntil(ctx, uuid.New(), time.Now().Add(time.Hour)), context.Canceled, "an interrupted demo stops waiting")
}

func TestWaitsReadAsAPersonSaysThem(t *testing.T) {
	require.Equal(t, "7 days", waitText(7*24*time.Hour))
	require.Equal(t, "1 day", waitText(24*time.Hour))
	require.Equal(t, "1 minute", waitText(time.Minute))
	require.Equal(t, "90 minutes", waitText(90*time.Minute))
	require.Equal(t, "1m30s", waitText(90*time.Second))
}

func TestTheDemoLogsOnlyWarnings(t *testing.T) {
	before := slog.Default()
	defer slog.SetDefault(before)
	quietLogs(false)
	require.False(t, slog.Default().Enabled(context.Background(), slog.LevelInfo), "the server's info lines stay out of the demo's story")
	require.True(t, slog.Default().Enabled(context.Background(), slog.LevelWarn))
}

func bytesOf(path string, t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	return raw
}

// The demo is the product's front door: it must run end to end, show every
// refusal, and never find a hole.
func TestDemoAndCommandLine(t *testing.T) {
	ctx := context.Background()
	pg, err := testkit.StartPostgres(ctx)
	require.NoError(t, err)
	defer pg.Close()

	// The call-back's minute is not waited for: its deadline is moved, as
	// the owner, past the rules.
	moved := 0
	moveDeadline := func(ctx context.Context, id uuid.UUID, deadline time.Time) error {
		moved++
		conn, err := pgx.Connect(ctx, pg.OwnerUrl)
		if err != nil {
			return err
		}
		defer conn.Close(ctx) //nolint:errcheck
		// Both times by the database's clock: the call-back may wait one
		// minute, and the demo waits for the deadline it was told.
		var waits float64
		var expiresAt time.Time
		if err := conn.QueryRow(ctx, `SELECT extract(epoch FROM expires_at - created_at)::float8, expires_at FROM mandate.proposals WHERE id = $1`, id).Scan(&waits, &expiresAt); err != nil {
			return err
		}
		require.InDelta(t, 60, waits, 1, "the call-back waits one minute")
		require.True(t, expiresAt.Equal(deadline), "the demo waits for the proposal's own deadline")
		return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SET LOCAL session_replication_role = replica`); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `UPDATE mandate.proposals SET expires_at = now() - interval '1 second' WHERE id = $1`, id)
			return err
		})
	}
	var out bytes.Buffer
	require.NoError(t, runDemo(ctx, pg.AppUrl, "127.0.0.1:0", testfix.Signer, &out, demoOptions{waitUntil: moveDeadline, clockSlack: time.Minute}))
	require.Equal(t, 1, moved, "one proposal is left to expire")
	text := out.String()
	t.Log(text)
	require.NotContains(t, text, "HOLE")
	require.Equal(t, 3, strings.Count(text, "allowed under a mandate, without a person"), "the printer, the keyboard and the monitor")
	require.Contains(t, text, "result: ", "the agent is shown what the helpdesk answered")
	require.Contains(t, text, "a repeat, nothing new was done", "the same request twice is done once")
	require.Contains(t, text, "go run ./cmd/pgmandate receiver -addr 127.0.0.1:")
	require.Regexp(t, `receiver -addr \S+ -tenant [0-9a-f-]{36} -audience pgm:[0-9a-f-]{36}:[a-z.]+:[0-9a-f]{16}`, text, "the receiver is told its tenant and audiences")
	require.Contains(t, text, "above what your mandate allows")
	require.Contains(t, text, "flags steering_text")
	require.Contains(t, text, "budget for this month is spent")
	require.Contains(t, text, "tickets.close → approved")
	require.Contains(t, text, "flagged ticket → rejected")
	require.Equal(t, 3, strings.Count(text, "signature, audience and tenant checked; decision executed"), "three executions and")
	require.Equal(t, 1, strings.Count(text, "signature, audience and tenant checked; decision approved"), "one approval are delivered")
	require.Contains(t, text, "after 2 attempt(s)", "the failed delivery was retried")
	require.Equal(t, 6, strings.Count(text, "refused: "), "five statements the database refuses, and an approval after the deadline")
	require.Contains(t, text, "customers.call_back medium  waits 1 minute")
	require.Contains(t, text, "the agent reads it (get_proposal): expired")
	require.Contains(t, text, "→ expired: nobody decided it before ")
	require.Regexp(t, `Alice approves it after its deadline → refused: \S`, text)
	require.Contains(t, text, "customers.call_back → expired, delivered: false", "the sweep records it, and nothing is delivered")
	require.Contains(t, text, "trial-bot, dry_run")
	require.Contains(t, text, "dryRun true, would_allow", "a mandate would allow the dry run")
	require.Contains(t, text, "dryRun true, pending")
	require.Contains(t, text, "the helpdesk got 0 new deliveries, and the trial mandate has 0 of 3 executions used", "nothing of a dry run is delivered or spent")
	require.Contains(t, text, "tickets.close → dismissed")
	require.Regexp(t, `it waits for a person until \d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ, by the database's clock`, text)
	require.Contains(t, text, "created live (a new agent starts in dry run")
	require.Contains(t, text, "verified: ")
	require.Contains(t, text, `"outcome":"executed"`)

	// The command line works against the same database.
	t.Setenv("MANDATE_DATABASE_URL", pg.OwnerUrl)
	t.Setenv("MANDATE_APP_PASSWORD", "app")
	// Listed, a dry run a mandate would allow says what that rests on
	// (docs/design-try-second-round.md, 5); nothing else does.
	var wouldAllowTenant string
	require.NoError(t, pg.Owner.QueryRow(ctx, `SELECT tenant_id::text FROM mandate.proposals WHERE status = 'would_allow' LIMIT 1`).Scan(&wouldAllowTenant))
	out.Reset()
	require.NoError(t, run(ctx, "proposals", []string{"-tenant", wouldAllowTenant, "-status", "would_allow"}, &out))
	require.Contains(t, out.String(), "would_allow")
	require.True(t, strings.HasSuffix(out.String(), wouldAllowNote+"\n"), out.String())
	out.Reset()
	require.NoError(t, run(ctx, "proposals", []string{"-tenant", wouldAllowTenant, "-status", "executed"}, &out))
	require.NotContains(t, out.String(), "a dry run spends nothing")
	out.Reset()
	require.NoError(t, run(ctx, "tenant", []string{"create", "-name", "Cli Co", "-owner", "cli@test.example", "-owner-name", "Cli"}, &out))
	tenantId := submatch(t, `tenant ([0-9a-f-]{36})`, out.String())

	// A token's lifetime is checked before the agent is made: a refused
	// -days leaves no tokenless agent behind.
	for _, days := range []string{"0", "366"} {
		require.ErrorContains(t, run(ctx, "agent", []string{"create", "-tenant", tenantId, "-as", "cli@test.example", "-name", "cli-bot", "-days", days}, &out), "-days is 1 to 365")
	}
	out.Reset()
	require.NoError(t, run(ctx, "events", []string{"-tenant", tenantId}, &out))
	require.NotContains(t, out.String(), "agent.created", "a refused -days creates no agent")

	out.Reset()
	require.NoError(t, run(ctx, "agent", []string{"create", "-tenant", tenantId, "-as", "cli@test.example", "-name", "cli-bot"}, &out))
	require.Contains(t, out.String(), "token mnd_")
	require.Contains(t, out.String(), "in dry run: what it proposes is recorded and never carried out", "a new agent starts in dry run")
	agentId := submatch(t, `agent ([0-9a-f-]{36})`, out.String())
	agentToken := submatch(t, `token (mnd_\S+)`, out.String())

	// No tickets action exists yet: the grant is refused as one that would
	// allow nothing, unless the owner grants it anyway.
	grant := []string{"-tenant", tenantId, "-as", "cli@test.example", "-agent", agentId, "-actions", "tickets.*", "-max-risk", "low", "-budget", "5", "-policy", "CLI-POLICY",
		"-condition", `action == "tickets.create"`}
	require.ErrorContains(t, run(ctx, "grant", grant, &out), "this mandate would not do what it seems to: tickets.* names no action of this tenant")
	out.Reset()
	require.NoError(t, run(ctx, "grant", append(grant, "-anyway"), &out))
	require.Contains(t, out.String(), "0 of 5 executions")
	require.Contains(t, out.String(), "note: the agent is in dry run: nothing it proposes is carried out until it is live")
	require.Contains(t, out.String(), `when action == "tickets.create"`)
	require.Error(t, run(ctx, "grant", []string{"-tenant", tenantId, "-as", "cli@test.example", "-actions", "*", "-max-risk", "high", "-budget", "5", "-policy", "P"}, &out))

	out.Reset()
	require.NoError(t, run(ctx, "mandates", []string{"-tenant", tenantId}, &out))
	require.Contains(t, out.String(), "CLI-POLICY")
	require.Contains(t, out.String(), `when action == "tickets.create"`)
	out.Reset()
	require.NoError(t, run(ctx, "verify", []string{"-tenant", tenantId}, &out))
	require.Contains(t, out.String(), "chain intact: 5 events, head 5:")
	// The head printed is the one to keep. The chain holds it; a head it does
	// not hold, as after a rebuild, or one past its end, fails the check.
	kept := regexp.MustCompile(`head (5:[0-9a-f]{64})`).FindStringSubmatch(out.String())
	require.Len(t, kept, 2, out.String())
	out.Reset()
	require.NoError(t, run(ctx, "verify", []string{"-tenant", tenantId, "-head", kept[1]}, &out))
	require.Contains(t, out.String(), "holds the kept head "+kept[1])
	last := "0"
	if strings.HasSuffix(kept[1], "0") {
		last = "1"
	}
	other := kept[1][:len(kept[1])-1] + last
	err = run(ctx, "verify", []string{"-tenant", tenantId, "-head", other}, &out)
	require.ErrorIs(t, err, events.ErrHeadNotHeld)
	require.ErrorContains(t, err, "at seq 5 the chain has")
	require.ErrorIs(t, run(ctx, "verify", []string{"-tenant", tenantId, "-head", "9" + kept[1][1:]}, &out), events.ErrHeadNotHeld)
	require.ErrorContains(t, run(ctx, "verify", []string{"-tenant", tenantId, "-head", "5:abc"}, &out), "hex digits")
	out.Reset()
	require.NoError(t, run(ctx, "events", []string{"-tenant", tenantId}, &out))
	require.Contains(t, out.String(), "mandate.granted")

	out.Reset()
	require.NoError(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "tickets.create", "-risk", "low", "-may-execute", "-url", "https://helpdesk.example/hooks", "-schema", `{"type":"object"}`}, &out))
	require.Regexp(t, `audience pgm:`+tenantId+`:tickets\.create:[0-9a-f]{16}`, out.String(), "the webhook's audience is printed for its receiver")
	require.NotContains(t, out.String(), "mws_", "there is no secret any more")
	if os.Getenv("MANDATE_PUBLIC_URL") == "" {
		require.Contains(t, out.String(), "If it is not, set MANDATE_PUBLIC_URL to its address in this shell.", "the keys address is said to be assumed")
	}
	out.Reset()
	require.NoError(t, run(ctx, "actions", []string{"-tenant", tenantId}, &out))
	require.Contains(t, out.String(), "action tickets.create")
	require.Contains(t, out.String(), "may execute under a mandate")
	require.Regexp(t, `receiver audience pgm:`+tenantId+`:tickets\.create:[0-9a-f]{16}`, out.String(), "the audience is shown again, not only when defined")
	out.Reset()
	require.NoError(t, run(ctx, "actions", []string{"-tenant", tenantId, "-json"}, &out))
	var whole map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var a map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &a), line)
		if a["key"] == "tickets.create" {
			whole = a
		}
	}
	require.NotNil(t, whole, out.String())
	require.Equal(t, "low", whole["risk"])
	require.Equal(t, true, whole["mayExecute"])
	require.Equal(t, map[string]any{"type": "object"}, whole["schema"], "the schema whole")
	require.Regexp(t, `^pgm:`, whole["audience"])
	require.Contains(t, whole, "deliverWithinSeconds")
	require.Contains(t, whole, "department")
	require.ErrorContains(t, run(ctx, "mandates", []string{"-tenant", tenantId, "-json"}, &out), "-json is for actions, explain, tenant create, agent create, agent token, sign-in-link and try")

	// Defining it again changes only what is named: a new description keeps
	// its risk, delegation, address and schema.
	out.Reset()
	require.NoError(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "tickets.create", "-description", "Open a ticket"}, &out))
	require.Contains(t, out.String(), "action tickets.create           low     waits 168h0m0s  may execute under a mandate  webhook https://helpdesk.example/hooks")
	require.Contains(t, out.String(), "  Open a ticket\n")
	require.Contains(t, out.String(), "note: it still may run without a person under a mandate, kept from before; -may-execute=false turns that off")
	out.Reset()
	require.NoError(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "tickets.create", "-may-execute=false"}, &out))
	require.Contains(t, out.String(), "a person decides", "a setting named is changed")
	require.Contains(t, out.String(), "  Open a ticket\n", "and the rest kept")
	require.NoError(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "tickets.create", "-may-execute"}, &out))

	// What runs without a person: the agent is in dry run, so nothing does,
	// and it says what would once it is live.
	out.Reset()
	require.NoError(t, run(ctx, "explain", []string{"-tenant", tenantId, "-agent", agentId}, &out))
	require.Contains(t, out.String(), "agent cli-bot ("+agentId+") in dry run: nothing it proposes is carried out")
	require.Regexp(t, `runs   tickets\.create +Runs without a person, up to low risk, within the mandate's budget\. Only when the payload meets a mandate's condition`, out.String())
	require.Contains(t, out.String(), "(CLI-POLICY): up to low risk, 0 of 5 used this month, when action == \"tickets.create\"")
	out.Reset()
	require.NoError(t, run(ctx, "explain", []string{"-tenant", tenantId, "-agent", agentId, "-json"}, &out))
	var explained map[string]any
	require.NoError(t, json.Unmarshal(out.Bytes(), &explained))
	require.Equal(t, true, explained["dryRun"])
	require.ErrorContains(t, run(ctx, "explain", []string{"-tenant", tenantId, "-agent", "nope"}, &out), "-agent must be an agent id")
	out.Reset()
	require.Error(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "Bad.Key", "-url", "https://x"}, &out))

	out.Reset()
	require.NoError(t, run(ctx, "export-chain", []string{"-tenant", tenantId}, &out))
	chainFile := filepath.Join(t.TempDir(), "chain.jsonl")
	require.NoError(t, os.WriteFile(chainFile, out.Bytes(), 0o600))
	out.Reset()
	require.NoError(t, run(ctx, "verify-export", []string{"-tenant", tenantId, "-file", chainFile}, &out))
	require.Contains(t, out.String(), "chain intact: 9 events, head 9:")
	// The head kept at five events is held by the chain that grew since: the
	// action defined, and defined three times again.
	out.Reset()
	require.NoError(t, run(ctx, "verify-export", []string{"-tenant", tenantId, "-file", chainFile, "-head", kept[1]}, &out))
	require.Contains(t, out.String(), "holds the kept head "+kept[1])
	require.ErrorIs(t, run(ctx, "verify-export", []string{"-tenant", tenantId, "-file", chainFile, "-head", other}, &out), events.ErrHeadNotHeld)
	require.ErrorContains(t, run(ctx, "export-chain", []string{"-tenant", tenantId, "-head", kept[1]}, &out), "-head is for verify",
		"a command that does not check a head refuses one, rather than ignore it")
	require.ErrorContains(t, run(ctx, "events", []string{"-tenant", tenantId, "-head", "5:abc"}, &out), "-head is for verify",
		"a malformed head on a command that takes none is refused for being there, not for its spelling")
	emptyFile := filepath.Join(t.TempDir(), "empty.jsonl")
	require.NoError(t, os.WriteFile(emptyFile, nil, 0o600))
	out.Reset()
	require.NoError(t, run(ctx, "verify-export", []string{"-tenant", tenantId, "-file", emptyFile}, &out))
	require.Equal(t, "chain intact: 0 events\n", out.String(), "an empty chain has no head to keep")
	require.ErrorIs(t, run(ctx, "verify-export", []string{"-tenant", tenantId, "-file", emptyFile, "-head", kept[1]}, &out), events.ErrHeadNotHeld)
	tampered := strings.Replace(string(bytesOf(chainFile, t)), `"mandate.granted"`, `"mandate.revoked"`, 1)
	require.NoError(t, os.WriteFile(chainFile, []byte(tampered), 0o600))
	require.ErrorContains(t, run(ctx, "verify-export", []string{"-tenant", tenantId, "-file", chainFile}, &out), "broken at seq 5")
	require.Error(t, run(ctx, "verify-export", []string{"-tenant", agentId, "-file", chainFile}, &out), "another tenant's id does not verify it")

	// The fields a reviewer is shown, as JSON.
	out.Reset()
	require.NoError(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "tickets.assign", "-url", "https://helpdesk.example/hooks", "-schema", `{"type":"object"}`,
		"-fields", `[{"path":"ticket.id","label":"Ticket","link":"https://helpdesk.example/t/{value}"},{"path":"assignee","label":"Assignee"}]`}, &out))
	require.Contains(t, out.String(), `  shows ticket.id as "Ticket"  https://helpdesk.example/t/{value}`)
	require.Contains(t, out.String(), `  shows assignee as "Assignee"`)
	// Defined again without -fields, it keeps them; -fields '[]' clears them.
	out.Reset()
	require.NoError(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "tickets.assign", "-risk", "medium", "-url", "https://helpdesk.example/hooks", "-schema", `{"type":"object"}`}, &out))
	require.Contains(t, out.String(), `  shows ticket.id as "Ticket"`)
	out.Reset()
	require.NoError(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "tickets.assign", "-url", "https://helpdesk.example/hooks", "-schema", `{"type":"object"}`, "-fields", `[]`}, &out))
	require.NotContains(t, out.String(), "shows")
	require.ErrorContains(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "tickets.assign", "-url", "https://helpdesk.example/hooks", "-schema", `{"type":"object"}`,
		"-fields", `[{"path":"a","label":"A","href":"x"}]`}, &out), "-fields is a JSON list")
	require.ErrorContains(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "tickets.assign", "-url", "https://helpdesk.example/hooks", "-schema", `{"type":"object"}`,
		"-fields", `[{"path":"a","label":"A","link":"https://{value}/"}]`}, &out), "one {value}")

	// A checker for facts, its keys and its pairs; each left out, kept.
	key := "Pm8fzQ4TzE3X3a9xT1nV4Yd3JmY8l2Qp7Zr6Kc5Ws0E="
	out.Reset()
	require.NoError(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "orders.refund", "-url", "https://shop.example/hooks", "-schema", `{"type":"object"}`,
		"-facts-schema", `{"type":"object"}`, "-check-url", "https://shop.example/check", "-fact-keys", key, "-fact-pairs", "amount=amount_paid, order=order_id", "-facts-valid-for", "10m"}, &out))
	require.Contains(t, out.String(), "facts checked at https://shop.example/check, signed by ")
	require.Contains(t, out.String(), "they hold 10m0s, a check takes at most 5m0s")
	require.Contains(t, out.String(), "pairs the claim amount with the fact amount_paid")
	require.Contains(t, out.String(), "pairs the claim order with the fact order_id")
	require.Regexp(t, `check audience pgm:`+tenantId+`:orders\.refund:[0-9a-f]{16}`, out.String(), "the check audience is printed for the checker")
	require.Regexp(t, `pgmandate checker -tenant `+tenantId+` -audience pgm:`+tenantId+`:orders\.refund:[0-9a-f]{16} -facts facts\.json`, out.String(), "with the stand-in's line, filled in")
	require.Contains(t, out.String(), "which must be the key this action was given", "the stand-in's key is not claimed to be the action's")
	require.Regexp(t, `pgmandate receiver -tenant `+tenantId+` -audience pgm:`+tenantId+`:orders\.refund:[0-9a-f]{16}\n`, out.String(), "and the stand-in receiver's")
	out.Reset()
	require.NoError(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "orders.refund", "-risk", "medium", "-url", "https://shop.example/hooks", "-schema", `{"type":"object"}`,
		"-facts-valid-for", "2m"}, &out))
	require.Contains(t, out.String(), "facts checked at https://shop.example/check", "defined again without them, the checker and its key are kept")
	require.Contains(t, out.String(), "they hold 2m0s, a check takes at most 2m0s", "a check window kept that would outlast the facts takes the default that fits")
	require.Contains(t, out.String(), "pairs the claim amount with the fact amount_paid")
	out.Reset()
	require.NoError(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "orders.refund", "-url", "https://shop.example/hooks", "-schema", `{"type":"object"}`,
		"-check-url", "", "-fact-keys", "", "-fact-pairs", ""}, &out))
	require.Contains(t, out.String(), "facts no checker: every proposal waits for a person")
	require.NotContains(t, out.String(), "pairs the claim")
	require.NotContains(t, out.String(), "check audience")
	require.ErrorContains(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "orders.refund", "-url", "https://shop.example/hooks", "-schema", `{"type":"object"}`,
		"-fact-pairs", "amount"}, &out), "claim=fact")
	// Facts only, with the claim fields, and facts from the system of record; each left out, kept.
	out.Reset()
	require.NoError(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "orders.refund", "-url", "https://shop.example/hooks", "-schema", `{"type":"object"}`,
		"-facts-only", "-claim-fields", "category, order.id", "-facts-from-record"}, &out))
	require.Contains(t, out.String(), "facts only: conditions read facts, the action and the payload fields category, order.id")
	require.Contains(t, out.String(), "a live proposal is allowed only on facts from the system of record")
	out.Reset()
	require.NoError(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "orders.refund", "-url", "https://shop.example/hooks", "-schema", `{"type":"object"}`}, &out))
	require.Contains(t, out.String(), "facts only:", "kept")
	out.Reset()
	require.NoError(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "orders.refund", "-url", "https://shop.example/hooks", "-schema", `{"type":"object"}`,
		"-facts-only=false", "-facts-from-record=false"}, &out))
	require.NotContains(t, out.String(), "facts only:")
	require.NotContains(t, out.String(), "system of record")
	require.ErrorContains(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "orders.refund", "-url", "https://shop.example/hooks", "-schema", `{"type":"object"}`,
		"-claim-fields", "category"}, &out), "claim fields")
	// With a checker and pairs again, -facts-schema '' alone takes the facts away, the checker with them.
	require.NoError(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "orders.refund", "-url", "https://shop.example/hooks", "-schema", `{"type":"object"}`,
		"-check-url", "https://shop.example/check", "-fact-keys", key, "-fact-pairs", "amount=amount_paid"}, &out))
	out.Reset()
	require.NoError(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "orders.refund", "-url", "https://shop.example/hooks", "-schema", `{"type":"object"}`,
		"-facts-schema", ""}, &out))
	require.NotContains(t, out.String(), "facts")
	require.NotContains(t, out.String(), "check audience")
	require.ErrorContains(t, run(ctx, "export", []string{"-tenant", tenantId, "-check-url", "https://x"}, &out), "-check-url is for action define")

	// The agent proposes from the command line, over MCP, as any agent does.
	appPool, err := db.Open(ctx, pg.AppUrl)
	require.NoError(t, err)
	defer appPool.Close()
	mcpServer := httptest.NewServer(pgmandate.New(appPool, pgmandate.Options{}).Handler())
	defer mcpServer.Close()
	proposeArgs := []string{"-token", agentToken, "-url", mcpServer.URL + "/mcp", "-action", "tickets.create", "-title", "From the shell", "-rationale", "Tried from a shell.",
		"-payload", `{"subject":"Printer","account":9007199254740993}`, "-run", "shell-1"}
	// A dry run from the command line, dismissed; then the agent is made live.
	out.Reset()
	require.NoError(t, run(ctx, "propose", append(slices.Clone(proposeArgs[:len(proposeArgs)-2]), "-run", "dry-1"), &out))
	require.Contains(t, out.String(), `"dryRun": true`)
	dryId := submatch(t, `"proposalId": "([0-9a-f-]{36})"`, out.String())
	out.Reset()
	require.Error(t, run(ctx, "approve", []string{"-tenant", tenantId, "-as", "cli@test.example", "-proposal", dryId}, &out), "a dry run is never approved")
	require.NoError(t, run(ctx, "dismiss", []string{"-tenant", tenantId, "-as", "cli@test.example", "-proposal", dryId, "-note", "seen"}, &out))
	require.Contains(t, out.String(), "dismissed")
	require.Contains(t, out.String(), "(dry run: never carried out)")
	require.NotContains(t, out.String(), "verdict", "a dismissal without a verdict")
	// Another dry run, and what the person would have done with it.
	out.Reset()
	require.NoError(t, run(ctx, "propose", []string{"-token", agentToken, "-url", mcpServer.URL + "/mcp", "-action", "tickets.create", "-title", "Toner", "-rationale", "Tried.", "-payload", `{"subject":"Toner"}`, "-run", "dry-2"}, &out))
	judgedId := submatch(t, `"proposalId": "([0-9a-f-]{36})"`, out.String())
	require.ErrorContains(t, run(ctx, "verdict", []string{"-tenant", tenantId, "-as", "cli@test.example", "-proposal", judgedId, "-verdict", "reject"}, &out), "says why")
	out.Reset()
	require.NoError(t, run(ctx, "verdict", []string{"-tenant", tenantId, "-as", "cli@test.example", "-proposal", judgedId, "-verdict", "reject", "-reason", "wrong_facts", "-note", "no such printer"}, &out))
	require.Contains(t, out.String(), "dismissed")
	require.Contains(t, out.String(), `verdict reject (wrong_facts): "no such printer"`)
	// An edit's payload, held to the action's schema.
	out.Reset()
	require.NoError(t, run(ctx, "propose", []string{"-token", agentToken, "-url", mcpServer.URL + "/mcp", "-action", "tickets.create", "-title", "Paper", "-rationale", "Tried.", "-payload", `{"subject":"Paper"}`, "-run", "dry-3"}, &out))
	editedId := submatch(t, `"proposalId": "([0-9a-f-]{36})"`, out.String())
	require.ErrorContains(t, run(ctx, "verdict", []string{"-tenant", tenantId, "-as", "cli@test.example", "-proposal", editedId, "-verdict", "reject", "-reason", "other", "-payload", `{"subject":"x"}`}, &out), "a payload goes with an edit")
	out.Reset()
	require.NoError(t, run(ctx, "verdict", []string{"-tenant", tenantId, "-as", "cli@test.example", "-proposal", editedId, "-verdict", "edit", "-reason", "wrong_facts", "-payload", `{"subject":"Paper, A4"}`}, &out))
	require.Contains(t, out.String(), "verdict edit (wrong_facts)")
	require.ErrorContains(t, run(ctx, "dismiss", []string{"-tenant", tenantId, "-as", "cli@test.example", "-proposal", editedId, "-payload", `{}`}, &out), "-payload is for verdict")
	// A record that the agent proposed nothing, and a person's verdict on
	// it that names what it should have proposed.
	agentPath, agentHandler := pgmandate.New(appPool, pgmandate.Options{}).AgentHandler()
	agentMux := http.NewServeMux()
	agentMux.Handle(agentPath, agentHandler)
	agentServer := httptest.NewServer(agentMux)
	defer agentServer.Close()
	req, err := http.NewRequest(http.MethodPost, agentServer.URL+"/mandate.agent.v1.AgentService/RecordNoAction", strings.NewReader(
		`{"idempotencyKey":"dry-4:1","action":"tickets.create","reason":"already_done","title":"Asked before","rationale":"A ticket exists."}`))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+agentToken)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	var recorded struct {
		Recorded bool `json:"recorded"`
		Proposal struct {
			ProposalId string `json:"proposalId"`
		} `json:"proposal"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&recorded))
	require.NoError(t, resp.Body.Close())
	require.True(t, recorded.Recorded)
	noActionId := recorded.Proposal.ProposalId
	out.Reset()
	require.NoError(t, run(ctx, "proposals", []string{"-tenant", tenantId}, &out))
	require.NotContains(t, out.String(), noActionId, "listed only when asked for")
	out.Reset()
	require.NoError(t, run(ctx, "proposals", []string{"-tenant", tenantId, "-no-actions"}, &out))
	require.Regexp(t, `(?m)^`+noActionId+` pending   low     no action +"Asked before" \(considered tickets\.create, already_done\)$`, out.String())
	// One that names none has no action to assess, so no risk is printed.
	noneReq, err := http.NewRequest(http.MethodPost, agentServer.URL+"/mandate.agent.v1.AgentService/RecordNoAction", strings.NewReader(
		`{"idempotencyKey":"dry-4:2","action":"none","reason":"no_action_fits","title":"Nothing fits","rationale":"No action covers it."}`))
	require.NoError(t, err)
	noneReq.Header.Set("Content-Type", "application/json")
	noneReq.Header.Set("Authorization", "Bearer "+agentToken)
	noneResp, err := http.DefaultClient.Do(noneReq)
	require.NoError(t, err)
	require.NoError(t, noneResp.Body.Close())
	out.Reset()
	require.NoError(t, run(ctx, "proposals", []string{"-tenant", tenantId, "-no-actions"}, &out))
	require.Regexp(t, `(?m)^[0-9a-f-]{36} pending   -       no action +"Nothing fits" \(considered none, no_action_fits\)$`, out.String())
	require.ErrorContains(t, run(ctx, "verdict", []string{"-tenant", tenantId, "-as", "cli@test.example", "-proposal", noActionId, "-verdict", "edit", "-reason", "wrong_action"}, &out), "nothing to edit")
	require.ErrorContains(t, run(ctx, "dismiss", []string{"-tenant", tenantId, "-as", "cli@test.example", "-proposal", noActionId, "-expected-action", "tickets.create"}, &out), "-expected-action is for verdict")
	out.Reset()
	require.NoError(t, run(ctx, "verdict", []string{"-tenant", tenantId, "-as", "cli@test.example", "-proposal", noActionId, "-verdict", "reject", "-reason", "wrong_action", "-expected-action", "tickets.create"}, &out))
	require.Contains(t, out.String(), "verdict reject (wrong_action), expected tickets.create")
	// What a mandate would have done to these dry runs, before it is granted.
	tryArgs := []string{"-tenant", tenantId, "-as", "cli@test.example", "-agent", agentId, "-actions", "tickets.*", "-budget", "2", "-condition", `payload.subject != "Toner"`}
	out.Reset()
	require.NoError(t, run(ctx, "try", tryArgs, &out))
	tried := out.String()
	require.Contains(t, tried, "3 proposals judged: 2 allowed, 1 left to a person\n  left: 1 condition_not_met\n", tried)
	require.Regexp(t, `(?m)^  allowed +0 +1 +0 +1$`, tried, "the edit, and the one set aside without a verdict")
	require.Regexp(t, `(?m)^  left +0 +0 +1 +0$`, tried, "the rejection")
	require.Contains(t, tried, "allowed, and a person rejected or edited: 1\n")
	require.Regexp(t, `(?m)^  \d{4}-\d\d-\d\d `+editedId+` tickets\.create "Paper": edit \(wrong_facts\), the payload approved would be allowed too, dry run$`, tried)
	require.Contains(t, tried, "left to a person, and a person approved unedited: 0\n")
	require.Contains(t, tried, "proposals the agent should have made: 1 ")
	out.Reset()
	require.NoError(t, run(ctx, "try", append(slices.Clone(tryArgs), "-limit", "0"), &out))
	require.Contains(t, out.String(), "  and 1 more\n", "-limit caps each list")
	out.Reset()
	require.NoError(t, run(ctx, "try", append(slices.Clone(tryArgs), "-since", "2999-01-01"), &out))
	require.Contains(t, out.String(), "0 proposals judged: 0 allowed, 0 left to a person\n")
	require.ErrorContains(t, run(ctx, "try", append(slices.Clone(tryArgs), "-until", "yesterday"), &out), "-until must be a day")
	require.ErrorContains(t, run(ctx, "try", append(slices.Clone(tryArgs), "-policy", "P"), &out), "-policy is for grant")
	require.ErrorContains(t, run(ctx, "try", append(slices.Clone(tryArgs), "-limit", "-1"), &out), "0 or more")
	require.ErrorContains(t, run(ctx, "try", append(slices.Clone(tryArgs), "-days", "30"), &out), "no -days or -department")
	require.ErrorContains(t, run(ctx, "proposals", []string{"-tenant", tenantId, "-since", "2026-01-01"}, &out), "-since is for try")
	// A dry run that names its case, and the list of one case.
	out.Reset()
	require.NoError(t, run(ctx, "propose", []string{"-token", agentToken, "-url", mcpServer.URL + "/mcp", "-action", "tickets.create", "-title", "Stapler", "-rationale", "Tried.",
		"-payload", `{"subject":"Stapler"}`, "-run", "dry-5", "-case", "ticket:9"}, &out))
	require.Contains(t, out.String(), `"caseRef": "ticket:9"`)
	casedId := submatch(t, `"proposalId": "([0-9a-f-]{36})"`, out.String())
	out.Reset()
	require.NoError(t, run(ctx, "proposals", []string{"-tenant", tenantId, "-case", "ticket:9"}, &out))
	require.Regexp(t, `(?m)^`+casedId+` pending .*"Stapler" \(dry run: never carried out\) case ticket:9$`, out.String())
	require.Equal(t, 1, strings.Count(out.String(), "\n"), "only the case's")
	out.Reset()
	require.NoError(t, run(ctx, "proposals", []string{"-tenant", tenantId, "-case", "ticket:10"}, &out))
	require.Empty(t, out.String())
	require.ErrorContains(t, run(ctx, "proposals", []string{"-tenant", tenantId, "-case", "ticket 9"}, &out), "a case filter is")
	require.ErrorContains(t, run(ctx, "export", []string{"-tenant", tenantId, "-case", "ticket:9"}, &out), "-case is for proposals")
	require.ErrorContains(t, run(ctx, "propose", []string{"-token", agentToken, "-url", mcpServer.URL + "/mcp", "-action", "tickets.create", "-title", "Stapler", "-rationale", "Tried.",
		"-payload", `{"subject":"Stapler"}`, "-run", "dry-6", "-case", "ticket 9"}, &out), "refused")
	require.Contains(t, out.String(), "case_ref")
	// A second attempt at the case: a try judges the latest, and counts the
	// first apart, unless every attempt is asked for.
	out.Reset()
	require.NoError(t, run(ctx, "propose", []string{"-token", agentToken, "-url", mcpServer.URL + "/mcp", "-action", "tickets.create", "-title", "Stapler", "-rationale", "Tried again.",
		"-payload", `{"subject":"Stapler"}`, "-run", "dry-7", "-case", "ticket:9"}, &out))
	out.Reset()
	require.NoError(t, run(ctx, "try", tryArgs, &out))
	tried = out.String()
	require.Contains(t, tried, "4 proposals judged:", tried)
	require.Contains(t, tried, "earlier attempts set aside: 1, of which a person rejected or edited 0. ")
	require.Contains(t, tried, "in the way of the condition (1 left for condition_not_met): failed, alone enough to loosen, could not compare, a person approved\n"+
		"  payload.subject != \"Toner\": 1 failed, 1 alone, 0 unknown, 0 approved\n")
	require.Contains(t, tried, "records of no action: 2, of which 1 considered an action this covers: a person agreed with 0 and rejected 1. ")
	require.Regexp(t, `(?m)^  \d{4}-\d\d-\d\d `+editedId+` tickets\.create "Paper": edit \(wrong_facts\), the payload approved would be allowed too, dry run$`, tried)
	require.Contains(t, tried, "what these figures rest on: each proposal is judged as if this mandate had been granted when it was made")
	require.Contains(t, tried, "\n  Where the agent named the case it answered, only its latest attempt at each case in this time is judged.\n")
	out.Reset()
	require.NoError(t, run(ctx, "try", append(slices.Clone(tryArgs), "-every-attempt"), &out))
	require.Contains(t, out.String(), "5 proposals judged:")
	require.NotContains(t, out.String(), "earlier attempts set aside")
	require.Contains(t, out.String(), "\n  Every attempt at a case is judged.\n")
	require.NotContains(t, out.String(), "only its latest attempt")
	out.Reset()
	require.NoError(t, run(ctx, "try", append(slices.Clone(tryArgs), "-every-attempt", "-json"), &out))
	var triedOut struct {
		Judged          int64 `json:"judged"`
		EarlierAttempts int64 `json:"earlierAttempts"`
		Terms           []struct {
			Text   string `json:"text"`
			Failed int64  `json:"failed"`
		} `json:"terms"`
		NoActions struct {
			Records int64 `json:"records"`
		} `json:"noActions"`
	}
	require.NoError(t, json.Unmarshal(out.Bytes(), &triedOut))
	require.EqualValues(t, 5, triedOut.Judged)
	require.Zero(t, triedOut.EarlierAttempts)
	require.Equal(t, `payload.subject != "Toner"`, triedOut.Terms[0].Text)
	require.EqualValues(t, 2, triedOut.NoActions.Records)
	require.ErrorContains(t, run(ctx, "proposals", []string{"-tenant", tenantId, "-every-attempt"}, &out), "-every-attempt is for try")
	// An agent set to only propose, and an action not connected yet.
	out.Reset()
	require.NoError(t, run(ctx, "agent", []string{"create", "-tenant", tenantId, "-as", "cli@test.example", "-name", "evaluator", "-only-proposes"}, &out))
	require.Contains(t, out.String(), "in dry run, only proposing")
	evaluatorId := submatch(t, `agent ([0-9a-f-]{36}) \(evaluator\)`, out.String())
	out.Reset()
	require.NoError(t, run(ctx, "agent", []string{"mode", "-tenant", tenantId, "-as", "cli@test.example", "-agent", evaluatorId, "-mode", "dry_run", "-only-proposes=false"}, &out))
	require.Contains(t, out.String(), "while it acts with its own credential")
	out.Reset()
	require.NoError(t, run(ctx, "agent", []string{"mode", "-tenant", tenantId, "-as", "cli@test.example", "-agent", evaluatorId, "-mode", "live"}, &out))
	require.Contains(t, out.String(), "live:")
	require.ErrorContains(t, run(ctx, "agent", []string{"revoke", "-tenant", tenantId, "-as", "cli@test.example", "-agent", evaluatorId, "-only-proposes"}, &out), "-only-proposes is for agent create and agent mode")
	require.ErrorContains(t, run(ctx, "agent", []string{"create", "-tenant", tenantId, "-as", "cli@test.example", "-name", "live-evaluator", "-mode", "live", "-only-proposes"}, &out), "only proposing is for an agent in dry run",
		"a setting that would do nothing is refused, not taken")
	out.Reset()
	require.NoError(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "items.restore", "-connector", "none", "-may-execute", "-schema", `{"type":"object"}`}, &out))
	require.Contains(t, out.String(), "items.restore")
	require.NotContains(t, out.String(), "audience", "nothing is delivered, so there is no audience")
	require.ErrorContains(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "items.restore", "-connector", "none", "-url", "https://x.example/h"}, &out), "not connected has no URL")
	// A flag a command does not read is refused: a dismissal never loses a
	// verdict it was given.
	require.ErrorContains(t, run(ctx, "dismiss", []string{"-tenant", tenantId, "-as", "cli@test.example", "-proposal", judgedId, "-verdict", "reject", "-reason", "duplicate"}, &out), "-reason is for reject and verdict")
	require.ErrorContains(t, run(ctx, "approve", []string{"-tenant", tenantId, "-as", "cli@test.example", "-proposal", judgedId, "-verdict", "approve"}, &out), "-verdict is for verdict")
	require.ErrorContains(t, run(ctx, "proposals", []string{"-tenant", tenantId, "-dry-runs"}, &out), "-dry-runs is for export")
	out.Reset()
	require.Error(t, run(ctx, "agent", []string{"mode", "-tenant", tenantId, "-as", "cli@test.example", "-agent", agentId, "-mode", "sometimes"}, &out))
	require.NoError(t, run(ctx, "agent", []string{"mode", "-tenant", tenantId, "-as", "cli@test.example", "-agent", agentId, "-mode", "live"}, &out))
	require.Contains(t, out.String(), "live: what it proposes is carried out")

	out.Reset()
	require.NoError(t, run(ctx, "propose", proposeArgs, &out))
	require.Contains(t, out.String(), `"created": true`)
	require.Contains(t, out.String(), `"dryRun": false`)
	// The command line names itself and its release in the provenance the
	// log keeps.
	shellId := submatch(t, `"proposalId": "([0-9a-f-]{36})"`, out.String())
	var client, clientVersion string
	require.NoError(t, pg.Owner.QueryRow(ctx, `SELECT provenance->>'client', provenance->>'clientVersion' FROM mandate.proposals WHERE id = $1`, shellId).Scan(&client, &clientVersion))
	require.Equal(t, "pgmandate-cli", client)
	require.Equal(t, version.String(), clientVersion)
	require.Contains(t, out.String(), "9007199254740993", "the payload goes as written")
	require.Contains(t, out.String(), "run shell-1, key shell-1:1")
	out.Reset()
	require.NoError(t, run(ctx, "propose", proposeArgs, &out))
	require.Contains(t, out.String(), `"repeat": true`, "the same run and key again is a repeat")
	out.Reset()
	require.NoError(t, run(ctx, "propose", append(slices.Clone(proposeArgs), "-brief"), &out))
	require.Regexp(t, `^proposal `+shellId[:8]+`  tickets\.create, low risk: \w+ \(a repeat: the first proposal, as it stands now\)\n→ \S`, out.String(), "-brief tells what happened in a few lines")
	require.NotContains(t, out.String(), `"repeat"`, "and leaves out the answer")
	require.NotContains(t, out.String(), "send the same -run")
	out.Reset()
	require.Error(t, run(ctx, "propose", []string{"-brief", "-token", agentToken, "-url", mcpServer.URL + "/mcp", "-action", "nothing.defined", "-title", "x", "-rationale", "r", "-run", "brief-1"}, &out))
	require.Contains(t, out.String(), "run brief-1, key brief-1:1: send the same -run and -key to retry", "a refused call still says how to retry it")
	require.Error(t, run(ctx, "propose", []string{"-token", "mnd_nope", "-url", mcpServer.URL + "/mcp", "-action", "tickets.create", "-title", "x", "-rationale", "r"}, &out))
	require.Error(t, run(ctx, "propose", []string{"-action", "tickets.create"}, &out), "a token is needed")
	out.Reset()
	require.ErrorContains(t, run(ctx, "propose", []string{"-token", agentToken, "-url", mcpServer.URL + "/mcp", "-action", "tickets.create", "-title", "x", "-payload", "[1]", "-rationale", "r"}, &out), "-payload must be a JSON object")
	out.Reset()
	require.NoError(t, run(ctx, "propose", []string{"-token", agentToken, "-url", mcpServer.URL + "/mcp", "-action", "tickets.create", "-title", "a\x01b \"quoted\"", "-rationale", "Quotes \"and\" control\x01 characters.", "-payload", `{"subject":"x"}`}, &out), "a title with control characters and quotes is sent as JSON")
	require.Contains(t, out.String(), `"created": true`)
	// A proposal past its deadline that the sweep has not reached is listed
	// as expired, as the people API and the agent see it, so nobody picks
	// it from the list to approve.
	out.Reset()
	require.NoError(t, run(ctx, "action", []string{"define", "-tenant", tenantId, "-as", "cli@test.example", "-key", "tickets.escalate", "-risk", "low", "-url", "https://helpdesk.example/hooks", "-schema", `{"type":"object"}`}, &out))
	out.Reset()
	require.NoError(t, run(ctx, "propose", []string{"-token", agentToken, "-url", mcpServer.URL + "/mcp", "-action", "tickets.escalate", "-title", "Late", "-rationale", "Nobody decides it.", "-payload", `{"subject":"x"}`, "-run", "late-1"}, &out))
	lateId := submatch(t, `"proposalId": "([0-9a-f-]{36})"`, out.String())
	require.NoError(t, pgx.BeginFunc(ctx, pg.Owner, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL session_replication_role = replica`); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE mandate.proposals SET created_at = now() - interval '2 hours', expires_at = now() - interval '1 second' WHERE id = $1 AND status = 'pending'`, lateId)
		require.EqualValues(t, 1, tag.RowsAffected(), "the proposal waits for a person")
		return err
	}))
	out.Reset()
	require.NoError(t, run(ctx, "proposals", []string{"-tenant", tenantId}, &out))
	require.Regexp(t, `(?m)^`+lateId+` expired   low     tickets\.escalate +"Late"$`, out.String(), "the stored status is still pending")
	require.ErrorContains(t, run(ctx, "approve", []string{"-tenant", tenantId, "-as", "cli@test.example", "-proposal", lateId, "-confirm"}, &out), "the proposal has expired")
	// A rejection with a reason, and the export that carries it.
	out.Reset()
	require.NoError(t, run(ctx, "propose", []string{"-token", agentToken, "-url", mcpServer.URL + "/mcp", "-action", "tickets.escalate", "-title", "Twice", "-rationale", "Escalate.", "-payload", `{"subject":"y"}`}, &out))
	twiceId := submatch(t, `"proposalId": "([0-9a-f-]{36})"`, out.String())
	require.ErrorContains(t, run(ctx, "reject", []string{"-tenant", tenantId, "-as", "cli@test.example", "-proposal", twiceId, "-reason", "rude"}, &out), "the reason is one of")
	out.Reset()
	require.NoError(t, run(ctx, "reject", []string{"-tenant", tenantId, "-as", "cli@test.example", "-proposal", twiceId, "-note", "asked already", "-reason", "duplicate"}, &out))
	require.Contains(t, out.String(), "verdict reject (duplicate)")
	out.Reset()
	require.NoError(t, run(ctx, "export", []string{"-tenant", tenantId}, &out))
	require.Regexp(t, `"proposalId":"`+twiceId+`"[^\n]*"verdict":"reject","reason":"duplicate"`, out.String())
	require.NotContains(t, out.String(), judgedId, "dry runs only when asked for")
	out.Reset()
	require.NoError(t, run(ctx, "export", []string{"-tenant", tenantId, "-dry-runs"}, &out))
	require.Regexp(t, `"proposalId":"`+judgedId+`"[^\n]*"dryRun":true,"verdict":"reject","reason":"wrong_facts","verdictNote":"no such printer"`, out.String())
	out.Reset()
	require.NoError(t, run(ctx, "export", []string{"-tenant", tenantId, "-all-dry-runs", "-with-account"}, &out))
	require.Contains(t, out.String(), dryId, "a dry run set aside without a verdict is in it")
	require.Contains(t, out.String(), `"rationale":"Tried from a shell."`)
	require.ErrorContains(t, run(ctx, "proposals", []string{"-tenant", tenantId, "-with-account"}, &out), "-with-account is for export")
	require.ErrorContains(t, run(ctx, "export", []string{"-tenant", tenantId, "-dry-runs", "-all-dry-runs"}, &out), "not both")
	require.NotContains(t, out.String(), noActionId)
	out.Reset()
	require.NoError(t, run(ctx, "export", []string{"-tenant", tenantId, "-dry-runs", "-no-actions"}, &out))
	require.Regexp(t, `"proposalId":"`+noActionId+`","agentId":"[0-9a-f-]{36}","action":""[^\n]*"kind":"no_action","consideredAction":"tickets.create","noActionReason":"already_done","expectedAction":"tickets.create"`, out.String())
	out.Reset()
	require.ErrorContains(t, run(ctx, "export", []string{"-tenant", tenantId, "-no-actions"}, &out), "records of no action are dry runs: add -all-dry-runs")
	require.Empty(t, out.String(), "refused, never an export without them")
	// The mandates command counts what each mandate has spent, as the
	// database does: the demo's mandates have spent some and none.
	out.Reset()
	require.NoError(t, run(ctx, "mandates", []string{"-tenant", demoTenant(t, text)}, &out))
	listed := regexp.MustCompile(`(?m)^mandate ([0-9a-f-]{36}): .*, (\d+) of \d+ executions this month`).FindAllStringSubmatch(out.String(), -1)
	require.GreaterOrEqual(t, len(listed), 2, out.String())
	counts := map[string]bool{}
	for _, line := range listed {
		var spent string
		require.NoError(t, pg.Owner.QueryRow(ctx, `SELECT mandate.spent_count($1)::text`, line[1]).Scan(&spent))
		require.Equal(t, spent, line[2], "mandate %s", line[1])
		counts[spent] = true
	}
	require.True(t, counts["0"], out.String())
	require.Greater(t, len(counts), 1, "some mandate has spent executions: %s", out.String())

	// An approval from the command line queues its delivery for the server.
	out.Reset()
	require.NoError(t, run(ctx, "proposals", []string{"-tenant", demoTenant(t, text), "-status", "pending"}, &out))
	refund := regexp.MustCompile(`([0-9a-f-]{36}) pending   high    refunds.issue`).FindStringSubmatch(out.String())
	require.NotNil(t, refund, out.String())
	require.Contains(t, out.String(), "  waits: A person decides. A person always decides this action. (action_not_executable)\n",
		"each waiting proposal says why, in words and as the code")
	out.Reset()
	require.NoError(t, run(ctx, "approve", []string{"-tenant", demoTenant(t, text), "-as", "alice@acme.example", "-proposal", refund[1], "-confirm"}, &out))
	require.Contains(t, out.String(), "approved")
	require.Contains(t, out.String(), "delivery pending")
	var queued int
	require.NoError(t, pg.Owner.QueryRow(ctx, `SELECT count(*) FROM mandate_river.river_job WHERE kind = 'mandate.deliver' AND state = 'available'`).Scan(&queued))
	require.Equal(t, 1, queued, "the delivery job waits for a server")

	require.Error(t, run(ctx, "nonsense", nil, &out))
	for _, command := range []string{"version", "--version"} {
		out.Reset()
		require.NoError(t, run(ctx, command, nil, &out))
		require.Equal(t, "pgmandate "+version.String()+"\n", out.String())
	}
	require.Error(t, run(ctx, "-v", nil, &out), "-v stays free for verbosity")
	require.Error(t, run(ctx, "approve", []string{"-tenant", tenantId, "-as", "nobody@test.example", "-proposal", agentId}, &out))

	// Notifications are set and turned off from the command line too.
	out.Reset()
	require.NoError(t, run(ctx, "notify", []string{"set", "-tenant", tenantId, "-as", "cli@test.example", "-kind", "discord", "-url", "https://discord.com/api/webhooks/1/abc"}, &out))
	require.Contains(t, out.String(), "notifications go to a discord channel")
	// The address from standard input, kept out of the shell's history.
	stdin = strings.NewReader("https://hooks.slack.com/services/T0/B0/secret\n")
	defer func() { stdin = os.Stdin }()
	out.Reset()
	require.NoError(t, run(ctx, "notify", []string{"set", "-tenant", tenantId, "-as", "cli@test.example", "-kind", "slack"}, &out))
	require.Contains(t, out.String(), "notifications go to a slack channel")
	require.NotContains(t, out.String(), "secret")
	stdin = strings.NewReader("")
	require.ErrorContains(t, run(ctx, "notify", []string{"set", "-tenant", tenantId, "-as", "cli@test.example", "-kind", "slack"}, &out), "standard input")
	require.ErrorContains(t, run(ctx, "notify", []string{"set", "-tenant", tenantId, "-as", "cli@test.example", "-kind", "slack", "-url", "https://example.com/hook"}, &out), "incoming webhook")
	out.Reset()
	require.NoError(t, run(ctx, "notify", []string{"remove", "-tenant", tenantId, "-as", "cli@test.example"}, &out))
	require.Contains(t, out.String(), "notifications are off")
	require.Error(t, run(ctx, "notify", []string{"remove", "-tenant", tenantId, "-as", "cli@test.example"}, &out), "nothing left to remove")
}

func TestBriefOutputsSayWhatHappened(t *testing.T) {
	var payload webhook.Payload
	require.NoError(t, json.Unmarshal([]byte(`{"proposal":{"action":"tickets.create","title":"Printer jams"},"decision":{"status":"executed"}}`), &payload))
	line := summarizeDelivery(webhook.Received{Payload: payload, At: time.Date(2026, 11, 25, 9, 30, 0, 0, time.UTC)})
	require.Equal(t, "09:30:00  tickets.create \"Printer jams\", executed: signature checked, done\n", line)

	answer := `{"created":true,"proposal":{"proposalId":"3f2a91c0-0000-4000-8000-000000000000","action":"tickets.create","risk":"low","status":"executed",` +
		`"outcome":"allowed under a mandate, without a person","result":{"reference":"REF-3f2a91c0"}}}`
	require.Equal(t, "proposal 3f2a91c0  tickets.create, low risk: executed\n→ allowed under a mandate, without a person\n  the receiver answered: {\"reference\":\"REF-3f2a91c0\"}\n", summarizeAnswer([]byte(answer)))
	waiting := `{"proposal":{"proposalId":"9b1c0000-0000-4000-8000-000000000000","action":"refunds.issue","risk":"high","status":"pending","outcome":"waits for a person"}}`
	require.Equal(t, "proposal 9b1c0000  refunds.issue, high risk: pending\n→ waits for a person\n", summarizeAnswer([]byte(waiting)), "no result, no line for it")
	require.Equal(t, "not json\n", summarizeAnswer([]byte("not json")), "anything else is shown as it came")
	refused := `{"repeat":true,"proposal":{"proposalId":"5e5e0000-0000-4000-8000-000000000000","action":"refunds.issue","risk":"medium","status":"approved",` +
		`"outcome":"approved; not carried out","refusal":{"reason":"the order was delivered longer ago than claimed"}}}`
	require.Equal(t, "proposal 5e5e0000  refunds.issue, medium risk: approved (a repeat: the first proposal, as it stands now)\n→ approved; not carried out\n"+
		"  refused: {\"reason\":\"the order was delivered longer ago than claimed\"}\n", summarizeAnswer([]byte(refused)), "a refusal and a repeat are said")
}

func TestDescribeDeliveryShowsTheIdsAndTheBody(t *testing.T) {
	deliveryId := uuid.New()
	body := []byte(`{"version":1,"deliveryId":"` + deliveryId.String() + `","correlationId":"run-7","proposal":{"action":"tickets.create","title":"Printer"},"decision":{"status":"approved"}}`)
	var payload webhook.Payload
	require.NoError(t, json.Unmarshal(body, &payload))
	text := describeDelivery(webhook.Received{DeliveryId: deliveryId, Payload: payload, Body: body, At: time.Date(2026, 11, 25, 9, 30, 0, 0, time.UTC)})
	require.Contains(t, text, "09:30:00  approved  tickets.create")
	require.Contains(t, text, "delivery "+deliveryId.String())
	require.Contains(t, text, "correlation run-7")
	require.Contains(t, text, `"version": 1`, "the body is printed as it arrived")
	require.Contains(t, text, `"correlationId": "run-7"`)

	// A body that is not JSON is printed as it is.
	text = describeDelivery(webhook.Received{DeliveryId: deliveryId, Body: []byte("not json"), At: time.Now()})
	require.Contains(t, text, "not json")
}

// An agent's title reaches a person's terminal escaped: a carriage return
// and an escape sequence cannot rewrite the line a person reads to pick the
// proposal to approve, nor can a bidi override reorder it.
func TestAnAgentsTitleIsPrintedEscaped(t *testing.T) {
	title := "x\r\x1b[2Kforged pending   low     tickets.note     add a note\u202e"
	id := uuid.MustParse("3f2a91c0-0000-4000-8000-000000000000")
	var out bytes.Buffer
	printProposal(&out, proposals.Proposal{Id: id, Status: "pending", Risk: "high", Action: "refunds.issue", Title: title})
	require.Equal(t, id.String()+` pending   high    refunds.issue    "x\r\x1b[2Kforged pending   low     tickets.note     add a note\u202e"`+"\n", out.String())

	var payload webhook.Payload
	payload.Proposal.Action = "refunds.issue"
	payload.Proposal.Title = title
	payload.Decision.Status = "approved"
	text := describeDelivery(webhook.Received{Payload: payload, Body: []byte(`{}`), At: time.Date(2026, 11, 25, 9, 30, 0, 0, time.UTC)})
	first, _, _ := strings.Cut(text, "\n")
	require.Equal(t, `09:30:00  approved  refunds.issue      "x\r\x1b[2Kforged pending   low     tickets.note     add a note\u202e"`, first)
	for _, raw := range []string{"\r", "\x1b", "\u202e"} {
		require.NotContains(t, text, raw)
		require.NotContains(t, out.String(), raw)
	}
}

// The body a receiver prints carries the agent's title and payload, and a
// JSON encoder leaves bidi overrides, C1 controls and DEL raw: they are
// escaped there too, and what is printed is still the same JSON.
func TestADeliveryBodyIsPrintedEscaped(t *testing.T) {
	title := "refund \u202edlo\u2066 \u009b2K\x7f\u200b\U000e0001 done"
	var payload webhook.Payload
	payload.Proposal.Action = "refunds.issue"
	payload.Proposal.Title = title
	payload.Decision.Status = "approved"
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	require.Contains(t, string(body), "\u202e", "the encoder leaves a bidi override raw")
	require.Contains(t, string(body), "\u009b", "and a C1 control")

	text := describeDelivery(webhook.Received{Payload: payload, Body: append(body, '\n'), At: time.Date(2026, 11, 25, 9, 30, 0, 0, time.UTC)})
	for _, raw := range []string{"\u202e", "\u2066", "\u009b", "\x7f", "\u200b", "\U000e0001"} {
		require.NotContains(t, text, raw)
	}
	require.Contains(t, text, `refund \u202edlo\u2066 \u009b2K\u007f\u200b\udb40\udc01 done`)
	require.True(t, strings.HasSuffix(text, "}\n\n"), "trailing space after the body is not printed")

	_, printed, _ := strings.Cut(text, "correlation \n")
	var back webhook.Payload
	require.NoError(t, json.Unmarshal([]byte(printed), &back), "the escaped body is still JSON")
	require.Equal(t, title, back.Proposal.Title, "and means the same")

	// A byte that is not UTF-8 is shown as an encoder would make it.
	text = describeDelivery(webhook.Received{Body: []byte("{\"title\":\"a\x9bb\"}"), At: time.Now()})
	require.Contains(t, text, `"title": "a\ufffdb"`)
	require.NotContains(t, text, "\x9b")

	// A body that is not JSON is quoted.
	text = describeDelivery(webhook.Received{Body: []byte("not json \u202e\u009b"), At: time.Now()})
	require.Contains(t, text, `"not json \u202e\u009b"`)
	for _, raw := range []string{"\u202e", "\u009b"} {
		require.NotContains(t, text, raw)
	}
}

func TestTheDefaultAppPasswordStaysOnThisMachine(t *testing.T) {
	require.True(t, usesDefaultAppPassword(config{appPassword: "app"}))
	require.False(t, usesDefaultAppPassword(config{appPassword: "s3cret"}))
	require.True(t, usesDefaultAppPassword(config{appUrl: "postgres://mandate_app:app@db:5432/mandate"}))
	require.False(t, usesDefaultAppPassword(config{appUrl: "postgres://mandate_app:s3cret@db:5432/mandate", appPassword: "app"}))
	require.True(t, usesDefaultAppPassword(config{appUrl: "host=db user=mandate_app password=app dbname=mandate"}))
	require.True(t, usesDefaultAppPassword(config{appUrl: "postgres://mandate_app@db:5432/mandate?password=app"}))
	require.True(t, usesDefaultAppPassword(config{appUrl: "postgres://%zz"}), "a connection string that cannot be read is refused")

	err := serve(context.Background(), config{appUrl: "postgres://mandate_app:app@127.0.0.1:1/mandate", httpAddr: "0.0.0.0:8585"})
	require.ErrorContains(t, err, "default app password is refused")
}

// The receiver trusts the keys it is given, or the set the server
// publishes, and refuses to start trusting nothing.
func TestReceiverKeys(t *testing.T) {
	previous := newTestKey(t, 7)
	published := httptest.NewServer(keysHandler(testfix.Signer, []ed25519.PublicKey{previous}))
	defer published.Close()
	keys, err := receiverKeys(context.Background(), "", published.URL)
	require.NoError(t, err)
	require.Len(t, keys, 2, "the signing key and the previous one")
	require.Equal(t, testfix.Signer.PublicKey(), keys[testfix.Signer.KeyId()])

	given, err := receiverKeys(context.Background(), base64.StdEncoding.EncodeToString(previous), "http://unused.invalid")
	require.NoError(t, err)
	require.Len(t, given, 1)

	missing := httptest.NewServer(http.NotFoundHandler())
	defer missing.Close()
	_, err = receiverKeys(context.Background(), "", missing.URL)
	require.ErrorContains(t, err, "-keys", "a server without the set is not read as one with no keys")
	_, err = receiverKeys(context.Background(), "not base64", "")
	require.Error(t, err)
}

func newTestKey(t *testing.T, fill byte) ed25519.PublicKey {
	t.Helper()
	seed := make([]byte, ed25519.SeedSize)
	for i := range seed {
		seed[i] = fill + byte(i)
	}
	return ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
}

// submatch is the first group of pattern in text, or a test failure that
// shows the text.
func submatch(t *testing.T, pattern, text string) string {
	t.Helper()
	m := regexp.MustCompile(pattern).FindStringSubmatch(text)
	require.Len(t, m, 2, "no %s in:\n%s", pattern, text)
	return m[1]
}

// The version and the help answer even when the environment is wrong,
// which is when an operator asks.
func TestVersionNeedsNoConfiguration(t *testing.T) {
	t.Setenv("MANDATE_SESSION_TTL", "not a duration")
	var out bytes.Buffer
	require.Error(t, run(context.Background(), "migrate", nil, &out), "the configuration is wrong")
	require.NoError(t, run(context.Background(), "version", nil, &out))
	require.Equal(t, "pgmandate "+version.String()+"\n", out.String())
	out.Reset()
	require.NoError(t, run(context.Background(), "help", nil, &out))
	require.Contains(t, out.String(), "pgmandate version")
}

// A release build reports the version it was linked with: the path the
// Dockerfile and a release use is the one the binary reads.
func TestALinkedVersionIsReported(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	binary := filepath.Join(t.TempDir(), "pgmandate")
	build := exec.Command("go", "build", "-ldflags", "-X 'github.com/andreas-lindfalk/pgmandate/pkg/version.Version=v9.8.7-test'", "-o", binary, ".")
	output, err := build.CombinedOutput()
	require.NoError(t, err, string(output))
	printed, err := exec.Command(binary, "version").Output()
	require.NoError(t, err)
	require.Equal(t, "pgmandate v9.8.7-test\n", string(printed))
}

// The command line sets pgmandate up as a managed Postgres's admin, who is
// no superuser, and refuses to set up or serve over an app role that could
// get past the rules.
func TestSetupAsAManagedAdmin(t *testing.T) {
	ctx := context.Background()
	pg, superuser, err := testkit.StartBarePostgres(ctx)
	require.NoError(t, err)
	defer pg.Close()
	conn, err := pgx.Connect(ctx, superuser)
	require.NoError(t, err)
	defer conn.Close(ctx) //nolint:errcheck
	for _, statement := range []string{
		`CREATE ROLE cloud_admin LOGIN CREATEROLE CREATEDB NOSUPERUSER PASSWORD 'admin'`,
		`CREATE DATABASE managed OWNER cloud_admin`,
	} {
		_, err := conn.Exec(ctx, statement)
		require.NoError(t, err)
	}
	parsed, err := url.Parse(superuser)
	require.NoError(t, err)
	parsed.User, parsed.Path = url.UserPassword("cloud_admin", "admin"), "/managed"
	t.Setenv("MANDATE_DATABASE_URL", parsed.String())
	t.Setenv("MANDATE_APP_PASSWORD", "app-secret")

	var out bytes.Buffer
	t.Setenv("MANDATE_CREATE_APP_ROLE", "no")
	require.ErrorContains(t, run(ctx, "migrate", nil, &out), "MANDATE_CREATE_APP_ROLE is true or false", "a word that is not a boolean is refused, not read as yes")
	t.Setenv("MANDATE_CREATE_APP_ROLE", "true")
	out.Reset()
	require.NoError(t, run(ctx, "migrate", nil, &out))
	require.Equal(t, fmt.Sprintf("schema created at level %d\n", schema.Level()), out.String(), "migrate says what it did")
	require.NoError(t, run(ctx, "tenant", []string{"create", "-name", "Managed Co", "-owner", "a@managed.example", "-owner-name", "A"}, &out))
	require.Contains(t, out.String(), "tenant ")
	cfg, err := loadConfig()
	require.NoError(t, err)
	pool, err := openServingApp(ctx, cfg)
	require.NoError(t, err, "the server's own check passes")
	pool.Close()

	// A DBA later lets the app role bypass row level security: setup and
	// the server both refuse.
	_, err = conn.Exec(ctx, `ALTER ROLE mandate_app BYPASSRLS`)
	require.NoError(t, err)
	require.ErrorIs(t, run(ctx, "migrate", nil, &out), db.ErrAppRole)
	_, err = openServingApp(ctx, cfg)
	require.ErrorIs(t, err, db.ErrAppRole)
	require.ErrorContains(t, err, "bypasses row level security")

	// Put right, and with a role the DBA keeps: setup leaves it alone.
	_, err = conn.Exec(ctx, `ALTER ROLE mandate_app NOBYPASSRLS`)
	require.NoError(t, err)
	t.Setenv("MANDATE_CREATE_APP_ROLE", "false")
	t.Setenv("MANDATE_APP_PASSWORD", "")
	out.Reset()
	require.NoError(t, run(ctx, "migrate", nil, &out))
	require.Equal(t, fmt.Sprintf("schema already at level %d\n", schema.Level()), out.String())
	app, err := db.Open(ctx, func() string { u := *parsed; u.User = url.UserPassword("mandate_app", "app-secret"); return u.String() }())
	require.NoError(t, err, "the password stays what it was")
	app.Close()
}

// The server's front door limits failed token checks per client address.
func TestTheFrontDoorLimitsFailures(t *testing.T) {
	cfg, err := loadConfig()
	require.NoError(t, err)
	mux := http.NewServeMux()
	mux.HandleFunc("/mandate.v1.AuthService/Me", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good" {
			http.Error(w, "unauthenticated", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte("{}"))
	})
	door := frontDoor(mux, cfg)
	ask := func(token string) int {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8585/mandate.v1.AuthService/Me", nil)
		req.RemoteAddr = "192.0.2.10:4000"
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		door.ServeHTTP(w, req)
		return w.Code
	}
	for range 20 {
		require.Equal(t, http.StatusUnauthorized, ask("bad"))
	}
	require.Equal(t, http.StatusTooManyRequests, ask("good"))
}

// A signing key file is made once only when asked, and reused after.
func TestTheSigningKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys", "signing-key")
	_, err := keyFile(path, false)
	require.Error(t, err, "a missing file is an error unless making one was asked for")
	made, err := keyFile(path, true)
	require.NoError(t, err)
	_, err = sign.ParseSeed(made)
	require.NoError(t, err)
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	again, err := keyFile(path, true)
	require.NoError(t, err)
	require.Equal(t, made, again, "kept, not made again")
	leftovers, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".signing-key-*"))
	require.NoError(t, err)
	require.Empty(t, leftovers, "no temporary file is left")
	empty := filepath.Join(t.TempDir(), "empty-key")
	require.NoError(t, os.WriteFile(empty, nil, 0o600))
	_, err = keyFile(empty, true)
	require.ErrorContains(t, err, "is empty", "an empty file is never read as no key")

	t.Setenv("MANDATE_SIGNING_KEY_FILE", filepath.Join(t.TempDir(), "absent"))
	t.Setenv("MANDATE_SIGNING_KEY_CREATE", "")
	cfg, err := loadConfig()
	require.NoError(t, err)
	cfg.httpAddr = "0.0.0.0:8585"
	_, _, err = signingKeys(cfg)
	require.Error(t, err, "a mistyped path never quietly makes a key")
	t.Setenv("MANDATE_SIGNING_KEY_CREATE", "yes please")
	_, _, err = signingKeys(cfg)
	require.ErrorContains(t, err, "true or false")
	t.Setenv("MANDATE_SIGNING_KEY_CREATE", "true")
	signer, _, err := signingKeys(cfg)
	require.NoError(t, err)
	require.NotNil(t, signer)
}

// The server writes the setup link while nobody has set pgmandate up, and
// then never again; an operator gets a person back in with sign-in-link.
func TestTheSetupLinkAndSignInLink(t *testing.T) {
	ctx := context.Background()
	pg, err := testkit.StartPostgres(ctx)
	require.NoError(t, err)
	defer pg.Close()
	authService := auth.NewService(pg.App, auth.Config{PublicUrl: "http://localhost:8585"})
	var out bytes.Buffer
	// With JSON logs, the link is one entry at WARNING, not a banner of
	// lines that reach cloud logging apart and without a severity.
	require.NoError(t, announceSetup(ctx, authService, "http://localhost:8585/", &out, true))
	var entry map[string]any
	require.NoError(t, json.Unmarshal(bytes.TrimSpace(out.Bytes()), &entry), "one JSON line: %s", out.String())
	require.Equal(t, "WARNING", entry["severity"])
	require.Regexp(t, `^http://localhost:8585/setup#[A-Za-z0-9_-]{43}$`, entry["link"])
	out.Reset()
	// Each link voids the one before; the text one below is the one used.
	require.NoError(t, announceSetup(ctx, authService, "http://localhost:8585/", &out, false))
	link := submatch(t, `(http://localhost:8585/setup#[A-Za-z0-9_-]{43})`, out.String())
	session, err := authService.SetUp(ctx, link[strings.Index(link, "#")+1:], "Acme", "Alice", "alice@acme.example")
	require.NoError(t, err)
	require.NotEmpty(t, session)
	out.Reset()
	require.NoError(t, announceSetup(ctx, authService, "http://localhost:8585", &out, false))
	require.Empty(t, out.String(), "set up: no link any more")

	t.Setenv("MANDATE_DATABASE_URL", pg.OwnerUrl)
	t.Setenv("MANDATE_APP_PASSWORD", "app")
	t.Setenv("MANDATE_PUBLIC_URL", "http://localhost:8585")
	var tenantId string
	require.NoError(t, pg.Owner.QueryRow(ctx, `SELECT id::text FROM mandate.tenants`).Scan(&tenantId))
	out.Reset()
	require.NoError(t, run(ctx, "sign-in-link", []string{"-tenant", tenantId, "-email", "alice@acme.example"}, &out))
	personLink := submatch(t, `(http://localhost:8585/sign-in#[A-Za-z0-9_-]{43})`, out.String())
	again, err := authService.RedeemLink(ctx, personLink[strings.Index(personLink, "#")+1:])
	require.NoError(t, err)
	me, err := authService.Authenticate(ctx, again)
	require.NoError(t, err)
	require.Equal(t, "alice@acme.example", me.Email)
	require.Error(t, run(ctx, "sign-in-link", []string{"-tenant", tenantId, "-email", "nobody@acme.example"}, &out), "only a person of the tenant")

	// With the app connection set, the administrative commands use it and
	// never the owner connection, as running.md says.
	t.Setenv("MANDATE_DATABASE_URL", "postgres://mandate_owner:owner@127.0.0.1:1/mandate?sslmode=disable&connect_timeout=1")
	t.Setenv("MANDATE_APP_DATABASE_URL", pg.AppUrl)
	out.Reset()
	require.NoError(t, run(ctx, "sign-in-link", []string{"-tenant", tenantId, "-email", "alice@acme.example"}, &out))
	submatch(t, `(http://localhost:8585/sign-in#[A-Za-z0-9_-]{43})`, out.String())
}

// An address in use is refused before the job queue starts, so no job is
// cut off by the pool closing under it.
func TestAnAddressInUseIsRefusedBeforeAnyJobRuns(t *testing.T) {
	ctx := context.Background()
	pg, err := testkit.StartPostgres(ctx)
	require.NoError(t, err)
	defer pg.Close()
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer taken.Close() //nolint:errcheck
	seed := make([]byte, ed25519.SeedSize)
	t.Setenv("MANDATE_SIGNING_KEY", base64.StdEncoding.EncodeToString(seed))
	addr := taken.Addr().String()

	err = serve(ctx, config{appUrl: pg.AppUrl, httpAddr: addr, publicUrl: "http://" + addr, sessionTtl: time.Hour})
	require.ErrorContains(t, err, "address already in use")
	var queues int
	require.NoError(t, pg.Owner.QueryRow(ctx, `SELECT count(*) FROM mandate_river.river_queue`).Scan(&queues))
	require.Zero(t, queues, "the job queue never started")
}

// The try's printout says what rests on facts, and only when there is
// something to say.
func TestTheTrySaysWhatRestsOnFacts(t *testing.T) {
	var out bytes.Buffer
	printTryFacts(&out, proposals.TryResult{})
	require.Empty(t, out.String())
	printTryFacts(&out, proposals.TryResult{WithoutFacts: 3, FactsKeyRemoved: 1, AsOfJudged: 4, AsOfAllowed: 2, ReplicaJudged: 5, ReplicaAllowed: 1})
	require.Equal(t, "without facts: 3, left as facts_missing and not measured: made before the action had a checker, or their check failed or was refused\n"+
		"judged on facts signed by a key removed since: 1\n"+
		"judged on facts as of a time the agent chose: 4, of which 2 allowed\n"+
		"dry runs judged on a replica's facts where the system of record is required: 5, of which 1 allowed; live, they would have waited\n", out.String())
}

// The try's printout counts the comparisons in the way, the records of no
// action and the earlier attempts, and only when there is something to say.
func TestTheTryCountsWhatItSetsAside(t *testing.T) {
	var out bytes.Buffer
	printTryTerms(&out, proposals.TryResult{})
	printTryNoActions(&out, proposals.TryResult{})
	printTryAttempts(&out, proposals.TryResult{})
	require.Empty(t, out.String())
	r := proposals.TryResult{
		LeftByReason: map[string]int64{mandates.SkipConditionUnmet: 5},
		Terms: []proposals.TryTerm{
			{Text: "payload.amount <= 200", Failed: 4, Alone: 3, Unknown: 1, Approved: 2},
			{Text: `payload.reason == "damaged"`, Failed: 1},
		},
		ConditionWhole:  1,
		NoActions:       proposals.TryNoActions{Records: 6, Considered: 4, Agreed: 2, Rejected: 1},
		EarlierAttempts: 3, EarlierObjected: 1, EarlierMissed: 2,
	}
	printTryTerms(&out, r)
	printTryNoActions(&out, r)
	printTryAttempts(&out, r)
	require.Equal(t, "in the way of the condition (5 left for condition_not_met): failed, alone enough to loosen, could not compare, a person approved\n"+
		"  payload.amount <= 200: 4 failed, 3 alone, 1 unknown, 2 approved\n"+
		"  payload.reason == \"damaged\": 1 failed, 0 alone, 0 unknown, 0 approved\n"+
		"  the condition as a whole: 1, where no single comparison could be named\n"+
		"records of no action: 6, of which 4 considered an action this covers: a person agreed with 2 and rejected 1. No mandate allows what was never proposed\n"+
		"earlier attempts set aside: 3, of which a person rejected or edited 1. The agent tried those cases again later in the window; -every-attempt judges them.\n"+
		"  What was carried out of them, by a person or a mandate, still counts under an action's cap per key, since it happened\n"+
		"records of no action set aside by a later attempt, which a person rejected naming an action this covers: 2. -every-attempt counts them as proposals the agent should have made\n", out.String())
}

// Every command answers -h with its part of the usage and its flags, not
// with an error.
func TestEveryCommandAnswersHelp(t *testing.T) {
	ctx := context.Background()
	for _, command := range [][]string{{"receiver"}, {"checker"}, {"checker", "key"}, {"plan"}, {"apply"}, {"setup"}, {"agent", "token"}, {"propose"}, {"grant"}, {"examples"}, {"action", "define"}, {"explain"}, {"verify-export"}} {
		var out bytes.Buffer
		require.NoError(t, run(ctx, command[0], append(command[1:], "-h"), &out), command)
		require.Contains(t, out.String(), "pgmandate "+strings.Join(command, " "), command)
		require.Contains(t, out.String(), "\nFlags:\n", command)
	}
}

// Defining an action again from the command line keeps what it is not
// given, except what a setting given rules out; a removed action defined
// again starts from the defaults.
func TestDefiningAnActionAgain(t *testing.T) {
	ctx := context.Background()
	pg, err := testkit.StartPostgres(ctx)
	require.NoError(t, err)
	defer pg.Close()
	t.Setenv("MANDATE_DATABASE_URL", pg.OwnerUrl)
	t.Setenv("MANDATE_APP_PASSWORD", "app")
	var out bytes.Buffer
	require.NoError(t, run(ctx, "tenant", []string{"create", "-name", "Co", "-owner", "o@test.example", "-owner-name", "O"}, &out))
	tenant := submatch(t, `tenant ([0-9a-f-]{36})`, out.String())
	define := func(args ...string) (string, error) {
		out.Reset()
		err := run(ctx, "action", append([]string{"define", "-tenant", tenant, "-as", "o@test.example", "-key", "tickets.create"}, args...), &out)
		return out.String(), err
	}
	_, err = define("-risk", "medium", "-may-execute", "-url", "https://helpdesk.example/hooks", "-schema", `{"type":"object"}`)
	require.NoError(t, err)

	got, err := define("-risk", "high")
	require.NoError(t, err, "raising the risk to high turns delegation off, rather than refuse the kept -may-execute")
	require.Contains(t, got, "high    waits 168h0m0s  a person decides  webhook https://helpdesk.example/hooks")
	_, err = define("-risk", "high", "-may-execute")
	require.ErrorContains(t, err, "always decided by a person", "named, the contradiction is refused")

	got, err = define("-connector", "none")
	require.NoError(t, err, "a connector without an address drops the kept one")
	require.Contains(t, got, "  none")
	require.NotContains(t, got, "helpdesk.example")

	got, err = define("-connector", "webhook", "-url", "https://helpdesk.example/hooks", "-risk", "low", "-may-execute")
	require.NoError(t, err)
	require.Contains(t, got, "may execute under a mandate")
	out.Reset()
	require.NoError(t, run(ctx, "action", []string{"remove", "-tenant", tenant, "-as", "o@test.example", "-key", "tickets.create"}, &out))
	got, err = define("-url", "https://helpdesk.example/hooks", "-schema", `{"type":"object"}`)
	require.NoError(t, err)
	require.Contains(t, got, "low     waits 168h0m0s  a person decides", "a removed action defined again keeps nothing of what it was")
}
