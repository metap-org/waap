package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseOrigin(t *testing.T) {
	for _, tc := range []struct {
		address, protocol string
		port              int
		want              Origin
		url               string
	}{
		{"10.0.0.5", "", 0, Origin{Scheme: "http", Host: "10.0.0.5"}, "http://10.0.0.5/"},
		{"https://o.test/path", "", 0, Origin{Scheme: "https", Host: "o.test"}, "https://o.test/"},
		{"o.test:8443", "HTTPS", 0, Origin{Scheme: "https", Host: "o.test", Port: 8443}, "https://o.test:8443/"},
		{"http://o.test:80", "https", 443, Origin{Scheme: "https", Host: "o.test", Port: 443}, "https://o.test:443/"},
		{"[2001:db8::1]:8080", "", 0, Origin{Scheme: "http", Host: "2001:db8::1", Port: 8080}, "http://[2001:db8::1]:8080/"},
		{"2001:db8::1", "", 0, Origin{Scheme: "http", Host: "2001:db8::1"}, "http://[2001:db8::1]/"},
	} {
		got, err := ParseOrigin(tc.address, tc.protocol, tc.port)
		require.NoError(t, err, tc.address)
		assert.Equal(t, tc.want, got, tc.address)
		assert.Equal(t, tc.url, got.URL(), tc.address)
	}
	for _, bad := range []struct {
		address, protocol string
		port              int
	}{
		{"ftp://o.test", "", 0},
		{"", "", 0},
		{"o.test", "", 70000},
		{"o.test:x", "", 0},
		{"https://[]:443", "", 0},
	} {
		_, err := ParseOrigin(bad.address, bad.protocol, bad.port)
		assert.Error(t, err, bad.address)
	}
}
