package httpserver

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"strings"
)

type clientIPKey struct{}

// ClientIP identifies the network peer used for rate limiting. The public
// listener can supply a verified client address when it is behind a proxy.
func ClientIP(r *http.Request) netip.Addr {
	if ip, ok := r.Context().Value(clientIPKey{}).(netip.Addr); ok {
		return ip
	}
	if ep, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
		return ep.Addr().Unmap().WithZone("")
	}
	ip, _ := netip.ParseAddr(r.RemoteAddr)
	return ip.Unmap().WithZone("")
}

// TrustedProxies contains the addresses of proxies that append their observed
// peer to X-Forwarded-For. Its zero value uses the direct network peer.
type TrustedProxies []netip.Prefix

func ParseTrustedProxies(entries []string) (TrustedProxies, error) {
	var proxies TrustedProxies
	for _, entry := range entries {
		value := strings.TrimSpace(entry)
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			ip, err := netip.ParseAddr(value)
			if err != nil || ip.Zone() != "" {
				return nil, errors.New("trusted-proxy requires an IP address or CIDR prefix")
			}
			prefix = netip.PrefixFrom(ip, ip.BitLen())
		}
		if prefix.Addr().Is4In6() {
			if prefix.Bits() < 96 {
				return nil, errors.New("invalid IPv4-mapped trusted-proxy prefix")
			}
			prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
		}
		proxies = append(proxies, prefix.Masked())
	}
	return proxies, nil
}

func (proxies TrustedProxies) contains(ip netip.Addr) bool {
	for _, prefix := range proxies {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

// Handler keeps the TCP peer in RemoteAddr for transport diagnostics. Only
// POST handlers use client-address rate limits. Cached article reads pass
// through without parsing headers or allocating a request context.
func (proxies TrustedProxies) Handler(next http.Handler) http.Handler {
	if len(proxies) == 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			peer := ClientIP(r)
			if ip := proxies.forwarded(peer, r.Header.Values("X-Forwarded-For")); ip != peer {
				r = r.WithContext(context.WithValue(r.Context(), clientIPKey{}, ip))
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (proxies TrustedProxies) forwarded(peer netip.Addr, lines []string) netip.Addr {
	current := peer
	hops := 0
	for i := len(lines) - 1; i >= 0; i-- {
		line := lines[i]
		for {
			// Each hop vouches only for its immediate predecessor. Ignore
			// everything to the left of the first untrusted address.
			if !proxies.contains(current) {
				return current
			}
			last := strings.LastIndexByte(line, ',')
			ip, err := netip.ParseAddr(strings.TrimSpace(line[last+1:]))
			if err != nil || ip.Zone() != "" || hops >= 32 {
				return peer
			}
			current = ip.Unmap()
			hops++
			if last < 0 {
				break
			}
			line = line[:last]
		}
	}
	return current
}

// ResolveClientIP applies the configured trusted-proxy chain to any request.
// It always starts with the transport peer and leaves the request untouched.
// Optional inbound protection uses it for GET traffic as well as POST handlers.
func (proxies TrustedProxies) ResolveClientIP(r *http.Request) netip.Addr {
	peer := ClientIP(&http.Request{RemoteAddr: r.RemoteAddr})
	return proxies.forwarded(peer, r.Header.Values("X-Forwarded-For"))
}
