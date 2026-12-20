package main

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestInternal(t *testing.T) {
	cases := map[string]bool{
		// internal
		"127.0.0.1":        true,
		"::1":              true,
		"10.0.0.5":         true,
		"172.16.0.1":       true,
		"192.168.1.1":      true,
		"169.254.169.254":  true, // cloud metadata
		"100.100.100.200":  true, // shared address space
		"::ffff:10.0.0.1":  true, // IPv4-mapped
		"64:ff9b::a00:5":   true, // NAT64 for 10.0.0.5
		"64:ff9b::808:808": true, // NAT64 for 8.8.8.8, blocked as a whole
		"fd00:ec2::254":    true, // unique local
		"0.0.0.0":          true,
		"224.0.0.1":        true,
		// public
		"8.8.8.8":         false,
		"2606:4700::1111": false,
	}
	for s, want := range cases {
		if got := internal(netip.MustParseAddr(s)); got != want {
			t.Errorf("internal(%s) = %v, want %v", s, got, want)
		}
	}
}

func helloServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("Hello from internal service"))
	}))
}

var loopbackOnly = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}

func TestLoopbackIsBlockedByDefault(t *testing.T) {
	s := helloServer()
	defer s.Close()

	_, err := NewWebhookClient(2*time.Second, nil).Get(s.URL)
	if !errors.Is(err, ErrBlocked) {
		t.Fatalf("want ErrBlocked, got %v", err)
	}
}

func TestAllowlistOpensANetwork(t *testing.T) {
	s := helloServer()
	defer s.Close()

	resp, err := NewWebhookClient(2*time.Second, loopbackOnly).Get(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	target := helloServer()
	defer target.Close()
	redirector := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusFound))
	defer redirector.Close()

	resp, err := NewWebhookClient(2*time.Second, loopbackOnly).Get(redirector.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("want the 302 returned as-is, got %d", resp.StatusCode)
	}
}

// Odd spellings of loopback must never reach the server. Depending on the
// resolver they either fail to resolve or resolve to 127.0.0.1 and get blocked
// at dial time. Both outcomes are fine, being reachable is not.
func TestOddSpellingsAreNotReachable(t *testing.T) {
	s := helloServer()
	defer s.Close()
	_, port, err := net.SplitHostPort(s.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	for _, host := range []string{"2130706433", "0x7f.0.0.1", "127.1"} {
		resp, err := NewWebhookClient(2*time.Second, nil).Get("http://" + host + ":" + port)
		if err == nil {
			resp.Body.Close()
			t.Errorf("%s was reachable", host)
			continue
		}
		t.Logf("%s -> %v", host, err)
	}
}
