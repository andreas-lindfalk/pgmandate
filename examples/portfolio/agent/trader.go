package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Proposal is what pgmandate tells the agent became of a proposal.
type Proposal struct {
	ProposalId string   `json:"proposalId"`
	Action     string   `json:"action"`
	Title      string   `json:"title"`
	Risk       string   `json:"risk"`
	Flags      []string `json:"flags"`
	// Status is pending, executed, approved, rejected, withdrawn or
	// expired, and for a dry run would_allow or dismissed.
	Status string `json:"status"`
	// Skipped is why no mandate allowed it, as a code; Outcome and Next say
	// the same in words.
	Skipped string   `json:"skipped"`
	Outcome string   `json:"outcome"`
	Next    string   `json:"next"`
	Unmet   []string `json:"unmet"`
	// Facts is checking, attested or failed, for an action with a checker.
	Facts        string `json:"facts"`
	DryRun       bool   `json:"dryRun"`
	Reason       string `json:"reason"`
	DecisionNote string `json:"decisionNote"`
	Delivery     *struct {
		Status string `json:"status"`
		Error  string `json:"error"`
	} `json:"delivery"`
	Result         json.RawMessage `json:"result"`
	Refusal        json.RawMessage `json:"refusal"`
	ExecutionBasis *struct {
		PolicyRef string `json:"policyRef"`
	} `json:"executionBasis"`
}

// Settled says whether pgmandate has said what becomes of the proposal
// for now: decided, or waiting for a person with the reason known.
func (p Proposal) Settled() bool {
	if p.Status != "pending" {
		return true
	}
	return p.Skipped != "" && p.Facts != "checking"
}

// Delivered says whether a decided proposal has reached its end at the
// broker: carried out, refused, or not delivered.
func (p Proposal) Delivered() bool {
	return p.Delivery != nil && p.Delivery.Status != "" && p.Delivery.Status != "pending"
}

// Desk is the Trader's connection to pgmandate: an MCP client with the
// agent's token. It is all the agent has. It holds no broker key.
type Desk struct {
	session *sdk.ClientSession
	// pace keeps the agent's calls apart: pgmandate allows each token a
	// few calls a second, and an agent that keeps within that is never
	// told to wait.
	pace sync.Mutex
	last time.Time
}

// callEvery is the least time between two of the agent's calls.
const callEvery = 260 * time.Millisecond

type bearer struct{ token string }

func (b bearer) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(req)
}

// Connect opens the Trader's MCP session at pgmandate's /mcp.
func Connect(ctx context.Context, pgmandateUrl, token string) (*Desk, error) {
	client := sdk.NewClient(&sdk.Implementation{Name: "portfolio-example", Version: "1"}, nil)
	session, err := client.Connect(ctx, &sdk.StreamableClientTransport{
		Endpoint: strings.TrimSuffix(pgmandateUrl, "/") + "/mcp", HTTPClient: &http.Client{Transport: bearer{token}}, MaxRetries: -1,
	}, nil)
	if err != nil {
		return nil, fmt.Errorf("agent: connect to pgmandate: %w", err)
	}
	return &Desk{session: session}, nil
}

// Close ends the session.
func (d *Desk) Close() { _ = d.session.Close() }

// call calls one of pgmandate's tools and reads its answer.
func (d *Desk) call(ctx context.Context, tool string, arguments any, into any) error {
	return d.callPaced(ctx, tool, arguments, into, true)
}

// callPaced is call, taking a turn first unless the caller already took
// one for it.
func (d *Desk) callPaced(ctx context.Context, tool string, arguments any, into any, paced bool) error {
	var text string
	for attempt := 0; ; attempt++ {
		if paced || attempt > 0 {
			if err := d.turn(ctx); err != nil {
				return err
			}
		}
		result, err := d.session.CallTool(ctx, &sdk.CallToolParams{Name: tool, Arguments: arguments})
		if err != nil {
			return fmt.Errorf("agent: %s: %w", tool, err)
		}
		text = ""
		for _, content := range result.Content {
			if t, ok := content.(*sdk.TextContent); ok {
				text += t.Text
			}
		}
		if !result.IsError {
			break
		}
		// pgmandate's refusals carry a code for code beside the words for
		// a model. Told to slow down, the agent waits as long as it is
		// told to and sends the same call again: nothing was stored, and a
		// proposal's key makes sending it twice safe in any case.
		var refusal struct {
			Error struct {
				Code              string `json:"code"`
				RetryAfterSeconds int    `json:"retryAfterSeconds"`
			} `json:"error"`
		}
		if structured, err := json.Marshal(result.StructuredContent); err == nil {
			_ = json.Unmarshal(structured, &refusal)
		}
		if refusal.Error.Code == "rate_limited" && attempt < 5 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(max(refusal.Error.RetryAfterSeconds, 1)) * time.Second):
			}
			continue
		}
		return fmt.Errorf("agent: %s was refused: %s", tool, text)
	}
	if into == nil {
		return nil
	}
	if err := json.Unmarshal([]byte(text), into); err != nil {
		return fmt.Errorf("agent: %s answered what is not JSON: %w", tool, err)
	}
	return nil
}

