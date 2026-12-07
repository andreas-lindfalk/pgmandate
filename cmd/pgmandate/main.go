// Command pgmandate is the service: it serves the UI and the API to people,
// MCP to agents and deliveries to connectors, applies the schema, and lets
// an operator run a tenant from the command line. Actions are defined as data; a host that embeds the
// library instead registers builtin actions in its own binary.
package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andreas-lindfalk/pgmandate"
	"github.com/andreas-lindfalk/pgmandate/api"
	"github.com/andreas-lindfalk/pgmandate/examples/webhook"
	"github.com/andreas-lindfalk/pgmandate/internal/setup"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/agents"
	"github.com/andreas-lindfalk/pgmandate/modules/auth"
	"github.com/andreas-lindfalk/pgmandate/modules/deliveries"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/modules/tenants"
	"github.com/andreas-lindfalk/pgmandate/pkg/actor"
	"github.com/andreas-lindfalk/pgmandate/pkg/authlimit"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
	"github.com/andreas-lindfalk/pgmandate/pkg/jobs"
	"github.com/andreas-lindfalk/pgmandate/pkg/version"
	"github.com/andreas-lindfalk/pgmandate/schema"
	"github.com/andreas-lindfalk/pgmandate/sign"
	"github.com/andreas-lindfalk/pgmandate/web"
)

const usage = `pgmandate: agents propose, a person or a mandate decides, Postgres checks again.

  pgmandate migrate                  create the app role and apply the schema (needs the owner connection)
  pgmandate serve                    migrate when the owner connection is given, then serve the UI, the API
                                     and the agent contract over MCP (/mcp) and HTTP on $MANDATE_HTTP_ADDR
  pgmandate demo                     the demo (needs a running Postgres)
  pgmandate demo -large [-proposals N] [-yes]  seed a tenant with 5000 proposals to try the web UI on (a local database)
  pgmandate version                  the release this binary was built from
  pgmandate receiver -tenant ID -audience A1,A2 [-keys K1,K2 | -keys-url URL] [-addr 127.0.0.1:8586] [-brief]
                                     a local receiver that prints the deliveries it accepts; it trusts the
                                     server's published keys unless -keys names them
  pgmandate checker key [-key-file .local/checker.key]
                                     make the stand-in checker's key, once, and print its public half to
                                     set on an action (action define -fact-keys)
  pgmandate checker -tenant ID -audience A1,A2 -facts facts.json [-key-file .local/checker.key] [-keys K1,K2 | -keys-url URL]
                    [-addr 127.0.0.1:8587] [-brief]
                                     a local stand-in for a checker, to try rules on facts without writing
                                     one: it answers each check from a file of records, {"<action>": {"by":
                                     "<payload field>", "records": {"<value>": {<facts>}}}}, read anew every
                                     time. No record: refused, and the proposal waits for a person. Its
                                     facts are a file's, answered as a replica's: not for production
  pgmandate propose -token mnd_... -action a.b -title T -rationale WHY -payload '{...}' [-evidence '[...]'] [-key K] [-run R] [-url U] [-brief]
                    [-as-of 2026-11-01T09:00:00Z] [-case REF]
                                     propose as an agent over MCP, as any agent would, and print the answer;
                                     -as-of, for a dry run that replays a past case, checks the facts as of then;
                                     -case names the case it answers, the same in every attempt at it

The commands below act on the database directly, as the person named with -as. Run migrate or serve first.
Where a command takes -as, -tenant may be left out: it is then the one tenant that person belongs to.

  pgmandate setup -tenant ID         prints the tenant's setup, its actions, agents and mandates, as a file
  pgmandate plan -tenant ID -f setup.yaml [-prune] [-fail-on-changes]
                                     what applying the file would change, in words. Nothing is changed.
                                     -fail-on-changes exits with 2 when the tenant is not as the file says
  pgmandate apply -tenant ID -as EMAIL -f setup.yaml [-prune] [-yes]
                                     prints the plan, asks once, and makes the changes as that owner, each
                                     as it is made by hand. Mandates are exact: one in force that the file
                                     does not have is revoked. Actions and agents the file does not have
                                     are left, unless -prune. No token is issued: see agent token. One
                                     apply of a tenant runs at a time.

  pgmandate tenant create -name NAME -owner EMAIL -owner-name NAME [-json]
  pgmandate people -tenant ID
  pgmandate person add -tenant ID -as EMAIL -email EMAIL -name NAME [-role owner|reviewer]
  pgmandate person remove -tenant ID -as EMAIL -person ID
  pgmandate sign-in-link -tenant ID -email EMAIL [-json]
                                                       a single-use link that signs that person in, for 15 minutes:
                                                       the way back in when there is no sign-in provider
  pgmandate agent create -tenant ID -as EMAIL -name NAME [-mode dry_run|live] [-only-proposes] [-department D] [-days 90] [-json]
                          prints the token once. A new agent is in dry run unless -mode live: what it
                          proposes is recorded, never carried out, while it acts with its own credential.
                          -only-proposes: in a dry run it is told to do nothing more, as in an evaluation.
  pgmandate agent mode -tenant ID -as EMAIL -agent ID -mode live|dry_run [-only-proposes=true|false]
  pgmandate agent revoke -tenant ID -as EMAIL -agent ID
  pgmandate agent token -tenant ID -as EMAIL -agent ID|NAME [-days 90] [-json]
                          issues a token for an agent that is registered, and prints it once
  -json, on tenant create, sign-in-link, agent create, agent token and try, prints the answer for a program:
  one JSON object on one line, holding what the words say (the ids, the token and when it expires, the link
  and how long it holds, the try's figures and lists).
  pgmandate action define -tenant ID -as EMAIL -key a.b [-risk low|medium|high] [-may-execute]
                          [-connector webhook|builtin|none] [-url http(s)://...] [-schema '{...}' | -schema-file f.json]
                          (none: defined before it is connected; only dry runs propose it)
                          [-wait 168h] [-deliver-within 1h]
                          [-fields '[{"path":"order.id","label":"Order","link":"https://shop.example/orders/{value}"}]']
                          (-fields replaces the fields a reviewer is shown; left out, they are kept)
                          [-description TEXT] [-department D]                    prints the webhook's audience
                          Defining it again changes only what is given: every flag left out keeps what the action has.
                          A webhook needs -url and a schema. -wait is how long a proposal waits for a decision
                          before it expires (1m to 720h); -deliver-within how long after a decision its delivery
                          may be carried out (2m to 168h). -may-execute lets a mandate allow it without a person;
                          without it, a person always decides. Changing -url gives a new audience.
                          [-facts-schema '{...}' | -facts-schema-file f.json] [-check-url https://...]
                          [-fact-keys K1,K2] [-fact-pairs amount=amount_paid,...] [-facts-valid-for 15m] [-check-within 5m]
                          Facts a checker attests, asked for every proposal before a mandate decides: the
                          checker signs them with a key you set (-fact-keys, its public keys), and a claim that
                          disagrees with the fact it is paired with leaves the proposal to a person. Each left
                          out is kept; -check-url "" removes the checker. Prints the checker's audience.
                          [-facts-only] [-claim-fields a,b] [-facts-from-record]
                          -facts-only: conditions of mandates covering it read facts, the action and -claim-fields only.
                          -facts-from-record: a live proposal is allowed only on facts from the system of record.
                          [-key-field customer_id] [-per-key 1/90d]
                          -key-field names the payload field that says whom or what a proposal is for: an id the
                          schema requires, as a string or an integer. -per-key caps what is carried out for one key
                          without a person, as a count and a rolling window (1m to 366d, written 30m, 1h or 90d):
                          1/90d lets no mandate allow a proposal while one was carried out for its key within 90
                          days, whoever allowed it; a person may still approve. Each left out is kept; -per-key ""
                          removes the cap, and -key-field "" the key field and the cap with it. Changing the key
                          field starts the counts again.
  pgmandate action remove -tenant ID -as EMAIL -key a.b
  pgmandate actions -tenant ID [-all] [-json]     each action, its audiences included; -json prints it whole, one a line
  pgmandate explain -tenant ID [-agent ID] [-json]
                  For each agent and action: whether it runs without a person, and if not, why; the
                  action's cap per key; which mandates cover it, with their budget left this month and
                  each "at most".
  pgmandate grant -tenant ID -as EMAIL [-agent ID] -actions a.b,c.* [-max-risk low|medium] -budget N -policy REF
                  [-days 90] [-department D] [-condition 'payload.amount <= 500'] [-at-most 20/1h] [-anyway] [-examples FILE]
                  -budget is how many executions it may allow per month. -at-most bounds them within a
                  rolling window too, as a count and a window (1m to 366d): 20/1h is at most 20 in any
                  hour. Up to three, repeated or comma separated. Without -agent the mandate
                  covers every agent of the tenant. -condition narrows it by the payload, and by
                  facts.* for an action with a checker: fields compared with literals (== != < <= > >= in),
                  combined with && || !. A grant that would allow nothing as written (a pattern that names
                  no action, a risk below every action it covers) is refused with why, unless -anyway.
                  -examples names a file of examples the mandate carries, a YAML or JSON list as a setup
                  file writes them: payloads it must allow, and payloads that must wait for a person,
                  each judged as an execution would judge it under this mandate alone. One that does not
                  hold refuses the grant, and -anyway does not pass it. Use made-up ids in them.
  pgmandate examples -tenant ID -mandate ID [-as EMAIL -f FILE]
                  Without -f, the mandate's examples as a file, each with whether it holds against the
                  actions as they are now. With -f, as an owner, sets them in place: the mandate stays,
                  and its budget and "at most" keep counting. The new set must hold; [] removes them.
  pgmandate try -tenant ID -as EMAIL [-agent ID] -actions a.b,c.* [-max-risk low|medium] -budget N
                [-condition CEL] [-at-most 20/1h] [-since 2006-01-02] [-until 2006-01-02] [-every-attempt] [-limit 50] [-json]
                  What the mandate would have done to the proposals already made, against what
                  people decided. Nothing is granted or written. -limit caps each list shown.
                  -at-most is the draft's, as for grant; an action's cap per key is counted as it is now.
                  Where an agent named the case it answered, only its latest attempt at each case in
                  the window is judged, and the earlier ones are counted apart; -every-attempt judges all.
  pgmandate agent limits -tenant ID -as EMAIL -agent ID -per-minute 30 -per-hour 300
                  How many proposals the agent may make; the database refuses the rest.
  pgmandate notify set -tenant ID -as EMAIL -kind slack|discord < address-file   (or -url https://hooks.slack.com/...)
  pgmandate notify test -tenant ID -as EMAIL
                  A message in that channel when a proposal waits for a person: the action, its risk, the
                  agent, why it waits and a link, nothing the agent wrote. notify remove turns it off.
  pgmandate revoke -tenant ID -as EMAIL -mandate ID
  pgmandate mandates -tenant ID [-all]                         each mandate, with what it has allowed this month and
                                                               within each "at most" now, and its examples that no
                                                               longer hold
  pgmandate proposals -tenant ID [-status pending|approved|rejected|executed|withdrawn|expired|would_allow|dismissed] [-limit 50] [-no-actions]
                    [-case REF]                                -no-actions lists the records of no action instead;
                                                               -case only what was made for one case
  pgmandate approve -tenant ID -as EMAIL -proposal ID [-note TEXT] [-confirm]
  pgmandate reject -tenant ID -as EMAIL -proposal ID [-note TEXT] [-reason R]
  pgmandate dismiss -tenant ID -as EMAIL -proposal ID [-note TEXT]   set a waiting dry run aside
  pgmandate verdict -tenant ID -as EMAIL -proposal ID -verdict approve|edit|reject [-reason R] [-note TEXT] [-payload '{...}']
                  [-expected-action KEY]                       what you would have done with a dry run; a record of no
                                                               action takes approve (right not to act) or reject, with
                                                               the action that should have been proposed if you say
  A reason is one of wrong_facts, wrong_amount, wrong_action, against_policy, needs_info, duplicate, other;
  a dry run's edit or rejection needs one.
  pgmandate redeliver -tenant ID -as EMAIL -proposal ID        send again a delivery that was never sent
  pgmandate settle -tenant ID -as EMAIL -proposal ID -done true|false
                                                               say whether a delivery whose outcome is unknown was done
  pgmandate events -tenant ID [-subject ID] [-limit 50]
  pgmandate verify -tenant ID [-head SEQ:HASH]                 recompute the log's hash chain, and print its head
  pgmandate export -tenant ID [-dry-runs | -all-dry-runs] [-no-actions] [-with-account] [-with-signatures]
                                                               decided proposals as JSON lines (an eval set), with verdicts and
                                                               who wrote each, and the facts checked for each; -dry-runs adds
                                                               the dry runs a mandate would have allowed (would_allow: judged
                                                               against what live executions spent, so several may share a
                                                               budget's last place; try counts them in turn) or a person judged,
                                                               -all-dry-runs every dry run, -no-actions the records of no action
                                                               among them, -with-account the agent's rationale and evidence,
                                                               and -with-signatures the bytes each checker signed
  pgmandate export-chain -tenant ID                            the whole chain as JSON lines, hashes included
  pgmandate verify-export -tenant ID -file chain.jsonl [-head SEQ:HASH]
                                                               recompute an exported chain without the database
  -head checks that the chain still holds a head kept from an earlier run; repeat it for several.
  Keep the head printed somewhere the database's owner cannot reach.

Environment:
  MANDATE_DATABASE_URL       the owner connection, for migrate (default: the local Postgres on :5433)
  MANDATE_APP_PASSWORD       the password of the mandate_app role (default app, refused beyond loopback)
  MANDATE_APP_DATABASE_URL   connect as the app role directly; with it and without MANDATE_DATABASE_URL,
                               serve does not migrate and never holds the owner's credentials
  MANDATE_CREATE_APP_ROLE    default true: migrate creates mandate_app when it is missing; false: a DBA
                               created it, and migrate only checks it
  MANDATE_REVOKE_PUBLIC_CREATE  true revokes CREATE on the schema public from everyone (default false)
  MANDATE_HTTP_ADDR          default 127.0.0.1:8585; on Cloud Run (K_SERVICE set), :$PORT
  MANDATE_PUBLIC_URL         default http://<addr>; on Cloud Run required, and https
  MANDATE_LOG_FORMAT         text (default) or json, one object a line with severity and message,
                               as cloud logging reads them
  MANDATE_METRICS_ADDR       serve the metrics page, for alerts, on this address of its own (off by default)
  MANDATE_METRICS_TENANTS    default true: label its counts by tenant id; false sums them
  MANDATE_DEV_LOGIN          true lets anyone sign in with an email; only on a loopback address
  MANDATE_SESSION_TTL        default 168h
  MANDATE_CLIENT_IP_HEADER   the header a trusted reverse proxy writes the client's address in, such as
                               X-Forwarded-For; set it only behind a proxy that writes it
  MANDATE_CLIENT_IP_HOPS     where the client's address is in that header, counted from the right,
                               default 1: how many entries trusted proxies append. A Google Cloud load
                               balancer appends two, the client's address and then its own
  MANDATE_OIDC_ISSUER, MANDATE_OIDC_CLIENT_ID, MANDATE_OIDC_CLIENT_SECRET, MANDATE_OIDC_REDIRECT_URL
  MANDATE_ALLOW_PRIVATE_CONNECTORS   true lets webhook connectors live on local and private addresses
  MANDATE_RECEIVER_ADDR      where receiver and the demo's receiver listen, default 127.0.0.1:8586
  MANDATE_CHECKER_ADDR       where checker, the stand-in checker, listens, default 127.0.0.1:8587
  MANDATE_CHECKER_KEY_FILE   the file the stand-in checker's own key is kept in, made once by checker key;
                             default .local/checker.key
  MANDATE_AGENT_TOKEN        the token propose uses when -token is not given
  MANDATE_SIGNING_KEY        the Ed25519 seed deliveries are signed with, 32 bytes in standard base64
  MANDATE_SIGNING_KEY_FILE   the same, in a file. Without either, on a loopback address, one is made
                               in .local/signing-key; beyond loopback, serve refuses to start
  MANDATE_SIGNING_KEY_CREATE true makes the file named by MANDATE_SIGNING_KEY_FILE once, when it is
                               missing, as the quickstart does; without it a missing file stops serve
  MANDATE_SIGNING_KEYS_PREVIOUS  comma separated public keys still published at
                               /.well-known/pgmandate-keys, after a rotation
`

