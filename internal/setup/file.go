// Package setup is a tenant's setup as a file (docs/design-apply-file.md):
// its actions, its agents and its mandates, read strictly, compared with
// the tenant as it is, and applied through the same services a person
// uses, as that person. It holds no rule of its own: what a definition or a
// grant must be is the services' to say, and the plan asks them.
package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/agents"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
)

// Version is the file's version: required, and the only one read.
const Version = 1

// File is a tenant's setup. It names no tenant and holds no secret.
type File struct {
	Version  int       `yaml:"version"`
	Actions  []Action  `yaml:"actions,omitempty"`
	Agents   []Agent   `yaml:"agents,omitempty"`
	Mandates []Mandate `yaml:"mandates,omitempty"`
}

// Action is what can be carried out: an action's definition, whole.
type Action struct {
	Key         string `yaml:"key"`
	Description string `yaml:"description,omitempty"`
	Risk        string `yaml:"risk"`
	// WithoutAPerson lets a mandate allow it; without it a person always
	// decides.
	WithoutAPerson bool `yaml:"without_a_person,omitempty"`
	// Connector is webhook, builtin or none; left out, webhook when there
	// is a url, and none otherwise.
	Connector string `yaml:"connector,omitempty"`
	Url       string `yaml:"url,omitempty"`
	// Schema is the payload's JSON Schema, in place; SchemaFile names a
	// file with it, beside the setup file.
	Schema        Schema   `yaml:"schema,omitempty"`
	SchemaFile    string   `yaml:"schema_file,omitempty"`
	Wait          Duration `yaml:"wait,omitempty"`
	DeliverWithin Duration `yaml:"deliver_within,omitempty"`
	Department    string   `yaml:"department,omitempty"`
	Fields        []Field  `yaml:"fields,omitempty"`
	Facts         *Facts   `yaml:"facts,omitempty"`
	// KeyField is the payload field that says whom or what a proposal is
	// for, and PerKey how many are carried out for one key before the next
	// waits for a person (docs/design-limits-per-key.md).
	KeyField string  `yaml:"key_field,omitempty"`
	PerKey   *PerKey `yaml:"per_key,omitempty"`
}

// PerKey is an action's cap per key: {at_most: 1, window: 90d}.
type PerKey struct {
	AtMost int64  `yaml:"at_most"`
	Window Window `yaml:"window"`
}

// Field is a payload value a reviewer is shown.
type Field struct {
	Path  string `yaml:"path"`
	Label string `yaml:"label"`
	Link  string `yaml:"link,omitempty"`
}

// Facts are what a checker attests for an action.
type Facts struct {
	Schema      Schema   `yaml:"schema,omitempty"`
	SchemaFile  string   `yaml:"schema_file,omitempty"`
	CheckUrl    string   `yaml:"check_url,omitempty"`
	Keys        []string `yaml:"keys,omitempty"`
	Pairs       []Pair   `yaml:"pairs,omitempty"`
	ValidFor    Duration `yaml:"valid_for,omitempty"`
	CheckWithin Duration `yaml:"check_within,omitempty"`
	// Only holds mandates' conditions to facts, the action and ClaimFields.
	Only        bool     `yaml:"only,omitempty"`
	ClaimFields []string `yaml:"claim_fields,omitempty"`
	// FromRecord allows a live proposal only on facts from the system of
	// record.
	FromRecord bool `yaml:"from_record,omitempty"`
}

// Pair pairs a claim in the payload with a fact.
type Pair struct {
	Claim string `yaml:"claim"`
	Fact  string `yaml:"fact"`
}

// Agent is who proposes. Its name is what the file knows it by.
type Agent struct {
	Name string `yaml:"name"`
	// Mode is live or dry_run, and is always said: a file that left it out
	// would otherwise take a live agent back to a dry run, or make one live.
	Mode         string  `yaml:"mode"`
	OnlyProposes bool    `yaml:"only_proposes,omitempty"`
	Department   string  `yaml:"department,omitempty"`
	Limits       *Limits `yaml:"limits,omitempty"`
}

