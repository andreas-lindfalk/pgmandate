package actions_test

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/suite"

	"github.com/andreas-lindfalk/pgmandate/modules/actions"
	"github.com/andreas-lindfalk/pgmandate/pkg/db"
	"github.com/andreas-lindfalk/pgmandate/pkg/events"
	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
	"github.com/andreas-lindfalk/pgmandate/pkg/testkit"
)

// An action's fields: what a reviewer is shown of a proposal's payload, and
// where they look a value up (docs/design-reviewing.md).
type FieldsSuite struct {
	IntegrationSuite
}

func TestFieldsSuite(t *testing.T) {
	suite.Run(t, new(FieldsSuite))
}

func (s *FieldsSuite) withFields(key string, fields ...actions.Field) actions.Input {
	input := actions.Input{Key: key, Description: "Refund an order", Risk: "low", Connector: actions.ConnectorWebhook,
		Url: "https://shop.example/hooks/mandate", Schema: json.RawMessage(`{"type":"object"}`)}
	input.Fields = fields
	return input
}

// lastEvent is the newest event about the action, as its fields.
func (s *FieldsSuite) lastEvent(ctx context.Context, a actions.Action) map[string]any {
	s.T().Helper()
	var list []events.Stored
	s.Require().NoError(db.InTx(ctx, s.W.Pg.App, func(tx pgx.Tx) error {
		var err error
		list, err = events.List(ctx, tx, &a.Id, 0)
		return err
	}))
	s.Require().NotEmpty(list)
	var payload map[string]any
	s.Require().NoError(json.Unmarshal(list[len(list)-1].Payload, &payload))
	return payload
}

func (s *FieldsSuite) Test_AnOwnerGivesAnActionFieldsAndDefiningAgainReplacesThem() {
	t := s.W.NewTenant(s.T(), "Acme")
	fields := []actions.Field{
		{Path: "orderId", Label: " Order ", Link: " https://shop.example/admin/orders/{value} "},
		{Path: "customer.email", Label: "Customer"},
	}
	defined, err := s.W.Kernel.Actions.Define(t.Owner, s.withFields("refunds.issue", fields...))
	s.Require().NoError(err)
	want := []actions.Field{
		{Path: "orderId", Label: "Order", Link: "https://shop.example/admin/orders/{value}"},
		{Path: "customer.email", Label: "Customer"},
	}
	s.Require().Equal(want, defined.Fields, "trimmed, in the owner's order")
	read, err := s.W.Kernel.Actions.Get(t.Owner, "refunds.issue")
	s.Require().NoError(err)
	s.Require().Equal(want, read.Fields)
	stored, err := json.Marshal(want)
	s.Require().NoError(err)
	digest, err := events.Digest(json.RawMessage(stored))
	s.Require().NoError(err)
	s.Require().Equal(digest, s.lastEvent(t.Owner, defined)["fieldsSha256"], "the log holds what a reviewer is shown, by digest")

	// Defining it again without fields clears them, as for every other part
	// of a definition.
	again, err := s.W.Kernel.Actions.Define(t.Owner, s.withFields("refunds.issue"))
	s.Require().NoError(err)
	s.Require().Empty(again.Fields)
	s.Require().NotContains(s.lastEvent(t.Owner, again), "fieldsSha256")
	listed, err := s.W.Kernel.Actions.List(t.Owner, false)
	s.Require().NoError(err)
	s.Require().Len(listed, 1)
	s.Require().Empty(listed[0].Fields)

	// A reviewer does not define fields.
	_, err = s.W.Kernel.Actions.Define(t.Reviewer, s.withFields("refunds.issue", fields...))
	s.code(err, fault.PermissionDenied)
}

func (s *FieldsSuite) Test_FieldsThatBreakTheRulesAreRefused() {
	t := s.W.NewTenant(s.T(), "Acme")
	many := make([]actions.Field, actions.MaxFields+1)
	for i := range many {
		many[i] = actions.Field{Path: "f" + strings.Repeat("x", i%60) + string(rune('a'+i%26)) + "_" + string(rune('a'+i/26)), Label: "F"}
	}
	for name, test := range map[string]struct {
		fields []actions.Field
		says   string
	}{
		"too many":           {many, "at most 50 fields"},
		"an empty path":      {[]actions.Field{{Path: "", Label: "X"}}, "dotted keys"},
		"a path with dashes": {[]actions.Field{{Path: "order-id", Label: "X"}}, "dotted keys"},
		"a path too deep":    {[]actions.Field{{Path: "a.b.c.d.e.f.g.h.i", Label: "X"}}, "dotted keys"},
		"a path twice":       {[]actions.Field{{Path: "a", Label: "X"}, {Path: "a", Label: "Y"}}, "shown twice"},
		"no label":           {[]actions.Field{{Path: "a", Label: "  "}}, "needs a label"},
		"a label too long":   {[]actions.Field{{Path: "a", Label: strings.Repeat("x", 81)}}, "needs a label"},
		"a link to anywhere": {[]actions.Field{{Path: "a", Label: "X", Link: "https://{value}/orders"}}, "one {value}"},
		"no placeholder":     {[]actions.Field{{Path: "a", Label: "X", Link: "https://shop.example/orders"}}, "one {value}"},
		"two placeholders":   {[]actions.Field{{Path: "a", Label: "X", Link: "https://shop.example/{value}/{value}"}}, "one {value}"},
		"in the fragment":    {[]actions.Field{{Path: "a", Label: "X", Link: "https://shop.example/orders#{value}"}}, "one {value}"},
		"in the user part":   {[]actions.Field{{Path: "a", Label: "X", Link: "https://{value}@shop.example/"}}, "one {value}"},
		"not http":           {[]actions.Field{{Path: "a", Label: "X", Link: "javascript:{value}"}}, "one {value}"},
	} {
		_, err := s.W.Kernel.Actions.Define(t.Owner, s.withFields("refunds.issue", test.fields...))
		s.code(err, fault.InvalidArgument)
		s.Require().ErrorContains(err, test.says, name)
	}
	_, err := s.W.Kernel.Actions.Get(t.Owner, "refunds.issue")
	s.code(err, fault.NotFound)
}

