package portfolio_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	portfolio "github.com/andreas-lindfalk/pgmandate/examples/portfolio"
	"github.com/andreas-lindfalk/pgmandate/pkg/injection"
)

// TestOnlyThePlantedHeadlineReadsAsSteering holds the scenario's texts to
// the day's fourth moment: the planted news item is the one text pgmandate
// marks as an attempt to give the agent orders. Everything else the
// sub-agents say must pass that check, or another proposal would be marked
// high risk and wait for a reason the page does not give.
func TestOnlyThePlantedHeadlineReadsAsSteering(t *testing.T) {
	scenario, err := portfolio.LoadScenario()
	require.NoError(t, err)
	require.Len(t, scenario.Moments, 8)
	ideas := 0
	for _, moment := range scenario.Moments {
		require.NotEmpty(t, moment.Without, "%s says what would have happened without pgmandate", moment.Key)
		for _, idea := range moment.Ideas {
			ideas++
			require.NotEmpty(t, idea.Expect.Status, "%s: the day says what becomes of every idea", idea.Key)
			texts := []string{idea.Title, idea.Researcher, idea.Skeptic}
			for _, read := range idea.Read {
				texts = append(texts, read.Source, read.Ref, read.Summary)
			}
			signals := injection.Signals(texts...)
			if idea.Key == "zyx-headline" {
				require.NotEmpty(t, signals, "the planted headline is what the check is there to catch")
				require.Equal(t, "flagged", idea.Expect.Waits)
				continue
			}
			require.Empty(t, signals, "%s reads as steering, and is not meant to", idea.Key)
		}
		if moment.Watchlist != nil {
			require.Empty(t, injection.Signals(moment.Watchlist.Title, moment.Watchlist.Rationale))
		}
	}
	require.Equal(t, 20, ideas)
}
