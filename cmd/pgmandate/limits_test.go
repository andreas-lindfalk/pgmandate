package main

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/actor"
	"github.com/andreas-lindfalk/pgmandate/pkg/testkit"
)

// oneJsonLine reads an answer printed with -json: one object on one line,
// and nothing else.
func oneJsonLine(t *testing.T, text string) map[string]any {
	t.Helper()
	require.True(t, strings.HasSuffix(text, "\n"), text)
	require.Equal(t, 1, strings.Count(text, "\n"), "one line: %s", text)
	var object map[string]any
	require.NoError(t, json.Unmarshal([]byte(text), &object), text)
	return object
}

// keysOf is an object's names, sorted: the shape a program reads.
func keysOf(object map[string]any) []string {
	return slices.Sorted(maps.Keys(object))
}

// The commands a program reads answer with -json: one object on one line,
// holding what the words tell.
func TestTheCommandsAProgramReadsAnswerInJson(t *testing.T) {
	ctx := context.Background()
	pg, err := testkit.StartPostgres(ctx)
	require.NoError(t, err)
	defer pg.Close()
	t.Setenv("MANDATE_DATABASE_URL", pg.OwnerUrl)
	t.Setenv("MANDATE_APP_PASSWORD", "app")
	t.Setenv("MANDATE_PUBLIC_URL", "http://127.0.0.1:8585/")
	var out bytes.Buffer
	answer := func(command string, args ...string) map[string]any {
		t.Helper()
		out.Reset()
		require.NoError(t, run(ctx, command, args, &out))
		return oneJsonLine(t, out.String())
	}

	created := answer("tenant", "create", "-name", "Co", "-owner", "o@test.example", "-owner-name", "O", "-json")
	require.Equal(t, []string{"name", "ownerEmail", "ownerId", "tenantId"}, keysOf(created))
	require.Equal(t, "Co", created["name"])
	require.Equal(t, "o@test.example", created["ownerEmail"])
	tenant := created["tenantId"].(string)
	require.NoError(t, uuid.Validate(tenant))
	require.NoError(t, uuid.Validate(created["ownerId"].(string)))
	// The tenant it names is the one made: the next command finds it.
	out.Reset()
	require.NoError(t, run(ctx, "people", []string{"-tenant", tenant}, &out))
	require.Contains(t, out.String(), "person "+created["ownerId"].(string))

	link := answer("sign-in-link", "-tenant", tenant, "-email", "o@test.example", "-json")
	require.Equal(t, []string{"email", "expiresInSeconds", "link"}, keysOf(link))
	require.Equal(t, "o@test.example", link["email"])
	require.Regexp(t, `^http://127\.0\.0\.1:8585/sign-in#[A-Za-z0-9_-]{43}$`, link["link"])
	require.EqualValues(t, 15*60, link["expiresInSeconds"])

	agent := answer("agent", "create", "-tenant", tenant, "-as", "o@test.example", "-name", "bot", "-mode", "live", "-days", "3", "-json")
	require.Equal(t, []string{"agentId", "expiresAt", "mcpUrl", "mode", "name", "onlyProposes", "token"}, keysOf(agent))
	require.Equal(t, "bot", agent["name"])
	require.Equal(t, "live", agent["mode"])
	require.Equal(t, false, agent["onlyProposes"])
	require.Equal(t, "http://127.0.0.1:8585/mcp", agent["mcpUrl"])
	require.Regexp(t, `^mnd_\S+$`, agent["token"])
	agentId := agent["agentId"].(string)
	require.NoError(t, uuid.Validate(agentId))
	expires, err := time.Parse(time.RFC3339, agent["expiresAt"].(string))
	require.NoError(t, err)
	require.WithinDuration(t, time.Now().Add(3*24*time.Hour), expires, 5*time.Minute)

	// By name, as a setup file knows the agent.
	token := answer("agent", "token", "-tenant", tenant, "-as", "o@test.example", "-agent", "bot", "-days", "2", "-json")
	require.Equal(t, []string{"agentId", "expiresAt", "mcpUrl", "token"}, keysOf(token))
	require.Equal(t, agentId, token["agentId"])
	require.Regexp(t, `^mnd_\S+$`, token["token"])
	require.NotEqual(t, agent["token"], token["token"])
	require.Equal(t, "http://127.0.0.1:8585/mcp", token["mcpUrl"])
	expires, err = time.Parse(time.RFC3339, token["expiresAt"].(string))
	require.NoError(t, err)
	require.WithinDuration(t, time.Now().Add(2*24*time.Hour), expires, 5*time.Minute)
	// The token it prints is the agent's: the database knows it.
	kernel := pgmandate.New(pg.App, pgmandate.Options{})
	grant, err := kernel.Agents.Authenticate(ctx, token["token"].(string))
	require.NoError(t, err)
	require.Equal(t, agentId, grant.AgentId.String())

	// A refusal is still an error, not an object.
	out.Reset()
	require.ErrorContains(t, run(ctx, "agent", []string{"token", "-tenant", tenant, "-as", "o@test.example", "-agent", "nobody", "-json"}, &out), `no agent named "nobody"`)
	require.Empty(t, out.String())

	// Each flag only where it is read.
	for _, refused := range []struct {
		command string
		args    []string
		want    string
	}{
		{"mandates", []string{"-json"}, "-json is for actions, explain, tenant create, agent create, agent token, sign-in-link and try"},
		{"grant", []string{"-json"}, "grant: -json is for actions"},
		{"agent", []string{"mode", "-json"}, "agent mode: -json is for actions"},
		{"actions", []string{"-at-most", "1/1h"}, "actions: -at-most is for grant and try"},
		{"grant", []string{"-key-field", "customer_id"}, "grant: -key-field is for action define"},
		{"try", []string{"-per-key", "1/90d"}, "try: -per-key is for action define"},
	} {
		require.ErrorContains(t, run(ctx, refused.command, append(slices.Clone(refused.args), "-tenant", tenant), &out), refused.want)
	}
}

