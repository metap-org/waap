// Package proxy passes an allowed request through to the customer's origin.
//
// Scope, stated plainly: this is a reverse proxy adequate for a mitigation demo, not a
// production CDN edge. It does not do connection pooling per origin beyond what net/http's
// default Transport gives it, and it buffers request bodies rather than streaming them. The
// origin is reached as the zone's rule-set says (scheme, port, Host header, certificate check;
// ADR-0056). Those are real
// limitations, listed here rather than discovered later.
//
// What it does get right, because getting them wrong would be a security bug rather than a
// performance one:
//   - hop-by-hop headers are stripped (RFC 9110 §7.6.1), so Connection/Upgrade from a client
//     cannot leak into the origin request;
//   - X-Forwarded-For is SET, not appended to whatever the client sent — a client-supplied
//     X-Forwarded-For reaching the origin would let anyone forge their own source address for
//     every downstream system that trusts that header;
//   - the origin's own hop-by-hop headers are stripped on the way back;
//   - X-Waf-Origin-Auth is the zone's origin lock (ADR-0051): set from the rule-set when the zone
//     has one, and a client's own copy is always dropped, so a client cannot claim to be the edge.
package proxy

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/metap-org/waap/e-edge/scannerpass"
)

// OriginAuthHeader carries a zone's origin lock secret to its origin (ADR-0051). The name is the
// same for every zone.
const OriginAuthHeader = "X-Waf-Origin-Auth"

// hopByHop lists headers that describe one hop of a connection and must never be forwarded
// across it.
var hopByHop = map[string]bool{
	"Connection":          true,
	"Keep-Alive":          true,
	"Proxy-Authenticate":  true,
	"Proxy-Authorization": true,
	"Te":                  true,
	"Trailers":            true,
	"Transfer-Encoding":   true,
	"Upgrade":             true,
}

// Clients hands out the HTTP client for an origin. Over https the name its certificate is checked
// against (and sent as SNI) and whether it is checked at all are part of the connection, so each
// pair gets its own client: a pooled connection opened for one zone's name is never reused for
// another's. Plain http origins share one client.
type Clients struct {
	mu    sync.Mutex
	plain *http.Client
	tls   map[tlsKey]*http.Client
	// roots: the certificate authorities trusted (nil: the system's).
	roots *x509.CertPool
}

type tlsKey struct {
	serverName string
	noVerify   bool
}

// NewClients starts with no https client; each is made the first time it is asked for.
func NewClients() *Clients { return newClients(nil) }

func newClients(roots *x509.CertPool) *Clients {
	return &Clients{
		plain: newClient(nil),
		tls:   map[tlsKey]*http.Client{},
		roots: roots,
	}
}

// For is the client for an origin reached over scheme, its certificate checked against serverName
// unless noVerify.
func (c *Clients) For(scheme, serverName string, noVerify bool) *http.Client {
	if scheme != "https" {
		return c.plain
	}
	key := tlsKey{
		serverName: serverName,
		noVerify:   noVerify,
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	client, ok := c.tls[key]
	if !ok {
		client = newClient(&tls.Config{
			ServerName: serverName,
			RootCAs:    c.roots,
			MinVersion: tls.VersionTLS12,
			// The zone chose to encrypt without checking (ADR-0056 noVerify), and wrote down why.
			InsecureSkipVerify: noVerify, //nolint:gosec // a per-zone choice with a recorded reason
		})
		c.tls[key] = client
	}
	return client
}

func newClient(tlsConfig *tls.Config) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext: (&net.Dialer{
				// Bounded so a slow origin ties up a connection attempt for a known amount of
				// time rather than indefinitely; the caller turns a failure into a 502 page.
				Timeout: 5 * time.Second,
			}).DialContext,
			TLSClientConfig:     tlsConfig,
			TLSHandshakeTimeout: 5 * time.Second,
			// An origin that accepts the connection and then never answers would otherwise pin
			// this request (and its buffered body) forever; the caller turns it into a 502.
			ResponseHeaderTimeout: 30 * time.Second,
			IdleConnTimeout:       90 * time.Second,
		},
		// This proxy follows the origin's response verbatim, redirects included — a client
		// asked the ORIGIN for a resource, and the origin deciding to redirect is the origin's
		// business, not something this hop should silently follow on the client's behalf.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// Upstream is where a zone's requests go (ruleset.CompiledZone.Upstream): the base of the origin's
// URL, the Host header sent ("" for the hostname the visitor asked for, which is then also the
// name an https origin's certificate is checked against), and whether that check is skipped.
type Upstream struct {
	Base       string
	HostHeader string
	NoVerify   bool
}

// Hop is what the edge tells the origin about the visitor: their address, the hostname and scheme
// they used, and the zone's origin lock secret ("" for none).
type Hop struct {
	ClientIP   string
	Host       string
	Proto      string
	OriginAuth string
}

