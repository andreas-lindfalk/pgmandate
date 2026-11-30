package events

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Head is a point in a tenant's chain: the event at Seq and its hash. The
// chain is tamper-evident to the application, but whoever owns the database
// can rebuild it so that it verifies again. A head kept somewhere the
// database's owner cannot reach shows that the chain up to it was not
// rebuilt: a rebuilt chain does not hold it.
type Head struct {
	Seq int64
	// Hash is the event's hash in lowercase hex.
	Hash string
}

// String writes a head as ParseHead reads it: seq:hash.
func (h Head) String() string {
	return strconv.FormatInt(h.Seq, 10) + ":" + h.Hash
}

// ParseHead reads a head written as seq:hash, with a sequence number from 1
// and the hash in hex.
func ParseHead(text string) (Head, error) {
	seqText, hashText, ok := strings.Cut(strings.TrimSpace(text), ":")
	seq, err := strconv.ParseInt(seqText, 10, 64)
	// Only the spelling String writes: no sign, no leading zeros.
	if !ok || err != nil || seq < 1 || strconv.FormatInt(seq, 10) != seqText {
		return Head{}, fmt.Errorf("a head is seq:hash, with a sequence number from 1: %q", text)
	}
	hash, err := hex.DecodeString(hashText)
	if err != nil || len(hash) != sha256.Size {
		return Head{}, fmt.Errorf("a head's hash is %d hex digits: %q", 2*sha256.Size, text)
	}
	return Head{Seq: seq, Hash: hex.EncodeToString(hash)}, nil
}

// ErrHeadNotHeld is returned when a chain does not hold a head that was
// kept: the event at its sequence number has another hash, or the chain
// ends before it.
var ErrHeadNotHeld = errors.New("the chain does not hold a kept head")

// holding checks, as a chain is walked, that it holds every kept head.
type holding map[int64][]byte

func newHolding(kept []Head) (holding, error) {
	h := holding{}
	for _, head := range kept {
		parsed, err := ParseHead(head.String())
		if err != nil {
			return nil, err
		}
		hash, _ := hex.DecodeString(parsed.Hash)
		if other, ok := h[parsed.Seq]; ok && !bytes.Equal(other, hash) {
			return nil, fmt.Errorf("two kept heads at seq %d with different hashes", parsed.Seq)
		}
		h[parsed.Seq] = hash
	}
	return h, nil
}

// at checks the event at seq, whose hash has been verified.
func (h holding) at(seq int64, hash []byte) error {
	if kept, ok := h[seq]; ok && !bytes.Equal(kept, hash) {
		return fmt.Errorf("%w: at seq %d the chain has %s, not %s", ErrHeadNotHeld, seq, hex.EncodeToString(hash), hex.EncodeToString(kept))
	}
	return nil
}

// end checks that a chain whose last event is at last reaches every kept
// head. A chain cut short, and rebuilt from there, does not. The first kept
// head it misses is named.
func (h holding) end(last int64) error {
	missed := int64(0)
	for seq := range h {
		if seq > last && (missed == 0 || seq < missed) {
			missed = seq
		}
	}
	if missed > 0 {
		return fmt.Errorf("%w: the chain ends at seq %d, before the kept head at seq %d", ErrHeadNotHeld, last, missed)
	}
	return nil
}
