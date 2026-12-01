// Package checker is a reference checker (docs/design-facts.md): an
// http.Handler to mount at the check URL of one or more actions, which
// answers pgmandate's checks with facts it signs. It imports only the sign
// package, and does, in this order, what a checker must before it reads
// anything:
//
//  1. verify the check's signature over the raw body, with pgmandate's
//     published keys and the check prefix of one of the audiences it is
//     configured with, and the timestamp within five minutes;
//  2. check the body is a check for that audience's action and its tenant,
//     which it is configured with and never takes from the request, with
//     the check id of the header, before its notAfter, and as of no time
//     in its future;
//  3. refuse a check id it has answered in the last ten minutes, twice the
//     time a check's timestamp may be off, so a captured request is not
//     answered twice;
//  4. read the facts (Facts, which the adopter writes), as of the time
//     asked for if any, and answer them signed with its own key, or a
//     signed refusal.
//
// It refuses anything else without answering facts, so it never tells its
// records to whoever can reach it. A check is read-only: Facts must have no
// effect, however often it is asked, and the payload in a check is the
// agent's, untrusted input.
package checker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/andreas-lindfalk/pgmandate/sign"
)

// Facts reads the facts for a check in the adopter's own records, as of
// check.AsOf when it is set. It returns the facts, which must fit the
// action's facts schema, or a refusal: a reason, a JSON object, for a
// payload that names nothing it holds, or a time it cannot answer for (as
// {"code": "no_as_of"}). An error, or neither facts nor a refusal, answers
// 500, with no facts, and pgmandate tries again.
type Facts func(ctx context.Context, check sign.Check) (facts any, refusal any, err error)

// Config is what a checker is configured with.
type Config struct {
	// Audiences are the check audiences of the actions it answers for, by
	// action key, as `pgmandate action define` prints them; TenantId is
	// their tenant. An audience is drawn anew when an action's check URL
	// changes or it is defined again after removal: the checker then
	// answers nothing for it until it is given the new one.
	Audiences map[string]string
	TenantId  string
	// Keys are pgmandate's published keys (sign.Fetch).
	Keys sign.KeySet
	// Signer is the checker's own key; its public key is the one the
	// owner sets on the action.
	Signer *sign.Signer
	// Source says what Facts reads: sign.SourceSystemOfRecord, or
	// sign.SourceReplica for a copy, such as an analytics store.
	Source string
	Facts  Facts
	// Now is the checker's clock; time.Now when nil.
	Now func() time.Time
}

// maxCheck is the most of a check that is read.
const maxCheck = 1 << 20

// Checker answers checks.
type Checker struct {
	cfg Config
	mu  sync.Mutex
	// answered holds the check ids answered, until they could no longer
	// verify.
	answered map[string]time.Time
}

// New makes a checker.
func New(cfg Config) (*Checker, error) {
	switch {
	case len(cfg.Audiences) == 0 || cfg.TenantId == "":
		return nil, errors.New("checker: at least one action's audience, and a tenant, are required")
	case len(cfg.Keys) == 0 || cfg.Signer == nil || cfg.Facts == nil:
		return nil, errors.New("checker: pgmandate's keys, a signer and Facts are required")
	case cfg.Source != sign.SourceSystemOfRecord && cfg.Source != sign.SourceReplica:
		return nil, errors.New("checker: the source is system_of_record or replica")
	}
	for key, audience := range cfg.Audiences {
		if key == "" || audience == "" {
			return nil, errors.New("checker: every action key has an audience")
		}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Checker{cfg: cfg, answered: map[string]time.Time{}}, nil
}

func (c *Checker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxCheck+1))
	if err != nil || len(body) > maxCheck {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	now := c.cfg.Now()
	// The signature names its audience, so it verifies under one of the
	// configured ones at most: the one it was signed for.
	key, audience := "", ""
	for k, a := range c.cfg.Audiences {
		if sign.VerifyCheck(c.cfg.Keys, a, r.Header.Get(sign.HeaderTimestamp), r.Header.Get(sign.HeaderSignature), body, now) == nil {
			key, audience = k, a
			break
		}
	}
	if audience == "" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	check, err := sign.ReadCheck(body, r.Header.Get(sign.HeaderCheckId), audience, c.cfg.TenantId, now)
	if err != nil || check.Action != key {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if !c.claim(check.CheckId, now) {
		w.WriteHeader(http.StatusConflict)
		return
	}
	facts, refusal, err := c.cfg.Facts(r.Context(), check)
	if err != nil || (facts == nil && refusal == nil) {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	checkedAt := c.cfg.Now().UTC().Truncate(time.Second)
	answer := sign.AnswerTo(check, sign.KindFacts, checkedAt)
	if refusal != nil {
		answer.Kind = sign.KindRefused
		if answer.Reason, err = json.Marshal(refusal); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	} else {
		answer.Source = c.cfg.Source
		if answer.Facts, err = json.Marshal(facts); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
	out, err := json.Marshal(answer)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set(sign.HeaderFactsSignature, c.cfg.Signer.SignFacts(checkedAt, out))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

// claim records a check id as answered, or says it was. An id is kept for
// as long as a check carrying it could still verify.
func (c *Checker) claim(checkId string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, at := range c.answered {
		if now.Sub(at) > 2*sign.Tolerance {
			delete(c.answered, id)
		}
	}
	if _, seen := c.answered[checkId]; seen {
		return false
	}
	c.answered[checkId] = now
	return true
}
