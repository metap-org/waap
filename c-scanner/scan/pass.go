package scan

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"
	"time"
)

// PassHeader carries the scanner's pass: the edge (e-edge/scannerpass) neither blocks nor records
// a request with a valid one for its host. Format: contracts/scannerpass/README.md.
const PassHeader = "X-Waf-Scanner"

// passMaxTTL is the edge's limit on how far ahead a pass may expire (scannerpass.MaxTTL).
const passMaxTTL = 2 * time.Hour

// SignPass signs a pass for host, good until expiry.
func SignPass(key, host string, expiry time.Time) string {
	at := strconv.FormatInt(expiry.Unix(), 10)
	h := hmac.New(sha256.New, []byte(key))
	h.Write([]byte("v1|" + strings.ToLower(host) + "|" + at))
	return "v1." + at + "." + base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

// passExpiry is when a pass for a scan that must end by deadline expires: five minutes after it,
// within what the edge accepts.
func passExpiry(now time.Time, deadline time.Time, hasDeadline bool) time.Time {
	limit := now.Add(passMaxTTL - time.Minute)
	if !hasDeadline || deadline.Add(5*time.Minute).After(limit) {
		return limit
	}
	return deadline.Add(5 * time.Minute)
}
