package proposals

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// A list keeps the newest TryListLimit proposals of those given oldest
// first, newest first once turned, and counts them all.
func TestATryListKeepsTheNewest(t *testing.T) {
	var list TryList
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	for i := range TryListLimit + 5 {
		list.add(TriedProposal{ProposedAt: start.Add(time.Duration(i) * time.Minute)})
	}
	newestFirst(list.Proposals)
	require.Equal(t, int64(TryListLimit+5), list.Total)
	require.Len(t, list.Proposals, TryListLimit)
	require.Equal(t, start.Add(time.Duration(TryListLimit+4)*time.Minute), list.Proposals[0].ProposedAt, "the newest first")
	require.Equal(t, start.Add(5*time.Minute), list.Proposals[TryListLimit-1].ProposedAt, "the five oldest left out")
}

func TestTryCountsByVerdict(t *testing.T) {
	var c TryCounts
	for _, v := range []string{VerdictApprove, VerdictEdit, VerdictEdit, VerdictReject, "", ""} {
		c.add(v)
	}
	require.Equal(t, TryCounts{Approve: 1, Edit: 2, Reject: 1, None: 2}, c)
}

// Tries take a quarter of the pool's connections, at least one and at most
// four, so they never take the connections everything else needs.
func TestTriesTakeAQuarterOfThePool(t *testing.T) {
	for conns, want := range map[int32]int{1: 1, 4: 1, 7: 1, 8: 2, 12: 3, 16: 4, 64: 4} {
		config, err := pgxpool.ParseConfig("postgres://localhost/x")
		require.NoError(t, err)
		config.MaxConns = conns
		pool, err := pgxpool.NewWithConfig(context.Background(), config)
		require.NoError(t, err)
		require.Equal(t, want, tryPlaces(pool), "a pool of %d", conns)
		pool.Close()
	}
	require.Equal(t, 1, tryPlaces(nil))
}
