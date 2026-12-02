package main

import (
	"bytes"
	"context"
	"net"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate/pkg/health"
	"github.com/andreas-lindfalk/pgmandate/pkg/testkit"
)

// The metrics page: every metric with its help and kind, labelled by tenant
// or summed across them, and nothing beyond the alerts' metrics.
func TestTheMetricsPage(t *testing.T) {
	ctx := context.Background()
	pg, err := testkit.StartPostgres(ctx)
	require.NoError(t, err)
	defer pg.Close()
	health.Count(health.DeliveryEnds, "refused")
	health.Count(health.DeliveryAttemptFailures, "timeout")
	// A tenant's sweep that failed for good, as River leaves one after its
	// last attempt.
	_, err = pg.Owner.Exec(ctx, `INSERT INTO mandate_river.river_job (args, kind, max_attempts, attempt, attempted_at, queue, state, finalized_at)
		VALUES ('{}', 'mandate.sweep_tenant', 3, 3, now(), 'default', 'discarded', now())`)
	require.NoError(t, err)

	metrics, err := readMetrics(ctx, pg.App, true)
	require.NoError(t, err)
	var out bytes.Buffer
	writeMetrics(&out, metrics)
	page := out.String()
	require.Contains(t, page, "# TYPE pgmandate_db_connections gauge\n")
	require.Contains(t, page, `pgmandate_db_connections{state="max"} `)
	require.Contains(t, page, "# TYPE pgmandate_delivery_ends_total counter\n")
	require.Contains(t, page, `pgmandate_delivery_ends_total{status="refused"} `)
	require.Contains(t, page, `pgmandate_delivery_attempt_failures_total{reason="timeout"} `)
	require.Contains(t, page, "pgmandate_sweep_last_seconds ", "never absent: with no sweep completed, the time since start")
	require.Contains(t, page, `pgmandate_jobs_failed_last_hour{queue="default",kind="mandate.sweep_tenant"} 1`, "work that failed for good shows")
	for _, line := range strings.Split(strings.TrimSpace(page), "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		name, _, _ := strings.Cut(line, "{")
		name, _, _ = strings.Cut(name, " ")
		_, known := metricHelp[name]
		require.True(t, known, "%s feeds an alert the docs name", name)
	}

	require.Equal(t, `{tenant="t-1",status="unknown"}`, labelText([][2]string{{"tenant", "t-1"}, {"status", "unknown"}}))
	require.Equal(t, `{status="a\"b\\c"}`, labelText([][2]string{{"status", `a"b\c`}}), "a label's value is escaped")
	require.Empty(t, labelText(nil))

	// The address people and agents reach answers /metrics with 404, not
	// with the web app's page and 200, which a scraper would take for metrics.
	src, err := os.ReadFile("main.go")
	require.NoError(t, err)
	require.Contains(t, string(src), `mux.HandleFunc("/metrics", http.NotFound)`)
}

// The counts across tenants are labelled by tenant, or without tenants
// summed across them, the oldest of an age.
func TestCountsAcrossTenantsByTenantOrSummed(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	counted := []healthCount{
		{"deliveries_stuck", a, "unknown", 2},
		{"deliveries_stuck", b, "unknown", 3},
		{"deliveries_stuck", b, "not_sent", 1},
		{"waiting_oldest_seconds", a, "", 60},
		{"waiting_oldest_seconds", b, "", 900},
	}
	var out bytes.Buffer
	writeMetrics(&out, fromHealthCounts(counted, true))
	require.Contains(t, out.String(), `pgmandate_deliveries_stuck{tenant="`+a.String()+`",status="unknown"} 2`)
	require.Contains(t, out.String(), `pgmandate_waiting_oldest_seconds{tenant="`+b.String()+`"} 900`)

	out.Reset()
	writeMetrics(&out, fromHealthCounts(counted, false))
	require.Contains(t, out.String(), `pgmandate_deliveries_stuck{status="unknown"} 5`, "summed")
	require.Contains(t, out.String(), `pgmandate_deliveries_stuck{status="not_sent"} 1`)
	require.Contains(t, out.String(), "pgmandate_waiting_oldest_seconds 900\n", "the oldest, not a sum of ages")
	require.NotContains(t, out.String(), "tenant=")
}

// A metrics address that cannot be had stops the start.
func TestAMetricsAddressInUseStopsTheStart(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer taken.Close() //nolint:errcheck
	_, err = listenMetrics(taken.Addr().String())
	require.ErrorContains(t, err, "MANDATE_METRICS_ADDR")
}
