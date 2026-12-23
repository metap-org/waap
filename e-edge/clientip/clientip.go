// Package clientip works out who is really calling the edge. Every IP rule, rate limit and DDoS
// budget is keyed by this address, so nothing a caller can type may choose it.
package clientip

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/metap-org/metap/pkg/kit/httpx"
)

const forwardedFor = "X-Forwarded-For"

// Resolver answers the client address of a request. The zero value uses the TCP peer.
type Resolver struct {
	header  string
	trusted []netip.Prefix
}

// New builds a resolver from CLIENT_IP_HEADER (header, "" when unset) and TRUSTED_PROXIES (CIDRs
// or addresses). A header without a trusted proxy is refused: any caller can send a header, so it
// is evidence only when it comes from a proxy known to write it.
func New(header string, proxies []string) (Resolver, error) {
	trusted, err := httpx.ParseTrustedProxies(proxies)
	if err != nil {
		return Resolver{}, err
	}
	header = strings.TrimSpace(header)
	if header != "" && len(trusted) == 0 {
		return Resolver{}, fmt.Errorf(
			"CLIENT_IP_HEADER=%s needs TRUSTED_PROXIES: the addresses of the proxies in front of this node",
			header,
		)
	}
	return Resolver{
		header:  http.CanonicalHeaderKey(header),
		trusted: trusted,
	}, nil
}

// Of is the client's address: the TCP peer, unless the peer is a trusted proxy. Then
// X-Forwarded-For is read from the right, past every trusted proxy (what a caller put at the front
// of the list is never reached); any other header is taken as the one address that proxy wrote.
func (r Resolver) Of(req *http.Request) net.IP {
	peer := peerOf(req)
	if r.header == "" {
		return net.ParseIP(peer)
	}
	if r.header == forwardedFor {
		return net.ParseIP(httpx.ClientIP(req, r.trusted))
	}
	if !r.trusts(peer) {
		return net.ParseIP(peer)
	}
	// A header sent twice means somebody else wrote one of them, so neither is believed.
	values := req.Header.Values(r.header)
	if len(values) == 1 {
		if ip := net.ParseIP(strings.TrimSpace(values[0])); ip != nil {
			return ip
		}
	}
	return net.ParseIP(peer)
}

// Proto is the scheme the visitor used: "https" when the request came over TLS, or when a trusted
// proxy (the TLS terminator in front) says so in X-Forwarded-Proto; "http" otherwise. A caller
// cannot claim https by sending the header itself (ADR-0056).
func (r Resolver) Proto(req *http.Request) string {
	if req.TLS != nil {
		return "https"
	}
	if !r.trusts(peerOf(req)) {
		return "http"
	}
	// A chain of proxies may list one scheme per hop: the first is the visitor's.
	first, _, _ := strings.Cut(req.Header.Get("X-Forwarded-Proto"), ",")
	if strings.EqualFold(strings.TrimSpace(first), "https") {
		return "https"
	}
	return "http"
}

func (r Resolver) trusts(peer string) bool {
	addr, err := netip.ParseAddr(peer)
	return err == nil && contains(r.trusted, addr)
}

// Zone is a zone behind its own CDN (ADR-0054): the header the CDN writes the client's address in
// and the CDN's ranges.
type Zone struct {
	Header  string
	Trusted []netip.Prefix
}

// OfZone is the client's address for a request of zone (nil: a zone reached directly). First the
// address that connected to this node is found as Of does; when it is one of the zone's CDN
// ranges, the zone's header names the client: X-Forwarded-For read from the right past every
// trusted address (this node's proxies and the CDN's), any other header only as one address. fromCDN
// says the request came through the zone's CDN.
func (r Resolver) OfZone(req *http.Request, zone *Zone) (ip net.IP, fromCDN bool) {
	seen := r.Of(req)
	if zone == nil {
		return seen, false
	}
	addr, ok := netip.AddrFromSlice(seen)
	if !ok || !contains(zone.Trusted, addr) {
		return seen, false
	}
	header := http.CanonicalHeaderKey(zone.Header)
	if header == forwardedFor {
		if ip := r.rightmostUntrusted(req, zone.Trusted); ip != nil {
			return ip, true
		}
		return seen, true
	}
	values := req.Header.Values(header)
	if len(values) == 1 {
		if ip := net.ParseIP(strings.TrimSpace(values[0])); ip != nil {
			return ip, true
		}
	}
	return seen, true
}

// rightmostUntrusted walks X-Forwarded-For from the right and returns the first address neither
// this node's proxies nor the zone's CDN is; nil when there is none or an entry is not an address.
func (r Resolver) rightmostUntrusted(req *http.Request, cdn []netip.Prefix) net.IP {
	var entries []string
	for _, v := range req.Header.Values(forwardedFor) {
		entries = append(entries, strings.Split(v, ",")...)
	}
	for i := len(entries) - 1; i >= 0; i-- {
		addr, err := netip.ParseAddr(strings.TrimSpace(entries[i]))
		if err != nil {
			return nil
		}
		if contains(r.trusted, addr) || contains(cdn, addr) {
			continue
		}
		return net.IP(addr.Unmap().AsSlice())
	}
	return nil
}

func contains(ranges []netip.Prefix, addr netip.Addr) bool {
	addr = addr.Unmap()
	for _, p := range ranges {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

func peerOf(req *http.Request) string {
	host, _, err := net.SplitHostPort(req.RemoteAddr)
	if err != nil {
		return req.RemoteAddr
	}
	return host
}