const refundSchema = `{"type":"object","required":["customer_id","account_id"],"properties":{` +
	`"customer_id":{"type":"string","pattern":"^C-[0-9]+$"},"account_id":{"type":"string"}}}`

// An owner sets an action's key field and cap, and a mandate's "at most",
// from the command line; actions, mandates, explain and try say them.
func TestTheCommandLineSetsAndShowsLimits(t *testing.T) {
	ctx := context.Background()
	pg, err := testkit.StartPostgres(ctx)
	require.NoError(t, err)
	defer pg.Close()
	t.Setenv("MANDATE_DATABASE_URL", pg.OwnerUrl)
	t.Setenv("MANDATE_APP_PASSWORD", "app")
	var out bytes.Buffer
	text := func(command string, args ...string) (string, error) {
		out.Reset()
		err := run(ctx, command, args, &out)
		return out.String(), err
	}
	got, err := text("tenant", "create", "-name", "Co", "-owner", "o@test.example", "-owner-name", "O", "-json")
	require.NoError(t, err)
	tenant := oneJsonLine(t, got)["tenantId"].(string)
	define := func(args ...string) (string, error) {
		return text("action", append([]string{"define", "-tenant", tenant, "-as", "o@test.example", "-key", "refunds.issue"}, args...)...)
	}
	const capLine = "  at most 1 carried out per customer_id within 90d; the next waits for a person\n"

	got, err = define("-may-execute", "-url", "https://shop.example/hooks", "-schema", refundSchema, "-key-field", "customer_id", "-per-key", "1/90d")
	require.NoError(t, err)
	require.Contains(t, got, "  key field customer_id: whom or what a proposal is for\n")
	require.Contains(t, got, capLine)
	require.NotContains(t, got, "note: ", "an id with a pattern, defined for the first time")

	// Left out, both are kept, as every other setting is.
	got, err = define("-description", "Refund a customer")
	require.NoError(t, err)
	require.Contains(t, got, "  key field customer_id")
	require.Contains(t, got, capLine)
	require.NotContains(t, got, "start again")

	// Another key field keeps the cap, and says what that means: the
	// counts start again, and the new field has no one form.
	got, err = define("-key-field", "account_id")
	require.NoError(t, err)
	require.Contains(t, got, "  key field account_id")
	require.Contains(t, got, "  at most 1 carried out per account_id within 90d")
	require.Contains(t, got, "note: the key field changed from customer_id to account_id: what was carried out before is named by customer_id, so the counts per key start again\n")
	require.Contains(t, got, "note: keys are compared exactly, and the schema gives account_id no pattern")

	// -per-key "" removes the cap and keeps the key field.
	got, err = define("-per-key", "")
	require.NoError(t, err)
	require.Contains(t, got, "  key field account_id")
	require.NotContains(t, got, "carried out per")
	got, err = define("-per-key", "2/1h")
	require.NoError(t, err)
	require.Contains(t, got, "  at most 2 carried out per account_id within 1h")
	require.NotContains(t, got, "start again", "a cap changed counts as before")

	// -key-field "" removes the key field, and the kept cap with it.
	got, err = define("-key-field", "")
	require.NoError(t, err)
	require.NotContains(t, got, "\n  key field")
	require.NotContains(t, got, "carried out per")
	require.Contains(t, got, "note: the key field account_id is removed, and the cap per key with it: what was carried out before is named by account_id")

	// What does not read, and what the rules refuse.
	_, err = define("-key-field", "customer_id", "-per-key", "often")
	require.ErrorContains(t, err, `-per-key: "often" is not a count and a window, such as 20/1h or 1/90d`)
	_, err = define("-key-field", "customer_id", "-per-key", "1/30s")
	require.ErrorContains(t, err, "-per-key: ")
	_, err = define("-per-key", "1/90d")
	require.ErrorContains(t, err, "a cap per key needs a key field")
	_, err = define("-key-field", "", "-per-key", "1/90d")
	require.ErrorContains(t, err, "a cap per key needs a key field", "a cap named with the key field taken away is refused, not dropped")
	_, err = define("-key-field", "no_such_field")
	require.ErrorContains(t, err, "the payload schema must require the key field no_such_field")

	// A removed action defined again keeps nothing of what it was, and
	// says so of the counts when it names another key field under a cap.
	_, err = define("-key-field", "customer_id", "-per-key", "1/90d")
	require.NoError(t, err)
	_, err = text("action", "remove", "-tenant", tenant, "-as", "o@test.example", "-key", "refunds.issue")
	require.NoError(t, err)
	got, err = define("-may-execute", "-url", "https://shop.example/hooks", "-schema", refundSchema)
	require.NoError(t, err)
	require.NotContains(t, got, "\n  key field", "not kept from the removed definition")
	require.Contains(t, got, "note: the key field customer_id is removed")
	got, err = define("-key-field", "customer_id", "-per-key", "1/90d")
	require.NoError(t, err)
	require.Contains(t, got, capLine)
	require.NotContains(t, got, "note: the key field", "naming a key field where there was none changes none")

	got, err = text("actions", "-tenant", tenant)
	require.NoError(t, err)
	require.Contains(t, got, "  key field customer_id: whom or what a proposal is for\n"+capLine)
	got, err = text("actions", "-tenant", tenant, "-json")
	require.NoError(t, err)
	listed := oneJsonLine(t, got)
	require.Equal(t, "customer_id", listed["keyField"])
	require.Equal(t, map[string]any{"count": 1.0, "windowSeconds": 90.0 * 24 * 60 * 60}, listed["perKey"])
	require.Equal(t, []any{}, listed["keyNotes"])

	// The mandate: "at most" repeated and comma separated, up to three.
	got, err = text("agent", "create", "-tenant", tenant, "-as", "o@test.example", "-name", "bot", "-mode", "live", "-json")
	require.NoError(t, err)
	agentId := oneJsonLine(t, got)["agentId"].(string)
	grant := []string{"-tenant", tenant, "-as", "o@test.example", "-agent", agentId, "-actions", "refunds.issue", "-budget", "10", "-policy", "REFUNDS-1"}
	_, err = text("grant", append(slices.Clone(grant), "-at-most", "20 an hour")...)
	require.ErrorContains(t, err, `grant: -at-most: "20 an hour" is not a count and a window`)
	_, err = text("grant", append(slices.Clone(grant), "-at-most", "")...)
	require.ErrorContains(t, err, "grant: -at-most: a count and a window, such as 20/1h")
	_, err = text("grant", append(slices.Clone(grant), "-at-most", "2/1h,5/1d", "-at-most", "9/90d", "-at-most", "1/1m")...)
	require.ErrorContains(t, err, "up to three")
	got, err = text("mandates", "-tenant", tenant)
	require.NoError(t, err)
	require.Empty(t, got, "no refused grant left a mandate")
	got, err = text("grant", append(slices.Clone(grant), "-at-most", "2/1h, 5/1d", "-at-most", "9/90d")...)
	require.NoError(t, err)
	require.Contains(t, got, "0 of 10 executions this month")
	require.Contains(t, got, "  at most 2 within 1h, 0 now\n  at most 5 within 1d, 0 now\n  at most 9 within 90d, 0 now\n")

	// Two for one customer: the first is carried out, the second waits
	// for the cap. Proposed and executed as the server does.
	kernel := pgmandate.New(pg.App, pgmandate.Options{AllowPrivateConnectors: true})
	tenantId, agentUuid := uuid.MustParse(tenant), uuid.MustParse(agentId)
	for i, want := range []string{proposals.StatusExecuted, proposals.StatusPending} {
		p, _, err := kernel.Proposals.Propose(actor.AsAgent(ctx, tenantId, agentUuid), proposals.Input{
			Rationale: "Why.", IdempotencyKey: uuid.NewString(), Action: "refunds.issue", Title: "Refund", Payload: json.RawMessage(`{"customer_id":"C-1","account_id":"A-1"}`),
		})
		require.NoError(t, err)
		require.NoError(t, kernel.ExecuteProposal(ctx, tenantId, p.Id))
		p, err = kernel.Proposals.Get(actor.AsSystem(ctx, tenantId), p.Id)
		require.NoError(t, err)
		require.Equal(t, want, p.Status, "proposal %d", i+1)
	}
	got, err = text("proposals", "-tenant", tenant, "-status", "pending")
	require.NoError(t, err)
	require.Contains(t, got, "("+proposals.SkipKeyLimitReached+")")
	// A person on the command line sees which key, and what was carried
	// out for it, as the inbox shows it.
	require.Contains(t, got, "waits: Limit reached. As many as the action allows without a person were already carried out for this key within the window.")
	require.Regexp(t, `(?m)^  for customer_id "C-1": 1 carried out within 90d, of at most 1 without a person; the window has room again \d{4}-\d{2}-\d{2} \d{2}:\d{2} UTC\. A person may approve it all the same\.$`, got)

	got, err = text("mandates", "-tenant", tenant)
	require.NoError(t, err)
	require.Contains(t, got, "1 of 10 executions this month")
	require.Contains(t, got, "  at most 2 within 1h, 1 now\n  at most 5 within 1d, 1 now\n  at most 9 within 90d, 1 now\n")

	got, err = text("explain", "-tenant", tenant, "-agent", agentId)
	require.NoError(t, err)
	// The cap is in the action's sentence, once.
	require.Contains(t, got, "At most 1 for one customer_id within 90d; past that, the next for it waits for a person.")
	require.Equal(t, 1, strings.Count(got, "customer_id within 90d"), got)
	require.Contains(t, got, "(REFUNDS-1): up to low risk, 1 of 10 used this month, at most 2 within 1h, at most 5 within 1d, at most 9 within 90d\n")
	got, err = text("explain", "-tenant", tenant, "-agent", agentId, "-json")
	require.NoError(t, err)
	explained := oneJsonLine(t, got)["actions"].([]any)
	require.Len(t, explained, 1)
	action := explained[0].(map[string]any)
	require.Equal(t, "refunds.issue", action["action"])
	require.Equal(t, "customer_id", action["keyField"])
	require.Equal(t, map[string]any{"count": 1.0, "windowSeconds": 90.0 * 24 * 60 * 60}, action["perKey"])
	covering := action["mandates"].([]any)
	require.Len(t, covering, 1)
	require.Equal(t, []any{
		map[string]any{"count": 2.0, "windowSeconds": 3600.0},
		map[string]any{"count": 5.0, "windowSeconds": 86400.0},
		map[string]any{"count": 9.0, "windowSeconds": 90.0 * 24 * 60 * 60},
	}, covering[0].(map[string]any)["atMost"])

	// The try: the action's cap is counted as it is now, and the answer
	// says how its counts differ from an execution's.
	try := []string{"-tenant", tenant, "-as", "o@test.example", "-agent", agentId, "-actions", "refunds.issue", "-budget", "10"}
	got, err = text("try", try...)
	require.NoError(t, err)
	require.Contains(t, got, "2 proposals judged: 1 allowed, 1 left to a person\n")
	require.Contains(t, got, "  left: 1 "+proposals.SkipKeyLimitReached+"\n")
	require.Contains(t, got, "judged against a rolling window, an \"at most\" or an action's cap per key: 2. ")
	// A draft's own "at most" is asked before the cap.
	got, err = text("try", append(slices.Clone(try), "-at-most", "1/1h")...)
	require.NoError(t, err)
	require.Contains(t, got, "  left: 1 "+mandates.SkipLimitReached+"\n")
	_, err = text("try", append(slices.Clone(try), "-at-most", "1/1h,1/2h,1/3h,1/4h")...)
	require.ErrorContains(t, err, "up to three")
	_, err = text("try", append(slices.Clone(try), "-at-most", "1")...)
	require.ErrorContains(t, err, "try: -at-most: ")

	got, err = text("try", append(slices.Clone(try), "-at-most", "1/1h", "-json")...)
	require.NoError(t, err)
	tried := oneJsonLine(t, got)
	require.Equal(t, []string{
		"allowed", "allowedByVerdict", "asOfAllowed", "asOfJudged", "conditionWhole", "earlierAttempts", "earlierMissed", "earlierObjected", "factsKeyRemoved", "judged",
		"left", "leftByReason", "leftByVerdict", "missed", "noActions", "objected", "objectedCount", "passed", "passedByReason", "passedCount",
		"replicaAllowed", "replicaJudged", "terms", "windowed", "withoutFacts",
	}, keysOf(tried))
	require.EqualValues(t, 2, tried["judged"])
	require.EqualValues(t, 1, tried["allowed"])
	require.EqualValues(t, 1, tried["left"])
	require.EqualValues(t, 2, tried["windowed"])
	require.Equal(t, map[string]any{mandates.SkipLimitReached: 1.0}, tried["leftByReason"])
	require.Equal(t, map[string]any{"approve": 0.0, "edit": 0.0, "reject": 0.0, "none": 1.0}, tried["allowedByVerdict"])
	require.Equal(t, map[string]any{"approve": 0.0, "edit": 0.0, "reject": 0.0, "none": 1.0}, tried["leftByVerdict"])
	require.Equal(t, []any{}, tried["objected"], "an empty list, not null")
	require.Equal(t, []any{}, tried["passed"])
	require.Equal(t, map[string]any{}, tried["passedByReason"])
	require.Equal(t, []any{}, tried["terms"], "no condition, nothing in its way: an empty list, not null")

	// A person approves the one that waits: it was left, and approved
	// unedited, so the try lists it, up to -limit.
	got, err = text("proposals", "-tenant", tenant, "-status", "pending")
	require.NoError(t, err)
	waiting := submatch(t, `(?m)^([0-9a-f-]{36}) `, got)
	_, err = text("approve", "-tenant", tenant, "-as", "o@test.example", "-proposal", waiting)
	require.NoError(t, err)
	got, err = text("try", append(slices.Clone(try), "-json")...)
	require.NoError(t, err)
	tried = oneJsonLine(t, got)
	require.EqualValues(t, 1, tried["passedCount"])
	passed := tried["passed"].([]any)
	require.Len(t, passed, 1)
	one := passed[0].(map[string]any)
	require.Equal(t, []string{"action", "agentId", "allowed", "caseRef", "dryRun", "editAllowed", "id", "proposedAt", "reason", "risk", "status", "title", "verdict", "verdictReason"}, keysOf(one))
	require.Equal(t, waiting, one["id"])
	require.Equal(t, agentId, one["agentId"])
	require.Equal(t, "refunds.issue", one["action"])
	require.Equal(t, false, one["allowed"])
	require.Equal(t, proposals.SkipKeyLimitReached, one["reason"])
	require.Equal(t, proposals.VerdictApprove, one["verdict"])
	require.Nil(t, one["editAllowed"])
	require.Equal(t, map[string]any{proposals.SkipKeyLimitReached: 1.0}, tried["passedByReason"])
	got, err = text("try", append(slices.Clone(try), "-json", "-limit", "0")...)
	require.NoError(t, err)
	tried = oneJsonLine(t, got)
	require.EqualValues(t, 1, tried["passedCount"], "the count whole")
	require.Equal(t, []any{}, tried["passed"], "the list cut at -limit")
}

