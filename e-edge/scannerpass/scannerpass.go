// Package scannerpass recognises the requests of the product's own vulnerability scanner
// (c-scanner), so the edge neither blocks nor records them (docs/delivery/management/
// 06-may-quet-thiet-ke.md, Q3).
//
// The scanner sends Header: "v1.<expiry>.<mac>", where expiry is a Unix time in seconds and mac is
// base64url (no padding) of HMAC-SHA256(key, "v1|<host>|<expiry>"), host in lower case without a
// port. A pass is good for one hostname and until its expiry; the edge refuses one that expires
// further ahead than MaxTTL, so a leaked header is not good for long. The format is pinned by
// contracts/scannerpass/vectors.json, which c-scanner's signer is tested against too.
//
// The key is the one thing that lets traffic past the WAF of every zone: it is held only by the
// scanner and the edge (SCANNER_BYPASS_KEYS), never by management, and rotates by listing the new
// key first and dropping the old one once every scanner signs with the new one.
package scannerpass

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"
	"time"
)

// Header carries the pass. The edge removes it before a request reaches the origin.
const Header = "X-Waf-Scanner"

// MaxTTL is the furthest ahead a pass may expire: the longest scan (60 minutes) plus a margin.
const MaxTTL = 2 * time.Hour

const version = "v1"

// Verifier checks passes against the configured keys.
type Verifier struct{ keys [][]byte }

// New builds a verifier; with no key, no request is ever a scanner's.
func New(keys []string) Verifier {
	v := Verifier{}
	for _, k := range keys {
		if k = strings.TrimSpace(k); k != "" {
			v.keys = append(v.keys, []byte(k))
		}
	}
	return v
}

// Enabled is true when at least one key is configured.
func (v Verifier) Enabled() bool { return len(v.keys) > 0 }

// Valid reports whether value is a current pass for host.
func (v Verifier) Valid(value, host string, now time.Time) bool {
	if len(v.keys) == 0 || value == "" {
		return false
	}
	parts := strings.Split(value, ".")
	if len(parts) != 3 || parts[0] != version {
		return false
	}
	expiry, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return false
	}
	at := time.Unix(expiry, 0)
	if !at.After(now) || at.After(now.Add(MaxTTL)) {
		return false
	}
	mac, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	for _, key := range v.keys {
		if hmac.Equal(mac, sum(key, host, expiry)) {
			return true
		}
	}
	return false
}

func sum(key []byte, host string, expiry int64) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(version + "|" + strings.ToLower(host) + "|" + strconv.FormatInt(expiry, 10)))
	return h.Sum(nil)
}
