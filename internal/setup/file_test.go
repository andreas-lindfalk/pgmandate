package setup

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/andreas-lindfalk/pgmandate/modules/agents"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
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
    key_field: customer_id
    per_key: {at_most: 1, window: 90d}
agents:
  - {name: billing-bot, mode: dry_run, only_proposes: true}
mandates:
  - agent: billing-bot
    actions: [refunds.issue]
    budget: 20
    at_most:
      - {count: 5, window: 1h}
      - {count: 2, window: 30m}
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
	require.Equal(t, "customer_id", in.KeyField)
	require.Equal(t, &mandates.AtMost{Count: 1, WindowSeconds: 90 * 24 * 3600}, in.PerKey, "a day is 24 hours")
	require.Equal(t, []AtMost{{Count: 5, Window: Window(time.Hour)}, {Count: 2, Window: Window(30 * time.Minute)}}, file.Mandates[0].AtMost)
	require.Equal(t, []mandates.AtMost{{Count: 5, WindowSeconds: 3600}, {Count: 2, WindowSeconds: 1800}}, file.Mandates[0].atMost(), "as written, for the grant")
	require.Equal(t, []mandates.AtMost{{Count: 2, WindowSeconds: 1800}, {Count: 5, WindowSeconds: 3600}}, termsOf(file.Mandates[0]).AtMost, "the shortest window first, as a term")
	require.Equal(t, Date{2027, 3, 1}, file.Mandates[0].Until)
	require.Equal(t, "2027-03-01", file.Mandates[0].Until.String())
	require.True(t, file.Agents[0].OnlyProposes)

	asJson, err := Parse([]byte(`{"version": 1, "actions": [{"key": "a.b", "risk": "low"}], "mandates": [{"actions": ["a.b"], "budget": 1, "policy": "P", "until": "2027-03-01"}]}`))
	require.NoError(t, err)
	require.Equal(t, "a.b", asJson.Actions[0].Key)
	in, err = asJson.Actions[0].input()
	require.NoError(t, err)
	require.Equal(t, "none", in.Connector, "without a url it is not connected yet")
	require.Empty(t, in.KeyField)
	require.Nil(t, in.PerKey, "no cap unless the file says one")
	require.Nil(t, asJson.Mandates[0].atMost())
}

