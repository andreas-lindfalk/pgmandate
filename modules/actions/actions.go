// Package actions holds what agents may propose, as owners define it: a
// key, a payload schema, a default risk, how long its proposals may wait, whether a mandate may ever
// let it run without a person, and the connector that carries it out.
package actions

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/andreas-lindfalk/pgmandate/modules/actions/internal/repo"
	"github.com/andreas-lindfalk/pgmandate/modules/mandates"
	"github.com/andreas-lindfalk/pgmandate/pkg/actor"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

const (
	ConnectorWebhook = "webhook"
	ConnectorBuiltin = "builtin"
	// ConnectorNone is an action defined before it is connected: its dry
	// runs are judged as any other, and nothing live of it is proposed,
	// approved or carried out.
	ConnectorNone = "none"
)

// How long a proposal may wait for a decision, and how long after a decision
// its delivery may be carried out: an action's defaults and their bounds,
// which the database holds too.
const (
	DefaultWaitLimit     = 7 * 24 * time.Hour
	MinWaitLimit         = time.Minute
	MaxWaitLimit         = 30 * 24 * time.Hour
	DefaultDeliverWithin = time.Hour
	MinDeliverWithin     = 2 * time.Minute
	MaxDeliverWithin     = 7 * 24 * time.Hour
)

// How long facts hold for a mandate's decision, and how long a check may
// take, retries included (docs/design-facts.md): the defaults and the
// bounds, which the database holds too. A check never takes longer than
// its facts hold, so a retry's facts are fresh when the execution that
// follows reads them.
const (
	DefaultFactsValidFor = 15 * time.Minute
	MinFactsValidFor     = time.Minute
	MaxFactsValidFor     = 24 * time.Hour
	DefaultCheckWithin   = 5 * time.Minute
	MinCheckWithin       = 15 * time.Second
	MaxCheckWithin       = time.Hour
	MaxFactKeys          = 10
	MaxFactPairs         = 50
)

// FactKey is a key whose signature on facts an action accepts: its id, the
// first 16 hex digits of its SHA-256, and the Ed25519 public key in
// standard base64.
type FactKey struct {
	Kid    string `json:"kid"`
	Public string `json:"public"`
}

type Action struct {
	Id          uuid.UUID
	Key         string
	Description string
	Risk        string
	// WaitLimit is how long a proposal for it may wait for a decision, and
	// DeliverWithin how long after a decision its delivery may be carried
	// out. Both are fixed on each proposal when it is made.
	WaitLimit     time.Duration
	DeliverWithin time.Duration
	MayExecute    bool
	Schema        json.RawMessage
	ConnectorKind string
	ConnectorUrl  string
	// ConnectorAudience is who a webhook's deliveries are for. The receiver
	// is configured with it.
	ConnectorAudience string
	Department        string
	// Fields are what a reviewer is shown of a proposal's payload.
	Fields []Field
	// Facts (docs/design-facts.md): the schema of the facts a check answers
	// with, the checker's address and its audience, drawn by the database,
	// the keys whose facts are accepted, the claims paired with facts, how
	// long facts hold and how long a check may take. No facts schema, no
	// check.
	FactsSchema   json.RawMessage
	CheckUrl      string
	CheckAudience string
	FactKeys      []FactKey
	FactPairs     []mandates.Pair
	FactsValidFor time.Duration
	CheckWithin   time.Duration
	// FactsOnly holds the conditions of mandates covering it to facts, the
	// action and the payload fields in ClaimFields; FactsFromRecord allows
	// a live proposal only on facts from the system of record.
	FactsOnly       bool
	ClaimFields     []string
	FactsFromRecord bool
	// KeyField is the payload field that says whom or what a proposal is
	// for, and PerKey how many may be carried out for one key within a
	// window before the next waits for a person
	// (docs/design-limits-per-key.md). No key field, no cap.
	KeyField  string
	PerKey    *mandates.AtMost
	CreatedBy *uuid.UUID
	CreatedAt time.Time
	UpdatedAt time.Time
	RemovedAt *time.Time
}

