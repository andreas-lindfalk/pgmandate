package pgmandate_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
)

type HealthCountsSuite struct {
	IntegrationSuite
}

func TestHealthCountsSuite(t *testing.T) {
	suite.Run(t, new(HealthCountsSuite))
}

type healthRow struct {
	metric string
	tenant uuid.UUID
	label  string
	value  float64
}

func (s *HealthCountsSuite) counts(ctx context.Context) []healthRow {
	s.T().Helper()
	var out []healthRow
	s.Require().NoError(db.InTx(ctx, s.W.Pg.App, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT * FROM mandate.health_counts()`)
		if err != nil {
			return err
		}
		defer rows.Close()
		s.Require().Equal([]string{"metric", "tenant_id", "label", "value"}, func() []string {
			var names []string
			for _, f := range rows.FieldDescriptions() {
				names = append(names, f.Name)
			}
			return names
		}(), "counts and tenant ids, and nothing else")
		for rows.Next() {
			var r healthRow
			if err := rows.Scan(&r.metric, &r.tenant, &r.label, &r.value); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	}))
	return out
}

func findCount(rows []healthRow, metric string, tenant uuid.UUID) (healthRow, bool) {
	for _, r := range rows {
		if r.metric == metric && r.tenant == tenant {
			return r, true
		}
	}
	return healthRow{}, false
}

// The operator's counts across tenants: from any session of the
// application role, past row level security, and only counts and tenant
// ids (threat-model.md).
func (s *HealthCountsSuite) Test_CountsAcrossTenantsAndNothingElse() {
	a := s.W.NewTenant(s.T(), "A")
	b := s.W.NewTenant(s.T(), "B")
	_, _, err := s.W.Kernel.Proposals.Propose(a.Agent, proposals.Input{Action: "test.manual", Title: "Wait", Payload: json.RawMessage(`{}`), IdempotencyKey: uuid.NewString(), Rationale: "Why."})
	s.Require().NoError(err)
	_, err = s.W.Kernel.Mandates.Grant(b.Owner, mandates.Input{AgentId: &b.AgentId, Actions: []string{"test.low"}, MaxRisk: mandates.RiskLow, BudgetCount: 1, PolicyRef: "P", Days: 30})
	s.Require().NoError(err)
	p, _, err := s.W.Kernel.Proposals.Propose(b.Agent, proposals.Input{Action: "test.low", Title: "Run", Payload: json.RawMessage(`{}`), IdempotencyKey: uuid.NewString(), Rationale: "Why."})
	s.Require().NoError(err)
	s.Require().NoError(s.W.Kernel.ExecuteProposal(context.Background(), b.Id, p.Id))

	// From tenant A's agent: it reads B's counts too, as any session of the
	// role does; only counts, and the tenant ids.
	rows := s.counts(a.Agent)
	waiting, ok := findCount(rows, "waiting_oldest_seconds", a.Id)
	s.Require().True(ok, "A has a proposal waiting")
	s.Require().GreaterOrEqual(waiting.value, 0.0)
	_, ok = findCount(rows, "waiting_oldest_seconds", b.Id)
	s.Require().False(ok, "B has none waiting")
	spent, ok := findCount(rows, "budgets_nearly_spent", b.Id)
	s.Require().True(ok, "B's mandate of one is spent")
	s.Require().EqualValues(1, spent.value)
	_, ok = findCount(rows, "budgets_nearly_spent", a.Id)
	s.Require().False(ok)
	for _, r := range rows {
		s.Require().Contains([]string{"deliveries_stuck", "waiting_oldest_seconds", "budgets_nearly_spent"}, r.metric)
	}
	keys := func(rows []healthRow) []string {
		var out []string
		for _, r := range rows {
			out = append(out, r.metric+"|"+r.tenant.String()+"|"+r.label)
		}
		return out
	}
	s.Require().ElementsMatch(keys(rows), keys(s.counts(context.Background())), "the same with no scope at all: it does not depend on the tenant in scope")
}
