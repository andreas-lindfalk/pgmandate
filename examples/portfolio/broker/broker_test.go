package broker

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate/examples/portfolio/market"
	"github.com/andreas-lindfalk/pgmandate/examples/webhook"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

func open() (*market.Market, *Broker) {
	m := market.New(time.Now(), 7)
	return m, New(m, Opening{
		CashCents: 170000,
		Positions: map[string]int64{"TECH": 40, "WORLD": 28, "BONDS": 40, "KELDER": 10},
		Watchlist: []string{"WORLD", "BONDS", "TECH", "KELDER", "MARIN", "SOLVIK"},
		TargetBps: map[string]int64{"WORLD": 2500, "BONDS": 3500, "TECH": 2000},
	})
}

func check(t *testing.T, b *Broker, action string, order Order, asOf *time.Time) (Facts, map[string]string) {
	t.Helper()
	payload, err := json.Marshal(order)
	require.NoError(t, err)
	facts, refusal, err := b.Check(context.Background(), sign.Check{ProposalId: uuid.NewString(), Action: action, Payload: payload, AsOf: asOf})
	require.NoError(t, err)
	if refusal != nil {
		return Facts{}, refusal.(map[string]string)
	}
	return facts.(Facts), nil
}

func deliver(b *Broker, action string, payload any) (any, error) {
	encoded, _ := json.Marshal(payload)
	var received webhook.Received
	received.Payload.Proposal.Id = uuid.New()
	received.Payload.Proposal.Action = action
	received.Payload.Proposal.Payload = encoded
	return b.Deliver(received)
}

func TestTheAccountOpensAtAMillionCents(t *testing.T) {
	_, b := open()
	account := b.Account()
	require.EqualValues(t, 1000000, account.ValueCents)
	require.EqualValues(t, 3100, account.Holding("TECH").WeightBps)
	require.EqualValues(t, 2000, account.Holding("TECH").TargetBps)
	require.EqualValues(t, 40, account.Held("TECH"))
	require.Zero(t, account.Held("MARIN"))
	require.Contains(t, account.Watchlist, "MARIN")
	require.NotContains(t, account.Watchlist, "ZYX")
}

func TestABuyIsConfirmedFromTheBooks(t *testing.T) {
	_, b := open()
	facts, refusal := check(t, b, ActionBuy, Order{Symbol: "BONDS", Quantity: 8, LimitPriceCents: 5000}, nil)
	require.Nil(t, refusal)
	require.Equal(t, Facts{
		MarketOpen: true, OnWatchlist: true, AssetClass: market.ClassBondFund, OrderValueCents: 40000, CashAfterCents: 130000,
		WeightBps: 2000, WeightAfterBps: 2400, MovesTowardPlan: true,
	}, facts)

	// A fund already over its target does not move toward the plan, and a
	// security off the watchlist is said to be.
	over, _ := check(t, b, ActionBuy, Order{Symbol: "TECH", Quantity: 1, LimitPriceCents: 7750}, nil)
	require.False(t, over.MovesTowardPlan)
	zyx, _ := check(t, b, ActionBuy, Order{Symbol: "ZYX", Quantity: 25, LimitPriceCents: 800}, nil)
	require.False(t, zyx.OnWatchlist)
	require.Equal(t, market.ClassStock, zyx.AssetClass)

	_, refusal = check(t, b, ActionBuy, Order{Symbol: "NOPE", Quantity: 1, LimitPriceCents: 1}, nil)
	require.Equal(t, "not_found", refusal["code"], "a security it does not know is refused, not guessed")
	// An order out of range is refused before any arithmetic: a quantity
	// large enough to wrap 64 bits would otherwise read as an order worth
	// nothing, and pass every limit.
	for name, order := range map[string]Order{
		"no shares":        {Symbol: "BONDS", Quantity: 0, LimitPriceCents: 1},
		"a wrapping count": {Symbol: "BONDS", Quantity: 1 << 61, LimitPriceCents: 5000},
		"a wrapping limit": {Symbol: "BONDS", Quantity: 8, LimitPriceCents: 1 << 61},
		"no limit":         {Symbol: "BONDS", Quantity: 8},
	} {
		_, refusal = check(t, b, ActionBuy, order, nil)
		require.Equal(t, "not_found", refusal["code"], name)
	}
}

func TestASaleIsConfirmedWithTheBrokersOwnCount(t *testing.T) {
	_, b := open()
	claimed := int64(99)
	facts, _ := check(t, b, ActionSell, Order{Symbol: "TECH", Quantity: 15, LimitPriceCents: 7750, HeldQty: &claimed}, nil)
	require.NotNil(t, facts.HeldQty)
	require.EqualValues(t, 40, *facts.HeldQty, "the books' count, whatever the agent claims")
	require.EqualValues(t, 3750, facts.SellFractionBps)
	require.EqualValues(t, 3100, facts.WeightBps)
	require.EqualValues(t, 1938, facts.WeightAfterBps, "19.375%, rounded up: a share a mandate caps never reads as less than it is")
	require.EqualValues(t, 116250, facts.OrderValueCents)
	require.EqualValues(t, 286250, facts.CashAfterCents)

	none, _ := check(t, b, ActionSell, Order{Symbol: "MARIN", Quantity: 3, LimitPriceCents: 2500}, nil)
	require.EqualValues(t, 0, *none.HeldQty)
	require.EqualValues(t, 10000, none.SellFractionBps, "selling what is not held is selling all of it and more")
}

