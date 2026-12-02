package day

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	portfolio "github.com/andreas-lindfalk/pgmandate/examples/portfolio"
	"github.com/andreas-lindfalk/pgmandate/internal/setup"
)

// TestMayasFileIsReadAsSheMeansIt holds the setup file the repository
// ships to what the day says of it, read by pgmandate's own reader: in the
// morning two mandates and an agent in a dry run; once she has added
// "Small ideas", three and an agent that is live.
func TestMayasFileIsReadAsSheMeansIt(t *testing.T) {
	today := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	morning := stage(portfolio.SetupYaml, "http://broker.example:8600/", "a2V5", today)
	for _, left := range []string{"BROKER_URL", "BROKER_PUBLIC_KEY", "UNTIL_"} {
		require.NotContains(t, morning, left, "nothing is left to fill in")
	}
	require.Contains(t, morning, "url: http://broker.example:8600/deliver")
	require.Contains(t, morning, `keys: ["a2V5"]`)

	file, err := setup.Parse([]byte(morning))
	require.NoError(t, err)
	require.Len(t, file.Actions, 3)
	require.Len(t, file.Mandates, 2)
	require.Equal(t, "dry_run", file.Agents[0].Mode)
	require.True(t, file.Agents[0].OnlyProposes)
	for _, action := range file.Actions[:2] {
		require.NotNil(t, action.Facts, action.Key)
		require.True(t, action.Facts.Only, "%s: a mandate reads what the broker confirms, never what the agent wrote", action.Key)
		require.True(t, action.WithoutAPerson)
	}
	require.Equal(t, "high", file.Actions[2].Risk, "adding to the watchlist is always Maya's")
	require.False(t, file.Actions[2].WithoutAPerson)
	require.Equal(t, []setup.Pair{{Claim: "held_qty", Fact: "held_qty"}}, file.Actions[1].Facts.Pairs)
	// A mandate holds for at most 366 days.
	require.Equal(t, today.AddDate(0, 0, 360).Format(time.DateOnly), file.Mandates[0].Until.String())

	day, err := withIdeas(morning)
	require.NoError(t, err)
	live, err := setup.Parse([]byte(day))
	require.NoError(t, err)
	require.Equal(t, "live", live.Agents[0].Mode)
	require.False(t, live.Agents[0].OnlyProposes)
	require.Len(t, live.Mandates, 3)
	ideas := live.Mandates[2]
	require.Equal(t, "IDEAS-1", ideas.Policy)
	require.EqualValues(t, 8, ideas.Budget)
	require.Equal(t, today.AddDate(0, 0, 14).Format(time.DateOnly), ideas.Until.String())
	require.Contains(t, ideas.Condition, "facts.order_value_cents <= 20000")

	// The rule that keeps the day true: the two mandates of the morning do
	// not change by a letter, or apply would revoke them and grant them
	// anew with their counts at zero.
	require.Equal(t, file.Mandates, live.Mandates[:2])
	require.Equal(t, file.Actions, live.Actions)

	changed := diff(morning, day)
	require.Contains(t, changed, "+     mode: live")
	require.Contains(t, changed, "-     only_proposes: true")
	require.Contains(t, changed, "+     policy: IDEAS-1")
	require.NotContains(t, changed, "PLAN-1")
	require.NotContains(t, changed, "#   policy", "a comment that goes is not shown as a change")
	require.Equal(t, 12, strings.Count(changed, "\n")+1, "two lines out, and one line and the mandate's nine in")
	evening := diff(day, morning)
	require.Equal(t, 12, strings.Count(evening, "\n")+1, "the evening undoes the morning, line for line")
	require.Contains(t, evening, "-     mode: live")
	require.Contains(t, evening, "-     policy: IDEAS-1")
	require.Contains(t, evening, "+     only_proposes: true")
	require.Empty(t, diff(morning, morning))

	_, err = withIdeas(strings.ReplaceAll(morning, ideasMarker, "# Something else:"))
	require.Error(t, err)
	_, err = withIdeas(day)
	require.Error(t, err, "an agent that is live already is not what the morning's file has")
}

// TestTheMandatesTheScenarioTriesAreTheOnesTheFileGrants keeps Maya's
// words, the drafts she tries and the file in step.
func TestTheMandatesTheScenarioTriesAreTheOnesTheFileGrants(t *testing.T) {
	scenario, err := portfolio.LoadScenario()
	require.NoError(t, err)
	day, err := withIdeas(stage(portfolio.SetupYaml, "http://b", "a2V5", time.Now()))
	require.NoError(t, err)
	file, err := setup.Parse([]byte(day))
	require.NoError(t, err)
	require.Len(t, scenario.Mandates, len(file.Mandates))
	for i, words := range scenario.Mandates {
		require.Equal(t, words.Policy, file.Mandates[i].Policy)
		require.Equal(t, words.Budget, file.Mandates[i].Budget, words.Policy)
		require.Equal(t, AgentName, file.Mandates[i].Agent)
	}
	trust, err := scenario.Moment("trust")
	require.NoError(t, err)
	require.Len(t, trust.Tries, 2)
	squash := func(text string) string { return strings.Join(strings.Fields(text), " ") }
	require.Equal(t, squash(file.Mandates[2].Condition), squash(trust.Tries[1].Condition), "the draft Maya ends on is the mandate she grants")
	require.NotEqual(t, squash(trust.Tries[0].Condition), squash(trust.Tries[1].Condition))
}
