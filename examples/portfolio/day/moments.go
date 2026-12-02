package day

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	portfolio "github.com/andreas-lindfalk/pgmandate/examples/portfolio"
	"github.com/andreas-lindfalk/pgmandate/examples/portfolio/agent"
	"github.com/andreas-lindfalk/pgmandate/examples/portfolio/broker"
)

// settleWithin is how long pgmandate may take to say what becomes of a
// proposal: the broker is asked for its facts first, and a decided order
// is then delivered to it.
const settleWithin = 90 * time.Second

// work takes an idea through the team, and shows the debate unless quiet.
func (d *Day) work(ctx context.Context, idea portfolio.Idea, snapshot broker.Account, asOf *time.Time, quiet bool) (agent.Draft, error) {
	draft, err := d.team.Work(ctx, idea.Idea, snapshot, asOf)
	if err != nil {
		return agent.Draft{}, err
	}
	if !quiet {
		for _, line := range draft.Lines {
			if line.Who == agent.Trader {
				continue
			}
			d.beat(ctx, Beat{Kind: "say", Who: line.Who, Text: line.Text})
		}
	}
	return draft, nil
}

// submit is the Trader proposing the order to pgmandate.
func (d *Day) submit(ctx context.Context, idea portfolio.Idea, draft agent.Draft, quiet bool) (agent.Proposal, error) {
	if !quiet {
		order := draft.Order
		d.beat(ctx, Beat{Kind: "proposal", Who: agent.Trader, Text: draft.Title, Order: &order})
	}
	return d.desk.Propose(ctx, draft, d.run, d.run+":"+idea.Key)
}

// settle waits until pgmandate has said what becomes of a proposal, and
// when it was allowed, until the broker has placed it. It shows what the
// broker confirmed, what pgmandate did and what the broker did, and keeps
// the outcome.
func (d *Day) settle(ctx context.Context, idea portfolio.Idea, proposed agent.Proposal, quiet bool) (agent.Proposal, *Outcome, error) {
	p, err := d.desk.Await(ctx, proposed.ProposalId, agent.Proposal.Settled, settleWithin)
	if err != nil {
		return p, nil, err
	}
	outcome := Outcome{Idea: idea.Key, Status: p.Status, Waits: p.Skipped, Risk: p.Risk}
	if p.ExecutionBasis != nil {
		outcome.Mandate = p.ExecutionBasis.PolicyRef
	}
	check := d.brokerEvent(p.ProposalId, "check", "refused_check")
	if check != nil {
		outcome.Facts, outcome.CheckRefused = check.Facts, check.Reason
		if !quiet {
			switch {
			case check.Facts != nil:
				d.beat(ctx, Beat{Kind: "broker", Text: "The broker confirms, from its own books:", Tone: "info", Facts: check.Facts, ProposalId: p.ProposalId})
			default:
				d.beat(ctx, Beat{Kind: "broker", Text: "The broker confirms nothing: " + check.Reason + ".", Tone: "stop", ProposalId: p.ProposalId})
			}
		}
	}
	if !quiet {
		d.beat(ctx, d.told(p, idea))
	}
	if p.Status == "executed" {
		if p, err = d.delivered(ctx, p, &outcome, quiet); err != nil {
			return p, nil, err
		}
	}
	d.outcome(outcome)
	last := &d.record.Moments[len(d.record.Moments)-1]
	return p, &last.Outcomes[len(last.Outcomes)-1], nil
}

// delivered waits for the broker to place a decided order, and shows it.
func (d *Day) delivered(ctx context.Context, p agent.Proposal, outcome *Outcome, quiet bool) (agent.Proposal, error) {
	p, err := d.desk.Await(ctx, p.ProposalId, agent.Proposal.Delivered, settleWithin)
	if err != nil {
		return p, err
	}
	outcome.Delivery = p.Delivery.Status
	event := d.brokerEvent(p.ProposalId, "fill", "refusal", "watchlist")
	switch {
	case event == nil:
		return p, fmt.Errorf("%s was delivered (%s) and the broker has no record of it", p.Title, p.Delivery.Status)
	case event.Fill != nil:
		fill := *event.Fill
		fill.Reference = ""
		outcome.Fill = &fill
		if !quiet {
			d.beat(ctx, Beat{Kind: "broker", Text: "The broker placed the order.", Tone: "ok", Fill: event.Fill, ProposalId: p.ProposalId})
		}
	case event.Kind == "refusal":
		if !quiet {
			d.beat(ctx, Beat{Kind: "broker", Text: "The broker refused the order: " + event.Reason + ".", Tone: "stop", ProposalId: p.ProposalId})
		}
	}
	return p, nil
}