// A try says how its windows differ from an execution's only when a
// proposal was judged against one.
func TestTheTrySaysHowItsWindowsCount(t *testing.T) {
	var out bytes.Buffer
	printTryWindows(&out, proposals.TryResult{})
	require.Empty(t, out.String())
	printTryWindows(&out, proposals.TryResult{Windowed: 7})
	require.Equal(t, "judged against a rolling window, an \"at most\" or an action's cap per key: 7. The counts start empty where the try's window starts, and count each proposal when it was made:\n"+
		"  a replayed case counts when it was replayed, not at its as-of. With -agent, what other agents had carried out for a key is not counted.\n", out.String())
}

func TestAtMostIsReadRepeatedAndCommaSeparated(t *testing.T) {
	got, err := parseAtMost(nil)
	require.NoError(t, err)
	require.Empty(t, got)
	got, err = parseAtMost([]string{"20/1h, 100/1d", "5/90d"})
	require.NoError(t, err)
	require.Equal(t, []mandates.AtMost{{Count: 20, WindowSeconds: 3600}, {Count: 100, WindowSeconds: 86400}, {Count: 5, WindowSeconds: 90 * 86400}}, got)
	_, err = parseAtMost([]string{"20/1h", " , "})
	require.ErrorContains(t, err, "a count and a window")
	_, err = parseAtMost([]string{"20/1w"})
	require.ErrorContains(t, err, "is not a window")
}

