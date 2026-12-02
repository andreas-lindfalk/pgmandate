package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate/internal/standin"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// The stand-in's key is made once, readable by its owner only, and kept:
// the public half an owner set on an action still matches after a restart.
func TestTheCheckerKeyIsMadeOnceAndKept(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "keys", "checker.key")
	var out bytes.Buffer
	require.NoError(t, run(ctx, "checker", []string{"key", "-key-file", path}, &out))
	require.Contains(t, out.String(), "(made now)")
	public := regexp.MustCompile(`public key  (\S+)`).FindStringSubmatch(out.String())
	require.Len(t, public, 2)
	_, err := sign.ParsePublicKey(public[1])
	require.NoError(t, err, "the public key is as action define -fact-keys takes it")
	require.Contains(t, out.String(), "-fact-keys "+public[1], "the next step is filled in")
	require.Contains(t, out.String(), "-check-url http://127.0.0.1:8587/")
	require.Contains(t, out.String(), "replace this public key on the action; do not add the new one beside it")
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	before, err := os.ReadFile(path)
	require.NoError(t, err)

	out.Reset()
	require.NoError(t, run(ctx, "checker", []string{"key", "-key-file", path}, &out))
	require.Contains(t, out.String(), "(kept: it was there)")
	require.Contains(t, out.String(), "public key  "+public[1])
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, before, after, "never overwritten")

	// The file is named by the environment too, as the quickstart's
	// container names one on its volume.
	inVolume := filepath.Join(t.TempDir(), "data", "checker.key")
	t.Setenv("MANDATE_CHECKER_KEY_FILE", inVolume)
	out.Reset()
	require.NoError(t, run(ctx, "checker", []string{"key"}, &out))
	require.Contains(t, out.String(), inVolume+" (made now)")

	require.NoError(t, os.WriteFile(path, []byte("not a key\n"), 0o600))
	require.ErrorContains(t, run(ctx, "checker", []string{"key", "-key-file", path}, &out), "the checker's key file")

	// Left to itself the key goes beside the local signing key, in a
	// folder git and the image's build both leave out.
	t.Setenv("MANDATE_CHECKER_KEY_FILE", "")
	cfg, err := loadConfig()
	require.NoError(t, err)
	require.Equal(t, ".local/checker.key", cfg.checkerKeyFile)
	for _, ignore := range []string{"../../.gitignore", "../../.dockerignore"} {
		rules, err := os.ReadFile(ignore)
		require.NoError(t, err)
		require.Regexp(t, `(?m)^\.local/?$`, string(rules), "%s leaves .local out", ignore)
	}
}

// What the stand-in needs is said before it listens: the tenant, the
// audiences and the file, each as it must be.
func TestTheCheckerSaysWhatItNeeds(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	tenant := uuid.NewString()
	audience := "pgm:" + tenant + ":refunds.issue:0123456789abcdef"
	facts := filepath.Join(dir, "facts.json")
	require.NoError(t, os.WriteFile(facts, []byte(`{"refunds.issue": {"by": "order_id", "records": {}}}`), 0o600))
	key := filepath.Join(dir, "checker.key")
	trusted := "Pm8fzQ4TzE3X3a9xT1nV4Yd3JmY8l2Qp7Zr6Kc5Ws0E="
	start := func(args ...string) error {
		return run(ctx, "checker", append(args, "-key-file", key, "-keys", trusted, "-addr", "127.0.0.1:0"), io.Discard)
	}
	// Only `checker key` makes the key: the stand-in started where there is
	// none says so, and leaves no key behind that no action trusts.
	err := start("-tenant", tenant, "-audience", audience, "-facts", facts)
	require.ErrorContains(t, err, "no key in "+key)
	require.ErrorContains(t, err, "pgmandate checker key")
	require.NoFileExists(t, key)
	require.NoError(t, run(ctx, "checker", []string{"key", "-key-file", key}, io.Discard))
	require.ErrorContains(t, start(), "checker needs -tenant, -audience and -facts")
	require.ErrorContains(t, start("-tenant", tenant, "-audience", audience), "checker needs -tenant, -audience and -facts")
	require.ErrorContains(t, start("-tenant", "acme", "-audience", audience, "-facts", facts), "checker needs -tenant, -audience and -facts")
	require.ErrorContains(t, start("-tenant", tenant, "-audience", audience, "-facts", filepath.Join(dir, "none.json")), "the facts file")
	broken := filepath.Join(dir, "broken.json")
	require.NoError(t, os.WriteFile(broken, []byte(`{"refunds.issue": {"by"`), 0o600))
	require.ErrorContains(t, start("-tenant", tenant, "-audience", audience, "-facts", broken), "is not what the stand-in reads")
	require.ErrorContains(t, start("-tenant", tenant, "-audience", "refunds.issue", "-facts", facts), "is not a check audience")
	require.ErrorContains(t, start("-tenant", tenant, "-audience", "pgm:"+uuid.NewString()+":refunds.issue:0123456789abcdef", "-facts", facts), "of another tenant")

	// It says it listens only once it does: an address taken is an error
	// with no word of listening before it. The tenant id is taken in
	// whatever form it is typed.
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer taken.Close() //nolint:errcheck
	var out bytes.Buffer
	err = run(ctx, "checker", []string{"-tenant", strings.ToUpper(tenant), "-audience", audience, "-facts", facts, "-key-file", key, "-keys", trusted, "-addr", taken.Addr().String()}, &out)
	require.ErrorContains(t, err, "address already in use")
	require.NotContains(t, out.String(), "listening")
}

