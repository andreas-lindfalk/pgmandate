package proposals

import (
	"encoding/hex"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A request without a case hashes as it did before cases existed, so a key
// an agent used under 0.3.x is still recognised as the same request; a case
// makes it another. The hashes are those main computed before this change.
func TestARequestWithoutACaseHashesAsBefore(t *testing.T) {
	payload := []byte(`{"order":"O-1","amount":12.50}`)
	at := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	hashed := func(h []byte, err error) string {
		t.Helper()
		require.NoError(t, err)
		return hex.EncodeToString(h)
	}

	plain := hashed(requestHash("refunds.issue", payload, nil, ""))
	require.Equal(t, "c9d7dfa8e5aff1ef35d4b3c512c4d075073e2e490567dea22dfa1382533c2d29", plain)
	asOf := hashed(requestHash("refunds.issue", payload, &at, ""))
	require.Equal(t, "91d30a247710d44d2efb343e34a1cba8aabf240a0c958743e5b918fe067507d1", asOf)
	none := hashed(noActionHash("refunds.issue", "already_done", ""))
	require.Equal(t, "f9f03bb2fae4358866a5765b8bdf7f1f59f00761a56586fa65cad6e45c41b00d", none)

	withCase := hashed(requestHash("refunds.issue", payload, nil, "ticket:1"))
	require.NotEqual(t, plain, withCase)
	require.NotEqual(t, withCase, hashed(requestHash("refunds.issue", payload, nil, "ticket:2")))
	require.NotEqual(t, asOf, hashed(requestHash("refunds.issue", payload, &at, "ticket:1")))
	require.NotEqual(t, none, hashed(noActionHash("refunds.issue", "already_done", "ticket:1")))
}

func TestACaseReferenceHasARunIdsForm(t *testing.T) {
	for _, good := range []string{"", "ticket:48211", "A-z_0.9:x", "a"} {
		require.NoError(t, checkCaseRef(good), good)
		require.NoError(t, checkCaseFilter(good), good)
	}
	for _, bad := range []string{" ", "ticket 1", "ticket/1", "tíck", "a\n", string(make([]byte, 101))} {
		require.Error(t, checkCaseRef(bad), "%q", bad)
		require.Error(t, checkCaseFilter(bad), "%q", bad)
	}
	long := make([]byte, 100)
	for i := range long {
		long[i] = 'a'
	}
	require.NoError(t, checkCaseRef(string(long)))
	require.Error(t, checkCaseRef(string(long)+"a"))
}
