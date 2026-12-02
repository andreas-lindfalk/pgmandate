package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"connectrpc.com/connect"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/andreas-lindfalk/pgmandate"
	mandatev1 "github.com/andreas-lindfalk/pgmandate/gen/go/mandate/v1"
	"github.com/andreas-lindfalk/pgmandate/gen/go/mandate/v1/mandatev1connect"
	"github.com/andreas-lindfalk/pgmandate/modules/proposals"
	"github.com/andreas-lindfalk/pgmandate/pkg/actor"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

type evidenceHandler struct{ *Handler }

var _ mandatev1connect.EvidenceServiceHandler = (*evidenceHandler)(nil)

// personNames maps the tenant's persons and agents to names, for the chain.
func (h *Handler) personNames(ctx context.Context) (map[uuid.UUID]string, error) {
	names := map[uuid.UUID]string{}
	persons, err := h.kernel.Tenants.ListPersons(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range persons {
		names[p.Id] = p.Name
	}
	agentsList, err := h.kernel.Agents.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range agentsList {
		names[a.Id] = a.Name
	}
	return names, nil
}

func toEvent(e events.Stored, names map[uuid.UUID]string) *mandatev1.Event {
	out := &mandatev1.Event{Seq: e.Seq, Type: e.Type, ActorKind: e.ActorKind, ActorId: idText(e.ActorId), SubjectId: idText(e.SubjectId), PayloadJson: string(e.Payload), CreatedAt: ts(e.CreatedAt)}
	if e.ActorId != nil {
		out.ActorName = names[*e.ActorId]
	}
	if e.RunId != nil {
		out.RunId = *e.RunId
	}
	return out
}

func (h *evidenceHandler) ListEvents(ctx context.Context, req *mandatev1.ListEventsRequest) (*mandatev1.ListEventsResponse, error) {
	filter := events.PageFilter{Limit: int(req.GetLimit()), Before: req.GetBeforeSeq(), ActorKind: req.GetActorKind()}
	if req.GetSubjectId() != "" {
		id, err := parseId(req.GetSubjectId(), "subject id")
		if err != nil {
			return nil, err
		}
		filter.SubjectId = &id
	}
	if req.GetActorId() != "" {
		id, err := parseId(req.GetActorId(), "actor id")
		if err != nil {
			return nil, err
		}
		filter.ActorId = &id
	}
	switch filter.ActorKind {
	case "", string(actor.Person), string(actor.Agent), string(actor.System):
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("actor kind is person, agent or system"))
	}
	if len(req.GetTypes()) > maxEventTypes {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("at most %d event types", maxEventTypes))
	}
	for _, t := range req.GetTypes() {
		if !eventType.MatchString(t) {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%q is not an event type, such as proposal.approved", t))
		}
	}
	filter.Types = req.GetTypes()
	if req.GetBeforeSeq() < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("before_seq is a sequence number, or 0 for the newest"))
	}
	if req.GetSince() != nil {
		filter.Since = new(req.GetSince().AsTime())
	}
	if req.GetUntil() != nil {
		filter.Until = new(req.GetUntil().AsTime())
	}
	if filter.Since != nil && filter.Until != nil && !filter.Since.Before(*filter.Until) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("since must be before until"))
	}
	names, err := h.personNames(ctx)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	var list []events.Stored
	var more bool
	var subjects map[uuid.UUID]subject
	if err := db.InReadTx(ctx, h.kernel.Pool(), func(tx pgx.Tx) error {
		var err error
		if list, more, err = events.Page(ctx, tx, filter); err != nil {
			return err
		}
		subjects, err = subjectsOf(ctx, tx, list)
		return err
	}); err != nil {
		return nil, fault.ToConnect(err)
	}
	resp := &mandatev1.ListEventsResponse{More: more}
	for _, e := range list {
		out := toEvent(e, names)
		if e.SubjectId != nil {
			out.SubjectKind, out.SubjectLabel = subjects[*e.SubjectId].kind, subjects[*e.SubjectId].label
		}
		resp.Events = append(resp.Events, out)
	}
	return resp, nil
}

// maxEventTypes is the most event types ListEvents filters by at once.
const maxEventTypes = 50