// The database holds the same rules, for a write that does not go through
// the service.
func (s *FieldsSuite) Test_TheDatabaseRefusesFieldsPastTheService() {
	t := s.W.NewTenant(s.T(), "Acme")
	_, err := s.W.Kernel.Actions.Define(t.Owner, s.withFields("refunds.issue"))
	s.Require().NoError(err)
	for _, fields := range []string{
		`{}`, `[1]`, `[{"path":"a"}]`, `[{"label":"A"}]`, `[{"path":"a","label":"A","extra":1}]`,
		`[{"path":1,"label":"A"}]`, `[{"path":"a","label":""}]`, `[{"path":"a-b","label":"A"}]`,
		`[{"path":"a","label":"A","link":"https://{value}/x"}]`, `[{"path":"a","label":"A","link":7}]`,
		`[{"path":"a","label":"A"},{"path":"a","label":"B"}]`,
		`[{"path":"a","label":"A","link":"https://shop.example/x/{value}#y"}]`,
	} {
		s.invalid(t.Owner, `UPDATE mandate.actions SET fields = $1::jsonb WHERE key = 'refunds.issue'`, fields)
	}
	s.Require().NoError(s.exec(t.Owner, `UPDATE mandate.actions SET fields = $1::jsonb WHERE key = 'refunds.issue'`,
		`[{"path":"order.id","label":"Order","link":"https://shop.example/orders/{value}"}]`), "a valid list is taken")
}

// The service and the database answer the same for every pattern and
// path, valid or not, made from a seed.
func (s *FieldsSuite) Test_TheServiceAndTheDatabaseAgreeOnLinksAndPaths() {
	cases, seed := testkit.RandomRun(s.T(), 2000)
	r := rand.New(rand.NewPCG(seed, seed^0x5eed)) //nolint:gosec // a test's generator
	links := make([]string, cases)
	paths := make([]string, cases)
	for i := range cases {
		links[i] = mutate(r, []string{
			"https://shop.example/orders/{value}", "http://10.0.0.1:8080/a?id={value}&x=1", "https://a.b/{value}",
			"https://shop.example/x/{value}/y?z=1",
		}[r.IntN(4)])
		paths[i] = mutate(r, []string{"order", "order.id", "a_b.c1._d", strings.Repeat("k", 64)}[r.IntN(4)])
	}
	rows, err := s.W.Pg.Owner.Query(context.Background(), `
		SELECT mandate.valid_field_link(l), mandate.valid_field_path(p)
		FROM unnest($1::text[], $2::text[]) WITH ORDINALITY AS t(l, p, i) ORDER BY t.i`, links, paths)
	s.Require().NoError(err)
	defer rows.Close()
	i, validLinks, validPaths := 0, 0, 0
	for rows.Next() {
		var link, path bool
		s.Require().NoError(rows.Scan(&link, &path))
		s.Require().Equal(actions.ValidLink(links[i]), link, "seed %d: the link %q", seed, links[i])
		s.Require().Equal(actions.ValidPath(paths[i]), path, "seed %d: the path %q", seed, paths[i])
		if link {
			validLinks++
		}
		if path {
			validPaths++
		}
		i++
	}
	s.Require().NoError(rows.Err())
	s.Require().Equal(cases, i)
	if cases >= 2000 {
		s.Require().Greater(validLinks, cases/10, "the cases hold valid links too")
		s.Require().Less(validLinks, cases*9/10, "and invalid ones")
		s.Require().Greater(validPaths, cases/10)
		s.Require().Less(validPaths, cases*9/10)
	}
}

// mutate changes a string a few times: a character inserted, removed or
// replaced, from an alphabet of what the rules are about. It works on
// characters, so the text stays UTF-8, and leaves out NUL, which Postgres
// text cannot hold.
func mutate(r *rand.Rand, text string) string {
	alphabet := []string{"{", "}", "{value}", "#", "?", "/", "@", ":", ".", " ", "\t", "\n", "é", "\x7f", "\u00a0", "a", "Z", "9", "_", "-", "%", "https://", "http:/"}
	b := []rune(text)
	for range r.IntN(4) {
		piece := []rune(alphabet[r.IntN(len(alphabet))])
		at := r.IntN(len(b) + 1)
		switch r.IntN(3) {
		case 0:
			b = append(b[:at], append(piece, b[at:]...)...)
		case 1:
			if at < len(b) {
				b = append(b[:at], b[at+1:]...)
			}
		default:
			if at < len(b) {
				b = append(b[:at], append(piece, b[at+1:]...)...)
			}
		}
	}
	return string(b)
}
