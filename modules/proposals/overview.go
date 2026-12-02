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

// Trouble is a delivery or a check of facts that went wrong, or needs a
// person: Kind is the delivery's status (refused, not_sent, unknown) or
// the check's outcome (refused, failed), Detail what was recorded.
type Trouble struct {
	ProposalId uuid.UUID
	AgentId    uuid.UUID
	Action     string
	Title      string
	Delivery   bool
	Kind       string
	Detail     string
	At         time.Time
}

// Recorded is what the overview reads from the record for a window, in
// one transaction: the counts, and the deliveries and checks in trouble.
type Recorded struct {
	Counts []Counted
	// FailedDeliveries are the deliveries that ended without being done in
	// the window, counted by agent and action (Status empty, Newest unset).
	FailedDeliveries []Counted
	Deliveries       []Trouble
	Checks           []Trouble
	// DeliveriesTotal and ChecksTotal count what the two lists, cut at 200,
	// would hold.
	DeliveriesTotal, ChecksTotal int64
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
		deliveries, err := q.OverviewDeliveries(ctx, repo.OverviewDeliveriesParams{Since: since, Until: until})
		if err != nil {
			return err
		}
		for _, d := range deliveries {
			out.Deliveries = append(out.Deliveries, Trouble{ProposalId: d.ProposalId, AgentId: d.AgentId, Action: d.Action, Title: d.Title,
				Delivery: true, Kind: d.Status, Detail: d.LastError, At: d.At})
		}
		totals, err := q.OverviewTroubleTotals(ctx, repo.OverviewTroubleTotalsParams{Since: since, Until: until})
		if err != nil {
			return err
		}
		out.DeliveriesTotal, out.ChecksTotal = totals.Deliveries, totals.Checks
		checks, err := q.OverviewChecks(ctx, repo.OverviewChecksParams{Since: since, Until: until})
		if err != nil {
			return err
		}
		for _, c := range checks {
			out.Checks = append(out.Checks, Trouble{ProposalId: c.ProposalId, AgentId: c.AgentId, Action: c.Action, Title: c.Title,
				Kind: c.Outcome, Detail: c.Failure, At: c.AnsweredAt})
		}
		return nil
	})
	return out, err
}