// eventType is the form of an event's type, as the database holds it.
var eventType = regexp.MustCompile(`^[a-z]+(\.[a-z_]+)+$`)

// subject is what an event is about, as a person reads it.
type subject struct{ kind, label string }

// subjectsOf names the subjects of a page of events, in one query: a
// proposal by its title, an agent or a person by name, a mandate by its
// policy reference, an action by its key, the tenant by its name. A token's
// events are about its agent.
func subjectsOf(ctx context.Context, tx pgx.Tx, list []events.Stored) (map[uuid.UUID]subject, error) {
	var ids []uuid.UUID
	for _, e := range list {
		if e.SubjectId != nil {
			ids = append(ids, *e.SubjectId)
		}
	}
	out := map[uuid.UUID]subject{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `SELECT id, 'proposal', title FROM mandate.proposals WHERE id = ANY ($1)
		UNION ALL SELECT id, 'agent', name FROM mandate.agents WHERE id = ANY ($1)
		UNION ALL SELECT id, 'mandate', policy_ref FROM mandate.mandates WHERE id = ANY ($1)
		UNION ALL SELECT id, 'action', key FROM mandate.actions WHERE id = ANY ($1)
		UNION ALL SELECT id, 'person', name FROM mandate.persons WHERE id = ANY ($1)
		UNION ALL SELECT id, 'tenant', name FROM mandate.tenants WHERE id = ANY ($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var s subject
		if err := rows.Scan(&id, &s.kind, &s.label); err != nil {
			return nil, err
		}
		out[id] = s
	}
	return out, rows.Err()
}

func (h *evidenceHandler) VerifyChain(ctx context.Context, _ *mandatev1.VerifyChainRequest) (*mandatev1.VerifyChainResponse, error) {
	var head events.Head
	err := db.InTx(ctx, h.kernel.Pool(), func(tx pgx.Tx) error {
		var err error
		head, err = events.VerifyHolding(ctx, tx, nil)
		return err
	})
	if errors.Is(err, events.ErrBroken) {
		return &mandatev1.VerifyChainResponse{Ok: false, Events: head.Seq, Error: err.Error()}, nil
	}
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	resp := &mandatev1.VerifyChainResponse{Ok: true, Events: head.Seq}
	// An empty chain has no head worth keeping.
	if head.Seq > 0 {
		resp.Head = head.String()
	}
	return resp, nil
}

func (h *evidenceHandler) ExportChain(ctx context.Context, _ *mandatev1.ExportChainRequest) (*mandatev1.ExportChainResponse, error) {
	var chain []events.Exported
	if err := db.InTx(ctx, h.kernel.Pool(), func(tx pgx.Tx) error {
		var err error
		chain, err = events.Export(ctx, tx)
		return err
	}); err != nil {
		return nil, fault.ToConnect(err)
	}
	var out strings.Builder
	encoder := json.NewEncoder(&out)
	for _, e := range chain {
		if err := encoder.Encode(e); err != nil {
			return nil, fault.ToConnect(err)
		}
	}
	return &mandatev1.ExportChainResponse{Jsonl: out.String()}, nil
}

func (h *evidenceHandler) ExportDecisions(ctx context.Context, req *mandatev1.ExportDecisionsRequest) (*mandatev1.ExportDecisionsResponse, error) {
	if req.GetAllDryRuns() && req.GetIncludeDryRuns() {
		return nil, fault.ToConnect(fault.New(fault.InvalidArgument, "ask for either the decided dry runs or all of them, not both"))
	}
	opts := pgmandate.ExportOptions{WithAccount: req.GetWithAccount(), NoActions: req.GetIncludeNoActions()}
	switch {
	case req.GetAllDryRuns():
		opts.DryRuns = proposals.DryRunsAll
	case req.GetIncludeDryRuns():
		opts.DryRuns = proposals.DryRunsDecided
	}
	list, err := h.kernel.ExportDecisions(ctx, opts)
	if err != nil {
		return nil, fault.ToConnect(err)
	}
	var out strings.Builder
	if err := proposals.WriteExported(&out, list); err != nil {
		return nil, fault.ToConnect(err)
	}
	return &mandatev1.ExportDecisionsResponse{Jsonl: out.String()}, nil
}
