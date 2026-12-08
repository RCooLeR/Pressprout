package httpserver

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
)

type clientIPKey struct{}

// ClientIP identifies the verified client address. Behind a trusted proxy,
// TrustedProxies.Handler attaches the resolved client address for every method.
func ClientIP(r *http.Request) netip.Addr {
	if ip, ok := r.Context().Value(clientIPKey{}).(netip.Addr); ok {
		return ip
	}
	return TransportPeer(r)
}

// TransportPeer returns the direct TCP peer IP from RemoteAddr, ignoring any
// resolved proxy address attached to the request context.
func TransportPeer(r *http.Request) netip.Addr {
	if r == nil {
		return netip.Addr{}
	}
	if ep, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
		return ep.Addr().Unmap().WithZone("")
	}
	ip, _ := netip.ParseAddr(r.RemoteAddr)
	return ip.Unmap().WithZone("")
}

// TrustedProxies contains the addresses of proxies that append their observed
// peer to forwarding headers. Its zero value uses the direct network peer.
type TrustedProxies []netip.Prefix

// privateProxyCIDRs expands the "private" / "docker" shorthand preset for
// loopback and RFC1918 / RFC4193 private container/LAN proxy networks.
var privateProxyCIDRs = []string{
	"127.0.0.0/8",
	"10.0.0.0/8",
	"172.16.0.0/12",
	"192.168.0.0/16",
	"::1/128",
	"fc00::/7",
}

// SupportedClientIPHeaders lists the optional single-IP headers accepted by
// ParseClientIPHeader in addition to the default X-Forwarded-For chain.
func ParseClientIPHeader(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "x-forwarded-for":
		return "", nil
	case "x-real-ip":
		return "X-Real-IP", nil
	case "cf-connecting-ip":
		return "CF-Connecting-IP", nil
	default:
		return "", errors.New("client-ip-header must be x-forwarded-for, x-real-ip or cf-connecting-ip")
	}
}

func ParseTrustedProxies(entries []string) (TrustedProxies, error) {
	var proxies TrustedProxies
	var expanded []string
	for _, entry := range entries {
		for part := range strings.SplitSeq(entry, ",") {
			value := strings.TrimSpace(part)
			if value == "" {
				continue
			}
			switch strings.ToLower(value) {
			case "private", "docker":
				expanded = append(expanded, privateProxyCIDRs...)
			default:
				expanded = append(expanded, value)
			}
		}
	}
	for _, value := range expanded {
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			ip, err := netip.ParseAddr(value)
			if err != nil || ip.Zone() != "" {
				return nil, errors.New("trusted-proxy requires an IP address, CIDR prefix, or private/docker")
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
	if !ip.IsValid() {
		return false
	}
	for _, prefix := range proxies {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

// Handler keeps the TCP peer in RemoteAddr for transport diagnostics and
// attaches the verified client IP to the request context for every HTTP method.
func (proxies TrustedProxies) Handler(next http.Handler) http.Handler {
	return proxies.HandlerWithHeader("", next)
}

// HandlerWithHeader behaves like Handler, preferring the configured single-IP
// header (such as CF-Connecting-IP or X-Real-IP) when the direct TCP peer is trusted.
func (proxies TrustedProxies) HandlerWithHeader(header string, next http.Handler) http.Handler {
	if len(proxies) == 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer := TransportPeer(r)
		if ip := proxies.resolve(peer, r, header); ip.IsValid() && ip != peer {
			r = r.WithContext(context.WithValue(r.Context(), clientIPKey{}, ip))
		}
		next.ServeHTTP(w, r)
	})
}

func parseForwardedAddr(raw string) (netip.Addr, bool) {
	token := strings.TrimSpace(raw)
	if token == "" {
		return netip.Addr{}, false
	}
	if ip, err := netip.ParseAddr(token); err == nil {
		if ip.Zone() != "" {
			return netip.Addr{}, false
		}
		return ip.Unmap(), true
	}
	if host, _, err := net.SplitHostPort(token); err == nil {
		if ip, err := netip.ParseAddr(host); err == nil && ip.Zone() == "" {
			return ip.Unmap(), true
		}
	}
	return netip.Addr{}, false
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
			ip, ok := parseForwardedAddr(line[last+1:])
			if !ok || hops >= 32 {
				return peer
			}
			current = ip
			hops++
			if last < 0 {
				break
			}
			line = line[:last]
		}
	}
	return current
}