type Input struct {
	Key         string
	Description string
	Risk        string
	// WaitLimit and DeliverWithin default to DefaultWaitLimit and
	// DefaultDeliverWithin when zero.
	WaitLimit     time.Duration
	DeliverWithin time.Duration
	MayExecute    bool
	Schema        json.RawMessage
	// Connector is webhook, builtin or none.
	Connector string
	// Url is the webhook's address; empty for builtin.
	Url        string
	Department string
	// Fields replace the action's fields; none clears them.
	Fields []Field
	// FactsSchema declares facts; CheckUrl is the checker that answers
	// with them, independent of the connector. FactKeys are the checker's
	// public keys in standard base64. FactPairs pair payload fields with
	// facts. FactsValidFor defaults to DefaultFactsValidFor, and
	// CheckWithin to DefaultCheckWithin or FactsValidFor if shorter.
	FactsSchema   json.RawMessage
	CheckUrl      string
	FactKeys      []string
	FactPairs     []mandates.Pair
	FactsValidFor time.Duration
	CheckWithin   time.Duration
	// FactsOnly, ClaimFields and FactsFromRecord, each only with a facts
	// schema; ClaimFields only with FactsOnly.
	FactsOnly       bool
	ClaimFields     []string
	FactsFromRecord bool
	// KeyField names the payload field that says whom or what a proposal
	// is for: the schema must require it, as a string or an integer.
	// PerKey caps what is carried out per key without a person, and needs
	// a key field.
	KeyField string
	PerKey   *mandates.AtMost
}

type Service struct {
	pool      *pgxpool.Pool
	onMoved   OnMoved
	onDefined OnDefined
}

// OnDefined runs in the transaction that defines an action, created or
// changed, once its row is written and while the transaction holds it. The
// kernel judges there the examples of the mandates that cover it, against
// the action as it now is (docs/design-try-second-round.md, 6); an error
// refuses the definition.
type OnDefined func(ctx context.Context, tx pgx.Tx, actionKey string) error

// SetOnDefined connects what a definition must pass before it is made.
func (s *Service) SetOnDefined(onDefined OnDefined) {
	s.onDefined = onDefined
}

// OnMoved runs in the transaction that moves a webhook action to a new
// URL. The kernel uses it to move the action's waiting deliveries along.
type OnMoved func(ctx context.Context, tx pgx.Tx, actionKey, url, audience string) error

func NewService(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool}
}

// SetOnMoved connects what must follow a connector that moves.
func (s *Service) SetOnMoved(onMoved OnMoved) {
	s.onMoved = onMoved
}

// ReservedNone is the action a record of no action names when no action
// fits; proposals.NoneFits is this. No tenant defines it; the database
// refuses it too.
const ReservedNone = "none"

// AsDefined returns the action as Define would store it, with its defaults
// filled in, its text trimmed and its fields and keys in their stored form,
// or why Define would refuse it. It has no id, audience or time: those are
// the database's. It reads nothing and writes nothing: for a plan of a
// setup that is not applied yet (docs/design-apply-file.md).
func (input Input) AsDefined() (Action, error) {
	input, fields, factKeys, err := input.prepare()
	if err != nil {
		return Action{}, err
	}
	return Action{
		Key: input.Key, Description: input.Description, Risk: input.Risk, WaitLimit: input.WaitLimit, DeliverWithin: input.DeliverWithin,
		MayExecute: input.MayExecute, Schema: input.Schema, ConnectorKind: input.Connector, ConnectorUrl: input.Url, Department: input.Department,
		Fields: fields, FactsSchema: input.FactsSchema, CheckUrl: input.CheckUrl, FactKeys: factKeys, FactPairs: input.FactPairs,
		FactsValidFor: input.FactsValidFor, CheckWithin: input.CheckWithin,
		FactsOnly: input.FactsOnly, ClaimFields: input.ClaimFields, FactsFromRecord: input.FactsFromRecord,
		KeyField: input.KeyField, PerKey: input.PerKey,
	}, nil
}

