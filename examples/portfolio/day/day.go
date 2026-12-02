package day

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	portfolio "github.com/andreas-lindfalk/pgmandate/examples/portfolio"
	"github.com/andreas-lindfalk/pgmandate/examples/portfolio/agent"
	"github.com/andreas-lindfalk/pgmandate/examples/portfolio/broker"
	"github.com/andreas-lindfalk/pgmandate/examples/portfolio/market"
)

// AgentName is the one agent pgmandate sees.
const AgentName = "portfolio"

// Config is what a run of the day needs.
type Config struct {
	// PgmandateUrl is where the example reaches pgmandate; PublicUrl where
	// a viewer's browser does, when that differs.
	PgmandateUrl string
	PublicUrl    string
	// Binary is the pgmandate command, and Env what it needs to reach the
	// database (MANDATE_DATABASE_URL and the like), as an operator has it.
	Binary string
	Env    []string
	// BrokerUrl is where pgmandate reaches the broker's doors.
	BrokerUrl string
	// WorkDir is where Maya's setup file is kept during the run.
	WorkDir  string
	Scenario portfolio.Scenario
	// Pace is the pause after each thing that happens, for a viewer; none
	// for a test.
	Pace time.Duration
	// Seed gives the market its history.
	Seed uint64
}

// Day is one run of the day.
type Day struct {
	cfg    Config
	Feed   *Feed
	market *market.Market
	broker *broker.Broker
	server *broker.Server

	maya    *maya
	desk    *agent.Desk
	team    agent.Team
	agentId string
	run     string
	names   map[string]string
	// file is Maya's setup file as the day begins and ends, and fileLive
	// as it is in between.
	file, fileLive, path string

	// tenant is Maya's tenant once the day has made it, for the page's
	// sign-in, which asks from another goroutine.
	tenant atomic.Pointer[string]

	record  Record
	current int
	waiting int
}

// New prepares a day: the market, the broker with Maya's account, and the
// broker's doors. Nothing is asked of pgmandate yet.
func New(cfg Config) (*Day, error) {
	switch {
	case cfg.PgmandateUrl == "" || cfg.Binary == "" || cfg.BrokerUrl == "" || cfg.WorkDir == "":
		return nil, errors.New("day: pgmandate's address and command, the broker's address and a work folder are required")
	case len(cfg.Scenario.Moments) == 0:
		return nil, errors.New("day: the scenario has no moments")
	}
	cfg.PgmandateUrl = strings.TrimSuffix(cfg.PgmandateUrl, "/")
	if cfg.PublicUrl == "" {
		cfg.PublicUrl = cfg.PgmandateUrl
	}
	cfg.PublicUrl = strings.TrimSuffix(cfg.PublicUrl, "/")
	m := market.New(time.Now(), cfg.Seed)
	b := broker.New(m, broker.Opening{
		CashCents: cfg.Scenario.Account.CashCents, Positions: cfg.Scenario.Account.Positions,
		Watchlist: cfg.Scenario.Account.Watchlist, TargetBps: cfg.Scenario.Account.TargetBps,
	})
	server, err := broker.NewServer(b, cfg.PgmandateUrl)
	if err != nil {
		return nil, err
	}
	d := &Day{
		cfg: cfg, Feed: NewFeed(), market: m, broker: b, server: server, names: map[string]string{},
		maya: &maya{binary: cfg.Binary, env: cfg.Env, url: cfg.PgmandateUrl, email: cfg.Scenario.Owner.Email, client: &http.Client{Timeout: 30 * time.Second}},
		run:  "day-" + uuid.NewString()[:8],
	}
	d.team = agent.Team{Models: map[string]agent.Model{agent.Researcher: agent.Scripted{}, agent.Skeptic: agent.Scripted{}}, Reader: reader{d}}
	account := b.Account()
	d.Feed.change(func(s *State) {
		s.Simulation, s.Scripted, s.Owner, s.WorstCase = cfg.Scenario.Simulation, true, cfg.Scenario.Owner.Name, cfg.Scenario.WorstCase
		s.Links = Links{Pgmandate: cfg.PublicUrl, SignIn: "/sign-in"}
		s.Account, s.OpeningValueCents, s.AgentMode = account, account.ValueCents, "practice"
		for _, member := range cfg.Scenario.Team {
			model := "scripted"
			if member.Who == agent.Tester || member.Who == agent.Trader {
				model = "code"
			}
			s.Team = append(s.Team, TeamMember{Who: member.Who, Name: member.Name, Task: member.Task, Model: model})
		}
		for _, words := range cfg.Scenario.Mandates {
			d.names[words.Policy] = words.Name
			s.Mandates = append(s.Mandates, MandateView{Policy: words.Policy, Name: words.Name, Words: words.Words, Budget: words.Budget, State: "not yet"})
		}
		for i, moment := range cfg.Scenario.Moments {
			s.Moments = append(s.Moments, MomentView{Key: moment.Key, Number: i + 1, Title: moment.Title, Clock: moment.Clock, Summary: moment.Summary, Without: moment.Without, State: "waiting", Beats: []Beat{}})
		}
	})
	return d, nil
}

