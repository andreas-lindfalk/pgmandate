package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"

	"github.com/google/uuid"

	"github.com/andreas-lindfalk/pgmandate"
	mandatev1 "github.com/andreas-lindfalk/pgmandate/gen/go/mandate/v1"
	"github.com/andreas-lindfalk/pgmandate/gen/go/mandate/v1/mandatev1connect"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/deliveries"
	"github.com/andreas-lindfalk/pgmandate/modules/facts"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

type proposalHandler struct{ *Handler }

var _ mandatev1connect.ProposalServiceHandler = (*proposalHandler)(nil)

func toBasis(b *proposals.ExecutionBasis) *mandatev1.ExecutionBasis {
	if b == nil {
		return nil
	}
	out := &mandatev1.ExecutionBasis{MandateId: b.MandateId.String(), PolicyRef: b.PolicyRef, MaxRisk: b.MaxRisk, Condition: b.Condition}
	for _, budget := range b.Budgets {
		out.Budgets = append(out.Budgets, &mandatev1.Budget{Kind: budget.Kind, Limit: budget.Limit, Spent: budget.Spent, WindowSeconds: budget.WindowSeconds})
	}
	if k := b.PerKey; k != nil {
		out.PerKey = &mandatev1.PerKeyBasis{Field: k.Field, Limit: k.Limit, WindowSeconds: k.WindowSeconds, Spent: k.Spent}
	}
	if f := b.Facts; f != nil {
		out.Facts = &mandatev1.BasisFacts{AttestationId: f.AttestationId.String(), Sha256: f.Sha256, KeyId: f.KeyId, CheckedAt: ts(f.CheckedAt), Source: f.Source, AsOf: tsPtr(f.AsOf)}
	}
	return out
}

// toFacts is a proposal's facts as a reviewer sees them: its newest
// completed check of all the checks made (newest first), with the pairs
// that disagree and whether the facts are stale or signed by a key since
// removed, under the action as it is now, by the database's clock;
// checking while none completed and one may still be under way.
func toFacts(checks []facts.Check, p proposals.Proposal, spec *proposals.FactsSpec, now time.Time) *mandatev1.Facts {
	out := &mandatev1.Facts{Outcome: "checking", Checks: int32(min(len(checks), math.MaxInt32))} //nolint:gosec // bounded
	for _, c := range checks {
		if !c.Completed() {
			continue
		}
		out.Outcome, out.Failure, out.RefusalJson, out.ValuesJson = c.Outcome, c.Failure, jsonText(c.Refusal), jsonText(c.Facts)
		out.Sha256, out.KeyId, out.Source, out.CheckedAt, out.AsOf = c.FactsSha256, c.KeyId, c.Source, tsPtr(c.CheckedAt), tsPtr(c.AsOf)
		if c.Failure != "" {
			out.FailureText = facts.Describe(c.Failure)
		}
		if c.Attested() && spec != nil {
			out.Stale = c.AsOf == nil && !now.Before(c.FreshUntil(spec.ValidFor))
			out.KeyRemoved = !slices.Contains(spec.KeyIds, c.KeyId)
			out.Disagreeing = toFactPairs(mandates.Disagreeing(spec.Pairs, p.ProposedPayload, c.Facts))
		}
		break
	}
	var within time.Duration
	if spec != nil && spec.CheckUrl != "" {
		within = spec.CheckWithin
	}
	if out.Outcome == "checking" && (p.Status != proposals.StatusPending || !now.Before(pgmandate.CheckingUntil(p, within))) {
		// No check completed, and none is to come: decided meanwhile, or
		// the check's time is up.
		// Every check made failed in a way a retry may pass: the newest says
		// how.
		out.Outcome, out.Failure, out.FailureText = facts.OutcomeFailed, "", "no check was answered in time"
		if len(checks) > 0 {
			out.Failure, out.FailureText = checks[0].Failure, facts.Describe(checks[0].Failure)
		}
	}
	return out
}

