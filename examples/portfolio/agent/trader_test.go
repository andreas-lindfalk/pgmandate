package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

// door is a stand-in for pgmandate's MCP door with the one tool Await
// uses. It answers each get_proposal with the next of its answers, the
// last one again once they run out, and keeps the wait each call asked for.
type door struct {
	server *httptest.Server

	mu      sync.Mutex
	answers []answer
	waits   []int
}

// answer is what the door says to one call: a proposal, or a refusal with
// the code pgmandate gives code.
type answer struct {
	proposal Proposal
	refusal  string
}

func newDoor(t *testing.T, answers ...answer) *door {
	t.Helper()
	d := &door{answers: answers}
	server := sdk.NewServer(&sdk.Implementation{Name: "door", Version: "1"}, nil)
	sdk.AddTool(server, &sdk.Tool{Name: "get_proposal"}, func(_ context.Context, _ *sdk.CallToolRequest, in struct {
		ProposalId  string `json:"proposal_id"`
		WaitSeconds int    `json:"wait_seconds,omitempty"`
	}) (*sdk.CallToolResult, any, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		next := d.answers[min(len(d.waits), len(d.answers)-1)]
		d.waits = append(d.waits, in.WaitSeconds)
		if next.refusal != "" {
			structured, _ := json.Marshal(map[string]any{"error": map[string]any{"code": next.refusal, "message": "refused", "retryAfterSeconds": 1}})
			return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: "refused"}}, StructuredContent: json.RawMessage(structured)}, nil, nil
		}
		next.proposal.ProposalId = in.ProposalId
		text, _ := json.Marshal(map[string]any{"proposal": next.proposal})
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: string(text)}}, StructuredContent: json.RawMessage(text)}, nil, nil
	})
	mux := http.NewServeMux()
	mux.Handle("/mcp", sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true}))
	d.server = httptest.NewServer(mux)
	t.Cleanup(d.server.Close)
	return d
}

func (d *door) asked() []int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]int{}, d.waits...)
}

func (d *door) desk(t *testing.T) *Desk {
	t.Helper()
	desk, err := Connect(context.Background(), d.server.URL, "mnd_test")
	require.NoError(t, err)
	t.Cleanup(desk.Close)
	return desk
}

// The Trader does not read a proposal again and again. It reads once, and
// when pgmandate has not yet said what becomes of the proposal, it waits
// once, at pgmandate, for as long as pgmandate lets a read wait.
func TestAwaitWaitsAtPgmandateInsteadOfReadingInALoop(t *testing.T) {
	checking := answer{proposal: Proposal{Status: "pending", Facts: "checking"}}
	told := answer{proposal: Proposal{Status: "pending", Skipped: "condition_not_met", Facts: "attested"}}

	// Settled already: one read, and no wait.
	door := newDoor(t, told)
	p, err := door.desk(t).Await(context.Background(), "p-1", Proposal.Settled, 90*time.Second)
	require.NoError(t, err)
	require.Equal(t, "p-1", p.ProposalId)
	require.Equal(t, "condition_not_met", p.Skipped)
	require.Equal(t, []int{0}, door.asked())

	// Not settled yet: the one read after it waits, the longest a read may.
	door = newDoor(t, checking, told)
	p, err = door.desk(t).Await(context.Background(), "p-2", Proposal.Settled, 90*time.Second)
	require.NoError(t, err)
	require.Equal(t, "condition_not_met", p.Skipped)
	require.Equal(t, []int{0, 50}, door.asked())

	// With less time than that, it waits the time it has, in whole seconds.
	door = newDoor(t, checking, told)
	_, err = door.desk(t).Await(context.Background(), "p-3", Proposal.Settled, 20*time.Second)
	require.NoError(t, err)
	require.Equal(t, []int{0, 19}, door.asked())

	// A wait that ran out is followed by another, until the time is up.
	door = newDoor(t, checking)
	started := time.Now()
	p, err = door.desk(t).Await(context.Background(), "p-4", Proposal.Settled, 700*time.Millisecond)
	require.ErrorContains(t, err, `did not settle in 700ms: status pending, skipped "", facts "checking"`)
	require.Equal(t, "p-4", p.ProposalId, "what it last read comes back with the error")
	require.Less(t, time.Since(started), 5*time.Second)
	asked := door.asked()
	require.GreaterOrEqual(t, len(asked), 2)
	require.Zero(t, asked[0])
	for _, wait := range asked[1:] {
		require.Equal(t, 1, wait, "never a read without a wait after the first: that would be a loop of reads")
	}
}

// Told to slow down, the Trader waits as long as it is told and sends the
// same call again; any other refusal is an error.
func TestAReadRefusedForItsRateIsSentAgain(t *testing.T) {
	door := newDoor(t, answer{refusal: "rate_limited"}, answer{proposal: Proposal{Status: "executed"}})
	started := time.Now()
	p, err := door.desk(t).Await(context.Background(), "p-1", Proposal.Settled, 90*time.Second)
	require.NoError(t, err)
	require.Equal(t, "executed", p.Status)
	require.Equal(t, []int{0, 0}, door.asked(), "the same call again")
	require.GreaterOrEqual(t, time.Since(started), time.Second, "after the second it was told to wait")

	door = newDoor(t, answer{refusal: "not_found"})
	_, err = door.desk(t).Await(context.Background(), "p-2", Proposal.Settled, 90*time.Second)
	require.ErrorContains(t, err, "get_proposal was refused")
	require.Equal(t, []int{0}, door.asked())
}
