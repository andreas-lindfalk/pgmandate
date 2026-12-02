// Package broker is the example's simulated broker: Maya's account, and the
// only thing that holds the key to it. It plays the two parts pgmandate
// asks of a system an agent changes:
//
//   - a checker (examples/checker): asked about a proposed order before any
//     mandate decides, it confirms what its own books say, as of a past day
//     when asked for one;
//   - a receiver (examples/webhook): sent a decided order, it places it
//     once, and checks cash and holdings again first.
//
// The agent may read the account (Account) and nothing more: it has no way
// to place an order but to propose one.
package broker

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/andreas-lindfalk/pgmandate/examples/portfolio/market"
	"github.com/andreas-lindfalk/pgmandate/examples/webhook"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// The actions the broker carries out.
const (
	ActionBuy       = "trade.buy"
	ActionSell      = "trade.sell"
	ActionWatchlist = "watchlist.add"
)

// Order is the payload of a trade.
type Order struct {
	Symbol          string `json:"symbol"`
	Quantity        int64  `json:"quantity"`
	LimitPriceCents int64  `json:"limit_price_cents"`
	// HeldQty is, on a sale, the shares the agent thinks it holds.
	HeldQty *int64 `json:"held_qty,omitempty"`
}

// Facts are what the broker confirms about a proposed order, from its own
// books and prices. Every comparison a mandate makes is one worked out
// here: a mandate never does arithmetic on what an agent wrote.
type Facts struct {
	MarketOpen       bool   `json:"market_open"`
	OnWatchlist      bool   `json:"on_watchlist"`
	AssetClass       string `json:"asset_class"`
	OrderValueCents  int64  `json:"order_value_cents"`
	CashAfterCents   int64  `json:"cash_after_cents"`
	WeightBps        int64  `json:"weight_bps"`
	WeightAfterBps   int64  `json:"weight_after_bps"`
	MovesTowardPlan  bool   `json:"moves_toward_plan"`
	SellFractionBps  int64  `json:"sell_fraction_bps"`
	MarketDayMoveBps int64  `json:"market_day_move_bps"`
	// HeldQty is confirmed on a sale only.
	HeldQty *int64 `json:"held_qty,omitempty"`
}

// Fill is an order the broker placed.
type Fill struct {
	Reference  string `json:"reference"`
	Side       string `json:"side"`
	Symbol     string `json:"symbol"`
	Quantity   int64  `json:"quantity"`
	PriceCents int64  `json:"price_cents"`
	ValueCents int64  `json:"value_cents"`
}

// Event is one thing the broker did, for the page and the test.
type Event struct {
	At time.Time `json:"at"`
	// Kind is check, refused_check, fill, refusal or watchlist.
	Kind       string `json:"kind"`
	ProposalId string `json:"proposalId"`
	Action     string `json:"action"`
	Order      *Order `json:"order,omitempty"`
	// AsOf is the past day a check was asked about, if it was.
	AsOf   *time.Time `json:"asOf,omitempty"`
	Facts  *Facts     `json:"facts,omitempty"`
	Fill   *Fill      `json:"fill,omitempty"`
	Reason string     `json:"reason,omitempty"`
	Symbol string     `json:"symbol,omitempty"`
}

// Holding is one position, valued at the price now.
type Holding struct {
	Symbol     string `json:"symbol"`
	Name       string `json:"name"`
	Class      string `json:"class"`
	Quantity   int64  `json:"quantity"`
	PriceCents int64  `json:"priceCents"`
	ValueCents int64  `json:"valueCents"`
	WeightBps  int64  `json:"weightBps"`
	// TargetBps is its share in Maya's target mix; 0 when it has none.
	TargetBps int64 `json:"targetBps"`
}

// Account is the account as it stands.
type Account struct {
	At         time.Time `json:"at"`
	CashCents  int64     `json:"cashCents"`
	ValueCents int64     `json:"valueCents"`
	Holdings   []Holding `json:"holdings"`
	Watchlist  []string  `json:"watchlist"`
	MarketOpen bool      `json:"marketOpen"`
	DayMoveBps int64     `json:"dayMoveBps"`
}

// Held is how many shares of a security the account holds.
func (a Account) Held(symbol string) int64 {
	for _, h := range a.Holdings {
		if h.Symbol == symbol {
			return h.Quantity
		}
	}
	return 0
}

// Holding finds a position, or an empty one.
func (a Account) Holding(symbol string) Holding {
	for _, h := range a.Holdings {
		if h.Symbol == symbol {
			return h
		}
	}
	return Holding{Symbol: symbol}
}

// Opening is the account a day starts with.
type Opening struct {
	CashCents int64
	Positions map[string]int64
	Watchlist []string
	// TargetBps is Maya's target mix, by symbol.
	TargetBps map[string]int64
}

