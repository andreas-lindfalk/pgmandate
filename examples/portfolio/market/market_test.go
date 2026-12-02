package market

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestTheMarketIsTheSameForTheSameSeed(t *testing.T) {
	start := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	a, b, other := New(start, 7), New(start, 7), New(start, 8)
	for _, s := range Securities() {
		require.Equal(t, a.History(s.Symbol), b.History(s.Symbol), s.Symbol)
		require.Len(t, a.History(s.Symbol), Days+1, "two weeks of closes and today")
	}
	require.NotEqual(t, a.History("TECH"), other.History("TECH"), "another seed, another history")
}

func TestTodayOpensAtTheListedPriceAndPastDaysKeepTheirs(t *testing.T) {
	start := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	m := New(start, 7)
	price, ok := m.Price("TECH", start.Add(time.Hour))
	require.True(t, ok)
	require.EqualValues(t, 7750, price)
	_, ok = m.Price("NOPE", start)
	require.False(t, ok, "a security the market does not list has no price")

	// The technology fund ran up over the two weeks: that is the story of
	// the day's first trim.
	history := m.History("TECH")
	require.Less(t, history[0], history[Days]*93/100, "TECH is up more than 7% over two weeks")

	yesterday, _ := m.Price("TECH", m.DayOf(1))
	oldest, _ := m.Price("TECH", m.DayOf(Days))
	beyond, _ := m.Price("TECH", start.Add(-90*24*time.Hour))
	require.Equal(t, history[Days-1], yesterday)
	require.Equal(t, history[0], oldest)
	require.Equal(t, oldest, beyond, "before the history, its first day")
	require.True(t, m.Open(m.DayOf(3)), "every past day was a trading day")

	// Today moves only when the day says so, and the past never does.
	m.Move(-350, map[string]int{"BONDS": 40})
	tech, _ := m.Price("TECH", time.Now())
	bonds, _ := m.Price("BONDS", time.Now())
	require.EqualValues(t, 7750*9650/10000, tech, "a security not named moves with the market")
	require.EqualValues(t, 5020, bonds)
	require.Equal(t, -350, m.DayMoveBps(time.Now()))
	again, _ := m.Price("TECH", m.DayOf(1))
	require.Equal(t, yesterday, again)
	require.NotEqual(t, -350, m.DayMoveBps(m.DayOf(1)))

	require.True(t, m.Open(time.Now()), "the simulated market stays open, so that an order approved after the day can be placed")
}
