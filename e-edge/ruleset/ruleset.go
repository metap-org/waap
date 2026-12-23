// Package ruleset is the rule-set contract, as the edge sees it.
//
// This is a deliberate duplicate of control-plane/go/ruleset, not an oversight. Sharing it as a
// module would make edge-plane and control-plane one compilation unit and therefore one deploy
// cycle, which is the exact coupling the three-plane split exists to prevent. The contract is
// JSON on a Redis key — a wire format, like an HTTP API — and both sides owning their own parser
// for it is the normal shape for that, not duplication of logic.
//
// SchemaVersion is what keeps the two copies honest: a rule-set written by a newer control-plane
// than this binary understands is rejected wholesale and the previous snapshot is kept, so a
// contract change can never be half-applied at the edge.
//
// Note what is ABSENT here compared to the portal's model: no entity names, no workflow state
// machine, no tenant routing, no metap types at all. The edge knows hostnames, rules and actions.
// That is the whole vocabulary.
package ruleset

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// SchemaVersion is the highest rule-set schema this binary can read.
const SchemaVersion uint32 = 8

const ZoneIndexKey = "waf:zones"
const EpochKey = "waf:ruleset-epoch"

func ZoneKey(hostname string) string        { return fmt.Sprintf("waf:zone:%s", hostname) }
func ZoneVersionKey(hostname string) string { return fmt.Sprintf("waf:zone-version:%s", hostname) }

type Action string

const (
	ActionAllow     Action = "allow"
	ActionLog       Action = "log"
	ActionChallenge Action = "challenge"
	ActionBlock     Action = "block"
)

// EventName is what the portal calls this in waf.security_events.action. Allow never produces
// an event, so it has no name here beyond the fallback.
func (a Action) EventName() string {
	switch a {
	case ActionBlock:
		return "blocked"
	case ActionChallenge:
		return "challenged"
	default: // ActionAllow, ActionLog
		return "logged"
	}
}

func (a *Action) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	switch Action(s) {
	case ActionAllow, ActionLog, ActionChallenge, ActionBlock:
		*a = Action(s)
		return nil
	default:
		return fmt.Errorf("ruleset: unknown action %q", s)
	}
}

type Field string

const (
	FieldUriPath      Field = "uriPath"
	FieldUriQuery     Field = "uriQuery"
	FieldMethod       Field = "method"
	FieldHeader       Field = "header"
	FieldSourceIp     Field = "sourceIp"
	FieldSourceIpCidr Field = "sourceIpCidr"
	FieldCountry      Field = "country"
	FieldUserAgent    Field = "userAgent"
)

func (f *Field) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	switch Field(s) {
	case FieldUriPath,
		FieldUriQuery,
		FieldMethod,
		FieldHeader,
		FieldSourceIp,
		FieldSourceIpCidr,
		FieldCountry,
		FieldUserAgent:
		*f = Field(s)
		return nil
	default:
		return fmt.Errorf("ruleset: unknown field %q", s)
	}
}

type Op string

const (
	OpEq          Op = "eq"
	OpNotEq       Op = "notEq"
	OpContains    Op = "contains"
	OpNotContains Op = "notContains"
	OpStartsWith  Op = "startsWith"
	OpEndsWith    Op = "endsWith"
	OpIn          Op = "in"
	OpNotIn       Op = "notIn"
	OpContainsCi  Op = "containsCi"
	// OpRegex: value is a regex pattern (validated by the control-plane at compile time — an
	// invalid pattern never reaches the edge). The edge compiles patterns lazily, cached by
	// pattern text (regexcache), never on the per-request hot path itself.
	OpRegex Op = "regex"
)

func (o *Op) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	switch Op(s) {
	case OpEq,
		OpNotEq,
		OpContains,
		OpNotContains,
		OpStartsWith,
		OpEndsWith,
		OpIn,
		OpNotIn,
		OpContainsCi,
		OpRegex:
		*o = Op(s)
		return nil
	default:
		return fmt.Errorf("ruleset: unknown op %q", s)
	}
}

