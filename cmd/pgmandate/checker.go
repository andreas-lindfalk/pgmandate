package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/andreas-lindfalk/pgmandate/internal/standin"
	"github.com/andreas-lindfalk/pgmandate/sign"
)

// checkerCommand runs the stand-in checker (docs/design-checker-standin.md):
// somewhere for an action's checks to be answered while you try rules on
// facts, from a file of records, with no code of your own. `checker key`
// makes its key and prints the public half to set on the action.
func checkerCommand(ctx context.Context, cfg config, args []string, out io.Writer) error {
	if len(args) > 0 && args[0] == "key" {
		return checkerKey(cfg, args[1:], out)
	}
	flags := flag.NewFlagSet("checker", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	addr := flags.String("addr", cfg.checkerAddr, "address to listen on")
	tenant := flags.String("tenant", "", "the tenant whose checks it answers")
	audiences := flags.String("audience", "", "comma separated check audiences of the actions that point here, as action define prints them")
	factsFile := flags.String("facts", "", "the file of records it answers from, read anew on every check")
	keyPath := flags.String("key-file", cfg.checkerKeyFile, "the file its own key is kept in; made once if it is not there")
	keyList := flags.String("keys", "", "comma separated public keys of pgmandate to trust, in standard base64")
	keysUrl := flags.String("keys-url", strings.TrimSuffix(cfg.publicUrl, "/")+"/.well-known/pgmandate-keys", "where to fetch pgmandate's published keys")
	brief := flags.Bool("brief", false, "print one line per check instead of the record answered")
	if err := flags.Parse(args); err != nil {
		return helpOr(err, "checker", flags, out)
	}
	tenantId, err := uuid.Parse(*tenant)
	if err != nil || len(splitList(*audiences)) == 0 || *factsFile == "" {
		return errors.New("checker needs -tenant, -audience and -facts: the tenant id, the check audiences of the actions that point here, and the file of records")
	}
	// The file is read on every check; read once now, so a file that is
	// not there or not what the stand-in reads is said before it listens.
	file, err := standin.Read(*factsFile)
	if err != nil {
		return err
	}
	// Only `checker key` makes the key: started somewhere else, or with
	// another file named, the stand-in would otherwise sign with a new key
	// the action does not trust, and say nothing.
	signer, _, err := checkerSigner(*keyPath, false)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("no key in %s: `pgmandate checker key` makes it and prints the public key to set on the action; name the file it made with -key-file", *keyPath)
	}
	if err != nil {
		return err
	}
	keys, err := receiverKeys(ctx, *keyList, *keysUrl)
	if err != nil {
		return err
	}
	var printing sync.Mutex
	handler, err := standin.New(standin.Config{
		// As it is written in an audience, whatever form it was typed in.
		TenantId: tenantId.String(), Audiences: splitList(*audiences), Keys: keys, Signer: signer, FactsFile: *factsFile,
		Report: func(e standin.Event) {
			printing.Lock()
			defer printing.Unlock()
			fmt.Fprint(out, describeCheck(time.Now(), e, *brief))
		},
	})
	if err != nil {
		return err
	}
	// Listening first: it says it listens only once it does.
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", *addr)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		_ = server.Shutdown(context.WithoutCancel(ctx))
	}()
	fmt.Fprintf(out, "checker listening on http://%s/\n", listener.Addr())
	fmt.Fprintf(out, "A stand-in, for trying rules on facts: it answers from %s, a file, as a replica's facts, never the system of record's. Not for production.\n", *factsFile)
	fmt.Fprintf(out, "key id %s (from %s)\n", signer.KeyId(), *keyPath)
	fmt.Fprintf(out, "public key %s\n", publicKeyText(signer))
	for _, audience := range splitList(*audiences) {
		if _, action, err := standin.ActionOf(audience); err == nil {
			if _, named := file[action]; !named {
				fmt.Fprintf(out, "note: %s has no records for %s yet: its checks get no answer until it has\n", *factsFile, action)
			}
		}
	}
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// checkerKey makes the stand-in's key if it is not there, and prints the
// public half an owner sets on the action. The key is made before the
// action is defined, and the audience the stand-in needs is printed after:
// this is the first of the three steps.
func checkerKey(cfg config, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("checker key", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	keyPath := flags.String("key-file", cfg.checkerKeyFile, "the file the stand-in checker's key is kept in; made once if it is not there")
	if err := flags.Parse(args); err != nil {
		return helpOr(err, "checker key", flags, out)
	}
	signer, made, err := checkerSigner(*keyPath, true)
	if err != nil {
		return err
	}
	public := publicKeyText(signer)
	fmt.Fprintf(out, "key file    %s (%s)\n", *keyPath, map[bool]string{true: "made now", false: "kept: it was there"}[made])
	fmt.Fprintf(out, "key id      %s\n", signer.KeyId())
	fmt.Fprintf(out, "public key  %s\n\n", public)
	fmt.Fprintf(out, "1. Set the public key on the action, with where the stand-in will listen. This prints the action's check audience:\n")
	fmt.Fprintf(out, "     pgmandate action define -tenant ID -as EMAIL -key a.b -facts-schema '{...}' -check-url http://%s/ -fact-keys %s\n", cfg.checkerAddr, public)
	fmt.Fprintf(out, "2. Start the stand-in with that audience and a file of records:\n")
	fmt.Fprintf(out, "     pgmandate checker -tenant ID -audience AUDIENCE -facts facts.json\n\n")
	fmt.Fprintf(out, "The key file is this checker's alone. When a real checker takes over, replace this public key on the action; do not add the new one beside it.\n")
	return nil
}

// checkerSigner reads the stand-in's key, or, when create is set, makes it
// once.
func checkerSigner(path string, create bool) (*sign.Signer, bool, error) {
	text, made, err := keyFileMade(path, create)
	if err != nil {
		return nil, false, fmt.Errorf("the checker's key file: %w", err)
	}
	seed, err := sign.ParseSeed(text)
	if err != nil {
		return nil, false, fmt.Errorf("the checker's key file %s: %w", path, err)
	}
	signer, err := sign.NewSigner(seed)
	return signer, made, err
}

// publicKeyText is a key's public half as action define -fact-keys takes it.
func publicKeyText(signer *sign.Signer) string {
	return sign.Publish(signer.PublicKey()).Keys[0].Public
}

// describeCheck says what became of one request to the stand-in. What a
// payload wrote, the value that picked a record among it, is the agent's:
// it is printed escaped, so it cannot write to the terminal.
func describeCheck(at time.Time, e standin.Event, brief bool) string {
	var b strings.Builder
	clock := at.Format("15:04:05")
	if e.Check == nil {
		fmt.Fprintf(&b, "%s  turned away a request: %s\n", clock, e.Detail)
		return b.String()
	}
	what := map[string]string{
		standin.Facts:   "facts",
		standin.Refused: "refused",
		standin.Failed:  "no answer",
	}[e.Outcome]
	fmt.Fprintf(&b, "%s  %-9s %-18s %s\n", clock, what, e.Check.Action, strconv.QuoteToGraphic(e.Detail))
	if brief {
		return b.String()
	}
	fmt.Fprintf(&b, "          check %s  proposal %s\n", e.Check.CheckId, e.Check.ProposalId)
	switch e.Outcome {
	case standin.Facts:
		var record bytes.Buffer
		text := strconv.QuoteToGraphic(string(e.Record))
		if err := json.Compact(&record, e.Record); err == nil {
			text = escapeJSONText(record.Bytes())
		}
		fmt.Fprintf(&b, "          %s\n", text)
	case standin.Failed:
		fmt.Fprintf(&b, "          pgmandate asks again until the check's time runs out: fix the file and it recovers\n")
	case standin.Refused:
		fmt.Fprintf(&b, "          final for this check: the proposal waits for a person\n")
	}
	b.WriteString("\n")
	return b.String()
}
