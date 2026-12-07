// Package aiorigin checks the origins of the AI services Pressprout calls: Ollama for text and
// embeddings, and the image generation server. Plain HTTP stays on the operator's own network:
// loopback, a private address (RFC 1918 or an IPv6 unique local address) or a single-label
// container name such as ollama. Any other host needs HTTPS.
package aiorigin

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var containerName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// Parse returns the origin with its path cleared and localhost pinned to 127.0.0.1, so a hosts
// file cannot redirect it. service names the setting in error messages.
func Parse(raw, service string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Host == "" ||
		(u.Path != "" && u.Path != "/") || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		u.Opaque != "" || strings.Contains(raw, "#") {
		return nil, fmt.Errorf("%s origin must be an HTTP or HTTPS origin without credentials, path or query", service)
	}
	port := u.Port()
	if port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("%s origin has an invalid port", service)
		}
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" {
		host, u.Host = "127.0.0.1", "127.0.0.1"
		if port != "" {
			u.Host = net.JoinHostPort("127.0.0.1", port)
		}
	}
	if u.Scheme == "http" && !Private(host) {
		return nil, fmt.Errorf("%s origin needs HTTPS unless it is loopback, a private-network address or a single-label container name", service)
	}
	u.Path = ""
	return u, nil
}

// Private reports whether plain HTTP may reach host: a loopback or private IP address, or a
// single-label name that only a local resolver, such as Docker's, answers.
func Private(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return privateAddress(ip)
	}
	return !strings.Contains(host, ".") && host != "localhost" && containerName.MatchString(host)
}

func privateAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsPrivate()
}

// Dialer connects to origin. For a plain HTTP origin it refuses an address that resolves outside
// loopback and the private ranges, so a container name cannot carry prompts to a public host.
func Dialer(origin *url.URL, timeout time.Duration) *net.Dialer {
	dialer := &net.Dialer{Timeout: timeout}
	if origin.Scheme == "http" {
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip, err := netip.ParseAddr(host); err != nil || !privateAddress(ip) {
				return errors.New("a plain HTTP AI origin resolved to an address outside the private network")
			}
			return nil
		}
	}
	return dialer
}

// ReadKey reads a bearer key, such as an Llm gateway llmk_ key, from a private file. An empty
// path means no key.
func ReadKey(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", errors.New("read the AI key file")
	}
	key := strings.TrimSpace(string(raw))
	if key == "" || len(key) > 4096 || strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return "", errors.New("the AI key file must hold one printable key")
	}
	return key, nil
}

// WithKey sends key as a bearer token on every request; an empty key leaves next unchanged.
func WithKey(next http.RoundTripper, key string) http.RoundTripper {
	if key == "" {
		return next
	}
	return bearer{next: next, value: "Bearer " + key}
}

type bearer struct {
	next  http.RoundTripper
	value string
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	clone.Header.Set("Authorization", b.value)
	return b.next.RoundTrip(clone)
}
