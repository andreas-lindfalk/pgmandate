package facts

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/pkg/egress"
)

// An attempt waits a third of check_within, so that a checker slow once is
// tried again in time: never under 15 seconds, never over a minute.
func TestAnAttemptWaitsAThirdOfCheckWithin(t *testing.T) {
	for within, want := range map[time.Duration]time.Duration{
		actions.MinCheckWithin:     MinAttemptTimeout,
		30 * time.Second:           MinAttemptTimeout,
		45 * time.Second:           15 * time.Second,
		2 * time.Minute:            40 * time.Second,
		3 * time.Minute:            time.Minute,
		actions.DefaultCheckWithin: MaxAttemptTimeout,
		actions.MaxCheckWithin:     MaxAttemptTimeout,
	} {
		require.Equal(t, want, AttemptTimeout(within), within)
	}
}

// An attempt sent with time to spare waits AttemptTimeout of the action's
// check_within; one sent close to the check's deadline ends there.
func TestAnAttemptEndsByTheChecksDeadline(t *testing.T) {
	sent := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	require.Equal(t, 40*time.Second, attemptDeadline(120, sent, sent.Add(2*time.Minute)))
	require.Equal(t, MaxAttemptTimeout, attemptDeadline(300, sent, sent.Add(5*time.Minute)))
	require.Equal(t, MinAttemptTimeout, attemptDeadline(15, sent, sent.Add(15*time.Second)))
	require.Equal(t, 10*time.Second, attemptDeadline(300, sent, sent.Add(10*time.Second)), "never past the deadline")
}

// Only a failure a retry may pass completes nothing; every other outcome
// completes the check.
func TestOnlyAFailureARetryMayPassCompletesNothing(t *testing.T) {
	for _, failure := range Failures {
		want := failure != FailureUnreachable && failure != FailureTimeout && failure != FailureCheckerError
		require.Equal(t, want, Completed(OutcomeFailed, failure), failure)
	}
	require.True(t, Completed(OutcomeAttested, ""))
	require.True(t, Completed(OutcomeRefused, ""))
	require.True(t, Check{Outcome: OutcomeFailed, Failure: FailureSchema}.Completed())
	require.False(t, Check{Outcome: OutcomeFailed, Failure: FailureTimeout}.Completed())
}

// A checker that took the request and did not answer within the attempt
// timed out; one that could not be reached, or dropped the connection, is
// unreachable; one that answered a 5xx answered.
func TestAnAttemptTellsSlowFromUnreachable(t *testing.T) {
	s := &Service{client: egress.NewClient(true, MaxAttemptTimeout), allowPrivate: true}
	// The handlers that hang wait for the client to leave, or for the test
	// to end: release runs before the servers close, which waits on them.
	release := make(chan struct{})
	defer close(release)
	hang := func(r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}
	serve := func(handler http.HandlerFunc) string {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			handler(w, r)
		}))
		t.Cleanup(server.Close)
		return server.URL
	}
	post := func(url string, deadline time.Duration) answer {
		return s.post(context.Background(), url, uuid.New(), []byte(`{}`), time.Now().Unix(), "sig", deadline)
	}

	slow := serve(func(_ http.ResponseWriter, r *http.Request) { hang(r) })
	started := time.Now()
	got := post(slow, time.Second)
	require.True(t, got.timedOut, "no answer within the attempt")
	require.Less(t, time.Since(started), 5*time.Second, "the attempt's deadline holds")
	require.Equal(t, FailureTimeout, verify(got, expectation{}).failure)

	// Headers in time, the body not.
	halting := serve(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"kind":`))
		w.(http.Flusher).Flush()
		hang(r)
	})
	require.True(t, post(halting, time.Second).timedOut, "an answer cut off by the deadline is none in time")

	// Port 1 on loopback: nothing listens there, so the connection is
	// refused.
	got = post("http://127.0.0.1:1", time.Second)
	require.Error(t, got.err)
	require.False(t, got.timedOut)
	require.Equal(t, FailureUnreachable, verify(got, expectation{}).failure)

	dropping := serve(func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	})
	got = post(dropping, time.Second)
	require.Error(t, got.err)
	require.False(t, got.timedOut, "a connection dropped is not a slow answer")
	require.Equal(t, FailureUnreachable, verify(got, expectation{}).failure)

	failing := serve(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	require.Equal(t, FailureCheckerError, verify(post(failing, time.Second), expectation{}).failure)

	// An error status in time, and a body that never ends: the checker
	// answered, with an error.
	stalling := serve(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":`))
		w.(http.Flusher).Flush()
		hang(r)
	})
	got = post(stalling, time.Second)
	require.True(t, got.timedOut)
	require.Equal(t, http.StatusServiceUnavailable, got.status)
	require.Equal(t, FailureCheckerError, verify(got, expectation{}).failure)
}

// A check's retry follows River's backoff, stops at the check's deadline,
// and is never set behind now: River takes no such time and would back off
// for minutes, leaving a check open long after its time was up. A deadline
// passed by the milliseconds the last attempt took is retried a moment
// ahead, where the check ends.
func TestACheckIsRetriedAtItsDeadlineAndNeverBehindNow(t *testing.T) {
	w := &worker{}
	job := func(notAfter time.Time) *river.Job[CheckArgs] {
		return &river.Job[CheckArgs]{
			JobRow: &rivertype.JobRow{Attempt: 5, Errors: make([]rivertype.AttemptError, 4)},
			Args:   CheckArgs{NotAfter: notAfter},
		}
	}
	// Four errors back off about 256 seconds.
	far := time.Now().Add(time.Hour)
	next := w.NextRetry(job(far))
	require.True(t, next.Before(far), "a far deadline leaves the backoff alone")
	require.True(t, next.After(time.Now().Add(3*time.Minute)))

	soon := time.Now().Add(30 * time.Second)
	require.Equal(t, soon, w.NextRetry(job(soon)), "a deadline before the backoff is where the retry lands")

	for name, gone := range map[string]time.Time{
		"two milliseconds ago": time.Now().Add(-2 * time.Millisecond),
		"a minute ago":         time.Now().Add(-time.Minute),
		"now":                  time.Now(),
	} {
		before := time.Now()
		next := w.NextRetry(job(gone))
		require.True(t, next.After(before), "%s: a retry is never set behind now", name)
		require.False(t, next.After(time.Now().Add(2*time.Second)), "%s: the check ends at once, not after a backoff", name)
	}

	next = w.NextRetry(job(time.Time{}))
	require.True(t, next.After(time.Now().Add(3*time.Minute)), "no deadline, no cap")
}
