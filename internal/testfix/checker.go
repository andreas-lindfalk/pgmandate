package testfix

import (
	"context"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/andreas-lindfalk/pgmandate/examples/checker"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// Checker is a checker for tests: the reference checker (examples/checker)
// behind a server whose address an action names, answering with the facts
// a test sets, signed with its own key.
type Checker struct {
	Server *httptest.Server
	Signer *sign.Signer
	// Public is the checker's public key, as an owner sets it on an action.
	Public string
	// Calls counts the checks that reached it.
	Calls atomic.Int64

	mu        sync.Mutex
	tenant    uuid.UUID
	audiences map[string]string
	inner     http.Handler
	facts     checker.Facts
	source    string
	override  func(w http.ResponseWriter, r *http.Request, inner http.Handler)
	last      sign.Check
	clock     func() time.Time
}

// NewChecker starts a checker with a key drawn from fill, answering
// nothing until it trusts an audience; it stops when the test ends.
func NewChecker(tb testing.TB, fill byte) *Checker {
	tb.Helper()
	seed := make([]byte, 32)
	for i := range seed {
		seed[i] = fill + byte(i)
	}
	signer, err := sign.NewSigner(seed)
	if err != nil {
		tb.Fatalf("checker key: %v", err)
	}
	c := &Checker{Signer: signer, source: sign.SourceSystemOfRecord}
	c.Public = Publish(signer)
	c.Server = httptest.NewServer(c)
	tb.Cleanup(c.Server.Close)
	return c
}

// Publish is a key's public half as an owner sets it.
func Publish(s *sign.Signer) string {
	return sign.Publish(s.PublicKey()).Keys[0].Public
}

// Trust makes it answer checks for an action's check audience in a tenant,
// beside the actions it already answers for; a new audience for an action
// replaces its old one.
func (c *Checker) Trust(tb testing.TB, audience string, tenantId uuid.UUID) {
	tb.Helper()
	// pgm:<tenant>:<action key>:<random>
	parts := strings.Split(audience, ":")
	if len(parts) != 4 {
		tb.Fatalf("checker: %q is not a check audience", audience)
	}
	c.mu.Lock()
	if c.tenant != uuid.Nil && c.tenant != tenantId {
		c.mu.Unlock()
		tb.Fatalf("checker: it answers for tenant %s; make another checker for tenant %s", c.tenant, tenantId)
	}
	c.tenant = tenantId
	if c.audiences == nil {
		c.audiences = map[string]string{}
	}
	c.audiences[parts[2]] = audience
	audiences := maps.Clone(c.audiences)
	c.mu.Unlock()
	inner, err := checker.New(checker.Config{
		Audiences: audiences, TenantId: tenantId.String(), Keys: Keys, Signer: c.Signer, Source: c.source,
		Now: func() time.Time {
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.clock != nil {
				return c.clock()
			}
			return time.Now()
		},
		Facts: func(ctx context.Context, check sign.Check) (any, any, error) {
			c.mu.Lock()
			facts := c.facts
			c.last = check
			c.mu.Unlock()
			if facts == nil {
				return map[string]any{}, nil, nil
			}
			return facts(ctx, check)
		},
	})
	if err != nil {
		tb.Fatalf("checker: %v", err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.inner = inner
}

// Answer sets what the checker reads for each check.
func (c *Checker) Answer(facts checker.Facts) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.facts = facts
}

// Facts answers every check with the same facts.
func (c *Checker) Facts(facts map[string]any) {
	c.Answer(func(context.Context, sign.Check) (any, any, error) { return facts, nil, nil })
}

// Source sets what the checker says it read; call it before Trust.
func (c *Checker) Source(source string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.source = source
}

// Clock sets the checker's clock, such as one behind the server's; nil is
// time.Now.
func (c *Checker) Clock(clock func() time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clock = clock
}

// Override answers in place of the checker, with the checker at hand: for
// answers a reference checker never gives. Nil restores it.
func (c *Checker) Override(override func(w http.ResponseWriter, r *http.Request, inner http.Handler)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.override = override
}

// Last is the last check the checker read facts for.
func (c *Checker) Last() sign.Check {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last
}

func (c *Checker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.Calls.Add(1)
	c.mu.Lock()
	inner, override := c.inner, c.override
	c.mu.Unlock()
	if inner == nil {
		inner = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
	}
	if override != nil {
		override(w, r, inner)
		return
	}
	inner.ServeHTTP(w, r)
}