// Limits bound how many proposals an agent may make; left out, they are
// left as they are.
type Limits struct {
	PerMinute int `yaml:"per_minute"`
	PerHour   int `yaml:"per_hour"`
}

// Mandate is what runs without a person.
type Mandate struct {
	// Agent is an agent's name; left out, every agent of the tenant.
	Agent   string   `yaml:"agent,omitempty"`
	Actions []string `yaml:"actions"`
	MaxRisk string   `yaml:"max_risk,omitempty"`
	Budget  int64    `yaml:"budget"`
	// AtMost bounds its executions within rolling windows, beside the
	// budget's month: up to three of {count: 20, window: 1h}.
	AtMost     []AtMost `yaml:"at_most,omitempty"`
	Condition  string   `yaml:"condition,omitempty"`
	Policy     string   `yaml:"policy"`
	Department string   `yaml:"department,omitempty"`
	// Until is the last day it holds, as a date.
	Until Date `yaml:"until"`
	// Anyway grants a mandate that would allow nothing as it is written,
	// as the grant's own "anyway" does. It never grants past an example.
	Anyway bool `yaml:"anyway,omitempty"`
	// Examples are payloads it must allow and payloads that must wait for
	// a person (docs/design-try-second-round.md, 6). They are not among
	// its terms: changed, they are set on the mandate in force, which keeps
	// its budget.
	Examples []Example `yaml:"examples,omitempty"`
}

// Example is one example a mandate carries. Its ids are made up: an
// example is an owner's text, shown to every person of the tenant.
type Example struct {
	Name string `yaml:"name"`
	// Action may be left out when the mandate covers one action.
	Action  string `yaml:"action,omitempty"`
	Payload Object `yaml:"payload"`
	// Facts are taken as attested now, for an action that declares facts.
	Facts  Object `yaml:"facts,omitempty"`
	Expect string `yaml:"expect"`
	// Because is, for a wait, the reason it must wait for; left out, any.
	Because string `yaml:"because,omitempty"`
}

// Object is a JSON object as the file writes it, in YAML or in JSON, read
// as a schema is: text that looks like a date stays text, and a whole
// number keeps every digit.
type Object struct{ Value any }

func (o *Object) UnmarshalYAML(node *yaml.Node) error {
	value, err := plain(node)
	o.Value = value
	return err
}

func (o Object) MarshalYAML() (any, error) { return o.Value, nil }

func (o Object) IsZero() bool { return o.Value == nil }

// example is the example as the services take it; nil facts for none.
func (e Example) example() (mandates.Example, error) {
	payload, err := json.Marshal(e.Payload.Value)
	if err != nil {
		return mandates.Example{}, fmt.Errorf("the example %q: its payload is not JSON (%w)", e.Name, err)
	}
	out := mandates.Example{Name: e.Name, Action: e.Action, Payload: payload, Expect: e.Expect, Because: e.Because}
	if !e.Facts.IsZero() {
		if out.Facts, err = json.Marshal(e.Facts.Value); err != nil {
			return mandates.Example{}, fmt.Errorf("the example %q: its facts are not JSON (%w)", e.Name, err)
		}
	}
	return out, nil
}

// examples are a file's examples as the services take them.
func examples(list []Example) ([]mandates.Example, error) {
	if len(list) == 0 {
		return nil, nil
	}
	out := make([]mandates.Example, 0, len(list))
	for _, e := range list {
		converted, err := e.example()
		if err != nil {
			return nil, err
		}
		out = append(out, converted)
	}
	return out, nil
}

// exampleOf is a stored example as a file writes it: its action left out
// when it is the one action the mandate covers.
func exampleOf(e mandates.Example, covers []string) (Example, error) {
	out := Example{Name: e.Name, Action: e.Action, Expect: e.Expect, Because: e.Because}
	if len(covers) == 1 && covers[0] == e.Action {
		out.Action = ""
	}
	var err error
	if out.Payload.Value, err = yamlOf(e.Payload); err != nil {
		return Example{}, fmt.Errorf("the example %q: its payload: %w", e.Name, err)
	}
	if out.Facts.Value, err = yamlOf(e.Facts); err != nil {
		return Example{}, fmt.Errorf("the example %q: its facts: %w", e.Name, err)
	}
	return out, nil
}

