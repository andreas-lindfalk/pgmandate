// Package standin is the stand-in checker of `pgmandate checker`
// (docs/design-checker-standin.md): the reference checker of
// examples/checker, answering from a file of records a person wrote. It is
// for trying rules on facts before a real checker exists, and is not one:
// its facts are a file, it has no history, and it keeps the check ids it
// answered in memory.
//
// What it holds to, as any checker must (docs/receivers.md): a check is
// verified before anything is read; the payload says where to look, never
// what is there; and nothing is answered for a payload that names no
// record. It always answers as a replica, never as the system of record,
// so an action held to facts from the record (facts_from_record) is never
// allowed, live, on a file.
package standin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/andreas-lindfalk/pgmandate/examples/checker"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// Outcomes of a request, as Report is told them.
const (
	// Facts: a record was answered, signed.
	Facts = "facts"
	// Refused: a signed refusal, final for this check: no record, or a
	// time it cannot answer for.
	Refused = "refused"
	// Failed: nothing was answered, and pgmandate asks again: the facts
	// file could not be read, or does not name the action.
	Failed = "failed"
	// Rejected: the request was not a check for this checker, and was
	// turned away before anything was read.
	Rejected = "rejected"
)

// Event is what became of one request, for whoever watches the stand-in.
type Event struct {
	Outcome string
	// Check is the verified check; nil for a request that was rejected.
	Check *sign.Check
	// Detail says why, in words: the record's key, what was missing, or
	// why the request was rejected.
	Detail string
	// Record is the record answered, as it is written in the file.
	Record json.RawMessage
}

// Config is what the stand-in is started with.
type Config struct {
	// TenantId is the tenant whose checks it answers.
	TenantId string
	// Audiences are the check audiences of the actions that point here, as
	// `pgmandate action define` prints them. Each names its tenant and its
	// action: pgm:<tenant>:<action>:<random>.
	Audiences []string
	// Keys are pgmandate's published keys.
	Keys sign.KeySet
	// Signer is the stand-in's own key; its public half is set on the action.
	Signer *sign.Signer
	// FactsFile is the file of records, read on every check.
	FactsFile string
	// Now is its clock; time.Now when nil.
	Now func() time.Time
	// Report is told what became of each request; it may be nil.
	Report func(Event)
}

// ActionOf reads the tenant and the action key a check audience names.
func ActionOf(audience string) (tenant, action string, err error) {
	parts := strings.Split(audience, ":")
	if len(parts) != 4 || parts[0] != "pgm" || parts[1] == "" || parts[2] == "" || parts[3] == "" {
		return "", "", fmt.Errorf("%q is not a check audience: one reads pgm:<tenant>:<action>:<random>, as `pgmandate action define` prints it", audience)
	}
	return parts[1], parts[2], nil
}

// New makes the stand-in: an http.Handler to serve at the actions' check URL.
func New(cfg Config) (http.Handler, error) {
	if cfg.FactsFile == "" {
		return nil, errors.New("the stand-in needs a facts file")
	}
	audiences := map[string]string{}
	for _, audience := range cfg.Audiences {
		tenant, action, err := ActionOf(audience)
		if err != nil {
			return nil, err
		}
		if tenant != cfg.TenantId {
			return nil, fmt.Errorf("the audience %s is of another tenant than %s", audience, cfg.TenantId)
		}
		if _, twice := audiences[action]; twice {
			return nil, fmt.Errorf("two audiences name the action %s: an action has one, its newest", action)
		}
		audiences[action] = audience
	}
	s := &standin{cfg: cfg}
	if s.cfg.Report == nil {
		s.cfg.Report = func(Event) {}
	}
	inner, err := checker.New(checker.Config{
		Audiences: audiences, TenantId: cfg.TenantId, Keys: cfg.Keys, Signer: cfg.Signer,
		// Never the system of record: a file a person wrote.
		Source: sign.SourceReplica, Facts: s.facts, Now: cfg.Now,
	})
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen := &status{ResponseWriter: w}
		inner.ServeHTTP(seen, r)
		// What the reference checker turned away before it read the facts
		// is said too: a person trying things out otherwise sees nothing.
		if why, rejected := rejections[seen.code]; rejected {
			s.cfg.Report(Event{Outcome: Rejected, Detail: why})
		}
	}), nil
}

// rejections says, per status the reference checker answers before it
// reads any facts, why a request was turned away.
var rejections = map[int]string{
	http.StatusMethodNotAllowed:      "not a POST",
	http.StatusRequestEntityTooLarge: "larger than a check may be",
	http.StatusUnauthorized:          "not signed by pgmandate's keys for an audience this checker was given: check -audience and -keys-url",
	http.StatusForbidden:             "not a check for this tenant and action, or past its time",
	http.StatusConflict:              "a check id answered already",
}

// status remembers the status a handler answered.
type status struct {
	http.ResponseWriter
	code int
}

func (s *status) WriteHeader(code int) {
	s.code = code
	s.ResponseWriter.WriteHeader(code)
}

type standin struct {
	cfg Config
}

