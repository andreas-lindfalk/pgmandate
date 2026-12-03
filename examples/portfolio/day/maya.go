package day

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// maya is Maya's two ways into pgmandate, used as she would use them: the
// command line, for what an operator does (the tenant, the setup file,
// the agent's token, the try), and the people's API, for what she does in
// the UI (decisions and verdicts). The example holds no door she lacks.
type maya struct {
	binary string
	env    []string
	url    string
	email  string
	tenant string
	// session is her session at the people's API.
	session string
	client  *http.Client
}

// cli runs a pgmandate command and returns what it printed.
func (m *maya) cli(ctx context.Context, args ...string) (string, error) {
	command := exec.CommandContext(ctx, m.binary, args...) //nolint:gosec // the pgmandate command its operator configured, with arguments the day writes
	command.Env = append(os.Environ(), m.env...)
	var out bytes.Buffer
	command.Stdout, command.Stderr = &out, &out
	if err := command.Run(); err != nil {
		return out.String(), fmt.Errorf("pgmandate %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(out.String()))
	}
	return out.String(), nil
}

// ask runs a pgmandate command with -json and reads its answer: one object
// on one line of standard output, as the command prints for a program. What
// it printed is never repeated in an error, since an answer may hold a
// token.
func (m *maya) ask(ctx context.Context, into any, args ...string) error {
	args = append(args, "-json")
	command := exec.CommandContext(ctx, m.binary, args...) //nolint:gosec // the pgmandate command its operator configured, with arguments the day writes
	command.Env = append(os.Environ(), m.env...)
	var out, problems bytes.Buffer
	command.Stdout, command.Stderr = &out, &problems
	if err := command.Run(); err != nil {
		return fmt.Errorf("pgmandate %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(problems.String()))
	}
	if err := json.Unmarshal(out.Bytes(), into); err != nil {
		return fmt.Errorf("pgmandate %s did not print one JSON object: %w", strings.Join(args, " "), err)
	}
	return nil
}

// api calls the people's API as Maya: a Connect call in JSON.
func (m *maya) api(ctx context.Context, path string, body, into any) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.url+path, bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if m.session != "" {
		req.Header.Set("Authorization", "Bearer "+m.session)
	}
	if m.tenant != "" {
		req.Header.Set("Mandate-Tenant", m.tenant)
	}
	res, err := m.client.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	defer res.Body.Close() //nolint:errcheck
	answer, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s: %s", path, res.Status, strings.TrimSpace(string(answer)))
	}
	if into == nil {
		return nil
	}
	return json.Unmarshal(answer, into)
}

// createTenant makes Maya's organisation, with her as its owner.
func (m *maya) createTenant(ctx context.Context, name, ownerName string) error {
	var created struct {
		TenantId string `json:"tenantId"`
	}
	if err := m.ask(ctx, &created, "tenant", "create", "-name", name, "-owner", m.email, "-owner-name", ownerName); err != nil {
		return err
	}
	if created.TenantId == "" {
		return errors.New("pgmandate tenant create named no tenant")
	}
	m.tenant = created.TenantId
	return nil
}

// signInLink asks for a single-use link that signs Maya in to a tenant.
func (m *maya) signInLink(ctx context.Context, tenant string) (string, error) {
	var made struct {
		Link string `json:"link"`
	}
	if err := m.ask(ctx, &made, "sign-in-link", "-tenant", tenant, "-email", m.email); err != nil {
		return "", err
	}
	if made.Link == "" {
		return "", errors.New("pgmandate sign-in-link gave no link")
	}
	return made.Link, nil
}

// signIn opens Maya's session at the people's API with such a link.
func (m *maya) signIn(ctx context.Context) error {
	link, err := m.signInLink(ctx, m.tenant)
	if err != nil {
		return err
	}
	_, token, _ := strings.Cut(link, "#")
	var answer struct {
		Token string `json:"token"`
	}
	if err := m.api(ctx, "/mandate.v1.AuthService/RedeemLink", map[string]string{"token": token}, &answer); err != nil {
		return err
	}
	if answer.Token == "" {
		return errors.New("the sign-in link gave no session")
	}
	m.session = answer.Token
	return nil
}

// agentToken issues the agent's token: all the agent will hold.
func (m *maya) agentToken(ctx context.Context, agent string) (string, error) {
	var issued struct {
		Token string `json:"token"`
	}
	if err := m.ask(ctx, &issued, "agent", "token", "-tenant", m.tenant, "-as", m.email, "-agent", agent, "-days", "2"); err != nil {
		return "", err
	}
	if issued.Token == "" {
		return "", errors.New("pgmandate agent token gave no token")
	}
	return issued.Token, nil
}

