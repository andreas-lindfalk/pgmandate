// Package agent is the example's trading agent: one agent towards
// pgmandate, with one token, and inside it four sub-agents that work an
// idea through.
//
//   - The Researcher has the idea and makes the case for it.
//   - The Skeptic argues against it.
//   - The Tester checks it against two weeks of prices and Maya's target
//     mix. Its numbers are code, not a model's.
//   - The Trader turns what the others agreed on into an order, and is the
//     only one that talks to pgmandate.
//
// Their debate travels with the order: the Researcher's case is the
// proposal's rationale, and the Skeptic's objection and the Tester's
// result are its evidence. A person who decides sees the argument inside
// the agent, marked as the agent's own claims, beside what the broker
// confirmed.
//
// None of this is pgmandate. How sub-agents talk and which model each one
// runs on are the agent's own business: pgmandate sees one agent and what
// it proposes.
package agent

import (
	"context"
	"fmt"
	"time"

	"github.com/andreas-lindfalk/pgmandate/examples/portfolio/broker"
)

// The sub-agents.
const (
	Researcher = "researcher"
	Skeptic    = "skeptic"
	Tester     = "tester"
	Trader     = "trader"
)

// Line is one thing a sub-agent said.
type Line struct {
	Who  string `json:"who"`
	Text string `json:"text"`
}

// Model is what a sub-agent thinks with. Given its role and what was said
// so far about an idea, it says its part.
type Model interface {
	// Name is shown beside what it says, such as "scripted".
	Name() string
	Say(ctx context.Context, role string, idea Idea, said []Line) (string, error)
}

// Scripted is a model that says what the scenario wrote for it. It calls
// nothing, needs no key, and says the same every run.
type Scripted struct{}

func (Scripted) Name() string { return "scripted" }

func (Scripted) Say(_ context.Context, role string, idea Idea, _ []Line) (string, error) {
	switch role {
	case Researcher:
		return idea.Researcher, nil
	case Skeptic:
		return idea.Skeptic, nil
	}
	return "", fmt.Errorf("agent: the scenario has no line for the %s", role)
}

// Evidence is something a sub-agent looked at, as a proposal carries it.
type Evidence struct {
	Source  string `json:"source"`
	Ref     string `json:"ref,omitempty"`
	Summary string `json:"summary"`
}

// Idea is one idea the agent works through, as the scenario gives it: what
// to trade, and what the Researcher and the Skeptic say about it when the
// models are scripted.
type Idea struct {
	Key    string `json:"key"`
	Action string `json:"action"`
	Symbol string `json:"symbol"`
	// Quantity is how many shares; Euros, when Quantity is 0, about how
	// much to buy at the price now, in whole shares.
	Quantity int64  `json:"quantity,omitempty"`
	Euros    int64  `json:"euros,omitempty"`
	Title    string `json:"title"`
	// Researcher and Skeptic are their scripted lines.
	Researcher string `json:"researcher"`
	Skeptic    string `json:"skeptic"`
	// Read is extra material the Researcher read and quotes, such as a
	// news item.
	Read []Evidence `json:"read,omitempty"`
	// DaysAgo replays an idea of a past day, in a dry run: the facts are
	// then asked as of that day.
	DaysAgo int `json:"daysAgo,omitempty"`
	// StaleSnapshot makes this line of work use the account as it read it
	// earlier in the day, not as it is now.
	StaleSnapshot bool `json:"staleSnapshot,omitempty"`
}

// Reader is what the agent can read: the account at the broker, and the
// market's prices. It can change neither.
type Reader interface {
	Account() broker.Account
	Price(symbol string, at time.Time) (int64, bool)
	History(symbol string) []int64
}

// Draft is an order the team agreed to propose, with its debate.
type Draft struct {
	Idea     Idea
	Order    broker.Order
	Title    string
	Lines    []Line
	Evidence []Evidence
	// AsOf is the past instant a replayed idea is checked as of.
	AsOf *time.Time
}

// Rationale is the Researcher's case, which the proposal carries as the
// agent's account of why.
func (d Draft) Rationale() string {
	for _, line := range d.Lines {
		if line.Who == Researcher {
			return line.Text
		}
	}
	return ""
}

// Team is the four sub-agents.
type Team struct {
	// Models are the Researcher's and the Skeptic's; the Tester computes,
	// and the Trader is code.
	Models map[string]Model
	Reader Reader
}