// facts answers one verified check from the file.
func (s *standin) facts(_ context.Context, check sign.Check) (any, any, error) {
	// A file has no history: it cannot say what held at another time.
	if check.AsOf != nil {
		s.cfg.Report(Event{Outcome: Refused, Check: &check, Detail: "no_as_of: the stand-in has no history, and the check asks as of " + check.AsOf.UTC().Format(time.RFC3339)})
		return nil, map[string]string{"code": "no_as_of"}, nil
	}
	file, err := Read(s.cfg.FactsFile)
	if err != nil {
		s.cfg.Report(Event{Outcome: Failed, Check: &check, Detail: err.Error()})
		return nil, nil, err
	}
	records, named := file[check.Action]
	if !named {
		err := fmt.Errorf("%s has no records for the action %s", s.cfg.FactsFile, check.Action)
		s.cfg.Report(Event{Outcome: Failed, Check: &check, Detail: err.Error()})
		return nil, nil, err
	}
	key, ok := locate(check.Payload, records.By)
	if !ok {
		s.cfg.Report(Event{Outcome: Refused, Check: &check, Detail: fmt.Sprintf("not_found: the payload has no %s that is a string or a number", records.By)})
		return nil, map[string]string{"code": "not_found"}, nil
	}
	record, ok := records.Records[key]
	if !ok {
		s.cfg.Report(Event{Outcome: Refused, Check: &check, Detail: fmt.Sprintf("not_found: no record for %s %s", records.By, key)})
		return nil, map[string]string{"code": "not_found"}, nil
	}
	s.cfg.Report(Event{Outcome: Facts, Check: &check, Detail: records.By + " " + key, Record: record})
	// As it is written: the bytes of the file, never a float.
	return record, nil, nil
}

// Records are one action's part of the facts file: the payload field that
// picks a record, and the records by that field's value.
type Records struct {
	By      string                     `json:"by"`
	Records map[string]json.RawMessage `json:"records"`
}

// File is the facts file: records per action key.
type File map[string]Records

var dotted = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$`)

// Read reads and checks the facts file. A file that cannot be read whole,
// such as one read half way through a save, is an error, never part of a
// file.
func Read(path string) (File, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // the person running the stand-in names the file
	if err != nil {
		return nil, fmt.Errorf("the facts file: %w", err)
	}
	var file File
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return nil, fmt.Errorf("the facts file %s is not what the stand-in reads: %w. It is {\"<action key>\": {\"by\": \"<payload field>\", \"records\": {\"<value>\": {<facts>}}}}", path, err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("the facts file %s has something after its end", path)
	}
	// A map keeps the last of two equal keys and says nothing: an action
	// or a record written twice would be answered as one of the two.
	if key, twice := repeatedKey(raw); twice {
		return nil, fmt.Errorf("the facts file %s has %q twice in one object: which of the two is meant?", path, key)
	}
	for action, records := range file {
		if !dotted.MatchString(records.By) {
			return nil, fmt.Errorf("the facts file %s: %s needs \"by\", the payload field that picks a record, such as order_id or order.id", path, action)
		}
		for key, record := range records.Records {
			if trimmed := bytes.TrimSpace(record); len(trimmed) == 0 || trimmed[0] != '{' {
				return nil, fmt.Errorf("the facts file %s: the record %s of %s is not an object of facts", path, key, action)
			}
		}
	}
	return file, nil
}

// repeatedKey finds a key written twice in one object, anywhere in JSON
// that has already been read as valid.
func repeatedKey(raw []byte) (string, bool) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	// One set of keys per object that is open; nil for an array.
	var open []map[string]bool
	// Whether the next string in the innermost object is a key.
	var key []bool
	for {
		token, err := decoder.Token()
		if err != nil {
			return "", false
		}
		inObject := len(open) > 0 && open[len(open)-1] != nil
		switch t := token.(type) {
		case json.Delim:
			switch t {
			case '{':
				open, key = append(open, map[string]bool{}), append(key, true)
				continue
			case '[':
				open, key = append(open, nil), append(key, false)
				continue
			default:
				open, key = open[:len(open)-1], key[:len(key)-1]
			}
		case string:
			if inObject && key[len(key)-1] {
				if open[len(open)-1][t] {
					return t, true
				}
				open[len(open)-1][t] = true
				key[len(key)-1] = false
				continue
			}
		}
		// A value ended: the next string of the object it is in is a key.
		if len(open) > 0 && open[len(open)-1] != nil {
			key[len(key)-1] = true
		}
	}
}

// Actions lists the action keys the file has records for, sorted.
func (f File) Actions() []string {
	keys := make([]string, 0, len(f))
	for key := range f {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// locate reads the value at a dotted path of the payload, as a record's
// key: a string as it is, a number as it is written. Anything else, an
// object or an array among them, names no record.
func locate(payload json.RawMessage, path string) (string, bool) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var current any
	if err := decoder.Decode(&current); err != nil {
		return "", false
	}
	for _, name := range strings.Split(path, ".") {
		object, ok := current.(map[string]any)
		if !ok {
			return "", false
		}
		if current, ok = object[name]; !ok {
			return "", false
		}
	}
	switch value := current.(type) {
	case string:
		return value, value != ""
	case json.Number:
		return value.String(), true
	}
	return "", false
}
