// Command portfolio runs the showcase example: a trading agent on paper
// money that acts for one person, Maya, under mandates she set
// (docs/design-portfolio-example.md). It is the simulated broker, the
// agent and Maya in one process, beside a running pgmandate:
//
//	portfolio -pgmandate-url http://127.0.0.1:8585
//
// It serves a page that follows the day as it happens, and the broker's
// two doors for pgmandate, on one address. Nothing in it is real: no real
// money, no real securities, and it is not investment advice.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	portfolio "github.com/andreas-lindfalk/pgmandate/examples/portfolio"
	"github.com/andreas-lindfalk/pgmandate/examples/portfolio/day"
)

//go:embed page
var page embed.FS

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

// handler serves the page, its state, the way into pgmandate as Maya, and
// the broker's two doors.
func handler(d *day.Day) (http.Handler, error) {
	files, err := fs.Sub(page, "page")
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("POST /deliver", d.BrokerHandler())
	mux.Handle("POST /check", d.BrokerHandler())
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(d.Feed.State())
	})
	// A link that signs the viewer in to pgmandate's own UI as Maya. It is
	// made when asked for, since such a link works once. Whoever can open
	// this page is Maya, the owner: right for a demonstration on one's own
	// machine, which is where the compose file publishes it, and nowhere
	// else.
	mux.HandleFunc("GET /sign-in", func(w http.ResponseWriter, r *http.Request) {
		link, err := d.SignInLink(r.Context())
		if err != nil {
			http.Error(w, "Maya's account is not set up yet: try again in a moment.", http.StatusServiceUnavailable)
			return
		}
		http.Redirect(w, r, link, http.StatusSeeOther)
	})
	mux.Handle("GET /", http.FileServerFS(files))
	return mux, nil
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func run() error {
	pgmandateUrl := flag.String("pgmandate-url", env("PORTFOLIO_PGMANDATE_URL", "http://127.0.0.1:8585"), "where pgmandate is, as this program reaches it")
	publicUrl := flag.String("pgmandate-public-url", env("PORTFOLIO_PGMANDATE_PUBLIC_URL", ""), "where pgmandate's UI is for a browser, when that differs")
	binary := flag.String("pgmandate", env("PORTFOLIO_PGMANDATE", "pgmandate"), "the pgmandate command, run as Maya would run it; it reads MANDATE_DATABASE_URL and the like from the environment")
	listen := flag.String("listen", env("PORTFOLIO_LISTEN", "127.0.0.1:8600"), "where the page and the broker's doors listen")
	brokerUrl := flag.String("broker-url", env("PORTFOLIO_BROKER_URL", ""), "where pgmandate reaches the broker's doors; http://<listen> when empty")
	paceDefault, err := time.ParseDuration(env("PORTFOLIO_PACE", "1500ms"))
	if err != nil {
		return fmt.Errorf("PORTFOLIO_PACE: %w", err)
	}
	pace := flag.Duration("pace", paceDefault, "the pause after each thing that happens; 0 for none")
	once := flag.Bool("once", false, "exit when the day is over, instead of keeping the page up")
	seed := flag.Uint64("seed", 7, "the seed of the simulated market's history")
	flag.Parse()

	scenario, err := portfolio.LoadScenario()
	if err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "portfolio-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work) //nolint:errcheck
	if *brokerUrl == "" {
		*brokerUrl = "http://" + *listen
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	d, err := day.New(day.Config{
		PgmandateUrl: *pgmandateUrl, PublicUrl: *publicUrl, Binary: *binary, BrokerUrl: *brokerUrl,
		WorkDir: work, Scenario: scenario, Pace: *pace, Seed: *seed,
	})
	if err != nil {
		return err
	}
	mux, err := handler(d)
	if err != nil {
		return err
	}

	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = server.Serve(listener) }()
	defer server.Close() //nolint:errcheck
	// The address for a browser on this machine, where the page listens on
	// every address, as in a container.
	shown := *listen
	if host, port, err := net.SplitHostPort(*listen); err == nil && (host == "" || host == "0.0.0.0" || host == "::") {
		shown = net.JoinHostPort("localhost", port)
	}
	fmt.Printf("%s\n\nThe day, as it happens:   http://%s/\npgmandate, as Maya:       http://%s/sign-in\n\n", scenario.Simulation, shown, shown)

	record, err := d.Run(ctx)
	if err != nil {
		if *once || errors.Is(err, context.Canceled) {
			return err
		}
		// The page stays up, and says what stopped the day.
		log.Printf("the day stopped: %v", err)
	} else {
		fmt.Printf("The day is over: %d proposals wait for Maya, and the log verifies.\n", record.Waiting)
	}
	if *once {
		return nil
	}
	if err == nil {
		// What the day left waiting is the viewer's to decide, as Maya.
		d.Watch(ctx)
	}
	<-ctx.Done()
	return nil
}
