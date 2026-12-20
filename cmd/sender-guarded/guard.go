package main

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"
)

// ErrBlocked says the address is one a delivery may not reach.
var ErrBlocked = errors.New("address blocked")

// NewWebhookClient returns the client every delivery goes out through.
func NewWebhookClient(timeout time.Duration, allowed []netip.Prefix) *http.Client {
	dialer := &net.Dialer{
		Timeout: timeout,
		// Runs after the name is resolved and before the connection is
		// made, with the address that is about to be dialled.
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !mayReach(ap.Addr(), allowed) {
				return fmt.Errorf("%w: %s", ErrBlocked, address)
			}
			return nil
		},
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:       nil, // through a proxy, the dialled address is the proxy's
			DialContext: dialer.DialContext,
		},
		// A redirect is an answer, not somewhere to go next.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// Ranges the netip helpers do not name, and no webhook should reach.
var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),     // "this network"
	netip.MustParsePrefix("100.64.0.0/10"), // shared address space
	netip.MustParsePrefix("192.0.0.0/24"),  // protocol assignments
	netip.MustParsePrefix("198.18.0.0/15"), // benchmarking
	netip.MustParsePrefix("240.0.0.0/4"),   // reserved and broadcast
	netip.MustParsePrefix("64:ff9b::/96"),  // NAT64: maps onto IPv4
}

// internal reports whether addr sits inside a network, not on the internet.
func internal(addr netip.Addr) bool {
	addr = addr.Unmap() // ::ffff:10.0.0.1 is 10.0.0.1
	if !addr.IsValid() || addr.IsLoopback() || addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() || addr.IsMulticast() || addr.IsUnspecified() {
		return true
	}
	for _, p := range reserved {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// mayReach reports whether a delivery may connect to addr. allowed lists
// the internal networks this deployment lets webhooks reach.
func mayReach(addr netip.Addr, allowed []netip.Prefix) bool {
	addr = addr.Unmap()
	if !internal(addr) {
		return true
	}
	for _, p := range allowed {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}
