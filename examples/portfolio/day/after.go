package day

import (
	"context"
	"fmt"
	"time"
)

// afterKey is the page's last part: what the viewer does as Maya, once
// the day is over.
const afterKey = "yours"

// Watch keeps the page true after the day: the proposals the day left
// waiting are the viewer's to decide, as Maya, in pgmandate's own UI, and
// what the broker then does shows on the page. It returns when the
// context ends.
func (d *Day) Watch(ctx context.Context) {
	seen := d.after()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			seen = d.watchOnce(ctx, seen)
		}
	}
}

// after opens the page's last part, and returns how many of the broker's
// events are the day's own.
func (d *Day) after() int {
	seen := len(d.broker.Events())
	d.Feed.change(func(s *State) {
		s.Moments = append(s.Moments, MomentView{
			Key: afterKey, Number: len(s.Moments) + 1, Title: "Now you are Maya", Clock: "Your turn", State: "running", Beats: []Beat{},
			Summary: fmt.Sprintf("%s still wait. Open pgmandate as Maya, read each one, and approve or reject it. What the broker does with your decisions shows here.", capital(proposals(int64(d.waiting)))),
			Without: "There would be nothing left to decide. It would already have happened.",
		})
		d.current = len(s.Moments) - 1
	})
	return seen
}

// watchOnce shows what the broker did since it last looked, and returns
// how many of the broker's events it has now seen.
func (d *Day) watchOnce(ctx context.Context, seen int) int {
	events := d.broker.Events()
	for _, event := range events[min(seen, len(events)):] {
		b := Beat{Kind: "broker", ProposalId: event.ProposalId, At: event.At}
		switch event.Kind {
		case "fill":
			b.Tone, b.Fill = "ok", event.Fill
			b.Text = "You approved it, and the broker placed the order."
		case "refusal":
			b.Tone = "stop"
			b.Text = fmt.Sprintf("You approved it, and the broker refused the order: %s. A decision says an order may be placed. The broker still checks its own books.", refusals[event.Reason])
			if refusals[event.Reason] == "" {
				b.Text = "You approved it, and the broker refused the order: " + event.Reason + "."
			}
		case "watchlist":
			b.Tone, b.Text = "ok", fmt.Sprintf("You approved it, and %s is on the watchlist. The agent may now propose it under “Small ideas”, if that mandate is in force.", event.Symbol)
		default:
			// A check of facts for a new proposal: the agent is in practice
			// mode by now, and proposes nothing.
			continue
		}
		account := d.broker.Account()
		d.Feed.change(func(s *State) {
			s.Moments[d.current].Beats = append(s.Moments[d.current].Beats, b)
			s.Account = account
		})
	}
	// The mandates' counts and states, should the viewer change them.
	_ = d.refresh(ctx)
	return len(events)
}

// refusals says the broker's reasons in plain words.
var refusals = map[string]string{
	"insufficient_cash":    "the account does not hold that much cash",
	"insufficient_holding": "the account does not hold that many shares",
	"price_above_limit":    "the price is now above the order's limit",
	"price_below_limit":    "the price is now below the order's limit",
}
