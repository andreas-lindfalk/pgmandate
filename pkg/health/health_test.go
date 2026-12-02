package health

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCountersCountByLabelInAFixedOrder(t *testing.T) {
	before := map[string]int64{}
	for _, c := range Snapshot() {
		before[c.Name+"|"+c.Label] = c.Value
	}
	Count(CheckFailures, "timeout")
	Count(DeliveryEnds, "refused")
	Count(DeliveryEnds, "refused")
	got := map[string]int64{}
	var order []string
	for _, c := range Snapshot() {
		got[c.Name+"|"+c.Label] = c.Value
		order = append(order, c.Name+"|"+c.Label)
	}
	require.Equal(t, before[DeliveryEnds+"|refused"]+2, got[DeliveryEnds+"|refused"])
	require.Equal(t, before[CheckFailures+"|timeout"]+1, got[CheckFailures+"|timeout"])
	require.IsNonDecreasing(t, order, "sorted by name, then label")
}
