// Layer: APP · declared-action logic. metap serves POST /api/{entity}[/{id}]/actions/{action} and calls the handler registered in actions.go.

// Onboarding helpers (UC-20 to UC-24): what a hostname resolves to before a zone exists for it, how
// an origin is probed with its own protocol, port and host header, and the HTTP-file way of proving a
// domain is the customer's.
package netcheck

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/rules"
	"github.com/metap-org/waap/model"
)

// OriginSpec is how an origin is reached.
type OriginSpec struct {
	Address    string
	Protocol   string // "http" or "https"; empty means http, unless the address names a scheme
	Port       int    // 0 means the protocol's own
	HostHeader string // empty means the address
	// AuthKey, when set, is sent as the origin lock header, as the edge would.
	AuthKey string
	// NoVerify leaves an https origin's certificate unchecked, as the edge does for the zone's
	// noVerify mode (ADR-0056).
	NoVerify bool
}

// OriginSpecOf reads the origin settings off a zone's fields.
func OriginSpecOf(data action.Object) OriginSpec {
	addr, _ := jx.AsString(data[model.FieldOriginAddress])
	proto, _ := jx.AsString(data[model.FieldOriginProtocol])
	port, _ := jx.AsFloat(data[model.FieldOriginPort])
	host, _ := jx.AsString(data[model.FieldOriginHostHeader])
	mode, _ := jx.AsString(data[model.FieldOriginTLSMode])
	return OriginSpec{
		Address:    addr,
		Protocol:   proto,
		Port:       int(port),
		HostHeader: host,
		NoVerify:   mode == model.OriginTLSNoVerify,
	}
}

// originTarget works out the URL, and the host (for the Host header and TLS name) a spec reaches,
// the way the compiled rule-set does (model.ParseOrigin, ADR-0056).
func originTarget(spec OriginSpec) (target, host string, err error) {
	origin, err := model.ParseOrigin(spec.Address, spec.Protocol, spec.Port)
	if err != nil {
		return "", "", err
	}
	return origin.URL(), origin.Host, nil
}

// ProbeOrigin makes one request to the origin and reports whether it answered. It follows nothing and
// reaches only public addresses (outbound.go); an origin that answers with an error status still
// counts as reachable, since what is asked is whether the edge can talk to it.
func (c Config) ProbeOrigin(ctx context.Context, spec OriginSpec) map[string]any {
	target, host, err := originTarget(spec)
	if err != nil {
		return map[string]any{"reachable": false, "error": err.Error(), "latencyMs": 0, "url": ""}
	}
	hostHeader := spec.HostHeader
	if hostHeader == "" {
		hostHeader = host
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return map[string]any{
			"reachable": false,
			"error":     err.Error(),
			"latencyMs": 0,
			"url":       target,
		}
	}
	req.Host = hostHeader
	req.Header.Set("User-Agent", "waf-origin-check/1")
	if spec.AuthKey != "" {
		req.Header.Set(model.HeaderOriginAuth, spec.AuthKey)
	}
	started := time.Now()
	client := c.outboundClient(probeTimeout, hostHeader)
	if spec.NoVerify {
		// The zone chose to encrypt without checking (ADR-0056); the check does as the edge does.
		if t, ok := client.Transport.(*http.Transport); ok && t.TLSClientConfig != nil {
			t.TLSClientConfig.InsecureSkipVerify = true //nolint:gosec // the zone's recorded choice
		}
	}
	resp, err := client.Do(req)
	elapsed := time.Since(started).Milliseconds()
	if err != nil {
		return map[string]any{
			"reachable": false,
			"error":     err.Error(),
			"latencyMs": elapsed,
			"url":       target,
		}
	}
	defer resp.Body.Close()
	return map[string]any{
		"reachable": true,
		"status":    resp.StatusCode,
		"latencyMs": elapsed,
		"url":       target,
	}
}

// HostnameView is what the Add zone form shows under the hostname as it is typed.
type HostnameView struct {
	Hostname string   `json:"hostname"`
	A        []string `json:"a"`
	AAAA     []string `json:"aaaa"`
	CNAME    []string `json:"cname"`
	// PointsToEdge: the name already routes to this service (a CNAME at the edge target).
	PointsToEdge bool `json:"pointsToEdge"`
	// SuggestedOrigin is where the site is hosted today, to offer as the origin: the first address
	// the name resolves to, unless it already points at the edge (then there is nothing to suggest).
	SuggestedOrigin string `json:"suggestedOrigin,omitempty"`
	EdgeTarget      string `json:"edgeTarget"`
	// Warnings are codes the form translates: "unresolved" (nothing found), "pointsToEdge".
	Warnings []string `json:"warnings"`
}

// ResolveHostname normalises a typed hostname and says what it resolves to now (UC-20). A name that
// is not a valid hostname is a validation error naming the field.
func (c Config) ResolveHostname(ctx context.Context, typed string) (HostnameView, error) {
	host, err := rules.NormalizeHostname(typed)
	if err != nil {
		return HostnameView{}, action.Invalid(model.FieldHostname, err.Error())
	}
	lookupHost := strings.TrimPrefix(host, "*.") // a wildcard resolves through its domain
	view := HostnameView{
		Hostname:   host,
		EdgeTarget: c.EdgeCNAMETarget,
		Warnings:   []string{},
		A:          c.dnsLookup(lookupHost, "A"),
		AAAA:       c.dnsLookup(lookupHost, "AAAA"),
		CNAME:      c.dnsLookup(lookupHost, "CNAME"),
	}
	for _, c := range view.CNAME {
		if hasSuffix(c, view.EdgeTarget) {
			view.PointsToEdge = true
		}
	}
	switch {
	case view.PointsToEdge:
		view.Warnings = append(view.Warnings, "pointsToEdge")
	case len(view.A)+len(view.AAAA)+len(view.CNAME) == 0:
		view.Warnings = append(view.Warnings, "unresolved")
	case len(view.A) > 0:
		view.SuggestedOrigin = view.A[0]
	case len(view.AAAA) > 0:
		view.SuggestedOrigin = view.AAAA[0]
	case len(view.CNAME) > 0:
		view.SuggestedOrigin = view.CNAME[0]
	}
	return view, nil
}

// verificationURL is where the ownership file is fetched from; a variable so a test can point it at
// a local server (the real one is always plain HTTP on port 80).
var verificationURL = func(host, token string) string {
	return "http://" + host + "/.well-known/waf-verify/" + token
}

// fetchVerificationFile reads http://<host>/.well-known/waf-verify/<token> and reports whether its
// body is the token (UC-21, the HTTP-file way). The host must be the apex domain itself: it is what
// is being proved, and a customer cannot make this service fetch somewhere else.
func (c Config) fetchVerificationFile(
	ctx context.Context,
	apex, host, token string,
) (found bool, detail string, err error) {
	host = strings.ToLower(strings.TrimSpace(strings.TrimSuffix(host, ".")))
	if host == "" {
		host = apex
	}
	// The apex only: a name under it may be handed to somebody else (a hosted shop, a help desk), and
	// whoever serves that name must not be able to prove the whole domain.
	if host != apex {
		return false, "", action.Invalid(
			"host",
			"must be "+apex+"; to prove it without a site there, use the DNS TXT record",
		)
	}
	url := verificationURL(host, token)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false, "", err
	}
	resp, err := c.outboundClient(probeTimeout, "").Do(req)
	if err != nil {
		return false, err.Error(), nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Sprintf("the file answered %d", resp.StatusCode), nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	if strings.TrimSpace(string(body)) != token {
		return false, "the file does not contain the token", nil
	}
	return true, "", nil
}
