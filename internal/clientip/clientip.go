// Package clientip decides who a request really comes from: the client IP behind trusted
// proxies, whether it arrived over HTTPS, and whether it may skip login (trusted network).
package clientip

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// ParsePrefixes reads a comma-separated CIDR list; a bare IP is a single-host prefix.
func ParsePrefixes(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, f := range strings.Split(s, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if strings.Contains(f, "/") {
			p, err := netip.ParsePrefix(f)
			if err != nil {
				return nil, fmt.Errorf("%q is not a CIDR like 192.168.1.0/24", f)
			}
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(f)
		if err != nil {
			return nil, fmt.Errorf("%q is not an IP address or CIDR", f)
		}
		a = a.Unmap()
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	return out, nil
}

// Policy holds the trusted proxies and trusted networks. A nil Policy trusts nothing.
type Policy struct {
	Proxies, Networks []netip.Prefix
}

func contains(ps []netip.Prefix, a netip.Addr) bool {
	for _, p := range ps {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func peer(r *http.Request) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	a, _ := netip.ParseAddr(host)
	return a.Unmap()
}

func (p *Policy) fromProxy(r *http.Request) bool {
	return p != nil && contains(p.Proxies, peer(r))
}

// ClientIP is the socket peer, or, behind a trusted proxy, the rightmost X-Forwarded-For hop
// that is not itself a trusted proxy. An unparsable hop, or no untrusted hop at all, gives the zero
// Addr, which matches nothing: a proxy is never mistaken for the visitor.
func (p *Policy) ClientIP(r *http.Request) netip.Addr {
	if !p.fromProxy(r) {
		return peer(r)
	}
	var hops []string
	for _, h := range r.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(h, ",")...)
	}
	for i := len(hops) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			return netip.Addr{}
		}
		ip := a.Unmap()
		if !contains(p.Proxies, ip) {
			return ip
		}
	}
	return netip.Addr{}
}

// HTTPS reports TLS on this connection, or X-Forwarded-Proto: https from a trusted proxy.
func (p *Policy) HTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if !p.fromProxy(r) {
		return false
	}
	v := r.Header.Values("X-Forwarded-Proto")
	return len(v) > 0 && strings.EqualFold(strings.TrimSpace(v[len(v)-1]), "https")
}

// tunnelHeaders mark a request that came through Cloudflare or Tailscale: never local.
var tunnelHeaders = []string{"Cf-Connecting-Ip", "Cf-Ray", "Tailscale-User-Login", "Tailscale-Funnel-Request"}

// Bypass reports whether the request may skip login as the trusted-network user.
func (p *Policy) Bypass(r *http.Request) bool {
	if p == nil || len(p.Networks) == 0 {
		return false
	}
	for _, h := range tunnelHeaders {
		if _, ok := r.Header[http.CanonicalHeaderKey(h)]; ok {
			return false
		}
	}
	ip := p.ClientIP(r)
	return ip.IsValid() && contains(p.Networks, ip)
}
