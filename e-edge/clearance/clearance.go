// Package clearance implements the browser challenge: a proof-of-work puzzle, and the clearance
// cookie a client gets for solving it.
//
// Both are HMAC-SHA256 under ClearanceSecret over (purpose, zone, client ip, expiry, ...), so
// neither can be moved to another IP or zone, extended by editing the expiry, or turned into the
// other. No server-side state: any node of a fleet that shares the secret honours both.
//
// What it proves, and no more: the client spent CPU time on a puzzle this node picked. A client
// that only stores cookies and retries does not pass; a scripted client that solves the puzzle, or
// a headless browser, does. It is not proof of a human.
package clearance

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/bits"
	"strconv"
	"strings"
	"time"
)

func nowSecs() uint64 {
	return uint64(time.Now().Unix())
}

// mac is HMAC-SHA256 over the fields joined by "|". The first field names the purpose.
func mac(secret string, fields ...string) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(strings.Join(fields, "|")))
	return hex.EncodeToString(h.Sum(nil))
}

func same(a, b string) bool { return hmac.Equal([]byte(a), []byte(b)) }

func sign(secret, zoneID, clientIP string, expiresAt uint64) string {
	return mac(secret, "clearance", zoneID, clientIP, strconv.FormatUint(expiresAt, 10))
}

// Issue builds the Set-Cookie value handed out with a challenge page.
//
// HttpOnly so page scripts can't read it, SameSite=Lax so it survives a normal navigation back
// to the site, and Path=/ because a challenge clears the visitor for the whole zone.
func Issue(cookieName, secret, zoneID, clientIP string, ttl time.Duration) string {
	expiresAt := nowSecs() + uint64(ttl.Seconds())
	signature := sign(secret, zoneID, clientIP, expiresAt)
	return fmt.Sprintf("%s=%d.%s; Path=/; Max-Age=%d; HttpOnly; SameSite=Lax",
		cookieName, expiresAt, signature, int64(ttl.Seconds()))
}

// Verify reports whether the cookie this client presented is a valid, unexpired clearance for
// this zone and IP.
func Verify(cookieHeader, cookieName, secret, zoneID, clientIP string) bool {
	value, ok := cookieValue(cookieHeader, cookieName)
	if !ok {
		return false
	}
	expiresRaw, signature, found := strings.Cut(value, ".")
	if !found {
		return false
	}
	expiresAt, err := strconv.ParseUint(expiresRaw, 10, 64)
	if err != nil {
		return false
	}
	if expiresAt <= nowSecs() {
		return false
	}
	return same(sign(secret, zoneID, clientIP, expiresAt), signature)
}

// Difficulty bounds, in leading zero bits of the solution's SHA-256: each bit doubles the work.
const (
	MinDifficulty = 8
	MaxDifficulty = 24
)

// puzzleTTL is how long a client has to solve a puzzle and come back with the answer.
const puzzleTTL = 2 * time.Minute

// SolutionCookie names the cookie the challenge page puts its answer in.
func SolutionCookie(clearanceCookie string) string { return clearanceCookie + "_pow" }

func puzzleMAC(secret, zoneID, clientIP, expires, difficulty string) string {
	return mac(secret, "puzzle", zoneID, clientIP, expires, difficulty)
}

// NewPuzzle returns the token of a puzzle for this zone and client: "expiry.difficulty.mac". A
// solution is "token:n" whose SHA-256 starts with difficulty zero bits.
func NewPuzzle(secret, zoneID, clientIP string, difficulty int) string {
	expires := strconv.FormatUint(nowSecs()+uint64(puzzleTTL.Seconds()), 10)
	bitsText := strconv.Itoa(difficulty)
	return expires + "." + bitsText + "." + puzzleMAC(secret, zoneID, clientIP, expires, bitsText)
}

// VerifySolution reports whether the client presented a solved, unexpired puzzle this node (or one
// sharing its secret) issued to it, at least as hard as minDifficulty.
func VerifySolution(
	cookieHeader, clearanceCookie, secret, zoneID, clientIP string,
	minDifficulty int,
) bool {
	solution, ok := cookieValue(cookieHeader, SolutionCookie(clearanceCookie))
	if !ok || len(solution) > 256 {
		return false
	}
	token, answer, found := strings.Cut(solution, ":")
	if !found || answer == "" {
		return false
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	expiresAt, err := strconv.ParseUint(parts[0], 10, 64)
	if err != nil || expiresAt <= nowSecs() {
		return false
	}
	difficulty, err := strconv.Atoi(parts[1])
	if err != nil || difficulty < minDifficulty || difficulty > MaxDifficulty {
		return false
	}
	if !same(puzzleMAC(secret, zoneID, clientIP, parts[0], parts[1]), parts[2]) {
		return false
	}
	return leadingZeroBits(sha256.Sum256([]byte(solution))) >= difficulty
}

// Expire is the Set-Cookie value that drops a cookie.
func Expire(cookieName string) string { return cookieName + "=; Path=/; Max-Age=0; SameSite=Lax" }

func leadingZeroBits(sum [sha256.Size]byte) int {
	n := 0
	for _, b := range sum {
		if b != 0 {
			return n + bits.LeadingZeros8(b)
		}
		n += 8
	}
	return n
}

// cookieValue pulls one cookie out of a Cookie: header without a cookie-parsing dependency.
func cookieValue(header, name string) (string, bool) {
	for _, pair := range strings.Split(header, ";") {
		pair = strings.TrimSpace(pair)
		key, value, found := strings.Cut(pair, "=")
		if found && key == name {
			return value, true
		}
	}
	return "", false
}
