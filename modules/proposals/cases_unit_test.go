package proposals

import (
	"encoding/hex"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A request hashes as it did before cases existed, so a key an agent used
// under 0.3.x is still recognised as the same request, and a server of
// that release, during a deploy, recognises a repeat of one a newer server
// stored with its case. The case is compared beside the hash
// (Test_TheKeyNamesTheCaseToo). The hashes are those main computed before
// cases.
func TestARequestHashesAsBeforeCases(t *testing.T) {
	payload := []byte(`{"order":"O-1","amount":12.50}`)
	at := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	hashed := func(h []byte, err error) string {
		t.Helper()
		require.NoError(t, err)
		return hex.EncodeToString(h)
	}
	require.Equal(t, "c9d7dfa8e5aff1ef35d4b3c512c4d075073e2e490567dea22dfa1382533c2d29", hashed(requestHash("refunds.issue", payload, nil)))
	require.Equal(t, "91d30a247710d44d2efb343e34a1cba8aabf240a0c958743e5b918fe067507d1", hashed(requestHash("refunds.issue", payload, &at)))
	require.Equal(t, "f9f03bb2fae4358866a5765b8bdf7f1f59f00761a56586fa65cad6e45c41b00d", hashed(noActionHash("refunds.issue", "already_done")))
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
