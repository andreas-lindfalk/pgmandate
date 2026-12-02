// Package day runs the example's day: it sets Maya's account up at
// pgmandate as she would, lets the agent work, has Maya decide what
// waits, and keeps what happened, for the page and for the test.
package day

import (
	"sync"
	"time"

	"github.com/andreas-lindfalk/pgmandate/examples/portfolio/broker"
)

// State is everything the example's page shows, as GET /api/state answers
// it. Version grows with every change.
type State struct {
	Version    int    `json:"version"`
	Simulation string `json:"simulation"`
	// Scripted says the sub-agents' lines are written down, and no model
	// is called.
	Scripted bool          `json:"scripted"`
	Run      Run           `json:"run"`
	Links    Links         `json:"links"`
	Owner    string        `json:"owner"`
	Team     []TeamMember  `json:"team"`
	Mandates []MandateView `json:"mandates"`
	// WorstCase is the most the agent can do in a month without Maya.
	WorstCase string `json:"worstCase"`
	// Account is the account at the broker now; OpeningValueCents what it
	// was worth when the day began.
	Account           broker.Account `json:"account"`
	OpeningValueCents int64          `json:"openingValueCents"`
	// AgentMode is "practice" (a dry run) or "live".
	AgentMode string       `json:"agentMode"`
	Moments   []MomentView `json:"moments"`
}

// Run is how far the day has come.
type Run struct {
	// State is starting, running, done or failed.
	State     string    `json:"state"`
	Error     string    `json:"error,omitempty"`
	StartedAt time.Time `json:"startedAt"`
}

// Links are where to go from the page.
type Links struct {
	// Pgmandate is pgmandate's own UI; SignIn a path on the page's own
	// server that signs the viewer in there as Maya.
	Pgmandate string `json:"pgmandate"`
	SignIn    string `json:"signIn"`
}

// TeamMember is one sub-agent.
type TeamMember struct {
	Who   string `json:"who"`
	Name  string `json:"name"`
	Task  string `json:"task"`
	Model string `json:"model"`
}

// MandateView is one of Maya's mandates: her words, what pgmandate holds
// for them, and how much of it is used this month.
type MandateView struct {
	Policy    string `json:"policy"`
	Name      string `json:"name"`
	Words     string `json:"words"`
	Condition string `json:"condition"`
	Budget    int64  `json:"budget"`
	Used      int64  `json:"used"`
	// State is "not yet" (Maya has not granted it), "in force" or "ended".
	State string `json:"state"`
}

// MomentView is one of the day's moments, with what has happened in it so
// far.
type MomentView struct {
	Key     string `json:"key"`
	Number  int    `json:"number"`
	Title   string `json:"title"`
	Clock   string `json:"clock"`
	Summary string `json:"summary"`
	Without string `json:"without"`
	// State is waiting, running or done. Once the day is over (Run.State
	// done) a last moment, "yours", stays running: what the viewer decides
	// as Maya shows there.
	State string `json:"state"`
	Beats []Beat `json:"beats"`
}

// Beat is one thing that happened, in the order it happened.
type Beat struct {
	// Kind is one of:
	//   say        a sub-agent says something (Who, Text)
	//   maya       Maya does or says something (Text); Tone ok or stop when
	//              it is her yes or her no; Detail the condition of a
	//              mandate she drafts, preformatted
	//   command    a pgmandate command Maya runs (Text) and what it printed (Detail)
	//   file       a change Maya makes to her setup file (Text), as lines
	//              that start with "+ " or "- " (Detail)
	//   proposal   the Trader proposes (Text is the title; Order)
	//   pgmandate  what pgmandate did with a proposal (Text, Tone, Status,
	//              Waits, Mandate, ProposalId), or said of a try (Tone
	//              info). For a replayed practice run it also carries the
	//              Order and the Facts, since the run has no beats of its own
	//   broker     what the broker confirmed or did (Text, Tone, Facts or
	//              Fill, ProposalId)
	//   note       a line of narration (Text)
	Kind string `json:"kind"`
	// Who is researcher, skeptic, tester or trader, on a say.
	Who  string `json:"who,omitempty"`
	Text string `json:"text"`
	// Detail is preformatted text: a command's output, or a file's diff.
	Detail string `json:"detail,omitempty"`
	// Tone is ok (went through), wait (waits for Maya), stop (refused,
	// rejected or withdrawn) or info.
	Tone string `json:"tone,omitempty"`
	// Status and Waits are pgmandate's own words for a proposal: its
	// status, and the code of why it waits. Mandate is the name of the
	// mandate that allowed it.
	Status     string        `json:"status,omitempty"`
	Waits      string        `json:"waits,omitempty"`
	Mandate    string        `json:"mandate,omitempty"`
	ProposalId string        `json:"proposalId,omitempty"`
	Order      *broker.Order `json:"order,omitempty"`
	Facts      *broker.Facts `json:"facts,omitempty"`
	Fill       *broker.Fill  `json:"fill,omitempty"`
	At         time.Time     `json:"at"`
}

// Feed holds the page's state as the day writes it.
type Feed struct {
	mu    sync.RWMutex
	state State
}

// NewFeed makes an empty feed.
func NewFeed() *Feed { return &Feed{state: State{Run: Run{State: "starting"}}} }

// State is a copy of the state now.
func (f *Feed) State() State {
	f.mu.RLock()
	defer f.mu.RUnlock()
	s := f.state
	s.Team = append([]TeamMember{}, s.Team...)
	s.Mandates = append([]MandateView{}, s.Mandates...)
	s.Moments = make([]MomentView, len(f.state.Moments))
	for i, m := range f.state.Moments {
		m.Beats = append([]Beat{}, m.Beats...)
		s.Moments[i] = m
	}
	return s
}

// change edits the state and counts the change.
func (f *Feed) change(edit func(*State)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	edit(&f.state)
	f.state.Version++
}