type config struct {
	ownerUrl    string
	appPassword string
	// appPasswordGiven says MANDATE_APP_PASSWORD was set, rather than the
	// local default.
	appPasswordGiven bool
	// createAppRole lets setup create the app role; off, a DBA made it.
	createAppRole bool
	// revokePublicCreate revokes CREATE on the schema public from PUBLIC.
	revokePublicCreate bool
	// clientIpHeader names the header a trusted reverse proxy writes the
	// client's address in; empty uses the connection's.
	clientIpHeader string
	// clientIpHops is how many entries trusted proxies append to that header.
	clientIpHops int
	// logJson writes the logs as JSON, one object a line.
	logJson bool
	// onCloudRun says the server runs on Cloud Run (K_SERVICE is set).
	onCloudRun bool
	httpAddr   string
	// metricsAddr serves the metrics page, when set; metricsTenants labels
	// its counts by tenant.
	metricsAddr    string
	metricsTenants bool
	// appUrl, when set, is how the server connects as the app role; the
	// owner connection is then not needed to serve.
	appUrl     string
	ownerGiven bool
	// allowPrivate lets webhook connectors live on local and private addresses.
	allowPrivate bool
	receiverAddr string
	// checkerAddr and checkerKeyFile are the stand-in checker's: where it
	// listens, and the file its own key is kept in.
	checkerAddr    string
	checkerKeyFile string
	publicUrl      string
	devLogin       bool
	sessionTtl     time.Duration
	oidc           *auth.OidcConfig
}

func loadConfig() (config, error) {
	cfg := config{
		ownerUrl:     env("MANDATE_DATABASE_URL", "postgres://mandate_owner:owner@localhost:5433/mandate?sslmode=disable"),
		appPassword:  env("MANDATE_APP_PASSWORD", "app"),
		httpAddr:     env("MANDATE_HTTP_ADDR", "127.0.0.1:8585"),
		devLogin:     env("MANDATE_DEV_LOGIN", "false") == "true",
		appUrl:       os.Getenv("MANDATE_APP_DATABASE_URL"),
		ownerGiven:   os.Getenv("MANDATE_DATABASE_URL") != "",
		allowPrivate: env("MANDATE_ALLOW_PRIVATE_CONNECTORS", "false") == "true",
		receiverAddr: env("MANDATE_RECEIVER_ADDR", "127.0.0.1:8586"),

		checkerAddr: env("MANDATE_CHECKER_ADDR", "127.0.0.1:8587"),
		// Beside the local signing key: .local is ignored by git and by the
		// image's build, so the key is never committed or copied by accident.
		checkerKeyFile: env("MANDATE_CHECKER_KEY_FILE", ".local/checker.key"),

		appPasswordGiven: os.Getenv("MANDATE_APP_PASSWORD") != "",
		clientIpHeader:   os.Getenv("MANDATE_CLIENT_IP_HEADER"),
	}
	var err error
	cfg.onCloudRun = os.Getenv("K_SERVICE") != ""
	// Cloud Run names the port and expects the server on it on every
	// interface; MANDATE_HTTP_ADDR still decides. Only there (K_SERVICE is
	// set): a PORT left in a developer's shell never moves a local server
	// off loopback.
	if port := os.Getenv("PORT"); port != "" && os.Getenv("K_SERVICE") != "" && os.Getenv("MANDATE_HTTP_ADDR") == "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return cfg, errors.New("PORT is a port number, 1 to 65535")
		}
		cfg.httpAddr = ":" + strconv.Itoa(n)
	}
	if cfg.clientIpHops, err = strconv.Atoi(env("MANDATE_CLIENT_IP_HOPS", "1")); err != nil || cfg.clientIpHops < 1 || cfg.clientIpHops > 10 {
		return cfg, errors.New("MANDATE_CLIENT_IP_HOPS is how many entries trusted proxies append to the header, 1 to 10")
	}
	switch format := env("MANDATE_LOG_FORMAT", "text"); format {
	case "text":
	case "json":
		cfg.logJson = true
	default:
		return cfg, errors.New("MANDATE_LOG_FORMAT is text or json")
	}
	cfg.metricsAddr = env("MANDATE_METRICS_ADDR", "")
	if cfg.metricsTenants, err = strconv.ParseBool(env("MANDATE_METRICS_TENANTS", "true")); err != nil {
		return cfg, errors.New("MANDATE_METRICS_TENANTS is true or false")
	}
	if cfg.createAppRole, err = strconv.ParseBool(env("MANDATE_CREATE_APP_ROLE", "true")); err != nil {
		return cfg, errors.New("MANDATE_CREATE_APP_ROLE is true or false")
	}
	if cfg.revokePublicCreate, err = strconv.ParseBool(env("MANDATE_REVOKE_PUBLIC_CREATE", "false")); err != nil {
		return cfg, errors.New("MANDATE_REVOKE_PUBLIC_CREATE is true or false")
	}
	cfg.publicUrl = env("MANDATE_PUBLIC_URL", "http://"+cfg.httpAddr)
	// On Cloud Run the server is reached over https at an address it cannot
	// work out; left to the default, links would say http://:PORT and
	// cookies would not be marked secure.
	if os.Getenv("K_SERVICE") != "" && !strings.HasPrefix(cfg.publicUrl, "https://") {
		return cfg, errors.New("on Cloud Run, set MANDATE_PUBLIC_URL to the https address people reach the server at")
	}
	ttl, err := time.ParseDuration(env("MANDATE_SESSION_TTL", "168h"))
	if err != nil {
		return cfg, fmt.Errorf("MANDATE_SESSION_TTL: %w", err)
	}
	cfg.sessionTtl = ttl
	if issuer := os.Getenv("MANDATE_OIDC_ISSUER"); issuer != "" {
		cfg.oidc = &auth.OidcConfig{
			Issuer: issuer, ClientId: os.Getenv("MANDATE_OIDC_CLIENT_ID"), ClientSecret: os.Getenv("MANDATE_OIDC_CLIENT_SECRET"),
			RedirectUrl: os.Getenv("MANDATE_OIDC_REDIRECT_URL"),
		}
		if cfg.oidc.ClientId == "" {
			return cfg, errors.New("MANDATE_OIDC_CLIENT_ID is required with MANDATE_OIDC_ISSUER")
		}
	}
	return cfg, nil
}

// loopback says whether an address listens on this machine only, which is
// the only place dev login is allowed. An address needs a port; the host is
// judged by loopbackHost, the same check the Host header gets.
func loopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	return err == nil && loopbackHost(host)
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

// shutdownWaits is how long a stopping server lets requests run before
// ending them, waits for them, and waits for the job queue. Cloud Run kills
// a container ten seconds after asking it to stop, so there the whole stop
// fits in about eight; a webhook call cut off then ends *unknown*, for a
// person to settle, as any attempt that may have been sent does.
func shutdownWaits(cfg config) (requests, httpServer, queue time.Duration) {
	if cfg.onCloudRun {
		return 2 * time.Second, 4 * time.Second, 4 * time.Second
	}
	return 3 * time.Second, 15 * time.Second, 30 * time.Second
}

// reportFatal says why the command stopped: a line of text, or with JSON
// logs one JSON line at ERROR, so a server that stops at start, on a wrong
// secret or a refused role, reaches cloud logging as one entry with its
// severity rather than as lines of plain text.
func reportFatal(w io.Writer, asJson bool, err error) {
	if !asJson {
		fmt.Fprintln(w, "error:", err)
		return
	}
	slog.New(jsonLogs(w, slog.LevelInfo)).Error("pgmandate stopped: " + err.Error())
}