// MarshalExample writes a stored example as an entry of a list of examples
// in YAML, as a file says it: its action left out when it is the one
// action the mandate covers.
func MarshalExample(e mandates.Example, covers []string) ([]byte, error) {
	written, err := exampleOf(e, covers)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode([]Example{written}); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// ReadExamples reads a file of examples, as grant -examples and examples
// -f take them: a list in YAML or JSON, each as a mandate of a setup file
// writes it. An empty list is none.
func ReadExamples(path string) ([]mandates.Example, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // the person names the file
	if err != nil {
		return nil, fmt.Errorf("the examples file: %w", err)
	}
	list, err := ParseExamples(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return list, nil
}

// ParseExamples reads a list of examples from YAML, which JSON is too, as
// strictly as a setup file is read.
func ParseExamples(raw []byte) ([]mandates.Example, error) {
	var list []Example
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	if err := decoder.Decode(&list); errors.Is(err, io.EOF) {
		return nil, errors.New("the file is empty: a list of examples, and [] for none")
	} else if err != nil {
		return nil, fmt.Errorf("not a list of examples: %s", strings.TrimPrefix(err.Error(), "yaml: "))
	}
	var more any
	if err := decoder.Decode(&more); !errors.Is(err, io.EOF) {
		return nil, errors.New("one list a file: a second document follows the first")
	}
	var tree yaml.Node
	if err := yaml.Unmarshal(raw, &tree); err != nil {
		return nil, fmt.Errorf("not a list of examples: %s", strings.TrimPrefix(err.Error(), "yaml: "))
	}
	if err := tagged(&tree, ""); err != nil {
		return nil, err
	}
	if len(tree.Content) == 1 && tree.Content[0].Kind == yaml.SequenceNode {
		if err := strictExamples("examples", tree.Content[0], 1); err != nil {
			return nil, err
		}
	}
	out, err := examples(list)
	if out == nil && err == nil {
		out = []mandates.Example{}
	}
	return out, err
}

// AtMost is one "at most" of a mandate: a count within a rolling window.
type AtMost struct {
	Count  int64  `yaml:"count"`
	Window Window `yaml:"window"`
}

// Schema is a JSON Schema as the file writes it, in YAML or in JSON. Its
// values are taken as they are written: text that looks like a date stays
// text, and a whole number keeps every digit.
type Schema struct{ Value any }

func (s *Schema) UnmarshalYAML(node *yaml.Node) error {
	value, err := plain(node)
	s.Value = value
	return err
}

func (s Schema) MarshalYAML() (any, error) { return s.Value, nil }

func (s Schema) IsZero() bool { return s.Value == nil }

var wholeNumber = regexp.MustCompile(`^-?[0-9]+$`)

// digits is a whole number as a person writes one.
var digits = regexp.MustCompile(`^[0-9]+$`)

// plain reads a YAML node as the JSON it says: mappings with text keys,
// lists, and scalars by what they are, with anything YAML would read as
// more than JSON has (a date, a binary) kept as its text.
func plain(node *yaml.Node) (any, error) {
	switch node.Kind {
	case yaml.DocumentNode:
		if len(node.Content) != 1 {
			return nil, errors.New("not one document")
		}
		return plain(node.Content[0])
	case yaml.AliasNode:
		return plain(node.Alias)
	case yaml.MappingNode:
		out := make(map[string]any, len(node.Content)/2)
		for i := 0; i+1 < len(node.Content); i += 2 {
			key := node.Content[i]
			if key.Kind != yaml.ScalarNode {
				return nil, fmt.Errorf("line %d: a key that is not text", key.Line)
			}
			// YAML's merge key would be stored as a property named "<<",
			// and what it was meant to bring in would be lost without a word.
			if key.ShortTag() == "!!merge" {
				return nil, fmt.Errorf("line %d: a merge key (<<) is not read in a schema: write its keys out", key.Line)
			}
			if _, twice := out[key.Value]; twice {
				return nil, fmt.Errorf("line %d: the key %s is there twice", key.Line, key.Value)
			}
			value, err := plain(node.Content[i+1])
			if err != nil {
				return nil, err
			}
			out[key.Value] = value
		}
		return out, nil
	case yaml.SequenceNode:
		out := make([]any, 0, len(node.Content))
		for _, item := range node.Content {
			value, err := plain(item)
			if err != nil {
				return nil, err
			}
			out = append(out, value)
		}
		return out, nil
	}
	switch node.ShortTag() {
	case "!!null":
		return nil, nil
	case "!!bool":
		var b bool
		return b, node.Decode(&b)
	case "!!int":
		var n int64
		if err := node.Decode(&n); err == nil {
			return n, nil
		}
		// Past 64 bits: every digit, as it is written.
		return json.Number(node.Value), nil
	case "!!float":
		// A whole number too large for 64 bits reads as a float in YAML:
		// its digits are kept.
		if wholeNumber.MatchString(node.Value) {
			return json.Number(node.Value), nil
		}
		var f float64
		return f, node.Decode(&f)
	}
	return node.Value, nil
}

// Duration is a length of time as the file writes it: 90s, 15m, 168h.
type Duration time.Duration

func (d *Duration) UnmarshalYAML(node *yaml.Node) error {
	parsed, err := time.ParseDuration(strings.TrimSpace(node.Value))
	if node.Kind != yaml.ScalarNode || err != nil {
		return fmt.Errorf("line %d: %q is not a length of time such as 15m or 168h", node.Line, node.Value)
	}
	*d = Duration(parsed)
	return nil
}

func (d Duration) MarshalYAML() (any, error) { return durationText(time.Duration(d)), nil }

func (d Duration) IsZero() bool { return d == 0 }

// durationText writes a length of time in its largest whole unit.
func durationText(d time.Duration) string {
	switch {
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	}
	return fmt.Sprintf("%ds", d/time.Second)
}

// Window is a rolling window as the file writes it: a whole number and m,
// h or d, such as 30m, 1h or 90d, a day being 24 hours. It is read and
// written as the command line does (mandates.ParseWindow, FormatWindow).
type Window time.Duration

func (w *Window) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode {
		return fmt.Errorf("line %d: a window is a whole number and m, h or d, such as 30m, 1h or 90d", node.Line)
	}
	parsed, err := mandates.ParseWindow(node.Value)
	if err != nil {
		return fmt.Errorf("line %d: %w", node.Line, err)
	}
	*w = Window(parsed)
	return nil
}

// MarshalYAML writes it in the largest unit that holds it whole, so that
// what is read back is the same window.
func (w Window) MarshalYAML() (any, error) { return mandates.FormatWindow(time.Duration(w)), nil }

// atMost is the count and window as the services take them.
func atMost(count int64, window Window) mandates.AtMost {
	return mandates.AtMost{Count: count, WindowSeconds: int64(time.Duration(window) / time.Second)}
}

// Date is a calendar day, UTC, as the file writes it: 2027-03-01.
type Date struct{ Year, Month, Day int }

const dateLayout = "2006-01-02"

func (d *Date) UnmarshalYAML(node *yaml.Node) error {
	parsed, err := time.Parse(dateLayout, strings.TrimSpace(node.Value))
	if node.Kind != yaml.ScalarNode || err != nil {
		return fmt.Errorf("line %d: %q is not a date such as 2027-03-01", node.Line, node.Value)
	}
	*d = DateOf(parsed)
	return nil
}

func (d Date) MarshalYAML() (any, error) {
	// A timestamp, so it is written without quotes, as a person writes it.
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!timestamp", Value: d.String()}, nil
}

func (d Date) IsZero() bool { return d == Date{} }

func (d Date) String() string { return fmt.Sprintf("%04d-%02d-%02d", d.Year, d.Month, d.Day) }

// Time is the day's first moment, UTC.
func (d Date) Time() time.Time {
	return time.Date(d.Year, time.Month(d.Month), d.Day, 0, 0, 0, 0, time.UTC)
}

// DateOf is the UTC day a time falls on.
func DateOf(t time.Time) Date {
	y, m, day := t.UTC().Date()
	return Date{Year: y, Month: int(m), Day: day}
}

// Read reads a setup file strictly: a key the version does not know is an
// error, never ignored, since a misspelt condition must not grant a
// mandate without one. Schemas named by file are read from beside it.
func Read(path string) (File, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // the person applying names the file
	if err != nil {
		return File{}, fmt.Errorf("the setup file: %w", err)
	}
	file, err := Parse(raw)
	if err != nil {
		return File{}, fmt.Errorf("%s: %w", path, err)
	}
	dir := filepath.Dir(path)
	for i := range file.Actions {
		a := &file.Actions[i]
		if a.Schema, err = schemaFrom(dir, a.Key, "schema", a.Schema, a.SchemaFile); err != nil {
			return File{}, fmt.Errorf("%s: %w", path, err)
		}
		a.SchemaFile = ""
		if a.Facts != nil {
			if a.Facts.Schema, err = schemaFrom(dir, a.Key, "facts schema", a.Facts.Schema, a.Facts.SchemaFile); err != nil {
				return File{}, fmt.Errorf("%s: %w", path, err)
			}
			a.Facts.SchemaFile = ""
		}
	}
	return file, nil
}

// Parse reads a setup from YAML, which JSON is too, without reading any
// file it names.
func Parse(raw []byte) (File, error) {
	var file File
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	if err := decoder.Decode(&file); errors.Is(err, io.EOF) {
		return File{}, errors.New("the file is empty")
	} else if err != nil {
		return File{}, fmt.Errorf("not a setup file: %s", strings.TrimPrefix(err.Error(), "yaml: "))
	}
	var more any
	if err := decoder.Decode(&more); !errors.Is(err, io.EOF) {
		return File{}, errors.New("one setup a file: a second document follows the first")
	}
	if file.Version != Version {
		return File{}, fmt.Errorf("version: %d is required, as the first line says what the rest means; this file says %d", Version, file.Version)
	}
	var tree yaml.Node
	if err := yaml.Unmarshal(raw, &tree); err != nil {
		return File{}, fmt.Errorf("not a setup file: %s", strings.TrimPrefix(err.Error(), "yaml: "))
	}
	if err := tagged(&tree, ""); err != nil {
		return File{}, err
	}
	if err := strict(&tree, 0); err != nil {
		return File{}, err
	}
	// A name is the same with or without space around it, as the services
	// take it: a file must not know an agent by a name it is not stored by.
	for i := range file.Agents {
		file.Agents[i].Name = strings.TrimSpace(file.Agents[i].Name)
	}
	for i := range file.Mandates {
		file.Mandates[i].Agent = strings.TrimSpace(file.Mandates[i].Agent)
	}
	return file, file.check()
}

// schemaFrom is a schema given in place or by file, never both.
func schemaFrom(dir, key, what string, inPlace Schema, file string) (Schema, error) {
	if file == "" {
		return inPlace, nil
	}
	if !inPlace.IsZero() {
		return Schema{}, fmt.Errorf("action %s: its %s is given in place and by file; give one", key, what)
	}
	// Only from the setup file's own folder and below, symbolic links
	// included: a schema is stored and shown to everyone in the tenant, and
	// to its agents, so a file from anywhere else, such as a pipeline's
	// secret, must not be read into one.
	if !filepath.IsLocal(file) {
		return Schema{}, fmt.Errorf("action %s: its %s is in %s: a schema file is beside the setup file or below it, named without .. or a path from the root", key, what, file)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Schema{}, fmt.Errorf("action %s: its %s: %w", key, what, err)
	}
	defer root.Close() //nolint:errcheck
	raw, err := root.ReadFile(file)
	if err != nil {
		return Schema{}, fmt.Errorf("action %s: its %s: %w", key, what, err)
	}
	var tree yaml.Node
	if err := yaml.Unmarshal(raw, &tree); err == nil {
		if err := tagged(&tree, ""); err != nil {
			return Schema{}, fmt.Errorf("action %s: its %s in %s: %w", key, what, file, err)
		}
	}
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	var schema Schema
	if err := decoder.Decode(&schema); err != nil {
		return Schema{}, fmt.Errorf("action %s: its %s in %s is not JSON or YAML: %s", key, what, file, strings.TrimPrefix(err.Error(), "yaml: "))
	}
	var more yaml.Node
	if err := decoder.Decode(&more); !errors.Is(err, io.EOF) {
		return Schema{}, fmt.Errorf("action %s: its %s in %s is more than one document", key, what, file)
	}
	if schema.IsZero() {
		return Schema{}, fmt.Errorf("action %s: its %s in %s is empty", key, what, file)
	}
	return schema, nil
}

// integerKeys are the keys whose value is a whole number: a fraction would be
// cut to one without a word.
var integerKeys = map[string]bool{"version": true, "budget": true, "per_minute": true, "per_hour": true, "at_most": true, "count": true}

// leftOut says what leaving a key out means, where that is not nothing.
var leftOut = map[string]string{
	"agent":     " (left out, the mandate is for every agent of the tenant)",
	"condition": " (left out, the mandate has no condition)",
	"per_key":   " (left out, nothing caps what is carried out per key)",
}

// truths are the keys that are true or false, and written so: YAML also
// reads yes, on and y as true, and each of these widens what may run.
var truths = map[string]bool{"anyway": true, "without_a_person": true, "only_proposes": true, "only": true, "from_record": true}

// tagged finds what YAML reads as a tag or a merge, anywhere in the file,
// schemas included. A plain value that starts with "!" is a tag with
// nothing after it: `condition: !payload.flagged`, CEL's "not", would be a
// mandate with no condition, and `agent: !bot` one for every agent. A
// merge key brings terms in from an anchor out of view.
func tagged(node *yaml.Node, key string) error {
	if tag := node.Tag; strings.HasPrefix(tag, "!") && !strings.HasPrefix(tag, "!!") {
		return fmt.Errorf("line %d: %s starts with !, which YAML reads as a tag and not as text: put the value in quotes", node.Line, orKey(key))
	}
	switch node.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			name := node.Content[i]
			if name.ShortTag() == "!!merge" {
				return fmt.Errorf("line %d: a merge key (<<) is not read: write the keys out, so that what an entry says is all in view", name.Line)
			}
			if err := tagged(name, key); err != nil {
				return err
			}
			if err := tagged(node.Content[i+1], name.Value); err != nil {
				return err
			}
		}
	default:
		for _, inner := range node.Content {
			if err := tagged(inner, key); err != nil {
				return err
			}
		}
	}
	return nil
}

