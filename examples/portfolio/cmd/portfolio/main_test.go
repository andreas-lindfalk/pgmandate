package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	portfolio "github.com/andreas-lindfalk/pgmandate/examples/portfolio"
	"github.com/andreas-lindfalk/pgmandate/examples/portfolio/day"
)

func serve(t *testing.T) *httptest.Server {
	t.Helper()
	scenario, err := portfolio.LoadScenario()
	require.NoError(t, err)
	// No pgmandate is running: what is served before the day begins.
	d, err := day.New(day.Config{PgmandateUrl: "http://127.0.0.1:1", Binary: "pgmandate", BrokerUrl: "http://127.0.0.1:1", WorkDir: t.TempDir(), Scenario: scenario, Seed: 7})
	require.NoError(t, err)
	mux, err := handler(d)
	require.NoError(t, err)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func get(t *testing.T, url string) (int, string, http.Header) {
	t.Helper()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Get(url)
	require.NoError(t, err)
	defer res.Body.Close() //nolint:errcheck
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	return res.StatusCode, string(body), res.Header
}

// TestThePageIsOneFileThatAsksNothingOfTheNetwork holds the page to what
// lets it be embedded and shown offline: one file, which loads nothing
// from anywhere but the server it came from, and says on it that the day
// is a simulation.
func TestThePageIsOneFileThatAsksNothingOfTheNetwork(t *testing.T) {
	server := serve(t)
	status, html, _ := get(t, server.URL+"/")
	require.Equal(t, http.StatusOK, status)
	require.Contains(t, html, "<title>")
	require.Contains(t, html, "/api/state", "it reads the day from its own server")
	require.NotRegexp(t, regexp.MustCompile(`(?i)(src|href)\s*=\s*["']?(https?:)?//`), html, "nothing is loaded from another server")
	require.NotRegexp(t, regexp.MustCompile(`(?i)@import|url\(\s*["']?https?:`), html, "no stylesheet or font from the network")
	require.Contains(t, strings.ToLower(html), "simulation", "it shows that the day is a simulation")
}

// TestBeforeTheDayThePageHasItsStateAndTheDoorsAnswerNothing: the state
// is there from the start, every moment waiting; nobody is signed in as
// Maya before her account exists; and the broker's doors confirm and place
// nothing until the broker has been told whom it serves.
func TestBeforeTheDayThePageHasItsStateAndTheDoorsAnswerNothing(t *testing.T) {
	server := serve(t)
	status, body, header := get(t, server.URL+"/api/state")
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, "no-store", header.Get("Cache-Control"))
	var state day.State
	require.NoError(t, json.Unmarshal([]byte(body), &state))
	require.Equal(t, "starting", state.Run.State)
	require.Contains(t, state.Simulation, "no real money")
	require.True(t, state.Scripted)
	require.Len(t, state.Moments, 8)
	require.Len(t, state.Mandates, 3)
	require.Len(t, state.Team, 4)
	for _, moment := range state.Moments {
		require.Equal(t, "waiting", moment.State)
		require.NotNil(t, moment.Beats)
	}
	require.NotContains(t, body, `"beats":null`)

	status, _, _ = get(t, server.URL+"/sign-in")
	require.Equal(t, http.StatusServiceUnavailable, status)

	for _, door := range []string{"/deliver", "/check"} {
		res, err := http.Post(server.URL+door, "application/json", strings.NewReader(`{}`))
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
		require.Equal(t, http.StatusServiceUnavailable, res.StatusCode, door)
		status, _, _ := get(t, server.URL+door)
		require.Equal(t, http.StatusNotFound, status, "a door is posted to: read, it is not there")
	}
}