// Broker is the simulated broker. It is safe for use from several
// goroutines.
type Broker struct {
	market *market.Market
	// opening is the account as it stood through the past two weeks: the
	// agent was in a dry run then, so nothing it proposed changed it.
	opening Opening

	mu        sync.Mutex
	cash      int64
	positions map[string]int64
	watchlist map[string]bool
	events    []Event
	fills     int
	now       func() time.Time
}

// New opens the account.
func New(m *market.Market, opening Opening) *Broker {
	b := &Broker{market: m, opening: opening, cash: opening.CashCents, positions: map[string]int64{}, watchlist: map[string]bool{}, now: time.Now}
	for symbol, quantity := range opening.Positions {
		b.positions[symbol] = quantity
	}
	for _, symbol := range opening.Watchlist {
		b.watchlist[symbol] = true
	}
	return b
}

// Account reads the account as it stands now. It is all the agent can do
// at the broker.
func (b *Broker) Account() Account {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.account(b.now(), b.cash, b.positions, b.watchlist)
}

// AccountAsOf reads the account as it stood at a past instant: the books
// of the two weeks before today, at that day's prices.
func (b *Broker) AccountAsOf(at time.Time) Account {
	watchlist := map[string]bool{}
	for _, symbol := range b.opening.Watchlist {
		watchlist[symbol] = true
	}
	return b.account(at, b.opening.CashCents, b.opening.Positions, watchlist)
}

// account values a set of books at an instant.
func (b *Broker) account(at time.Time, cash int64, positions map[string]int64, watchlist map[string]bool) Account {
	account := Account{At: at, CashCents: cash, ValueCents: cash, MarketOpen: b.market.Open(at), DayMoveBps: int64(b.market.DayMoveBps(at))}
	for _, s := range market.Securities() {
		quantity := positions[s.Symbol]
		target := b.opening.TargetBps[s.Symbol]
		if quantity == 0 && target == 0 && !watchlist[s.Symbol] {
			continue
		}
		price, _ := b.market.Price(s.Symbol, at)
		account.Holdings = append(account.Holdings, Holding{
			Symbol: s.Symbol, Name: s.Name, Class: s.Class, Quantity: quantity, PriceCents: price, ValueCents: quantity * price, TargetBps: target,
		})
		account.ValueCents += quantity * price
	}
	for i := range account.Holdings {
		account.Holdings[i].WeightBps = share(account.Holdings[i].ValueCents, account.ValueCents)
	}
	for symbol := range watchlist {
		account.Watchlist = append(account.Watchlist, symbol)
	}
	sort.Strings(account.Watchlist)
	return account
}

// The most an order can be for. The books' arithmetic is in whole cents
// in 64 bits: an order within these can never wrap it, and one beyond them
// is no order a person's account places.
const (
	MaxQuantity   = 1_000_000
	MaxPriceCents = 100_000_000
)

// share is a part of a whole in hundredths of a percent, rounded down:
// for a share a mandate wants to be at least so much.
func share(part, whole int64) int64 {
	if whole <= 0 {
		return 0
	}
	return part * 10000 / whole
}

// shareUp is the same rounded up: for a share a mandate wants to be at
// most so much, so that 10.001% never reads as 10%.
func shareUp(part, whole int64) int64 {
	if whole <= 0 {
		return 0
	}
	return (part*10000 + whole - 1) / whole
}

