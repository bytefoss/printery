package clientip

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func must(s string) []netip.Prefix {
	p, err := ParsePrefixes(s)
	if err != nil {
		panic(err)
	}
	return p
}

func req(remote string, hdr ...string) *http.Request {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = remote
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Add(hdr[i], hdr[i+1])
	}
	return r
}

func TestClientIP(t *testing.T) {
	p := &Policy{Proxies: must("10.0.0.5, 127.0.0.1")}
	cases := []struct {
		name, remote string
		xff          []string
		want         string
	}{
		{"untrusted peer ignores XFF", "203.0.113.9:5000", []string{"1.2.3.4"}, "203.0.113.9"},
		{"trusted proxy, one hop", "10.0.0.5:5000", []string{"1.2.3.4"}, "1.2.3.4"},
		{"rightmost untrusted wins", "10.0.0.5:5000", []string{"6.6.6.6, 1.2.3.4, 127.0.0.1"}, "1.2.3.4"},
		{"multiple headers joined", "10.0.0.5:5000", []string{"6.6.6.6", "1.2.3.4"}, "1.2.3.4"},
		{"no XFF from proxy = invalid, never the proxy", "10.0.0.5:5000", nil, "invalid IP"},
		{"all hops trusted = invalid, never a proxy", "10.0.0.5:5000", []string{"127.0.0.1"}, "invalid IP"},
		{"garbage hop = invalid", "10.0.0.5:5000", []string{"1.2.3.4, nonsense"}, "invalid IP"},
		{"ipv4-mapped unmapped", "[::ffff:203.0.113.9]:1", nil, "203.0.113.9"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := req(c.remote)
			for _, x := range c.xff {
				r.Header.Add("X-Forwarded-For", x)
			}
			assert.Equal(t, c.want, p.ClientIP(r).String())
		})
	}
}

func TestHTTPS(t *testing.T) {
	p := &Policy{Proxies: must("10.0.0.5")}
	r := req("203.0.113.9:1")
	r.TLS = &tls.ConnectionState{}
	assert.True(t, p.HTTPS(r))
	assert.False(t, p.HTTPS(req("203.0.113.9:1", "X-Forwarded-Proto", "https")))
	assert.True(t, p.HTTPS(req("10.0.0.5:1", "X-Forwarded-Proto", "https")))
	assert.False(t, p.HTTPS(req("10.0.0.5:1", "X-Forwarded-Proto", "https", "X-Forwarded-Proto", "http")))
	var nilP *Policy
	assert.False(t, nilP.HTTPS(req("10.0.0.5:1", "X-Forwarded-Proto", "https")))
	assert.Equal(t, "10.0.0.5", nilP.ClientIP(req("10.0.0.5:1", "X-Forwarded-For", "1.2.3.4")).String())
	assert.False(t, nilP.Bypass(req("10.0.0.5:1")))
}

func TestBypassNeverForTunnelHeaders(t *testing.T) {
	p := &Policy{Networks: must("127.0.0.0/8, 192.168.1.0/24")}
	assert.True(t, p.Bypass(req("192.168.1.20:1")))
	for _, h := range []string{"Cf-Connecting-Ip", "Cf-Ray", "Tailscale-User-Login", "Tailscale-Funnel-Request"} {
		assert.False(t, p.Bypass(req("127.0.0.1:1", h, "x")), h)
	}
	assert.False(t, p.Bypass(req("203.0.113.9:1")))
	assert.False(t, (&Policy{}).Bypass(req("192.168.1.20:1")))
	withProxy := &Policy{Proxies: must("127.0.0.1"), Networks: must("127.0.0.0/8")}
	assert.False(t, withProxy.Bypass(req("127.0.0.1:1", "X-Forwarded-For", "garbage")))
	assert.False(t, withProxy.Bypass(req("127.0.0.1:1")), "a declared proxy that sends no XFF must not make visitors local")
}

func TestParsePrefixes(t *testing.T) {
	p, err := ParsePrefixes("")
	require.NoError(t, err)
	assert.Nil(t, p)
	p, err = ParsePrefixes("192.168.1.0/24, 10.0.0.7")
	require.NoError(t, err)
	assert.Equal(t, []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24"), netip.MustParsePrefix("10.0.0.7/32")}, p)
	p, err = ParsePrefixes("::1")
	require.NoError(t, err)
	assert.Equal(t, []netip.Prefix{netip.MustParsePrefix("::1/128")}, p)
	_, err = ParsePrefixes("10.0.0.0/33")
	assert.ErrorContains(t, err, "10.0.0.0/33")
	_, err = ParsePrefixes("lan")
	assert.ErrorContains(t, err, "lan")
}