// audiences reads, per action, the audience its receiver is told and the
// one its checker is told, from the listing made for programs.
func (m *maya) audiences(ctx context.Context) (deliveries, checks map[string]string, err error) {
	out, err := m.cli(ctx, "actions", "-tenant", m.tenant, "-json")
	if err != nil {
		return nil, nil, err
	}
	deliveries, checks = map[string]string{}, map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		var action struct {
			Key           string `json:"key"`
			Audience      string `json:"audience"`
			CheckAudience string `json:"checkAudience"`
		}
		if err := json.Unmarshal([]byte(line), &action); err != nil {
			return nil, nil, fmt.Errorf("pgmandate actions -json: %w", err)
		}
		if action.Audience != "" {
			deliveries[action.Key] = action.Audience
		}
		if action.CheckAudience != "" {
			checks[action.Key] = action.CheckAudience
		}
	}
	return deliveries, checks, nil
}

// count reads a number the API writes as a number or as text: Connect
// writes 64-bit integers as text.
type count int64

func (c *count) UnmarshalJSON(data []byte) error {
	text := strings.Trim(string(data), `"`)
	if text == "" || text == "null" {
		*c = 0
		return nil
	}
	n, err := strconv.ParseInt(text, 10, 64)
	*c = count(n)
	return err
}

// mandate is a mandate as the people's API lists it.
type mandate struct {
	Id          string  `json:"id"`
	PolicyRef   string  `json:"policyRef"`
	BudgetCount count   `json:"budgetCount"`
	SpentCount  count   `json:"spentCount"`
	Condition   string  `json:"condition"`
	RevokedAt   *string `json:"revokedAt"`
}

// mandates lists Maya's mandates, ended ones included.
func (m *maya) mandates(ctx context.Context) ([]mandate, error) {
	var answer struct {
		Mandates []mandate `json:"mandates"`
	}
	err := m.api(ctx, "/mandate.v1.MandateService/ListMandates", map[string]any{"includeEnded": true}, &answer)
	return answer.Mandates, err
}

// agentId finds the agent's id by its name.
func (m *maya) agentId(ctx context.Context, name string) (string, error) {
	var answer struct {
		Agents []struct {
			Id   string `json:"id"`
			Name string `json:"name"`
		} `json:"agents"`
	}
	if err := m.api(ctx, "/mandate.v1.AgentService/ListAgents", map[string]any{}, &answer); err != nil {
		return "", err
	}
	for _, a := range answer.Agents {
		if a.Name == name {
			return a.Id, nil
		}
	}
	return "", fmt.Errorf("no agent %s", name)
}

// tried is what a draft of a mandate would have done with the practice
// runs, against what Maya said of each, as try -json prints it.
type tried struct {
	Judged   int64 `json:"judged"`
	Allowed  int64 `json:"allowed"`
	Left     int64 `json:"left"`
	Objected int64 `json:"objectedCount"`
	Passed   int64 `json:"passedCount"`
}

// try asks what a draft would have allowed, from the command line.
func (m *maya) try(ctx context.Context, agentId, action, condition string, budget int64) (tried, error) {
	var answer tried
	err := m.ask(ctx, &answer, "try", "-tenant", m.tenant, "-as", m.email, "-agent", agentId, "-actions", action,
		"-max-risk", "medium", "-budget", strconv.FormatInt(budget, 10), "-condition", condition)
	return answer, err
}

// verdict records what Maya would have done with a practice run.
func (m *maya) verdict(ctx context.Context, proposalId, verdict, reason, note string) error {
	return m.api(ctx, "/mandate.v1.ProposalService/RecordVerdict", map[string]string{"id": proposalId, "verdict": verdict, "reason": reason, "note": note}, nil)
}

// approve and reject decide a proposal that waits.
func (m *maya) approve(ctx context.Context, proposalId, note string) error {
	return m.api(ctx, "/mandate.v1.ProposalService/ApproveProposal", map[string]string{"id": proposalId, "note": note}, nil)
}

func (m *maya) reject(ctx context.Context, proposalId, reason, note string) error {
	return m.api(ctx, "/mandate.v1.ProposalService/RejectProposal", map[string]string{"id": proposalId, "reason": reason, "note": note}, nil)
}

// verify recomputes the log's chain of hashes.
func (m *maya) verify(ctx context.Context) (string, error) {
	return m.cli(ctx, "verify", "-tenant", m.tenant)
}

// waitUp waits for pgmandate to answer.
func (m *maya) waitUp(ctx context.Context, within time.Duration) error {
	deadline := time.Now().Add(within)
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.url+"/healthz", nil)
		if err != nil {
			return err
		}
		res, err := m.client.Do(req)
		if err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("pgmandate at %s did not answer in %s", m.url, within)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}