// prepare is every check and default of a definition that needs no
// database: Define's first half.
func (input Input) prepare() (Input, []Field, []FactKey, error) {
	if input.WaitLimit == 0 {
		input.WaitLimit = DefaultWaitLimit
	}
	if input.DeliverWithin == 0 {
		input.DeliverWithin = DefaultDeliverWithin
	}
	if input.FactsValidFor == 0 {
		input.FactsValidFor = DefaultFactsValidFor
	}
	if input.CheckWithin == 0 {
		input.CheckWithin = min(DefaultCheckWithin, input.FactsValidFor)
	}
	input.Description = strings.TrimSpace(input.Description)
	input.Url = strings.TrimSpace(input.Url)
	input.Department = strings.TrimSpace(input.Department)
	input.CheckUrl = strings.TrimSpace(input.CheckUrl)
	switch {
	case !mandates.ValidKey(input.Key):
		return input, nil, nil, fault.New(fault.InvalidArgument, "the key is dotted lower case, such as tickets.create")
	case input.Key == ReservedNone:
		return input, nil, nil, fault.New(fault.InvalidArgument, "the key none is reserved: an agent names it when no action fits")
	case utf8.RuneCountInString(input.Description) > 1000:
		return input, nil, nil, fault.New(fault.InvalidArgument, "the description can be at most 1000 characters")
	case mandates.RiskRank(input.Risk) < 0:
		return input, nil, nil, fault.New(fault.InvalidArgument, "the risk is low, medium or high")
	case input.WaitLimit < MinWaitLimit || input.WaitLimit > MaxWaitLimit || input.WaitLimit%time.Second != 0:
		return input, nil, nil, fault.New(fault.InvalidArgument, "a proposal may wait between 1 minute and 30 days, in whole seconds")
	case input.DeliverWithin < MinDeliverWithin || input.DeliverWithin > MaxDeliverWithin || input.DeliverWithin%time.Second != 0:
		return input, nil, nil, fault.New(fault.InvalidArgument, "a decision may be delivered within 2 minutes to 7 days, in whole seconds")
	case input.Connector != ConnectorWebhook && input.Connector != ConnectorBuiltin && input.Connector != ConnectorNone:
		return input, nil, nil, fault.New(fault.InvalidArgument, "the connector is webhook, builtin or none")
	case input.Connector == ConnectorWebhook && !validUrl(input.Url):
		return input, nil, nil, fault.New(fault.InvalidArgument, "a webhook needs an http(s) URL of at most 2000 characters")
	case input.Connector != ConnectorBuiltin && input.MayExecute && input.Risk == mandates.RiskHigh:
		// A mandate never allows high risk, and the proposals of an action
		// defined as data are never below its risk: the flag could not take
		// effect, and would read as if it did.
		return input, nil, nil, fault.New(fault.InvalidArgument, "a high risk action is always decided by a person, so it cannot be one a mandate may allow")
	case input.Connector == ConnectorWebhook && len(input.Schema) == 0:
		// What reaches another system is held to a shape someone wrote
		// down. Accepting anything is possible, and then it is stated.
		return input, nil, nil, fault.New(fault.InvalidArgument, "a webhook action needs a payload schema")
	case input.Connector == ConnectorBuiltin && input.Url != "":
		return input, nil, nil, fault.New(fault.InvalidArgument, "a builtin action has no URL")
	case input.Connector == ConnectorNone && input.Url != "":
		return input, nil, nil, fault.New(fault.InvalidArgument, "an action that is not connected has no URL; define it as a webhook to connect it")
	case utf8.RuneCountInString(input.Department) > 100:
		return input, nil, nil, fault.New(fault.InvalidArgument, "the department can be at most 100 characters")
	}
	fields, err := checkFields(input.Fields)
	if err != nil {
		return input, nil, nil, err
	}
	factKeys, err := checkFacts(input)
	if err != nil {
		return input, nil, nil, err
	}
	if len(input.Schema) > 0 {
		if _, err := Compile(input.Schema); errors.Is(err, ErrExternalRef) {
			return input, nil, nil, fault.New(fault.InvalidArgument, "the schema is not valid: "+ErrExternalRef.Error())
		} else if err != nil {
			return input, nil, nil, fault.Wrap(fault.InvalidArgument, "the schema is not valid: "+err.Error(), err)
		}
	}
	if err := checkKey(input); err != nil {
		return input, nil, nil, err
	}
	return input, fields, factKeys, nil
}

