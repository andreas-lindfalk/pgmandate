package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.yaml.in/yaml/v3"

	"github.com/andreas-lindfalk/pgmandate"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/agents"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
)

// run is one apply: the kernel, the database's clock, and the agents by
// name as they are registered along the way.
type run struct {
	k      *pgmandate.Kernel
	agents map[string]uuid.UUID
	// by is the email of the person applying, for the commands it says to
	// run next.
	by string
}

// clock is the database's time, which a grant counts its days from.
func (r *run) clock(ctx context.Context) (time.Time, error) {
	var now time.Time
	err := r.k.Pool().QueryRow(ctx, `SELECT now()`).Scan(&now)
	return now, err
}

// Result is what an apply did.
type Result struct {
	// Done are the changes made, in the order they were made.
	Done []Change
	// Notes are what a person must do next: an audience to tell a
	// receiver, a token to issue.
	Notes []string
	// Failed is the change that stopped it, when one did.
	Failed *Change
}

// ErrProblems is returned for a plan that cannot be applied as written.
var ErrProblems = errors.New("the file cannot be applied as written")

// Apply makes a plan's changes as the person in ctx, each through the
// service a person uses, one transaction a call as by hand. The calls are
// made in the order of their steps (see stepRevoke), so that if one fails,
// whatever runs without a person is allowed by the tenant as it was or by
// the file, never by a mix neither has. A plan with problems is not applied
// at all. It returns what was done with the error that stopped it; the plan
// built again shows what is left. by is the applying person's email, for
// the commands it says to run next.
func Apply(ctx context.Context, k *pgmandate.Kernel, plan Plan, by string) (Result, error) {
	var result Result
	if len(plan.Problems) > 0 {
		return result, ErrProblems
	}
	if by == "" {
		by = "EMAIL"
	}
	r := &run{k: k, agents: map[string]uuid.UUID{}, by: by}
	all, err := k.Agents.List(ctx)
	if err != nil {
		return result, err
	}
	names := map[string]int{}
	for _, a := range all {
		if a.RevokedAt == nil {
			names[a.Name]++
			r.agents[a.Name] = a.Id
		}
	}
	for name, n := range names {
		if n > 1 {
			// Never resolved by guessing: a mandate that names it stops.
			delete(r.agents, name)
		}
	}
	type call struct {
		part
		change int
		last   bool
	}
	var calls []call
	for i, change := range plan.Changes {
		for _, p := range change.parts {
			calls = append(calls, call{part: p, change: i})
		}
	}
	sort.SliceStable(calls, func(i, j int) bool { return calls[i].step < calls[j].step })
	// A change is done with the last of its calls, in the order they run.
	ends := map[int]int{}
	for at, c := range calls {
		ends[c.change] = at
	}
	for _, at := range ends {
		calls[at].last = true
	}
	for _, c := range calls {
		change := plan.Changes[c.change]
		notes, err := c.do(ctx, r)
		result.Notes = append(result.Notes, notes...)
		if err != nil {
			result.Failed = &change
			return result, fmt.Errorf("%s %s: %w", change.Kind, change.Name, err)
		}
		if c.last {
			result.Done = append(result.Done, change)
		}
	}
	return result, nil
}

// ErrBusy is returned when another apply holds the tenant.
var ErrBusy = errors.New("another apply is running for this tenant: let it finish, then plan again")