// stdin is where commands read a secret from, and apply its one answer,
// so tests can give one.
var stdin io.Reader = os.Stdin

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err := run(context.Background(), os.Args[1], os.Args[2:], os.Stdout); err != nil {
		// plan -fail-on-changes: the tenant differs from the file. Not an
		// error of the command, so it has an exit code of its own.
		if errors.Is(err, errDiffers) {
			os.Exit(2)
		}
		reportFatal(os.Stderr, os.Getenv("MANDATE_LOG_FORMAT") == "json", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, command string, args []string, out io.Writer) error {
	// The version and the help need no configuration, so they answer even
	// when the environment is wrong: that is when an operator asks.
	switch command {
	case "version", "--version":
		fmt.Fprintf(out, "pgmandate %s\n", version.String())
		return nil
	case "help", "-h", "--help":
		fmt.Fprint(out, usage)
		return nil
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	if cfg.logJson {
		slog.SetDefault(slog.New(jsonLogs(os.Stderr, slog.LevelInfo)))
	}
	switch command {
	case "migrate":
		return migrate(ctx, cfg, out)
	case "serve":
		return serve(ctx, cfg)
	case "demo":
		// The flags and the guards first: nothing is migrated or written for
		// a run that is refused.
		fs := flag.NewFlagSet("demo", flag.ContinueOnError)
		fs.SetOutput(out)
		large := fs.Bool("large", false, "seed one tenant with a tenant's volume, to try the web UI on, instead of playing the demo")
		total := fs.Int("proposals", 5000, "with -large: how many proposals to make")
		yes := fs.Bool("yes", false, "with -large: seed a database that is not on this machine")
		if err := fs.Parse(args); err != nil {
			return err
		}
		given := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
		if given["proposals"] && !*large {
			return errors.New("-proposals is for -large: the demo plays a fixed story")
		}
		if *large && (*total < 100 || *total > 100_000) {
			return errors.New("-proposals must be from 100 to 100000")
		}
		// It defines actions with receivers on this machine, as only a
		// local database should hold.
		if *large && !*yes && !localDatabase(cfg.ownerUrl) {
			return errors.New("demo -large seeds a demo tenant with receivers on this machine: run it against a local database, or pass -yes")
		}
		quietLogs(cfg.logJson)
		if err := migrate(ctx, cfg); err != nil {
			return err
		}
		appUrl, err := db.AppUrl(cfg.ownerUrl, cfg.appPassword)
		if err != nil {
			return err
		}
		signer, _, err := signingKeys(cfg)
		if err != nil {
			return err
		}
		if *large {
			return DemoLarge(ctx, appUrl, signer, out, *total)
		}
		return Demo(ctx, appUrl, cfg.receiverAddr, signer, out)
	case "receiver":
		return receiver(ctx, cfg, args, out)
	case "checker":
		return checkerCommand(ctx, cfg, args, out)
	case "propose":
		return proposeCommand(ctx, cfg, args, out)
	case "tenant", "person", "agent", "action", "notify":
		if len(args) == 0 {
			return fmt.Errorf("%s needs a subcommand", command)
		}
		return admin(ctx, cfg, command+" "+args[0], args[1:], out)
	case "grant", "try", "revoke", "mandates", "examples", "proposals", "approve", "reject", "dismiss", "verdict", "redeliver", "sign-in-link", "settle", "people", "events", "verify", "export", "export-chain", "actions", "explain":
		return admin(ctx, cfg, command, args, out)
	case "plan", "apply", "setup":
		return setupCommand(ctx, cfg, command, args, out)
	case "verify-export":
		return verifyExport(args, out)
	}
	return fmt.Errorf("unknown command %q", command)
}

// migrate creates the app role and applies the schema. With a writer, it
// says what it did to the schema's level, in one line.
func migrate(ctx context.Context, cfg config, report ...io.Writer) error {
	if err := refuseDefaultPasswordBeyondLoopback(ctx, cfg); err != nil {
		return err
	}
	// A role setup creates gets the password, the local default included;
	// one that is already there keeps its own unless one is given.
	setup := db.Setup{CreateRole: cfg.createAppRole, NewRolePassword: cfg.appPassword, RevokePublicCreate: cfg.revokePublicCreate, Schemas: appSchemas}
	if cfg.appPasswordGiven {
		setup.Password = cfg.appPassword
	}
	if err := db.Bootstrap(ctx, cfg.ownerUrl, setup); err != nil {
		return err
	}
	pool, err := db.Open(ctx, cfg.ownerUrl)
	if err != nil {
		return err
	}
	defer pool.Close()
	before, err := schema.ReadLevel(ctx, pool)
	if err != nil {
		return err
	}
	if err := db.Migrate(cfg.ownerUrl, schema.Migrations); err != nil {
		return err
	}
	if err := jobs.Migrate(ctx, cfg.ownerUrl); err != nil {
		return err
	}
	after, err := schema.ReadLevel(ctx, pool)
	if err != nil {
		return err
	}
	for _, out := range report {
		fmt.Fprintln(out, schema.DescribeChange(before, after))
	}
	// Again now that the tables exist, so a role that owns them, or can
	// act as their owner, is refused.
	return db.CheckAppRole(ctx, pool, db.AppRole, appSchemas)
}

// appSchemas are pgmandate's schemas, which the app role must not own.
var appSchemas = []string{db.Schema, jobs.Schema}

// usesDefaultAppPassword says whether the app role would connect with the
// password everyone can read in this repository.
// refuseDefaultPasswordBeyondLoopback refuses to create the app role with
// the repository's default password on a database that is not on this
// machine, where anything that can reach it could sign in with it. A role
// that is already there keeps its own password and is not refused here;
// serve refuses the default beyond loopback on its own.
func refuseDefaultPasswordBeyondLoopback(ctx context.Context, cfg config) error {
	if !cfg.createAppRole || cfg.appPasswordGiven {
		return nil
	}
	local, err := ownerOnThisMachine(cfg.ownerUrl)
	if err != nil || local {
		return err
	}
	pool, err := db.Open(ctx, cfg.ownerUrl)
	if err != nil {
		return err
	}
	defer pool.Close()
	var exists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`, db.AppRole).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return errors.New("migrate would create the app role with the repository's default password on a database beyond this machine; set MANDATE_APP_PASSWORD, and give the same password to the server")
	}
	return nil
}

// ownerOnThisMachine says whether the owner connection reaches a database
// on this machine: a loopback address, or a Unix socket.
func ownerOnThisMachine(ownerUrl string) (bool, error) {
	parsed, err := pgx.ParseConfig(ownerUrl)
	if err != nil {
		return false, fmt.Errorf("read MANDATE_DATABASE_URL: %w", err)
	}
	return strings.HasPrefix(parsed.Host, "/") || loopbackHost(parsed.Host), nil
}

func usesDefaultAppPassword(cfg config) bool {
	if cfg.appUrl == "" {
		return cfg.appPassword == "app"
	}
	// Any form Postgres accepts: a URL, a URL with ?password=, or
	// key=value pairs.
	parsed, err := pgx.ParseConfig(cfg.appUrl)
	if err != nil {
		// Unreadable is refused too: it cannot be shown to be safe.
		return true
	}
	return parsed.Password == "app"
}

// openServingApp is the app role's pool the server serves with, once the
// role has checked itself: a DBA may have changed it since setup.
func openServingApp(ctx context.Context, cfg config) (*pgxpool.Pool, error) {
	pool, err := openApp(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := db.CheckAppRole(ctx, pool, "", appSchemas); err != nil {
		pool.Close()
		return nil, err
	}
	// A server on a schema older than itself would answer health checks and
	// fail every write, so it does not start. On a newer one it does: a
	// server one version older keeps working while the next one rolls out.
	level, err := schema.CheckLevel(ctx, pool)
	if err != nil {
		pool.Close()
		return nil, err
	}
	if level > schema.Level() {
		slog.WarnContext(ctx, "the database's schema is newer than this server; upgrade it", "schema", level, "server", schema.Level())
	}
	return pool, nil
}

func openApp(ctx context.Context, cfg config) (*pgxpool.Pool, error) {
	if cfg.appUrl != "" {
		return db.Open(ctx, cfg.appUrl)
	}
	appUrl, err := db.AppUrl(cfg.ownerUrl, cfg.appPassword)
	if err != nil {
		return nil, err
	}
	return db.Open(ctx, appUrl)
}

// jsonLogs writes one JSON object a line with the keys Cloud Logging reads:
// severity (DEBUG, INFO, WARNING, ERROR), message and time. An error also
// carries the type Error Reporting picks up a log entry by.
func jsonLogs(w io.Writer, level slog.Level) slog.Handler {
	return errorReporting{slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level, ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
		if len(groups) > 0 {
			return a
		}
		switch a.Key {
		case slog.LevelKey:
			severity := a.Value.String()
			if severity == slog.LevelWarn.String() {
				severity = "WARNING"
			}
			return slog.String("severity", severity)
		case slog.MessageKey:
			return slog.String("message", a.Value.String())
		}
		return a
	}})}
}

// reportedErrorEvent is the type that makes Error Reporting take a log entry
// that carries no stack trace.
const reportedErrorEvent = "type.googleapis.com/google.devtools.clouderrorreporting.v1beta1.ReportedErrorEvent"

// errorReporting marks each error for Error Reporting.
type errorReporting struct{ slog.Handler }

func (h errorReporting) Handle(ctx context.Context, r slog.Record) error {
	if r.Level >= slog.LevelError {
		r = r.Clone()
		r.AddAttrs(slog.String("@type", reportedErrorEvent))
	}
	return h.Handler.Handle(ctx, r)
}

func (h errorReporting) WithAttrs(attrs []slog.Attr) slog.Handler {
	return errorReporting{h.Handler.WithAttrs(attrs)}
}

func (h errorReporting) WithGroup(name string) slog.Handler {
	return errorReporting{h.Handler.WithGroup(name)}
}

// localDatabase says whether a connection string names a database on this
// machine: a loopback host, or a Unix socket.
func localDatabase(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := u.Hostname()
	if host == "" || strings.HasPrefix(host, "/") || host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// quietLogs keeps the demo's output its story: the server and the queue it
// runs log only warnings and errors beside it, in the format asked for.
// Every other command logs from info up, in either format.
func quietLogs(asJson bool) {
	if asJson {
		slog.SetDefault(slog.New(jsonLogs(os.Stderr, slog.LevelWarn)))
		return
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
}

// newKernel wires the kernel with a queue. serve and demo start the queue
// and run its jobs; the command line only inserts them, so an approval
// made there is delivered once a server runs.
func newKernel(pool *pgxpool.Pool, queue *jobs.Queue, allowPrivate bool, publicUrl string, signer *sign.Signer) *pgmandate.Kernel {
	return pgmandate.New(pool, pgmandate.Options{Queue: queue, AllowPrivateConnectors: allowPrivate, PublicUrl: publicUrl, Signer: signer})
}

// signingKeys reads the key deliveries are signed with, and the public keys
// still published after a rotation. Without a key, on a loopback address,
// one is made in .local/signing-key; beyond loopback that is refused, so a
// server never signs with a key nobody chose.
func signingKeys(cfg config) (*sign.Signer, []ed25519.PublicKey, error) {
	text := os.Getenv("MANDATE_SIGNING_KEY")
	if file := os.Getenv("MANDATE_SIGNING_KEY_FILE"); text == "" && file != "" {
		create, err := strconv.ParseBool(env("MANDATE_SIGNING_KEY_CREATE", "false"))
		if err != nil {
			return nil, nil, errors.New("MANDATE_SIGNING_KEY_CREATE is true or false")
		}
		if text, err = keyFile(file, create); err != nil {
			return nil, nil, fmt.Errorf("MANDATE_SIGNING_KEY_FILE: %w", err)
		}
	}
	if text == "" {
		if !loopback(cfg.httpAddr) {
			return nil, nil, errors.New("no signing key: set MANDATE_SIGNING_KEY or MANDATE_SIGNING_KEY_FILE to a 32-byte Ed25519 seed in standard base64")
		}
		var err error
		if text, err = localSigningKey(); err != nil {
			return nil, nil, err
		}
	}
	seed, err := sign.ParseSeed(text)
	if err != nil {
		return nil, nil, fmt.Errorf("signing key: %w", err)
	}
	signer, err := sign.NewSigner(seed)
	if err != nil {
		return nil, nil, err
	}
	var previous []ed25519.PublicKey
	for _, key := range splitList(os.Getenv("MANDATE_SIGNING_KEYS_PREVIOUS")) {
		public, err := sign.ParsePublicKey(key)
		if err != nil {
			return nil, nil, fmt.Errorf("MANDATE_SIGNING_KEYS_PREVIOUS: %w", err)
		}
		previous = append(previous, public)
	}
	return signer, previous, nil
}

// localSigningKey reads, or makes once, the key a local server signs with.
func localSigningKey() (string, error) {
	return keyFile(".local/signing-key", true)
}

// keyFile reads the signing key in path. When it does not exist and create
// is set, a new key is made there, once, readable only by its owner; when
// create is not set, a missing file is an error, so a mistyped path never
// quietly makes a key that receivers do not trust.
func keyFile(path string, create bool) (string, error) {
	text, made, err := keyFileMade(path, create)
	if made {
		slog.Warn("made a new signing key; receivers trust its public half from /.well-known/pgmandate-keys", "file", path)
	}
	return text, err
}

// keyFileMade reads the key in the file, or makes one there once when
// create is set, and says whether it made it.
func keyFileMade(path string, create bool) (string, bool, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // the operator names the file
	if err == nil {
		if strings.TrimSpace(string(raw)) == "" {
			return "", false, fmt.Errorf("%s is empty; remove it, or put a key in it", path)
		}
		return strings.TrimSpace(string(raw)), false, nil
	}
	if !errors.Is(err, fs.ErrNotExist) || !create {
		return "", false, err
	}
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return "", false, err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil { //nolint:gosec // the operator names the file
		return "", false, err
	}
	text := base64.StdEncoding.EncodeToString(seed)
	// Written whole to a file of its own, then linked into place, which
	// fails if the key is there already: a crash never leaves half a key,
	// and of two servers starting at once only one key is kept.
	tmp, err := os.CreateTemp(dir, ".signing-key-*")
	if err != nil {
		return "", false, err
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck
	if _, err := tmp.WriteString(text + "\n"); err != nil {
		_ = tmp.Close()
		return "", false, err
	}
	if err := tmp.Close(); err != nil {
		return "", false, err
	}
	if err := os.Link(tmp.Name(), path); errors.Is(err, fs.ErrExist) {
		return keyFileMade(path, false)
	} else if err != nil {
		return "", false, err
	}
	return text, true, nil
}

// keysHandler publishes the public keys a receiver trusts, current first.
func keysHandler(signer *sign.Signer, previous []ed25519.PublicKey) http.Handler {
	body, _ := json.Marshal(sign.Publish(append([]ed25519.PublicKey{signer.PublicKey()}, previous...)...))
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "max-age=300")
		_, _ = w.Write(body)
	})
}

func serve(ctx context.Context, cfg config) error {
	// With an app connection and no owner connection, the server never
	// holds the owner's credentials: an operator runs migrate separately.
	// Refused before anything is migrated, so a refusal changes nothing.
	if cfg.devLogin && !loopback(cfg.httpAddr) {
		return errors.New("MANDATE_DEV_LOGIN is allowed only when MANDATE_HTTP_ADDR is a loopback address")
	}
	if !loopback(cfg.httpAddr) && usesDefaultAppPassword(cfg) {
		return errors.New("serving beyond this machine with the default app password is refused; set MANDATE_APP_PASSWORD, or a password in MANDATE_APP_DATABASE_URL")
	}
	if cfg.appUrl == "" || cfg.ownerGiven {
		if err := migrate(ctx, cfg); err != nil {
			return err
		}
	}
	signer, previous, err := signingKeys(cfg)
	if err != nil {
		return err
	}
	pool, err := openServingApp(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	queue := jobs.NewQueue(pool)
	kernel := newKernel(pool, queue, cfg.allowPrivate, cfg.publicUrl, signer)
	if err := queue.Init(4); err != nil {
		return err
	}
	// The address is taken before anything starts: an address in use is
	// refused with no setup link made and no job run.
	listener, err := net.Listen("tcp", cfg.httpAddr)
	if err != nil {
		return err
	}
	defer listener.Close() //nolint:errcheck // Serve closes it; this is for the returns before
	authService := auth.NewService(pool, auth.Config{DevLogin: cfg.devLogin, SessionTtl: cfg.sessionTtl, PublicUrl: cfg.publicUrl, Oidc: cfg.oidc})
	if err := announceSetup(ctx, authService, cfg.publicUrl, os.Stderr, cfg.logJson); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	// The queue gets a context the signal does not cancel: running jobs
	// finish their webhook call and record it, and Stop below waits for them.
	if err := queue.Start(context.WithoutCancel(ctx)); err != nil {
		return err
	}
	go sweepSessions(ctx, authService)

	mux := http.NewServeMux()
	mux.Handle("/mcp", http.MaxBytesHandler(kernel.Handler(), maxMcpBytes))
	// The same agent contract as JSON over HTTP, for an agent that does not
	// speak MCP.
	agentPath, agentHandler := kernel.AgentHandler()
	mux.Handle(agentPath, http.MaxBytesHandler(agentHandler, maxMcpBytes))
	mux.Handle("GET /.well-known/pgmandate-keys", keysHandler(signer, previous))
	api.New(kernel, authService).Mount(mux)
	// The metrics are on an address of their own, never here: not the web
	// app either, which would answer a scraper with a page and 200.
	mux.HandleFunc("/metrics", http.NotFound)
	mux.Handle("/", web.Handler())
	if cfg.metricsAddr != "" {
		metricsListener, err := listenMetrics(cfg.metricsAddr)
		if err != nil {
			return err
		}
		go func() {
			if err := serveMetrics(ctx, metricsListener, pool, cfg.metricsTenants); err != nil {
				slog.ErrorContext(ctx, "the metrics are not served", "error", err)
			}
		}()
	}
	// Healthy means the database answers: without it nothing is decided,
	// so a load balancer should send no one here.
	// Also at /health: Cloud Run reserves some paths that end in z.
	health := func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := pool.Ping(ctx); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}
	mux.HandleFunc("/healthz", health)
	mux.HandleFunc("/health", health)
	server := &http.Server{
		Addr: cfg.httpAddr, Handler: frontDoor(mux, cfg),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 90 * time.Second, IdleTimeout: 2 * time.Minute,
	}
	// Requests get a context that is cancelled a moment after shutdown
	// starts: ordinary calls finish, and an agent's long wait ends at once
	// rather than holding the shutdown or dying under a closed pool.
	requests, endRequests := context.WithCancel(context.WithoutCancel(ctx))
	defer endRequests()
	server.BaseContext = func(net.Listener) context.Context { return requests }
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		requestsWait, httpWait, queueWait := shutdownWaits(cfg)
		time.AfterFunc(requestsWait, endRequests)
		httpCtx, cancelHttp := context.WithTimeout(context.WithoutCancel(ctx), httpWait)
		defer cancelHttp()
		_ = server.Shutdown(httpCtx)
		queueCtx, cancelQueue := context.WithTimeout(context.WithoutCancel(ctx), queueWait)
		defer cancelQueue()
		if err := queue.Stop(queueCtx); err != nil {
			slog.Error("the job queue did not stop cleanly", "error", err)
		}
	}()
	slog.Info("pgmandate serving", "version", version.String(), "ui", cfg.publicUrl, "mcp", cfg.publicUrl+"/mcp", "devLogin", cfg.devLogin, "oidc", cfg.oidc != nil,
		"privateConnectors", cfg.allowPrivate)
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		// The jobs are running: stop them, and wait, before the pool closes.
		stop()
		<-done
		return err
	}
	// Serve returns as soon as shutdown begins; wait for it, and
	// for the jobs, before the pool closes.
	<-done
	return nil
}

// maxMcpBytes bounds a request from an agent.
const maxMcpBytes = 1 << 20

// announceSetup writes the setup link, while nobody has set pgmandate up:
// the way in for the first owner when there is no sign-in provider. Each
// start makes a new one and voids the last.
func announceSetup(ctx context.Context, authService *auth.Service, publicUrl string, out io.Writer, asJson bool) error {
	token, made, err := authService.NewSetupLink(ctx)
	if err != nil || !made {
		return err
	}
	link := strings.TrimSuffix(publicUrl, "/") + auth.PathSetup + "#" + token
	minutes := int(auth.SetupLinkLifetime / time.Minute)
	if asJson {
		// One entry, as cloud logging reads it, with the link in it: the
		// banner's lines would arrive as separate entries with no severity.
		slog.New(jsonLogs(out, slog.LevelInfo)).Warn("pgmandate is not set up yet; open the setup link to make the first tenant and its owner",
			"validMinutes", minutes, "link", link)
		return nil
	}
	slog.Info("pgmandate is not set up yet; open the setup link to make the first tenant and its owner", "validMinutes", minutes)
	fmt.Fprintf(out, "\n  Set up pgmandate, within %d minutes:\n  %s\n\n", minutes, link)
	return nil
}

// frontDoor is what every request passes before the mux: the hardening,
// and the limit on failed sign-ins and token checks per client address, in
// this instance's memory.
func frontDoor(mux http.Handler, cfg config) http.Handler {
	limiter := authlimit.New(authlimit.Options{Header: cfg.clientIpHeader, Hops: cfg.clientIpHops, SessionCookie: auth.CookieName, FlowCookie: auth.FlowCookieName})
	return harden(limiter.Handler(mux), cfg)
}

// harden adds the headers every response carries and, when dev login is
// on, refuses requests that did not ask for this machine by name: a page
// elsewhere cannot then reach the dev login by rebinding its own name to
// 127.0.0.1.
func harden(next http.Handler, cfg config) http.Handler {
	secure := strings.HasPrefix(cfg.publicUrl, "https://")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cfg.devLogin && !loopbackHost(r.Host) {
			http.Error(w, "dev login is on: this server answers only to localhost", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; frame-ancestors 'none'")
		if secure {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

// loopbackHost says whether a Host header names this machine.
func loopbackHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// sweepSessions removes expired sessions once an hour.
func sweepSessions(ctx context.Context, authService *auth.Service) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		if _, err := authService.DeleteExpired(ctx); err != nil && ctx.Err() == nil {
			slog.Error("removing expired sessions failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// receiver runs the reference receiver locally and prints each delivery it
// accepts: somewhere for a webhook action to land while you try things out.
func receiver(ctx context.Context, cfg config, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("receiver", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	addr := flags.String("addr", cfg.receiverAddr, "address to listen on")
	tenant := flags.String("tenant", "", "the tenant whose deliveries it accepts")
	audiences := flags.String("audience", "", "comma separated audiences of the actions that point here")
	keyList := flags.String("keys", "", "comma separated public keys to trust, in standard base64")
	keysUrl := flags.String("keys-url", strings.TrimSuffix(cfg.publicUrl, "/")+"/.well-known/pgmandate-keys", "where to fetch the published keys")
	brief := flags.Bool("brief", false, "print one line per delivery instead of its body")
	if err := flags.Parse(args); err != nil {
		return helpOr(err, "receiver", flags, out)
	}
	tenantId, err := uuid.Parse(*tenant)
	if err != nil || len(splitList(*audiences)) == 0 {
		return errors.New("receiver needs -tenant and -audience: the tenant id and the audiences of the actions that point here")
	}
	keys, err := receiverKeys(ctx, *keyList, *keysUrl)
	if err != nil {
		return err
	}
	r := webhook.NewReceiver(keys)
	if *keyList == "" {
		// Keys fetched from the server are fetched again on a key id the
		// receiver does not know, as after a rotation, and once they are
		// five minutes old, so that a dropped key is no longer trusted.
		r.Refresh = func(ctx context.Context) (sign.KeySet, error) { return sign.Fetch(ctx, nil, *keysUrl) }
	}
	for _, audience := range splitList(*audiences) {
		r.Trust(audience, tenantId)
	}
	r.OnReceive = func(received webhook.Received) {
		if *brief {
			fmt.Fprint(out, summarizeDelivery(received))
			return
		}
		fmt.Fprint(out, describeDelivery(received))
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	server := &http.Server{Addr: *addr, Handler: r, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		_ = server.Shutdown(context.WithoutCancel(ctx))
	}()
	if *brief {
		fmt.Fprintf(out, "receiver listening on http://%s/\n", *addr)
	} else {
		fmt.Fprintf(out, "receiver listening on http://%s/ (signature, audience and tenant checked; each delivery done once)\n", *addr)
	}
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// receiverKeys are the keys named, or else the set the server publishes.
func receiverKeys(ctx context.Context, list, url string) (sign.KeySet, error) {
	if list != "" {
		var keys []ed25519.PublicKey
		for _, text := range splitList(list) {
			key, err := sign.ParsePublicKey(text)
			if err != nil {
				return nil, fmt.Errorf("-keys: %w", err)
			}
			keys = append(keys, key)
		}
		return sign.NewKeySet(keys...), nil
	}
	keys, err := sign.Fetch(ctx, nil, url)
	if err != nil {
		return nil, fmt.Errorf("%w (is the server running? or give -keys)", err)
	}
	return keys, nil
}

// modeText says what an agent's mode means.
func modeText(a agents.Agent) string {
	switch {
	case a.Mode == agents.ModeLive:
		return "live: what it proposes is carried out once allowed"
	case a.OnlyProposes:
		return "in dry run, only proposing: what it proposes is recorded and never carried out, and it is told to do nothing more"
	}
	return "in dry run: what it proposes is recorded and never carried out, while it acts with its own credential"
}

// summarizeDelivery is the receiver's one line for a delivery, under -brief.
func summarizeDelivery(received webhook.Received) string {
	p := received.Payload
	return fmt.Sprintf("%s  %s %q, %s: signature checked, done\n",
		received.At.Format("15:04:05"), p.Proposal.Action, p.Proposal.Title, p.Decision.Status)
}

// describeDelivery is what the receiver prints for a delivery: a line to
// scan, and the body as it arrived, indented. The title and the payload are
// the agent's text, and a JSON encoder leaves bidi overrides, C1 controls
// and DEL raw, so both are escaped: the title is quoted, and in the body
// every rune that is not graphic is written \uXXXX, which is still the
// same JSON. A body that is not JSON is quoted. A control or bidi character
// is shown escaped and never reaches the terminal.
func describeDelivery(received webhook.Received) string {
	p := received.Payload
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %-9s %-18s %q\n", received.At.Format("15:04:05"), p.Decision.Status, p.Proposal.Action, p.Proposal.Title)
	fmt.Fprintf(&b, "          delivery %s  correlation %s\n", received.DeliveryId, p.CorrelationId)
	var body bytes.Buffer
	text := strconv.QuoteToGraphic(string(received.Body))
	if err := json.Indent(&body, received.Body, "          ", "  "); err == nil {
		text = escapeJSONText(bytes.TrimRight(body.Bytes(), " \t\r\n"))
	}
	fmt.Fprintf(&b, "          %s\n\n", text)
	return b.String()
}

// escapeJSONText writes every rune of indented JSON that is not graphic,
// other than the newlines json.Indent puts between values, as a \uXXXX
// escape. Such a rune can only stand inside a string there, where the
// escape means the same rune; a byte that is not UTF-8 becomes \ufffd, as
// an encoder would make it.
func escapeJSONText(data []byte) string {
	var b strings.Builder
	for len(data) > 0 {
		r, size := utf8.DecodeRune(data)
		data = data[size:]
		notUTF8 := r == utf8.RuneError && size == 1
		if r == '\n' || (!notUTF8 && unicode.IsGraphic(r)) {
			b.WriteRune(r)
			continue
		}
		if r1, r2 := utf16.EncodeRune(r); r1 != utf8.RuneError {
			fmt.Fprintf(&b, `\u%04x\u%04x`, r1, r2)
			continue
		}
		fmt.Fprintf(&b, `\u%04x`, r)
	}
	return b.String()
}

// proposeCommand proposes as an agent, over MCP, the way any MCP client
// does: for trying an action and a receiver without an LLM.
func proposeCommand(ctx context.Context, cfg config, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("propose", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	token := flags.String("token", os.Getenv("MANDATE_AGENT_TOKEN"), "the agent's token (mnd_...), or MANDATE_AGENT_TOKEN")
	endpoint := flags.String("url", strings.TrimSuffix(cfg.publicUrl, "/")+"/mcp", "the MCP address")
	action := flags.String("action", "", "the action key")
	title := flags.String("title", "", "a title for the person who may decide it")
	payload := flags.String("payload", "{}", "the payload, a JSON object")
	rationale := flags.String("rationale", "", "why: the account the person deciding reads")
	evidenceList := flags.String("evidence", "[]", `what was looked at, a JSON array of {"source", "ref", "summary"}`)
	runId := flags.String("run", "", "the run id; a new one when empty")
	key := flags.String("key", "", "the idempotency key; <run>:1 when empty. Send the same key to retry")
	brief := flags.Bool("brief", false, "print what happened in a few lines instead of the answer")
	asOf := flags.String("as-of", "", "for a dry run that replays a past case: its cutoff, in RFC 3339, the time the facts are checked as of")
	caseRef := flags.String("case", "", "the case it answers, such as ticket:48211: the same in every attempt at it, while -key changes")
	if err := flags.Parse(args); err != nil {
		return helpOr(err, "propose", flags, out)
	}
	if *token == "" || *action == "" || *title == "" || *rationale == "" {
		return errors.New("propose needs -token, -action, -title and -rationale")
	}
	var evidence []map[string]string
	if err := json.Unmarshal([]byte(*evidenceList), &evidence); err != nil {
		return errors.New(`-evidence must be a JSON array of {"source", "ref", "summary"}`)
	}
	if *runId == "" {
		*runId = "cli-" + uuid.NewString()[:8]
	}
	if *key == "" {
		*key = *runId + ":1"
	}
	// The client's name and version reach the log as the proposal's
	// provenance: this command line, at this release.
	client := sdk.NewClient(&sdk.Implementation{Name: "pgmandate-cli", Version: version.String()}, nil)
	session, err := client.Connect(ctx, &sdk.StreamableClientTransport{
		Endpoint: *endpoint, HTTPClient: &http.Client{Transport: bearer{*token}}, MaxRetries: -1,
	}, nil)
	if err != nil {
		return fmt.Errorf("connect to %s: %w", *endpoint, err)
	}
	defer session.Close() //nolint:errcheck
	// The payload goes as written, so its numbers keep every digit; the
	// other arguments are encoded as JSON strings.
	var object map[string]json.RawMessage
	if err := json.Unmarshal([]byte(*payload), &object); err != nil || object == nil {
		return errors.New("-payload must be a JSON object")
	}
	call := map[string]any{
		"action": *action, "title": *title, "run_id": *runId, "idempotency_key": *key, "rationale": *rationale, "evidence": evidence,
	}
	if *asOf != "" {
		call["as_of"] = *asOf
	}
	if *caseRef != "" {
		call["case_ref"] = *caseRef
	}
	fields, err := json.Marshal(call)
	if err != nil {
		return err
	}
	arguments := json.RawMessage(strings.TrimSuffix(string(fields), "}") + `,"payload":` + *payload + `}`)
	result, err := session.CallTool(ctx, &sdk.CallToolParams{Name: "propose", Arguments: arguments})
	if err != nil {
		return err
	}
	for _, content := range result.Content {
		if text, ok := content.(*sdk.TextContent); ok {
			if *brief && !result.IsError {
				fmt.Fprint(out, summarizeAnswer([]byte(text.Text)))
				continue
			}
			var pretty bytes.Buffer
			if json.Indent(&pretty, []byte(text.Text), "", "  ") == nil {
				fmt.Fprintln(out, pretty.String())
			} else {
				fmt.Fprintln(out, text.Text)
			}
		}
	}
	if !*brief || result.IsError {
		fmt.Fprintf(out, "run %s, key %s: send the same -run and -key to retry\n", *runId, *key)
	}
	if result.IsError {
		return errors.New("refused")
	}
	return nil
}

// summarizeAnswer is propose's answer in a few lines, under -brief: the
// proposal, what became of it, and the receiver's result when there is one.
func summarizeAnswer(answer []byte) string {
	var parsed struct {
		Repeat   bool `json:"repeat"`
		Proposal struct {
			ProposalId string          `json:"proposalId"`
			Action     string          `json:"action"`
			Risk       string          `json:"risk"`
			Status     string          `json:"status"`
			Outcome    string          `json:"outcome"`
			Result     json.RawMessage `json:"result"`
			Refusal    json.RawMessage `json:"refusal"`
		} `json:"proposal"`
	}
	if err := json.Unmarshal(answer, &parsed); err != nil || parsed.Proposal.ProposalId == "" {
		return string(answer) + "\n"
	}
	p := parsed.Proposal
	var b strings.Builder
	repeat := ""
	if parsed.Repeat {
		repeat = " (a repeat: the first proposal, as it stands now)"
	}
	fmt.Fprintf(&b, "proposal %s  %s, %s risk: %s%s\n", p.ProposalId[:min(8, len(p.ProposalId))], p.Action, p.Risk, p.Status, repeat)
	fmt.Fprintf(&b, "→ %s\n", p.Outcome)
	if len(p.Result) > 0 && string(p.Result) != "null" {
		fmt.Fprintf(&b, "  the receiver answered: %s\n", p.Result)
	}
	if len(p.Refusal) > 0 && string(p.Refusal) != "null" {
		fmt.Fprintf(&b, "  refused: %s\n", p.Refusal)
	}
	return b.String()
}

// admin runs a person's command against the database, scoped to the tenant
// and the person named with -as (or as the system where no person acts).
func admin(ctx context.Context, cfg config, command string, args []string, out io.Writer) error {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	tenant := flags.String("tenant", "", "tenant id")
	as := flags.String("as", "", "email of the person acting")
	name := flags.String("name", "", "name")
	owner := flags.String("owner", "", "owner email")
	ownerName := flags.String("owner-name", "", "owner name")
	email := flags.String("email", "", "email")
	role := flags.String("role", tenants.RoleReviewer, "owner or reviewer")
	agentId := flags.String("agent", "", "agent id; for grant, empty means every agent of the tenant")
	personId := flags.String("person", "", "person id")
	days := flags.Int("days", 90, "days")
	key := flags.String("key", "", "action key")
	description := flags.String("description", "", "action description")
	risk := flags.String("risk", mandates.RiskLow, "action risk")
	wait := flags.Duration("wait", actions.DefaultWaitLimit, "how long a proposal waits for a decision before it expires")
	deliverWithin := flags.Duration("deliver-within", actions.DefaultDeliverWithin, "how long after a decision its delivery may be carried out")
	mayExecute := flags.Bool("may-execute", false, "a mandate may let it run without a person")
	connector := flags.String("connector", actions.ConnectorWebhook, "webhook, builtin, or none: defined before it is connected")
	onlyProposes := flags.Bool("only-proposes", false, "for agent create and agent mode: in a dry run, the agent is told to do nothing more, as in an evaluation")
	url := flags.String("url", "", "webhook url")
	schemaText := flags.String("schema", "", "payload schema, JSON")
	schemaFile := flags.String("schema-file", "", "payload schema file")
	department := flags.String("department", "", "department label")
	condition := flags.String("condition", "", "a CEL condition on the payload that narrows the mandate")
	kind := flags.String("kind", "", "for notify: slack or discord")
	mode := flags.String("mode", "", "for agent create and agent mode: live or dry_run")
	perMinute := flags.Int("per-minute", 30, "for agent limits: proposals a minute")
	perHour := flags.Int("per-hour", 300, "for agent limits: proposals an hour")
	doneFlag := flags.String("done", "", "for settle: true if the receiver did it, false if not")
	actionList := flags.String("actions", "", "comma separated action patterns")
	var headTexts []string
	flags.Func("head", "for verify: a head kept earlier, seq:hash, that the chain must still hold", collect(&headTexts))
	reason := flags.String("reason", "", "for reject and verdict: why, one of "+strings.Join(proposals.Reasons, ", "))
	verdictFlag := flags.String("verdict", "", "for verdict: approve, edit or reject")
	fieldsText := flags.String("fields", "", "for action define: the fields a reviewer is shown, as JSON; left out, they are kept")
	factsSchemaText := flags.String("facts-schema", "", "for action define: the schema of the facts a checker answers with, JSON; left out, it is kept")
	factsSchemaFile := flags.String("facts-schema-file", "", "for action define: the facts schema from a file")
	checkUrl := flags.String("check-url", "", "for action define: where checks for facts go, independent of the connector; left out, it is kept, and empty removes it")
	factKeysText := flags.String("fact-keys", "", "for action define: the checker's Ed25519 public keys, standard base64, comma separated; left out, they are kept")
	factPairsText := flags.String("fact-pairs", "", "for action define: payload fields paired with facts, claim=fact, comma separated, such as amount=amount_paid; left out, they are kept")
	factsValidFor := flags.Duration("facts-valid-for", 0, "for action define: how long facts hold for a mandate, 1m to 24h; left out, kept, or 15m")
	factsOnly := flags.Bool("facts-only", false, "for action define: conditions of mandates covering it read facts, the action and -claim-fields only; left out, kept")
	claimFieldsText := flags.String("claim-fields", "", "for action define: with -facts-only, the payload fields a condition may still read, comma separated; left out, kept")
	factsFromRecord := flags.Bool("facts-from-record", false, "for action define: a live proposal is allowed only on facts from the system of record; left out, kept")
	checkWithin := flags.Duration("check-within", 0, "for action define: how long a check may take, retries included, 15s to 1h and no longer than facts hold; left out, kept, or 5m")
	dryRuns := flags.Bool("dry-runs", false, "for export: also the dry runs a mandate would have allowed or a person gave a verdict on")
	allDryRuns := flags.Bool("all-dry-runs", false, "for export: every dry run, whatever became of it, with its verdict when it has one")
	withAccount := flags.Bool("with-account", false, "for export: the agent's rationale and evidence too")
	withSignatures := flags.Bool("with-signatures", false, "for export: the bytes each checker signed, and its signature, so the facts verify without pgmandate")
	noActions := flags.Bool("no-actions", false, "for proposals: the records of no action instead; for export: the records of no action among the dry runs")
	caseRef := flags.String("case", "", "for proposals: only what was made for this case, as the agent named it")
	expectedAction := flags.String("expected-action", "", "for verdict: with -verdict reject of a record of no action, the action that should have been proposed")
	verdictPayload := flags.String("payload", "", "for verdict: with -verdict edit, the payload you would have approved, as JSON")
	sinceText := flags.String("since", "", "for try: only proposals made from this day (2006-01-02, UTC) or time (RFC 3339)")
	untilText := flags.String("until", "", "for try: only proposals made before this day or time")
	everyAttempt := flags.Bool("every-attempt", false, "for try: judge every proposal, an earlier attempt at a case too")
	maxRisk := flags.String("max-risk", mandates.RiskLow, "low or medium")
	budget := flags.Int64("budget", 0, "executions a mandate may allow per month")
	policy := flags.String("policy", "", "policy reference")
	mandateId := flags.String("mandate", "", "mandate id")
	proposalId := flags.String("proposal", "", "proposal id")
	note := flags.String("note", "", "decision note")
	confirm := flags.Bool("confirm", false, "confirm a high risk approval")
	status := flags.String("status", "", "proposal status")
	subject := flags.String("subject", "", "subject id")
	limit := flags.Int("limit", 50, "limit")
	all := flags.Bool("all", false, "include ended")
	jsonOut := flags.Bool("json", false, "for actions, explain, tenant create, agent create, agent token, sign-in-link and try: print JSON, one object a line")
	keyField := flags.String("key-field", "", "for action define: the payload field that says whom or what a proposal is for, such as customer_id; left out, it is kept, and empty removes it and the cap")
	perKeyFlag := flags.String("per-key", "", "for action define: the cap per key, a count and a window such as 1/90d; left out, it is kept, and empty removes it")
	var atMostTexts []string
	flags.Func("at-most", "for grant and try: at most so many executions within a rolling window, such as 20/1h; up to three, repeated or comma separated", collect(&atMostTexts))
	anyway := flags.Bool("anyway", false, "for grant: grant even when it would not allow what it seems to; never past an example")
	examplesFile := flags.String("examples", "", "for grant: a file of examples the mandate carries, a YAML or JSON list")
	setFile := flags.String("f", "", "for examples: a file of examples to set on the mandate, a YAML or JSON list; [] removes them")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return helpOr(err, command, flags, out)
		}
		return fmt.Errorf("%s: %w\n%s", command, err, usage)
	}
	if len(headTexts) > 0 && command != "verify" {
		return fmt.Errorf("%s: -head is for verify and verify-export", command)
	}
	heads, err := parseHeads(headTexts)
	if err != nil {
		return fmt.Errorf("%s: %w", command, err)
	}
	// A flag a command does not read is refused, not ignored: a dismissal
	// given a verdict would lose it for good.
	given := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { given[f.Name] = true })
	// In a fixed order, so the same command line always gets the same answer.
	for _, only := range []struct {
		flag     string
		commands []string
	}{
		{"reason", []string{"reject", "verdict"}}, {"verdict", []string{"verdict"}}, {"fields", []string{"action define"}}, {"dry-runs", []string{"export"}}, {"all-dry-runs", []string{"export"}}, {"with-account", []string{"export"}},
		{"facts-schema", []string{"action define"}}, {"facts-schema-file", []string{"action define"}}, {"check-url", []string{"action define"}}, {"fact-keys", []string{"action define"}},
		{"fact-pairs", []string{"action define"}}, {"facts-valid-for", []string{"action define"}}, {"check-within", []string{"action define"}}, {"with-signatures", []string{"export"}},
		{"facts-only", []string{"action define"}}, {"claim-fields", []string{"action define"}}, {"facts-from-record", []string{"action define"}},
		{"payload", []string{"verdict"}}, {"expected-action", []string{"verdict"}}, {"no-actions", []string{"proposals", "export"}}, {"case", []string{"proposals"}},
		{"only-proposes", []string{"agent create", "agent mode"}},
		{"since", []string{"try"}}, {"until", []string{"try"}}, {"every-attempt", []string{"try"}}, {"policy", []string{"grant"}}, {"anyway", []string{"grant"}},
		{"json", []string{"actions", "explain", "tenant create", "agent create", "agent token", "sign-in-link", "try"}},
		{"key-field", []string{"action define"}}, {"per-key", []string{"action define"}}, {"at-most", []string{"grant", "try"}},
		{"examples", []string{"grant"}}, {"f", []string{"examples"}},
	} {
		if given[only.flag] && !slices.Contains(only.commands, command) {
			return fmt.Errorf("%s: -%s is for %s", command, only.flag, listed(only.commands))
		}
	}
	// Read before anything is opened or written: a window that does not
	// read is the caller's mistake, whatever the database holds.
	atMost, err := parseAtMost(atMostTexts)
	if err != nil {
		return fmt.Errorf("%s: -at-most: %w", command, err)
	}
	// So is a file of examples that does not read.
	var examples []mandates.Example
	switch {
	case given["examples"]:
		if examples, err = setup.ReadExamples(*examplesFile); err != nil {
			return fmt.Errorf("%s: -examples: %w", command, err)
		}
	case given["f"]:
		if examples, err = setup.ReadExamples(*setFile); err != nil {
			return fmt.Errorf("%s: -f: %w", command, err)
		}
	}

	pool, err := openApp(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	queue := jobs.NewQueue(pool)
	kernel := newKernel(pool, queue, cfg.allowPrivate, cfg.publicUrl, nil)
	if err := queue.Init(1); err != nil {
		return err
	}

	if command == "tenant create" {
		if *name == "" || *owner == "" || *ownerName == "" {
			return errors.New("tenant create needs -name, -owner and -owner-name")
		}
		t, p, err := kernel.Tenants.CreateWithOwner(ctx, *name, *owner, *ownerName)
		if err != nil {
			return err
		}
		if *jsonOut {
			return printJson(out, tenantCreatedJson{TenantId: t.Id, Name: t.Name, OwnerId: p.Id, OwnerEmail: p.Email})
		}
		fmt.Fprintf(out, "tenant %s (%s)\nowner  %s (%s)\n", t.Id, t.Name, p.Id, p.Email)
		return nil
	}

	tenantId, err := uuid.Parse(*tenant)
	switch {
	case *tenant == "" && *as != "":
		// The one tenant the person belongs to, as signing in finds it.
		if tenantId, err = tenantOf(ctx, pool, *as); err != nil {
			return err
		}
	case err != nil:
		return errors.New("-tenant must be a tenant id; left out, -as finds the one tenant that person belongs to")
	}
	scoped := actor.AsSystem(ctx, tenantId)
	if *as != "" {
		person, err := kernel.Tenants.FindPerson(scoped, *as)
		if err != nil {
			return err
		}
		scoped = actor.AsPerson(ctx, tenantId, person.Id)
	}

	switch command {
	case "sign-in-link":
		person, err := kernel.Tenants.FindPerson(actor.AsSystem(ctx, tenantId), *email)
		if err != nil {
			return err
		}
		token, err := auth.NewService(pool, auth.Config{PublicUrl: cfg.publicUrl}).NewPersonLink(actor.AsSystem(ctx, tenantId), person.Id)
		if err != nil {
			return err
		}
		link := strings.TrimSuffix(cfg.publicUrl, "/") + auth.PathSignIn + "#" + token
		if *jsonOut {
			return printJson(out, signInLinkJson{Email: person.Email, Link: link, ExpiresInSeconds: int64(auth.PersonLinkLifetime / time.Second)})
		}
		fmt.Fprintf(out, "Sign in as %s, once, within %d minutes:\n%s\n", person.Email, int(auth.PersonLinkLifetime/time.Minute), link)
	case "person add":
		p, err := kernel.Tenants.AddPerson(scoped, *email, *name, *role)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "person %s (%s, %s)\n", p.Id, p.Email, p.Role)
	case "person remove":
		id, err := uuid.Parse(*personId)
		if err != nil {
			return errors.New("-person must be a person id")
		}
		if err := kernel.Tenants.RemovePerson(scoped, id); err != nil {
			return err
		}
		fmt.Fprintln(out, "removed")
	case "people":
		list, err := kernel.Tenants.ListPersons(scoped)
		if err != nil {
			return err
		}
		for _, p := range list {
			state := ""
			if p.RemovedAt != nil {
				state = " (removed)"
			}
			fmt.Fprintf(out, "person %s  %-8s %s <%s>%s\n", p.Id, p.Role, p.Name, p.Email, state)
		}
	case "redeliver":
		id, err := uuid.Parse(*proposalId)
		if err != nil {
			return errors.New("-proposal must be a proposal id")
		}
		d, err := kernel.Deliveries.SendAgain(scoped, id)
		if err != nil {
			return err
		}
		printDelivery(out, d)
	case "settle":
		id, err := uuid.Parse(*proposalId)
		if err != nil {
			return errors.New("-proposal must be a proposal id")
		}
		if *doneFlag != "true" && *doneFlag != "false" {
			return errors.New("-done must be true or false: whether the receiver did it")
		}
		d, err := kernel.Deliveries.Settle(scoped, id, *doneFlag == "true")
		if err != nil {
			return err
		}
		printDelivery(out, d)
	case "agent create":
		// Checked first: an agent created without a token is left behind.
		if *days < 1 || *days > agents.MaxTokenDays {
			return fmt.Errorf("-days is 1 to %d: how long the agent's token is valid", agents.MaxTokenDays)
		}
		a, err := kernel.Agents.CreateWith(scoped, agents.NewAgent{Name: *name, Department: *department, Mode: *mode, OnlyProposes: *onlyProposes})
		if err != nil {
			return err
		}
		issued, secret, err := kernel.Agents.IssueToken(scoped, a.Id, *days)
		if err != nil {
			return err
		}
		if *jsonOut {
			return printJson(out, agentCreatedJson{
				AgentId: a.Id, Name: a.Name, Mode: a.Mode, OnlyProposes: a.OnlyProposes,
				Token: secret, ExpiresAt: issued.ExpiresAt.UTC(), McpUrl: strings.TrimSuffix(cfg.publicUrl, "/") + "/mcp",
			})
		}
		fmt.Fprintf(out, "agent %s (%s), %s\ntoken %s\n\nThe token is shown once. Give it to the agent as a bearer token for %s/mcp.\n", a.Id, a.Name, modeText(a), secret, strings.TrimSuffix(cfg.publicUrl, "/"))
	case "agent token":
		// By id, or by name among the agents not revoked: a setup file
		// knows an agent by its name (docs/design-apply-file.md).
		if *days < 1 || *days > agents.MaxTokenDays {
			return fmt.Errorf("-days is 1 to %d: how long the agent's token is valid", agents.MaxTokenDays)
		}
		id, err := uuid.Parse(*agentId)
		if err != nil {
			all, err := kernel.Agents.List(scoped)
			if err != nil {
				return err
			}
			var named []agents.Agent
			for _, a := range all {
				if a.Name == *agentId && a.RevokedAt == nil {
					named = append(named, a)
				}
			}
			switch {
			case *agentId == "":
				return errors.New("agent token needs -agent, the agent's id or its name")
			case len(named) == 0:
				return fmt.Errorf("no agent named %q that is not revoked", *agentId)
			case len(named) > 1:
				return fmt.Errorf("%d agents are named %q: give the id of one", len(named), *agentId)
			}
			id = named[0].Id
		}
		issued, secret, err := kernel.Agents.IssueToken(scoped, id, *days)
		if err != nil {
			return err
		}
		if *jsonOut {
			return printJson(out, agentTokenJson{AgentId: id, Token: secret, ExpiresAt: issued.ExpiresAt.UTC(), McpUrl: strings.TrimSuffix(cfg.publicUrl, "/") + "/mcp"})
		}
		fmt.Fprintf(out, "token %s\n\nThe token is shown once. Give it to the agent as a bearer token for %s/mcp.\n", secret, strings.TrimSuffix(cfg.publicUrl, "/"))
	case "agent mode":
		id, err := uuid.Parse(*agentId)
		if err != nil {
			return errors.New("-agent must be an agent id")
		}
		var only *bool
		if given["only-proposes"] {
			only = onlyProposes
		}
		a, err := kernel.Agents.SetModeWith(scoped, id, *mode, only)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "agent %s, %s\n", a.Id, modeText(a))
	case "agent revoke":
		id, err := uuid.Parse(*agentId)
		if err != nil {
			return errors.New("-agent must be an agent id")
		}
		if err := kernel.Agents.Revoke(scoped, id); err != nil {
			return err
		}
		fmt.Fprintln(out, "revoked")
	case "action define":
		input := actions.Input{Key: *key, Description: *description, Risk: *risk, WaitLimit: *wait, DeliverWithin: *deliverWithin, MayExecute: *mayExecute,
			Connector: *connector, Url: *url, Department: *department}
		if *schemaFile != "" {
			raw, err := os.ReadFile(*schemaFile) //nolint:gosec // a file the operator names on the command line
			if err != nil {
				return err
			}
			input.Schema = raw
		} else if *schemaText != "" {
			input.Schema = []byte(*schemaText)
		}
		// On the command line, defining an action again changes only what
		// it names: every setting left out keeps what the action has, so a
		// new description never turns delegation off. A new action takes
		// the defaults.
		existing, err := kernel.Actions.Get(scoped, *key)
		if err != nil && fault.CodeOf(err) != fault.NotFound {
			return err
		}
		// The action as it was, removed or not: what was carried out for a
		// key is counted by the action's key, whatever became of its
		// definition between.
		before, had := existing, err == nil
		// A removed action defined again is a new one: it keeps nothing of
		// what it was, delegation least of all.
		if err == nil && existing.RemovedAt != nil {
			existing, err = actions.Action{}, fault.New(fault.NotFound, "removed")
		}
		keptDelegation := err == nil && !given["may-execute"] && existing.MayExecute
		if err == nil {
			keepUnless(given, "description", &input.Description, existing.Description)
			keepUnless(given, "risk", &input.Risk, existing.Risk)
			keepUnless(given, "wait", &input.WaitLimit, existing.WaitLimit)
			keepUnless(given, "deliver-within", &input.DeliverWithin, existing.DeliverWithin)
			keepUnless(given, "may-execute", &input.MayExecute, existing.MayExecute)
			keepUnless(given, "connector", &input.Connector, existing.ConnectorKind)
			keepUnless(given, "url", &input.Url, existing.ConnectorUrl)
			keepUnless(given, "department", &input.Department, existing.Department)
			if !given["schema"] && !given["schema-file"] {
				input.Schema = existing.Schema
			}
			// A setting given wins over one kept that it rules out: a
			// connector other than a webhook has no address, and a high
			// risk action defined as data is never delegated.
			if given["connector"] && input.Connector != actions.ConnectorWebhook && !given["url"] {
				input.Url = ""
			}
			if given["risk"] && input.Risk == mandates.RiskHigh && input.Connector != actions.ConnectorBuiltin && !given["may-execute"] {
				input.MayExecute = false
			}
		}
		input.FactsSchema, input.CheckUrl, input.FactPairs = existing.FactsSchema, existing.CheckUrl, existing.FactPairs
		input.FactsValidFor, input.CheckWithin = existing.FactsValidFor, existing.CheckWithin
		input.FactsOnly, input.ClaimFields, input.FactsFromRecord = existing.FactsOnly, existing.ClaimFields, existing.FactsFromRecord
		if given["facts-only"] {
			input.FactsOnly = *factsOnly
			if !*factsOnly && !given["claim-fields"] {
				input.ClaimFields = nil
			}
		}
		if given["claim-fields"] {
			input.ClaimFields = nil
			for _, c := range strings.Split(*claimFieldsText, ",") {
				if c = strings.TrimSpace(c); c != "" {
					input.ClaimFields = append(input.ClaimFields, c)
				}
			}
		}
		if given["facts-from-record"] {
			input.FactsFromRecord = *factsFromRecord
		}
		for _, k := range existing.FactKeys {
			input.FactKeys = append(input.FactKeys, k.Public)
		}
		if err := factsFlags(&input, given, *factsSchemaText, *factsSchemaFile, *checkUrl, *factKeysText, *factPairsText, *factsValidFor, *checkWithin); err != nil {
			return err
		}
		// The key field and the cap are kept as the rest is. A key field
		// taken away takes a kept cap with it: there is nothing left to
		// count per.
		input.KeyField, input.PerKey = existing.KeyField, existing.PerKey
		if given["key-field"] {
			input.KeyField = *keyField
			if *keyField == "" && !given["per-key"] {
				input.PerKey = nil
			}
		}
		if given["per-key"] {
			input.PerKey = nil
			if *perKeyFlag != "" {
				perKey, err := mandates.ParseAtMost(*perKeyFlag)
				if err != nil {
					return fmt.Errorf("-per-key: %w", err)
				}
				input.PerKey = &perKey
			}
		}
		if !given["fields"] {
			input.Fields = existing.Fields
		} else {
			decoder := json.NewDecoder(strings.NewReader(*fieldsText))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&input.Fields); err != nil {
				return fmt.Errorf("-fields is a JSON list of {\"path\", \"label\", \"link\"}: %w", err)
			}
		}
		defined, err := kernel.Actions.Define(scoped, input)
		if err != nil {
			return err
		}
		printAction(out, defined)
		if keptDelegation && defined.MayExecute {
			// A left-out -may-execute used to turn delegation off; a script
			// that relied on it is told.
			fmt.Fprintln(out, "note: it still may run without a person under a mandate, kept from before; -may-execute=false turns that off")
		}
		for _, note := range defined.KeyNotes() {
			fmt.Fprintf(out, "note: %s\n", note)
		}
		if had {
			for _, note := range actions.KeyChangeNotes(before, defined) {
				fmt.Fprintf(out, "note: %s\n", note)
			}
		}
		// Made stricter, it is defined all the same, and says which
		// mandates now carry an example that no longer holds.
		notHoldingNow, err := kernel.ExamplesNoLongerHolding(scoped, defined.Key)
		if err != nil {
			fmt.Fprintf(out, "note: defined; the examples over it could not be judged now: %v\n", err)
		}
		for _, note := range notHoldingNow {
			fmt.Fprintf(out, "note: %s\n", oneLine(note))
		}
		if defined.ConnectorAudience != "" {
			fmt.Fprintf(out, "audience %s\n\nConfigure the receiver with this audience and the tenant id: it accepts nothing else. It verifies every delivery with the keys at %s/.well-known/pgmandate-keys.\n",
				defined.ConnectorAudience, strings.TrimSuffix(cfg.publicUrl, "/"))
			// The stand-in's line, filled in, as for the checker below.
			fmt.Fprintf(out, "\nTo try it before your system receives, a stand-in prints what it is sent (one receiver takes several audiences, comma separated):\n  pgmandate receiver -tenant %s -audience %s\n",
				tenantId, defined.ConnectorAudience)
		}
		if defined.CheckAudience != "" {
			fmt.Fprintf(out, "check audience %s\n\nConfigure the checker with this audience and the tenant id: it answers nothing else. It verifies every check with the keys at %s/.well-known/pgmandate-keys, and signs its facts with the key you gave.\n",
				defined.CheckAudience, strings.TrimSuffix(cfg.publicUrl, "/"))
			// The stand-in's line, filled in: the audience is known only now.
			fmt.Fprintf(out, "\nTo try it before a checker exists, a stand-in answers from a file of records. It signs with the key pgmandate checker key made, which must be the key this action was given:\n  pgmandate checker -tenant %s -audience %s -facts facts.json\n",
				tenantId, defined.CheckAudience)
		}
		if os.Getenv("MANDATE_PUBLIC_URL") == "" && (defined.ConnectorAudience != "" || defined.CheckAudience != "") {
			// The keys are the server's: this command knows its address only
			// when told.
			fmt.Fprintf(out, "\nThe keys address assumes the server is at %s. If it is not, set MANDATE_PUBLIC_URL to its address in this shell.\n", strings.TrimSuffix(cfg.publicUrl, "/"))
		}
	case "agent limits":
		id, err := uuid.Parse(*agentId)
		if err != nil {
			return errors.New("-agent must be an agent id")
		}
		a, err := kernel.Agents.SetLimits(scoped, id, *perMinute, *perHour)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "agent %s may make %d proposals a minute and %d an hour\n", a.Id, a.MaxPerMinute, a.MaxPerHour)
	case "notify set":
		// The address is a secret: read from standard input when -url is
		// not given, so it stays out of the shell's history and ps.
		address := *url
		if address == "" {
			line, err := bufio.NewReader(stdin).ReadString('\n')
			if err != nil && line == "" {
				return errors.New("give the incoming webhook's address on standard input, or with -url")
			}
			address = strings.TrimSpace(line)
		}
		n, err := kernel.Notifications.Set(scoped, *kind, address)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "notifications go to a %s channel (notifier %s)\n", n.Kind, n.Id)
	case "notify test":
		if err := kernel.Notifications.SendTest(scoped); err != nil {
			return err
		}
		fmt.Fprintln(out, "a test message was sent")
	case "notify remove":
		if err := kernel.Notifications.Remove(scoped); err != nil {
			return err
		}
		fmt.Fprintln(out, "notifications are off")
	case "action remove":
		if err := kernel.Actions.Remove(scoped, *key); err != nil {
			return err
		}
		fmt.Fprintln(out, "removed")
	case "actions":
		list, err := kernel.Actions.List(scoped, *all)
		if err != nil {
			return err
		}
		for _, e := range list {
			if *jsonOut {
				if err := json.NewEncoder(out).Encode(actionJson(e)); err != nil {
					return err
				}
				continue
			}
			printAction(out, e)
		}
	case "explain":
		var only *uuid.UUID
		if *agentId != "" {
			id, err := uuid.Parse(*agentId)
			if err != nil {
				return errors.New("-agent must be an agent id")
			}
			only = &id
		}
		explained, err := kernel.Explain(scoped, only)
		if err != nil {
			return err
		}
		// Each action's key field and cap, from its definition: an action
		// that exists only in code has neither.
		for _, e := range explained {
			if *jsonOut {
				if err := json.NewEncoder(out).Encode(explainedJson(e)); err != nil {
					return err
				}
				continue
			}
			printExplained(out, e)
		}
	case "grant":
		input := mandates.Input{
			Actions: splitList(*actionList), MaxRisk: *maxRisk, BudgetCount: *budget, PolicyRef: *policy, Days: *days, Department: *department, Condition: *condition,
			AtMost: atMost,
		}
		if *agentId != "" {
			id, err := uuid.Parse(*agentId)
			if err != nil {
				return errors.New("-agent must be an agent id")
			}
			input.AgentId = &id
		}
		input.Examples = examples
		if len(examples) > 0 {
			// The grant's own refusals first, then the examples, each on a
			// line of its own: one that does not hold refuses the grant,
			// whatever -anyway says.
			if err := kernel.Mandates.Validate(scoped, input); err != nil {
				return err
			}
			results, err := kernel.CheckExamples(scoped, draftOf(input), examples)
			if err != nil {
				return err
			}
			if notHolding(out, results) {
				return errors.New("grant: nothing was granted. Change the condition or the example: -anyway does not grant past an example")
			}
		}
		m, notes, err := kernel.GrantChecked(scoped, input, *anyway)
		if err != nil {
			return err
		}
		// Just granted: it has allowed nothing yet, in the month or in any
		// of its windows.
		printMandate(out, m, 0, make([]int64, len(m.AtMost)))
		judged, err := kernel.JudgeExamples(scoped, []mandates.Mandate{m})
		if err != nil {
			fmt.Fprintf(out, "note: granted; its examples could not be judged again now: %v\n", err)
		}
		printExampleMarks(out, judged[m.Id])
		for _, note := range notes {
			fmt.Fprintf(out, "note: %s\n", note)
		}
	case "try":
		if given["days"] || given["department"] {
			return errors.New("try: a draft has no -days or -department; they decide nothing")
		}
		if *limit < 0 {
			return errors.New("try: -limit is how many of each list to print, 0 or more")
		}
		draft := mandates.Draft{Actions: splitList(*actionList), MaxRisk: *maxRisk, BudgetCount: *budget, Condition: *condition, AtMost: atMost}
		if *agentId != "" {
			id, err := uuid.Parse(*agentId)
			if err != nil {
				return errors.New("-agent must be an agent id")
			}
			draft.AgentId = &id
		}
		window := pgmandate.TryWindow{EveryAttempt: *everyAttempt}
		if window.Since, err = parseWhen(*sinceText, "-since"); err != nil {
			return err
		}
		if window.Until, err = parseWhen(*untilText, "-until"); err != nil {
			return err
		}
		result, err := kernel.TryMandate(scoped, draft, window)
		if err != nil {
			return err
		}
		if *jsonOut {
			return printJson(out, tryJson(result, *limit))
		}
		printTry(out, result, *limit, *everyAttempt)
	case "revoke":
		id, err := uuid.Parse(*mandateId)
		if err != nil {
			return errors.New("-mandate must be a mandate id")
		}
		if err := kernel.Mandates.Revoke(scoped, id); err != nil {
			return err
		}
		fmt.Fprintln(out, "revoked")
	case "mandates":
		list, err := kernel.Mandates.List(scoped, *all)
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, 0, len(list))
		for _, m := range list {
			ids = append(ids, m.Id)
		}
		spent, err := kernel.Mandates.SpentFor(scoped, ids)
		if err != nil {
			return err
		}
		within, err := kernel.Mandates.WithinFor(scoped, ids)
		if err != nil {
			return err
		}
		judged, err := kernel.JudgeExamples(scoped, list)
		if err != nil {
			return err
		}
		for _, m := range list {
			printMandate(out, m, spent[m.Id], within[m.Id])
			printExampleMarks(out, judged[m.Id])
		}
	case "examples":
		id, err := uuid.Parse(*mandateId)
		if err != nil {
			return errors.New("examples: -mandate must be a mandate id")
		}
		m, err := kernel.Mandates.Get(scoped, id)
		if err != nil {
			return err
		}
		if !given["f"] {
			judged, err := kernel.JudgeExamples(scoped, []mandates.Mandate{m})
			if err != nil {
				return err
			}
			return printExamples(out, m, judged[m.Id])
		}
		if *as == "" {
			return errors.New("examples -f needs -as, the email of an owner: an owner sets a mandate's examples")
		}
		// Judged first, to say each that does not hold on a line of its
		// own; the set judges them again with the actions locked.
		draft := mandates.Draft{AgentId: m.AgentId, Actions: m.Actions, MaxRisk: m.MaxRisk, BudgetCount: m.BudgetCount, Condition: m.Condition, AtMost: m.AtMost}
		if results, err := kernel.CheckExamples(scoped, draft, examples); err == nil && notHolding(out, results) {
			return errors.New("examples: they were not set. Change the example, or grant a mandate with another condition")
		}
		m, results, err := kernel.SetMandateExamples(scoped, id, examples)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "mandate %s carries %s; it stays in force, and its budget and \"at most\" keep counting\n", m.Id, plural(int64(len(m.Examples)), "1 example", fmt.Sprintf("%d examples", len(m.Examples))))
		for _, r := range results {
			fmt.Fprintf(out, "  %s  %s\n", map[bool]string{true: "holds", false: "not judged"}[r.Judged], oneLine(r.String()))
		}
	case "proposals":
		list, err := kernel.Proposals.List(scoped, proposals.Filter{Status: *status, Limit: *limit, NoActions: *noActions, CaseRef: *caseRef})
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, 0, len(list))
		for _, p := range list {
			ids = append(ids, p.Id)
		}
		delivered, err := kernel.Deliveries.ByProposals(scoped, ids)
		if err != nil {
			return err
		}
		waiting, err := kernel.WaitReasons(scoped, list)
		if err != nil {
			return err
		}
		// Each action looked up once, for its cap per key; nil for one
		// that is no longer defined.
		capped := map[string]*proposals.Action{}
		for _, p := range list {
			printProposal(out, p)
			if reason, ok := waiting[p.Id]; ok && reason != "" {
				printWaitReason(out, reason, p.ShownRisk())
				// Under an action's cap per key: the key, and what was
				// carried out for it, which is what a person decides on.
				action, seen := capped[p.Action]
				if !seen {
					found, ok, err := kernel.Lookup(scoped, p.Action)
					if err != nil {
						return err
					}
					if ok {
						action = &found
					}
					capped[p.Action] = action
				}
				if action != nil {
					use, err := kernel.Proposals.KeyUse(scoped, *action, p)
					if err != nil {
						return err
					}
					printKeyUse(out, use, p.DryRun)
				}
			}
			if d, ok := delivered[p.Id]; ok {
				printDelivery(out, d)
			}
		}
		if slices.ContainsFunc(list, func(p proposals.Proposal) bool { return p.Status == proposals.StatusWouldAllow }) {
			fmt.Fprintln(out, wouldAllowNote)
		}
	case "approve", "reject", "dismiss", "verdict":
		id, err := uuid.Parse(*proposalId)
		if err != nil {
			return errors.New("-proposal must be a proposal id")
		}
		var p proposals.Proposal
		switch command {
		case "approve":
			p, err = kernel.Proposals.Approve(scoped, id, proposals.Decision{Note: *note, Confirm: *confirm})
		case "reject":
			p, err = kernel.Proposals.RejectWith(scoped, id, *note, *reason)
		case "verdict":
			input := proposals.VerdictInput{Verdict: *verdictFlag, Reason: *reason, Note: *note, ExpectedAction: *expectedAction}
			if *verdictPayload != "" {
				input.Payload = json.RawMessage(*verdictPayload)
			}
			p, err = kernel.Proposals.RecordVerdict(scoped, id, input)
		default:
			p, err = kernel.Proposals.Dismiss(scoped, id, *note)
		}
		if err != nil {
			return err
		}
		printProposal(out, p)
		verdicts, err := kernel.Proposals.VerdictsOf(scoped, []uuid.UUID{p.Id})
		if err != nil {
			return err
		}
		if v, ok := verdicts[p.Id]; ok {
			printVerdict(out, v)
		}
		if d, ok, err := kernel.Deliveries.Get(scoped, p.Id); err != nil {
			return err
		} else if ok {
			printDelivery(out, d)
		}
	case "events":
		var subjectId *uuid.UUID
		if *subject != "" {
			id, err := uuid.Parse(*subject)
			if err != nil {
				return errors.New("-subject must be an id")
			}
			subjectId = &id
		}
		return db.InTx(scoped, pool, func(tx pgx.Tx) error {
			list, err := events.List(scoped, tx, subjectId, *limit)
			if err != nil {
				return err
			}
			for _, e := range list {
				printEvent(out, e)
			}
			return nil
		})
	case "verify":
		var head events.Head
		err := db.InTx(scoped, pool, func(tx pgx.Tx) error {
			var err error
			head, err = events.VerifyHolding(scoped, tx, heads)
			return err
		})
		if err != nil {
			return err
		}
		printHead(out, head, heads)
	case "export":
		if *allDryRuns && *dryRuns {
			return errors.New("export: -dry-runs or -all-dry-runs, not both")
		}
		if *noActions && !*allDryRuns && !*dryRuns {
			// Refused, never an export that silently lacks them.
			return errors.New("export: records of no action are dry runs: add -all-dry-runs, or -dry-runs for those a person judged")
		}
		opts := pgmandate.ExportOptions{WithAccount: *withAccount, NoActions: *noActions, WithSignatures: *withSignatures}
		switch {
		case *allDryRuns:
			opts.DryRuns = proposals.DryRunsAll
		case *dryRuns:
			opts.DryRuns = proposals.DryRunsDecided
		}
		list, err := kernel.ExportDecisions(scoped, opts)
		if err != nil {
			return err
		}
		return proposals.WriteExported(out, list)
	case "export-chain":
		return db.InTx(scoped, pool, func(tx pgx.Tx) error {
			chain, err := events.Export(scoped, tx)
			if err != nil {
				return err
			}
			encoder := json.NewEncoder(out)
			for _, e := range chain {
				if err := encoder.Encode(e); err != nil {
					return err
				}
			}
			return nil
		})
	default:
		return fmt.Errorf("unknown command %q", command)
	}
	return nil
}

// verifyExport recomputes an exported chain from a file, without the
// database: what an auditor does with what they were given.
func verifyExport(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("verify-export", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	tenant := flags.String("tenant", "", "tenant id")
	file := flags.String("file", "", "the exported chain, JSON lines")
	var headTexts []string
	flags.Func("head", "a head kept earlier, seq:hash, that the chain must still hold", collect(&headTexts))
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return helpOr(err, "verify-export", flags, out)
		}
		return fmt.Errorf("verify-export: %w\n%s", err, usage)
	}
	heads, err := parseHeads(headTexts)
	if err != nil {
		return fmt.Errorf("verify-export: %w", err)
	}
	tenantId, err := uuid.Parse(*tenant)
	if err != nil {
		return errors.New("-tenant must be a tenant id")
	}
	raw, err := os.ReadFile(*file)
	if err != nil {
		return err
	}
	var chain []events.Exported
	decoder := json.NewDecoder(bytes.NewReader(raw))
	for decoder.More() {
		var e events.Exported
		if err := decoder.Decode(&e); err != nil {
			return fmt.Errorf("line %d: %w", len(chain)+1, err)
		}
		chain = append(chain, e)
	}
	hash, err := events.VerifyExported(tenantId, chain, heads...)
	if err != nil {
		return err
	}
	printHead(out, events.Head{Seq: int64(len(chain)), Hash: hash}, heads)
	return nil
}

// collect gathers a repeated flag's values.
func collect(values *[]string) func(string) error {
	return func(value string) error {
		*values = append(*values, value)
		return nil
	}
}

// parseHeads reads the -head values, once the command is known to take them.
func parseHeads(texts []string) ([]events.Head, error) {
	heads := make([]events.Head, 0, len(texts))
	for _, text := range texts {
		head, err := events.ParseHead(text)
		if err != nil {
			return nil, err
		}
		heads = append(heads, head)
	}
	return heads, nil
}

// printHead says that a chain verified, the head to keep, and each kept
// head it holds.
func printHead(out io.Writer, head events.Head, kept []events.Head) {
	if head.Seq == 0 {
		fmt.Fprintln(out, "chain intact: 0 events")
		return
	}
	fmt.Fprintf(out, "chain intact: %d events, head %s\n", head.Seq, head)
	for _, h := range kept {
		fmt.Fprintf(out, "holds the kept head %s\n", h)
	}
}

// listed joins names as a sentence lists them: a, b and c.
func listed(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// parseAtMost reads the -at-most values, each one or several separated by
// commas, such as 20/1h. How many a mandate may have is the service's to
// say.
func parseAtMost(texts []string) ([]mandates.AtMost, error) {
	var out []mandates.AtMost
	for _, text := range texts {
		parts := splitList(text)
		if len(parts) == 0 {
			return nil, errors.New("a count and a window, such as 20/1h")
		}
		for _, part := range parts {
			a, err := mandates.ParseAtMost(part)
			if err != nil {
				return nil, err
			}
			out = append(out, a)
		}
	}
	return out, nil
}

// printJson writes an answer for a program: one JSON object on one line.
func printJson(out io.Writer, value any) error {
	return json.NewEncoder(out).Encode(value)
}

func splitList(value string) []string {
	var out []string
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// parseWhen reads a day (UTC) or an RFC 3339 time; empty is nil.
func parseWhen(text, flag string) (*time.Time, error) {
	if text == "" {
		return nil, nil
	}
	if day, err := time.Parse(time.DateOnly, text); err == nil {
		return &day, nil
	}
	at, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return nil, fmt.Errorf("%s must be a day, 2006-01-02, or a time, 2006-01-02T15:04:05Z", flag)
	}
	return &at, nil
}

func printTry(out io.Writer, r proposals.TryResult, limit int, everyAttempt bool) {
	fmt.Fprintf(out, "%d %s judged: %d allowed, %d left to a person\n", r.Judged, plural(r.Judged, "proposal", "proposals"), r.Allowed, r.Left)
	if r.Left > 0 {
		fmt.Fprintf(out, "  left: %s\n", reasonCounts(r.LeftByReason))
	}
	if r.Judged > 0 {
		fmt.Fprintf(out, "  %-8s %8s %8s %8s %8s\n", "", "approve", "edit", "reject", "none")
		for _, row := range []struct {
			name string
			c    proposals.TryCounts
		}{{"allowed", r.AllowedByVerdict}, {"left", r.LeftByVerdict}} {
			fmt.Fprintf(out, "  %-8s %8d %8d %8d %8d\n", row.name, row.c.Approve, row.c.Edit, row.c.Reject, row.c.None)
		}
	}
	fmt.Fprintf(out, "allowed, and a person rejected or edited: %d\n", r.Objected.Total)
	printTried(out, r.Objected, limit)
	fmt.Fprintf(out, "left to a person, and a person approved unedited: %d", r.Passed.Total)
	if r.Passed.Total > 0 {
		fmt.Fprintf(out, " (%s)", reasonCounts(r.PassedByReason))
	}
	fmt.Fprintln(out)
	printTried(out, r.Passed, limit)
	fmt.Fprintf(out, "proposals the agent should have made: %d (records of no action a person rejected naming an action this covers)\n", r.Missed)
	printTryTerms(out, r)
	printTryNoActions(out, r)
	printTryAttempts(out, r)
	printTryFacts(out, r)
	printTryWindows(out, r)
	printTryBasis(out, everyAttempt)
}

// printTryTerms counts the comparisons that stood in the way of the
// proposals left with condition_not_met (docs/design-try-second-round.md,
// 3), when any was.
func printTryTerms(out io.Writer, r proposals.TryResult) {
	if len(r.Terms) == 0 && r.ConditionWhole == 0 {
		return
	}
	fmt.Fprintf(out, "in the way of the condition (%d left for condition_not_met): failed, alone enough to loosen, could not compare, a person approved\n",
		r.LeftByReason[mandates.SkipConditionUnmet])
	for _, t := range r.Terms {
		fmt.Fprintf(out, "  %s: %d failed, %d alone, %d unknown, %d approved\n", t.Text, t.Failed, t.Alone, t.Unknown, t.Approved)
	}
	if r.ConditionWhole > 0 {
		fmt.Fprintf(out, "  the condition as a whole: %d, where no single comparison could be named\n", r.ConditionWhole)
	}
}

// printTryNoActions says how many records of no action the try's part of
// the record holds (docs/design-try-second-round.md, 4).
func printTryNoActions(out io.Writer, r proposals.TryResult) {
	n := r.NoActions
	if n.Records == 0 {
		return
	}
	fmt.Fprintf(out, "records of no action: %d, of which %d considered an action this covers: a person agreed with %d and rejected %d. No mandate allows what was never proposed\n",
		n.Records, n.Considered, n.Agreed, n.Rejected)
}

// printTryAttempts says what the try set aside as earlier attempts at a
// case (docs/design-try-second-round.md, 2).
func printTryAttempts(out io.Writer, r proposals.TryResult) {
	if r.EarlierAttempts > 0 {
		fmt.Fprintf(out, "earlier attempts set aside: %d, of which a person rejected or edited %d. The agent tried those cases again later in the window; -every-attempt judges them.\n"+
			"  What was carried out of them, by a person or a mandate, still counts under an action's cap per key, since it happened\n",
			r.EarlierAttempts, r.EarlierObjected)
	}
	if r.EarlierMissed > 0 {
		fmt.Fprintf(out, "records of no action set aside by a later attempt, which a person rejected naming an action this covers: %d. -every-attempt counts them as proposals the agent should have made\n",
			r.EarlierMissed)
	}
}

// printTryBasis says what every try's figures rest on, as the web app says
// under every result: which attempts at a case were judged among it.
func printTryBasis(out io.Writer, everyAttempt bool) {
	fmt.Fprintln(out, "what these figures rest on: each proposal is judged as if this mandate had been granted when it was made, and been the only one,")
	fmt.Fprintln(out, "  with the actions as they are now. A condition reads the payload as the agent wrote it, so they rest on the agent's claims,")
	fmt.Fprintln(out, "  except that a claim paired with a fact is judged against the facts checked for the proposal. Dry runs count against the budget")
	fmt.Fprintln(out, "  as though they had been live. It is not what would have happened, and an approval only shows that nobody objected.")
	if everyAttempt {
		fmt.Fprintln(out, "  Every attempt at a case is judged.")
	} else {
		fmt.Fprintln(out, "  Where the agent named the case it answered, only its latest attempt at each case in this time is judged.")
	}
}

// wouldAllowNote says what a dry run's would_allow rests on
// (docs/design-try-second-round.md, 5), as the inbox does on each.
const wouldAllowNote = "note: a dry run spends nothing, so each would_allow was judged against what live executions had spent: several dry runs can each\n" +
	"  be allowed the same last place in a budget, an \"at most\" or a cap. pgmandate try counts them in turn."

// printTryWindows says how a try's counts within rolling windows differ
// from an execution's (docs/design-limits-per-key.md, section 8), when any
// proposal was judged against one.
func printTryWindows(out io.Writer, r proposals.TryResult) {
	if r.Windowed == 0 {
		return
	}
	fmt.Fprintf(out, "judged against a rolling window, an \"at most\" or an action's cap per key: %d. The counts start empty where the try's window starts, and count each proposal when it was made:\n", r.Windowed)
	fmt.Fprintln(out, "  a replayed case counts when it was replayed, not at its as-of. With -agent, what other agents had carried out for a key is not counted.")
}

// printTryFacts says what of a try rests on facts a checker attested, for
// actions that have one.
func printTryFacts(out io.Writer, r proposals.TryResult) {
	if r.WithoutFacts > 0 {
		fmt.Fprintf(out, "without facts: %d, left as facts_missing and not measured: made before the action had a checker, or their check failed or was refused\n", r.WithoutFacts)
	}
	if r.FactsKeyRemoved > 0 {
		fmt.Fprintf(out, "judged on facts signed by a key removed since: %d\n", r.FactsKeyRemoved)
	}
	if r.AsOfJudged > 0 {
		fmt.Fprintf(out, "judged on facts as of a time the agent chose: %d, of which %d allowed\n", r.AsOfJudged, r.AsOfAllowed)
	}
	if r.ReplicaJudged > 0 {
		fmt.Fprintf(out, "dry runs judged on a replica's facts where the system of record is required: %d, of which %d allowed; live, they would have waited\n", r.ReplicaJudged, r.ReplicaAllowed)
	}
}

func plural(n int64, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// reasonCounts lists counts by size, then by reason.
func reasonCounts(counts map[string]int64) string {
	reasons := make([]string, 0, len(counts))
	for reason := range counts {
		reasons = append(reasons, reason)
	}
	slices.SortFunc(reasons, func(a, b string) int {
		return cmp.Or(cmp.Compare(counts[b], counts[a]), cmp.Compare(a, b))
	})
	parts := make([]string, 0, len(reasons))
	for _, reason := range reasons {
		parts = append(parts, fmt.Sprintf("%d %s", counts[reason], reason))
	}
	return strings.Join(parts, ", ")
}

func printTried(out io.Writer, list proposals.TryList, limit int) {
	for i, p := range list.Proposals {
		if i == limit {
			break
		}
		line := fmt.Sprintf("  %s %s %s %q: %s", p.ProposedAt.UTC().Format(time.DateOnly), p.Id, p.Action, p.Title, p.Verdict)
		if p.VerdictReason != "" {
			line += " (" + p.VerdictReason + ")"
		}
		if !p.Allowed {
			line += ", left for " + p.Reason
		}
		if p.EditAllowed != nil {
			if *p.EditAllowed {
				line += ", the payload approved would be allowed too"
			} else {
				line += ", the payload approved would not be allowed"
			}
		}
		if p.DryRun {
			line += ", dry run"
		}
		if p.CaseRef != "" {
			line += ", case " + p.CaseRef
		}
		fmt.Fprintln(out, line)
	}
	if shown := min(len(list.Proposals), limit); int64(shown) < list.Total {
		fmt.Fprintf(out, "  and %d more\n", list.Total-int64(shown))
	}
}

// printMandate prints a mandate with what it has allowed: spent this
// month, and within each of its "at most" windows now, in their order.
func printMandate(out io.Writer, m mandates.Mandate, spent int64, within []int64) {
	agent := "any agent"
	if m.AgentId != nil {
		agent = "agent " + m.AgentId.String()
	}
	state := "holds until " + m.ValidUntil.UTC().Format("2006-01-02")
	if m.RevokedAt != nil {
		state = "revoked " + m.RevokedAt.UTC().Format("2006-01-02")
	}
	fmt.Fprintf(out, "mandate %s: %s may %s up to %s risk, %d of %d executions this month, policy %q, %s\n",
		m.Id, agent, strings.Join(m.Actions, ", "), m.MaxRisk, spent, m.BudgetCount, m.PolicyRef, state)
	if m.Condition != "" {
		fmt.Fprintf(out, "  when %s\n", m.Condition)
	}
	for i, a := range m.AtMost {
		var now int64
		if i < len(within) {
			now = within[i]
		}
		fmt.Fprintf(out, "  at most %d within %s, %d now\n", a.Count, mandates.FormatWindow(a.Window()), now)
	}
}

// draftOf is a grant's terms as a draft its examples are judged under.
func draftOf(input mandates.Input) mandates.Draft {
	return mandates.Draft{AgentId: input.AgentId, Actions: input.Actions, MaxRisk: input.MaxRisk, BudgetCount: input.BudgetCount, Condition: input.Condition, AtMost: input.AtMost}
}

// notHolding prints the examples that do not hold, each on a line of its
// own, and says whether there were any.
func notHolding(out io.Writer, results []pgmandate.ExampleResult) bool {
	var lines []string
	for _, r := range results {
		if !r.Holds() {
			lines = append(lines, oneLine(r.String()))
		}
	}
	if len(lines) == 0 {
		return false
	}
	fmt.Fprintf(out, "%s:\n", plural(int64(len(lines)), "An example does not hold", fmt.Sprintf("%d examples do not hold", len(lines))))
	for _, line := range lines {
		fmt.Fprintf(out, "  %s\n", line)
	}
	return true
}

// printExampleMarks says, under a mandate, how many examples it carries,
// and marks each that no longer holds against the actions as they are now.
// A mandate not in force has none judged, and says nothing of them.
func printExampleMarks(out io.Writer, results []pgmandate.ExampleResult) {
	if len(results) == 0 {
		return
	}
	failing := 0
	for _, r := range results {
		if !r.Holds() {
			failing++
			fmt.Fprintf(out, "  ! an example no longer holds: %s\n", oneLine(r.String()))
		}
	}
	if failing == 0 {
		fmt.Fprintf(out, "  %s, each holds\n", plural(int64(len(results)), "1 example", fmt.Sprintf("%d examples", len(results))))
	}
}

// printExamples prints a mandate's examples as a file examples -f takes,
// each under a comment that says whether it holds.
func printExamples(out io.Writer, m mandates.Mandate, results []pgmandate.ExampleResult) error {
	fmt.Fprintf(out, "# The examples of mandate %s (%s); pgmandate examples -f sets them.\n", m.Id, oneLine(m.PolicyRef))
	if len(m.Examples) == 0 {
		fmt.Fprintln(out, "# It carries none.\n[]")
		return nil
	}
	if len(results) != len(m.Examples) {
		fmt.Fprintln(out, "# Not judged: the mandate is no longer in force.")
	}
	for i, e := range m.Examples {
		if i < len(results) {
			state := "holds"
			if !results[i].Holds() {
				state = "does not hold"
			}
			fmt.Fprintf(out, "# %s: %s\n", state, oneLine(results[i].String()))
		}
		written, err := setup.MarshalExample(e, m.Actions)
		if err != nil {
			return err
		}
		if _, err := out.Write(written); err != nil {
			return err
		}
	}
	return nil
}

// oneLine is a text on one line, for a line of the output or a comment.
func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func printAction(out io.Writer, e actions.Action) {
	connector := e.ConnectorKind
	if e.ConnectorUrl != "" {
		connector += " " + e.ConnectorUrl
	}
	state := ""
	if e.RemovedAt != nil {
		state = " (removed)"
	}
	execute := "a person decides"
	if e.MayExecute {
		execute = "may execute under a mandate"
	}
	fmt.Fprintf(out, "action %-24s %-7s waits %s  %s  %s%s\n", e.Key, e.Risk, e.WaitLimit, execute, connector, state)
	if e.Description != "" {
		fmt.Fprintf(out, "  %s\n", e.Description)
	}
	if e.ConnectorAudience != "" {
		fmt.Fprintf(out, "  receiver audience %s\n", e.ConnectorAudience)
	}
	for _, f := range e.Fields {
		link := ""
		if f.Link != "" {
			link = "  " + f.Link
		}
		fmt.Fprintf(out, "  shows %s as %q%s\n", f.Path, f.Label, link)
	}
	if e.KeyField != "" {
		fmt.Fprintf(out, "  key field %s: whom or what a proposal is for\n", e.KeyField)
	}
	if e.PerKey != nil {
		fmt.Fprintf(out, "  %s\n", perKeyText(e.KeyField, *e.PerKey))
	}
	if len(e.FactsSchema) > 0 {
		checker := "no checker: every proposal waits for a person"
		if e.CheckUrl != "" {
			checker = "checked at " + e.CheckUrl + ", signed by " + strings.Join(e.KeyIds(), ", ")
		}
		fmt.Fprintf(out, "  facts %s; they hold %s, a check takes at most %s\n", checker, e.FactsValidFor, e.CheckWithin)
		if e.CheckAudience != "" {
			fmt.Fprintf(out, "  check audience %s\n", e.CheckAudience)
		}
		for _, p := range e.FactPairs {
			fmt.Fprintf(out, "  pairs the claim %s with the fact %s\n", p.Claim, p.Fact)
		}
		if e.FactsOnly {
			claims := "no payload field"
			if len(e.ClaimFields) > 0 {
				claims = "the payload fields " + strings.Join(e.ClaimFields, ", ")
			}
			fmt.Fprintf(out, "  facts only: conditions read facts, the action and %s\n", claims)
		}
		if e.FactsFromRecord {
			fmt.Fprintln(out, "  a live proposal is allowed only on facts from the system of record")
		}
	}
}

// factsFlags sets on input what the facts flags given say, and leaves the
// rest as they were.
func factsFlags(input *actions.Input, given map[string]bool, schemaText, schemaFile, checkUrl, keys, pairs string, validFor, within time.Duration) error {
	switch {
	case given["facts-schema-file"]:
		raw, err := os.ReadFile(schemaFile) //nolint:gosec // a file the operator names on the command line
		if err != nil {
			return err
		}
		input.FactsSchema = raw
	case given["facts-schema"]:
		input.FactsSchema = nil
		if schemaText != "" {
			input.FactsSchema = []byte(schemaText)
		}
	}
	if len(input.FactsSchema) == 0 {
		// No facts: no checker, no keys, no pairs and no rules over facts
		// either, unless they are given, when Define says why that cannot
		// be.
		input.CheckUrl, input.FactKeys, input.FactPairs = "", nil, nil
		if !given["facts-only"] {
			input.FactsOnly = false
		}
		if !given["claim-fields"] {
			input.ClaimFields = nil
		}
		if !given["facts-from-record"] {
			input.FactsFromRecord = false
		}
	}
	if given["check-url"] {
		input.CheckUrl = checkUrl
	}
	if given["fact-keys"] {
		input.FactKeys = nil
		for _, k := range strings.Split(keys, ",") {
			if k = strings.TrimSpace(k); k != "" {
				input.FactKeys = append(input.FactKeys, k)
			}
		}
	}
	if given["fact-pairs"] {
		input.FactPairs = nil
		for _, p := range strings.Split(pairs, ",") {
			if p = strings.TrimSpace(p); p == "" {
				continue
			}
			claim, fact, ok := strings.Cut(p, "=")
			if !ok {
				return fmt.Errorf("-fact-pairs is claim=fact, comma separated, such as amount=amount_paid: %q has no =", p)
			}
			input.FactPairs = append(input.FactPairs, mandates.Pair{Claim: strings.TrimSpace(claim), Fact: strings.TrimSpace(fact)})
		}
	}
	if given["facts-valid-for"] {
		input.FactsValidFor = validFor
		if !given["check-within"] && input.CheckWithin > validFor {
			// The check window kept would outlast the facts: the default
			// that fits them instead.
			input.CheckWithin = 0
		}
	}
	if given["check-within"] {
		input.CheckWithin = within
	}
	return nil
}

// printVerdict says what a person decided, or would have.
func printVerdict(out io.Writer, v proposals.Verdict) {
	line := "verdict " + v.Verdict
	if v.Reason != "" {
		line += " (" + v.Reason + ")"
	}
	if v.ExpectedAction != "" {
		line += ", expected " + v.ExpectedAction
	}
	if v.Note != "" {
		line += fmt.Sprintf(": %q", v.Note)
	}
	fmt.Fprintln(out, "                                     "+line)
}

func printDelivery(out io.Writer, d deliveries.Delivery) {
	detail := fmt.Sprintf("after %d attempt(s), not after %s", d.AttemptsStarted, d.NotAfter.UTC().Format(time.RFC3339))
	if d.LastError != "" && d.Status != deliveries.StatusDone {
		detail += ": " + d.LastError
	}
	fmt.Fprintf(out, "%36s delivery %-9s %s %s\n", "", d.Status, d.Url, detail)
}

// printProposal prints a proposal's line. The title is the agent's text, so
// it is quoted: an escape sequence or carriage return in it cannot rewrite
// the line a person reads to pick the proposal to approve.
func printProposal(out io.Writer, p proposals.Proposal) {
	extra := ""
	switch {
	case p.ExecutionBasis != nil:
		extra = fmt.Sprintf(" under mandate %s (%s)", p.ExecutionBasis.MandateId, p.ExecutionBasis.PolicyRef)
	case len(p.Flags) > 0:
		extra = " flags " + strings.Join(p.Flags, ",")
	}
	action := p.Action
	switch {
	case p.Kind == proposals.KindNoAction:
		// The considered action is not what it asks for: it asks nothing.
		action = "no action"
		extra += " (considered " + p.Action + ", " + p.NoActionReason + ")"
	case p.DryRun:
		extra += " (dry run: never carried out)"
	}
	if p.CaseRef != "" {
		extra += " case " + p.CaseRef
	}
	risk := p.ShownRisk()
	if risk == "" {
		risk = "-"
	}
	fmt.Fprintf(out, "%s %-9s %-7s %-16s %q%s\n", p.Id, p.ShownStatus(), risk, action, p.Title, extra)
}

// helpOr answers -h with the command's part of the usage and its flags,
// and returns any other parse error as the command's.
func helpOr(err error, command string, flags *flag.FlagSet, out io.Writer) error {
	if !errors.Is(err, flag.ErrHelp) {
		return fmt.Errorf("%s: %w", command, err)
	}
	fmt.Fprint(out, commandUsage(command))
	fmt.Fprintln(out, "\nFlags:")
	flags.SetOutput(out)
	flags.PrintDefaults()
	flags.SetOutput(io.Discard)
	return nil
}

// commandUsage is the command's lines of the usage: the line that starts
// with it, and the lines that go on from it.
func commandUsage(command string) string {
	var b strings.Builder
	in := false
	for _, line := range strings.Split(usage, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "pgmandate ") {
			in = trimmed == "pgmandate "+command || strings.HasPrefix(trimmed, "pgmandate "+command+" ")
		} else if trimmed == "" || !strings.HasPrefix(line, "    ") {
			in = false
		}
		if in {
			b.WriteString(line + "\n")
		}
	}
	if b.Len() == 0 {
		return "pgmandate " + command + "\n"
	}
	return b.String()
}

// keepUnless keeps an action's setting when its flag was not given.
func keepUnless[T any](given map[string]bool, flag string, value *T, existing T) {
	if !given[flag] {
		*value = existing
	}
}

// printWaitReason says why a proposal waits for a person: the family, the
// sentence, and the code a script or the export reads.
func printWaitReason(out io.Writer, code, risk string) {
	r := proposals.ReasonFor(code, risk)
	fmt.Fprintf(out, "  waits: %s. %s (%s)\n", proposals.FamilyLabel(r.Family), r.Person, r.Code)
}

// printKeyUse says, for a waiting proposal whose action has a cap per key,
// which key it is for and how many of the action were carried out for it
// within the cap's window, with when the window next has room. Nothing for
// a proposal without a cap or a key. A dry run is never approved, so it is
// not told that a person may.
func printKeyUse(out io.Writer, use *proposals.KeyUse, dryRun bool) {
	if use == nil {
		return
	}
	window := mandates.FormatWindow(use.Cap.Window())
	line := fmt.Sprintf("  for %s %s: %d carried out within %s, of at most %d without a person", use.Field, use.Key, use.CarriedOut, window, use.Cap.Count)
	if use.RoomAt != nil {
		line += "; the window has room again " + use.RoomAt.UTC().Format("2006-01-02 15:04 MST")
	}
	if !dryRun {
		line += ". A person may approve it all the same"
	}
	fmt.Fprintln(out, line+".")
}

func printEvent(out io.Writer, e events.Stored) {
	subject := ""
	if e.SubjectId != nil {
		subject = e.SubjectId.String()[:8]
	}
	fmt.Fprintf(out, "%4d %s %-7s %-28s %-8s %s\n", e.Seq, e.CreatedAt.UTC().Format("15:04:05"), e.ActorKind, e.Type, subject, string(e.Payload))
}