// Define creates or updates the action with the input's key, as an owner,
// which the database enforces. A webhook gets an audience, drawn by the
// database: a new one when the webhook is new, moves, or is defined again
// after removal. Defining a removed action again restores it.
func (s *Service) Define(ctx context.Context, input Input) (Action, error) {
	tenantId, ok := actor.TenantFrom(ctx)
	if !ok {
		return Action{}, fault.New(fault.InvalidArgument, "no tenant in scope")
	}
	input, fields, factKeys, err := input.prepare()
	if err != nil {
		return Action{}, err
	}
	factKeysJson, err := json.Marshal(factKeys)
	if err != nil {
		return Action{}, err
	}
	pairs := input.FactPairs
	if pairs == nil {
		pairs = []mandates.Pair{}
	}
	claims := input.ClaimFields
	if claims == nil {
		claims = []string{}
	}
	claimFieldsJson, err := json.Marshal(claims)
	if err != nil {
		return Action{}, err
	}
	factPairsJson, err := json.Marshal(pairs)
	if err != nil {
		return Action{}, err
	}
	fieldsJson, err := json.Marshal(fields)
	if err != nil {
		return Action{}, err
	}
	var result Action
	err = db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := repo.New(tx)
		existing, err := q.GetActionByKey(ctx, input.Key)
		created := errors.Is(err, pgx.ErrNoRows)
		if err != nil && !created {
			return err
		}
		var url, department *string
		if input.Url != "" {
			url = &input.Url
		}
		if input.Department != "" {
			department = &input.Department
		}
		var schema, factsSchema []byte
		if len(input.Schema) > 0 {
			schema = input.Schema
		}
		if len(input.FactsSchema) > 0 {
			factsSchema = input.FactsSchema
		}
		var checkUrl *string
		if input.CheckUrl != "" {
			checkUrl = &input.CheckUrl
		}
		factsValid, checkWithin := int64(input.FactsValidFor/time.Second), int64(input.CheckWithin/time.Second)
		var keyField *string
		if input.KeyField != "" {
			keyField = &input.KeyField
		}
		var perKeyCount, perKeyWindow *int64
		if input.PerKey != nil {
			perKeyCount, perKeyWindow = &input.PerKey.Count, &input.PerKey.WindowSeconds
		}
		id := uuid.New()
		eventType := "action.defined"
		if created {
			if err := q.InsertAction(ctx, repo.InsertActionParams{
				Id: id, TenantId: tenantId, Key: input.Key, Description: input.Description, Risk: input.Risk,
				WaitSeconds: int64(input.WaitLimit / time.Second), DeliverSeconds: int64(input.DeliverWithin / time.Second),
				MayExecute: input.MayExecute, Schema: schema, ConnectorKind: input.Connector, ConnectorUrl: url, Department: department,
				Fields: fieldsJson, FactsSchema: factsSchema, CheckUrl: checkUrl, FactKeys: factKeysJson, FactPairs: factPairsJson,
				FactsValidSeconds: factsValid, CheckWithinSeconds: checkWithin,
				FactsOnly: input.FactsOnly, ClaimFields: claimFieldsJson, FactsFromRecord: input.FactsFromRecord,
				KeyField: keyField, PerKeyCount: perKeyCount, PerKeyWindowSeconds: perKeyWindow,
			}); err != nil {
				return err
			}
		} else {
			id = existing.Id
			eventType = "action.changed"
			if err := q.UpdateAction(ctx, repo.UpdateActionParams{
				Id: id, Description: input.Description, Risk: input.Risk, MayExecute: input.MayExecute,
				WaitSeconds: int64(input.WaitLimit / time.Second), DeliverSeconds: int64(input.DeliverWithin / time.Second),
				Schema: schema, ConnectorKind: input.Connector, ConnectorUrl: url, Department: department, Fields: fieldsJson,
				FactsSchema: factsSchema, CheckUrl: checkUrl, FactKeys: factKeysJson, FactPairs: factPairsJson,
				FactsValidSeconds: factsValid, CheckWithinSeconds: checkWithin,
				FactsOnly: input.FactsOnly, ClaimFields: claimFieldsJson, FactsFromRecord: input.FactsFromRecord,
				KeyField: keyField, PerKeyCount: perKeyCount, PerKeyWindowSeconds: perKeyWindow,
			}); err != nil {
				return err
			}
		}
		row, err := q.GetActionByKey(ctx, input.Key)
		if err != nil {
			return err
		}
		result = toAction(row)
		if s.onDefined != nil {
			if err := s.onDefined(ctx, tx, input.Key); err != nil {
				return err
			}
		}
		// A new audience means the receiver of the old one must get nothing
		// more: deliveries still waiting, and never sent, move along.
		if !created && result.ConnectorKind == ConnectorWebhook && s.onMoved != nil &&
			(existing.ConnectorAudience == nil || *existing.ConnectorAudience != result.ConnectorAudience) {
			if err := s.onMoved(ctx, tx, input.Key, result.ConnectorUrl, result.ConnectorAudience); err != nil {
				return err
			}
		}
		// Where an action delivers and what it accepts are what an auditor
		// most needs to see change; the chain holds their digests.
		payload := map[string]any{
			"key": input.Key, "risk": input.Risk, "waitSeconds": int64(input.WaitLimit / time.Second),
			"deliverSeconds": int64(input.DeliverWithin / time.Second), "mayExecute": input.MayExecute,
			"connector": input.Connector, "audience": result.ConnectorAudience, "department": department,
		}
		if input.Url != "" {
			payload["connectorUrlSha256"] = events.UrlDigest(input.Url)
		}
		if len(input.Schema) > 0 {
			if payload["schemaSha256"], err = events.Digest(input.Schema); err != nil {
				return err
			}
		}
		// What a reviewer is shown, links included, by digest.
		if len(fields) > 0 {
			if payload["fieldsSha256"], err = events.Digest(json.RawMessage(fieldsJson)); err != nil {
				return err
			}
		}
		// Whose facts are believed, and what they are compared with, by
		// digest; the checker's address too, and its audience.
		if len(input.FactsSchema) > 0 {
			if payload["factsSchemaSha256"], err = events.Digest(input.FactsSchema); err != nil {
				return err
			}
			payload["factsValidSeconds"], payload["checkWithinSeconds"] = factsValid, checkWithin
			payload["factsOnly"], payload["factsFromRecord"] = input.FactsOnly, input.FactsFromRecord
			if len(claims) > 0 {
				if payload["claimFieldsSha256"], err = events.Digest(json.RawMessage(claimFieldsJson)); err != nil {
					return err
				}
			}
		}
		// Whom a proposal is for, and how many per key run without a
		// person: a cap loosened is as much a change as a risk lowered.
		if input.KeyField != "" {
			payload["keyField"] = input.KeyField
		}
		if input.PerKey != nil {
			payload["perKeyCount"], payload["perKeyWindowSeconds"] = input.PerKey.Count, input.PerKey.WindowSeconds
		}
		if input.CheckUrl != "" {
			payload["checkUrlSha256"] = events.UrlDigest(input.CheckUrl)
			payload["checkAudience"] = result.CheckAudience
		}
		if len(factKeys) > 0 {
			if payload["factKeysSha256"], err = events.Digest(json.RawMessage(factKeysJson)); err != nil {
				return err
			}
		}
		if len(pairs) > 0 {
			if payload["factPairsSha256"], err = events.Digest(json.RawMessage(factPairsJson)); err != nil {
				return err
			}
		}
		_, err = events.Append(ctx, tx, events.Event{Type: eventType, SubjectId: id, Payload: payload})
		return err
	})
	if err != nil {
		return Action{}, fault.FromDb(err)
	}
	return result, nil
}