type Predicate struct {
	Field  Field    `json:"field"`
	Op     Op       `json:"op"`
	Value  *string  `json:"value,omitempty"`
	Values []string `json:"values,omitempty"`
	// Param is the header name for Field::Header, already lower-cased by the control-plane.
	Param *string `json:"param,omitempty"`
}

type MatchExprKind int

const (
	MatchAlways MatchExprKind = iota
	MatchPredicate
	MatchAll
	MatchAny
	MatchNot
)

type MatchExpr struct {
	Kind      MatchExprKind
	Predicate *Predicate
	Children  []MatchExpr
	Not       *MatchExpr
}

// UnmarshalJSON mirrors serde's default externally-tagged enum representation — the actual wire
// shape the control-plane (Rust or Go) publishes: a unit variant ("always") is a bare JSON
// string, every other variant is a single-key object keyed by its camelCase variant name.
func (m *MatchExpr) UnmarshalJSON(data []byte) error {
	var asString string
	if err := json.Unmarshal(data, &asString); err == nil {
		if asString != "always" {
			return fmt.Errorf("ruleset: unknown MatchExpr variant %q", asString)
		}
		*m = MatchExpr{Kind: MatchAlways}
		return nil
	}

	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return fmt.Errorf("ruleset: MatchExpr is neither a string nor an object: %w", err)
	}
	if len(object) != 1 {
		return fmt.Errorf(
			"ruleset: MatchExpr object must have exactly one key, got %d",
			len(object),
		)
	}

	if raw, ok := object["predicate"]; ok {
		var p Predicate
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		*m = MatchExpr{
			Kind:      MatchPredicate,
			Predicate: &p,
		}
		return nil
	}
	if raw, ok := object["all"]; ok {
		var children []MatchExpr
		if err := json.Unmarshal(raw, &children); err != nil {
			return err
		}
		*m = MatchExpr{
			Kind:     MatchAll,
			Children: children,
		}
		return nil
	}
	if raw, ok := object["any"]; ok {
		var children []MatchExpr
		if err := json.Unmarshal(raw, &children); err != nil {
			return err
		}
		*m = MatchExpr{
			Kind:     MatchAny,
			Children: children,
		}
		return nil
	}
	if raw, ok := object["not"]; ok {
		var inner MatchExpr
		if err := json.Unmarshal(raw, &inner); err != nil {
			return err
		}
		*m = MatchExpr{
			Kind: MatchNot,
			Not:  &inner,
		}
		return nil
	}
	return fmt.Errorf("ruleset: unrecognized MatchExpr key")
}

type RateLimit struct {
	Threshold     uint32 `json:"threshold"`
	WindowSeconds uint32 `json:"windowSeconds"`
}

type CompiledRule struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Priority is never read by package evaluate: priority ordering already happened at the
	// control-plane (rules arrive pre-sorted). Of RuleType only "ipAccessList" matters
	// (evaluate.InAccessList); otherwise both are there for a log line.
	RuleType string `json:"ruleType"`
	Action   Action `json:"action"`
	// LogOnly: the rule reports what it would do and never does it (ADR-0053). Schema 6.
	LogOnly   bool       `json:"logOnly,omitempty"`
	Priority  int64      `json:"priority"`
	MatchExpr MatchExpr  `json:"matchExpr"`
	RateLimit *RateLimit `json:"rateLimit,omitempty"`
}

// CompiledDdos is one DDoS policy, scoped. PathPrefix/HttpMethod both nil (or HttpMethod "any")
// means "applies to the whole zone".
type CompiledDdos struct {
	ID                   string  `json:"id"`
	Sensitivity          string  `json:"sensitivity"`
	Action               Action  `json:"action"`
	RequestRateThreshold uint32  `json:"requestRateThreshold"`
	BurstWindowSeconds   uint32  `json:"burstWindowSeconds"`
	PathPrefix           *string `json:"pathPrefix,omitempty"`
	HttpMethod           *string `json:"httpMethod,omitempty"`
	// Priority: already priority-sorted by the control-plane, same as CompiledRule above —
	// package evaluate walks CompiledZone.Ddos in order, it never sorts.
	Priority int64 `json:"priority"`
}

