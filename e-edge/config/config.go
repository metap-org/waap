// Package config is edge node configuration, read once at boot from the environment.
//
// Reads through metap's stdlib-only pkg/kit/env, the one thing edge-plane may import from metap
// (depguard-enforced); it depends on nothing else from metap or control-plane.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"time"

	"github.com/metap-org/metap/pkg/kit/env"
	"github.com/metap-org/waap/e-edge/clearance"
)

type Config struct {
	ListenAddr string
	// RedisURL: where compiled rule-sets are read from. The only thing this process reads
	// config from — never management-plane.
	RedisURL string
	// RefreshInterval: how often the snapshot is refreshed. This value IS the
	// config-propagation SLA (10-30s in the architecture doc).
	RefreshInterval time.Duration
	// IngestURL: control-plane's ingest endpoint. Telemetry goes here, never to management-plane.
	IngestURL              string
	IngestToken            *string
	TelemetryBuffer        int
	TelemetryMaxBatch      int
	TelemetryFlushInterval time.Duration
	// ClientIPHeader: header carrying the client's real IP when this node sits behind another
	// proxy or an L4 load balancer. Unset by default, and that is the safe default: trusting a
	// client-supplied header would let anyone spoof their source IP past every IP rule and every
	// rate limit. It needs TrustedProxies, and is believed only from them (package clientip).
	ClientIPHeader *string
	// TrustedProxies: the CIDRs or addresses of the proxies in front of this node (TRUSTED_PROXIES).
	TrustedProxies []string
	// GeoCountryHeader: header carrying an already-resolved ISO-3166 country code. There is no
	// GeoIP database in this build; country rules simply never match unless something upstream
	// provides this.
	GeoCountryHeader *string
	ClearanceCookie  string
	ClearanceTTL     time.Duration
	// ClearanceSecret: secret the clearance cookie is keyed with. A per-node random default
	// means a restart invalidates outstanding clearances (a re-challenge, not an outage); set it
	// explicitly to share clearances across a fleet.
	ClearanceSecret string
	// ChallengeDifficulty: leading zero bits the challenge's proof of work asks for. Each bit
	// doubles the visitor's (and an attacker's) work.
	ChallengeDifficulty int
	// MaxRequestBodyBytes: largest request body the edge will buffer and forward; a larger one
	// is answered 413 without reaching the origin. The proxy holds the whole body in memory, so
	// this bounds memory per in-flight request.
	MaxRequestBodyBytes int64
	// ScannerBypassKeys: keys the product's own scanner signs its requests with (package
	// scannerpass). A request with a valid pass for its host is neither blocked nor recorded.
	// Empty (the default): no request is the scanner's.
	ScannerBypassKeys []string
	// ReportURL: the control plane's endpoint for a blocked visitor's report (REPORT_URL). Empty:
	// the block page offers no report form.
	ReportURL string
	// StatusURL: the control plane's endpoint for this node's status, the config version it runs
	// for each zone (STATUS_URL, UC-47). Empty: the node does not report, and no version is ever
	// marked rolled out while it is the only node.
	StatusURL string
	// StatusInterval: how often the node reports (STATUS_INTERVAL_SECONDS). The control plane
	// forgets a node silent for two minutes, so keep this well under that.
	StatusInterval time.Duration
	// NodeID: this node's name in its reports (NODE_ID); the hostname by default.
	NodeID string
}

func Load() Config {
	return Config{
		ListenAddr:             env.String("LISTEN_ADDR", "0.0.0.0:8080"),
		RedisURL:               env.String("REDIS_URL", "redis://localhost:6379"),
		RefreshInterval:        env.Seconds("REFRESH_INTERVAL_SECONDS", 10*time.Second),
		IngestURL:              env.String("INGEST_URL", "http://localhost:4100/ingest/events"),
		IngestToken:            env.Ptr("INGEST_TOKEN"),
		TelemetryBuffer:        env.Int("TELEMETRY_BUFFER", 10_000),
		TelemetryMaxBatch:      env.Int("TELEMETRY_MAX_BATCH", 100),
		TelemetryFlushInterval: env.Millis("TELEMETRY_FLUSH_MS", 2_000*time.Millisecond),
		ClientIPHeader:         env.Ptr("CLIENT_IP_HEADER"),
		TrustedProxies:         env.List("TRUSTED_PROXIES"),
		GeoCountryHeader:       env.Ptr("GEO_COUNTRY_HEADER"),
		ClearanceCookie:        env.String("CLEARANCE_COOKIE", "waf_clearance"),
		ClearanceTTL:           env.Seconds("CLEARANCE_TTL_SECONDS", 1_800*time.Second),
		ClearanceSecret:        env.String("CLEARANCE_SECRET", randomSecret()),
		ChallengeDifficulty: min(
			max(env.Int("CHALLENGE_DIFFICULTY", 16), clearance.MinDifficulty),
			clearance.MaxDifficulty,
		),
		MaxRequestBodyBytes: int64(env.Int("MAX_REQUEST_BODY_BYTES", 10<<20)),
		ScannerBypassKeys:   env.List("SCANNER_BYPASS_KEYS"),
		ReportURL:           env.String("REPORT_URL", ""),
		StatusURL: env.String(
			"STATUS_URL",
			"http://localhost:4100/ingest/status",
		),
		StatusInterval: env.Seconds("STATUS_INTERVAL_SECONDS", 30*time.Second),
		NodeID:         env.String("NODE_ID", hostname()),
	}
}

// hostname is the node's default name; "edge" when the system cannot say.
func hostname() string {
	name, err := os.Hostname()
	if err != nil || name == "" {
		return "edge"
	}
	return name
}

// randomSecret: node-local clearance-cookie signing key when none is configured. It must be
// unguessable — it is the HMAC key behind every clearance cookie — so it comes from crypto/rand
// (a timestamp-derived value, as this used to be, is brute-forceable offline from the node's
// approximate start time). Two nodes, or two runs, never accept each other's cookies; set
// CLEARANCE_SECRET to share one across nodes.
func randomSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand unavailable: " + err.Error())
	}
	return "edge-" + hex.EncodeToString(b)
}
