package pgmandate

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/andreas-lindfalk/pgmandate/modules/deliveries"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
)

// Overview is what happened in a tenant in a window, in one place
// (docs/design-overview.md): per action and per agent, what waits now and
// why, what needs a person's attention, and which budgets are nearly spent.
type Overview struct {
	Since, Until time.Time
	Actions      []OverviewRow
	Agents       []OverviewRow
	// Waiting is every live proposal waiting for a person now, by family;
	// WaitingTotal counts them all, Waiting the newest 500 by family.
	Waiting      []WaitingFamily
	WaitingTotal int64
	// Attention is what a person must follow up for a delivery to end, the
	// oldest first, cut at 200; AttentionTotal counts all of it.
	Attention      []Attention
	AttentionTotal int64
	// Groups count what needs attention by kind, next step, action and
	// receiver: what a person must follow up, and what went wrong in the
	// window with nothing left to do in pgmandate.
	Groups  []AttentionGroup
	Budgets []BudgetUse
	// ExamplesNotHolding are the mandates in force with an example that no
	// longer holds against the actions as they are now
	// (docs/design-try-second-round.md, 6).
	ExamplesNotHolding []ExamplesNotHolding
}

// ExamplesNotHolding is a mandate in force with examples that no longer
// hold, as judged now.
type ExamplesNotHolding struct {
	Mandate  Mandate
	Examples []ExampleResult
}

// AttentionGroup is what needs attention of one kind, next step, action and
// receiver host, counted: one line for what one outage left behind. Kind is
// delivery_unknown, delivery_not_sent, delivery_refused, check_refused or
// check_failed. NextStep is settle or send_again for what a person must act
// on, and empty for what is final; Ready counts those a person can act on
// now (an unknown outcome once it may be settled).
type AttentionGroup struct {
	Kind, NextStep, Action, Host string
	Count, Ready                 int64
	Oldest, Newest               time.Time
	// Detail is the newest failure recorded, such as a receiver that could
	// not be reached.
	Detail string
}

// OverviewRow is what one action, or one agent, did in the window. Live
// proposals are counted by what became of them; dry runs apart.
type OverviewRow struct {
	// Key is the action's key or the agent's id; Name the agent's name.
	Key, Name string
	Proposed  int64
	// Automatic ran without a person, under a mandate.
	Automatic int64
	Approved  int64
	Rejected  int64
	Waiting   int64
	// Ended expired or was withdrawn.
	Ended            int64
	DryRuns          int64
	FailedDeliveries int64
	LastSeen         time.Time
}

// WaitingFamily is how many live proposals wait for a person for reasons of
// one family; Family empty is those no execution has looked at yet.
type WaitingFamily struct {
	Family string
	Label  string
	Count  int64
}

// Attention is a delivery a person must act on for it to end
// (mandate.delivery_needs_person). NextStep is settle, for an outcome that
// is unknown (Kind delivery_unknown), from Until; or send_again, for one
// never sent (Kind delivery_not_sent), until Until. Host is the receiver's.
type Attention struct {
	ProposalId uuid.UUID
	Agent      string
	Action     string
	Title      string
	Kind       string
	NextStep   string
	Text       string
	Host       string
	Until      time.Time
	At         time.Time
}

// BudgetUse is a mandate in force that has used most of its month's budget.
type BudgetUse struct {
	Mandate mandates.Mandate
	Used    int64
}

// nearlySpent is the share of a month's budget from which a mandate is
// said to be nearly spent.
const nearlySpent = 0.8

