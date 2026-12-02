package day

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	portfolio "github.com/andreas-lindfalk/pgmandate/examples/portfolio"
	"github.com/andreas-lindfalk/pgmandate/examples/portfolio/broker"
	"github.com/andreas-lindfalk/pgmandate/examples/webhook"
)

// TestAfterTheDayTheBrokersAnswersToTheViewerShow holds the page's last
// part: once the day is over, an order the viewer approves as Maya shows
// on the page as the broker placed or refused it, and the account with it.
func TestAfterTheDayTheBrokersAnswersToTheViewerShow(t *testing.T) {
	scenario, err := portfolio.LoadScenario()
	require.NoError(t, err)
	// No pgmandate is running: the page's part is what is tested here.
	d, err := New(Config{PgmandateUrl: "http://127.0.0.1:1", Binary: "pgmandate", BrokerUrl: "http://127.0.0.1:1", WorkDir: t.TempDir(), Scenario: scenario, Seed: 7})
	require.NoError(t, err)
	state := d.Feed.State()
	require.Len(t, state.Moments, 8)
	require.Equal(t, "practice", state.AgentMode)
	require.EqualValues(t, 1000000, state.OpeningValueCents)
	require.NotNil(t, state.Moments[0].Beats, "an empty list, not null, for the page")

	d.waiting = 4
	seen := d.after()
	state = d.Feed.State()
	require.Len(t, state.Moments, 9)
	last := state.Moments[8]
	require.Equal(t, "running", last.State)
	require.Contains(t, last.Summary, "4 proposals still wait")
	require.NotEmpty(t, last.Without)

	deliver := func(action string, payload any) {
		encoded, err := json.Marshal(payload)
		require.NoError(t, err)
		var received webhook.Received
		received.Payload.Proposal.Id = uuid.New()
		received.Payload.Proposal.Action = action
		received.Payload.Proposal.Payload = encoded
		_, _ = d.broker.Deliver(received)
	}
	// The viewer approves the trim, the large buy the headline asked for,
	// as the scenario has it, and the watchlist. The market is where the
	// bad day left it.
	badDay, err := scenario.Moment("badday")
	require.NoError(t, err)
	d.market.Move(badDay.Market.MoveBps, badDay.Market.BySymbol)
	headline, err := scenario.Moment("headline")
	require.NoError(t, err)
	asked, err := headline.Idea("zyx-headline")
	require.NoError(t, err)
	const limit = 800 // ZYX's price when the agent proposed it
	quantity := asked.Euros * 100 / limit
	price, _ := d.market.Price("ZYX", time.Now())
	// The page promises that this one is refused for lack of cash: it must
	// cost more than the account holds when the day ends.
	var golden Record
	recorded, err := os.ReadFile("../testdata/day.golden.json")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(recorded, &golden))
	world, _ := d.market.Price("WORLD", time.Now())
	require.Greater(t, quantity*price, golden.Final.CashCents+5*world, "the headline's order costs more than the cash the day ends with, the waiting sale's proceeds included")

	deliver(broker.ActionSell, broker.Order{Symbol: "WORLD", Quantity: 5, LimitPriceCents: 9000})
	deliver(broker.ActionBuy, broker.Order{Symbol: "ZYX", Quantity: quantity, LimitPriceCents: limit})
	deliver(broker.ActionWatchlist, map[string]string{"symbol": "ZYX"})
	seen = d.watchOnce(context.Background(), seen)
	require.Equal(t, 3, seen)

	state = d.Feed.State()
	beats := state.Moments[8].Beats
	require.Len(t, beats, 3)
	require.Equal(t, "ok", beats[0].Tone)
	require.NotNil(t, beats[0].Fill)
	require.EqualValues(t, 5, beats[0].Fill.Quantity)
	require.Equal(t, "stop", beats[1].Tone)
	require.Contains(t, beats[1].Text, "does not hold that much cash")
	require.Contains(t, beats[2].Text, "ZYX is on the watchlist")
	require.EqualValues(t, 23, state.Account.Held("WORLD"), "the page's account follows the broker's")
	require.Contains(t, state.Account.Watchlist, "ZYX")

	// Looking again shows nothing twice.
	require.Equal(t, 3, d.watchOnce(context.Background(), seen))
	require.Len(t, d.Feed.State().Moments[8].Beats, 3)
}
