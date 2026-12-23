package rules

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestClientIPHeaderNames(t *testing.T) {
	for _, ok := range []string{"CF-Connecting-IP", "x-forwarded-for", "True-Client-IP", "Fastly-Client-IP"} {
		assert.Empty(t, CheckClientIPHeader(ok), ok)
	}
	assert.Contains(t, CheckClientIPHeader(""), "1 to 64")
	assert.Contains(t, CheckClientIPHeader(strings.Repeat("x", 65)), "1 to 64")
	assert.Contains(t, CheckClientIPHeader("X Real IP"), "header name")
	assert.Contains(t, CheckClientIPHeader("host"), "cannot carry")
	assert.Contains(t, CheckClientIPHeader("Authorization"), "cannot carry")
}

func TestTrustedRanges(t *testing.T) {
	assert.Nil(
		t,
		CheckTrustedRanges(
			[]string{"198.51.100.0/24", "2001:db8::/32", "203.0.113.9", " 8.0.0.0/8 "},
		),
	)
	got := CheckTrustedRanges([]string{
		"nope",
		"10.0.0.0/8",
		"127.0.0.1",
		"fe80::/64",
		"2.0.0.0/7",
		"2001::/15",
		"1.2.3.4/33",
		"::ffff:192.168.1.1",
		"172.0.0.0/8",
		"100.64.1.0/24",
	})
	assert.Len(t, got, 10)
	assert.Contains(t, got[0], "not an address")
	assert.Contains(t, got[1], "not a public range")
	assert.Contains(t, got[2], "not a public range")
	assert.Contains(t, got[3], "not a public range")
	assert.Contains(t, got[4], "wider than")
	assert.Contains(t, got[5], "wider than")
	assert.Contains(t, got[6], "not an address")
	assert.Contains(t, got[7], "not a public range")
	assert.Contains(t, got[8], "not a public range", "holds 172.16.0.0/12")
	assert.Contains(t, got[9], "not a public range", "carrier-grade NAT")

	many := make([]string, MaxTrustedRanges+1)
	for i := range many {
		many[i] = "203.0.113.9"
	}
	assert.Equal(t, []string{"at most 200 ranges"}, CheckTrustedRanges(many))
}