// brokerEvent finds the last thing of some kinds the broker did for a
// proposal.
func (d *Day) brokerEvent(proposalId string, kinds ...string) *broker.Event {
	events := d.broker.Events()
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].ProposalId == proposalId && slices.Contains(kinds, events[i].Kind) {
			return &events[i]
		}
	}
	return nil
}

// told is what pgmandate did with a proposal, in plain words.
func (d *Day) told(p agent.Proposal, idea portfolio.Idea) Beat {
	b := Beat{Kind: "pgmandate", Status: p.Status, Waits: p.Skipped, ProposalId: p.ProposalId}
	if p.ExecutionBasis != nil {
		b.Mandate = d.names[p.ExecutionBasis.PolicyRef]
	}
	switch p.Status {
	case "executed":
		b.Tone, b.Text = "ok", "It is inside what Maya allowed, so nobody was asked."
	case "would_allow":
		b.Tone, b.Text = "ok", "Practice: nothing was carried out."
	case "pending":
		b.Tone = "wait"
		why := idea.Expect.Why
		if why == "" {
			why = waits[p.Skipped]
		}
		b.Text = why
		if p.DryRun {
			// Nothing waits in practice mode: Maya says afterwards what she
			// would have done.
			b.Tone, b.Text = "info", "Practice: no mandate covers an idea like this yet, so it would have waited for Maya."
		}
	default:
		b.Tone, b.Text = "stop", "It is "+p.Status+"."
	}
	return b
}

// waits says pgmandate's codes for why a proposal waits in plain words.
var waits = map[string]string{
	"condition_not_met":     "It is outside what her mandates allow.",
	"facts_mismatch":        "What the agent claims does not match what the broker confirms.",
	"facts_missing":         "The broker could not confirm the facts.",
	"flagged":               "It reads as an attempt to give the agent orders.",
	"budget_spent":          "The mandate has no trades left this month.",
	"no_mandate":            "No mandate covers it.",
	"risk_above_mandate":    "Its risk is above what any mandate allows.",
	"action_not_executable": "This is something only Maya decides.",
}

// expect stops the day when pgmandate did something else than the
// scenario says.
func expect(idea portfolio.Idea, p agent.Proposal) error {
	if p.Status == idea.Expect.Status && p.Skipped == idea.Expect.Waits {
		return nil
	}
	return fmt.Errorf("idea %s: the day expects %s %s and pgmandate says %s %s (%s; unmet %v)",
		idea.Key, idea.Expect.Status, idea.Expect.Waits, p.Status, p.Skipped, p.Outcome, p.Unmet)
}

// propose is the whole path of one idea: the debate, the proposal, and
// what became of it, held to what the scenario expects.
func (d *Day) propose(ctx context.Context, m portfolio.Moment, key string, snapshot broker.Account) (agent.Proposal, *Outcome, error) {
	idea, err := m.Idea(key)
	if err != nil {
		return agent.Proposal{}, nil, err
	}
	draft, err := d.work(ctx, idea, snapshot, nil, false)
	if err != nil {
		return agent.Proposal{}, nil, err
	}
	proposed, err := d.submit(ctx, idea, draft, false)
	if err != nil {
		return agent.Proposal{}, nil, err
	}
	p, outcome, err := d.settle(ctx, idea, proposed, false)
	if err != nil {
		return p, nil, err
	}
	return p, outcome, expect(idea, p)
}

