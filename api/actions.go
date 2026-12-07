package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"time"

	mandatev1 "github.com/andreas-lindfalk/pgmandate/gen/go/mandate/v1"
	"github.com/andreas-lindfalk/pgmandate/gen/go/mandate/v1/mandatev1connect"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

type actionHandler struct{ *Handler }

var _ mandatev1connect.ActionServiceHandler = (*actionHandler)(nil)

func toAction(e actions.Action) *mandatev1.Action {
	out := &mandatev1.Action{
		Id: e.Id.String(), Key: e.Key, Description: e.Description, Risk: e.Risk, MayExecute: e.MayExecute,
		WaitSeconds: int64(e.WaitLimit / time.Second), DeliverSeconds: int64(e.DeliverWithin / time.Second),
		SchemaJson: jsonText(e.Schema), Connector: e.ConnectorKind, ConnectorUrl: e.ConnectorUrl, Audience: e.ConnectorAudience,
		Department: e.Department, CreatedAt: ts(e.CreatedAt), UpdatedAt: ts(e.UpdatedAt), RemovedAt: tsPtr(e.RemovedAt),
		Fields: toFields(e.Fields), FactsSchemaJson: jsonText(e.FactsSchema), CheckUrl: e.CheckUrl, CheckAudience: e.CheckAudience,
		FactKeys: toFactKeys(e.FactKeys), FactPairs: toFactPairs(e.FactPairs),
		FactsValidSeconds: int64(e.FactsValidFor / time.Second), CheckWithinSeconds: int64(e.CheckWithin / time.Second),
		FactsOnly: e.FactsOnly, ClaimFields: e.ClaimFields, FactsFromRecord: e.FactsFromRecord,
		KeyField: e.KeyField, KeyNotes: e.KeyNotes(),
	}
	if e.PerKey != nil {
		out.PerKey = toAtMost(*e.PerKey)
	}
	return out
}

func toAtMost(a mandates.AtMost) *mandatev1.AtMost {
	return &mandatev1.AtMost{Count: a.Count, WindowSeconds: a.WindowSeconds}
}

func toAtMosts(list []mandates.AtMost) []*mandatev1.AtMost {
	out := make([]*mandatev1.AtMost, 0, len(list))
	for _, a := range list {
		out = append(out, toAtMost(a))
	}
	return out
}

// fromAtMosts reads a request's "at most" as they came: the service holds
// them to their number and bounds, and refuses with its own message.
func fromAtMosts(list []*mandatev1.AtMost) []mandates.AtMost {
	if len(list) == 0 {
		return nil
	}
	out := make([]mandates.AtMost, 0, len(list))
	for _, a := range list {
		out = append(out, mandates.AtMost{Count: a.GetCount(), WindowSeconds: a.GetWindowSeconds()})
	}
	return out
}

func toFactKeys(keys []actions.FactKey) []*mandatev1.FactKey {
	out := make([]*mandatev1.FactKey, 0, len(keys))
	for _, k := range keys {
		out = append(out, &mandatev1.FactKey{Kid: k.Kid, Public: k.Public})
	}
	return out
}

func toFactPairs(pairs []mandates.Pair) []*mandatev1.FactPair {
	out := make([]*mandatev1.FactPair, 0, len(pairs))
	for _, p := range pairs {
		out = append(out, &mandatev1.FactPair{Claim: p.Claim, Fact: p.Fact})
	}
	return out
}

func toFields(fields []actions.Field) []*mandatev1.Field {
	out := make([]*mandatev1.Field, 0, len(fields))
	for _, f := range fields {
		out = append(out, &mandatev1.Field{Path: f.Path, Label: f.Label, Link: f.Link})
	}
	return out
}

// ListActions lists the tenant's definitions and, after them, the builtin
// actions of an embedded host the tenant has not defined. A removed
// definition hides its builtin, as it does for proposing, even when the
// request leaves removed definitions out.
func (h *actionHandler) ListActions(ctx context.Context, req *mandatev1.ListActionsRequest) (*mandatev1.ListActionsResponse, error) {
	defined, err := h.kernel.Actions.List(ctx, true)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	// What an agent may propose, as list_actions answers it.
	listed, err := h.kernel.ListActions(ctx)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	proposable := map[string]bool{}
	for _, a := range listed {
		proposable[a.Key] = true
	}
	resp := &mandatev1.ListActionsResponse{}
	seen := map[string]bool{}
	for _, e := range defined {
		seen[e.Key] = true
		if e.RemovedAt != nil && !req.GetIncludeRemoved() {
			continue
		}
		view := toAction(e)
		view.Proposable = proposable[e.Key]
		resp.Actions = append(resp.Actions, view)
	}
	for _, code := range h.kernel.Builtin() {
		if seen[code.Key] {
			continue
		}
		resp.Actions = append(resp.Actions, &mandatev1.Action{
			Key: code.Key, Description: code.Description, Risk: code.Risk, MayExecute: code.MayExecute,
			WaitSeconds: int64(actions.DefaultWaitLimit / time.Second),
			SchemaJson:  jsonText(code.Schema), Connector: actions.ConnectorBuiltin, BuiltinOnly: true, Proposable: proposable[code.Key],
		})
	}
	return resp, nil
}

