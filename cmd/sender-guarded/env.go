package main

import (
	"log"
	"net/netip"
	"os"
	"strings"
)

// allowedFromEnv reads WEBHOOK_ALLOW, a comma separated list of CIDRs,
// for example "10.96.0.0/12". Empty means no internal network is allowed.
func allowedFromEnv() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range strings.Split(os.Getenv("WEBHOOK_ALLOW"), ",") {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		p, err := netip.ParsePrefix(s)
		if err != nil {
			log.Fatalf("WEBHOOK_ALLOW: %v", err)
		}
		out = append(out, p)
	}
	return out
}
