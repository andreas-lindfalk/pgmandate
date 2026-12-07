package api

import (
	"cmp"
	"context"
	"slices"

	"github.com/google/uuid"

	pgmandate "github.com/andreas-lindfalk/pgmandate"
	mandatev1 "github.com/andreas-lindfalk/pgmandate/gen/go/mandate/v1"
	"github.com/andreas-lindfalk/pgmandate/gen/go/mandate/v1/mandatev1connect"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

type mandateHandler struct{ *Handler }

var _ mandatev1connect.MandateServiceHandler = (*mandateHandler)(nil)

// toMandate is a mandate with what it has allowed: spent this month, and
// within each of its "at most" windows now, in their order.
func toMandate(m mandates.Mandate, spent int64, within []int64) *mandatev1.Mandate {
	return &mandatev1.Mandate{
		Id: m.Id.String(), AgentId: idText(m.AgentId), Actions: m.Actions, MaxRisk: m.MaxRisk, BudgetCount: m.BudgetCount, SpentCount: spent,
		PolicyRef: m.PolicyRef, Department: m.Department, GrantedBy: idText(m.GrantedBy), ValidFrom: ts(m.ValidFrom), ValidUntil: ts(m.ValidUntil),
		RevokedAt: tsPtr(m.RevokedAt), RevokedBy: idText(m.RevokedBy), Condition: m.Condition,
		AtMost: toAtMosts(m.AtMost), SpentWithin: within,
	}
}

func (h *mandateHandler) ListMandates(ctx context.Context, req *mandatev1.ListMandatesRequest) (*mandatev1.ListMandatesResponse, error) {
	list, err := h.kernel.Mandates.List(ctx, req.GetIncludeEnded())
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	ids := make([]uuid.UUID, 0, len(list))
	for _, m := range list {
		ids = append(ids, m.Id)
	}
	spent, err := h.kernel.Mandates.SpentFor(ctx, ids)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	within, err := h.kernel.Mandates.WithinFor(ctx, ids)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	resp := &mandatev1.ListMandatesResponse{}
	for _, m := range list {
		resp.Mandates = append(resp.Mandates, toMandate(m, spent[m.Id], within[m.Id]))
	}
	return resp, nil
}

func (h *mandateHandler) GetMandate(ctx context.Context, req *mandatev1.GetMandateRequest) (*mandatev1.GetMandateResponse, error) {
	id, err := parseId(req.GetId(), "mandate id")
	if err != nil {
		return nil, err
	}
	m, err := h.kernel.Mandates.Get(ctx, id)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	ids := []uuid.UUID{m.Id}
	spent, err := h.kernel.Mandates.SpentFor(ctx, ids)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	within, err := h.kernel.Mandates.WithinFor(ctx, ids)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	return &mandatev1.GetMandateResponse{Mandate: toMandate(m, spent[m.Id], within[m.Id])}, nil
}

func (h *mandateHandler) GrantMandate(ctx context.Context, req *mandatev1.GrantMandateRequest) (*mandatev1.GrantMandateResponse, error) {
	input := mandates.Input{
		Actions: req.GetActions(), MaxRisk: req.GetMaxRisk(), BudgetCount: req.GetBudgetCount(), PolicyRef: req.GetPolicyRef(),
		Days: int(req.GetDays()), Department: req.GetDepartment(), Condition: req.GetCondition(),
		AtMost: fromAtMosts(req.GetAtMost()),
	}
	if req.GetAgentId() != "" {
		id, err := parseId(req.GetAgentId(), "agent id")
		if err != nil {
			return nil, err
		}
		input.AgentId = &id
	}
	if req.GetReplaces() != "" {
		id, err := parseId(req.GetReplaces(), "replaced mandate id")
		if err != nil {
			return nil, err
		}
		input.Replaces = &id
	}
	m, notes, err := h.kernel.GrantChecked(ctx, input, req.GetAnyway())
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	// A mandate just granted has allowed nothing: none this month, and none
	// within any of its windows.
	return &mandatev1.GrantMandateResponse{Mandate: toMandate(m, 0, make([]int64, len(m.AtMost))), Notes: notes}, nil
}

func (h *mandateHandler) RevokeMandate(ctx context.Context, req *mandatev1.RevokeMandateRequest) (*mandatev1.RevokeMandateResponse, error) {
	id, err := parseId(req.GetId(), "mandate id")
	if err != nil {
		return nil, err
	}
	if err := h.kernel.Mandates.Revoke(ctx, id); err != nil {
		return nil, fault.ToConnect(err)
	}
	return &mandatev1.RevokeMandateResponse{}, nil
}

func (h *mandateHandler) TryMandate(ctx context.Context, req *mandatev1.TryMandateRequest) (*mandatev1.TryMandateResponse, error) {
	draft := mandates.Draft{
		Actions: req.GetActions(), MaxRisk: req.GetMaxRisk(), BudgetCount: req.GetBudgetCount(), Condition: req.GetCondition(),
		AtMost: fromAtMosts(req.GetAtMost()),
	}
	if req.GetAgentId() != "" {
		id, err := parseId(req.GetAgentId(), "agent id")
		if err != nil {
			return nil, err
		}
		draft.AgentId = &id
	}
	window := pgmandate.TryWindow{EveryAttempt: req.GetEveryAttempt()}
	if req.Since != nil {
		if !req.GetSince().IsValid() {
			return nil, fault.ToConnect(fault.New(fault.InvalidArgument, "since is not a valid time"))
		}
		since := req.GetSince().AsTime()
		window.Since = &since
	}
	if req.Until != nil {
		if !req.GetUntil().IsValid() {
			return nil, fault.ToConnect(fault.New(fault.InvalidArgument, "until is not a valid time"))
		}
		until := req.GetUntil().AsTime()
		window.Until = &until
	}
	result, err := h.kernel.TryMandate(ctx, draft, window)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	return &mandatev1.TryMandateResponse{
		Judged: result.Judged, Allowed: result.Allowed, Left: result.Left,
		LeftByReason:     toTryReasons(result.LeftByReason),
		AllowedByVerdict: toTryCounts(result.AllowedByVerdict),
		LeftByVerdict:    toTryCounts(result.LeftByVerdict),
		ObjectedCount:    result.Objected.Total, Objected: toTried(result.Objected.Proposals),
		PassedCount: result.Passed.Total, PassedByReason: toTryReasons(result.PassedByReason), Passed: toTried(result.Passed.Proposals),
		Missed: result.Missed, WithoutFacts: result.WithoutFacts, FactsKeyRemoved: result.FactsKeyRemoved,
		AsOfJudged: result.AsOfJudged, AsOfAllowed: result.AsOfAllowed, ReplicaJudged: result.ReplicaJudged, ReplicaAllowed: result.ReplicaAllowed,
		Windowed: result.Windowed, EarlierAttempts: result.EarlierAttempts, EarlierObjected: result.EarlierObjected,
		EarlierMissed: result.EarlierMissed,
		Terms:         toTryTerms(result.Terms), ConditionWhole: result.ConditionWhole,
		NoActions: &mandatev1.TryNoActions{
			Records: result.NoActions.Records, Considered: result.NoActions.Considered,
			Agreed: result.NoActions.Agreed, Rejected: result.NoActions.Rejected,
		},
	}, nil
}

func toTryTerms(terms []proposals.TryTerm) []*mandatev1.TryTerm {
	out := make([]*mandatev1.TryTerm, 0, len(terms))
	for _, t := range terms {
		out = append(out, &mandatev1.TryTerm{Text: t.Text, Failed: t.Failed, Alone: t.Alone, Unknown: t.Unknown, Approved: t.Approved})
	}
	return out
}

// toTryReasons orders the counts by size, then by reason, so the answer
// reads the same every time.
func toTryReasons(counts map[string]int64) []*mandatev1.TryReason {
	out := make([]*mandatev1.TryReason, 0, len(counts))
	for reason, count := range counts {
		text := proposals.ReasonOf(reason).Person
		if reason == mandates.SkipRiskAbove {
			// A count holds proposals of every risk: high ones among them
			// wait whatever the mandate.
			text = "Its risk was above what the mandate allows, or high, which a person always decides."
		}
		out = append(out, &mandatev1.TryReason{Reason: reason, Count: count, Text: text})
	}
	slices.SortFunc(out, func(a, b *mandatev1.TryReason) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Reason, b.Reason))
	})
	return out
}