func TestAPastDayIsAnsweredFromThatDaysBooksAndPrices(t *testing.T) {
	m, b := open()
	_, err := deliver(b, ActionSell, Order{Symbol: "TECH", Quantity: 15, LimitPriceCents: 7000})
	require.NoError(t, err)
	now, _ := check(t, b, ActionSell, Order{Symbol: "TECH", Quantity: 5, LimitPriceCents: 7000}, nil)
	require.EqualValues(t, 25, *now.HeldQty)

	then := m.DayOf(5)
	past, _ := check(t, b, ActionSell, Order{Symbol: "TECH", Quantity: 5, LimitPriceCents: 7000}, &then)
	require.EqualValues(t, 40, *past.HeldQty, "five days ago the sale had not happened")
	price, _ := m.Price("TECH", then)
	require.EqualValues(t, 5*price, past.OrderValueCents, "at that day's price")
	require.EqualValues(t, m.DayMoveBps(then), past.MarketDayMoveBps)
}

func TestAnOrderIsPlacedAgainstTheBooksAsTheyAre(t *testing.T) {
	_, b := open()
	result, err := deliver(b, ActionBuy, Order{Symbol: "BONDS", Quantity: 8, LimitPriceCents: 5000})
	require.NoError(t, err)
	fill := result.(Fill)
	require.Equal(t, Fill{Reference: "F-0001", Side: "buy", Symbol: "BONDS", Quantity: 8, PriceCents: 5000, ValueCents: 40000}, fill)
	require.EqualValues(t, 130000, b.Account().CashCents)
	require.EqualValues(t, 48, b.Account().Held("BONDS"))

	for name, refused := range map[string]struct {
		action string
		order  Order
		reason string
	}{
		"more than the cash":       {ActionBuy, Order{Symbol: "WORLD", Quantity: 14, LimitPriceCents: 10000}, "insufficient_cash"},
		"a limit under the price":  {ActionBuy, Order{Symbol: "WORLD", Quantity: 1, LimitPriceCents: 9999}, "price_above_limit"},
		"more than is held":        {ActionSell, Order{Symbol: "KELDER", Quantity: 11, LimitPriceCents: 4000}, "insufficient_holding"},
		"a sale under its limit":   {ActionSell, Order{Symbol: "KELDER", Quantity: 1, LimitPriceCents: 4001}, "price_below_limit"},
		"a security not listed":    {ActionBuy, Order{Symbol: "NOPE", Quantity: 1, LimitPriceCents: 1}, "no_such_security"},
		"a count that would wrap":  {ActionBuy, Order{Symbol: "BONDS", Quantity: 1 << 61, LimitPriceCents: 5000}, "not_an_order"},
		"an action it has not got": {"trade.short", Order{Symbol: "WORLD", Quantity: 1, LimitPriceCents: 10000}, "unknown_action"},
	} {
		_, err := deliver(b, refused.action, refused.order)
		require.ErrorIs(t, err, webhook.ErrRefused, name)
		require.ErrorContains(t, err, refused.reason, name)
	}
	require.EqualValues(t, 130000, b.Account().CashCents, "a refused order changes nothing")

	_, err = deliver(b, ActionWatchlist, map[string]string{"symbol": "ZYX"})
	require.NoError(t, err)
	require.Contains(t, b.Account().Watchlist, "ZYX")
	_, err = deliver(b, ActionWatchlist, map[string]string{"symbol": "NOPE"})
	require.ErrorIs(t, err, webhook.ErrRefused)

	kinds := map[string]int{}
	for _, event := range b.Events() {
		kinds[event.Kind]++
	}
	require.Equal(t, map[string]int{"fill": 1, "refusal": 8, "watchlist": 1}, kinds)
}

// What a mandate bounds from above is rounded up, and what it bounds from
// below is rounded down, so that rounding never lets an order through.
func TestSharesAreRoundedAgainstTheOrder(t *testing.T) {
	require.EqualValues(t, 1000, share(100090, 1000000), "10.009% is at least 10.00%")
	require.EqualValues(t, 1001, shareUp(100090, 1000000), "and at most 10.01%, never 10.00%")
	require.EqualValues(t, 1000, shareUp(100000, 1000000), "an exact share stays exact")
	require.Zero(t, shareUp(5, 0))

	_, b := open()
	// 7 of 13 shares is 53.8%: more than half.
	_, err := deliver(b, ActionBuy, Order{Symbol: "MARIN", Quantity: 13, LimitPriceCents: 2500})
	require.NoError(t, err)
	facts, _ := check(t, b, ActionSell, Order{Symbol: "MARIN", Quantity: 7, LimitPriceCents: 2500}, nil)
	require.EqualValues(t, 5385, facts.SellFractionBps)
}