// locked is a buffer a server's goroutines and the test both use.
type locked struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *locked) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *locked) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// The command, end to end: started as a person starts it, it answers a
// check pgmandate signed with a record of the file, signed with its own
// key as a replica's facts, and says so on the terminal.
func TestTheCheckerAnswersASignedCheckFromTheFile(t *testing.T) {
	dir := t.TempDir()
	tenant := uuid.NewString()
	audience := "pgm:" + tenant + ":refunds.issue:0123456789abcdef"
	facts := filepath.Join(dir, "facts.json")
	require.NoError(t, os.WriteFile(facts, []byte(`{
	  "refunds.issue": {"by": "order_id", "records": {"ORD-1": {"amount_paid": 240, "ledger_id": 12345678901234567890123}}},
	  "trials.extend": {"by": "account_id", "records": {}}
	}`), 0o600))
	key := filepath.Join(dir, "checker.key")
	seed := make([]byte, 32)
	for i := range seed {
		seed[i] = byte(7 + i)
	}
	server, err := sign.NewSigner(seed)
	require.NoError(t, err)
	// A free port on this machine.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := listener.Addr().String()
	require.NoError(t, listener.Close())

	require.NoError(t, run(context.Background(), "checker", []string{"key", "-key-file", key}, io.Discard))
	ctx, stop := context.WithCancel(context.Background())
	out := &locked{}
	done := make(chan error, 1)
	second := "pgm:" + tenant + ":tickets.close:fedcba9876543210"
	go func() {
		done <- run(ctx, "checker", []string{"-tenant", tenant, "-audience", audience + "," + second, "-facts", facts, "-key-file", key,
			"-keys", sign.Publish(server.PublicKey()).Keys[0].Public, "-addr", addr}, out)
	}()
	defer func() {
		stop()
		require.NoError(t, <-done)
	}()
	require.Eventually(t, func() bool {
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}, 5*time.Second, 20*time.Millisecond, "the stand-in listens")
	require.Contains(t, out.String(), "checker listening on http://"+addr+"/")
	require.Contains(t, out.String(), "Not for production.")
	require.Contains(t, out.String(), "note: "+facts+" has no records for tickets.close yet")
	kid := regexp.MustCompile(`key id (\S+) \(from `).FindStringSubmatch(out.String())
	require.Len(t, kid, 2, "it prints its key id: %s", out.String())

	ask := func(payload string) (int, string, []byte) {
		digest := sha256.Sum256([]byte(payload))
		check := sign.Check{
			Version: sign.CheckVersion, Kind: sign.KindCheck, Audience: audience, TenantId: tenant, CheckId: uuid.NewString(), ProposalId: uuid.NewString(),
			Action: "refunds.issue", Payload: json.RawMessage(payload), PayloadSha256: hex.EncodeToString(digest[:]), NotAfter: time.Now().Add(time.Minute).UTC().Truncate(time.Second),
		}
		body, err := json.Marshal(check)
		require.NoError(t, err)
		now := time.Now().Unix()
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+"/", bytes.NewReader(body))
		require.NoError(t, err)
		request.Header.Set(sign.HeaderTimestamp, strconv.FormatInt(now, 10))
		request.Header.Set(sign.HeaderSignature, server.SignCheck(audience, now, body))
		request.Header.Set(sign.HeaderCheckId, check.CheckId)
		response, err := http.DefaultClient.Do(request)
		require.NoError(t, err)
		defer response.Body.Close() //nolint:errcheck
		answered, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		return response.StatusCode, response.Header.Get(sign.HeaderFactsSignature), answered
	}

	status, signature, body := ask(`{"order_id":"ORD-1","amount":240}`)
	require.Equal(t, http.StatusOK, status)
	keyText, err := os.ReadFile(key)
	require.NoError(t, err)
	own, err := sign.ParseSeed(string(keyText))
	require.NoError(t, err)
	ownSigner, err := sign.NewSigner(own)
	require.NoError(t, err)
	signedBy, _, err := sign.VerifyFacts(sign.NewKeySet(ownSigner.PublicKey()), signature, body)
	require.NoError(t, err, "the answer is signed with the key in its file")
	require.Equal(t, kid[1], signedBy, "the key id it printed")
	var answer sign.Answer
	require.NoError(t, json.Unmarshal(body, &answer))
	require.Equal(t, sign.KindFacts, answer.Kind)
	require.Equal(t, sign.SourceReplica, answer.Source)
	require.Equal(t, `{"amount_paid":240,"ledger_id":12345678901234567890123}`, string(answer.Facts), "the record as it is written")
	require.Contains(t, out.String(), `"order_id ORD-1"`)
	require.Contains(t, out.String(), `{"amount_paid":240,"ledger_id":12345678901234567890123}`)

	status, _, body = ask(`{"order_id":"ORD-404"}`)
	require.Equal(t, http.StatusOK, status)
	require.NoError(t, json.Unmarshal(body, &answer))
	require.Equal(t, sign.KindRefused, answer.Kind)
	require.JSONEq(t, `{"code":"not_found"}`, string(answer.Reason))
	require.Contains(t, out.String(), "final for this check: the proposal waits for a person")

	// A request pgmandate did not sign is turned away, and said.
	unsigned, err := http.Post("http://"+addr+"/", "application/json", strings.NewReader(`{}`)) //nolint:gosec,noctx // a test's own server
	require.NoError(t, err)
	require.NoError(t, unsigned.Body.Close())
	require.Equal(t, http.StatusUnauthorized, unsigned.StatusCode)
	require.Contains(t, out.String(), "turned away a request: not signed by pgmandate's keys")
}