func toTryCounts(c proposals.TryCounts) *mandatev1.TryCounts {
	return &mandatev1.TryCounts{Approve: c.Approve, Edit: c.Edit, Reject: c.Reject, None: c.None}
}

func toTried(list []proposals.TriedProposal) []*mandatev1.TriedProposal {
	out := make([]*mandatev1.TriedProposal, 0, len(list))
	for _, p := range list {
		out = append(out, &mandatev1.TriedProposal{
			Id: p.Id.String(), AgentId: p.AgentId.String(), Action: p.Action, CaseRef: p.CaseRef, Title: p.Title, Risk: p.Risk, Status: p.Status,
			DryRun: p.DryRun, ProposedAt: ts(p.ProposedAt), Allowed: p.Allowed, Reason: p.Reason,
			Verdict: p.Verdict, VerdictReason: p.VerdictReason, EditAllowed: p.EditAllowed,
		})
		if p.Reason != "" {
			out[len(out)-1].ReasonText = proposals.ReasonFor(p.Reason, p.Risk).Person
		}
	}
	return out
}

func (h *mandateHandler) CheckCondition(ctx context.Context, req *mandatev1.CheckConditionRequest) (*mandatev1.CheckConditionResponse, error) {
	problem, err := h.kernel.CheckCondition(ctx, req.GetActions(), req.GetCondition())
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	return &mandatev1.CheckConditionResponse{Problem: problem}, nil
}