func (h *actionHandler) DefineAction(ctx context.Context, req *mandatev1.DefineActionRequest) (*mandatev1.DefineActionResponse, error) {
	input := actions.Input{
		Key: req.GetKey(), Description: req.GetDescription(), Risk: req.GetRisk(), MayExecute: req.GetMayExecute(),
		WaitLimit: seconds(req.GetWaitSeconds()), DeliverWithin: seconds(req.GetDeliverSeconds()),
		Connector: req.GetConnector(), Url: req.GetConnectorUrl(), Department: req.GetDepartment(),
		CheckUrl: req.GetCheckUrl(), FactKeys: req.GetFactKeys(),
		FactsOnly: req.GetFactsOnly(), ClaimFields: req.GetClaimFields(), FactsFromRecord: req.GetFactsFromRecord(),
		FactsValidFor: seconds(req.GetFactsValidSeconds()), CheckWithin: seconds(req.GetCheckWithinSeconds()),
		KeyField: req.GetKeyField(),
	}
	if perKey := req.GetPerKey(); perKey != nil {
		input.PerKey = &mandates.AtMost{Count: perKey.GetCount(), WindowSeconds: perKey.GetWindowSeconds()}
	}
	if req.GetFactsSchemaJson() != "" {
		input.FactsSchema = json.RawMessage(req.GetFactsSchemaJson())
	}
	for _, p := range req.GetFactPairs() {
		input.FactPairs = append(input.FactPairs, mandates.Pair{Claim: p.GetClaim(), Fact: p.GetFact()})
	}
	for _, f := range req.GetFields() {
		input.Fields = append(input.Fields, actions.Field{Path: f.GetPath(), Label: f.GetLabel(), Link: f.GetLink()})
	}
	if req.GetSchemaJson() != "" {
		input.Schema = json.RawMessage(req.GetSchemaJson())
	}
	// The action as it was, for what the change means beyond itself. Read
	// before the definition and outside its transaction: a note informs,
	// and two owners defining one action at once may each read the other's
	// change as the one before.
	before, err := h.kernel.Actions.Get(ctx, input.Key)
	had := err == nil
	if err != nil && fault.CodeOf(err) != fault.NotFound {
		return nil, fault.ToConnect(err)
	}
	e, err := h.kernel.Actions.Define(ctx, input)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	resp := &mandatev1.DefineActionResponse{Action: toAction(e)}
	if had {
		resp.Notes = actions.KeyChangeNotes(before, e)
	}
	// A definition that made the action stricter is made, and says which
	// mandates now carry an example that no longer holds.
	// The definition is made: a read that fails after it is logged, not
	// returned as a failure of the definition.
	notHolding, err := h.kernel.ExamplesNoLongerHolding(ctx, e.Key)
	if err != nil {
		slog.WarnContext(ctx, "the examples over an action just defined could not be judged", "action", e.Key, "err", err)
	}
	resp.Notes = append(resp.Notes, notHolding...)
	return resp, nil
}

// seconds converts a request's seconds to a duration that saturates
// instead of wrapping around: a count too large for a Duration would
// otherwise wrap to any value, 0 (the default) among them, and pass
// Define's range check. Saturated, it is out of range, and Define refuses
// it with its own message.
func seconds(n int64) time.Duration {
	const most = int64(math.MaxInt64 / time.Second)
	switch {
	case n > most:
		return math.MaxInt64
	case n < -most:
		return math.MinInt64
	}
	return time.Duration(n) * time.Second
}

func (h *actionHandler) RemoveAction(ctx context.Context, req *mandatev1.RemoveActionRequest) (*mandatev1.RemoveActionResponse, error) {
	if err := h.kernel.Actions.Remove(ctx, req.GetKey()); err != nil {
		return nil, fault.ToConnect(err)
	}
	return &mandatev1.RemoveActionResponse{}, nil
}