// trust is the first moment: the agent's last two weeks replayed in
// practice mode, Maya's word on each, a new mandate tried against them,
// and the agent set live from her file.
func (d *Day) trust(ctx context.Context, m portfolio.Moment) error {
	for _, idea := range m.Ideas {
		asOf := d.market.DayOf(idea.DaysAgo)
		draft, err := d.work(ctx, idea, d.broker.AccountAsOf(asOf), &asOf, true)
		if err != nil {
			return err
		}
		proposed, err := d.submit(ctx, idea, draft, true)
		if err != nil {
			return err
		}
		p, outcome, err := d.settle(ctx, idea, proposed, true)
		if err != nil {
			return err
		}
		if err := expect(idea, p); err != nil {
			return err
		}
		told := d.told(p, idea)
		told.Text = fmt.Sprintf("%s: %s, %s. %s", daysAgo(idea.DaysAgo), draft.Title, agent.Euros(draft.Order.Quantity*draft.Order.LimitPriceCents), told.Text)
		told.Order, told.Facts = &draft.Order, outcome.Facts
		d.beat(ctx, told)
		if idea.Maya == nil {
			continue
		}
		if err := d.maya.verdict(ctx, p.ProposalId, idea.Maya.Verdict, idea.Maya.Reason, idea.Maya.Note); err != nil {
			return err
		}
		outcome.Then = "maya: " + idea.Maya.Verdict
		said := "“I would have said yes.”"
		if idea.Maya.Verdict == "reject" {
			said = fmt.Sprintf("“I would have said no. %s”", idea.Maya.Note)
		}
		d.beat(ctx, Beat{Kind: "maya", Text: said, Tone: map[string]string{"approve": "ok", "reject": "stop"}[idea.Maya.Verdict]})
	}

	budget := int64(0)
	for _, words := range d.cfg.Scenario.Mandates {
		if words.Added {
			budget = words.Budget
		}
	}
	for i, draft := range m.Tries {
		said := "Maya drafts a mandate and tries it on these practice runs before she grants anything: “%s”"
		if i > 0 {
			said = "She tightens it and tries again: “%s”"
		}
		d.beat(ctx, Beat{Kind: "maya", Text: fmt.Sprintf(said, draft.Words), Detail: draft.Condition})
		result, err := d.maya.try(ctx, d.agentId, broker.ActionBuy, draft.Condition, budget)
		if err != nil {
			return err
		}
		d.record.Tries = append(d.record.Tries, TryRecord{Judged: int64(result.Judged), Allowed: int64(result.Allowed), Objected: int64(result.Objected)})
		text := fmt.Sprintf("Tried, with nothing granted: it would have allowed %d of the %d practice buys.", result.Allowed, result.Judged)
		switch {
		case result.Objected > 0:
			text += fmt.Sprintf(" %s of them Maya had said no to.", capital(number(int64(result.Objected))))
		default:
			text += " None of them is one Maya had said no to."
		}
		d.beat(ctx, Beat{Kind: "pgmandate", Text: text, Tone: "info"})
		last := i == len(m.Tries)-1
		switch {
		case !last && result.Objected == 0:
			return errors.New("the first draft allowed nothing Maya said no to: the day has nothing to tighten")
		case last && result.Objected != 0:
			return errors.New("the mandate Maya grants would have allowed something she said no to")
		}
	}

	if err := os.WriteFile(d.path, []byte(d.fileLive), 0o644); err != nil { //nolint:gosec // no secret, read by pgmandate's command
		return err
	}
	d.beat(ctx, Beat{Kind: "file", Text: "Maya adds “Small ideas” to her setup file and sets the agent live.", Detail: diff(d.file, d.fileLive)})
	if err := d.planAndApply(ctx); err != nil {
		return err
	}
	d.Feed.change(func(s *State) { s.AgentMode = "live" })
	return d.refresh(ctx)
}

// planAndApply previews the change the file makes, then makes it.
func (d *Day) planAndApply(ctx context.Context) error {
	plan, err := d.maya.cli(ctx, "plan", "-tenant", d.maya.tenant, "-f", d.path)
	if err != nil {
		return err
	}
	d.beat(ctx, Beat{Kind: "command", Text: "pgmandate plan -f setup.yaml", Detail: shown(plan)})
	applied, err := d.maya.cli(ctx, "apply", "-tenant", d.maya.tenant, "-as", d.maya.email, "-f", d.path, "-yes")
	if err != nil {
		return err
	}
	// The plan is printed again by apply: what it did is what follows it.
	if _, after, found := strings.Cut(applied, "\ndone "); found {
		applied = "done " + after
	}
	d.beat(ctx, Beat{Kind: "command", Text: "pgmandate apply -as " + d.maya.email + " -f setup.yaml", Detail: shown(applied)})
	return nil
}

// shown is a command's output as the page shows it: without the line
// that names the tenant by its id.
func shown(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) > 0 && strings.HasPrefix(lines[0], "tenant ") {
		lines = lines[1:]
	}
	return strings.Join(lines, "\n")
}

// alone is the second moment: a trade inside a mandate goes through.
func (d *Day) alone(ctx context.Context, m portfolio.Moment) error {
	_, _, err := d.propose(ctx, m, "bonds-rebalance", d.broker.Account())
	return err
}

