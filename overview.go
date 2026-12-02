package pgmandate

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/andreas-lindfalk/pgmandate/modules/deliveries"
	"github.com/andreas-lindfalk/pgmandate/modules/facts"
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
	Attention    []Attention
	// AttentionTotal counts all that needs attention; Attention lists the
	// newest 200 deliveries and 200 checks of it, and the waiting proposals
	// among the newest 500 whose facts were not confirmed.
	AttentionTotal int64
	Budgets        []BudgetUse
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

// Attention is a delivery or a check of facts that went wrong, or needs a
// person. Stuck: a person must act for it to end: an outcome unknown, or an
// approval never delivered.
type Attention struct {
	ProposalId uuid.UUID
	Agent      string
	Action     string
	Title      string
	// Kind is delivery_refused, delivery_not_sent, delivery_unknown,
	// check_refused, check_failed or facts (a waiting proposal whose facts
	// were not confirmed, such as a claim that disagrees).
	Kind  string
	Text  string
	Stuck bool
	At    time.Time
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
	troubled := map[uuid.UUID]bool{}
	for _, d := range recorded.Deliveries {
		a := Attention{ProposalId: d.ProposalId, Agent: names[d.AgentId], Action: d.Action, Title: d.Title, At: d.At}
		switch d.Kind {
		case deliveries.StatusRefused:
			a.Kind, a.Text = "delivery_refused", "The receiving system refused it. It is final: nothing was done, and it is not sent again."
		case deliveries.StatusNotSent:
			a.Kind, a.Text, a.Stuck = "delivery_not_sent", "Decided, and never delivered: nothing was done. Propose it again, or do it by hand.", true
		default:
			a.Kind, a.Text, a.Stuck = "delivery_unknown", "Delivered, and whether it was done is unknown: settle it once the work can no longer happen.", true
		}
		if d.Detail != "" {
			a.Text += " " + strings.ToUpper(d.Detail[:1]) + d.Detail[1:] + "."
		}
		out.Attention = append(out.Attention, a)
		troubled[d.ProposalId] = true
	}
	for _, c := range recorded.Checks {
		a := Attention{ProposalId: c.ProposalId, Agent: names[c.AgentId], Action: c.Action, Title: c.Title, At: c.At}
		if c.Kind == facts.OutcomeRefused {
			a.Kind, a.Text = "check_refused", "The checker refused the check: the system holds nothing it names, so a person decides."
		} else {
			a.Kind, a.Text = "check_failed", "The check of its facts failed: "+facts.Describe(c.Detail)+"."
		}
		out.Attention = append(out.Attention, a)
		troubled[c.ProposalId] = true
	}

	// What waits now, live, by family; a waiting proposal whose facts were
	// not confirmed, and is not listed already, needs attention too.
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
		r := proposals.ReasonFor(reason, p.ShownRisk())
		families[r.Family]++
		if r.Family == proposals.FamilyFacts && !troubled[p.Id] {
			created, _ := time.Parse(time.RFC3339Nano, p.CreatedAt)
			out.Attention = append(out.Attention, Attention{ProposalId: p.Id, Agent: names[p.AgentId], Action: p.Action, Title: p.Title, Kind: "facts", Text: r.Person, At: created})
		}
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
	slices.SortStableFunc(out.Attention, func(a, b Attention) int { return b.At.Compare(a.At) })
	facts := int64(0)
	for _, a := range out.Attention {
		if a.Kind == "facts" {
			facts++
		}
	}
	out.AttentionTotal = recorded.DeliveriesTotal + recorded.ChecksTotal + facts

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
