package agent

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate/examples/portfolio/broker"
)

// books is a reader with fixed prices.
type books struct {
	account broker.Account
	prices  map[string]int64
}

func (b books) Account() broker.Account { return b.account }
func (b books) Price(symbol string, _ time.Time) (int64, bool) {
	price, ok := b.prices[symbol]
	return price, ok
}
func (b books) History(symbol string) []int64 {
	if symbol == "TECH" {
		return []int64{7000, 7350, 7750}
	}
	return nil
}

func team() (Team, broker.Account) {
	account := broker.Account{ValueCents: 1000000, CashCents: 170000, Holdings: []broker.Holding{
		{Symbol: "TECH", Quantity: 40, PriceCents: 7750, ValueCents: 310000, WeightBps: 3100, TargetBps: 2000},
		{Symbol: "BONDS", Quantity: 40, PriceCents: 5000, ValueCents: 200000, WeightBps: 2000, TargetBps: 3500},
	}}
	reader := books{account: account, prices: map[string]int64{"TECH": 7750, "BONDS": 5000, "MARIN": 2540}}
	return Team{Models: map[string]Model{Researcher: Scripted{}, Skeptic: Scripted{}}, Reader: reader}, account
}

func TestTheDebateTravelsWithTheOrder(t *testing.T) {
	team, account := team()
	idea := Idea{Key: "trim", Action: broker.ActionSell, Symbol: "TECH", Quantity: 15, Title: "Trim the technology fund",
		Researcher: "It ran up to 31%.", Skeptic: "Agreed.", Read: []Evidence{{Source: "news wire", Ref: "item 1", Summary: "Tech rallies."}}}
	draft, err := team.Work(context.Background(), idea, account, nil)
	require.NoError(t, err)

	// The Trader's order: the price now as its limit, and on a sale the
	// count of the snapshot this line of work read, stale or not.
	require.Equal(t, "TECH", draft.Order.Symbol)
	require.EqualValues(t, 15, draft.Order.Quantity)
	require.EqualValues(t, 7750, draft.Order.LimitPriceCents)
	require.NotNil(t, draft.Order.HeldQty)
	require.EqualValues(t, 40, *draft.Order.HeldQty)

	// Who said what, in order; the Researcher's case is the rationale.
	who := []string{}
	for _, line := range draft.Lines {
		who = append(who, line.Who)
	}
	require.Equal(t, []string{Researcher, Skeptic, Tester, Trader}, who)
	require.Equal(t, "It ran up to 31%.", draft.Rationale())
	// The Tester's numbers are worked out, not written down.
	require.Equal(t, "TECH is up 10.7% over two weeks; it is 31.0% of the account and would be 19.3%, against a target of 20.0%. The order is worth €1,162.50.", draft.Lines[2].Text)
	require.Equal(t, "Sell 15 TECH at up to €77.50 a share: €1,162.50.", draft.Lines[3].Text)

	// What the Researcher read comes first, then the Skeptic and the Tester.
	require.Len(t, draft.Evidence, 3)
	require.Equal(t, "news wire", draft.Evidence[0].Source)
	require.Equal(t, "Agreed.", draft.Evidence[1].Summary)
	require.Equal(t, draft.Lines[2].Text, draft.Evidence[2].Summary)
}

func TestABuyInEurosIsTheNearestWholeNumberOfShares(t *testing.T) {
	team, account := team()
	for euros, shares := range map[int64]int64{400: 8, 180: 7, 190: 7, 200: 8} {
		symbol := "MARIN"
		if euros == 400 {
			symbol = "BONDS"
		}
		draft, err := team.Work(context.Background(), Idea{Key: "buy", Action: broker.ActionBuy, Symbol: symbol, Euros: euros, Researcher: "r", Skeptic: "s"}, account, nil)
		require.NoError(t, err)
		require.Equal(t, shares, draft.Order.Quantity, "€%d of %s", euros, symbol)
		require.Nil(t, draft.Order.HeldQty, "a buy claims no count")
	}

	_, err := team.Work(context.Background(), Idea{Key: "none", Action: broker.ActionBuy, Symbol: "MARIN", Euros: 5, Researcher: "r", Skeptic: "s"}, account, nil)
	require.ErrorContains(t, err, "no shares")
	_, err = team.Work(context.Background(), Idea{Key: "unknown", Action: broker.ActionBuy, Symbol: "NOPE", Euros: 100, Researcher: "r", Skeptic: "s"}, account, nil)
	require.ErrorContains(t, err, "no price")
	_, err = Team{Models: map[string]Model{Researcher: Scripted{}}, Reader: team.Reader}.Work(context.Background(), Idea{Symbol: "MARIN", Euros: 100}, account, nil)
	require.ErrorContains(t, err, "no model for the skeptic")
}

func TestWhenAProposalHasSettled(t *testing.T) {
	require.False(t, Proposal{Status: "pending", Facts: "checking"}.Settled(), "the broker is still being asked")
	require.False(t, Proposal{Status: "pending"}.Settled(), "nothing says yet why it waits")
	require.True(t, Proposal{Status: "pending", Skipped: "condition_not_met", Facts: "attested"}.Settled())
	require.True(t, Proposal{Status: "pending", Skipped: "facts_missing", Facts: "failed"}.Settled())
	require.True(t, Proposal{Status: "executed"}.Settled())
	require.True(t, Proposal{Status: "would_allow"}.Settled())

	var p Proposal
	require.False(t, p.Delivered())
	p.Delivery = &struct {
		Status string `json:"status"`
		Error  string `json:"error"`
	}{Status: "pending"}
	require.False(t, p.Delivered())
	p.Delivery.Status = "done"
	require.True(t, p.Delivered())
}

func TestMoneyAndPercentAsAPersonReadsThem(t *testing.T) {
	require.Equal(t, "€400", Euros(40000))
	require.Equal(t, "€1,162.50", Euros(116250))
	require.Equal(t, "€12,345,678.09", Euros(1234567809))
	require.Equal(t, "-€0.05", Euros(-5))
	require.Equal(t, "31.0%", percent(3100))
	require.Equal(t, "-3.5%", percent(-350))
	require.Equal(t, "0.0%", percent(4))
}
