// Package networkroutes exports routing configuration from a directory and a local deployment map.
package networkroutes

import (
	"encoding/json/v2"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/origin"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type deployment struct {
	SiteID        uuid.UUID `json:"site_id"`
	Upstream      string    `json:"upstream"`
	PreviewOrigin string    `json:"preview_origin"`
}

type backend struct {
	address       netip.AddrPort
	previewOrigin string
}

type caddyRoute struct {
	address  string
	host     string
	binds    []string
	upstream netip.AddrPort
	port     string
}

// Caddyfile validates a complete, explicitly supplied routing inventory and
// returns Caddyfile site blocks. Caddy manages HTTPS certificates and forwards
// the original request Host to each plaintext HTTP upstream.
func Caddyfile(entries []storage.NetworkSite, backendMap []byte) ([]byte, error) {
	backends, err := readBackendMap(backendMap)
	if err != nil {
		return nil, err
	}
	sites := make(map[uuid.UUID]bool, len(entries))
	hosts := make(map[uuid.UUID]bool, len(entries))
	origins := make(map[string]uuid.UUID)
	type claim struct {
		site          uuid.UUID
		role, address string
	}
	hostClaims := make(map[string][]claim)
	listeners := make(map[string]bool)
	httpSockets := make(map[string]bool)
	routes := make([]caddyRoute, 0, 2*len(entries))
	matched := 0
	for _, entry := range entries {
		if entry.SiteID == uuid.Nil || entry.HostID == uuid.Nil || sites[entry.SiteID] || hosts[entry.HostID] {
			return nil, fmt.Errorf("site %s has missing or duplicate site or host identity", entry.SiteID)
		}
		sites[entry.SiteID], hosts[entry.HostID] = true, true
		backend, ok := backends[entry.SiteID]
		pending := entry.ProvisionState == "pending"
		installed := entry.ProvisionState == "installed"
		if (pending && ok) || (!pending && !installed && entry.ProvisionState != "" && entry.ProvisionState != "ready") {
			return nil, fmt.Errorf("site %s is not ready for routing", entry.SiteID)
		}
		if !ok && !pending && !installed {
			return nil, fmt.Errorf("site %s has no backend deployment", entry.SiteID)
		}
		if ok {
			matched++
		}
		originsToAdd := []struct{ role, raw string }{{"public", entry.PublicOrigin}, {"desk", entry.DeskOrigin}}
		if backend.previewOrigin != "" {
			originsToAdd = append(originsToAdd, struct{ role, raw string }{"preview", backend.previewOrigin})
		}
		for _, item := range originsToAdd {
			route, err := newCaddyRoute(item.raw, backend.address)
			if err != nil {
				return nil, fmt.Errorf("site %s has an invalid %s origin: %w", entry.SiteID, item.role, err)
			}
			// Cookies span ports and schemes. Shared roles are safe only on
			// the same installation's exact origin.
			for _, prior := range hostClaims[route.host] {
				if origin.NetworkHostConflict(prior.role, item.role) &&
					(prior.site != entry.SiteID || prior.address != route.address) {
					return nil, fmt.Errorf("site %s needs a shared origin or dedicated %s hostname", entry.SiteID, item.role)
				}
			}
			hostClaims[route.host] = append(hostClaims[route.host], claim{entry.SiteID, item.role, route.address})
			if owner, present := origins[route.address]; present {
				if owner == entry.SiteID {
					continue
				}
				return nil, fmt.Errorf("site %s repeats the %s route", entry.SiteID, item.role)
			}
			origins[route.address] = entry.SiteID
			// A reservation claims its names immediately. Until provisioned,
			// it owns no listener and must never receive requests.
			if !ok {
				continue
			}
			https := len(route.binds) == 0
			if existing, exists := listeners[route.port]; exists && existing != https {
				return nil, fmt.Errorf("HTTP and HTTPS origins share listener port %s", route.port)
			}
			listeners[route.port] = https
			for _, bind := range route.binds {
				httpSockets[bind+":"+route.port] = true
			}
			routes = append(routes, route)
		}
	}
	if matched != len(backends) {
		return nil, fmt.Errorf("backend map contains a deployment for an unselected site")
	}
	for id, backend := range backends {
		if listeners[strconv.Itoa(int(backend.address.Port()))] || httpSockets[backend.address.String()] {
			return nil, fmt.Errorf("site %s backend overlaps a generated listener", id)
		}
	}
	sort.Slice(routes, func(i, j int) bool { return routes[i].address < routes[j].address })
	var output strings.Builder
	for index, route := range routes {
		fmt.Fprintf(&output, "%s {\n", route.address)
		if len(route.binds) != 0 {
			fmt.Fprintf(&output, "\tbind %s\n", strings.Join(route.binds, " "))
		}
		fmt.Fprintf(&output, "\treverse_proxy %s\n}\n", route.upstream)
		if index+1 < len(routes) {
			output.WriteByte('\n')
		}
	}
	return []byte(output.String()), nil
}

func readBackendMap(data []byte) (map[uuid.UUID]backend, error) {
	var input struct {
		Sites []deployment `json:"sites"`
	}
	if err := json.Unmarshal(data, &input, json.RejectUnknownMembers(true)); err != nil || input.Sites == nil {
		return nil, fmt.Errorf("backend map must be a JSON object with a sites array")
	}
	backends := make(map[uuid.UUID]backend, len(input.Sites))
	addresses := make(map[netip.AddrPort]bool, len(input.Sites))
	for _, item := range input.Sites {
		if _, duplicate := backends[item.SiteID]; item.SiteID == uuid.Nil || duplicate {
			return nil, fmt.Errorf("backend map has a missing or duplicate site ID")
		}
		parsed, err := netip.ParseAddrPort(item.Upstream)
		address := parsed.Addr().Unmap()
		if err != nil || parsed.Port() == 0 || parsed.Addr().Zone() != "" || !address.IsLoopback() {
			return nil, fmt.Errorf("site %s backend must be a numeric loopback IP and port", item.SiteID)
		}
		canonical := netip.AddrPortFrom(address, parsed.Port())
		if addresses[canonical] {
			return nil, fmt.Errorf("site %s shares a backend with another deployment", item.SiteID)
		}
		addresses[canonical] = true
		backends[item.SiteID] = backend{address: canonical, previewOrigin: item.PreviewOrigin}
	}
	return backends, nil
}

func newCaddyRoute(raw string, upstream netip.AddrPort) (caddyRoute, error) {
	canonical, err := origin.Network(raw)
	if err != nil {
		return caddyRoute{}, err
	}
	u, err := url.Parse(canonical)
	if err != nil {
		return caddyRoute{}, err
	}
	host, port := u.Hostname(), u.Port()
	var binds []string
	if u.Scheme == "http" {
		if port == "" {
			port = "80"
		}
		if host == "localhost" {
			binds = []string{"127.0.0.1", "[::1]"}
		} else {
			address := host
			if strings.Contains(address, ":") {
				address = "[" + address + "]"
			}
			binds = []string{address}
		}
	} else if port == "" {
		port = "443"
	}
	return caddyRoute{address: u.Scheme + "://" + net.JoinHostPort(host, port), host: host, binds: binds, upstream: upstream, port: port}, nil
}