// turn waits until the agent may call again.
func (d *Desk) turn(ctx context.Context) error {
	d.pace.Lock()
	defer d.pace.Unlock()
	if wait := time.Until(d.last.Add(callEvery)); wait > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
	d.last = time.Now()
	return nil
}

// Propose proposes a draft. The key names this one request: the same key
// again returns the first proposal, and nothing is done twice.
func (d *Desk) Propose(ctx context.Context, draft Draft, run, key string) (Proposal, error) {
	return d.propose(ctx, draft, run, key, true)
}

func (d *Desk) propose(ctx context.Context, draft Draft, run, key string, paced bool) (Proposal, error) {
	arguments := map[string]any{
		"action": draft.Idea.Action, "title": draft.Title, "payload": draft.Order,
		"run_id": run, "idempotency_key": key, "rationale": draft.Rationale(), "evidence": draft.Evidence,
		"model": "scripted", "agent_version": "portfolio-example-1",
	}
	if draft.AsOf != nil {
		arguments["as_of"] = draft.AsOf.UTC().Format(time.RFC3339)
	}
	var answer struct {
		Proposal Proposal `json:"proposal"`
	}
	if err := d.callPaced(ctx, "propose", arguments, &answer, paced); err != nil {
		return Proposal{}, err
	}
	if answer.Proposal.ProposalId == "" {
		return Proposal{}, errors.New("agent: propose answered no proposal")
	}
	return answer.Proposal, nil
}

// ProposeTogether sends several proposals at the same moment, as lines
// of the agent's work that do not wait for each other do. Which of them
// reaches pgmandate first is not the agent's to say.
func (d *Desk) ProposeTogether(ctx context.Context, drafts []Draft, run string, keys []string) ([]Proposal, error) {
	proposals, errs := make([]Proposal, len(drafts)), make([]error, len(drafts))
	// One turn for all of them, and the turns they would have taken one
	// by one are left unused after it, so the agent's pace holds.
	if err := d.turn(ctx); err != nil {
		return nil, err
	}
	d.pace.Lock()
	d.last = d.last.Add(time.Duration(len(drafts)-1) * callEvery)
	d.pace.Unlock()
	var together sync.WaitGroup
	for i := range drafts {
		together.Add(1)
		go func() {
			defer together.Done()
			proposals[i], errs[i] = d.propose(ctx, drafts[i], run, keys[i], false)
		}()
	}
	together.Wait()
	return proposals, errors.Join(errs...)
}

// ProposeWatchlist proposes adding a security to Maya's watchlist, which
// only she can decide.
func (d *Desk) ProposeWatchlist(ctx context.Context, symbol, title, rationale, run, key string) (Proposal, error) {
	var answer struct {
		Proposal Proposal `json:"proposal"`
	}
	err := d.call(ctx, "propose", map[string]any{
		"action": "watchlist.add", "title": title, "payload": map[string]string{"symbol": symbol},
		"run_id": run, "idempotency_key": key, "rationale": rationale, "model": "scripted", "agent_version": "portfolio-example-1",
	}, &answer)
	return answer.Proposal, err
}

// Read reads a proposal again, waiting at pgmandate up to wait, in whole
// seconds, for what comes next: why it waits for a person, while that is
// not known yet, and after that a decision and its delivery.
func (d *Desk) Read(ctx context.Context, proposalId string, wait time.Duration) (Proposal, error) {
	var answer struct {
		Proposal Proposal `json:"proposal"`
	}
	err := d.call(ctx, "get_proposal", map[string]any{"proposal_id": proposalId, "wait_seconds": int(wait.Seconds())}, &answer)
	return answer.Proposal, err
}

// Withdraw takes back a proposal that still waits.
func (d *Desk) Withdraw(ctx context.Context, proposalId, reason string) (Proposal, error) {
	var answer struct {
		Proposal Proposal `json:"proposal"`
	}
	err := d.call(ctx, "withdraw_proposal", map[string]any{"proposal_id": proposalId, "reason": reason}, &answer)
	return answer.Proposal, err
}

// longestWait is the longest pgmandate lets one read wait.
const longestWait = 50 * time.Second

// Await reads a proposal until done says so, or the time is up. It does
// not read again and again: when the first read is not enough, the next
// waits at pgmandate, which answers when it has said why the proposal
// waits, or when the proposal is decided and delivered. Only a wait that
// ran out is followed by another.
func (d *Desk) Await(ctx context.Context, proposalId string, done func(Proposal) bool, within time.Duration) (Proposal, error) {
	deadline := time.Now().Add(within)
	wait := time.Duration(0)
	for {
		p, err := d.Read(ctx, proposalId, wait)
		if err != nil {
			return Proposal{}, err
		}
		if done(p) {
			return p, nil
		}
		left := time.Until(deadline)
		if left <= 0 {
			return p, fmt.Errorf("agent: proposal %s (%s) did not settle in %s: status %s, skipped %q, facts %q", p.ProposalId, p.Title, within, p.Status, p.Skipped, p.Facts)
		}
		// Whole seconds, as pgmandate counts them: the time left, and never
		// longer than it waits.
		wait = min(max(left.Truncate(time.Second), time.Second), longestWait)
	}
}