// toKeyUse is what was carried out for a waiting proposal's key under its
// action's cap; nil where there is no cap, or no key to count by.
func toKeyUse(use *proposals.KeyUse) *mandatev1.PerKeyUse {
	if use == nil {
		return nil
	}
	return &mandatev1.PerKeyUse{
		Field: use.Field, KeyJson: string(use.Key), Cap: toAtMost(use.Cap), CarriedOut: use.CarriedOut, RoomAt: tsPtr(use.RoomAt),
	}
}

func toDelivery(d deliveries.Delivery) *mandatev1.Delivery {
	return &mandatev1.Delivery{
		Id: d.Id.String(), Status: d.Status, Attempts: int32(d.AttemptsStarted), AttemptsUnsent: int32(d.AttemptsUnsent), //nolint:gosec // small counts
		Url: d.Url, Audience: d.Audience, LastError: d.LastError, FinishedAt: tsPtr(d.FinishedAt), NotAfter: ts(d.NotAfter),
		ResultJson: jsonText(d.Result), MaxAttempts: deliveries.MaxAttempts,
		SendAgainBefore: ts(d.SendAgainBefore()), SettleAfter: ts(d.SettleAfter()), SettledBy: idText(d.SettledBy),
	}
}

func toVerdict(v proposals.Verdict) *mandatev1.Verdict {
	return &mandatev1.Verdict{Verdict: v.Verdict, Reason: v.Reason, Note: v.Note, DecidedBy: v.DecidedBy.String(), DecidedAt: ts(v.DecidedAt), PayloadJson: jsonText(v.Payload), ExpectedAction: v.ExpectedAction}
}

func toShown(shown []actions.Shown) []*mandatev1.ShownField {
	out := make([]*mandatev1.ShownField, 0, len(shown))
	for _, f := range shown {
		out = append(out, &mandatev1.ShownField{Path: f.Path, Label: f.Label, Value: f.Value, Link: f.Link})
	}
	return out
}

func toProposal(p proposals.Proposal, agentName, skipReason string, delivery *deliveries.Delivery) *mandatev1.Proposal {
	out := &mandatev1.Proposal{
		Id: p.Id.String(), AgentId: p.AgentId.String(), AgentName: agentName, RunId: p.RunId, Action: p.Action, Risk: p.ShownRisk(), Title: p.Title,
		PayloadJson: string(p.Payload), ExpiresAt: ts(p.ExpiresAt), Flags: p.Flags, Status: p.ShownStatus(), Edited: p.Edited, DecidedBy: idText(p.DecidedBy),
		DecidedAt: tsText(p.DecidedAt), DecisionNote: p.DecisionNote, CreatedAt: tsText(&p.CreatedAt), ExecutionBasis: toBasis(p.ExecutionBasis),
		SkipReason: skipReason, ProposedPayloadJson: string(p.ProposedPayload), Rationale: p.Rationale, DryRun: p.DryRun,
		Kind: p.Kind, NoActionReason: p.NoActionReason, AsOf: tsPtr(p.AsOf),
		KeyField: p.KeyField, KeyJson: string(p.KeyValue), CaseRef: p.CaseRef,
		Provenance: &mandatev1.Provenance{
			Client: p.Provenance.Client, ClientVersion: p.Provenance.ClientVersion, Model: p.Provenance.Model, AgentVersion: p.Provenance.AgentVersion,
		},
	}
	for _, e := range p.Evidence {
		out.Evidence = append(out.Evidence, &mandatev1.Evidence{Source: e.Source, Ref: e.Ref, Summary: e.Summary})
	}
	if p.Kind == proposals.KindNoAction {
		// It never expires: no deadline is shown.
		out.ExpiresAt = nil
	}
	if skipReason != "" {
		reason := proposals.ReasonFor(skipReason, p.ShownRisk())
		out.SkipFamily, out.SkipText = reason.Family, reason.Person
	}
	if delivery != nil {
		out.Delivery = toDelivery(*delivery)
	}
	return out
}