// Overview works out the overview of the window [since, until) for the
// tenant in scope.
func (k *Kernel) Overview(ctx context.Context, since, until time.Time) (Overview, error) {
	out := Overview{Since: since, Until: until, Actions: []OverviewRow{}, Agents: []OverviewRow{}, Waiting: []WaitingFamily{}, Attention: []Attention{}, Budgets: []BudgetUse{}}
	agentList, err := k.Agents.List(ctx)
	if err != nil {
		return out, err
	}
	names := map[uuid.UUID]string{}
	for _, a := range agentList {
		names[a.Id] = a.Name
	}
	recorded, err := k.Proposals.Overview(ctx, since, until)
	if err != nil {
		return out, err
	}

	byAction, byAgent := map[string]*OverviewRow{}, map[string]*OverviewRow{}
	row := func(rows map[string]*OverviewRow, key, name string) *OverviewRow {
		if r, ok := rows[key]; ok {
			return r
		}
		r := &OverviewRow{Key: key, Name: name}
		rows[key] = r
		return r
	}
	for _, c := range recorded.Counts {
		for _, r := range []*OverviewRow{row(byAction, c.Action, ""), row(byAgent, c.AgentId.String(), names[c.AgentId])} {
			if c.Newest.After(r.LastSeen) {
				r.LastSeen = c.Newest
			}
			if c.DryRun {
				r.DryRuns += c.N
				continue
			}
			r.Proposed += c.N
			switch c.Status {
			case proposals.StatusExecuted:
				r.Automatic += c.N
			case proposals.StatusApproved:
				r.Approved += c.N
			case proposals.StatusRejected:
				r.Rejected += c.N
			case proposals.StatusPending:
				r.Waiting += c.N
			default:
				r.Ended += c.N
			}
		}
	}
	for _, f := range recorded.FailedDeliveries {
		row(byAction, f.Action, "").FailedDeliveries += f.N
		row(byAgent, f.AgentId.String(), names[f.AgentId]).FailedDeliveries += f.N
	}
	for _, f := range recorded.FollowUp {
		a := Attention{ProposalId: f.ProposalId, Agent: names[f.AgentId], Action: f.Action, Title: f.Title, Host: hostOf(f.Url), At: f.At}
		if f.Status == deliveries.StatusUnknown {
			a.Kind, a.NextStep, a.Until = "delivery_unknown", "settle", f.SettlesFrom
			a.Text = "Delivered, and whether " + a.Host + " did it is unknown. Check there, then settle it on the proposal."
		} else {
			a.Kind, a.NextStep, a.Until = "delivery_not_sent", "send_again", f.SendsUntil
			a.Text = "It never reached " + a.Host + ", so nothing was done. Send it again once the receiver is back."
		}
		if f.Detail != "" {
			a.Text += " The last failure: " + f.Detail + "."
		}
		out.Attention = append(out.Attention, a)
	}
	for _, g := range recorded.Groups {
		out.Groups = append(out.Groups, AttentionGroup{Kind: g.Kind, NextStep: g.NextStep, Action: g.Action, Host: g.Host, Count: g.N, Ready: g.Ready, Oldest: g.Oldest, Newest: g.Newest, Detail: g.Detail})
		if g.NextStep != "" {
			out.AttentionTotal += g.N
		}
	}

	// What waits now, live, by family. A waiting proposal whose facts were
	// not confirmed is a person's to decide, in the inbox: counted here in
	// its family, not listed again.
	live := false
	if out.WaitingTotal, err = k.Proposals.Count(ctx, proposals.StatusPending, &live, false); err != nil {
		return out, err
	}
	waiting, err := k.Proposals.List(ctx, proposals.Filter{Status: proposals.StatusPending, DryRun: &live})
	if err != nil {
		return out, err
	}
	reasons, err := k.WaitReasons(ctx, waiting)
	if err != nil {
		return out, err
	}
	families := map[string]int64{}
	for _, p := range waiting {
		reason := reasons[p.Id]
		if reason == "" {
			families[""]++
			continue
		}
		families[proposals.ReasonFor(reason, p.ShownRisk()).Family]++
	}
	for _, family := range append(slices.Clone(proposals.Families), "") {
		if n := families[family]; n > 0 {
			label := proposals.FamilyLabel(family)
			if family == "" {
				label = "Not yet looked at"
			}
			out.Waiting = append(out.Waiting, WaitingFamily{Family: family, Label: label, Count: n})
		}
	}
	// Budgets nearly spent this month.
	inForce, err := k.Mandates.List(ctx, false)
	if err != nil {
		return out, err
	}
	ids := make([]uuid.UUID, 0, len(inForce))
	for _, m := range inForce {
		ids = append(ids, m.Id)
	}
	spent, err := k.Mandates.SpentFor(ctx, ids)
	if err != nil {
		return out, err
	}
	for _, m := range inForce {
		if m.BudgetCount > 0 && float64(spent[m.Id]) >= nearlySpent*float64(m.BudgetCount) {
			out.Budgets = append(out.Budgets, BudgetUse{Mandate: m, Used: spent[m.Id]})
		}
	}
	// Examples an action defined since, made stricter, no longer holds.
	judged, err := k.JudgeExamples(ctx, inForce)
	if err != nil {
		return out, err
	}
	out.ExamplesNotHolding = []ExamplesNotHolding{}
	for _, m := range inForce {
		var notHolding []ExampleResult
		for _, r := range judged[m.Id] {
			if !r.Holds() {
				notHolding = append(notHolding, r)
			}
		}
		if len(notHolding) > 0 {
			out.ExamplesNotHolding = append(out.ExamplesNotHolding, ExamplesNotHolding{Mandate: m, Examples: notHolding})
		}
	}

	for _, r := range byAction {
		out.Actions = append(out.Actions, *r)
	}
	for _, r := range byAgent {
		out.Agents = append(out.Agents, *r)
	}
	slices.SortFunc(out.Actions, func(a, b OverviewRow) int { return strings.Compare(a.Key, b.Key) })
	slices.SortFunc(out.Agents, func(a, b OverviewRow) int { return strings.Compare(a.Name+a.Key, b.Name+b.Key) })
	return out, nil
}

// hostOf is the host of a receiver's address, as a person names the system;
// "the receiver" when the address has none to read, never the address as it
// is, which may hold a user and password.
func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return "the receiver"
}
