// Package egress is the HTTP client pgmandate calls other systems with: a
// receiver for a delivery, a checker for facts. It never follows a
// redirect, reads no proxy setting, and checks every address it connects to
// after the name is looked up, so a public name that points inward is
// refused too.
package egress

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
	"time"
)

// ErrBlocked is returned by the dialer for an address another system may
// not have.
var ErrBlocked = errors.New("the receiver's address is private or local")

// ErrPlain is an address on a public network without TLS: what is sent, and
// its signature, would cross the internet in the clear.
var ErrPlain = errors.New("the receiver is plain http on a public address; use https")

// NewClient makes the client. responseHeaderTimeout bounds the wait for an
// answer's headers. With allowPrivate, loopback, private and link-local
// addresses are allowed, for local development and an on-premise install.
func NewClient(allowPrivate bool, responseHeaderTimeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	if !allowPrivate {
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return ErrBlocked
			}
			ip, err := netip.ParseAddr(host)
			if err != nil {
				return ErrBlocked
			}
			if Blocked(ip) {
				return ErrBlocked
			}
			return nil
		}
	}
	return &http.Client{
		Transport:     &http.Transport{DialContext: dialer.DialContext, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: responseHeaderTimeout},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// CheckScheme refuses plain http unless private addresses are allowed:
// plain http is for local and private systems, which only an operator who
// allows them can use.
func CheckScheme(url string, allowPrivate bool) error {
	if !allowPrivate && !strings.HasPrefix(strings.ToLower(url), "https://") {
		return ErrPlain
	}
	return nil
}

// Blocked says whether another system may not live at an address: this
// machine, a private or link-local network, and the ranges that are not
// public addresses or that wrap an IPv4 address inside an IPv6 one.
func Blocked(ip netip.Addr) bool {
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	for _, prefix := range blockedPrefixes {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // "this network"
	netip.MustParsePrefix("100.64.0.0/10"),   // carrier-grade NAT
	netip.MustParsePrefix("192.0.0.0/24"),    // protocol assignments
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved
	netip.MustParsePrefix("64:ff9b::/96"),    // NAT64: an IPv4 address inside
	netip.MustParsePrefix("2002::/16"),       // 6to4: an IPv4 address inside
	netip.MustParsePrefix("2001:db8::/32"),   // documentation
	netip.MustParsePrefix("fec0::/10"),       // site-local, deprecated but still routed in places
	netip.MustParsePrefix("64:ff9b:1::/48"),  // local-use NAT64: an IPv4 address inside
	netip.MustParsePrefix("2001::/32"),       // Teredo: an IPv4 address inside
	netip.MustParsePrefix("::/96"),           // IPv4-compatible, deprecated: an IPv4 address inside
	netip.MustParsePrefix("::ffff:0:0:0/96"), // SIIT: an IPv4 address inside
	netip.MustParsePrefix("100::/64"),        // discard only
	netip.MustParsePrefix("192.88.99.0/24"),  // 6to4 relays, deprecated
	netip.MustParsePrefix("192.0.2.0/24"),    // documentation, used inside some private networks
	netip.MustParsePrefix("198.51.100.0/24"), // documentation
	netip.MustParsePrefix("203.0.113.0/24"),  // documentation
	netip.MustParsePrefix("3fff::/20"),       // documentation
}