// enrich adds agent names, skip reasons, deliveries, verdicts and the
// action's fields to proposals, each in one read.
func (h *proposalHandler) enrich(ctx context.Context, list []proposals.Proposal) ([]*mandatev1.Proposal, error) {
	agentsList, err := h.kernel.Agents.List(ctx)
	if err != nil {
		return nil, err
	}
	names := map[uuid.UUID]string{}
	for _, a := range agentsList {
		names[a.Id] = a.Name
	}
	ids := make([]uuid.UUID, 0, len(list))
	for _, p := range list {
		ids = append(ids, p.Id)
	}
	delivered, err := h.kernel.Deliveries.ByProposals(ctx, ids)
	if err != nil {
		return nil, err
	}
	reasons, err := h.kernel.WaitReasons(ctx, list)
	if err != nil {
		return nil, err
	}
	verdicts, err := h.kernel.Proposals.VerdictsOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	// The fields as the actions define them now, removed ones included, so
	// an old proposal still reads.
	defined, err := h.kernel.Actions.List(ctx, true)
	if err != nil {
		return nil, err
	}
	fields := map[string][]actions.Field{}
	for _, a := range defined {
		fields[a.Key] = a.Fields
	}
	out := make([]*mandatev1.Proposal, 0, len(list))
	for _, p := range list {
		reason := reasons[p.Id]
		var d *deliveries.Delivery
		if found, ok := delivered[p.Id]; ok {
			d = &found
		}
		view := toProposal(p, names[p.AgentId], reason, d)
		view.Fields = toShown(actions.Show(fields[p.Action], p.Payload))
		if v, ok := verdicts[p.Id]; ok {
			view.Verdict = toVerdict(v)
		}
		out = append(out, view)
	}
	return out, nil
}

func (h *proposalHandler) ListProposals(ctx context.Context, req *mandatev1.ListProposalsRequest) (*mandatev1.ListProposalsResponse, error) {
	filter := proposals.Filter{Status: req.GetStatus(), OldestFirst: req.GetOldestFirst(), DryRun: req.DryRun, NoActions: req.GetNoActions(),
		Limit: int(req.GetLimit()), Action: req.GetAction(), Search: req.GetSearch(), Delivery: req.GetDelivery(), CaseRef: req.GetCaseRef()}
	if utf8.RuneCountInString(filter.Search) > maxSearch {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("a search is at most %d characters", maxSearch))
	}
	if req.GetAgentId() != "" {
		id, err := parseId(req.GetAgentId(), "agent id")
		if err != nil {
			return nil, err
		}
		filter.AgentId = &id
	}
	filter.Check = req.GetCheck()
	if req.GetDecidedBy() != "" {
		id, err := parseId(req.GetDecidedBy(), "decided by")
		if err != nil {
			return nil, err
		}
		filter.DecidedBy = &id
	}
	if req.GetMandateId() != "" {
		id, err := parseId(req.GetMandateId(), "mandate id")
		if err != nil {
			return nil, err
		}
		filter.MandateId = &id
	}
	if req.GetSince() != nil {
		filter.Since = new(req.GetSince().AsTime())
	}
	if req.GetPageToken() != "" {
		after, err := parsePageToken(req.GetPageToken())
		if err != nil {
			return nil, err
		}
		filter.After = &after
	}
	if req.GetFamily() != "" {
		return h.listByFamily(ctx, filter, req.GetFamily())
	}
	list, more, err := h.kernel.Proposals.Page(ctx, filter)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	out, err := h.enrich(ctx, list)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	resp := &mandatev1.ListProposalsResponse{Proposals: out}
	// Counted on the first page only: a list that refetches its pages
	// would count again for each, and a count reads every match.
	if filter.After == nil && !req.GetNoTotal() {
		if resp.Total, err = h.kernel.Proposals.CountBy(ctx, filter); err != nil {
			return nil, fault.ToConnect(err)
		}
	}
	if more {
		resp.NextPageToken = pageToken(proposals.CursorOf(list[len(list)-1]))
	}
	return resp, nil
}