// Remove hides an action: agents can no longer propose it, old proposals
// still read. Defining it again restores it. Only an owner may; an action
// removed already is a Conflict.
func (s *Service) Remove(ctx context.Context, key string) error {
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := db.RequireOwner(ctx, tx); err != nil {
			return err
		}
		q := repo.New(tx)
		row, err := q.GetActionByKey(ctx, key)
		if errors.Is(err, pgx.ErrNoRows) {
			return fault.New(fault.NotFound, "no such action")
		}
		if err != nil {
			return err
		}
		changed, err := q.RemoveAction(ctx, key)
		if err != nil {
			return err
		}
		if changed == 0 {
			return fault.New(fault.Conflict, "the action is already removed")
		}
		_, err = events.Append(ctx, tx, events.Event{Type: "action.removed", SubjectId: row.Id, Payload: map[string]any{"key": key}})
		return err
	})
	return fault.FromDb(err)
}

// Get returns the action with the key, removed or not.
func (s *Service) Get(ctx context.Context, key string) (Action, error) {
	var result Action
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		result, err = s.GetIn(ctx, tx, key)
		return err
	})
	return result, err
}

// GetIn is Get inside the caller's transaction, for code that already
// holds one and must not wait for a second connection.
func (s *Service) GetIn(ctx context.Context, tx pgx.Tx, key string) (Action, error) {
	row, err := repo.New(tx).GetActionByKey(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return Action{}, fault.New(fault.NotFound, "no such action")
	}
	if err != nil {
		return Action{}, err
	}
	return toAction(row), nil
}

