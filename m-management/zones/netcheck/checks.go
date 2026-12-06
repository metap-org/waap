// Layer: APP · outbound call. DNS routing, domain ownership and the origin check: what needs the network.

// Package netcheck is everything the zones domain asks the outside world: the DNS a customer set
// (verifyDns, zone and domain), whether their origin answers (TestOrigin, ProbeOrigin) and the
// hostname lookup of onboarding. Every address it dials goes through outbound.go, which refuses
// private ones unless the dev flag is set.
package netcheck

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"github.com/metap-org/metap/pkg/crud"
	"github.com/metap-org/metap/pkg/kit/errcode"
	"github.com/metap-org/waap/model"
)

// probeTimeout bounds one DNS or origin probe.
const probeTimeout = 10 * time.Second

// dnsLookup answers one DoH question, returning every answer record's data string.
func (c Config) dnsLookup(name, recordType string) []string {
	u, err := url.Parse(c.DoHURL)
	if err != nil {
		return nil
	}
	q := u.Query()
	q.Set("name", name)
	q.Set("type", recordType)
	u.RawQuery = q.Encode()
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		return nil
	}
	req.Header.Set("accept", "application/dns-json")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var body struct {
		Answer []struct {
			Data string `json:"data"`
		} `json:"Answer"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil
	}
	out := make([]string, 0, len(body.Answer))
	for _, a := range body.Answer {
		// DoH returns TXT strings wrapped in quotes; a CNAME comes back with a trailing dot.
		// Normalising both here keeps the comparison below about content.
		d := trimOneLayer(a.Data, '"')
		for len(d) > 0 && d[len(d)-1] == '.' {
			d = d[:len(d)-1]
		}
		out = append(out, d)
	}
	return out
}

func trimOneLayer(s string, c byte) string {
	for len(s) > 0 && s[0] == c {
		s = s[1:]
	}
	for len(s) > 0 && s[len(s)-1] == c {
		s = s[:len(s)-1]
	}
	return s
}

// ZoneDNSCheck is what verifyDns on a zone answers.
type ZoneDNSCheck struct {
	Zone      crud.RecordDto `json:"zone"`
	DNSRouted bool           `json:"dnsRouted"`
	Checked   map[string]any `json:"checked"`
}

// CheckRouting asks DNS whether hostname is pointed at the edge: the informational routing check.
// It never gates activation. checked is what was looked at, for the answer.
func (c Config) CheckRouting(hostname string) (routed bool, checked map[string]any) {
	cname := c.dnsLookup(hostname, "CNAME")
	return routesToEdge(cname, c.EdgeCNAMETarget), map[string]any{"cname": cname, "expectedTarget": c.EdgeCNAMETarget}
}

// routesToEdge reports whether one of the CNAME answers ends in the edge's target.
func routesToEdge(cname []string, target string) bool {
	for _, c := range cname {
		if hasSuffix(c, target) {
			return true
		}
	}
	return false
}

func hasSuffix(s, suffix string) bool {
	return len(s) >= len(suffix) && s[len(s)-len(suffix):] == suffix
}

// CheckOwnership asks the outside world whether the domain's owner placed expectedToken where only
// they could: a TXT record under _waf-verify, or a file served over HTTP. It reports what it
// looked at either way, and refuses a method it does not know.
func (c Config) CheckOwnership(ctx context.Context, method, apexDomain, host, expectedToken string) (bool, map[string]any, error) {
	checked := map[string]any{"method": method, "expectedToken": expectedToken}
	switch method {
	case model.VerificationMethodHTTPFile:
		if expectedToken == "" {
			return false, checked, nil
		}
		found, detail, err := c.fetchVerificationFile(ctx, apexDomain, host, expectedToken)
		if err != nil {
			return false, nil, err
		}
		checked["file"] = detail
		return found, checked, nil
	case model.VerificationMethodDNSTxt:
		txt := c.dnsLookup("_waf-verify."+apexDomain, "TXT")
		checked["txt"] = txt
		return txtProves(txt, expectedToken), checked, nil
	default:
		return false, nil, crud.NewServiceErrorFields(http.StatusUnprocessableEntity, errcode.ValidationFailed,
			map[string][]string{"method": {"must be dnsTxt or httpFile"}})
	}
}

// txtProves reports whether one of the TXT answers is the expected token. An empty token proves nothing.
func txtProves(txt []string, expectedToken string) bool {
	if expectedToken == "" {
		return false
	}
	for _, t := range txt {
		if t == expectedToken {
			return true
		}
	}
	return false
}
