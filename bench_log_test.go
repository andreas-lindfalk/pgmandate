package pgmandate_test

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/andreas-lindfalk/pgmandate/internal/testfix"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/agents"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/actor"
)

// Every write to a tenant's log takes that tenant's lock, so a tenant's
// decisions happen one after another. This measures what that allows: how
// many decisions a second one tenant gets, with one worker and with eight,
// against eight tenants side by side. A decision here is a proposal and a
// person's approval of it, each written to the log, with nothing delivered.
//
//	go test -run '^$' -bench BenchmarkDecisions -benchtime 5s .
//
// The figures in docs/design.md come from this, on the machine named there.
func BenchmarkDecisions(b *testing.B) {
	w, err := testfix.Start(context.Background(), false)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(w.Close)
	if err := w.Kernel.Register(proposals.Action{
		Key: "bench.noop", Description: "does nothing", Risk: mandates.RiskLow,
		Apply: func(context.Context, pgx.Tx, proposals.Proposal) error { return nil },
	}); err != nil {
		b.Fatal(err)
	}
	for _, c := range []struct{ tenants, workers int }{{1, 1}, {1, 8}, {8, 8}} {
		b.Run(fmt.Sprintf("tenants=%d/workers=%d", c.tenants, c.workers), func(b *testing.B) {
			benchDecisions(b, w, c.tenants, c.workers)
		})
	}
}

// worker is one agent proposing and one person approving, in one tenant.
type worker struct {
	agent    context.Context
	reviewer context.Context
}

func benchDecisions(b *testing.B, w *testfix.World, tenants, workers int) {
	var crew []worker
	for i := range tenants {
		t := w.NewTenant(b, fmt.Sprintf("Bench %d", i))
		if _, err := w.Kernel.Actions.Define(t.Owner, actions.Input{Key: "bench.noop", Risk: mandates.RiskLow, Connector: actions.ConnectorBuiltin}); err != nil {
			b.Fatal(err)
		}
		for range workers / tenants {
			// An agent each, with limits out of the way: they are the agent's,
			// and not what this measures.
			agent, err := w.Kernel.Agents.Create(t.Owner, "bench-"+uuid.NewString()[:8], "", agents.ModeLive)
			if err != nil {
				b.Fatal(err)
			}
			if _, err := w.Kernel.Agents.SetLimits(t.Owner, agent.Id, 10_000, 100_000); err != nil {
				b.Fatal(err)
			}
			crew = append(crew, worker{agent: actor.AsAgent(context.Background(), t.Id, agent.Id), reviewer: t.Reviewer})
		}
	}
	var next atomic.Int64
	// The first error any worker meets; the others stop on theirs.
	var failed error
	var failedOnce sync.Once
	var wg sync.WaitGroup
	b.ResetTimer()
	start := time.Now()
	for _, c := range crew {
		wg.Go(func() {
			for next.Add(1) <= int64(b.N) {
				p, _, err := w.Kernel.Proposals.Propose(c.agent, proposals.Input{
					Rationale: "Bench.", IdempotencyKey: uuid.NewString(), Action: "bench.noop", Title: "noop", Payload: json.RawMessage(`{}`),
				})
				if err == nil {
					_, err = w.Kernel.Proposals.Approve(c.reviewer, p.Id, proposals.Decision{})
				}
				if err != nil {
					failedOnce.Do(func() { failed = err })
					return
				}
			}
		})
	}
	wg.Wait()
	elapsed := time.Since(start)
	b.StopTimer()
	if failed != nil {
		b.Fatal(failed)
	}
	b.ReportMetric(float64(b.N)/elapsed.Seconds(), "decisions/s")
}
