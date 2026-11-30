package events

import (
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestParseHeadReadsWhatStringWrites(t *testing.T) {
	hash := strings.Repeat("ab", 32)
	head, err := ParseHead("12:" + strings.ToUpper(hash))
	require.NoError(t, err)
	require.Equal(t, Head{Seq: 12, Hash: hash}, head, "the hash is kept in lowercase")
	again, err := ParseHead(head.String())
	require.NoError(t, err)
	require.Equal(t, head, again)

	for _, text := range []string{
		"", hash, "12", "12:", ":" + hash, "0:" + hash, "-1:" + hash, "x:" + hash, "1.5:" + hash,
		"12:" + hash[:62], "12:" + hash + "00", "12:" + strings.Repeat("zz", 32), "12:" + hash + ":1",
		"+12:" + hash, "012:" + hash, " 12:" + hash + "x",
	} {
		_, err := ParseHead(text)
		require.Error(t, err, "%q", text)
	}
}

// rebuild recomputes every hash from index from on, as someone who owns the
// database and knows the hash function can, so that the chain verifies again.
func rebuild(t *testing.T, tenantId uuid.UUID, events []Exported, from int) []Exported {
	t.Helper()
	prev := genesisHash
	if from > 0 {
		var err error
		prev, err = hex.DecodeString(events[from-1].Hash)
		require.NoError(t, err)
	}
	for i := from; i < len(events); i++ {
		createdAt, err := time.Parse(time.RFC3339Nano, events[i].CreatedAt)
		require.NoError(t, err)
		hash, err := chainHash(tenantId, prev, Stored{
			Seq: events[i].Seq, Type: events[i].Type, ActorKind: events[i].ActorKind, ActorId: events[i].ActorId,
			SubjectId: events[i].SubjectId, RunId: events[i].RunId, Payload: events[i].Payload, CreatedAt: createdAt,
		})
		require.NoError(t, err)
		events[i].PrevHash, events[i].Hash = hex.EncodeToString(prev), hex.EncodeToString(hash)
		prev = hash
	}
	return events
}

func headOf(e Exported) Head {
	return Head{Seq: e.Seq, Hash: e.Hash}
}

// An event is edited and every hash after it recomputed. The chain verifies
// on its own; it no longer holds a head kept from after the edit, and still
// holds one from before it.
func TestARebuiltChainDoesNotHoldAKeptHead(t *testing.T) {
	tenantId := uuid.New()
	original := exportedChain(t, tenantId, 5)
	before, after := headOf(original[0]), headOf(original[2])

	rebuilt := exportedChain(t, tenantId, 5)
	rebuilt[1].Payload = []byte(`{"action":"tickets.refund","n":2}`)
	rebuilt = rebuild(t, tenantId, rebuilt, 1)
	_, err := VerifyExported(tenantId, rebuilt)
	require.NoError(t, err, "the rebuilt chain verifies on its own")

	_, err = VerifyExported(tenantId, rebuilt, after)
	require.ErrorIs(t, err, ErrHeadNotHeld)
	require.ErrorContains(t, err, "at seq 3 the chain has "+rebuilt[2].Hash+", not "+after.Hash)
	head, err := VerifyExported(tenantId, rebuilt, before)
	require.NoError(t, err, "a head kept from before the edit is still held")
	require.Equal(t, rebuilt[4].Hash, head)
}

// A chain cut short, or cut short and continued with other events, does not
// hold a head kept from its old end.
func TestAChainCutShortDoesNotHoldAKeptHead(t *testing.T) {
	tenantId := uuid.New()
	original := exportedChain(t, tenantId, 4)
	end := headOf(original[3])

	_, err := VerifyExported(tenantId, original[:3], end)
	require.ErrorIs(t, err, ErrHeadNotHeld)
	require.ErrorContains(t, err, "the chain ends at seq 3, before the kept head at seq 4")
	_, err = VerifyExported(tenantId, nil, end)
	require.ErrorIs(t, err, ErrHeadNotHeld, "an empty chain holds no head")
	_, err = VerifyExported(tenantId, original[:2], Head{Seq: 9, Hash: end.Hash}, end, Head{Seq: 3, Hash: original[2].Hash})
	require.ErrorContains(t, err, "the chain ends at seq 2, before the kept head at seq 3", "the first head missed is named, whatever the order")

	continued := exportedChain(t, tenantId, 4)
	continued[3].Type = "proposal.withdrawn"
	continued = rebuild(t, tenantId, continued, 3)
	_, err = VerifyExported(tenantId, continued)
	require.NoError(t, err)
	_, err = VerifyExported(tenantId, continued, end)
	require.ErrorIs(t, err, ErrHeadNotHeld)
}

// A chain that grew since a head was kept holds it, and holds every head kept
// along the way. Two kept heads that cannot both be held are a mistake in
// what was kept, not a broken chain.
func TestAGrownChainHoldsTheHeadsKeptAlongTheWay(t *testing.T) {
	tenantId := uuid.New()
	chain := exportedChain(t, tenantId, 6)
	upper := Head{Seq: 4, Hash: strings.ToUpper(chain[3].Hash)}
	head, err := VerifyExported(tenantId, chain, headOf(chain[1]), upper, headOf(chain[5]), headOf(chain[1]))
	require.NoError(t, err)
	require.Equal(t, chain[5].Hash, head)

	_, err = VerifyExported(tenantId, chain, headOf(chain[1]), Head{Seq: 2, Hash: chain[2].Hash})
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrHeadNotHeld)
	require.NotErrorIs(t, err, ErrBroken)
	require.ErrorContains(t, err, "two kept heads at seq 2")
	_, err = VerifyExported(tenantId, chain, Head{Seq: 2, Hash: "not hex"})
	require.Error(t, err)
}

// A broken chain is reported as broken, at its first broken event, before a
// kept head after it is looked at.
func TestABrokenChainIsBrokenBeforeAKeptHeadIsChecked(t *testing.T) {
	tenantId := uuid.New()
	chain := exportedChain(t, tenantId, 4)
	end := headOf(chain[3])
	chain[1].Payload = []byte(`{"action":"tickets.refund","n":2}`)
	_, err := VerifyExported(tenantId, chain, end)
	require.ErrorIs(t, err, ErrBroken)
	require.ErrorContains(t, err, "at seq 2")
}