// reader is what the agent can read: the account and the market.
type reader struct{ d *Day }

func (r reader) Account() broker.Account                         { return r.d.broker.Account() }
func (r reader) Price(symbol string, at time.Time) (int64, bool) { return r.d.market.Price(symbol, at) }
func (r reader) History(symbol string) []int64                   { return r.d.market.History(symbol) }

// BrokerHandler serves the broker's doors, /deliver and /check: mount it
// where Config.BrokerUrl points before Run.
func (d *Day) BrokerHandler() http.Handler { return d.server.Handler() }

// SignInLink asks pgmandate for a single-use link that signs a viewer in
// as Maya, in pgmandate's own UI.
func (d *Day) SignInLink(ctx context.Context) (string, error) {
	tenant := d.tenant.Load()
	if tenant == nil {
		return "", errors.New("the day has not set Maya's account up yet")
	}
	return d.maya.signInLink(ctx, *tenant)
}

// Run plays the day to its end and returns what it came to. It stops at
// the first thing that goes another way than the scenario says.
func (d *Day) Run(ctx context.Context) (Record, error) {
	d.Feed.change(func(s *State) { s.Run = Run{State: "running", StartedAt: time.Now()} })
	err := d.play(ctx)
	if d.desk != nil {
		d.desk.Close()
	}
	d.Feed.change(func(s *State) {
		s.Run.State = "done"
		if err != nil {
			s.Run.State, s.Run.Error = "failed", err.Error()
		}
	})
	return d.record, err
}

func (d *Day) play(ctx context.Context) error {
	if err := d.setUp(ctx); err != nil {
		return fmt.Errorf("setting up: %w", err)
	}
	for _, moment := range []struct {
		key  string
		play func(context.Context, portfolio.Moment) error
	}{
		{"trust", d.trust}, {"alone", d.alone}, {"stale", d.stale}, {"headline", d.headline},
		{"decides", d.decides}, {"slot", d.slot}, {"badday", d.badDay}, {"evening", d.evening},
	} {
		m, err := d.cfg.Scenario.Moment(moment.key)
		if err != nil {
			return err
		}
		d.begin(moment.key)
		if err := moment.play(ctx, m); err != nil {
			return fmt.Errorf("%s: %w", m.Title, err)
		}
		d.end(ctx)
	}
	return nil
}

