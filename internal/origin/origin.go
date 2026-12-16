// Package origin validates configured HTTP origins.
package origin

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var dnsLabel = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

// Parse validates an HTTP or HTTPS origin used by the local server.
func Parse(raw string) (url.URL, error) {
	invalid := errors.New("public origin must be an http or https URL with a host and optional port")
	origin, err := url.Parse(raw)
	if err != nil || (origin.Scheme != "http" && origin.Scheme != "https") ||
		origin.User != nil || origin.Opaque != "" || origin.ForceQuery || strings.ContainsAny(raw, "?#") ||
		(origin.EscapedPath() != "" && origin.EscapedPath() != "/") {
		return url.URL{}, invalid
	}
	hostname := origin.Hostname()
	if strings.HasPrefix(origin.Host, "[") {
		address, err := netip.ParseAddr(hostname)
		if err != nil || !address.Is6() || address.Zone() != "" {
			return url.URL{}, invalid
		}
	} else {
		name := strings.TrimSuffix(hostname, ".")
		if len(name) > 253 {
			return url.URL{}, invalid
		}
		for _, label := range strings.Split(name, ".") {
			if !dnsLabel.MatchString(label) {
				return url.URL{}, invalid
			}
		}
	}
	if port := origin.Port(); port != "" {
		if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 {
			return url.URL{}, invalid
		}
	} else if strings.HasSuffix(origin.Host, ":") {
		return url.URL{}, invalid
	}
	return url.URL{Scheme: origin.Scheme, Host: strings.ToLower(origin.Host)}, nil
}

// Compatible permits sharing an exact origin or using independent hostnames.
// Cookies span ports, so two different origins on one hostname cannot isolate roles.
func Compatible(a, b *url.URL) bool {
	if a.Scheme == b.Scheme && strings.EqualFold(a.Host, b.Host) {
		return true
	}
	left, right := strings.TrimSuffix(a.Hostname(), "."), strings.TrimSuffix(b.Hostname(), ".")
	if ip := net.ParseIP(left); ip != nil && ip.Equal(net.ParseIP(right)) {
		return false
	}
	return !strings.EqualFold(left, right)
}

// Network canonicalizes a directory origin. Plain HTTP is allowed on loopback.
func Network(raw string) (string, error) {
	invalid := errors.New("directory origin must be an HTTPS origin or a loopback HTTP origin")
	u, err := Parse(raw)
	if err != nil || strings.HasSuffix(raw, "/") {
		return "", invalid
	}
	host := strings.TrimSuffix(u.Hostname(), ".")
	addr, addrErr := netip.ParseAddr(host)
	if addrErr == nil {
		host = addr.Unmap().String()
	} else if numericHostEnding(host) {
		return "", invalid
	}
	if u.Scheme == "http" && host != "localhost" && (addrErr != nil || !addr.Unmap().IsLoopback()) {
		return "", invalid
	}
	port := u.Port()
	if port != "" {
		number, _ := strconv.Atoi(port)
		if u.Scheme == "https" && number == 443 || u.Scheme == "http" && number == 80 {
			port = ""
		} else {
			port = strconv.Itoa(number)
		}
	}
	u.Host = host
	if port != "" {
		u.Host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	}
	return u.String(), nil
}

// Browsers accept some numeric hostnames as IPv4 aliases. Require those
// authorities to use standard IP address spelling before making a claim.
func numericHostEnding(host string) bool {
	label := host[strings.LastIndexByte(host, '.')+1:]
	if strings.HasPrefix(label, "0x") {
		label = label[2:]
		return strings.Trim(label, "0123456789abcdef") == ""
	}
	return strings.Trim(label, "0123456789") == ""
}

// NetworkHostConflict checks distinct routes. Cookies span ports and schemes,
// so only public routes can share a hostname across origins or installations.
func NetworkHostConflict(role, otherRole string) bool {
	return role != "public" || otherRole != "public"
}