// listByFamily lists the proposals waiting for reasons of one family. Why a
// proposal waits is worked out live, not stored, so it is worked out for at
// most 500 waiting, read in the order asked for (the 500 that have waited
// longest, for a queue worked oldest first), and the page is cut from those
// in memory.
func (h *proposalHandler) listByFamily(ctx context.Context, filter proposals.Filter, family string) (*mandatev1.ListProposalsResponse, error) {
	if !slices.Contains(proposals.Families, family) {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("a family is one of %s", strings.Join(proposals.Families, ", ")))
	}
	limit := filter.Limit
	if limit <= 0 || limit > proposals.MaxListLimit {
		limit = proposals.MaxListLimit
	}
	oldestFirst, after := filter.OldestFirst, filter.After
	filter.Status, filter.After, filter.Limit = proposals.StatusPending, nil, proposals.MaxListLimit
	waiting, err := h.kernel.Proposals.List(ctx, filter)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	reasons, err := h.kernel.WaitReasons(ctx, waiting)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	var kept []proposals.Proposal
	for _, p := range waiting {
		if r := reasons[p.Id]; r != "" && proposals.ReasonFor(r, p.ShownRisk()).Family == family {
			kept = append(kept, p)
		}
	}
	// The page goes on after the cursor's place in the order, whether or not
	// its proposal still waits for this family.
	start := 0
	if after != nil {
		start = len(kept)
		for i, p := range kept {
			if beyond(proposals.CursorOf(p), *after, oldestFirst) {
				start = i
				break
			}
		}
	}
	page := kept[start:]
	more := len(page) > limit
	if more {
		page = page[:limit]
	}
	out, err := h.enrich(ctx, page)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	resp := &mandatev1.ListProposalsResponse{Proposals: out}
	if after == nil {
		resp.Total = int64(len(kept))
	}
	if more {
		resp.NextPageToken = pageToken(proposals.CursorOf(page[len(page)-1]))
	}
	return resp, nil
}

// beyond says whether c comes after the cursor in the order a list is read:
// later for oldest first, earlier for newest first, by time and then id.
func beyond(c, cursor proposals.Cursor, oldestFirst bool) bool {
	order := c.CreatedAt.Compare(cursor.CreatedAt)
	if order == 0 {
		order = strings.Compare(c.Id.String(), cursor.Id.String())
	}
	if oldestFirst {
		return order > 0
	}
	return order < 0
}

// maxSearch is the longest search text ListProposals takes.
const maxSearch = 200

// pageToken is where a page of proposals ended, as a token the next request
// hands back. It is opaque to the caller.
func pageToken(c proposals.Cursor) string {
	return base64.RawURLEncoding.EncodeToString([]byte(c.CreatedAt.UTC().Format(time.RFC3339Nano) + " " + c.Id.String()))
}

func parsePageToken(token string) (proposals.Cursor, error) {
	invalid := connect.NewError(connect.CodeInvalidArgument, errors.New("invalid page token: pass next_page_token as it came"))
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return proposals.Cursor{}, invalid
	}
	at, id, ok := strings.Cut(string(raw), " ")
	if !ok {
		return proposals.Cursor{}, invalid
	}
	created, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return proposals.Cursor{}, invalid
	}
	parsed, err := uuid.Parse(id)
	if err != nil {
		return proposals.Cursor{}, invalid
	}
	return proposals.Cursor{CreatedAt: created, Id: parsed}, nil
}

