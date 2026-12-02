package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/andreas-lindfalk/pgmandate/pkg/health"
	"github.com/andreas-lindfalk/pgmandate/pkg/jobs"
)

// started is when this process started: the sweep's gauge counts from it
// while no sweep has completed.
var started = time.Now()

// metric is one line of the metrics page: a name, labels and a value.
type metric struct {
	name   string
	labels [][2]string
	value  float64
}

// metricHelp says, for each metric, what it is and the alert it feeds
// (docs/running.md, "Watching it"). There are no others.
var metricHelp = map[string]struct{ kind, help string }{
	"pgmandate_jobs_oldest_seconds":    {"gauge", "Age of the oldest job due, by queue and state (available, retryable, or running since): the job queue is stuck."},
	"pgmandate_jobs_failed_last_hour":  {"gauge", "Jobs that failed for good in the last hour, by queue and kind: work keeps failing."},
	"pgmandate_sweep_last_seconds":     {"gauge", "Seconds since the sweep last completed: the sweep has stopped."},
	"pgmandate_deliveries_stuck":       {"gauge", "Deliveries a person must settle (unknown) or send again (not_sent, last day), by tenant."},
	"pgmandate_waiting_oldest_seconds": {"gauge", "How long the oldest live proposal has waited for a person, by tenant."},
	"pgmandate_budgets_nearly_spent":   {"gauge", "Mandates in force at 80% or more of this month's budget, by tenant."},
	"pgmandate_db_connections":         {"gauge", "Connections of the server's pool, by state: the pool is exhausted."},
	health.DeliveryAttemptFailures:     {"counter", "Delivery attempts that did not deliver, by reason, since start: receivers are failing."},
	health.DeliveryEnds:                {"counter", "Deliveries that ended without being done, by status (refused, not_sent, unknown), since start."},
	health.CheckFailures:               {"counter", "Checks of facts that did not attest them, by failure, since start."},
}

// listenMetrics takes the metrics address before the server starts, so an
// address that cannot be had stops the start rather than leave the alerts
// blind.
func listenMetrics(addr string) (net.Listener, error) {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("MANDATE_METRICS_ADDR: %w", err)
	}
	return listener, nil
}

