package scan

import (
	"context"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
)

// resolver answers from a map; a missing host is an error.
type resolver map[string][]string

var _ Resolver = resolver(nil)

func (r resolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	addrs, ok := r[host]
	if !ok {
		return nil, errBoom
	}
	out := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, netip.MustParseAddr(a))
	}
	return out, nil
}

func TestOnlyPublicTargetsAreScanned(t *testing.T) {
	r := resolver{
		"public.example.com": {"93.184.215.14", "2606:2800:21f:cb07:6820:80da:af6b:8b2c"},
		"none.example.com":   {},
	}
	assert.NoError(t, checkPublic(t.Context(), r, "public.example.com"))
	assert.ErrorIs(t, checkPublic(t.Context(), r, "none.example.com"), ErrTargetNotPublic)
	assert.ErrorIs(t, checkPublic(t.Context(), r, "missing.example.com"), errBoom)
	for _, a := range []string{
		"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254", "0.0.0.0",
		"100.64.0.1", "198.18.0.1", "203.0.113.5", "240.0.0.1", "224.0.0.1",
		"::1", "fd00::1", "fe80::1", "64:ff9b::a00:1", "2001:db8::1", "::ffff:10.0.0.1",
	} {
		r["mixed.example.com"] = []string{"93.184.215.14", a}
		assert.ErrorIs(t, checkPublic(t.Context(), r, "mixed.example.com"), ErrTargetNotPublic, a)
	}
}