func (h *proposalHandler) GetProposal(ctx context.Context, req *mandatev1.GetProposalRequest) (*mandatev1.GetProposalResponse, error) {
	id, err := parseId(req.GetId(), "proposal id")
	if err != nil {
		return nil, err
	}
	p, err := h.kernel.Proposals.Get(ctx, id)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	out, err := h.enrich(ctx, []proposals.Proposal{p})
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	history, err := h.kernel.Proposals.History(ctx, id)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	names, err := h.personNames(ctx)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	resp := &mandatev1.GetProposalResponse{Proposal: out[0]}
	if p.CaseRef != "" {
		if err := h.caseAttempts(ctx, p, resp); err != nil {
			return nil, fault.ToConnect(err)
		}
	}
	if p.Kind == proposals.KindAction {
		checks, err := h.kernel.Facts.History(ctx, id)
		if err != nil {
			return nil, fault.ToConnect(err)
		}
		action, found, err := h.kernel.Lookup(ctx, p.Action)
		if err != nil {
			return nil, fault.ToConnect(err)
		}
		var spec *proposals.FactsSpec
		if found {
			spec = action.Facts
		}
		if len(checks) > 0 || (spec != nil && spec.CheckUrl != "") {
			var now time.Time
			if err := h.kernel.Pool().QueryRow(ctx, `SELECT now()`).Scan(&now); err != nil {
				return nil, fault.ToConnect(err)
			}
			resp.Proposal.Facts = toFacts(checks, p, spec, now)
		}
	}
	if p.Status == proposals.StatusPending {
		action, found, err := h.kernel.Lookup(ctx, p.Action)
		if err != nil {
			return nil, fault.ToConnect(err)
		}
		if found {
			resp.Proposal.ApprovalRisk = proposals.RiskAtApproval(action, p)
			// What was carried out for its key, for the person who decides:
			// a person is not held to the cap, and sees what it counts.
			use, err := h.kernel.Proposals.KeyUse(ctx, action, p)
			if err != nil {
				return nil, fault.ToConnect(err)
			}
			resp.Proposal.PerKey = toKeyUse(use)
		}
		if mandates.Explained(resp.Proposal.SkipReason) {
			if resp.Proposal.UnmetConditions, err = h.kernel.UnmetOf(ctx, p, true); err != nil {
				return nil, fault.ToConnect(err)
			}
		}
	}
	for _, e := range history {
		resp.History = append(resp.History, toEvent(e, names))
	}
	return resp, nil
}

// caseAttempts adds to a proposal's page what its agent made for its case,
// and marks each that has a later attempt, the proposal itself included.
// Each attempt is a summary (attemptView), read with one query beside the
// attempts themselves: the page is read again every few seconds while it
// is open, and a case may have fifty attempts.
func (h *proposalHandler) caseAttempts(ctx context.Context, p proposals.Proposal, resp *mandatev1.GetProposalResponse) error {
	attempts, more, err := h.kernel.Proposals.Attempts(ctx, p.AgentId, p.CaseRef)
	if err != nil {
		return err
	}
	ids := make([]uuid.UUID, 0, len(attempts))
	for _, a := range attempts {
		ids = append(ids, a.Proposal.Id)
	}
	verdicts, err := h.kernel.Proposals.VerdictsOf(ctx, ids)
	if err != nil {
		return err
	}
	views := make([]*mandatev1.Proposal, 0, len(attempts))
	found := false
	for _, a := range attempts {
		view := attemptView(a.Proposal, resp.Proposal.GetAgentName())
		if v, ok := verdicts[a.Proposal.Id]; ok {
			view.Verdict = toVerdict(v)
			view.Verdict.PayloadJson = ""
		}
		view.EarlierAttempt = a.EarlierAttempt
		views = append(views, view)
		if a.Proposal.Id == p.Id {
			resp.Proposal.EarlierAttempt, found = a.EarlierAttempt, true
		}
	}
	if !found {
		// Older than the attempts read: there are later ones.
		earlier, err := h.kernel.Proposals.EarlierAttempts(ctx, []proposals.Proposal{p})
		if err != nil {
			return err
		}
		_, resp.Proposal.EarlierAttempt = earlier[p.Id]
	}
	resp.CaseAttempts, resp.MoreCaseAttempts = views, more
	return nil
}

// attemptView is what the list of a case's attempts shows of one: what it
// was, of which run, and what became of it. Its payload, rationale,
// evidence, delivery and reason to wait are on its own page, not here.
func attemptView(p proposals.Proposal, agentName string) *mandatev1.Proposal {
	return &mandatev1.Proposal{
		Id: p.Id.String(), AgentId: p.AgentId.String(), AgentName: agentName, RunId: p.RunId, Action: p.Action, Kind: p.Kind,
		Risk: p.ShownRisk(), Title: p.Title, Status: p.ShownStatus(), DryRun: p.DryRun, Edited: p.Edited,
		DecidedAt: tsText(p.DecidedAt), CreatedAt: tsText(&p.CreatedAt), CaseRef: p.CaseRef,
	}
}

