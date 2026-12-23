package ruleset

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAClientIPSourceIsParsedOnceWhenLoaded(t *testing.T) {
	var none *ClientIPSource
	require.NoError(t, none.Prepare(), "a zone reached directly has nothing to parse")

	s := &ClientIPSource{
		Header:  "CF-Connecting-IP",
		Trusted: []string{"198.51.100.7/24", "2001:db8::/32", "203.0.113.9", "::ffff:192.0.2.1"},
	}
	require.NoError(t, s.Prepare())
	assert.Equal(t, []netip.Prefix{
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("203.0.113.9/32"),
		netip.MustParsePrefix("192.0.2.1/32"),
	}, s.Prefixes())

	assert.ErrorContains(
		t,
		(&ClientIPSource{Trusted: []string{"1.2.3.0/24"}}).Prepare(),
		"no header",
	)
	assert.ErrorContains(t,
		(&ClientIPSource{Header: "X", Trusted: []string{"1.2.3.0/24", "nope"}}).Prepare(), `"nope"`)
	assert.Error(t, (&ClientIPSource{Header: "X", Trusted: []string{"1.2.3.0/99"}}).Prepare())
}
