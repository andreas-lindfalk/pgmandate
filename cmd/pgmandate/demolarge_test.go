package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// demo -large defines actions with receivers on this machine, so it seeds
// only a database on this machine unless told otherwise.
func TestTheLargeDemoSeedsOnlyALocalDatabase(t *testing.T) {
	for raw, local := range map[string]bool{
		"postgres://u:p@127.0.0.1:5432/mandate":        true,
		"postgres://u:p@localhost/mandate":             true,
		"postgres://u:p@[::1]:5432/mandate":            true,
		"postgres:///mandate?host=/var/run/postgresql": true,
		"postgres://u:p@db.example.com:5432/mandate":   false,
		"postgres://u:p@10.0.0.5:5432/mandate":         false,
		"::not a url":                                  false,
	} {
		require.Equal(t, local, localDatabase(raw), raw)
	}
}

// What is about a ticket names it as its case, and one shadow proposal in
// sixty is a second run's attempt at a ticket the first tried, so the web
// UI's attempts and its filter by case have something to show
// (web/e2e/lists.spec.ts).
func TestTheLargeDemoNamesEachTicketsCase(t *testing.T) {
	// The shadow agent shares triage-bot's name, as in the demo itself.
	support, billing, triage, shadow := &largeAgent{name: "support-bot"}, &largeAgent{name: "billing-bot"}, &largeAgent{name: "triage-bot"}, &largeAgent{name: "triage-bot"}
	l := &largeDemo{total: 200}
	plan := l.plan(support, billing, triage, shadow)
	require.Len(t, plan, 200)
	cases := map[string][]int{}
	for i, p := range plan {
		ticket, ok := p.payload["ticket_id"].(string)
		if !ok {
			require.Empty(t, p.caseRef, "%d: only a ticket is a case", i)
			continue
		}
		require.Equal(t, "ticket:"+ticket, p.caseRef, i)
		require.Contains(t, p.title, ticket, "%d: the title names the ticket of the payload", i)
		require.Equal(t, i%60 == 37, p.again, i)
		cases[p.caseRef] = append(cases[p.caseRef], i)
	}
	tried := 0
	for ref, at := range cases {
		if len(at) == 1 {
			continue
		}
		require.Equal(t, []int{at[1] - 20, at[1]}, at, ref)
		require.False(t, plan[at[0]].again, ref)
		require.True(t, plan[at[1]].again, ref)
		require.Same(t, shadow, plan[at[0]].agent, "a case is one agent's")
		require.Same(t, shadow, plan[at[1]].agent)
		tried++
	}
	require.Equal(t, 3, tried, "i = 37, 97 and 157")
	require.Equal(t, []int{17, 37}, cases["ticket:T-10017"], "the e2e test opens this case")
}