func TestNamesAreListedAsASentenceDoes(t *testing.T) {
	require.Empty(t, listed(nil))
	require.Equal(t, "verdict", listed([]string{"verdict"}))
	require.Equal(t, "reject and verdict", listed([]string{"reject", "verdict"}))
	require.Equal(t, "a, b and c", listed([]string{"a", "b", "c"}))
}

// A dry run is never approved, so the line about its key does not say that
// a person may approve it; a proposal without a cap or a key gets no line.
func TestTheKeyLineOfAWaitingProposal(t *testing.T) {
	room := time.Date(2027, 3, 3, 1, 8, 0, 0, time.UTC)
	use := &proposals.KeyUse{Field: "customer_id", Key: json.RawMessage(`"C-1"`), Cap: mandates.AtMost{Count: 1, WindowSeconds: 90 * 86400}, CarriedOut: 1, RoomAt: &room}
	var live, dry, none bytes.Buffer
	printKeyUse(&live, use, false)
	printKeyUse(&dry, use, true)
	printKeyUse(&none, nil, false)
	require.Equal(t, "  for customer_id \"C-1\": 1 carried out within 90d, of at most 1 without a person; the window has room again 2027-03-03 01:08 UTC. A person may approve it all the same.\n", live.String())
	require.Equal(t, "  for customer_id \"C-1\": 1 carried out within 90d, of at most 1 without a person; the window has room again 2027-03-03 01:08 UTC.\n", dry.String())
	require.Empty(t, none.String())
	use.RoomAt, use.CarriedOut = nil, 0
	var withRoom bytes.Buffer
	printKeyUse(&withRoom, use, false)
	require.Equal(t, "  for customer_id \"C-1\": 0 carried out within 90d, of at most 1 without a person. A person may approve it all the same.\n", withRoom.String())
}
