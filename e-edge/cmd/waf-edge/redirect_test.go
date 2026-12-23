package main

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestHTTPSURLStaysOnTheZonesHost(t *testing.T) {
	u, _ := url.Parse("http://shop.test:8080/a/b?x=1")
	got, ok := httpsURL("shop.test", u)
	assert.True(t, ok)
	assert.Equal(t, "https://shop.test/a/b?x=1", got)

	for _, host := range []string{"", "shop.test@evil.test", "evil.test/x", "a b", "shop.test:443"} {
		_, ok := httpsURL(host, u)
		assert.False(t, ok, host)
	}
}