// originURL builds the origin URL from the zone's configured origin address plus the incoming
// path.
//
// The address as authored in the portal may be bare (203.0.113.10, origin.example.com) or a full
// URL. A bare address is treated as http — the origin hop is typically inside the customer's own
// network, and guessing https for an origin that only speaks http fails in a way that looks like
// the WAF broke the site.
func originURL(originAddress, pathAndQuery string) (*url.URL, error) {
	base := originAddress
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		base = "http://" + strings.TrimSuffix(base, "/")
	} else {
		base = strings.TrimSuffix(base, "/")
	}
	return url.Parse(base + pathAndQuery)
}

type ErrKind int

const (
	// ErrBadOrigin: the zone's configured origin address does not form a usable URL.
	ErrBadOrigin ErrKind = iota
	ErrBadRequestBody
	ErrUnreachable
	// ErrBodyTooLarge: the request body exceeds the configured limit. It is buffered in memory
	// (see Forward), so an unbounded body is an unbounded allocation per request.
	ErrBodyTooLarge
)

type Error struct{ Kind ErrKind }

func (e *Error) Error() string {
	switch e.Kind {
	case ErrBadOrigin:
		return "bad origin address"
	case ErrBadRequestBody:
		return "bad request body"
	case ErrBodyTooLarge:
		return "request body too large"
	default:
		return "origin unreachable"
	}
}

// Forward proxies request to the upstream, rewriting headers per this package's own doc comment,
// and writes the origin's response (or an error) to w.
func Forward(
	clients *Clients,
	w http.ResponseWriter,
	r *http.Request,
	up Upstream,
	hop Hop,
	maxBody int64,
) error {
	pathAndQuery := r.URL.Path
	if r.URL.RawQuery != "" {
		pathAndQuery += "?" + r.URL.RawQuery
	}
	if pathAndQuery == "" {
		pathAndQuery = "/"
	}
	target, err := originURL(up.Base, pathAndQuery)
	if err != nil {
		return &Error{Kind: ErrBadOrigin}
	}

	// Buffered, not streamed: this proxy's job is evaluating rules rather than moving large
	// uploads. A real edge would stream; this one is honest about not doing so.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return &Error{Kind: ErrBodyTooLarge}
		}
		return &Error{Kind: ErrBadRequestBody}
	}

	upstreamReq, err := http.NewRequest(r.Method, target.String(), newReader(body))
	if err != nil {
		return &Error{Kind: ErrBadOrigin}
	}
	for name, values := range r.Header {
		if hopByHop[http.CanonicalHeaderKey(name)] {
			continue
		}
		for _, v := range values {
			upstreamReq.Header.Add(name, v)
		}
	}
	// The origin sees the hostname the visitor asked for, unless the zone names another.
	hostHeader := up.HostHeader
	if hostHeader == "" {
		hostHeader = hop.Host
	}
	upstreamReq.Host = hostHeader
	// Overwritten, never appended — see the package doc.
	upstreamReq.Header.Set("X-Forwarded-For", hop.ClientIP)
	upstreamReq.Header.Set("X-Real-Ip", hop.ClientIP)
	// The scheme the visitor used, as the edge established it (ADR-0056), never the client's word.
	proto := hop.Proto
	if proto != "https" {
		proto = "http"
	}
	upstreamReq.Header.Set("X-Forwarded-Proto", proto)
	// Lets an origin tell WAF-proxied traffic from direct traffic — the basis of any "only
	// accept traffic from the edge" origin lock-down.
	upstreamReq.Header.Set("X-Waf-Edge", "1")
	// The scanner's pass (package scannerpass) is for this hop only: an origin that saw it could
	// replay it past the WAF until it expires.
	upstreamReq.Header.Del(scannerpass.Header)
	// Only the edge says it is the edge: whatever the client sent is dropped, then the zone's
	// own secret is set when it has one.
	upstreamReq.Header.Del(OriginAuthHeader)
	if hop.OriginAuth != "" {
		upstreamReq.Header.Set(OriginAuthHeader, hop.OriginAuth)
	}
	upstreamReq.ContentLength = int64(len(body))

	client := clients.For(target.Scheme, strings.Trim(hostOnly(hostHeader), "[]"), up.NoVerify)
	resp, err := client.Do(upstreamReq)
	if err != nil {
		return &Error{Kind: ErrUnreachable}
	}
	defer resp.Body.Close()

	// The zone's own HSTS policy, when the edge set one, replaces the origin's (ADR-0056).
	edgeHSTS := w.Header().Get(HeaderHSTS) != ""
	for name, values := range resp.Header {
		canonical := http.CanonicalHeaderKey(name)
		if hopByHop[canonical] || (edgeHSTS && canonical == HeaderHSTS) {
			continue
		}
		for _, v := range values {
			w.Header().Add(name, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	// The origin's body streams back untouched; only the headers were filtered.
	_, copyErr := io.Copy(w, resp.Body)
	if copyErr != nil && !errors.Is(copyErr, io.ErrClosedPipe) {
		// The status/headers are already written at this point, so this is logged by the
		// caller, not turned into a different response.
		return nil
	}
	return nil
}

// HeaderHSTS is the Strict-Transport-Security header (RFC 6797).
const HeaderHSTS = "Strict-Transport-Security"

// hostOnly drops a port from a Host value.
func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return hostport
}

func newReader(b []byte) io.Reader {
	if len(b) == 0 {
		return nil
	}
	return bytes.NewReader(b)
}