// What the terminal shows of a check is escaped where an agent wrote it:
// the value that picked the record, and the record's own strings.
func TestACheckIsPrintedEscaped(t *testing.T) {
	at := time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)
	check := &sign.Check{CheckId: "c-1", ProposalId: "p-1", Action: "refunds.issue"}
	text := describeCheck(at, standin.Event{
		Outcome: standin.Refused, Check: check, Detail: "not_found: no record for order_id ORD-1\x1b[2J\nfacts     refunds.issue  forged",
	}, false)
	require.NotContains(t, text, "\x1b")
	require.Equal(t, 4, strings.Count(text, "\n"), "the agent's value adds no line: %q", text)
	require.Contains(t, text, `\x1b[2J\nfacts`)

	text = describeCheck(at, standin.Event{Outcome: standin.Facts, Check: check, Detail: "order_id ORD-1", Record: json.RawMessage("{\"note\": \"a\x1b[31m\"}")}, false)
	require.NotContains(t, text, "\x1b")
	require.Contains(t, text, "09:30:00  facts     refunds.issue")
	require.Contains(t, text, "check c-1  proposal p-1")

	brief := describeCheck(at, standin.Event{Outcome: standin.Failed, Check: check, Detail: "the facts file: gone"}, true)
	require.Equal(t, "09:30:00  no answer refunds.issue      \"the facts file: gone\"\n", brief)
	require.Equal(t, "09:30:00  turned away a request: not a POST\n", describeCheck(at, standin.Event{Outcome: standin.Rejected, Detail: "not a POST"}, false))
}
