package broker

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/google/uuid"

	"github.com/andreas-lindfalk/pgmandate/examples/checker"
	"github.com/andreas-lindfalk/pgmandate/examples/webhook"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// Server is the broker's two doors for pgmandate: /deliver, where decided
// orders arrive, and /check, where it is asked for facts. Both verify that
// the request is pgmandate's, by its published keys, and meant for this
// broker, by the audiences Trust was given. Until Trust is called they
// answer nothing.
type Server struct {
	broker  *Broker
	keysUrl string
	signer  *sign.Signer

	receiver atomic.Pointer[webhook.Receiver]
	checker  atomic.Pointer[checker.Checker]
}

// NewServer makes the broker's doors, with a key of the broker's own to
// sign facts with. keysUrl is where pgmandate publishes its keys:
// <server>/.well-known/pgmandate-keys.
func NewServer(b *Broker, pgmandateUrl string) (*Server, error) {
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return nil, err
	}
	signer, err := sign.NewSigner(seed)
	if err != nil {
		return nil, err
	}
	return &Server{broker: b, keysUrl: strings.TrimSuffix(pgmandateUrl, "/") + "/.well-known/pgmandate-keys", signer: signer}, nil
}

// PublicKey is the half of the broker's key that Maya sets on the trade
// actions, so that pgmandate takes facts signed by this broker and no
// other.
func (s *Server) PublicKey() string {
	return base64.StdEncoding.EncodeToString(s.signer.PublicKey())
}

// Trust tells the broker which tenant and audiences it serves: each
// action's delivery audience and, for the trades, its check audience, as
// `pgmandate actions` shows them.
func (s *Server) Trust(ctx context.Context, tenantId uuid.UUID, deliveries, checks map[string]string) error {
	if len(deliveries) == 0 || len(checks) == 0 {
		return errors.New("broker: the audiences of the actions it serves are required")
	}
	keys, err := sign.Fetch(ctx, nil, s.keysUrl)
	if err != nil {
		return fmt.Errorf("broker: pgmandate's keys: %w", err)
	}
	receiver := webhook.NewReceiver(keys)
	receiver.Refresh = func(ctx context.Context) (sign.KeySet, error) { return sign.Fetch(ctx, nil, s.keysUrl) }
	receiver.Handle = s.broker.Deliver
	for _, audience := range deliveries {
		receiver.Trust(audience, tenantId)
	}
	c, err := checker.New(checker.Config{
		Audiences: checks, TenantId: tenantId.String(), Keys: keys, Signer: s.signer,
		// The broker's books are the record itself, not a copy of it.
		Source: sign.SourceSystemOfRecord, Facts: s.broker.Check,
	})
	if err != nil {
		return err
	}
	s.receiver.Store(receiver)
	s.checker.Store(c)
	return nil
}

// Handler serves both doors.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/deliver", func(w http.ResponseWriter, r *http.Request) {
		if receiver := s.receiver.Load(); receiver != nil {
			receiver.ServeHTTP(w, r)
			return
		}
		http.Error(w, "the broker has not been told its audiences yet", http.StatusServiceUnavailable)
	})
	mux.HandleFunc("/check", func(w http.ResponseWriter, r *http.Request) {
		if c := s.checker.Load(); c != nil {
			c.ServeHTTP(w, r)
			return
		}
		http.Error(w, "the broker has not been told its audiences yet", http.StatusServiceUnavailable)
	})
	return mux
}
