package agentapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/andreas-lindfalk/pgmandate/gen/go/mandate/agent/v1"
	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/modules/agents"
	"github.com/andreas-lindfalk/pgmandate/modules/deliveries"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/actor"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

func (s *Service) ListActions(ctx context.Context, _ *agentv1.ListActionsRequest) (*agentv1.ListActionsResponse, error) {
	return serve(s, ctx, "list_actions", map[string]any{}, "", s.listActions)
}

func (s *Service) listActions(ctx context.Context) (*agentv1.ListActionsResponse, error) {
	live, err := s.host.LiveMandates(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.host.ActionsOf(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(live))
	for _, m := range live {
		ids = append(ids, m.Id)
	}
	spent, err := s.host.SpentCount(ctx, ids)
	if err != nil {
		return nil, err
	}
	within, err := s.host.WithinCount(ctx, ids)
	if err != nil {
		return nil, err
	}
	// remaining is what is left of each mandate's month, which the agent is
	// told; room is what it can allow now, nothing while one of its windows
	// is full, which decides what is said to run.
	remaining, room := make(map[uuid.UUID]int64, len(live)), make(map[uuid.UUID]int64, len(live))
	for _, m := range live {
		remaining[m.Id] = max(m.BudgetCount-spent[m.Id], 0)
		room[m.Id] = remaining[m.Id]
		for i, atMost := range m.AtMost {
			if i < len(within[m.Id]) && within[m.Id][i] >= atMost.Count {
				room[m.Id] = 0
			}
		}
	}
	resp := &agentv1.ListActionsResponse{
		// A fresh run id, for an agent whose host gave it none: a headless
		// run that reuses a run id would reuse its keys and get last run's
		// answers.
		SuggestedRunId: "run-" + uuid.NewString(),
		Actions:        []*agentv1.Action{},
	}
	for _, action := range list {
		view := &agentv1.Action{
			Key: action.Key, Description: action.Description, Risk: action.Risk,
			WaitSeconds: int32(waitLimit(action) / time.Second), //nolint:gosec // at most 30 days
			SchemaJson:  string(action.Schema),
			KeyField:    action.KeyField,
		}
		if action.PerKey != nil {
			view.PerKeyCount, view.PerKeyWindowSeconds = int32(action.PerKey.Count), int32(action.PerKey.WindowSeconds) //nolint:gosec // at most 10^9, and 366 days of seconds
		}
		for _, m := range live {
			if !m.Covers(action.Key) {
				continue
			}
			view.Mandates = append(view.Mandates, &agentv1.Mandate{
				Id: m.Id.String(), MaxRisk: m.MaxRisk, BudgetCount: int32(m.BudgetCount), //nolint:gosec // at most 10^9 by the schema
				Remaining: proto.Int32(int32(max(m.BudgetCount-spent[m.Id], 0))), PolicyRef: m.PolicyRef, //nolint:gosec // within the budget
				ValidUntil: timestamppb.New(m.ValidUntil), Condition: m.Condition, SharedWithOtherAgents: m.AgentId == nil,
				AtMost: atMostWords(m.AtMost),
			})
		}
		autonomy := proposals.AutonomyOf(action, live, room, s.host.Executes())
		// A window alone is why when the months would still allow it.
		windowFull := autonomy.BudgetSpent && !proposals.AutonomyOf(action, live, remaining, s.host.Executes()).BudgetSpent
		view.Autonomy = autonomyText(autonomy, action, windowFull)
		resp.Actions = append(resp.Actions, view)
	}
	// Said always, false included, as the contract promises.
	resp.DryRun, resp.OnlyProposes = proto.Bool(false), proto.Bool(false)
	// The agent's limits on proposals, which the database holds: past
	// them, a proposal is refused until the minute or hour passes.
	if a, ok := actor.From(ctx); ok {
		agent, err := s.host.AgentsService().Get(ctx, a.Id)
		if err != nil {
			return nil, err
		}
		resp.Limits = &agentv1.Limits{ProposalsPerMinute: int32(agent.MaxPerMinute), ProposalsPerHour: int32(agent.MaxPerHour)} //nolint:gosec // small limits
		// The agent's mode, so it knows before its first proposal.
		dryRun := agent.Mode == agents.ModeDryRun
		resp.DryRun = proto.Bool(dryRun)
		resp.OnlyProposes = proto.Bool(dryRun && agent.OnlyProposes)
	}
	return resp, nil
}

// atMostWords is a mandate's bounds within rolling windows as the agent
// reads them, such as "20 in 1h"; nil for a mandate without any.
func atMostWords(list []mandates.AtMost) []string {
	var words []string
	for _, a := range list {
		words = append(words, fmt.Sprintf("%d in %s", a.Count, mandates.FormatWindow(a.Window())))
	}
	return words
}

// spentOwnCount says whether a proposal waits because a mandate has
// allowed its number: the month's budget, or an "at most" within its
// window. Both count the mandate's own executions, whichever agent they
// were for. The action's cap per key (key_limit_reached) is in the same
// family and is not one of them: it is no mandate's count, and who carried
// out the earlier ones for a key is not the agent's to know.
func spentOwnCount(reason string) bool {
	return reason == mandates.SkipBudgetSpent || reason == mandates.SkipLimitReached
}

// liveIfSpent reads the agent's mandates in force when a proposal waits on
// a mandate's spent budget or reached "at most", for noteShared; otherwise
// nothing.
func (s *Service) liveIfSpent(ctx context.Context, reasons map[uuid.UUID]string) ([]mandates.Mandate, error) {
	for _, reason := range reasons {
		if spentOwnCount(reason) {
			return s.host.LiveMandates(ctx)
		}
	}
	return nil, nil
}

// noteShared tells the agent, of a proposal waiting on a mandate's spent
// budget or reached "at most", when a mandate that would allow it is one
// every agent of the tenant shares: others' executions count in it too.
// For an "at most", only a shared mandate that has one says so.
func noteShared(view *agentv1.Proposal, p proposals.Proposal, reason string, live []mandates.Mandate) {
	if !spentOwnCount(reason) || p.Status != proposals.StatusPending {
		return
	}
	for _, m := range live {
		if m.AgentId != nil || !m.Covers(p.Action) || !m.Allows(p.ShownRisk()) {
			continue
		}
		if reason == mandates.SkipLimitReached && len(m.AtMost) == 0 {
			continue
		}
		view.Outcome += "; it is a mandate every agent of the tenant shares, so their executions count too"
		return
	}
}

// autonomyText is an action's autonomy as the agent reads it.
func autonomyText(a proposals.Autonomy, action proposals.Action, windowFull bool) string {
	risk := action.Risk
	var text string
	switch {
	case a.Why == proposals.SkipNotConnected:
		text = "not connected yet: only an agent in dry run may propose it, and nothing of it is carried out"
	case a.Why == proposals.SkipNotExecutable:
		text = "never without a person"
	case a.Why == proposals.WhyIdle:
		text = "a person decides (executions are not running here)"
	case a.Why == proposals.SkipFactsMissing:
		text = "a person decides: the action is decided on facts, and no checker is set up to confirm them"
	case a.Why == mandates.SkipNoMandate:
		text = "a person decides: no mandate covers it"
	case a.Why == mandates.SkipConditionReadsClaims:
		text = "a person decides: the action is decided on facts only, and the conditions of your mandates that cover it read the payload"
	case a.Why == mandates.SkipConditionUnmet:
		text = "a person decides: the conditions of your mandates that cover it read facts, and the action declares none"
	case a.Assessed:
		text = fmt.Sprintf("the risk depends on the payload: carried out without a person when assessed at %s risk or below, within the mandate's budget; otherwise a person decides", a.MaxRisk)
	case a.Why == mandates.SkipRiskAbove:
		text = fmt.Sprintf("a person decides: the action is %s risk and your mandate allows up to %s", risk, a.MaxRisk)
	default:
		text = fmt.Sprintf("carried out without a person, within the mandate's budget (risk up to %s)", a.MaxRisk)
	}
	if a.Autonomous && a.Conditional {
		text += "; only when the payload meets the condition of one of the mandates listed, otherwise a person decides"
	}
	if a.FactsRequired {
		text += "; only when the system that holds the data confirms the facts"
	}
	if a.Autonomous && action.PerKey != nil {
		text += perKeyText(action.KeyField, *action.PerKey)
	}
	switch {
	case windowFull:
		text += "; a mandate that would allow it has allowed as many as it may within a window of time, so a person decides until the window has room again"
	case a.BudgetSpent:
		text += "; the budget of every mandate that would allow it is spent this month, so a person decides until it starts again"
	}
	return text
}

// perKeyText is an action's cap per key as the agent reads it. It says the
// rule, never how much of it is used for any key.
func perKeyText(field string, perKey mandates.AtMost) string {
	verb := "are"
	if perKey.Count == 1 {
		verb = "is"
	}
	return fmt.Sprintf("; at most %d per %s %s carried out without a person within %s, whoever allowed the earlier ones: the next for the same %s waits for a person",
		perKey.Count, field, verb, mandates.FormatWindow(perKey.Window()), field)
}

func (s *Service) Propose(ctx context.Context, req *agentv1.ProposeRequest) (*agentv1.ProposeResponse, error) {
	arguments := map[string]any{
		"action": logged(req.GetAction(), actionPattern), "titleChars": utf8.RuneCountInString(req.GetTitle()), "payloadBytes": len(req.GetPayloadJson()),
		"runId": logged(req.GetRunId(), runPattern), "idempotencyKeyChars": utf8.RuneCountInString(req.GetIdempotencyKey()),
		"rationaleChars": utf8.RuneCountInString(req.GetRationale()), "evidenceItems": len(req.GetEvidence()),
		// The case names someone else's request: its length only, as for the key.
		"caseRefChars": utf8.RuneCountInString(req.GetCaseRef()),
	}
	return serve(s, ctx, "propose", arguments, req.GetRunId(), func(ctx context.Context) (*agentv1.ProposeResponse, error) {
		return s.propose(ctx, req)
	})
}

func (s *Service) propose(ctx context.Context, req *agentv1.ProposeRequest) (*agentv1.ProposeResponse, error) {
	if err := requireMatch(req.GetAction(), actionPattern, "action key", actionForm); err != nil {
		return nil, err
	}
	if req.GetRunId() != "" {
		if err := requireMatch(req.GetRunId(), runPattern, "run id", runForm); err != nil {
			return nil, err
		}
	}
	if req.GetIdempotencyKey() == "" {
		return nil, fault.New(fault.InvalidArgument, "idempotency_key is required: name this one request, and send the same key if you send it again")
	}
	if req.GetCaseRef() != "" {
		if err := requireMatch(req.GetCaseRef(), runPattern, "case_ref", caseForm); err != nil {
			return nil, err
		}
	}
	payload := json.RawMessage(req.GetPayloadJson())
	trimmed := bytes.TrimSpace(payload)
	if len(trimmed) == 0 {
		// Over HTTP an object sent as "payload" is a field the contract does
		// not have, and reads as none: say where it goes.
		return nil, fault.New(fault.InvalidArgument, `no payload was given: over HTTP it is payloadJson, the JSON object written as a string, such as "payloadJson": "{\"subject\": \"x\"}"; over MCP, payload is the object itself`)
	}
	if trimmed[0] != '{' || !json.Valid(trimmed) {
		return nil, fault.New(fault.InvalidArgument, "the payload must be a JSON object")
	}
	evidence := make([]proposals.Evidence, 0, len(req.GetEvidence()))
	for _, e := range req.GetEvidence() {
		evidence = append(evidence, proposals.Evidence{Source: e.GetSource(), Ref: e.GetRef(), Summary: e.GetSummary()})
	}
	call, _ := callFrom(ctx)
	var asOf *time.Time
	if req.GetAsOf() != nil {
		if err := req.GetAsOf().CheckValid(); err != nil {
			return nil, fault.New(fault.InvalidArgument, "as_of is a time in RFC 3339, such as 2026-11-01T09:00:00Z")
		}
		at := req.GetAsOf().AsTime()
		asOf = &at
	}
	proposal, created, err := s.host.ProposalsService().Propose(ctx, proposals.Input{
		Action: req.GetAction(), Title: req.GetTitle(), Payload: payload, IdempotencyKey: req.GetIdempotencyKey(),
		Rationale: req.GetRationale(), Evidence: evidence, Provenance: provenance(req.GetProvenance(), call), AsOf: asOf,
		CaseRef: req.GetCaseRef(),
	})
	if err != nil {
		return nil, err
	}
	action, _, err := s.host.Lookup(ctx, proposal.Action)
	if err != nil {
		return nil, err
	}
	// When the proposal may be executed, the job runs right after the
	// commit: wait a moment, so the agent learns the decision, the delivery
	// and the result in this one call. A repeat that arrives while the
	// first call's job still runs waits for it too, or it would be told
	// that a person must decide.
	wait := time.Duration(0)
	if proposal.Status == proposals.StatusPending && s.host.Executes() && proposals.Candidate(action, proposal) {
		wait = outcomeWait
	}
	view, err := s.settled(ctx, proposal.Id, wait, true)
	if err != nil {
		return nil, err
	}
	resp := &agentv1.ProposeResponse{Proposal: view, Created: proto.Bool(created)}
	// Only the answer that made a dry run tells the agent what to do about
	// it: act itself, once, or, for an agent that only proposes, nothing.
	// Whether the agent only proposes is the setting the dry run was stored
	// under, read in the same transaction.
	if created && proposal.DryRun {
		view.Next = DryRunNext
		if proposal.AgentOnlyProposes {
			view.Next = DryRunOnlyProposesNext
		}
	}
	if !created {
		// A repeat must not read as something that just happened: a model
		// that reuses a key next week would otherwise think it acted.
		resp.Repeat = true
		// The rationale never changes, so it alone shows a different
		// account; the title may have been edited by the person who
		// approved it.
		resp.AccountIgnored = strings.TrimSpace(req.GetRationale()) != proposal.Rationale
		view.Outcome = "a repeat: this call did nothing new. The request you sent under this key at " + proposal.CreatedAt + " stands as follows: " + view.Outcome
		// What to do about the first proposal still holds, so it is kept.
		if view.Next != "" {
			view.Next = "This answers a request you already sent under this key. " + view.Next
		} else {
			view.Next = "If you meant to send the same request again, this is its answer. If this is a new request, propose it under a new idempotency_key that includes your run id."
		}
	}
	return resp, nil
}

func (s *Service) RecordNoAction(ctx context.Context, req *agentv1.RecordNoActionRequest) (*agentv1.RecordNoActionResponse, error) {
	arguments := map[string]any{
		"action": logged(req.GetAction(), actionPattern), "reason": logged(req.GetReason(), reasonPattern), "titleChars": utf8.RuneCountInString(req.GetTitle()),
		"runId": logged(req.GetRunId(), runPattern), "idempotencyKeyChars": utf8.RuneCountInString(req.GetIdempotencyKey()),
		"rationaleChars": utf8.RuneCountInString(req.GetRationale()), "evidenceItems": len(req.GetEvidence()),
		// The case names someone else's request: its length only, as for the key.
		"caseRefChars": utf8.RuneCountInString(req.GetCaseRef()),
	}
	return serve(s, ctx, "record_no_action", arguments, req.GetRunId(), func(ctx context.Context) (*agentv1.RecordNoActionResponse, error) {
		return s.recordNoAction(ctx, req)
	})
}

// NoActionNext is what the answer that made a record of no action says:
// the agent decided not to act, so there is nothing more to do, whether it
// acts itself in a dry run or only proposes.
const NoActionNext = "Recorded for a person to judge whether not acting was right. Do nothing more for this case: do not carry anything out with any other tool, and do not wait for it. Go on with your next task."

// NoActionNotRecordedNext is what a live agent is told: in live use nobody
// reviews such records, so nothing is kept, and nothing is wrong.
const NoActionNotRecordedNext = "You are live, where a decision not to act is not recorded: nothing was stored and nothing is wrong. Do nothing more for this case. Go on with your next task."

func (s *Service) recordNoAction(ctx context.Context, req *agentv1.RecordNoActionRequest) (*agentv1.RecordNoActionResponse, error) {
	// none, when no action fits, has the form of a key.
	if err := requireMatch(req.GetAction(), actionPattern, "action key", actionForm+", or none when no action fits"); err != nil {
		return nil, err
	}
	if req.GetRunId() != "" {
		if err := requireMatch(req.GetRunId(), runPattern, "run id", runForm); err != nil {
			return nil, err
		}
	}
	if req.GetIdempotencyKey() == "" {
		return nil, fault.New(fault.InvalidArgument, "idempotency_key is required: name this record with the key you would have proposed under")
	}
	if req.GetCaseRef() != "" {
		if err := requireMatch(req.GetCaseRef(), runPattern, "case_ref", caseForm); err != nil {
			return nil, err
		}
	}
	evidence := make([]proposals.Evidence, 0, len(req.GetEvidence()))
	for _, e := range req.GetEvidence() {
		evidence = append(evidence, proposals.Evidence{Source: e.GetSource(), Ref: e.GetRef(), Summary: e.GetSummary()})
	}
	call, _ := callFrom(ctx)
	record, created, err := s.host.ProposalsService().RecordNoAction(ctx, proposals.NoActionInput{
		IdempotencyKey: req.GetIdempotencyKey(), Action: req.GetAction(), Reason: req.GetReason(), Title: req.GetTitle(),
		Rationale: req.GetRationale(), Evidence: evidence, Provenance: provenance(req.GetProvenance(), call), CaseRef: req.GetCaseRef(),
	})
	if errors.Is(err, proposals.ErrNotRecorded) {
		return &agentv1.RecordNoActionResponse{
			Recorded: proto.Bool(false), Created: proto.Bool(false),
			Outcome: "not recorded: you are live", Next: NoActionNotRecordedNext,
		}, nil
	}
	if err != nil {
		return nil, err
	}
	view, err := s.settled(ctx, record.Id, 0, true)
	if err != nil {
		return nil, err
	}
	resp := &agentv1.RecordNoActionResponse{Recorded: proto.Bool(true), Proposal: view, Created: proto.Bool(created)}
	switch {
	case created:
		view.Next = NoActionNext
	case record.Kind != proposals.KindNoAction:
		// Cannot happen: the key's hash keeps a proposal apart. Said
		// plainly rather than answered as a record.
		return nil, fault.New(fault.Conflict, "this idempotency key was already used for a proposal: read it with get_proposal")
	default:
		resp.Repeat = true
		resp.AccountIgnored = strings.TrimSpace(req.GetRationale()) != record.Rationale
		view.Outcome = "a repeat: this call did nothing new. The record you sent under this key at " + record.CreatedAt + " stands as follows: " + view.Outcome
		view.Next = "This answers a record you already sent under this key. " + view.Next
	}
	resp.Outcome, resp.Next = view.Outcome, view.Next
	return resp, nil
}

// provenance is who wrote the proposal: the client's name and version when
// they are labels the log may keep, and what the agent says of itself. An
// MCP client's own introduction replaces what the request says.
func provenance(p *agentv1.Provenance, call Call) proposals.Provenance {
	// A label has no spaces; "claude opus" becomes claude-opus rather than
	// sinking the proposal it describes.
	label := func(s string) string { return strings.ReplaceAll(strings.TrimSpace(s), " ", "-") }
	out := proposals.Provenance{Model: label(p.GetModel()), AgentVersion: label(p.GetAgentVersion())}
	client, version := p.GetClient(), p.GetClientVersion()
	if call.Client != "" || call.ClientVersion != "" {
		client, version = call.Client, call.ClientVersion
	}
	// A client may name itself with spaces, as "Visual Studio Code"; a
	// label has none. Anything else that is not a label is left out.
	if name := label(client); proposals.ProvenancePattern.MatchString(name) {
		out.Client = name
	}
	if proposals.ProvenancePattern.MatchString(version) {
		out.ClientVersion = version
	}
	return out
}

func (s *Service) GetProposal(ctx context.Context, req *agentv1.GetProposalRequest) (*agentv1.GetProposalResponse, error) {
	arguments := map[string]any{"proposalId": logged(req.GetProposalId(), uuidPattern), "waitSeconds": req.GetWaitSeconds()}
	return serve(s, ctx, "get_proposal", arguments, "", func(ctx context.Context) (*agentv1.GetProposalResponse, error) {
		if err := requireMatch(req.GetProposalId(), uuidPattern, "proposal id", uuidForm); err != nil {
			return nil, err
		}
		id := uuid.MustParse(req.GetProposalId())
		proposal, err := s.host.ProposalsService().Get(ctx, id)
		if err != nil {
			return nil, err
		}
		// An agent reads only its own proposals; the database separates
		// tenants, not agents.
		if a, _ := actor.From(ctx); proposal.AgentId != a.Id {
			return nil, fault.New(fault.NotFound, "proposal not found")
		}
		wait := min(max(time.Duration(req.GetWaitSeconds())*time.Second, 0), MaxWait)
		view, err := s.settled(ctx, id, wait, false)
		if err != nil {
			return nil, err
		}
		history, err := s.history(ctx, id)
		if err != nil {
			return nil, err
		}
		return &agentv1.GetProposalResponse{Proposal: view, History: history}, nil
	})
}

func (s *Service) ListProposals(ctx context.Context, req *agentv1.ListProposalsRequest) (*agentv1.ListProposalsResponse, error) {
	arguments := map[string]any{
		"status": logged(req.GetStatus(), statusPattern), "runId": logged(req.GetRunId(), runPattern), "limit": req.GetLimit(),
		"caseRefChars": utf8.RuneCountInString(req.GetCaseRef()),
	}
	return serve(s, ctx, "list_proposals", arguments, "", func(ctx context.Context) (*agentv1.ListProposalsResponse, error) {
		if req.GetStatus() != "" {
			if err := requireMatch(req.GetStatus(), statusPattern, "status", statusForm); err != nil {
				return nil, err
			}
		}
		if req.GetRunId() != "" {
			if err := requireMatch(req.GetRunId(), runPattern, "run id", runForm); err != nil {
				return nil, err
			}
		}
		if req.GetCaseRef() != "" {
			if err := requireMatch(req.GetCaseRef(), runPattern, "case_ref", caseForm); err != nil {
				return nil, err
			}
		}
		// Not given is 20; past the contract's 100 is 100, so an agent that
		// asks for more gets as many as it may, not fewer than it asked.
		limit := min(int(req.GetLimit()), 100)
		if limit <= 0 {
			limit = 20
		}
		a, _ := actor.From(ctx)
		list, err := s.host.ProposalsService().List(ctx, proposals.Filter{Status: req.GetStatus(), AgentId: &a.Id, RunId: req.GetRunId(), CaseRef: req.GetCaseRef(), Limit: limit})
		if err != nil {
			return nil, err
		}
		ids := make([]uuid.UUID, 0, len(list))
		for _, p := range list {
			ids = append(ids, p.Id)
		}
		delivered, err := s.host.DeliveriesOf(ctx, ids)
		if err != nil {
			return nil, err
		}
		// Why each waiting proposal waits, as get_proposal says it.
		reasons, err := s.host.WaitReasons(ctx, list)
		if err != nil {
			return nil, err
		}
		verdicts, err := s.host.ProposalsService().VerdictsOf(ctx, ids)
		if err != nil {
			return nil, err
		}
		checked, err := s.host.FactsOf(ctx, list)
		if err != nil {
			return nil, err
		}
		resp := &agentv1.ListProposalsResponse{Proposals: make([]*agentv1.Proposal, 0, len(list))}
		live, err := s.liveIfSpent(ctx, reasons)
		if err != nil {
			return nil, err
		}
		for _, p := range list {
			reason := reasons[p.Id]
			var d *deliveries.Delivery
			if found, ok := delivered[p.Id]; ok {
				d = &found
			}
			var v *proposals.Verdict
			if found, ok := verdicts[p.Id]; ok {
				v = &found
			}
			view := proposalView(p, reason, d, v)
			noteShared(view, p, reason, live)
			view.Facts = factsState(checked, p, reason, time.Now())
			resp.Proposals = append(resp.Proposals, view)
		}
		return resp, nil
	})
}

func (s *Service) WithdrawProposal(ctx context.Context, req *agentv1.WithdrawProposalRequest) (*agentv1.WithdrawProposalResponse, error) {
	arguments := map[string]any{"proposalId": logged(req.GetProposalId(), uuidPattern), "reasonChars": utf8.RuneCountInString(req.GetReason())}
	return serve(s, ctx, "withdraw_proposal", arguments, "", func(ctx context.Context) (*agentv1.WithdrawProposalResponse, error) {
		if err := requireMatch(req.GetProposalId(), uuidPattern, "proposal id", uuidForm); err != nil {
			return nil, err
		}
		p, err := s.host.ProposalsService().Withdraw(ctx, uuid.MustParse(req.GetProposalId()), req.GetReason())
		if err != nil {
			return nil, err
		}
		return &agentv1.WithdrawProposalResponse{Proposal: proposalView(p, "", nil, nil)}, nil
	})
}

// settled reads a proposal's state, waiting up to wait for it to settle:
// decided and no longer on its way to the connector. For a proposal that
// was just made, a recorded reason why it waits for a person settles it too.
//
// A read (get_proposal) of a pending proposal also ends when the proposal
// is told why it waits, if it had not been when the read started: a reason
// is recorded, or, for a proposal no execution will be tried for, the
// check of its facts ends (unanswered). So an agent whose action has a
// checker waits once where it would read again and again. A read that
// starts after that waits for a decision. Nobody decides a dry run, so a
// read of one waits only for that answer (would_allow, or the reason), and
// one that has it returns at once.
func (s *Service) settled(ctx context.Context, id uuid.UUID, wait time.Duration, justProposed bool) (*agentv1.Proposal, error) {
	service := s.host.ProposalsService()
	deadline := time.Now().Add(wait)
	// What a read found still to come when it started: an execution's
	// answer (comes), or the end of a check of facts (checking). open says
	// that either was.
	first := true
	var open, comes, checking bool
	for {
		p, err := service.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		reason := ""
		recorded := false
		var delivery *deliveries.Delivery
		done := false
		if p.Status == proposals.StatusPending {
			if reason, recorded, err = service.SkipReason(ctx, id); err != nil {
				return nil, err
			}
			switch {
			case justProposed || recorded || p.PastDeadline || wait <= 0:
			case first:
				if comes, checking, err = s.unanswered(ctx, p); err != nil {
					return nil, err
				}
				open = comes || checking
			case checking:
				if checking, err = s.factsChecking(ctx, p); err != nil {
					return nil, err
				}
			}
			answered := recorded || (!comes && !checking)
			switch {
			case p.PastDeadline:
				// Nobody can decide it any more, so waiting would change
				// nothing.
				done = true
			case justProposed:
				// A proposal just made waits for its mandates' answer.
				done = recorded
			case p.DryRun:
				done = answered
			default:
				// Live: told now what it was not when the read started.
				// Otherwise it waits for a decision.
				done = open && answered
			}
		} else {
			d, found, err := s.host.DeliveryOf(ctx, id)
			if err != nil {
				return nil, err
			}
			if found {
				delivery = &d
			}
			done = !found || d.Status != deliveries.StatusPending
		}
		if done || !time.Now().Before(deadline) {
			// A record of no action waits only for a verdict: nothing to be
			// skipped, and its action is not read, so a call that stored one
			// never fails after it.
			if p.Status == proposals.StatusPending && p.Kind != proposals.KindNoAction {
				action, found, err := s.host.Lookup(ctx, p.Action)
				if err != nil {
					return nil, err
				}
				switch {
				case found && action.NotConnected && !p.DryRun:
					// Disconnected since: says more than what was recorded.
					reason = proposals.SkipNotConnected
				case !recorded:
					// Nothing recorded: what rules it out, from the action.
					reason = proposals.WaitReason(action, found, p)
				}
			}
			var verdict *proposals.Verdict
			if p.Status != proposals.StatusPending {
				verdicts, err := service.VerdictsOf(ctx, []uuid.UUID{id})
				if err != nil {
					return nil, err
				}
				if found, ok := verdicts[id]; ok {
					verdict = &found
				}
			}
			view := proposalView(p, reason, delivery, verdict)
			live, err := s.liveIfSpent(ctx, map[uuid.UUID]string{p.Id: reason})
			if err != nil {
				return nil, err
			}
			noteShared(view, p, reason, live)
			checked, err := s.host.FactsOf(ctx, []proposals.Proposal{p})
			if err != nil {
				return nil, err
			}
			view.Facts = factsState(checked, p, reason, time.Now())
			if p.Kind != proposals.KindNoAction && p.Status == proposals.StatusPending && !p.PastDeadline && mandates.Explained(reason) {
				if view.Unmet, err = s.host.Unmet(ctx, p); err != nil {
					return nil, err
				}
			}
			return view, nil
		}
		first = false
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(outcomePoll):
		}
	}
}