// serveMetrics serves the metrics page on its own listener, apart from the
// address people and agents reach, until ctx ends. withTenants labels
// counts by tenant id.
func serveMetrics(ctx context.Context, listener net.Listener, pool *pgxpool.Pool, withTenants bool) error {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		read, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		metrics, err := readMetrics(read, pool, withTenants)
		if err != nil {
			slog.WarnContext(read, "the metrics could not be read", "error", err)
			http.Error(w, "metrics unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		writeMetrics(w, metrics)
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		_ = server.Close()
	}()
	slog.InfoContext(ctx, "metrics served", "addr", listener.Addr().String())
	if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

// readMetrics reads every metric: the counts across tenants from the database
// (mandate.health_counts), the job queue, the pool and the counters.
func readMetrics(ctx context.Context, pool *pgxpool.Pool, withTenants bool) ([]metric, error) {
	rows, err := pool.Query(ctx, `SELECT metric, tenant_id, label, value FROM mandate.health_counts()`)
	if err != nil {
		return nil, err
	}
	var counted []healthCount
	for rows.Next() {
		var c healthCount
		if err := rows.Scan(&c.metric, &c.tenant, &c.label, &c.value); err != nil {
			rows.Close()
			return nil, err
		}
		counted = append(counted, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := fromHealthCounts(counted, withTenants)

	// Jobs due and not done: waiting to run, waiting to be tried again (as
	// a tenant's sweep that keeps failing), or running, since they began.
	queues, err := pool.Query(ctx, `SELECT queue, state::text,
			extract(epoch FROM now() - min(CASE WHEN state = 'running' THEN attempted_at ELSE scheduled_at END))::float8
		FROM `+jobs.Schema+`.river_job
		WHERE (state IN ('available', 'retryable') AND scheduled_at <= now()) OR state = 'running'
		GROUP BY queue, state`)
	if err != nil {
		return nil, err
	}
	for queues.Next() {
		var queue, state string
		var age float64
		if err := queues.Scan(&queue, &state, &age); err != nil {
			queues.Close()
			return nil, err
		}
		out = append(out, metric{"pgmandate_jobs_oldest_seconds", [][2]string{{"queue", queue}, {"state", state}}, age})
	}
	queues.Close()
	if err := queues.Err(); err != nil {
		return nil, err
	}
	// The last sweep that completed. River keeps completed jobs a day, so
	// with none left (a sweep stopped that long, or none yet) the gauge is
	// the time since this process started: never absent, so an alert on it
	// fires rather than resolves.
	var sweep *float64
	if err := pool.QueryRow(ctx, `SELECT extract(epoch FROM now() - max(finalized_at))::float8 FROM `+jobs.Schema+`.river_job
		WHERE kind = 'mandate.sweep' AND state = 'completed'`).Scan(&sweep); err != nil {
		return nil, err
	}
	if sweep == nil {
		since := time.Since(started).Seconds()
		sweep = &since
	}
	out = append(out, metric{"pgmandate_sweep_last_seconds", nil, *sweep})

	// Jobs that failed for good in the last hour: a job that keeps failing
	// is tried again for a moment and then given up, so this is what shows
	// it, not the age of the jobs due.
	discarded, err := pool.Query(ctx, `SELECT queue, kind, count(*)::float8 FROM `+jobs.Schema+`.river_job
		WHERE state = 'discarded' AND finalized_at > now() - interval '1 hour' GROUP BY queue, kind`)
	if err != nil {
		return nil, err
	}
	for discarded.Next() {
		var queue, kind string
		var n float64
		if err := discarded.Scan(&queue, &kind, &n); err != nil {
			discarded.Close()
			return nil, err
		}
		out = append(out, metric{"pgmandate_jobs_failed_last_hour", [][2]string{{"queue", queue}, {"kind", kind}}, n})
	}
	discarded.Close()
	if err := discarded.Err(); err != nil {
		return nil, err
	}

	stat := pool.Stat()
	for state, n := range map[string]int32{"acquired": stat.AcquiredConns(), "idle": stat.IdleConns(), "max": stat.MaxConns()} {
		out = append(out, metric{"pgmandate_db_connections", [][2]string{{"state", state}}, float64(n)})
	}
	for _, c := range health.Snapshot() {
		label := "reason"
		switch c.Name {
		case health.CheckFailures:
			label = "failure"
		case health.DeliveryEnds:
			label = "status"
		}
		out = append(out, metric{c.Name, [][2]string{{label, c.Label}}, float64(c.Value)})
	}
	return out, nil
}

// healthCount is a row of mandate.health_counts().
type healthCount struct {
	metric string
	tenant uuid.UUID
	label  string
	value  float64
}

// fromHealthCounts makes the metrics of the counts across tenants: labelled
// by tenant, or without tenants summed across them, the oldest of an age.
func fromHealthCounts(counted []healthCount, withTenants bool) []metric {
	var out []metric
	type key struct{ name, label string }
	merged := map[key]float64{}
	var order []key
	for _, c := range counted {
		name := "pgmandate_" + c.metric
		if withTenants {
			labels := [][2]string{{"tenant", c.tenant.String()}}
			if c.label != "" {
				labels = append(labels, [2]string{"status", c.label})
			}
			out = append(out, metric{name, labels, c.value})
			continue
		}
		k := key{name, c.label}
		if _, seen := merged[k]; !seen {
			order = append(order, k)
		}
		if strings.HasSuffix(name, "_seconds") {
			merged[k] = max(merged[k], c.value)
		} else {
			merged[k] += c.value
		}
	}
	for _, k := range order {
		var labels [][2]string
		if k.label != "" {
			labels = [][2]string{{"status", k.label}}
		}
		out = append(out, metric{k.name, labels, merged[k]})
	}
	return out
}

// writeMetrics writes the Prometheus text form: each metric's help and
// type once, then its lines, in a fixed order.
func writeMetrics(w io.Writer, metrics []metric) {
	sort.SliceStable(metrics, func(i, j int) bool {
		if metrics[i].name != metrics[j].name {
			return metrics[i].name < metrics[j].name
		}
		return labelText(metrics[i].labels) < labelText(metrics[j].labels)
	})
	last := ""
	for _, m := range metrics {
		if m.name != last {
			if h, ok := metricHelp[m.name]; ok {
				fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", m.name, h.help, m.name, h.kind)
			}
			last = m.name
		}
		fmt.Fprintf(w, "%s%s %s\n", m.name, labelText(m.labels), strconv.FormatFloat(m.value, 'g', -1, 64))
	}
}

func labelText(labels [][2]string) string {
	if len(labels) == 0 {
		return ""
	}
	parts := make([]string, 0, len(labels))
	for _, l := range labels {
		parts = append(parts, l[0]+`="`+strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(l[1])+`"`)
	}
	return "{" + strings.Join(parts, ",") + "}"
}
