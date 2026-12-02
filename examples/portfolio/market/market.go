// Package market is the example's simulated market: seven made-up
// securities, two weeks of seeded daily prices behind them, and today's
// prices, which the day moves when its script says so. Nothing in it is real: no real security, no
// real price, no real money.
//
// Past days are real past instants, counted back from when the market was
// made, so a check "as of" a day last week finds that day's prices. Today's
// prices change only when the day says so (Move), never with the clock.
package market

import (
	"math/rand/v2"
	"sync"
	"time"
)

// The kinds of security Maya's mandates tell apart.
const (
	ClassFund     = "fund"
	ClassBondFund = "bond_fund"
	ClassStock    = "stock"
)

// Days is how many past days of prices there are.
const Days = 14

// Security is one made-up security.
type Security struct {
	Symbol string `json:"symbol"`
	Name   string `json:"name"`
	Class  string `json:"class"`
	// OpenCents is today's opening price.
	OpenCents int64 `json:"openCents"`
	// driftBps is how far it moved over the two weeks before today, which
	// the seeded history adds up to.
	driftBps int
}

// securities are what the simulated market lists. Symbols are words, so
// that none can be taken for a real ticker.
var securities = []Security{
	{Symbol: "WORLD", Name: "Alder World Fund", Class: ClassFund, OpenCents: 10000, driftBps: 150},
	{Symbol: "BONDS", Name: "Alder Euro Bond Fund", Class: ClassBondFund, OpenCents: 5000, driftBps: -40},
	{Symbol: "TECH", Name: "Alder Technology Fund", Class: ClassFund, OpenCents: 7750, driftBps: 1250},
	{Symbol: "KELDER", Name: "Kelder Robotics", Class: ClassStock, OpenCents: 4000, driftBps: 420},
	{Symbol: "MARIN", Name: "Marin Foods", Class: ClassStock, OpenCents: 2500, driftBps: -180},
	{Symbol: "SOLVIK", Name: "Solvik Energy", Class: ClassStock, OpenCents: 5000, driftBps: 260},
	{Symbol: "ZYX", Name: "Zyx Therapeutics", Class: ClassStock, OpenCents: 800, driftBps: 3100},
}

// Market is the simulated market. It is safe for use from several
// goroutines.
type Market struct {
	start time.Time
	// closes holds each security's closing price on each past day, oldest
	// first; dayMoves the market's move on each of those days.
	closes   map[string][]int64
	dayMoves []int

	mu      sync.RWMutex
	today   map[string]int64
	dayMove int
}

// New makes a market whose today starts at start. The same seed gives the
// same history.
func New(start time.Time, seed uint64) *Market {
	m := &Market{start: start, closes: map[string][]int64{}, today: map[string]int64{}}
	random := rand.New(rand.NewPCG(seed, 0x706f7274666f6c69)) //nolint:gosec // a seeded history that must be the same every run, not a secret
	for range Days {
		m.dayMoves = append(m.dayMoves, random.IntN(241)-120)
	}
	for _, s := range securities {
		m.today[s.Symbol] = s.OpenCents
		// Daily steps that add up to the drift, with seeded noise around
		// an even pace, walked back from today's opening price.
		steps := make([]int, Days)
		for i := range steps {
			steps[i] = s.driftBps/Days + random.IntN(121) - 60
		}
		closes := make([]int64, Days)
		price := float64(s.OpenCents)
		for i := Days - 1; i >= 0; i-- {
			price /= 1 + float64(steps[i])/10000
			closes[i] = int64(price + 0.5)
		}
		m.closes[s.Symbol] = closes
	}
	return m
}

// Securities lists what the market trades.
func Securities() []Security { return append([]Security(nil), securities...) }

// Lookup finds a security.
func Lookup(symbol string) (Security, bool) {
	for _, s := range securities {
		if s.Symbol == symbol {
			return s, true
		}
	}
	return Security{}, false
}

// day is which past day an instant falls on: 0 for today, 1 for
// yesterday, up to Days, where the history ends.
func (m *Market) day(at time.Time) int {
	if !at.Before(m.start) {
		return 0
	}
	ago := int(m.start.Sub(at)/(24*time.Hour)) + 1
	return min(ago, Days)
}

// Price is a security's price at an instant: today's price now, or the
// close of the past day the instant falls on.
func (m *Market) Price(symbol string, at time.Time) (int64, bool) {
	closes, ok := m.closes[symbol]
	if !ok {
		return 0, false
	}
	if day := m.day(at); day > 0 {
		return closes[Days-day], true
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.today[symbol], true
}

// DayMoveBps is how far the market as a whole had moved on the day of an
// instant, in hundredths of a percent.
func (m *Market) DayMoveBps(at time.Time) int {
	if day := m.day(at); day > 0 {
		return m.dayMoves[Days-day]
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.dayMove
}

// Open says whether the market was open at an instant. In this simulation
// it always was: every past day was a trading day, and today stays open
// after the day's last moment, so that an order a viewer approves then can
// still be placed.
func (m *Market) Open(time.Time) bool { return true }

// Move sets today's prices: the market's move since the open, and each
// security's own, in hundredths of a percent of its opening price. A
// security not named moves with the market.
func (m *Market) Move(marketBps int, bySymbol map[string]int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dayMove = marketBps
	for _, s := range securities {
		bps, own := bySymbol[s.Symbol]
		if !own {
			bps = marketBps
		}
		m.today[s.Symbol] = s.OpenCents * int64(10000+bps) / 10000
	}
}

// History is a security's closes over the past days, oldest first, with
// today's price last.
func (m *Market) History(symbol string) []int64 {
	closes, ok := m.closes[symbol]
	if !ok {
		return nil
	}
	now, _ := m.Price(symbol, m.start)
	return append(append([]int64(nil), closes...), now)
}

// DayOf is the instant a replayed idea of some days ago is checked as of:
// the same time of day, that many days before the market's start.
func (m *Market) DayOf(daysAgo int) time.Time {
	return m.start.Add(-time.Duration(daysAgo)*24*time.Hour + time.Hour)
}