func (h *proposalHandler) ApproveProposal(ctx context.Context, req *mandatev1.ApproveProposalRequest) (*mandatev1.ApproveProposalResponse, error) {
	id, err := parseId(req.GetId(), "proposal id")
	if err != nil {
		return nil, err
	}
	decision := proposals.Decision{Title: req.GetTitle(), Confirm: req.GetConfirm(), Note: req.GetNote(), Reason: req.GetReason()}
	if req.GetPayloadJson() != "" {
		decision.Payload = json.RawMessage(req.GetPayloadJson())
	}
	p, err := h.kernel.Proposals.Approve(ctx, id, decision)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	out, err := h.enrich(ctx, []proposals.Proposal{p})
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	return &mandatev1.ApproveProposalResponse{Proposal: out[0]}, nil
}

func (h *proposalHandler) RedeliverProposal(ctx context.Context, req *mandatev1.RedeliverProposalRequest) (*mandatev1.RedeliverProposalResponse, error) {
	id, err := parseId(req.GetId(), "proposal id")
	if err != nil {
		return nil, err
	}
	if _, err := h.kernel.Deliveries.SendAgain(ctx, id); err != nil {
		return nil, fault.ToConnect(err)
	}
	p, err := h.kernel.Proposals.Get(ctx, id)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	out, err := h.enrich(ctx, []proposals.Proposal{p})
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	return &mandatev1.RedeliverProposalResponse{Proposal: out[0]}, nil
}

func (h *proposalHandler) SettleDelivery(ctx context.Context, req *mandatev1.SettleDeliveryRequest) (*mandatev1.SettleDeliveryResponse, error) {
	id, err := parseId(req.GetId(), "proposal id")
	if err != nil {
		return nil, err
	}
	if _, err := h.kernel.Deliveries.Settle(ctx, id, req.GetDone()); err != nil {
		return nil, fault.ToConnect(err)
	}
	p, err := h.kernel.Proposals.Get(ctx, id)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	out, err := h.enrich(ctx, []proposals.Proposal{p})
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	return &mandatev1.SettleDeliveryResponse{Proposal: out[0]}, nil
}

func (h *proposalHandler) DismissProposal(ctx context.Context, req *mandatev1.DismissProposalRequest) (*mandatev1.DismissProposalResponse, error) {
	id, err := parseId(req.GetId(), "proposal id")
	if err != nil {
		return nil, err
	}
	p, err := h.kernel.Proposals.Dismiss(ctx, id, req.GetNote())
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	out, err := h.enrich(ctx, []proposals.Proposal{p})
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	return &mandatev1.DismissProposalResponse{Proposal: out[0]}, nil
}

func (h *proposalHandler) RejectProposal(ctx context.Context, req *mandatev1.RejectProposalRequest) (*mandatev1.RejectProposalResponse, error) {
	id, err := parseId(req.GetId(), "proposal id")
	if err != nil {
		return nil, err
	}
	p, err := h.kernel.Proposals.RejectWith(ctx, id, req.GetNote(), req.GetReason())
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	out, err := h.enrich(ctx, []proposals.Proposal{p})
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	return &mandatev1.RejectProposalResponse{Proposal: out[0]}, nil
}

func (h *proposalHandler) RecordVerdict(ctx context.Context, req *mandatev1.RecordVerdictRequest) (*mandatev1.RecordVerdictResponse, error) {
	id, err := parseId(req.GetId(), "proposal id")
	if err != nil {
		return nil, err
	}
	input := proposals.VerdictInput{Verdict: req.GetVerdict(), Reason: req.GetReason(), Note: req.GetNote(), ExpectedAction: req.GetExpectedAction()}
	if req.GetPayloadJson() != "" {
		input.Payload = json.RawMessage(req.GetPayloadJson())
	}
	p, err := h.kernel.Proposals.RecordVerdict(ctx, id, input)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	out, err := h.enrich(ctx, []proposals.Proposal{p})
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	return &mandatev1.RecordVerdictResponse{Proposal: out[0]}, nil
}

