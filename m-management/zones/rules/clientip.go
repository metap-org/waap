// Layer: APP · pure business rules (the inner circle). Standard library only: no metap, HTTP or database. Enforced by .golangci.yml.

// What may be declared about a CDN in front of a zone (ADR-0054). The edge believes the header only
// from these ranges, so a range anybody can send from turns the header into an address anybody
// can choose.

package rules

import (
	"fmt"
	"net/http"
	"net/netip"
	"strings"
)

const (
	// MaxTrustedRanges bounds the ranges one zone (or one provider) declares.
	MaxTrustedRanges = 200
	maxHeaderLength  = 64
	// The widest range accepted: an IPv4 /8, an IPv6 /16.
	minPrefixV4 = 8
	minPrefixV6 = 16
)

// refusedHeaders cannot carry a client's address: they mean something else to the edge or the
// origin, or are about the connection itself.
var refusedHeaders = map[string]bool{
	"Host":                true,
	"Cookie":              true,
	"Authorization":       true,
	"Proxy-Authorization": true,
	"Connection":          true,
	"Keep-Alive":          true,
	"Transfer-Encoding":   true,
	"Te":                  true,
	"Trailer":             true,
	"Upgrade":             true,
	"Content-Length":      true,
	"Content-Type":        true,
}

// CheckClientIPHeader says what is wrong with a header name meant to carry the client's address, or
// returns "".
func CheckClientIPHeader(name string) string {
	if name == "" || len(name) > maxHeaderLength {
		return fmt.Sprintf("must be a header name of 1 to %d characters", maxHeaderLength)
	}
	for _, r := range name {
		if !isTokenChar(r) {
			return "must be a header name (letters, digits and !#$%&'*+-.^_`|~)"
		}
	}
	if refusedHeaders[http.CanonicalHeaderKey(name)] {
		return "cannot carry the client's address"
	}
	return ""
}

// CheckTrustedRanges lists what is wrong with each range a CDN connects from, one message per bad
// range, nil when all are acceptable: an address or CIDR, public, no wider than /8 (IPv4) or /16
// (IPv6), at most MaxTrustedRanges of them.
func CheckTrustedRanges(ranges []string) []string {
	var problems []string
	if len(ranges) > MaxTrustedRanges {
		problems = append(problems, fmt.Sprintf("at most %d ranges", MaxTrustedRanges))
	}
	for _, raw := range ranges {
		if problem := checkRange(strings.TrimSpace(raw)); problem != "" {
			problems = append(problems, fmt.Sprintf("%q %s", raw, problem))
		}
	}
	return problems
}

func checkRange(raw string) string {
	var prefix netip.Prefix
	if strings.Contains(raw, "/") {
		p, err := netip.ParsePrefix(raw)
		if err != nil {
			return "is not an address or a CIDR range"
		}
		prefix = p.Masked()
	} else {
		a, err := netip.ParseAddr(raw)
		if err != nil {
			return "is not an address or a CIDR range"
		}
		a = a.Unmap()
		prefix = netip.PrefixFrom(a, a.BitLen())
	}
	addr := prefix.Addr().Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() || overlapsReserved(prefix) {
		return "is not a public range"
	}
	if addr.Is4() && prefix.Bits() < minPrefixV4 || addr.Is6() && prefix.Bits() < minPrefixV6 {
		return fmt.Sprintf("is wider than /%d (IPv4) or /%d (IPv6)", minPrefixV4, minPrefixV6)
	}
	return ""
}

// reserved are ranges no CDN connects from over the internet; a public-looking range that covers
// part of one (172.0.0.0/8 holds 172.16.0.0/12) is refused too.
var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("224.0.0.0/3"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("ff00::/8"),
}

func overlapsReserved(p netip.Prefix) bool {
	for _, r := range reserved {
		if r.Overlaps(p) {
			return true
		}
	}
	return false
}

func isTokenChar(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	}
	return strings.ContainsRune("!#$%&'*+-.^_`|~", r)
}