// A file that is not what the version reads is refused with why: a key it
// does not know above all, since a misspelt condition would otherwise
// grant a mandate without one.
func TestAFileIsReadStrictly(t *testing.T) {
	mandate := "version: 1\nmandates:\n  - actions: [a.b]\n    budget: 1\n    policy: P\n    until: 2027-03-01\n"
	keyed := "version: 1\nactions:\n  - key: a.b\n    risk: low\n    key_field: customer_id\n"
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
		"version: 1\nactions:\n  - key: a.b\n    risk: low\n    schema:\n      properties:\n        amount: &money {type: integer, maximum: 50}\n        tip: {<<: *money}\n": "a merge key (<<) is not read",
		// A value that starts with "!" is a tag to YAML, with nothing after
		// it: CEL's "not" would be a mandate with no condition, and an agent
		// so named a mandate for every agent.
		mandate + "    condition: !payload.flagged\n":                                               "condition starts with !, which YAML reads as a tag and not as text: put the value in quotes",
		mandate + "    agent: !billing-bot\n":                                                       "agent starts with !, which YAML reads as a tag",
		mandate + "    department: !!str D\n    condition: !x y\n":                                  "condition starts with !",
		"version: 1\nactions:\n  - key: a.b\n    risk: low\n    schema:\n      description: !x\n":   "description starts with !",
		"version: 1\nactions:\n  - key: a.b\n    risk: low\n    schema:\n      pattern: !foo bar\n": "pattern starts with !",
		// A merge key brings terms in from an anchor out of view.
		"version: 1\nmandates:\n  - &m {actions: [a.b], policy: P, until: 2027-03-01, budget: 5}\n  - <<: *m\n    budget: 6\n": "a merge key (<<) is not read: write the keys out",
		// True or false, written so: yes and on widen what may run.
		mandate + "    anyway: yes\n":                                                                                  "anyway is true or false, and this says yes",
		"version: 1\nactions: [{key: a.b, risk: low, without_a_person: on}]\n":                                         "without_a_person is true or false, and this says on",
		"version: 1\nactions: [{key: a.b, risk: low, without_a_person: y}]\n":                                          "without_a_person is true or false",
		"version: 1\nagents: [{name: bot, mode: dry_run, only_proposes: Yes}]\n":                                       "only_proposes is true or false",
		"version: 1\nactions: [{key: a.b, risk: low, facts: {schema: {type: object}, only: on, from_record: True}}]\n": "is true or false",
		// The same mandate twice would allow twice its budget.
		mandate + "  - actions: [a.b]\n    policy: P\n    budget: 1\n    until: 2027-03-01\n": "mandates 1 and 2 (P) say the same",
		// A name is the same with space around it.
		"version: 1\nagents: [{name: 'bot ', mode: live}, {name: bot, mode: live}]\n": "the agent bot is in the file twice",
		// A cap per key and an "at most" are held to the same: a key that is
		// not known is refused with its line, never read as no cap.
		keyed + "    per_key: {at_most: 1, window: 90d, per: customer}\n":   "line 6: field per not found in type setup.PerKey",
		keyed + "    per_key: {count: 1, window: 90d}\n":                    "line 6: field count not found in type setup.PerKey",
		keyed + "    per_key:\n      at_most: 1\n      windows: 90d\n":      "line 8: field windows not found in type setup.PerKey",
		mandate + "    at_most:\n      - {count: 20, window: 1h, per: x}\n": "line 8: field per not found in type setup.AtMost",
		mandate + "    at_most: [{at_most: 20, window: 1h}]\n":              "line 7: field at_most not found in type setup.AtMost",
		mandate + "    atmost: [{count: 20, window: 1h}]\n":                 "line 7: field atmost not found in type setup.Mandate",
		mandate + "    at_most: 20/1h\n":                                    "cannot unmarshal",
		// A cap counts per key, so it needs the field that names one.
		"version: 1\nactions: [{key: a.b, risk: low, per_key: {at_most: 1, window: 90d}}]\n": "action a.b: per_key needs a key_field: the payload field that says whom or what a proposal is for",
		// A window is a whole number and m, h or d, and nothing else.
		keyed + "    per_key: {at_most: 1, window: soon}\n":                `line 6: "soon" is not a window: a whole number and m, h or d, such as 30m, 1h or 90d`,
		keyed + "    per_key: {at_most: 1, window: 90}\n":                  `"90" is not a window: a whole number and m, h or d`,
		keyed + "    per_key: {at_most: 1, window: 1.5h}\n":                `"1.5h" is not a window`,
		keyed + "    per_key: {at_most: 1, window: 90s}\n":                 `"90s" is not a window`,
		keyed + "    per_key: {at_most: 1, window: 2w}\n":                  `"2w" is not a window`,
		keyed + "    per_key: {at_most: 1, window: 0d}\n":                  `"0d" is not a window`,
		keyed + "    per_key: {at_most: 1, window: [90d]}\n":               "line 6: a window is a whole number and m, h or d, such as 30m, 1h or 90d",
		mandate + "    at_most: [{count: 20, window: an hour}]\n":          `line 7: "an hour" is not a window: a whole number and m, h or d, such as 30m, 1h or 90d`,
		mandate + "    at_most:\n      - count: 20\n        window: -1h\n": `line 9: "-1h" is not a window`,
		// Both are always said, and with nothing after them they are not
		// read as no cap.
		keyed + "    per_key: {window: 90d}\n":                        "action a.b: per_key says how many and within which window, such as {at_most: 1, window: 90d}",
		keyed + "    per_key: {at_most: 1}\n":                         "action a.b: per_key says how many and within which window",
		keyed + "    per_key: {}\n":                                   "action a.b: per_key says how many and within which window",
		keyed + "    per_key:\n":                                      "per_key is there with nothing after it: give it a value, or leave the line out (left out, nothing caps what is carried out per key)",
		keyed + "    per_key: {at_most: 1, window: }\n":               "window is there with nothing after it",
		"version: 1\nactions: [{key: a.b, risk: low, key_field: }]\n": "key_field is there with nothing after it",
		mandate + "    at_most: [{window: 1h}]\n":                     "mandate 1 (P): each at_most says how many and within which window, such as {count: 20, window: 1h}",
		mandate + "    at_most: [{count: 20}]\n":                      "mandate 1 (P): each at_most says how many and within which window",
		mandate + "    at_most:\n      -\n":                           "line 8: an entry of at_most is there with nothing in it: give it a value, or leave the line out",
		mandate + "    at_most:\n      - # {count: 20, window: 1h}\n": "line 8: an entry of at_most is there with nothing in it",
		mandate + "    at_most: [{count: 20, window: 1h}, ~]\n":       "line 7: an entry of at_most is there with nothing in it",
		mandate + "    at_most: [{}]\n":                               "mandate 1 (P): each at_most says how many and within which window",
		"version: 1\nmandates:\n  - actions: [a.b, '']\n    budget: 1\n    policy: P\n    until: 2027-03-01\n": "line 3: an entry of actions is there with nothing in it",
		mandate + "    at_most:\n": "at_most is there with nothing after it",
		// A count is a whole number in plain digits, as a budget is.
		keyed + "    per_key: {at_most: 1.5, window: 90d}\n":     "at_most is a whole number in plain digits, and this says 1.5",
		keyed + "    per_key: {at_most: 0x1, window: 90d}\n":     "at_most is a whole number in plain digits, and this says 0x1",
		mandate + "    at_most: [{count: 2.9, window: 1h}]\n":    "count is a whole number in plain digits, and this says 2.9",
		mandate + "    at_most: [{count: 1_000, window: 1h}]\n":  "count is a whole number in plain digits, and this says 1_000",
		mandate + "    at_most: [{count: twenty, window: 1h}]\n": "cannot unmarshal",
		// Up to three "at most": a fourth is refused, not dropped.
		mandate + "    at_most: [{count: 1, window: 1m}, {count: 2, window: 1h}, {count: 3, window: 1d}, {count: 4, window: 7d}]\n": `mandate 1 (P): at_most has 4 entries, and a mandate says "at most" up to three times`,
		// A mandate twice is one mandate twice, whatever order its "at most"
		// are written in.
		mandate + "    at_most: [{count: 1, window: 1m}, {count: 2, window: 1h}]\n  - actions: [a.b]\n    policy: P\n    budget: 1\n    until: 2027-03-01\n    at_most: [{count: 2, window: 60m}, {count: 1, window: 1m}]\n": "mandates 1 and 2 (P) say the same",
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
	// Three "at most" are read, and the same mandate with another "at most"
	// is another mandate: both are granted, as two budgets would be.
	file, err = Parse([]byte(mandate + "    at_most: [{count: 1, window: 1m}, {count: 2, window: 1h}, {count: 3, window: 366d}]\n  - actions: [a.b]\n    policy: P\n    budget: 1\n    until: 2027-03-01\n"))
	require.NoError(t, err)
	require.Len(t, file.Mandates[0].AtMost, 3)
	require.Empty(t, file.Mandates[1].AtMost)
	// A key field without a cap is a key and nothing more; an empty list
	// of "at most" is written, and asks for none.
	file, err = Parse([]byte(keyed + "mandates: [{actions: [a.b], budget: 1, policy: P, until: 2027-03-01, at_most: []}]\n"))
	require.NoError(t, err)
	require.Equal(t, "customer_id", file.Actions[0].KeyField)
	require.Nil(t, file.Actions[0].PerKey)
	require.Empty(t, file.Mandates[0].AtMost)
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
	// A tag in a schema file is refused as in the file itself.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "schemas", "tagged.yaml"), []byte("type: object\ndescription: !x\n"), 0o600))
	write("{key: a.b, risk: low, schema_file: schemas/tagged.yaml}")
	_, err = Read(path)
	require.ErrorContains(t, err, "description starts with !")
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
	require.Contains(t, text, "    key_field: customer_id\n    per_key:\n      at_most: 1\n      window: 90d\n")
	require.Contains(t, text, "    budget: 20\n    at_most:\n      - count: 5\n        window: 1h\n      - count: 2\n        window: 30m\n")
	again, err := Parse(written)
	require.NoError(t, err)
	require.Equal(t, file, again)

	// A window is written in the largest unit that holds it whole, and
	// read back as the same window.
	for window, want := range map[time.Duration]string{
		time.Minute: "1m", 90 * time.Minute: "90m", 60 * time.Minute: "1h", 36 * time.Hour: "36h", 48 * time.Hour: "2d",
		90 * 24 * time.Hour: "90d", 366 * 24 * time.Hour: "366d",
	} {
		out, err := File{Version: 1, Mandates: []Mandate{{Actions: []string{"a.b"}, Budget: 1, Policy: "P", Until: Date{2027, 3, 1}, AtMost: []AtMost{{Count: 3, Window: Window(window)}}}}}.Marshal()
		require.NoError(t, err)
		require.Contains(t, string(out), "window: "+want+"\n")
		back, err := Parse(out)
		require.NoError(t, err, string(out))
		require.Equal(t, Window(window), back.Mandates[0].AtMost[0].Window, "%s read back", want)
	}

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

// A quoted "!" is text, and a condition that starts with CEL's "not" is
// written so.
func TestANotIsWrittenInQuotes(t *testing.T) {
	file, err := Parse([]byte("version: 1\nmandates:\n  - actions: [a.b]\n    budget: 1\n    policy: P\n    until: 2027-03-01\n    condition: '!payload.flagged'\n    agent: \"!bot\"\n"))
	require.NoError(t, err)
	require.Equal(t, "!payload.flagged", file.Mandates[0].Condition)
	require.Equal(t, "!bot", file.Mandates[0].Agent)
	// Written out, it is quoted again, and reads back the same.
	out, err := file.Marshal()
	require.NoError(t, err)
	back, err := Parse(out)
	require.NoError(t, err, string(out))
	require.Equal(t, file, back)
}

// What an answer is given to is what a plan would do, not how much a
// mandate has been used meanwhile: that moves with every execution while a
// question stands.
func TestAPlanIsTheSameWhateverTheCountsSay(t *testing.T) {
	plan := Plan{Changes: []Change{{Kind: KindMandate, Op: Remove, Name: "P", Lines: []string{"in force, not in the file: revoked"}, Counts: []string{"It has allowed 3 of 10 this month"}}}}
	later := Plan{Changes: []Change{{Kind: KindMandate, Op: Remove, Name: "P", Lines: []string{"in force, not in the file: revoked"}, Counts: []string{"It has allowed 4 of 10 this month"}}}}
	require.True(t, plan.Same(later))
	require.NotEqual(t, plan.Text(), later.Text(), "the count is shown")
	require.Contains(t, plan.Text(), "It has allowed 3 of 10 this month")
	other := Plan{Changes: []Change{{Kind: KindMandate, Op: Remove, Name: "Q", Lines: []string{"in force, not in the file: revoked"}}}}
	require.False(t, plan.Same(other))
	require.False(t, plan.Same(Plan{}))
}

// A grant made as midnight passes would end a day past the file's date: it
// is taken back, and granted once more for the days that are left.
func TestAGrantAcrossMidnightIsTakenBackAndMadeAgain(t *testing.T) {
	until := Date{2027, 1, 1}
	before := time.Date(2026, 12, 2, 23, 59, 59, 0, time.UTC)
	after := time.Date(2026, 12, 3, 0, 0, 1, 0, time.UTC)
	var granted []int
	var revoked []uuid.UUID
	// The first grant lands after midnight though its days were counted
	// before; the second is counted and lands after.
	at := []time.Time{after, after}
	grant := func(days int) (uuid.UUID, time.Time, error) {
		granted = append(granted, days)
		return uuid.New(), at[len(granted)-1].Add(time.Duration(days) * 24 * time.Hour), nil
	}
	revoke := func(id uuid.UUID) error {
		revoked = append(revoked, id)
		return nil
	}
	require.NoError(t, grantUntil(until, daysUntil(until, before), func() (time.Time, error) { return after, nil }, grant, revoke))
	require.Equal(t, []int{30, 29}, granted, "a day fewer the second time")
	require.Len(t, revoked, 1, "the one that would have held a day too long is taken back")

	// Within one day there is nothing to take back.
	granted, revoked, at = nil, nil, []time.Time{before}
	require.NoError(t, grantUntil(until, daysUntil(until, before), func() (time.Time, error) { return before, nil }, grant, revoke))
	require.Equal(t, []int{30}, granted)
	require.Empty(t, revoked)

	// On the file's last day there is no day left to grant for.
	granted, revoked, at = nil, nil, []time.Time{time.Date(2027, 1, 1, 0, 0, 1, 0, time.UTC)}
	err := grantUntil(until, 1, func() (time.Time, error) { return time.Date(2027, 1, 1, 0, 0, 2, 0, time.UTC), nil }, grant, revoke)
	require.ErrorContains(t, err, "is today")
	require.Len(t, revoked, 1, "nothing is left in force past the date")
}