// Lock takes the tenant for one apply, from the plan it applies to its
// last call, so that two applies of one file, such as two pipelines after
// two merges, cannot both read "not granted yet" and each grant the same
// mandate. It is a lock of the database session, held on one connection:
// release gives both back, within the context it is given. A second apply
// is refused, not queued, since its plan would be of a tenant that is
// changing.
func Lock(ctx context.Context, k *pgmandate.Kernel, tenantId uuid.UUID) (release func(context.Context), err error) {
	conn, err := k.Pool().Acquire(ctx)
	if err != nil {
		return nil, err
	}
	const key = `hashtextextended('pgmandate.apply:' || $1::text, 0)`
	var taken bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(`+key+`)`, tenantId).Scan(&taken); err != nil {
		conn.Release()
		return nil, err
	}
	if !taken {
		conn.Release()
		return nil, ErrBusy
	}
	return func(ctx context.Context) {
		var freed bool
		err := conn.QueryRow(ctx, `SELECT pg_advisory_unlock(`+key+`)`, tenantId).Scan(&freed)
		if err != nil || !freed {
			// The session may still hold the lock. Handed back to the pool
			// so, the connection would refuse every later apply of the
			// tenant; closed, its session ends and the lock with it.
			closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			_ = conn.Conn().Close(closing)
			cancel()
		}
		conn.Release()
	}, nil
}

// Describe is the tenant's setup as a file: what a plan of it against the
// same tenant finds nothing to change in. Mandates a file cannot name, one
// of a revoked agent among them, are returned apart: applying the file
// revokes them, since it does not have them. So is a mandate with an "at
// most" whose window a file cannot write.
func Describe(ctx context.Context, k *pgmandate.Kernel) (File, []string, error) {
	have, err := read(ctx, k)
	if err != nil {
		return File{}, nil, err
	}
	file := File{Version: Version}
	for _, key := range sortedKeys(have.actions) {
		a, err := actionOf(have.actions[key])
		if err != nil {
			return File{}, nil, err
		}
		file.Actions = append(file.Actions, a)
	}
	for _, name := range sortedKeys(have.agents) {
		live := have.agents[name]
		if len(live) > 1 {
			return File{}, nil, fmt.Errorf("the tenant has %d agents named %s that are not revoked: a file knows an agent by its name, so revoke all but one first", len(live), name)
		}
		a := live[0]
		file.Agents = append(file.Agents, Agent{
			Name: a.Name, Mode: a.Mode, OnlyProposes: a.Mode == agents.ModeDryRun && a.OnlyProposes, Department: a.Department,
			Limits: &Limits{PerMinute: a.MaxPerMinute, PerHour: a.MaxPerHour},
		})
	}
	var unnamed []string
	var written []terms
	for _, h := range have.mandates {
		// A second mandate with the very same terms cannot be in a file
		// either: twice, it would be read as a mistake. Applying the file
		// keeps one and revokes the other.
		same := func(t terms) bool { return t.equal(h.terms) }
		odd := func(a mandates.AtMost) bool { return !writable(a) }
		if !h.matchable || slices.ContainsFunc(h.terms.AtMost, odd) || slices.ContainsFunc(written, same) {
			unnamed = append(unnamed, capital(h.terms.sentence()))
			continue
		}
		written = append(written, h.terms)
		t := h.terms
		m := Mandate{
			Agent: t.Agent, Actions: t.Actions, MaxRisk: t.MaxRisk, Budget: t.Budget, Condition: t.Condition, Policy: t.Policy,
			Department: t.Department, Until: t.Until, AtMost: atMostOf(t.AtMost),
		}
		for _, e := range h.examples {
			example, err := exampleOf(e, t.Actions)
			if err != nil {
				return File{}, nil, fmt.Errorf("mandate %s: %w", t.Policy, err)
			}
			m.Examples = append(m.Examples, example)
		}
		file.Mandates = append(file.Mandates, m)
	}
	// A steady order: by agent, then policy reference, then what it covers.
	sort.SliceStable(file.Mandates, func(i, j int) bool {
		a, b := file.Mandates[i], file.Mandates[j]
		if a.Agent != b.Agent {
			return a.Agent < b.Agent
		}
		if a.Policy != b.Policy {
			return a.Policy < b.Policy
		}
		return strings.Join(a.Actions, ",") < strings.Join(b.Actions, ",")
	})
	return file, unnamed, nil
}

// actionOf is a stored action as a file writes it, with what Define fills
// in by itself left out.
func actionOf(a actions.Action) (Action, error) {
	out := Action{
		Key: a.Key, Description: a.Description, Risk: a.Risk, WithoutAPerson: a.MayExecute, Connector: a.ConnectorKind, Url: a.ConnectorUrl,
		Department: a.Department, KeyField: a.KeyField,
	}
	if a.PerKey != nil {
		if !writable(*a.PerKey) {
			return Action{}, fmt.Errorf("action %s: its cap per key has a window of %s, and a file writes a window in whole minutes, hours or days: define it with such a window first",
				a.Key, mandates.FormatWindow(a.PerKey.Window()))
		}
		out.PerKey = &PerKey{AtMost: a.PerKey.Count, Window: Window(a.PerKey.Window())}
	}
	if a.WaitLimit != actions.DefaultWaitLimit {
		out.Wait = Duration(a.WaitLimit)
	}
	if a.DeliverWithin != actions.DefaultDeliverWithin {
		out.DeliverWithin = Duration(a.DeliverWithin)
	}
	var err error
	if out.Schema.Value, err = yamlOf(a.Schema); err != nil {
		return Action{}, fmt.Errorf("action %s: its schema: %w", a.Key, err)
	}
	for _, f := range a.Fields {
		out.Fields = append(out.Fields, Field{Path: f.Path, Label: f.Label, Link: f.Link})
	}
	if len(a.FactsSchema) == 0 {
		return out, nil
	}
	facts := &Facts{CheckUrl: a.CheckUrl, Keys: publicKeys(a.FactKeys), Only: a.FactsOnly, ClaimFields: a.ClaimFields, FromRecord: a.FactsFromRecord}
	if facts.Schema.Value, err = yamlOf(a.FactsSchema); err != nil {
		return Action{}, fmt.Errorf("action %s: its facts schema: %w", a.Key, err)
	}
	for _, p := range a.FactPairs {
		facts.Pairs = append(facts.Pairs, Pair{Claim: p.Claim, Fact: p.Fact})
	}
	if a.FactsValidFor != actions.DefaultFactsValidFor {
		facts.ValidFor = Duration(a.FactsValidFor)
	}
	if a.CheckWithin != min(actions.DefaultCheckWithin, a.FactsValidFor) {
		facts.CheckWithin = Duration(a.CheckWithin)
	}
	out.Facts = facts
	return out, nil
}

// writable says whether a file can write a window: the services take one
// in whole seconds, and a file says whole minutes, hours or days. One of
// odd seconds would be written as a window the file itself does not read.
func writable(a mandates.AtMost) bool {
	return a.Window() >= time.Minute && a.Window()%time.Minute == 0
}

// atMostOf are a mandate's "at most" as a file writes them.
func atMostOf(list []mandates.AtMost) []AtMost {
	if len(list) == 0 {
		return nil
	}
	out := make([]AtMost, 0, len(list))
	for _, a := range list {
		out = append(out, AtMost{Count: a.Count, Window: Window(a.Window())})
	}
	return out
}

// yamlOf reads JSON into values YAML writes as a person would: a number as
// its digits, never as a quoted string or with an exponent it did not have.
func yamlOf(raw json.RawMessage) (any, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return plainNumbers(value), nil
}

func plainNumbers(value any) any {
	switch v := value.(type) {
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n
		}
		// Past 64 bits, or a fraction: as it is written, digit for digit.
		return &yaml.Node{Kind: yaml.ScalarNode, Value: v.String()}
	case map[string]any:
		for key, inner := range v {
			v[key] = plainNumbers(inner)
		}
	case []any:
		for i, inner := range v {
			v[i] = plainNumbers(inner)
		}
	}
	return value
}

// Marshal writes a file as YAML.
func (f File) Marshal() ([]byte, error) {
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(f); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