// Work takes an idea through the team and returns the order to propose.
// snapshot is the account as this line of work last read it.
func (t Team) Work(ctx context.Context, idea Idea, snapshot broker.Account, asOf *time.Time) (Draft, error) {
	draft := Draft{Idea: idea, Title: idea.Title, AsOf: asOf}
	for _, role := range []string{Researcher, Skeptic} {
		model, ok := t.Models[role]
		if !ok {
			return Draft{}, fmt.Errorf("agent: no model for the %s", role)
		}
		text, err := model.Say(ctx, role, idea, draft.Lines)
		if err != nil {
			return Draft{}, err
		}
		draft.Lines = append(draft.Lines, Line{Who: role, Text: text})
	}
	at := snapshot.At
	if asOf != nil {
		at = *asOf
	}
	price, ok := t.Reader.Price(idea.Symbol, at)
	if !ok {
		return Draft{}, fmt.Errorf("agent: no price for %s", idea.Symbol)
	}
	quantity := idea.Quantity
	if quantity == 0 {
		// The whole number of shares nearest to that much money.
		quantity = (idea.Euros*100 + price/2) / price
	}
	if quantity <= 0 {
		return Draft{}, fmt.Errorf("agent: idea %s is for no shares", idea.Key)
	}
	draft.Order = broker.Order{Symbol: idea.Symbol, Quantity: quantity, LimitPriceCents: price}
	if idea.Action == broker.ActionSell {
		held := snapshot.Held(idea.Symbol)
		draft.Order.HeldQty = &held
	}
	tested := t.test(idea, draft.Order, snapshot)
	draft.Lines = append(draft.Lines, Line{Who: Tester, Text: tested})
	draft.Lines = append(draft.Lines, Line{Who: Trader, Text: orderText(idea.Action, draft.Order)})

	draft.Evidence = append(draft.Evidence, idea.Read...)
	draft.Evidence = append(draft.Evidence,
		Evidence{Source: "skeptic", Ref: "the agent's own debate", Summary: draft.Lines[1].Text},
		Evidence{Source: "tester", Ref: "two weeks of prices and the target mix", Summary: tested},
	)
	return draft, nil
}

// test is the Tester's part: the idea against two weeks of prices and the
// target mix, worked out in code.
func (t Team) test(idea Idea, order broker.Order, snapshot broker.Account) string {
	history := t.Reader.History(idea.Symbol)
	move := "no price history"
	if len(history) > 1 && history[0] > 0 {
		bps := (history[len(history)-1] - history[0]) * 10000 / history[0]
		direction := "up"
		if bps < 0 {
			direction, bps = "down", -bps
		}
		move = fmt.Sprintf("%s is %s %s over two weeks", idea.Symbol, direction, percent(bps))
	}
	holding := snapshot.Holding(idea.Symbol)
	value := order.Quantity * order.LimitPriceCents
	after := holding.ValueCents + value
	if idea.Action == broker.ActionSell {
		after = max(holding.ValueCents-value, 0)
	}
	weightAfter := int64(0)
	if snapshot.ValueCents > 0 {
		weightAfter = after * 10000 / snapshot.ValueCents
	}
	mix := fmt.Sprintf("it is %s of the account and would be %s", percent(holding.WeightBps), percent(weightAfter))
	if holding.TargetBps > 0 {
		mix += fmt.Sprintf(", against a target of %s", percent(holding.TargetBps))
	}
	return fmt.Sprintf("%s; %s. The order is worth %s.", move, mix, Euros(value))
}

func orderText(action string, order broker.Order) string {
	verb := "Buy"
	if action == broker.ActionSell {
		verb = "Sell"
	}
	return fmt.Sprintf("%s %d %s at up to %s a share: %s.", verb, order.Quantity, order.Symbol, Euros(order.LimitPriceCents), Euros(order.Quantity*order.LimitPriceCents))
}

// percent writes hundredths of a percent as a percentage.
func percent(bps int64) string {
	sign := ""
	if bps < 0 {
		sign, bps = "-", -bps
	}
	return fmt.Sprintf("%s%d.%d%%", sign, bps/100, bps%100/10)
}

// Euros writes cents as euros.
func Euros(cents int64) string {
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	whole := fmt.Sprintf("%d", cents/100)
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	if cents%100 == 0 {
		return sign + "€" + whole
	}
	return fmt.Sprintf("%s€%s.%02d", sign, whole, cents%100)
}