// overviewWindow is the window an overview covers when none is asked for.
const overviewWindow = 7 * 24 * time.Hour

func (h *proposalHandler) GetOverview(ctx context.Context, req *mandatev1.GetOverviewRequest) (*mandatev1.GetOverviewResponse, error) {
	until := time.Now()
	if req.GetUntil() != nil {
		until = req.GetUntil().AsTime()
	}
	since := until.Add(-overviewWindow)
	switch {
	case req.GetSince() != nil:
		since = req.GetSince().AsTime()
	case req.GetDays() < 0:
		// Since the tenant began: before any tenant could have.
		since = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	case req.GetDays() > 0:
		since = until.AddDate(0, 0, -int(req.GetDays()))
	}
	if !since.Before(until) {
		return nil, fault.ToConnect(fault.New(fault.InvalidArgument, "since must be before until"))
	}
	o, err := h.kernel.Overview(ctx, since, until)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	row := func(r pgmandate.OverviewRow) *mandatev1.OverviewRow {
		out := &mandatev1.OverviewRow{
			Key: r.Key, Name: r.Name, Proposed: r.Proposed, Automatic: r.Automatic, Approved: r.Approved, Rejected: r.Rejected,
			Waiting: r.Waiting, Ended: r.Ended, DryRuns: r.DryRuns, FailedDeliveries: r.FailedDeliveries,
		}
		if !r.LastSeen.IsZero() {
			out.LastSeen = ts(r.LastSeen)
		}
		return out
	}
	resp := &mandatev1.GetOverviewResponse{Since: ts(o.Since), Until: ts(o.Until), WaitingTotal: o.WaitingTotal, AttentionTotal: o.AttentionTotal}
	for _, r := range o.Actions {
		resp.Actions = append(resp.Actions, row(r))
	}
	for _, r := range o.Agents {
		resp.Agents = append(resp.Agents, row(r))
	}
	for _, w := range o.Waiting {
		resp.Waiting = append(resp.Waiting, &mandatev1.WaitingFamily{Family: w.Family, Label: w.Label, Count: w.Count})
	}
	for _, a := range o.Attention {
		resp.Attention = append(resp.Attention, &mandatev1.Attention{
			ProposalId: a.ProposalId.String(), Agent: a.Agent, Action: a.Action, Title: a.Title, Kind: a.Kind, Text: a.Text, At: ts(a.At),
			NextStep: a.NextStep, Until: ts(a.Until), Host: a.Host,
		})
	}
	for _, g := range o.Groups {
		resp.AttentionGroups = append(resp.AttentionGroups, &mandatev1.AttentionGroup{
			Kind: g.Kind, NextStep: g.NextStep, Action: g.Action, Host: g.Host, Count: g.Count, Ready: g.Ready, Oldest: ts(g.Oldest), Newest: ts(g.Newest),
			Detail: g.Detail,
		})
	}
	for _, b := range o.Budgets {
		resp.Budgets = append(resp.Budgets, &mandatev1.BudgetUse{
			MandateId: b.Mandate.Id.String(), PolicyRef: b.Mandate.PolicyRef, AgentId: idText(b.Mandate.AgentId), Actions: b.Mandate.Actions,
			Used: b.Used, BudgetCount: b.Mandate.BudgetCount,
		})
	}
	for _, n := range o.ExamplesNotHolding {
		row := &mandatev1.ExamplesNotHolding{MandateId: n.Mandate.Id.String(), PolicyRef: n.Mandate.PolicyRef}
		for _, r := range n.Examples {
			row.Examples = append(row.Examples, r.String())
		}
		resp.ExamplesNotHolding = append(resp.ExamplesNotHolding, row)
	}
	return resp, nil
}
