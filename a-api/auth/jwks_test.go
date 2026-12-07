package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAKeySetThatCannotBeFetchedRefusesEveryToken(t *testing.T) {
	signer := newIssuer(t, "k1")
	token := signer.sign(t, "k1", nil)
	answer := func(status int, body string) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}))
		t.Cleanup(s.Close)
		return s.URL
	}
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	for want, url := range map[string]string{
		"missing protocol":   "://",
		"fetching JWKS: Get": closed.URL,
		"status 500":         answer(http.StatusInternalServerError, ""),
		"decoding JWKS":      answer(http.StatusOK, "not json"),
		"unknown signing key": answer(http.StatusOK, `{"keys":[
			{"kty":"RSA","kid":"k1"},
			{"kty":"OKP","crv":"Ed25519","kid":"k1","x":"!!!"},
			{"kty":"OKP","crv":"Ed25519","kid":"k1","x":"c2hvcnQ"}]}`),
	} {
		_, err := NewJWKSVerifier(url, time.Hour).Verify(context.Background(), token)
		assert.ErrorContains(t, err, want)
	}
}

func TestATokenWithoutAKeyIDIsRefused(t *testing.T) {
	signer := newIssuer(t, "k1")
	unsigned := jwt.NewWithClaims(jwt.SigningMethodEdDSA, jwt.MapClaims{})
	token, err := unsigned.SignedString(signer.keys["k1"])
	require.NoError(t, err)

	_, err = NewJWKSVerifier(signer.srv.URL, time.Hour).Verify(context.Background(), token)

	assert.ErrorContains(t, err, "no kid")
}

func TestAReadTokenWithoutZoneAccessIsRefused(t *testing.T) {
	signer := newIssuer(t, "k1")
	token := signer.sign(t, "k1", func(c jwt.MapClaims) { c["aud"] = ReadAudience })

	_, err := NewJWKSVerifier(signer.srv.URL, time.Hour).Verify(context.Background(), token)

	assert.ErrorContains(t, err, "no zoneAccess")
}

func TestTheMiddlewareAttachesTheCallerOrRefuses(t *testing.T) {
	signer := newIssuer(t, "k1")
	var seen string
	var status int
	h := Middleware(
		NewJWKSVerifier(signer.srv.URL, time.Hour),
		func(w http.ResponseWriter, s int, _, _ string) { status = s },
	)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		id, _ := FromContext(r.Context())
		seen = id.Subject
	}))
	call := func(header string) {
		seen, status = "", 0
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("Authorization", header)
		h.ServeHTTP(httptest.NewRecorder(), r)
	}

	call("")
	assert.Equal(t, http.StatusUnauthorized, status)
	call("Bearer junk")
	assert.Equal(t, http.StatusUnauthorized, status)
	call("Bearer " + signer.sign(t, "k1", nil))
	assert.Zero(t, status)
	assert.Equal(t, "user-1", seen)
}
