package main

import (
	"time"

	"github.com/google/uuid"

	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
)

// The answers -json prints for a program, each one object on one line: what
// the words of the plain answer tell, under names that stay.

// tenantCreatedJson is what tenant create -json prints.
type tenantCreatedJson struct {
	TenantId   uuid.UUID `json:"tenantId"`
	Name       string    `json:"name"`
	OwnerId    uuid.UUID `json:"ownerId"`
	OwnerEmail string    `json:"ownerEmail"`
}

// signInLinkJson is what sign-in-link -json prints. The link holds for a
// time from when it was made, which the database's clock set: it is given
// as a length, not as a time read off another clock.
type signInLinkJson struct {
	Email            string `json:"email"`
	Link             string `json:"link"`
	ExpiresInSeconds int64  `json:"expiresInSeconds"`
}

// agentCreatedJson is what agent create -json prints: the agent, and its
// token, shown this once.
type agentCreatedJson struct {
	AgentId      uuid.UUID `json:"agentId"`
	Name         string    `json:"name"`
	Mode         string    `json:"mode"`
	OnlyProposes bool      `json:"onlyProposes"`
	Token        string    `json:"token"`
	ExpiresAt    time.Time `json:"expiresAt"`
	McpUrl       string    `json:"mcpUrl"`
}