func (proxies TrustedProxies) resolve(peer netip.Addr, r *http.Request, header string) netip.Addr {
	if !proxies.contains(peer) {
		return peer
	}
	if header != "" {
		values := r.Header.Values(header)
		if len(values) == 1 {
			if ip, ok := parseForwardedAddr(values[0]); ok {
				return ip
			}
		}
	}
	return proxies.forwarded(peer, r.Header.Values("X-Forwarded-For"))
}

// ResolveClientIP applies the configured trusted-proxy chain to any request.
// It always starts with the transport peer and leaves the request untouched.
func (proxies TrustedProxies) ResolveClientIP(r *http.Request) netip.Addr {
	return proxies.ResolveClientIPWithHeader(r, "")
}

// ResolveClientIPWithHeader resolves the client address using an optional
// single-IP header (when the direct TCP peer is trusted) before falling back
// to X-Forwarded-For.
func (proxies TrustedProxies) ResolveClientIPWithHeader(r *http.Request, header string) netip.Addr {
	return proxies.resolve(TransportPeer(r), r, header)
}

// ForwardingHeadersIgnored reports whether r arrived from a private or loopback
// peer with proxy forwarding headers that are currently ignored because the peer
// is not in proxies.
func (proxies TrustedProxies) ForwardingHeadersIgnored(r *http.Request) bool {
	if r == nil {
		return false
	}
	peer := TransportPeer(r)
	if !peer.IsValid() || proxies.contains(peer) {
		return false
	}
	if !peer.IsPrivate() && !peer.IsLoopback() {
		return false
	}
	return r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-IP") != "" || r.Header.Get("CF-Connecting-IP") != ""
}

type proxySnapshot struct {
	proxies TrustedProxies
	header  string
}

// DynamicProxyConfig holds hot-reconfigurable trusted proxy networks and an
// optional single-IP header so Settings › Operations can update them live.
type DynamicProxyConfig struct {
	current atomic.Pointer[proxySnapshot]
}

// NewDynamicProxyConfig constructs a thread-safe proxy resolver with initial values.
func NewDynamicProxyConfig(proxies TrustedProxies, header string) *DynamicProxyConfig {
	d := &DynamicProxyConfig{}
	d.Update(proxies, header)
	return d
}

// Update atomically swaps the trusted proxy prefixes and single-IP header.
func (d *DynamicProxyConfig) Update(proxies TrustedProxies, header string) {
	if d == nil {
		return
	}
	copied := make(TrustedProxies, len(proxies))
	copy(copied, proxies)
	d.current.Store(&proxySnapshot{proxies: copied, header: header})
}

// Current returns the active trusted proxy list and single-IP header.
func (d *DynamicProxyConfig) Current() (TrustedProxies, string) {
	if d == nil {
		return nil, ""
	}
	if snap := d.current.Load(); snap != nil {
		return snap.proxies, snap.header
	}
	return nil, ""
}

// Resolve resolves the verified client IP for r using the live proxy settings.
func (d *DynamicProxyConfig) Resolve(r *http.Request) netip.Addr {
	proxies, header := d.Current()
	return proxies.ResolveClientIPWithHeader(r, header)
}

// Handler wraps next to attach the live-resolved client IP on every request.
func (d *DynamicProxyConfig) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxies, header := d.Current()
		if len(proxies) == 0 {
			next.ServeHTTP(w, r)
			return
		}
		peer := TransportPeer(r)
		if !proxies.contains(peer) {
			next.ServeHTTP(w, r)
			return
		}
		resolved := proxies.resolve(peer, r, header)
		if !resolved.IsValid() || resolved == peer {
			next.ServeHTTP(w, r)
			return
		}
		ctx := context.WithValue(r.Context(), clientIPKey{}, resolved)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// ForwardingHeadersIgnored reports whether r has ignored forwarding headers under live settings.
func (d *DynamicProxyConfig) ForwardingHeadersIgnored(r *http.Request) bool {
	proxies, _ := d.Current()
	return proxies.ForwardingHeadersIgnored(r)
}

// Configured reports whether at least one trusted proxy prefix is active.
func (d *DynamicProxyConfig) Configured() bool {
	proxies, _ := d.Current()
	return len(proxies) > 0
}