type CompiledZone struct {
	SchemaVersion uint32 `json:"schemaVersion"`
	ZoneID        string `json:"zoneId"`
	// TenantID is not read by any request-path logic (the edge never scopes anything by tenant —
	// that's a management-plane concept it deliberately doesn't know) or by cache/refresh logic. Kept
	// for wire-contract fidelity and debug logging.
	TenantID       string `json:"tenantId"`
	Hostname       string `json:"hostname"`
	OriginAddress  string `json:"originAddress"`
	Status         string `json:"status"`
	ProtectionMode string `json:"protectionMode"`
	ConfigVersion  int64  `json:"configVersion"`
	// UnderAttackUntil: until this time every request without a clearance is challenged, unless an
	// IP access list entry decides it. The edge compares the clock itself, so it ends on time even
	// when no newer rule-set arrives.
	UnderAttackUntil *time.Time `json:"underAttackUntil,omitempty"`
	// OriginAuth: the zone's origin lock secret (ADR-0051), sent to the origin as
	// X-Waf-Origin-Auth (package proxy). Empty: the zone has no lock. Schema 5.
	OriginAuth string `json:"originAuth,omitempty"`
	// ClientIP: the zone sits behind the customer's own CDN (ADR-0054). Nil: the address that
	// connected is the client. Schema 7.
	ClientIP *ClientIPSource `json:"clientIp,omitempty"`
	// Origin: how the origin is reached (ADR-0056). Nil: OriginAddress as before, http unless it
	// names a scheme. Schema 8.
	Origin *Origin `json:"origin,omitempty"`
	// HTTPS: what the zone does about HTTPS (ADR-0056). Nil: nothing. Schema 8.
	HTTPS *HTTPSSettings `json:"https,omitempty"`
	Ddos  []CompiledDdos `json:"ddos"`
	Rules []CompiledRule `json:"rules"`
	// CompiledAt: when the control-plane compiled this zone. Not read today; kept for the same
	// reason as TenantID above.
	CompiledAt string `json:"compiledAt"`
}

// Origin is how the origin is reached: scheme, host and port, the Host header it is sent (and, over
// https, the name its certificate is checked against and sent as SNI), and whether that check is
// made. An empty HostHeader means the hostname the visitor asked for.
type Origin struct {
	Scheme     string `json:"scheme"`
	Host       string `json:"host"`
	Port       int    `json:"port,omitempty"`
	HostHeader string `json:"hostHeader,omitempty"`
	TLSMode    string `json:"tlsMode,omitempty"`
}

// TLS modes toward the origin (ADR-0056).
const (
	// TLSStrict checks the origin's certificate; also what an empty mode means.
	TLSStrict = "strict"
	// TLSNoVerify encrypts without checking: a self-signed origin.
	TLSNoVerify = "noVerify"
)

// Base is the origin as "scheme://host[:port]", the part of its URL before the path.
func (o Origin) Base() string {
	host := o.Host
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]" // an IPv6 address
	}
	if o.Port != 0 {
		host += ":" + strconv.Itoa(o.Port)
	}
	return o.Scheme + "://" + host
}

// Upstream is where the zone's requests go: the base of the origin's URL, the Host header to send
// ("" for the visitor's hostname), and whether the origin's certificate is left unchecked.
func (z *CompiledZone) Upstream() (base, hostHeader string, noVerify bool) {
	if z.Origin == nil {
		return z.OriginAddress, "", false
	}
	return z.Origin.Base(), z.Origin.HostHeader, z.Origin.TLSMode == TLSNoVerify
}

