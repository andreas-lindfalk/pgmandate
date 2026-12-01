package egress

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBlockedAddresses(t *testing.T) {
	for address, blocked := range map[string]bool{
		"127.0.0.1": true, "10.1.2.3": true, "172.16.0.9": true, "192.168.1.1": true, "169.254.169.254": true,
		"100.64.0.1": true, "0.1.2.3": true, "198.18.0.1": true, "240.0.0.1": true, "192.0.0.8": true,
		"::1": true, "fc00::1": true, "fd12:3456::1": true, "fe80::1": true, "::ffff:127.0.0.1": true, "::ffff:10.0.0.1": true,
		"64:ff9b::a00:1": true, "2002:a00:1::1": true, "::": true, "fec0::1": true, "64:ff9b:1::a00:1": true, "2001:0:4136:e378::1": true,
		// IPv4 inside IPv6 in the older forms, and ranges that are not public.
		"::7f00:1": true, "::a00:1": true, "::ffff:0:7f00:1": true, "100::1": true, "192.88.99.1": true,
		"192.0.2.10": true, "198.51.100.7": true, "203.0.113.9": true, "3fff::1": true,
		"93.184.216.34": false, "8.8.8.8": false, "2606:2800:220:1::1": false, "::ffff:8.8.8.8": false,
	} {
		require.Equal(t, blocked, Blocked(netip.MustParseAddr(address)), address)
	}
}

// Plain http is refused unless private addresses are allowed.
func TestPlainHttpOnlyWherePrivateIsAllowed(t *testing.T) {
	require.ErrorIs(t, CheckScheme("http://checker.example/facts", false), ErrPlain)
	require.NoError(t, CheckScheme("https://checker.example/facts", false))
	require.NoError(t, CheckScheme("HTTPS://checker.example/facts", false))
	require.NoError(t, CheckScheme("http://10.0.0.5/facts", true))
}
