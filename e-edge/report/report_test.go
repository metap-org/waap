package report

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func claims(now time.Time) Claims {
	return Claims{
		ZoneID: "zone-1",
		IP:     "203.0.113.7",
		Ray:    "18a2",
		Path:   "/login",
		Expiry: now.Add(TTL).Unix(),
	}
}

func TestATokenIsGoodOnlyForItsVisitorAndHour(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	token := Issue("s", claims(now))

	got, ok := Verify("s", token, "203.0.113.7", now)
	require.True(t, ok)
	assert.Equal(t, claims(now), got)

	_, ok = Verify("s", token, "198.51.100.1", now)
	assert.False(t, ok, "another address")
	_, ok = Verify("s", token, "203.0.113.7", now.Add(TTL+time.Second))
	assert.False(t, ok, "expired")
	_, ok = Verify("other", token, "203.0.113.7", now)
	assert.False(t, ok, "another fleet's secret")
	for name, bad := range map[string]string{
		"no dot":   strings.ReplaceAll(token, ".", ""),
		"tampered": "x" + token,
		"not b64":  "***." + sign("s", "***"),
		"not json": "bm90IGpzb24." + sign("s", "bm90IGpzb24"),
	} {
		_, ok := Verify("s", bad, "203.0.113.7", now)
		assert.False(t, ok, name)
	}
}

func TestAReportNeedsWords(t *testing.T) {
	c := claims(time.Now())
	r, err := New(c, "  logging in  ", " me@example.com ")
	require.NoError(t, err)
	assert.Equal(t, Report{
		ZoneID:      "zone-1",
		RayID:       "18a2",
		SourceIP:    "203.0.113.7",
		RequestPath: "/login",
		Description: "logging in",
		Contact:     "me@example.com",
	}, r)
	for name, in := range map[string][2]string{
		"empty":        {" ", ""},
		"long":         {strings.Repeat("a", MaxDescription+1), ""},
		"long contact": {"x", strings.Repeat("a", MaxContact+1)},
	} {
		_, err := New(c, in[0], in[1])
		assert.ErrorIs(t, err, ErrInvalid, name)
	}
}

func TestTheReportGoesToTheControlPlane(t *testing.T) {
	var token, body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token = r.Header.Get("x-waf-ingest-token")
		b := make([]byte, 1024)
		n, _ := r.Body.Read(b)
		body = string(b[:n])
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	secret := "t"
	s := Sender{
		URL:    server.URL,
		Token:  &secret,
		Client: http.DefaultClient,
	}
	require.NoError(t, s.Send(t.Context(), Report{RayID: "18a2"}))
	assert.Equal(t, "t", token)
	assert.Contains(t, body, `"rayId":"18a2"`)

	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer refusing.Close()
	s = Sender{
		URL:    refusing.URL,
		Client: http.DefaultClient,
	}
	assert.ErrorContains(t, s.Send(t.Context(), Report{}), "400")
	s.URL = "http://127.0.0.1:1"
	assert.Error(t, s.Send(t.Context(), Report{}))
	s.URL = "://bad"
	assert.Error(t, s.Send(t.Context(), Report{}))
}