// unanswered says what a pending proposal with no reason recorded still has
// to come before it is told why it waits: an execution's answer (comes),
// when it is a candidate and executions run here; otherwise the end of a
// check of its facts (checking), which is all that changes for a proposal
// no execution is tried for. Neither for a record of no action, whose
// action is not read.
func (s *Service) unanswered(ctx context.Context, p proposals.Proposal) (comes, checking bool, err error) {
	if p.Kind == proposals.KindNoAction {
		return false, false, nil
	}
	action, found, err := s.host.Lookup(ctx, p.Action)
	if err != nil {
		return false, false, err
	}
	if found && s.host.Executes() && proposals.Candidate(action, p) {
		return true, false, nil
	}
	checking, err = s.factsChecking(ctx, p)
	return false, checking, err
}

// factsChecking says whether a check of a pending proposal's facts may
// still be under way.
func (s *Service) factsChecking(ctx context.Context, p proposals.Proposal) (bool, error) {
	checked, err := s.host.FactsOf(ctx, []proposals.Proposal{p})
	if err != nil {
		return false, err
	}
	return factsState(checked, p, "", time.Now()) == FactsChecking, nil
}

func (s *Service) history(ctx context.Context, subjectId uuid.UUID) ([]*agentv1.Event, error) {
	list, err := s.host.ProposalsService().History(ctx, subjectId)
	if err != nil {
		return nil, err
	}
	out := make([]*agentv1.Event, 0, len(list))
	for _, e := range list {
		event := &agentv1.Event{Seq: e.Seq, Type: e.Type, ActorKind: e.ActorKind, PayloadJson: withoutPerKey(e.Payload), CreatedAt: timestamppb.New(e.CreatedAt)}
		if e.RunId != nil {
			event.RunId = *e.RunId
		}
		out = append(out, event)
	}
	return out, nil
}

// withoutPerKey is an event's payload as an agent reads it: without the
// basis's count of what was carried out for the proposal's key. That count
// is of what every agent and person did for one key, and a dry run, which
// spends nothing, could ask it of any key (docs/design-limits-per-key.md).
// The log keeps it; the agent's view of the log leaves it out.
func withoutPerKey(payload json.RawMessage) string {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &fields); err != nil || len(fields["basis"]) == 0 {
		return string(payload)
	}
	var basis map[string]json.RawMessage
	if err := json.Unmarshal(fields["basis"], &basis); err != nil {
		return string(payload)
	}
	if _, has := basis["perKey"]; !has {
		return string(payload)
	}
	delete(basis, "perKey")
	trimmed, err := json.Marshal(basis)
	if err != nil {
		return string(payload)
	}
	fields["basis"] = trimmed
	out, err := json.Marshal(fields)
	if err != nil {
		return string(payload)
	}
	return string(out)
}

// waitLimit is how long a proposal for the action waits: its definition's,
// or the default for an action that exists only as code.
func waitLimit(action proposals.Action) time.Duration {
	if action.WaitLimit == 0 {
		return actions.DefaultWaitLimit
	}
	return action.WaitLimit
}
