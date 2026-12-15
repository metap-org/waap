package scan

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
)

// ErrTargetNotPublic: the target resolves to an address the scanner must not probe (D5): a scan
// of the operator's own network would turn the scanner into a tool against it.
var ErrTargetNotPublic = errors.New("target does not resolve to public addresses only")

// Resolver looks up a host's addresses (net.DefaultResolver satisfies it).
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// notPublic lists the special-purpose ranges netip's own predicates do not cover.
var notPublic = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), // carrier-grade NAT
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"), // NAT64: can reach any IPv4 address
	netip.MustParsePrefix("2001:db8::/32"),
}

// isPublic is true for a globally routable unicast address.
func isPublic(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() {
		return false
	}
	for _, p := range notPublic {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// checkPublic refuses a host that resolves to nothing, or to any address that is not public.
//
// nuclei resolves the host again itself, so a name whose records change between the two lookups
// (DNS rebinding) is not stopped by this alone; the scanner should also run where it can reach
// nothing but the internet (README).
func checkPublic(ctx context.Context, resolver Resolver, host string) error {
	addrs, err := resolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return fmt.Errorf("resolving %s: %w", host, err)
	}
	if len(addrs) == 0 {
		return fmt.Errorf("%w: %s has no address", ErrTargetNotPublic, host)
	}
	for _, a := range addrs {
		if !isPublic(a) {
			return fmt.Errorf("%w: %s is %s", ErrTargetNotPublic, host, a)
		}
	}
	return nil
}