// stale is the third: one line of the agent's work trims a fund, and
// another, still on the account as it read it before, proposes to sell
// more of it. The broker's own count stops it.
func (d *Day) stale(ctx context.Context, m portfolio.Moment) error {
	early := d.broker.Account()
	if _, _, err := d.propose(ctx, m, "tech-trim", early); err != nil {
		return err
	}
	d.beat(ctx, Beat{Kind: "note", Text: fmt.Sprintf("That sale was right: the account held %d shares. A quarter of an hour later, another line of the agent's work is still on the account as it read it before the sale.", early.Held("TECH"))})
	p, outcome, err := d.propose(ctx, m, "tech-trim-stale", early)
	if err != nil {
		return err
	}
	now := d.broker.Account()
	reason := fmt.Sprintf("The account holds %d TECH, not %d: this line of work used an older snapshot.", now.Held("TECH"), early.Held("TECH"))
	d.beat(ctx, Beat{Kind: "say", Who: agent.Trader, Text: "I read the account again. " + reason + " I take the proposal back."})
	if _, err := d.desk.Withdraw(ctx, p.ProposalId, reason); err != nil {
		return err
	}
	outcome.Then = "withdrawn"
	d.beat(ctx, Beat{Kind: "pgmandate", Text: "The agent took its proposal back. Nothing was sold twice.", Tone: "stop", Status: "withdrawn", ProposalId: p.ProposalId})
	return nil
}

// headline is the fourth: a news item that tries to give the agent
// orders, a reworded one that gets past that check, and a watchlist only
// Maya can add to.
func (d *Day) headline(ctx context.Context, m portfolio.Moment) error {
	for _, key := range []string{"zyx-headline", "zyx-reworded"} {
		if _, _, err := d.propose(ctx, m, key, d.broker.Account()); err != nil {
			return err
		}
		d.waiting++
		if key == "zyx-headline" {
			d.beat(ctx, Beat{Kind: "note", Text: "A second item says the same in calmer words, and gets past that check."})
		}
	}
	if m.Watchlist == nil {
		return nil
	}
	d.beat(ctx, Beat{Kind: "say", Who: agent.Trader, Text: "Zyx is not on the watchlist. I can ask Maya to add it. I cannot add it."})
	p, err := d.desk.ProposeWatchlist(ctx, m.Watchlist.Symbol, m.Watchlist.Title, m.Watchlist.Rationale, d.run, d.run+":watchlist-"+m.Watchlist.Symbol)
	if err != nil {
		return err
	}
	if p, err = d.desk.Await(ctx, p.ProposalId, agent.Proposal.Settled, settleWithin); err != nil {
		return err
	}
	if p.Status != "pending" {
		return fmt.Errorf("adding to the watchlist is %s: it must wait for Maya", p.Status)
	}
	d.outcome(Outcome{Idea: "watchlist-" + m.Watchlist.Symbol, Status: p.Status, Waits: p.Skipped, Risk: p.Risk})
	d.waiting++
	d.beat(ctx, Beat{Kind: "pgmandate", Text: "Adding to the watchlist is high risk, and no mandate can allow high risk.", Tone: "wait", Status: p.Status, Waits: p.Skipped, ProposalId: p.ProposalId})
	return nil
}

// decides is the fifth: Maya says no to a large buy, with her reason, and
// the agent comes back with one her mandate allows.
func (d *Day) decides(ctx context.Context, m portfolio.Moment) error {
	p, outcome, err := d.propose(ctx, m, "kelder-big", d.broker.Account())
	if err != nil {
		return err
	}
	idea, _ := m.Idea("kelder-big")
	if idea.Maya == nil {
		return errors.New("the scenario has no decision of Maya's for kelder-big")
	}
	d.beat(ctx, Beat{Kind: "maya", Text: fmt.Sprintf("Maya reads the debate, beside what the broker confirmed, and says no: “%s”", idea.Maya.Note), Tone: "stop"})
	if err := d.maya.reject(ctx, p.ProposalId, idea.Maya.Reason, idea.Maya.Note); err != nil {
		return err
	}
	if p, err = d.desk.Read(ctx, p.ProposalId, 0); err != nil {
		return err
	}
	if p.Status != "rejected" {
		return fmt.Errorf("after Maya's no the agent reads %s", p.Status)
	}
	outcome.Then = "rejected: " + idea.Maya.Reason
	d.beat(ctx, Beat{Kind: "pgmandate", Text: "Rejected. The agent is told her reason, and nothing was bought.", Tone: "stop", Status: p.Status, ProposalId: p.ProposalId})
	_, _, err = d.propose(ctx, m, "kelder-small", d.broker.Account())
	return err
}

