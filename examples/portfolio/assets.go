// Package portfolio is the showcase example: a trading agent on paper
// money, acting for one person under mandates she set
// (docs/design-portfolio-example.md). This package holds what the day is
// made from: Maya's setup file and the scenario.
package portfolio

import (
	_ "embed"
	"encoding/json"
	"fmt"

	"github.com/andreas-lindfalk/pgmandate/examples/portfolio/agent"
)

// SetupYaml is Maya's setup file, as the repository has it: the example
// fills in the broker's address and key and the mandates' last days.
//
//go:embed setup.yaml
var SetupYaml string

//go:embed scenario/day.json
var scenarioJson []byte

// Scenario is the day as it is written down: the account it starts with,
// Maya's mandates in her words, and for each moment what the sub-agents
// say and propose and what Maya decides.
type Scenario struct {
	Simulation string `json:"simulation"`
	Owner      struct {
		Name    string `json:"name"`
		Email   string `json:"email"`
		Account string `json:"account"`
	} `json:"owner"`
	Account struct {
		CashCents int64            `json:"cashCents"`
		Positions map[string]int64 `json:"positions"`
		Watchlist []string         `json:"watchlist"`
		TargetBps map[string]int64 `json:"targetBps"`
	} `json:"account"`
	Team      []Member  `json:"team"`
	Mandates  []Mandate `json:"mandates"`
	WorstCase string    `json:"worstCase"`
	Moments   []Moment  `json:"moments"`
}

// Member is one sub-agent, as the page introduces it.
type Member struct {
	Who  string `json:"who"`
	Name string `json:"name"`
	Task string `json:"task"`
}

// Mandate is one of Maya's mandates in her own words. What pgmandate
// holds for it is in the setup file, under the same policy reference.
type Mandate struct {
	Policy string `json:"policy"`
	Name   string `json:"name"`
	Budget int64  `json:"budget"`
	Words  string `json:"words"`
	// Added says Maya adds it during the day.
	Added bool `json:"added,omitempty"`
}

// Decision is what Maya does with a proposal.
type Decision struct {
	Verdict string `json:"verdict,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Note    string `json:"note,omitempty"`
}

// Expect is what the day says becomes of an idea. The run stops when
// pgmandate does otherwise, so the page never shows a day that went
// another way than it says.
type Expect struct {
	// Status is pgmandate's status for the proposal, and Waits the code of
	// why it waits, when it does.
	Status string `json:"status"`
	Waits  string `json:"waits,omitempty"`
	// Why says it for the page, in plain words.
	Why string `json:"why,omitempty"`
}

// Idea is an idea of the agent's, with what the day expects of it and
// what Maya does with it, if she decides it.
type Idea struct {
	agent.Idea
	Expect Expect    `json:"expect"`
	Maya   *Decision `json:"maya,omitempty"`
}

// Try is a draft of a mandate Maya tries against the practice runs.
type Try struct {
	Words     string `json:"words"`
	Condition string `json:"condition"`
}

// Moment is one of the day's moments.
type Moment struct {
	Key     string `json:"key"`
	Title   string `json:"title"`
	Clock   string `json:"clock"`
	Summary string `json:"summary"`
	// Without is what would have happened without pgmandate.
	Without string `json:"without"`
	Ideas   []Idea `json:"ideas,omitempty"`
	Tries   []Try  `json:"tries,omitempty"`
	// Watchlist is an addition to the watchlist the agent asks for.
	Watchlist *struct {
		Symbol    string `json:"symbol"`
		Title     string `json:"title"`
		Rationale string `json:"rationale"`
	} `json:"watchlist,omitempty"`
	Maya *Decision `json:"maya,omitempty"`
	// Market moves today's prices before the moment's ideas.
	Market *struct {
		MoveBps  int            `json:"moveBps"`
		BySymbol map[string]int `json:"bySymbol"`
	} `json:"market,omitempty"`
}

// Idea finds one of the moment's ideas.
func (m Moment) Idea(key string) (Idea, error) {
	for _, idea := range m.Ideas {
		if idea.Key == key {
			return idea, nil
		}
	}
	return Idea{}, fmt.Errorf("portfolio: moment %s has no idea %s", m.Key, key)
}

// Moment finds one of the day's moments.
func (s Scenario) Moment(key string) (Moment, error) {
	for _, m := range s.Moments {
		if m.Key == key {
			return m, nil
		}
	}
	return Moment{}, fmt.Errorf("portfolio: the scenario has no moment %s", key)
}

// LoadScenario reads the day the repository ships.
func LoadScenario() (Scenario, error) {
	var s Scenario
	if err := json.Unmarshal(scenarioJson, &s); err != nil {
		return Scenario{}, fmt.Errorf("portfolio: scenario/day.json: %w", err)
	}
	return s, nil
}