// HTTPSSettings: redirect plain http requests to https, and the HSTS header sent on https ones.
type HTTPSSettings struct {
	Redirect bool  `json:"redirect,omitempty"`
	HSTS     *HSTS `json:"hsts,omitempty"`
}

// HSTS is the zone's Strict-Transport-Security policy (RFC 6797).
type HSTS struct {
	MaxAge            int64 `json:"maxAge"`
	IncludeSubdomains bool  `json:"includeSubdomains,omitempty"`
	Preload           bool  `json:"preload,omitempty"`
}

// Header is the Strict-Transport-Security value.
func (h HSTS) Header() string {
	v := "max-age=" + strconv.FormatInt(h.MaxAge, 10)
	if h.IncludeSubdomains {
		v += "; includeSubDomains"
	}
	if h.Preload {
		v += "; preload"
	}
	return v
}

// RedirectsToHTTPS says a plain http request of the zone is sent to https.
func (z *CompiledZone) RedirectsToHTTPS() bool { return z.HTTPS != nil && z.HTTPS.Redirect }

// HSTSHeader is the Strict-Transport-Security value for the zone's https responses, "" for none.
func (z *CompiledZone) HSTSHeader() string {
	if z.HTTPS == nil || z.HTTPS.HSTS == nil {
		return ""
	}
	return z.HTTPS.HSTS.Header()
}

// ClientIPSource is a zone behind its own CDN: the header the CDN writes the client's address in,
// the CDN's ranges (the provider's and the customer's, merged by the control plane), and whether a
// request that did not come through them is refused.
type ClientIPSource struct {
	Header  string   `json:"header"`
	Trusted []string `json:"trusted"`
	CDNOnly bool     `json:"cdnOnly,omitempty"`

	prefixes []netip.Prefix
}

// Prepare parses Trusted once, when the rule-set is loaded, so a request never parses a range. A
// range that does not parse fails the whole zone: half the ranges would believe the header from
// fewer CDN nodes than the customer declared, or the cache keeps the previous rule-set instead.
func (s *ClientIPSource) Prepare() error {
	if s == nil {
		return nil
	}
	if strings.TrimSpace(s.Header) == "" {
		return errors.New("clientIp: no header")
	}
	s.prefixes = make([]netip.Prefix, 0, len(s.Trusted))
	for _, raw := range s.Trusted {
		p, err := parsePrefix(raw)
		if err != nil {
			return fmt.Errorf("clientIp: trusted range %q: %w", raw, err)
		}
		s.prefixes = append(s.prefixes, p)
	}
	return nil
}

// Prefixes are the parsed Trusted ranges (after Prepare).
func (s *ClientIPSource) Prefixes() []netip.Prefix { return s.prefixes }

func parsePrefix(raw string) (netip.Prefix, error) {
	raw = strings.TrimSpace(raw)
	if strings.Contains(raw, "/") {
		p, err := netip.ParsePrefix(raw)
		return p.Masked(), err
	}
	a, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Prefix{}, err
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// Enforcing: whether the zone's own firewall rules act (ADR-0053). Monitor mode means "evaluate and
// report" for them: handled here rather than by the control-plane rewriting every action to Log,
// so telemetry can still report what WOULD have happened, which is the entire value of monitor
// mode to a customer deciding whether to enforce. DDoS policies and IP access lists do not wait
// for it (evaluate.Decision.EffectiveAction).
func (z CompiledZone) Enforcing() bool {
	return z.ProtectionMode == "enforce" && z.Status == "active"
}

// UnderAttack reports whether Under Attack mode applies at now. Unlike a rule it holds in monitor
// mode too: someone switched it on to stop traffic. A zone that is not active is left alone.
func (z CompiledZone) UnderAttack(now time.Time) bool {
	return z.Status == "active" && z.UnderAttackUntil != nil && now.Before(*z.UnderAttackUntil)
}