// setUp does what Maya does before the day: her organisation, her setup
// file applied, the broker told whom it serves, and a token for the agent.
func (d *Day) setUp(ctx context.Context) error {
	if err := d.maya.waitUp(ctx, 2*time.Minute); err != nil {
		return err
	}
	owner := d.cfg.Scenario.Owner
	if err := d.maya.createTenant(ctx, owner.Account, owner.Name); err != nil {
		return err
	}
	d.tenant.Store(&d.maya.tenant)
	if err := d.maya.signIn(ctx); err != nil {
		return err
	}
	d.file = stage(portfolio.SetupYaml, d.cfg.BrokerUrl, d.server.PublicKey(), time.Now())
	var err error
	if d.fileLive, err = withIdeas(d.file); err != nil {
		return err
	}
	d.path = filepath.Join(d.cfg.WorkDir, "setup.yaml")
	if err := os.WriteFile(d.path, []byte(d.file), 0o644); err != nil { //nolint:gosec // the file holds no secret, and pgmandate's command reads it
		return err
	}
	if _, err := d.maya.cli(ctx, "apply", "-tenant", d.maya.tenant, "-as", d.maya.email, "-f", d.path, "-yes"); err != nil {
		return err
	}
	deliveries, checks, err := d.maya.audiences(ctx)
	if err != nil {
		return err
	}
	tenantId, err := uuid.Parse(d.maya.tenant)
	if err != nil {
		return err
	}
	if err := d.server.Trust(ctx, tenantId, deliveries, checks); err != nil {
		return err
	}
	token, err := d.maya.agentToken(ctx, AgentName)
	if err != nil {
		return err
	}
	if d.desk, err = agent.Connect(ctx, d.cfg.PgmandateUrl, token); err != nil {
		return err
	}
	if d.agentId, err = d.maya.agentId(ctx, AgentName); err != nil {
		return err
	}
	return d.refresh(ctx)
}

// begin starts a moment on the page and in the record.
func (d *Day) begin(key string) {
	d.record.Moments = append(d.record.Moments, MomentRecord{Key: key, Outcomes: []Outcome{}})
	d.Feed.change(func(s *State) {
		for i := range s.Moments {
			if s.Moments[i].Key == key {
				d.current = i
				s.Moments[i].State = "running"
			}
		}
	})
}

// end closes the moment.
func (d *Day) end(ctx context.Context) {
	_ = d.refresh(ctx)
	d.Feed.change(func(s *State) { s.Moments[d.current].State = "done" })
	d.pause(ctx, 2)
}

// beat adds one thing that happened to the moment, and pauses for the
// viewer.
func (d *Day) beat(ctx context.Context, b Beat) {
	b.At = time.Now()
	account := d.broker.Account()
	d.Feed.change(func(s *State) {
		s.Moments[d.current].Beats = append(s.Moments[d.current].Beats, b)
		s.Account = account
	})
	d.pause(ctx, 1)
}

func (d *Day) pause(ctx context.Context, beats int) {
	if d.cfg.Pace <= 0 {
		return
	}
	select {
	case <-ctx.Done():
	case <-time.After(time.Duration(beats) * d.cfg.Pace):
	}
}

// outcome adds to the record of the moment.
func (d *Day) outcome(o Outcome) {
	last := &d.record.Moments[len(d.record.Moments)-1]
	last.Outcomes = append(last.Outcomes, o)
}

// refresh reads the mandates' counts from pgmandate, and the account from
// the broker, for the page.
func (d *Day) refresh(ctx context.Context) error {
	mandates, err := d.maya.mandates(ctx)
	if err != nil {
		return err
	}
	account := d.broker.Account()
	d.Feed.change(func(s *State) {
		s.Account = account
		for i := range s.Mandates {
			for _, held := range mandates {
				if held.PolicyRef != s.Mandates[i].Policy {
					continue
				}
				s.Mandates[i].Condition, s.Mandates[i].Used = held.Condition, int64(held.SpentCount)
				s.Mandates[i].State = "in force"
				if held.RevokedAt != nil {
					s.Mandates[i].State = "ended"
				}
			}
		}
	})
	return nil
}

// used is how many trades a mandate has allowed this month.
func (d *Day) used(ctx context.Context) (map[string]int64, error) {
	mandates, err := d.maya.mandates(ctx)
	if err != nil {
		return nil, err
	}
	used := map[string]int64{}
	for _, held := range mandates {
		used[held.PolicyRef] += int64(held.SpentCount)
	}
	return used, nil
}
