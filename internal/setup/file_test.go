package setup

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate/modules/agents"
)

const whole = `
version: 1
actions:
  - key: refunds.issue
    risk: low
    url: https://billing.example/hook
    schema: {type: object, properties: {amount: {type: number, maximum: 4000}}}
    wait: 48h
    deliver_within: 90m
    facts:
      schema: {type: object}
      valid_for: 30m
      check_within: 45s
agents:
  - {name: billing-bot, mode: dry_run, only_proposes: true}
mandates:
  - agent: billing-bot
    actions: [refunds.issue]
    budget: 20
    policy: "P-1 §2"
    until: 2027-03-01
`

// A file is read as it is written: lengths of time, a date, a schema in
// place; and JSON is a file too.
func TestAFileIsReadAsItIsWritten(t *testing.T) {
	file, err := Parse([]byte(whole))
	require.NoError(t, err)
	a := file.Actions[0]
	require.Equal(t, Duration(48*time.Hour), a.Wait)
	require.Equal(t, Duration(90*time.Minute), a.DeliverWithin)
	require.Equal(t, Duration(45*time.Second), a.Facts.CheckWithin)
	in, err := a.input()
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"object","properties":{"amount":{"type":"number","maximum":4000}}}`, string(in.Schema))
	require.Equal(t, "webhook", in.Connector, "a url makes it a webhook")
	require.Equal(t, 30*time.Minute, in.FactsValidFor)
	require.Equal(t, Date{2027, 3, 1}, file.Mandates[0].Until)
	require.Equal(t, "2027-03-01", file.Mandates[0].Until.String())
	require.True(t, file.Agents[0].OnlyProposes)

	asJson, err := Parse([]byte(`{"version": 1, "actions": [{"key": "a.b", "risk": "low"}], "mandates": [{"actions": ["a.b"], "budget": 1, "policy": "P", "until": "2027-03-01"}]}`))
	require.NoError(t, err)
	require.Equal(t, "a.b", asJson.Actions[0].Key)
	in, err = asJson.Actions[0].input()
	require.NoError(t, err)
	require.Equal(t, "none", in.Connector, "without a url it is not connected yet")
}

// A file that is not what the version reads is refused with why: a key it
// does not know above all, since a misspelt condition would otherwise
// grant a mandate without one.
func TestAFileIsReadStrictly(t *testing.T) {
	mandate := "version: 1\nmandates:\n  - actions: [a.b]\n    budget: 1\n    policy: P\n    until: 2027-03-01\n"
	for text, why := range map[string]string{
		``:                                     "the file is empty",
		`actions: []`:                          "version: 1 is required",
		`version: 2`:                           "version: 1 is required",
		mandate + "    conditions: x\n":        "field conditions not found",
		"version: 1\nagent: []\n":              "field agent not found",
		"version: 1\n---\nversion: 1\n":        "a second document follows",
		"version: 1\nactions: [{risk: low}]\n": "action 1 has no key",
		"version: 1\nactions: [{key: a.b}]\n":  "action a.b: risk is low, medium or high, and is always said",
		"version: 1\nactions: [{key: a.b, risk: low}, {key: a.b, risk: low}]\n":                  "the action a.b is in the file twice",
		"version: 1\nactions: [{key: a.b, risk: low, wait: soon}]\n":                             `"soon" is not a length of time`,
		"version: 1\nagents: [{name: bot}]\n":                                                    "agent bot: mode is live or dry_run, and is always said",
		"version: 1\nagents: [{mode: live}]\n":                                                   "agent 1 has no name",
		"version: 1\nagents: [{name: bot, mode: live, only_proposes: true}]\n":                   "only_proposes is for an agent in dry_run",
		"version: 1\nagents: [{name: bot, mode: live}, {name: bot, mode: dry_run}]\n":            "the agent bot is in the file twice",
		"version: 1\nmandates: [{budget: 1, policy: P, until: 2027-03-01}]\n":                    "mandate 1 names no actions",
		"version: 1\nmandates: [{actions: [a.b], budget: 1, policy: P}]\n":                       "until is the last day it holds",
		"version: 1\nmandates: [{actions: [a.b], budget: 1, policy: P, until: next year}]\n":     `"next year" is not a date`,
		"version: 1\nmandates: [{actions: [a.b], budget: many, policy: P, until: 2027-03-01}]\n": "cannot unmarshal",
		// A key that is there with nothing after it is never read as left
		// out: an agent commented away would otherwise be every agent.
		mandate + "    agent:\n":                                        "agent is there with nothing after it: give it a value, or leave the line out (left out, the mandate is for every agent of the tenant)",
		mandate + "    agent: # billing-bot\n":                          "agent is there with nothing after it",
		mandate + "    agent: \"\"\n":                                   "agent is there with nothing after it",
		mandate + "    agent: ~\n":                                      "agent is there with nothing after it",
		mandate + "    condition:\n":                                    "condition is there with nothing after it",
		mandate + "    condition: \"  \"\n":                             "condition is there with nothing after it",
		"version: 1\nactions: [{key: a.b, risk: low, schema_file: }]\n": "schema_file is there with nothing after it",
		"version: 1\nagents: [{name: bot, mode: live, limits: }]\n":     "limits is there with nothing after it",
		// A whole number is one: a fraction would be cut to it without a word.
		"version: 1\nmandates: [{actions: [a.b], budget: 1.5, policy: P, until: 2027-03-01}]\n": "budget is a whole number in plain digits, and this says 1.5",
		"version: 1.9\n": "version is a whole number in plain digits",
		"version: 1\nagents: [{name: bot, mode: live, limits: {per_minute: 2.9, per_hour: 5}}]\n": "per_minute is a whole number in plain digits",
		// In plain digits: a budget should not need working out.
		"version: 1\nmandates: [{actions: [a.b], budget: 0x10, policy: P, until: 2027-03-01}]\n":  "budget is a whole number in plain digits, and this says 0x10",
		"version: 1\nmandates: [{actions: [a.b], budget: 0o17, policy: P, until: 2027-03-01}]\n":  "budget is a whole number in plain digits",
		"version: 1\nmandates: [{actions: [a.b], budget: 1_000, policy: P, until: 2027-03-01}]\n": "budget is a whole number in plain digits",
		"version: 0x1\n": "version is a whole number in plain digits",
		// A schema with nothing after it is not "no schema".
		"version: 1\nactions: [{key: a.b, risk: low, schema: }]\n":          "schema is there with nothing after it",
		"version: 1\nactions: [{key: a.b, risk: low, schema: ~}]\n":         "schema is there with nothing after it",
		"version: 1\nactions: [{key: a.b, risk: low, facts: {schema: }}]\n": "schema is there with nothing after it",
		// A key twice in one entry is refused, whichever would win.
		"version: 1\nmandates:\n  - actions: [a.b]\n    policy: P\n    until: 2027-03-01\n    budget: 5\n    budget: 500\n": `mapping key "budget" already defined`,
		// An action named twice in one mandate is not a way past the check
		// below.
		"version: 1\nmandates: [{actions: [a.b, a.b], budget: 1, policy: P, until: 2027-03-01}]\n": "names an action twice",
		// YAML's merge key in a schema would be stored as a property "<<".
		"version: 1\nactions:\n  - key: a.b\n    risk: low\n    schema:\n      properties:\n        amount: &money {type: integer, maximum: 50}\n        tip: {<<: *money}\n": "a merge key (<<) is not read in a schema",
		// The same mandate twice would allow twice its budget.
		mandate + "  - actions: [a.b]\n    policy: P\n    budget: 1\n    until: 2027-03-01\n": "mandates 1 and 2 (P) say the same",
		// A name is the same with space around it.
		"version: 1\nagents: [{name: 'bot ', mode: live}, {name: bot, mode: live}]\n": "the agent bot is in the file twice",
	} {
		_, err := Parse([]byte(text))
		require.Error(t, err, "input %q", text)
		require.Contains(t, err.Error(), why, "input %q", text)
	}
	// Facts without a schema say nothing a checker could answer with.
	file, err := Parse([]byte("version: 1\nactions: [{key: a.b, risk: low, facts: {check_url: 'https://x.example/'}}]\n"))
	require.NoError(t, err)
	_, err = file.Actions[0].input()
	require.ErrorContains(t, err, "facts need a schema")
	// A list of the file that is there and empty asks for nothing, and
	// inside a schema a null is a value like any other.
	file, err = Parse([]byte("version: 1\nmandates:\n  # none yet\nagents:\nactions:\n  - {key: a.b, risk: low, schema: {default: null, const: 2027-03-01, enum: ['', ~]}}\n"))
	require.NoError(t, err)
	exact, err := file.Actions[0].input()
	require.NoError(t, err)
	require.JSONEq(t, `{"default":null,"const":"2027-03-01","enum":["",null]}`, string(exact.Schema), "a date in a schema stays the text it is")
	// A name is trimmed, as the services store it.
	file, err = Parse([]byte("version: 1\nagents: [{name: ' bot ', mode: live}]\nmandates: [{agent: ' bot', actions: [a.b], budget: 1, policy: P, until: 2027-03-01}]\n"))
	require.NoError(t, err)
	require.Equal(t, "bot", file.Agents[0].Name)
	require.Equal(t, "bot", file.Mandates[0].Agent)
	// A key that is a number in YAML is text in JSON, as a schema needs.
	file, err = Parse([]byte("version: 1\nactions: [{key: a.b, risk: low, schema: {properties: {1: {type: string}}}}]\n"))
	require.NoError(t, err)
	in, err := file.Actions[0].input()
	require.NoError(t, err)
	require.JSONEq(t, `{"properties":{"1":{"type":"string"}}}`, string(in.Schema))
}

// A schema is given in place or by a file beside the setup file, never
// both; the file may be JSON or YAML.
func TestASchemaIsReadFromBesideTheFile(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "refund.json"), []byte(`{"type":"object","properties":{"amount":{"type":"number"}}}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "facts.yaml"), []byte("type: object\nproperties:\n  paid: {type: number}\n"), 0o600))
	path := filepath.Join(dir, "setup.yaml")
	write := func(action string) {
		require.NoError(t, os.WriteFile(path, []byte("version: 1\nactions:\n  - "+action+"\n"), 0o600))
	}
	write("{key: a.b, risk: low, schema_file: refund.json, facts: {schema_file: facts.yaml}}")
	file, err := Read(path)
	require.NoError(t, err)
	in, err := file.Actions[0].input()
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"object","properties":{"amount":{"type":"number"}}}`, string(in.Schema))
	require.JSONEq(t, `{"type":"object","properties":{"paid":{"type":"number"}}}`, string(in.FactsSchema))

	write("{key: a.b, risk: low, schema_file: refund.json, schema: {type: object}}")
	_, err = Read(path)
	require.ErrorContains(t, err, "its schema is given in place and by file; give one")
	write("{key: a.b, risk: low, schema_file: missing.json}")
	_, err = Read(path)
	require.ErrorContains(t, err, "action a.b: its schema")

	// A schema is stored, and shown to everyone in the tenant and to its
	// agents. So a schema file is read only from the setup file's own
	// folder and below: never from above it, from the root, or through a
	// link that leads out, where a pipeline's secret might lie.
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.json")
	require.NoError(t, os.WriteFile(secret, []byte(`{"client_secret":"s3cr3t"}`), 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "schemas"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "schemas", "ok.json"), []byte(`{"type":"object"}`), 0o600))
	require.NoError(t, os.Symlink(secret, filepath.Join(dir, "schemas", "link.json")))
	rel, err := filepath.Rel(dir, secret)
	require.NoError(t, err)
	for _, name := range []string{rel, secret, "schemas/../../" + filepath.Base(outside) + "/secret.json", "schemas/link.json"} {
		write("{key: a.b, risk: low, schema_file: '" + name + "'}")
		file, err := Read(path)
		require.Error(t, err, "%s was read: %v", name, file.Actions)
		require.NotContains(t, err.Error(), "s3cr3t")
	}
	write("{key: a.b, risk: low, schema_file: " + rel + "}")
	_, err = Read(path)
	require.ErrorContains(t, err, "a schema file is beside the setup file or below it")
	write("{key: a.b, risk: low, schema_file: schemas/ok.json}")
	_, err = Read(path)
	require.NoError(t, err, "a folder below is fine")
	_, err = Read(filepath.Join(dir, "none.yaml"))
	require.ErrorContains(t, err, "the setup file")
}

// A file written out reads back the same, with a date and a length of time
// as a person writes them.
func TestAFileIsWrittenAsAPersonWritesIt(t *testing.T) {
	file, err := Parse([]byte(whole))
	require.NoError(t, err)
	written, err := file.Marshal()
	require.NoError(t, err)
	text := string(written)
	require.Contains(t, text, "until: 2027-03-01\n", "no quotes")
	require.Contains(t, text, "wait: 48h\n")
	require.Contains(t, text, "deliver_within: 90m\n")
	require.Contains(t, text, "check_within: 45s\n")
	require.Contains(t, text, "maximum: 4000\n")
	again, err := Parse(written)
	require.NoError(t, err)
	require.Equal(t, file, again)

	// A schema's numbers are written as their digits, and read back the same.
	stored := `{"maxLength": 4000, "multipleOf": 0.5, "big": 12345678901234567890123, "list": [1, {"n": 2}], "const": "2027-03-01"}`
	value, err := yamlOf([]byte(stored))
	require.NoError(t, err)
	out, err := File{Version: 1, Actions: []Action{{Key: "a.b", Risk: "low", Schema: Schema{Value: value}}}}.Marshal()
	require.NoError(t, err)
	require.Contains(t, string(out), "maxLength: 4000\n")
	require.Contains(t, string(out), "multipleOf: 0.5\n")
	require.Contains(t, string(out), "big: 12345678901234567890123\n")
	back, err := Parse(out)
	require.NoError(t, err)
	in, err := back.Actions[0].input()
	require.NoError(t, err)
	require.JSONEq(t, stored, string(in.Schema))
	require.Contains(t, string(in.Schema), "12345678901234567890123", "digit for digit")
	require.Equal(t, "168h", durationText(168*time.Hour))
	require.Equal(t, "90m", durationText(90*time.Minute))
	require.Equal(t, "45s", durationText(45*time.Second))
}

// A mandate is granted for the days that end on the file's date, counted
// from the time it is granted: a question left open past midnight still
// ends on the date the file says, never the day after.
func TestAGrantEndsOnTheFilesDate(t *testing.T) {
	w := wantedMandate{file: Mandate{Actions: []string{"a.b"}, Budget: 1, Policy: "P", Until: Date{2027, 1, 1}}, index: 1}
	w.terms = termsOf(w.file)
	have := state{agents: map[string][]agents.Agent{}}
	for _, now := range []time.Time{
		time.Date(2026, 12, 2, 23, 58, 0, 0, time.UTC),
		time.Date(2026, 12, 3, 0, 3, 0, 0, time.UTC),
		time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC),
	} {
		in, _, problem := w.input(have, nil, now)
		require.Empty(t, problem)
		ends := now.Add(time.Duration(in.Days) * 24 * time.Hour)
		require.Equal(t, Date{2027, 1, 1}, DateOf(ends), "granted at %s for %d days", now, in.Days)
	}
	_, _, problem := w.input(have, nil, time.Date(2027, 1, 1, 0, 0, 1, 0, time.UTC))
	require.Contains(t, problem, "is today or has passed")
	_, _, problem = w.input(have, nil, time.Date(2025, 12, 30, 0, 0, 0, 0, time.UTC))
	require.Contains(t, problem, "more than 366 days off")
}

// Two schemas are the same when they say the same, whatever their spacing
// and the order of their keys; a whole number past 53 bits is not rounded
// into its neighbour.
func TestSchemasAreComparedWithEveryDigit(t *testing.T) {
	require.True(t, sameJson([]byte(`{"a": 1, "b": [1, 2]}`), []byte(`{"b":[1,2],"a":1}`)))
	require.False(t, sameJson([]byte(`{"maximum": 9007199254740992}`), []byte(`{"maximum": 9007199254740993}`)))
	// A number is the same however it is written: the database keeps 1.0
	// as it was stored, and YAML writes it back as 1.
	require.True(t, sameJson([]byte(`{"a": 1.0, "b": 1.50, "c": 1e2, "d": [0.10]}`), []byte(`{"a": 1, "b": 1.5, "c": 100, "d": [0.1]}`)))
	require.False(t, sameJson([]byte(`{"a": 1}`), []byte(`{"a": "1"}`)))
	require.False(t, sameJson([]byte(`{"a": 1}`), []byte(`{"a": true}`)))
	require.False(t, sameJson([]byte(`{"a": [1, 2]}`), []byte(`{"a": [2, 1]}`)))
	require.False(t, sameJson([]byte(`{"a": 1}`), []byte(`{"a": 1, "b": null}`)))
	// What a tenant's schema is written out as reads back as the same.
	for _, stored := range []string{`{"maximum": 1.0}`, `{"multipleOf": 1.50}`, `{"maximum": 1e2}`, `{"maximum": 100}`, `{"big": 12345678901234567890123}`} {
		value, err := yamlOf([]byte(stored))
		require.NoError(t, err)
		out, err := File{Version: 1, Actions: []Action{{Key: "a.b", Risk: "low", Schema: Schema{Value: value}}}}.Marshal()
		require.NoError(t, err)
		back, err := Parse(out)
		require.NoError(t, err, string(out))
		in, err := back.Actions[0].input()
		require.NoError(t, err)
		require.True(t, sameJson([]byte(stored), in.Schema), "%s was written as %s and read back as %s", stored, out, in.Schema)
	}
	require.False(t, sameJson([]byte(`{"a": 1}`), nil))
	require.True(t, sameJson(nil, nil))
}