// Check answers a check of facts: the function examples/checker calls once
// it has verified that the check is pgmandate's and meant for this broker.
// The payload says where to look, never what is there.
func (b *Broker) Check(_ context.Context, check sign.Check) (any, any, error) {
	var order Order
	if err := json.Unmarshal(check.Payload, &order); err != nil {
		return nil, map[string]string{"code": "not_found", "detail": "the payload is not an order"}, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	at, cash, positions, watchlist := b.now(), b.cash, b.positions, b.watchlist
	if check.AsOf != nil {
		// A past day: the account as it stood then, at that day's prices.
		at, cash, positions = *check.AsOf, b.opening.CashCents, b.opening.Positions
		watchlist = map[string]bool{}
		for _, symbol := range b.opening.Watchlist {
			watchlist[symbol] = true
		}
	}
	event := Event{At: b.now(), ProposalId: check.ProposalId, Action: check.Action, Order: &order, AsOf: check.AsOf}
	facts, reason := b.facts(check.Action, order, at, cash, positions, watchlist)
	if reason != "" {
		event.Kind, event.Reason = "refused_check", reason
		b.events = append(b.events, event)
		return nil, map[string]string{"code": "not_found", "detail": reason}, nil
	}
	event.Kind, event.Facts = "check", &facts
	b.events = append(b.events, event)
	return facts, nil, nil
}

// facts works out what the books say about an order.
func (b *Broker) facts(action string, order Order, at time.Time, cash int64, positions map[string]int64, watchlist map[string]bool) (Facts, string) {
	security, ok := market.Lookup(order.Symbol)
	if !ok {
		return Facts{}, "no security " + order.Symbol
	}
	if order.Quantity <= 0 || order.Quantity > MaxQuantity || order.LimitPriceCents <= 0 || order.LimitPriceCents > MaxPriceCents {
		return Facts{}, "not an order this broker takes: its quantity or its limit is out of range"
	}
	price, _ := b.market.Price(order.Symbol, at)
	account := b.account(at, cash, positions, watchlist)
	held := positions[order.Symbol]
	target := b.opening.TargetBps[order.Symbol]
	facts := Facts{
		MarketOpen: account.MarketOpen, OnWatchlist: watchlist[order.Symbol], AssetClass: security.Class,
		WeightBps: share(held*price, account.ValueCents), MarketDayMoveBps: account.DayMoveBps,
	}
	switch action {
	case ActionBuy:
		// A buy can cost up to its limit, so that is what is counted.
		facts.OrderValueCents = order.Quantity * order.LimitPriceCents
		facts.CashAfterCents = cash - facts.OrderValueCents
		facts.WeightAfterBps = shareUp((held+order.Quantity)*price, account.ValueCents)
		facts.MovesTowardPlan = target > 0 && facts.WeightBps < target && facts.WeightAfterBps <= target
	case ActionSell:
		facts.OrderValueCents = order.Quantity * price
		facts.CashAfterCents = cash + facts.OrderValueCents
		facts.WeightAfterBps = shareUp(max(held-order.Quantity, 0)*price, account.ValueCents)
		facts.MovesTowardPlan = facts.WeightBps > target
		facts.SellFractionBps = 10000
		if held > 0 {
			facts.SellFractionBps = min(shareUp(order.Quantity, held), 10000)
		}
		facts.HeldQty = &held
	default:
		return Facts{}, "no facts for " + action
	}
	return facts, ""
}

// Deliver carries out a decided proposal: the function examples/webhook
// calls once it has verified the delivery and claimed its id, so that the
// same delivery sent again is answered as before and placed once. It
// checks the books again: a decision says an order may be placed, not that
// it still can be.
func (b *Broker) Deliver(received webhook.Received) (any, error) {
	proposal := received.Payload.Proposal
	b.mu.Lock()
	defer b.mu.Unlock()
	event := Event{At: b.now(), ProposalId: proposal.Id.String(), Action: proposal.Action}
	refuse := func(reason string) (any, error) {
		event.Kind, event.Reason = "refusal", reason
		b.events = append(b.events, event)
		return nil, fmt.Errorf("%w: %s", webhook.ErrRefused, reason)
	}
	if proposal.Action == ActionWatchlist {
		var add struct {
			Symbol string `json:"symbol"`
		}
		if err := json.Unmarshal(proposal.Payload, &add); err != nil {
			return refuse("not_a_symbol")
		}
		if _, ok := market.Lookup(add.Symbol); !ok {
			return refuse("no_such_security")
		}
		b.watchlist[add.Symbol] = true
		event.Kind, event.Symbol = "watchlist", add.Symbol
		b.events = append(b.events, event)
		return map[string]string{"watchlist": add.Symbol}, nil
	}
	var order Order
	if err := json.Unmarshal(proposal.Payload, &order); err != nil {
		return refuse("not_an_order")
	}
	event.Order = &order
	price, ok := b.market.Price(order.Symbol, b.now())
	switch {
	case !ok:
		return refuse("no_such_security")
	case order.Quantity <= 0 || order.Quantity > MaxQuantity || order.LimitPriceCents <= 0 || order.LimitPriceCents > MaxPriceCents:
		return refuse("not_an_order")
	}
	fill := Fill{Symbol: order.Symbol, Quantity: order.Quantity, PriceCents: price, ValueCents: order.Quantity * price}
	switch proposal.Action {
	case ActionBuy:
		fill.Side = "buy"
		switch {
		case price > order.LimitPriceCents:
			return refuse("price_above_limit")
		case fill.ValueCents > b.cash:
			return refuse("insufficient_cash")
		}
		b.cash -= fill.ValueCents
		b.positions[order.Symbol] += order.Quantity
	case ActionSell:
		fill.Side = "sell"
		switch {
		case order.LimitPriceCents > price:
			return refuse("price_below_limit")
		case order.Quantity > b.positions[order.Symbol]:
			return refuse("insufficient_holding")
		}
		b.cash += fill.ValueCents
		b.positions[order.Symbol] -= order.Quantity
	default:
		return refuse("unknown_action")
	}
	b.fills++
	fill.Reference = fmt.Sprintf("F-%04d", b.fills)
	event.Kind, event.Fill = "fill", &fill
	b.events = append(b.events, event)
	return fill, nil
}

// Events are what the broker has done so far, oldest first.
func (b *Broker) Events() []Event {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]Event(nil), b.events...)
}
