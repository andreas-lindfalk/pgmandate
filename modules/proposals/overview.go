package proposals

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/andreas-lindfalk/pgmandate/modules/proposals/internal/repo"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
)

// Counted is how many proposals of one agent, action, status and kind were
// made in a window, and when the newest was.
type Counted struct {
	AgentId uuid.UUID
	Action  string
	Status  string
	DryRun  bool
	N       int64
	Newest  time.Time
}

// FollowUp is a delivery a person must act on for it to end: settle an
// unknown outcome (Status unknown) from SettlesFrom, or send again one never
// sent (Status not_sent) until SendsUntil.
type FollowUp struct {
	ProposalId  uuid.UUID
	AgentId     uuid.UUID
	Action      string
	Title       string
	Status      string
	Detail      string
	Url         string
	At          time.Time
	SettlesFrom time.Time
	SendsUntil  time.Time
}

// Group counts what needs attention of one kind, next step, action and
// receiver host. NextStep is settle or send_again for what a person must act
// on, and empty for what went wrong with nothing left to do in pgmandate;
// Ready counts those a person can act on now.
type Group struct {
	Kind, NextStep, Action, Host string
	N, Ready                     int64
	Oldest, Newest               time.Time
	// Detail is the newest failure recorded in the group.
	Detail string
}

// Recorded is what the overview reads from the record for a window, in
// one transaction: the counts, what a person must follow up, and what
// needs attention counted by group.
type Recorded struct {
	Counts []Counted
	// FailedDeliveries are the deliveries that ended without being done in
	// the window, counted by agent and action (Status empty, Newest unset).
	FailedDeliveries []Counted
	// FollowUp is cut at 200, the oldest first; the groups count all of it.
	FollowUp []FollowUp
	Groups   []Group
}

// Overview reads the record of a window [since, until) for the overview.
func (s *Service) Overview(ctx context.Context, since, until time.Time) (Recorded, error) {
	var out Recorded
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := repo.New(tx)
		counts, err := q.OverviewCounts(ctx, repo.OverviewCountsParams{Since: since, Until: until})
		if err != nil {
			return err
		}
		for _, c := range counts {
			out.Counts = append(out.Counts, Counted{AgentId: c.AgentId, Action: c.Action, Status: c.Status, DryRun: c.DryRun, N: c.N, Newest: c.Newest})
		}
		failed, err := q.OverviewDeliveryFailures(ctx, repo.OverviewDeliveryFailuresParams{Since: since, Until: until})
		if err != nil {
			return err
		}
		for _, f := range failed {
			out.FailedDeliveries = append(out.FailedDeliveries, Counted{AgentId: f.AgentId, Action: f.Action, N: f.N})
		}
		follow, err := q.OverviewFollowUp(ctx)
		if err != nil {
			return err
		}
		for _, f := range follow {
			out.FollowUp = append(out.FollowUp, FollowUp{ProposalId: f.ProposalId, AgentId: f.AgentId, Action: f.Action, Title: f.Title,
				Status: f.Status, Detail: f.LastError, Url: f.Url, At: f.At, SettlesFrom: f.SettlesFrom, SendsUntil: f.SendsUntil})
		}
		groups, err := q.OverviewAttentionGroups(ctx, repo.OverviewAttentionGroupsParams{Since: since, Until: until})
		if err != nil {
			return err
		}
		for _, g := range groups {
			out.Groups = append(out.Groups, Group{Kind: g.Kind, NextStep: g.NextStep, Action: g.Action, Host: g.Host, N: g.N, Ready: g.Ready,
				Oldest: g.Oldest, Newest: g.Newest, Detail: g.Detail})
		}
		return nil
	})
	return out, err
}