func orKey(key string) string {
	if key == "" {
		return "a value"
	}
	return key
}

// strict finds what a struct would read as something other than what is
// written, outside a schema: a key inside an entry that is there with
// nothing after it ("agent:" with its value commented out would otherwise
// read as no agent, which is every agent), an entry of a list with nothing
// in it, and a fraction where a whole number goes.
func strict(node *yaml.Node, depth int) error {
	switch node.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, inner := range node.Content {
			if err := strict(inner, depth); err != nil {
				return err
			}
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			key, value := node.Content[i], node.Content[i+1]
			// Whatever YAML takes it for: a value with no text is nothing.
			nothing := value.Kind == yaml.ScalarNode && (value.ShortTag() == "!!null" || strings.TrimSpace(value.Value) == "")
			// A list of the file that is there and empty asks for nothing.
			if nothing && depth > 0 {
				return fmt.Errorf("line %d: %s is there with nothing after it: give it a value, or leave the line out%s", key.Line, key.Value, leftOut[key.Value])
			}
			// What a schema holds is the schema's own: a null there is a
			// value like any other.
			if key.Value == "schema" && depth > 0 {
				continue
			}
			if key.Value == "examples" && depth > 0 && value.Kind == yaml.SequenceNode {
				if err := strictExamples(key.Value, value, depth+1); err != nil {
					return err
				}
				continue
			}
			// In plain digits: YAML also reads 0x10 and 1_000 as whole
			// numbers, and a budget should not need working out.
			if integerKeys[key.Value] && value.Kind == yaml.ScalarNode && !digits.MatchString(value.Value) {
				return fmt.Errorf("line %d: %s is a whole number in plain digits, and this says %s", key.Line, key.Value, value.Value)
			}
			if truths[key.Value] && value.Kind == yaml.ScalarNode && value.Value != "true" && value.Value != "false" {
				return fmt.Errorf("line %d: %s is true or false, and this says %s", key.Line, key.Value, value.Value)
			}
			// An entry of a list with nothing in it is dropped by YAML, not
			// read as empty: an "at most" commented away inside its dash
			// would otherwise be a mandate without it.
			if value.Kind == yaml.SequenceNode {
				for _, item := range value.Content {
					if item.Kind == yaml.ScalarNode && (item.ShortTag() == "!!null" || strings.TrimSpace(item.Value) == "") {
						return fmt.Errorf("line %d: an entry of %s is there with nothing in it: give it a value, or leave the line out", item.Line, key.Value)
					}
				}
			}
			if err := strict(value, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// strictExamples is strict for a list of examples: each entry's own keys
// are held to it, and what its payload and its facts hold is theirs, as a
// schema's is: a null there, or a field named count, is a value like any
// other.
func strictExamples(key string, list *yaml.Node, depth int) error {
	for _, item := range list.Content {
		if item.Kind == yaml.ScalarNode && (item.ShortTag() == "!!null" || strings.TrimSpace(item.Value) == "") {
			return fmt.Errorf("line %d: an entry of %s is there with nothing in it: give it a value, or leave the line out", item.Line, key)
		}
		if item.Kind != yaml.MappingNode {
			continue
		}
		for i := 0; i+1 < len(item.Content); i += 2 {
			name, value := item.Content[i], item.Content[i+1]
			if value.Kind == yaml.ScalarNode && (value.ShortTag() == "!!null" || strings.TrimSpace(value.Value) == "") {
				return fmt.Errorf("line %d: %s is there with nothing after it: give it a value, or leave the line out", name.Line, name.Value)
			}
			if name.Value == "payload" || name.Value == "facts" {
				continue
			}
			if err := strict(value, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// check is what the file must say for itself, before anything is asked of
// the services: every entry named, and none named twice.
func (f File) check() error {
	seen := map[string]bool{}
	for i, a := range f.Actions {
		switch {
		case a.Key == "":
			return fmt.Errorf("action %d has no key", i+1)
		case seen[a.Key]:
			return fmt.Errorf("the action %s is in the file twice", a.Key)
		case a.Risk == "":
			return fmt.Errorf("action %s: risk is low, medium or high, and is always said", a.Key)
		case a.PerKey != nil && a.KeyField == "":
			return fmt.Errorf("action %s: per_key needs a key_field: the payload field that says whom or what a proposal is for", a.Key)
		case a.PerKey != nil && (a.PerKey.AtMost == 0 || a.PerKey.Window == 0):
			return fmt.Errorf("action %s: per_key says how many and within which window, such as {at_most: 1, window: 90d}", a.Key)
		}
		seen[a.Key] = true
	}
	seen = map[string]bool{}
	for i, a := range f.Agents {
		switch {
		case strings.TrimSpace(a.Name) == "":
			return fmt.Errorf("agent %d has no name", i+1)
		case seen[a.Name]:
			return fmt.Errorf("the agent %s is in the file twice: a file knows an agent by its name", a.Name)
		case a.Mode != agents.ModeLive && a.Mode != agents.ModeDryRun:
			return fmt.Errorf("agent %s: mode is live or dry_run, and is always said", a.Name)
		case a.Mode == agents.ModeLive && a.OnlyProposes:
			return fmt.Errorf("agent %s: only_proposes is for an agent in dry_run", a.Name)
		}
		seen[a.Name] = true
	}
	for i, m := range f.Mandates {
		switch {
		case len(m.Actions) == 0:
			return fmt.Errorf("mandate %d names no actions", i+1)
		case len(slices.Compact(sorted(m.Actions))) != len(m.Actions):
			return fmt.Errorf("mandate %d (%s) names an action twice", i+1, m.Policy)
		case m.Until.IsZero():
			return fmt.Errorf("mandate %d (%s): until is the last day it holds, such as 2027-03-01, and is always said", i+1, m.Policy)
		case len(m.AtMost) > mandates.MaxAtMost:
			return fmt.Errorf("mandate %d (%s): at_most has %d entries, and a mandate says \"at most\" up to three times", i+1, m.Policy, len(m.AtMost))
		case slices.ContainsFunc(m.AtMost, func(a AtMost) bool { return a.Count == 0 || a.Window == 0 }):
			return fmt.Errorf("mandate %d (%s): each at_most says how many and within which window, such as {count: 20, window: 1h}", i+1, m.Policy)
		}
		// The same mandate twice would be granted twice, and allow twice
		// its budget.
		for j, earlier := range f.Mandates[:i] {
			if termsOf(earlier).equal(termsOf(m)) {
				return fmt.Errorf("mandates %d and %d (%s) say the same: granted twice, they would allow twice the budget", j+1, i+1, m.Policy)
			}
		}
	}
	return nil
}

// jsonOf writes a schema given in YAML as JSON; nil for none.
func jsonOf(schema Schema) (json.RawMessage, error) {
	if schema.IsZero() {
		return nil, nil
	}
	raw, err := json.Marshal(schema.Value)
	if err != nil {
		return nil, fmt.Errorf("not JSON: every key must be a string (%w)", err)
	}
	return raw, nil
}

// input is the definition a file's action asks for.
func (a Action) input() (actions.Input, error) {
	schema, err := jsonOf(a.Schema)
	if err != nil {
		return actions.Input{}, fmt.Errorf("action %s: its schema is %w", a.Key, err)
	}
	connector := a.Connector
	if connector == "" {
		connector = actions.ConnectorNone
		if a.Url != "" {
			connector = actions.ConnectorWebhook
		}
	}
	in := actions.Input{
		Key: a.Key, Description: a.Description, Risk: a.Risk, WaitLimit: time.Duration(a.Wait), DeliverWithin: time.Duration(a.DeliverWithin),
		MayExecute: a.WithoutAPerson, Schema: schema, Connector: connector, Url: a.Url, Department: a.Department,
		KeyField: a.KeyField,
	}
	if a.PerKey != nil {
		perKey := atMost(a.PerKey.AtMost, a.PerKey.Window)
		in.PerKey = &perKey
	}
	for _, f := range a.Fields {
		in.Fields = append(in.Fields, actions.Field{Path: f.Path, Label: f.Label, Link: f.Link})
	}
	if f := a.Facts; f != nil {
		if in.FactsSchema, err = jsonOf(f.Schema); err != nil {
			return actions.Input{}, fmt.Errorf("action %s: its facts schema is %w", a.Key, err)
		}
		if len(in.FactsSchema) == 0 {
			return actions.Input{}, fmt.Errorf("action %s: facts need a schema: what a checker answers with", a.Key)
		}
		in.CheckUrl, in.FactKeys = f.CheckUrl, slices.Clone(f.Keys)
		in.FactsValidFor, in.CheckWithin = time.Duration(f.ValidFor), time.Duration(f.CheckWithin)
		in.FactsOnly, in.ClaimFields, in.FactsFromRecord = f.Only, slices.Clone(f.ClaimFields), f.FromRecord
		for _, p := range f.Pairs {
			in.FactPairs = append(in.FactPairs, mandates.Pair{Claim: p.Claim, Fact: p.Fact})
		}
	}
	return in, nil
}
