package mandates

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// AtMost is a count within a rolling window
// (docs/design-limits-per-key.md). On a mandate it is the budget over
// another time than the month: at most Count executions under the mandate
// within the window. On an action it is the cap per key: at most Count
// carried out for one key within the window, before the next waits for a
// person.
type AtMost struct {
	Count int64 `json:"count"`
	// WindowSeconds is the window's length, from a minute to 366 days of 24
	// hours, in whole seconds.
	WindowSeconds int64 `json:"windowSeconds"`
}

// The bounds of an AtMost, as the database checks them
// (mandate.valid_at_most, and the checks on mandate.actions).
const (
	MinWindow    = time.Minute
	MaxWindow    = 366 * 24 * time.Hour
	MaxAtMost    = 3
	maxAtMostSum = maxBudgetCount
)

// Window is the window as a duration.
func (a AtMost) Window() time.Duration { return time.Duration(a.WindowSeconds) * time.Second }

// Check says what is wrong with it, or nil.
func (a AtMost) Check() error {
	switch {
	case a.Count < 1 || a.Count > maxAtMostSum:
		return errors.New("the count is 1 to 1,000,000,000")
	// Compared as seconds: a number of seconds too large for a duration
	// would wrap around into one that looks in range.
	case a.WindowSeconds < int64(MinWindow/time.Second) || a.WindowSeconds > int64(MaxWindow/time.Second):
		return errors.New("the window is from 1 minute to 366 days")
	case a.WindowSeconds%60 != 0:
		// The database takes any number of seconds; the service keeps to
		// what a person writes and reads back: minutes, hours and days.
		return errors.New("the window is in whole minutes")
	}
	return nil
}

// String writes it as ParseAtMost reads it: 20/1h.
func (a AtMost) String() string {
	return strconv.FormatInt(a.Count, 10) + "/" + FormatWindow(a.Window())
}

// ParseAtMost reads "20/1h": a count, a slash and a window (ParseWindow).
func ParseAtMost(text string) (AtMost, error) {
	count, window, found := strings.Cut(strings.TrimSpace(text), "/")
	if !found {
		return AtMost{}, fmt.Errorf("%q is not a count and a window, such as 20/1h or 1/90d", text)
	}
	n, err := strconv.ParseInt(strings.TrimSpace(count), 10, 64)
	if err != nil {
		return AtMost{}, fmt.Errorf("%q is not a count and a window, such as 20/1h or 1/90d", text)
	}
	w, err := ParseWindow(window)
	if err != nil {
		return AtMost{}, err
	}
	result := AtMost{Count: n, WindowSeconds: int64(w / time.Second)}
	if err := result.Check(); err != nil {
		return AtMost{}, fmt.Errorf("%q: %w", text, err)
	}
	return result, nil
}

// ParseWindow reads a window as a whole number and a unit: 30m, 1h or 90d,
// a day being 24 hours, so a daylight saving change never moves it.
func ParseWindow(text string) (time.Duration, error) {
	text = strings.TrimSpace(text)
	bad := fmt.Errorf("%q is not a window: a whole number and m, h or d, such as 30m, 1h or 90d", text)
	if len(text) < 2 {
		return 0, bad
	}
	var unit time.Duration
	switch text[len(text)-1] {
	case 'm':
		unit = time.Minute
	case 'h':
		unit = time.Hour
	case 'd':
		unit = 24 * time.Hour
	default:
		return 0, bad
	}
	digits := text[:len(text)-1]
	// Digits only: no sign, no fraction and no exponent.
	if strings.Trim(digits, "0123456789") != "" {
		return 0, bad
	}
	// Bounded in its own unit, so that a large number of days cannot wrap
	// around into a window that looks in range.
	n, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || n < 1 || n > int64(MaxWindow/unit) {
		if strings.TrimLeft(digits, "0") != "" {
			return 0, fmt.Errorf("%q is not a window: a window is from 1 minute to 366 days", text)
		}
		return 0, bad
	}
	return time.Duration(n) * unit, nil
}

// FormatWindow writes a window in the largest unit that holds it whole,
// as ParseWindow reads it; a window of odd seconds, which only a write past
// the service makes, in seconds.
func FormatWindow(window time.Duration) string {
	switch {
	case window >= 24*time.Hour && window%(24*time.Hour) == 0:
		return strconv.FormatInt(int64(window/(24*time.Hour)), 10) + "d"
	case window >= time.Hour && window%time.Hour == 0:
		return strconv.FormatInt(int64(window/time.Hour), 10) + "h"
	case window >= time.Minute && window%time.Minute == 0:
		return strconv.FormatInt(int64(window/time.Minute), 10) + "m"
	}
	return strconv.FormatInt(int64(window/time.Second), 10) + "s"
}

// checkAtMost holds a mandate's "at most" to their number and bounds.
func checkAtMost(list []AtMost) error {
	if len(list) > MaxAtMost {
		return errors.New("a mandate says \"at most\" up to three times")
	}
	for _, a := range list {
		if err := a.Check(); err != nil {
			return fmt.Errorf("at most %s: %w", a, err)
		}
	}
	return nil
}
