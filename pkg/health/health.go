// Package health counts what the operator's alerts read and the server's
// own counts cannot be read back from the database: failures of deliveries
// and checks since the process started (docs/design-overview.md). The
// metrics address serves them; nothing else reads them.
package health

import (
	"maps"
	"slices"
	"sync"
)

// The counters, by name and label.
const (
	// DeliveryAttemptFailures counts attempts that did not deliver, by
	// reason; DeliveryEnds counts deliveries that ended without being done,
	// by status (refused, not_sent, unknown). A delivery whose last attempt
	// failed is in both, once each.
	DeliveryAttemptFailures = "pgmandate_delivery_attempt_failures_total"
	DeliveryEnds            = "pgmandate_delivery_ends_total"
	CheckFailures           = "pgmandate_check_failures_total"
)

var (
	mu     sync.Mutex
	counts = map[string]map[string]int64{}
)

// Count adds one to the counter's label.
func Count(name, label string) {
	mu.Lock()
	defer mu.Unlock()
	if counts[name] == nil {
		counts[name] = map[string]int64{}
	}
	counts[name][label]++
}

// Counted is a counter's value for one label.
type Counted struct {
	Name, Label string
	Value       int64
}

// Snapshot is every counter, in a fixed order.
func Snapshot() []Counted {
	mu.Lock()
	defer mu.Unlock()
	var out []Counted
	for _, name := range slices.Sorted(maps.Keys(counts)) {
		for _, label := range slices.Sorted(maps.Keys(counts[name])) {
			out = append(out, Counted{Name: name, Label: label, Value: counts[name][label]})
		}
	}
	return out
}