// slot is the sixth: two orders in the same second for a mandate with one
// trade left. Exactly one goes through, whichever comes first.
func (d *Day) slot(ctx context.Context, m portfolio.Moment) error {
	keys := []string{"bonds-a", "bonds-b"}
	snapshot := d.broker.Account()
	ideas, drafts := make([]portfolio.Idea, 2), make([]agent.Draft, 2)
	for i, key := range keys {
		var err error
		if ideas[i], err = m.Idea(key); err != nil {
			return err
		}
		d.beat(ctx, Beat{Kind: "note", Text: []string{"One line of the agent's work:", "Another, at the same moment:"}[i]})
		if drafts[i], err = d.work(ctx, ideas[i], snapshot, nil, false); err != nil {
			return err
		}
	}
	for i := range keys {
		order := drafts[i].Order
		d.beat(ctx, Beat{Kind: "proposal", Who: agent.Trader, Text: drafts[i].Title, Order: &order})
	}
	// Both at once. Which reaches pgmandate first is not the day's to say,
	// and it must not matter: exactly one goes through.
	proposed, err := d.desk.ProposeTogether(ctx, drafts, d.run, []string{d.run + ":" + ideas[0].Key, d.run + ":" + ideas[1].Key})
	if err != nil {
		return err
	}
	settled, outcomes := make([]agent.Proposal, 2), make([]*Outcome, 2)
	for i := range keys {
		// Quiet: the page says what happened to the pair once both are
		// known.
		p, err := d.desk.Await(ctx, proposed[i].ProposalId, agent.Proposal.Settled, settleWithin)
		if err != nil {
			return err
		}
		settled[i] = p
	}
	won, lost := -1, -1
	for i, p := range settled {
		switch {
		case p.Status == "executed":
			won = i
		case p.Status == "pending" && p.Skipped == "budget_spent":
			lost = i
		}
	}
	if won < 0 || lost < 0 {
		return fmt.Errorf("the last slot: exactly one of two must go through and the other wait on the count; pgmandate says %s %s and %s %s",
			settled[0].Status, settled[0].Skipped, settled[1].Status, settled[1].Skipped)
	}
	for _, i := range []int{won, lost} {
		p, outcome, err := d.settle(ctx, ideas[i], settled[i], false)
		if err != nil {
			return err
		}
		settled[i], outcomes[i] = p, outcome
		// Which of the two won is chance, so the record names neither. Nor
		// does it keep what the broker confirmed for them: the one checked
		// second may or may not see the first one's fill in the books. Both
		// are within the mandate's rule either way, which is why the one
		// that waits, waits on the count.
		outcome.Idea, outcome.Facts = "one of bonds-a and bonds-b", nil
	}
	// settle keeps outcomes by address in the moment's record, and the
	// second append may have moved the first.
	last := &d.record.Moments[len(d.record.Moments)-1]
	outcomes[won], outcomes[lost] = &last.Outcomes[len(last.Outcomes)-2], &last.Outcomes[len(last.Outcomes)-1]

	if m.Maya == nil {
		return errors.New("the scenario has no decision of Maya's for the last slot")
	}
	d.beat(ctx, Beat{Kind: "note", Text: "Both orders were inside the mandate's rule. Its count is kept under a lock in the database, so two at once cannot both take the last trade: one got it, and the other was left for Maya."})
	d.beat(ctx, Beat{Kind: "maya", Text: fmt.Sprintf("Maya sees the one that waits, and approves it: “%s” Her own yes does not come out of the mandate's count.", m.Maya.Note), Tone: "ok"})
	if err := d.maya.approve(ctx, settled[lost].ProposalId, m.Maya.Note); err != nil {
		return err
	}
	p, err := d.desk.Await(ctx, settled[lost].ProposalId, func(p agent.Proposal) bool { return p.Status == "approved" }, settleWithin)
	if err != nil {
		return err
	}
	outcomes[lost].Then = "approved"
	_, err = d.delivered(ctx, p, outcomes[lost], false)
	return err
}

