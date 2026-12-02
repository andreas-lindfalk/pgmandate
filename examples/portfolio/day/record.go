package day

import "github.com/andreas-lindfalk/pgmandate/examples/portfolio/broker"

// Record is what a run of the day came to, for the test: what became of
// each proposal and what the broker confirmed and did, with no ids, times
// or sentences in it, so that two runs of the same day give the same
// record.
type Record struct {
	Moments []MomentRecord `json:"moments"`
	// Tries are what each draft of "Small ideas" would have done with the
	// practice runs.
	Tries []TryRecord `json:"tries"`
	// Mandates is how many trades each mandate allowed, by its policy
	// reference, before the evening's change.
	Mandates map[string]int64 `json:"mandates"`
	// Final is the account when the day ends.
	Final struct {
		CashCents int64            `json:"cashCents"`
		Positions map[string]int64 `json:"positions"`
		Watchlist []string         `json:"watchlist"`
	} `json:"final"`
	// Waiting is how many proposals the day leaves for Maya.
	Waiting int `json:"waiting"`
	// Verified says the log's chain of hashes holds.
	Verified bool `json:"verified"`
}

// MomentRecord is one moment's outcomes, in the order of its ideas.
type MomentRecord struct {
	Key      string    `json:"key"`
	Outcomes []Outcome `json:"outcomes"`
}

// Outcome is what became of one proposal.
type Outcome struct {
	Idea   string `json:"idea"`
	Status string `json:"status"`
	// Waits is why no mandate allowed it, as pgmandate's code.
	Waits string `json:"waits,omitempty"`
	Risk  string `json:"risk"`
	// Mandate is the policy reference of the mandate that allowed it.
	Mandate string `json:"mandate,omitempty"`
	// Facts is what the broker confirmed; CheckRefused why it confirmed
	// nothing.
	Facts        *broker.Facts `json:"facts,omitempty"`
	CheckRefused string        `json:"checkRefused,omitempty"`
	// Delivery is the delivery's end: done, refused, and so on.
	Delivery string `json:"delivery,omitempty"`
	// Fill is the order as the broker placed it, without its reference.
	Fill *broker.Fill `json:"fill,omitempty"`
	// Then is what happened to it afterwards: Maya's decision, or the
	// agent's withdrawal.
	Then string `json:"then,omitempty"`
}

// TryRecord is one try of a draft.
type TryRecord struct {
	Judged   int64 `json:"judged"`
	Allowed  int64 `json:"allowed"`
	Objected int64 `json:"objected"`
}