func (s *Service) List(ctx context.Context, includeRemoved bool) ([]Action, error) {
	var result []Action
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := repo.New(tx).ListActions(ctx, includeRemoved)
		for _, row := range rows {
			result = append(result, toAction(repo.GetActionByKeyRow(row)))
		}
		return err
	})
	return result, err
}

// ErrExternalRef is what Compile returns for a schema that refers to
// anything but itself.
var ErrExternalRef = errors.New("a schema may refer only to itself, such as #/$defs/name")

// noLoader refuses every URL. The library's default loader reads files,
// so a $ref in a schema an owner writes would open paths on the server,
// and the schema would mean what those files say on that replica.
// Meta-schemas named by $schema are embedded and never reach a loader.
type noLoader struct{}

// schemaId is the id a payload schema compiles under. It is not a file
// URL, so errors do not name the server's directory, and it has a path,
// so a relative ref resolves to another document that noLoader refuses
// rather than (as under a URN) to the schema itself.
const schemaId = "pgmandate:///action-schema.json"

func (noLoader) Load(string) (any, error) {
	return nil, ErrExternalRef
}

// Compile compiles a payload schema, asserting formats such as uuid. A
// schema refers only to itself: any other $ref, or a $schema that is not
// a known draft, is ErrExternalRef.
func Compile(raw json.RawMessage) (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	compiler.UseLoader(noLoader{})
	// A relative id would resolve against the server's working directory,
	// which errors would then name and relative refs would point into.
	if err := compiler.AddResource(schemaId, doc); err != nil {
		return nil, err
	}
	compiled, err := compiler.Compile(schemaId)
	// The library's error names the URL it could not load.
	if loadErr := (*jsonschema.LoadURLError)(nil); errors.As(err, &loadErr) {
		return nil, ErrExternalRef
	}
	return compiled, err
}