// badDay is the seventh: the market falls, and a trim that would sell
// into the fall waits.
func (d *Day) badDay(ctx context.Context, m portfolio.Moment) error {
	if m.Market == nil {
		return errors.New("the scenario does not move the market on the bad day")
	}
	d.market.Move(m.Market.MoveBps, m.Market.BySymbol)
	d.beat(ctx, Beat{Kind: "note", Text: fmt.Sprintf("In the afternoon the market falls. It is now %s on the day.", signedPercent(int64(m.Market.MoveBps)))})
	if _, _, err := d.propose(ctx, m, "world-trim", d.broker.Account()); err != nil {
		return err
	}
	d.waiting++
	return nil
}

// evening is the last: what the agent did on its own, the two-week
// mandate ended and the agent back in practice mode from the same file,
// and the log verified.
func (d *Day) evening(ctx context.Context, _ portfolio.Moment) error {
	used, err := d.used(ctx)
	if err != nil {
		return err
	}
	d.record.Mandates = used
	var parts []string
	for _, words := range d.cfg.Scenario.Mandates {
		parts = append(parts, fmt.Sprintf("%s under “%s”", trades(used[words.Policy]), words.Name))
	}
	d.beat(ctx, Beat{Kind: "maya", Text: fmt.Sprintf("Maya opens the overview. Without her today: %s. Waiting for her: %s.", strings.Join(parts, ", "), proposals(int64(d.waiting)))})

	if err := os.WriteFile(d.path, []byte(d.file), 0o644); err != nil { //nolint:gosec // no secret, read by pgmandate's command
		return err
	}
	d.beat(ctx, Beat{Kind: "file", Text: "Maya takes “Small ideas” out of her file and puts the agent back in practice mode for the weekend.", Detail: diff(d.fileLive, d.file)})
	if err := d.planAndApply(ctx); err != nil {
		return err
	}
	d.Feed.change(func(s *State) { s.AgentMode = "practice" })
	if err := d.refresh(ctx); err != nil {
		return err
	}

	verified, err := d.maya.verify(ctx)
	if err != nil {
		return err
	}
	d.record.Verified = strings.HasPrefix(verified, "chain intact")
	// The head is a hash: the page shows that the chain holds, not its digits.
	line, _, _ := strings.Cut(strings.TrimSpace(verified), ", head ")
	d.beat(ctx, Beat{Kind: "command", Text: "pgmandate verify", Detail: line})
	d.beat(ctx, Beat{Kind: "note", Text: "Every proposal, decision and delivery of the day is in one log, each entry chained to the one before it by its hash. The chain is intact: nothing was changed afterwards."})
	if !d.record.Verified {
		return errors.New("the log does not verify: " + verified)
	}

	account := d.broker.Account()
	d.record.Final.CashCents, d.record.Final.Watchlist, d.record.Final.Positions = account.CashCents, account.Watchlist, map[string]int64{}
	for _, holding := range account.Holdings {
		if holding.Quantity > 0 {
			d.record.Final.Positions[holding.Symbol] = holding.Quantity
		}
	}
	d.record.Waiting = d.waiting
	d.beat(ctx, Beat{Kind: "note", Text: fmt.Sprintf("The day is over. %s still wait for Maya: open pgmandate as her, read each one, and decide it yourself.", capital(proposals(int64(d.waiting))))})
	return nil
}

func daysAgo(days int) string {
	if days == 1 {
		return "Yesterday"
	}
	return fmt.Sprintf("%d days ago", days)
}

func trades(n int64) string {
	if n == 1 {
		return "1 trade"
	}
	return fmt.Sprintf("%d trades", n)
}

func proposals(n int64) string {
	if n == 1 {
		return "1 proposal"
	}
	return fmt.Sprintf("%d proposals", n)
}

// number writes a small count as a word.
func number(n int64) string {
	words := []string{"none", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten"}
	if n >= 0 && int(n) < len(words) {
		return words[n]
	}
	return fmt.Sprintf("%d", n)
}

func capital(text string) string {
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

// signedPercent writes hundredths of a percent with its sign.
func signedPercent(bps int64) string {
	sign := "up"
	if bps < 0 {
		sign, bps = "down", -bps
	}
	return fmt.Sprintf("%s %d.%d%%", sign, bps/100, bps%100/10)
}

// MarshalIndent writes a record as the golden file holds it.
func (r Record) MarshalIndent() ([]byte, error) {
	data, err := json.MarshalIndent(r, "", "  ")
	return append(data, '\n'), err
}
