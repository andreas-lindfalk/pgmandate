package mandates

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A window is a whole number of minutes, hours or days, from a minute to
// 366 days, and no number is large enough to wrap around into one.
func TestAWindowIsReadAndWrittenInWholeUnits(t *testing.T) {
	for text, want := range map[string]time.Duration{
		"1m": time.Minute, "30m": 30 * time.Minute, "1h": time.Hour, "36h": 36 * time.Hour, "90d": 90 * 24 * time.Hour, "366d": 366 * 24 * time.Hour,
		" 2h ": 2 * time.Hour, "527040m": 366 * 24 * time.Hour,
	} {
		got, err := ParseWindow(text)
		require.NoError(t, err, text)
		require.Equal(t, want, got, text)
	}
	for _, text := range []string{
		"", "m", "0m", "-1h", "1.5h", "1e3m", "90", "90s", "1w", "h1", "+1h",
		// Past 366 days in each unit, and far past, where a duration wraps.
		"367d", "8785h", "527041m", "213504d", "106752d", "9223372036854775807d", "99999999999999999999m",
	} {
		_, err := ParseWindow(text)
		require.Error(t, err, text)
	}
	for seconds, want := range map[int64]string{60: "1m", 1800: "30m", 3600: "1h", 5400: "90m", 86400: "1d", 129600: "36h", 7776000: "90d", 31622400: "366d", 90: "90s"} {
		require.Equal(t, want, FormatWindow(time.Duration(seconds)*time.Second))
	}
}

func TestAnAtMostIsACountWithinAWindowOfWholeMinutes(t *testing.T) {
	require.NoError(t, AtMost{Count: 1, WindowSeconds: 60}.Check())
	require.NoError(t, AtMost{Count: 1_000_000_000, WindowSeconds: 366 * 86400}.Check())
	for name, a := range map[string]AtMost{
		"no count":             {Count: 0, WindowSeconds: 3600},
		"a negative count":     {Count: -1, WindowSeconds: 3600},
		"a count too large":    {Count: 1_000_000_001, WindowSeconds: 3600},
		"under a minute":       {Count: 1, WindowSeconds: 59},
		"no window":            {Count: 1, WindowSeconds: 0},
		"a negative window":    {Count: 1, WindowSeconds: -3600},
		"past 366 days":        {Count: 1, WindowSeconds: 366*86400 + 60},
		"odd seconds":          {Count: 1, WindowSeconds: 90},
		"seconds that wrap":    {Count: 1, WindowSeconds: 3600 + 1<<55},
		"the largest there is": {Count: 1, WindowSeconds: 1<<63 - 1},
	} {
		require.Error(t, a.Check(), name)
	}
	parsed, err := ParseAtMost("20/1h")
	require.NoError(t, err)
	require.Equal(t, AtMost{Count: 20, WindowSeconds: 3600}, parsed)
	require.Equal(t, "20/1h", parsed.String())
	for _, text := range []string{"", "20", "/1h", "20/", "x/1h", "20/1x", "0/1h", "20/367d", "1.5/1h"} {
		_, err := ParseAtMost(text)
		require.Error(t, err, text)
	}
}