// agentTokenJson is what agent token -json prints.
type agentTokenJson struct {
	AgentId   uuid.UUID `json:"agentId"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
	McpUrl    string    `json:"mcpUrl"`
}

// triedJson is what try -json prints: the figures TryMandate answers with,
// under its names, as numbers.
type triedJson struct {
	Judged           int64            `json:"judged"`
	Allowed          int64            `json:"allowed"`
	Left             int64            `json:"left"`
	LeftByReason     map[string]int64 `json:"leftByReason"`
	AllowedByVerdict tryCountsJson    `json:"allowedByVerdict"`
	LeftByVerdict    tryCountsJson    `json:"leftByVerdict"`
	// Objected are the proposals the draft would have allowed that a
	// person rejected or edited, and Passed those it would have left that
	// a person approved unedited: the counts whole, the lists up to -limit.
	ObjectedCount  int64               `json:"objectedCount"`
	Objected       []triedProposalJson `json:"objected"`
	PassedCount    int64               `json:"passedCount"`
	PassedByReason map[string]int64    `json:"passedByReason"`
	Passed         []triedProposalJson `json:"passed"`
	// Missed counts the records of no action a person rejected naming a
	// covered action, latest attempts only unless -every-attempt; those
	// set aside are in earlierMissed.
	Missed          int64 `json:"missed"`
	WithoutFacts    int64 `json:"withoutFacts"`
	FactsKeyRemoved int64 `json:"factsKeyRemoved"`
	AsOfJudged      int64 `json:"asOfJudged"`
	AsOfAllowed     int64 `json:"asOfAllowed"`
	ReplicaJudged   int64 `json:"replicaJudged"`
	ReplicaAllowed  int64 `json:"replicaAllowed"`
	// Windowed counts the proposals judged against a rolling window, whose
	// figures differ from an execution's as the plain answer says.
	Windowed int64 `json:"windowed"`
	// EarlierAttempts are the proposals set aside because the agent made a
	// later attempt at their case, and EarlierObjected those of them a
	// person rejected or edited.
	EarlierAttempts int64 `json:"earlierAttempts"`
	EarlierObjected int64 `json:"earlierObjected"`
	// EarlierMissed are the records of no action set aside that a person
	// rejected naming an action the draft covers.
	EarlierMissed int64 `json:"earlierMissed"`
	// Terms are the comparisons that stood in the way of the condition,
	// the most failed first, and ConditionWhole the proposals where none
	// could be named.
	Terms          []tryTermJson    `json:"terms"`
	ConditionWhole int64            `json:"conditionWhole"`
	NoActions      tryNoActionsJson `json:"noActions"`
}

type tryTermJson struct {
	Text     string `json:"text"`
	Failed   int64  `json:"failed"`
	Alone    int64  `json:"alone"`
	Unknown  int64  `json:"unknown"`
	Approved int64  `json:"approved"`
}

type tryNoActionsJson struct {
	Records    int64 `json:"records"`
	Considered int64 `json:"considered"`
	Agreed     int64 `json:"agreed"`
	Rejected   int64 `json:"rejected"`
}

// tryCountsJson counts proposals by what a person said of them.
type tryCountsJson struct {
	Approve int64 `json:"approve"`
	Edit    int64 `json:"edit"`
	Reject  int64 `json:"reject"`
	None    int64 `json:"none"`
}

type triedProposalJson struct {
	Id            uuid.UUID `json:"id"`
	AgentId       uuid.UUID `json:"agentId"`
	Action        string    `json:"action"`
	CaseRef       string    `json:"caseRef"`
	Title         string    `json:"title"`
	Risk          string    `json:"risk"`
	Status        string    `json:"status"`
	DryRun        bool      `json:"dryRun"`
	ProposedAt    time.Time `json:"proposedAt"`
	Allowed       bool      `json:"allowed"`
	Reason        string    `json:"reason"`
	Verdict       string    `json:"verdict"`
	VerdictReason string    `json:"verdictReason"`
	// EditAllowed is null when no payload a person approved is kept, or
	// the answer is unknown.
	EditAllowed *bool `json:"editAllowed"`
}

// tryJson is a try's result for a program, each list cut at limit as the
// plain answer cuts it.
func tryJson(r proposals.TryResult, limit int) triedJson {
	counts := func(m map[string]int64) map[string]int64 {
		if m == nil {
			return map[string]int64{}
		}
		return m
	}
	list := func(l proposals.TryList) []triedProposalJson {
		out := make([]triedProposalJson, 0, min(len(l.Proposals), limit))
		for i, p := range l.Proposals {
			if i == limit {
				break
			}
			out = append(out, triedProposalJson{
				Id: p.Id, AgentId: p.AgentId, Action: p.Action, CaseRef: p.CaseRef, Title: p.Title, Risk: p.Risk, Status: p.Status, DryRun: p.DryRun,
				ProposedAt: p.ProposedAt.UTC(), Allowed: p.Allowed, Reason: p.Reason, Verdict: p.Verdict, VerdictReason: p.VerdictReason,
				EditAllowed: p.EditAllowed,
			})
		}
		return out
	}
	terms := make([]tryTermJson, 0, len(r.Terms))
	for _, t := range r.Terms {
		terms = append(terms, tryTermJson{Text: t.Text, Failed: t.Failed, Alone: t.Alone, Unknown: t.Unknown, Approved: t.Approved})
	}
	return triedJson{
		Judged: r.Judged, Allowed: r.Allowed, Left: r.Left, LeftByReason: counts(r.LeftByReason),
		AllowedByVerdict: tryCountsJson(r.AllowedByVerdict), LeftByVerdict: tryCountsJson(r.LeftByVerdict),
		ObjectedCount: r.Objected.Total, Objected: list(r.Objected),
		PassedCount: r.Passed.Total, PassedByReason: counts(r.PassedByReason), Passed: list(r.Passed),
		Missed: r.Missed, WithoutFacts: r.WithoutFacts, FactsKeyRemoved: r.FactsKeyRemoved,
		AsOfJudged: r.AsOfJudged, AsOfAllowed: r.AsOfAllowed, ReplicaJudged: r.ReplicaJudged, ReplicaAllowed: r.ReplicaAllowed,
		Windowed: r.Windowed, EarlierAttempts: r.EarlierAttempts, EarlierObjected: r.EarlierObjected,
		EarlierMissed: r.EarlierMissed,
		Terms:         terms, ConditionWhole: r.ConditionWhole,
		NoActions: tryNoActionsJson{
			Records: r.NoActions.Records, Considered: r.NoActions.Considered, Agreed: r.NoActions.Agreed, Rejected: r.NoActions.Rejected,
		},
	}
}