func validUrl(url string) bool {
	return len(url) <= 2000 && (strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "http://")) && len(url) > 8
}

func toAction(row repo.GetActionByKeyRow) Action {
	e := Action{
		Id: row.Id, Key: row.Key, Description: row.Description, Risk: row.Risk, MayExecute: row.MayExecute,
		WaitLimit: time.Duration(row.WaitSeconds) * time.Second, DeliverWithin: time.Duration(row.DeliverSeconds) * time.Second,
		ConnectorKind: row.ConnectorKind, CreatedBy: row.CreatedBy, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, RemovedAt: row.RemovedAt,
	}
	if len(row.Schema) > 0 {
		e.Schema = json.RawMessage(row.Schema)
	}
	if row.ConnectorUrl != nil {
		e.ConnectorUrl = *row.ConnectorUrl
	}
	if row.ConnectorAudience != nil {
		e.ConnectorAudience = *row.ConnectorAudience
	}
	if row.Department != nil {
		e.Department = *row.Department
	}
	// The database holds the shape; a row it holds always reads.
	_ = json.Unmarshal(row.Fields, &e.Fields)
	if len(row.FactsSchema) > 0 {
		e.FactsSchema = json.RawMessage(row.FactsSchema)
	}
	if row.CheckUrl != nil {
		e.CheckUrl = *row.CheckUrl
	}
	if row.CheckAudience != nil {
		e.CheckAudience = *row.CheckAudience
	}
	_ = json.Unmarshal(row.FactKeys, &e.FactKeys)
	_ = json.Unmarshal(row.FactPairs, &e.FactPairs)
	e.FactsValidFor = time.Duration(row.FactsValidSeconds) * time.Second
	e.CheckWithin = time.Duration(row.CheckWithinSeconds) * time.Second
	e.FactsOnly, e.FactsFromRecord = row.FactsOnly, row.FactsFromRecord
	e.ClaimFields = []string{}
	_ = json.Unmarshal(row.ClaimFields, &e.ClaimFields)
	if row.KeyField != nil {
		e.KeyField = *row.KeyField
	}
	if row.PerKeyCount != nil && row.PerKeyWindowSeconds != nil {
		e.PerKey = &mandates.AtMost{Count: *row.PerKeyCount, WindowSeconds: *row.PerKeyWindowSeconds}
	}
	return e
}

// KeyIds lists the ids of the keys whose facts the action accepts.
func (a Action) KeyIds() []string {
	ids := make([]string, 0, len(a.FactKeys))
	for _, k := range a.FactKeys {
		ids = append(ids, k.Kid)
	}
	return ids
}

// checkFacts checks what an action declares about facts and returns its
// keys with their ids. The database holds the same shapes and bounds.
func checkFacts(input Input) ([]FactKey, error) {
	switch {
	case input.FactsValidFor < MinFactsValidFor || input.FactsValidFor > MaxFactsValidFor || input.FactsValidFor%time.Second != 0:
		return nil, fault.New(fault.InvalidArgument, "facts may hold between 1 minute and 24 hours, in whole seconds")
	case input.CheckWithin < MinCheckWithin || input.CheckWithin > MaxCheckWithin || input.CheckWithin%time.Second != 0:
		return nil, fault.New(fault.InvalidArgument, "a check may take between 15 seconds and 1 hour, in whole seconds")
	case input.CheckWithin > input.FactsValidFor:
		return nil, fault.New(fault.InvalidArgument, "a check may not take longer than its facts hold, or the facts a retry brings would be stale when they are read")
	case input.CheckUrl != "" && !validUrl(input.CheckUrl):
		return nil, fault.New(fault.InvalidArgument, "a checker needs an http(s) URL of at most 2000 characters")
	case input.CheckUrl != "" && len(input.FactsSchema) == 0:
		return nil, fault.New(fault.InvalidArgument, "a checker answers with facts of a declared shape: give a facts schema")
	case input.CheckUrl != "" && len(input.FactKeys) == 0:
		return nil, fault.New(fault.InvalidArgument, "a checker's facts are accepted only under a key you set: give its public key")
	case len(input.FactPairs) > 0 && len(input.FactsSchema) == 0:
		return nil, fault.New(fault.InvalidArgument, "a claim is paired with a fact: declare a facts schema first")
	case (input.FactsOnly || input.FactsFromRecord) && len(input.FactsSchema) == 0:
		return nil, fault.New(fault.InvalidArgument, "facts only and facts from the system of record need a facts schema")
	case len(input.ClaimFields) > 0 && !input.FactsOnly:
		return nil, fault.New(fault.InvalidArgument, "claim fields are the payload fields a condition may still read when the action is held to facts only")
	case len(input.ClaimFields) > MaxFields:
		return nil, fault.New(fault.InvalidArgument, fmt.Sprintf("at most %d claim fields", MaxFields))
	case len(input.FactKeys) > MaxFactKeys:
		return nil, fault.New(fault.InvalidArgument, fmt.Sprintf("at most %d keys", MaxFactKeys))
	case len(input.FactPairs) > MaxFactPairs:
		return nil, fault.New(fault.InvalidArgument, fmt.Sprintf("at most %d pairs", MaxFactPairs))
	}
	if len(input.FactsSchema) > 0 {
		if _, err := Compile(input.FactsSchema); errors.Is(err, ErrExternalRef) {
			return nil, fault.New(fault.InvalidArgument, "the facts schema is not valid: "+ErrExternalRef.Error())
		} else if err != nil {
			return nil, fault.Wrap(fault.InvalidArgument, "the facts schema is not valid: "+err.Error(), err)
		}
	}
	keys := make([]FactKey, 0, len(input.FactKeys))
	seen := map[string]bool{}
	for i, text := range input.FactKeys {
		public, err := sign.ParsePublicKey(text)
		if err != nil {
			return nil, fault.New(fault.InvalidArgument, fmt.Sprintf("key %d: an Ed25519 public key is 32 bytes in standard base64", i+1))
		}
		kid := sign.KeyId(public)
		if seen[kid] {
			return nil, fault.New(fault.InvalidArgument, fmt.Sprintf("key %d is given twice", i+1))
		}
		seen[kid] = true
		keys = append(keys, FactKey{Kid: kid, Public: base64.StdEncoding.EncodeToString(public)})
	}
	seenClaim := map[string]bool{}
	for i, c := range input.ClaimFields {
		switch {
		case !ValidPath(c):
			return nil, fault.New(fault.InvalidArgument, fmt.Sprintf("claim field %d: dotted keys into the payload, such as order.id", i+1))
		case seenClaim[c]:
			return nil, fault.New(fault.InvalidArgument, fmt.Sprintf("claim field %s is given twice", c))
		}
		seenClaim[c] = true
	}
	claims := map[string]bool{}
	for i, p := range input.FactPairs {
		switch {
		case !ValidPath(p.Claim) || !ValidPath(p.Fact):
			return nil, fault.New(fault.InvalidArgument, fmt.Sprintf("pair %d: a claim and a fact are dotted keys, such as amount and amount_paid", i+1))
		case claims[p.Claim]:
			return nil, fault.New(fault.InvalidArgument, fmt.Sprintf("pair %d: the claim %s is paired twice", i+1, p.Claim))
		}
		claims[p.Claim] = true
	}
	return keys, nil
}
