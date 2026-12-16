package networkroutes

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

var existing = storage.NetworkSite{
	SiteID:       uuid.MustParse("10000000-0000-4000-8000-000000000001"),
	HostID:       uuid.MustParse("10000000-0000-4000-8000-000000000002"),
	DisplayName:  "A name with # and {template syntax}",
	PublicOrigin: "https://WWW.Example.com.:443",
	DeskOrigin:   "https://desk.example.com:8443",
}
var ready = storage.NetworkSite{
	SiteID:         uuid.MustParse("20000000-0000-4000-8000-000000000001"),
	HostID:         uuid.MustParse("20000000-0000-4000-8000-000000000002"),
	PublicOrigin:   "http://localhost:9000",
	DeskOrigin:     "http://[::1]:9001",
	ProvisionState: "ready",
}

func backendJSON(site uuid.UUID, address string) string {
	return fmt.Sprintf(`{"site_id":%q,"upstream":%q}`, site, address)
}

func backendBytes(deployments ...string) []byte {
	return []byte(`{"sites":[` + strings.Join(deployments, ",") + `]}`)
}

func TestCaddyfileInstalledSiteCanWaitForRouting(t *testing.T) {
	var sites []storage.NetworkSite
	var mappings []string
	for i := range 6 {
		origin := fmt.Sprintf("https://site%d.example.org", i)
		entry := storage.NetworkSite{SiteID: uuid.New(), HostID: uuid.New(), PublicOrigin: origin, DeskOrigin: origin, ProvisionState: "ready"}
		sites = append(sites, entry)
		mappings = append(mappings, backendJSON(entry.SiteID, fmt.Sprintf("127.0.0.1:%d", 8100+i)))
	}
	sites[5].ProvisionState = "installed"
	for _, count := range []int{5, 6} {
		got, err := Caddyfile(sites, backendBytes(mappings[:count]...))
		if err != nil || strings.Count(string(got), "reverse_proxy") != count {
			t.Fatalf("routing %d sites: %s, %v", count, got, err)
		}
	}
	sites[5].ProvisionState = "ready"
	if _, err := Caddyfile(sites, backendBytes(mappings[:5]...)); err == nil {
		t.Fatal("activated site lost its backend")
	}
}

func TestCaddyfileUsesOnlyCanonicalOriginsAndLocallySuppliedBackends(t *testing.T) {
	pending := storage.NetworkSite{SiteID: uuid.New(), HostID: uuid.New(), ProvisionState: "pending",
		PublicOrigin: "https://pending.example.com", DeskOrigin: "https://pending-desk.example.com"}
	localPreview := fmt.Sprintf(`{"site_id":%q,"upstream":"[::ffff:127.0.0.1]:8081","preview_origin":"https://PREVIEW.example.com:443"}`, existing.SiteID)
	mapping := backendBytes(backendJSON(ready.SiteID, "[::1]:8082"), localPreview)
	got, err := Caddyfile([]storage.NetworkSite{ready, pending, existing}, mapping)
	if err != nil {
		t.Fatal(err)
	}
	const want = `http://[::1]:9001 {
	bind [::1]
	reverse_proxy [::1]:8082
}

http://localhost:9000 {
	bind 127.0.0.1 [::1]
	reverse_proxy [::1]:8082
}

https://desk.example.com:8443 {
	reverse_proxy 127.0.0.1:8081
}

https://preview.example.com:443 {
	reverse_proxy 127.0.0.1:8081
}

https://www.example.com:443 {
	reverse_proxy 127.0.0.1:8081
}
`
	if string(got) != want {
		t.Fatalf("unexpected Caddyfile:\n%s", got)
	}
}

func TestCaddyfileRejectsInvalidAndCollidingPreviewOrigins(t *testing.T) {
	makeDeployment := func(site uuid.UUID, upstream, preview string) string {
		return fmt.Sprintf(`{"site_id":%q,"upstream":%q,"preview_origin":%q}`, site, upstream, preview)
	}
	for _, preview := range []string{"https://WWW.example.com:9443", "https://desk.example.com:443", "https://preview.example.com",
		"http://external.example.com", "https://preview.example.com/#", "https://preview.example.com\nlog"} {
		t.Run(preview, func(t *testing.T) {
			deployments := backendBytes(makeDeployment(existing.SiteID, "127.0.0.1:8081", preview),
				makeDeployment(ready.SiteID, "127.0.0.1:8082", "https://preview.example.com"))
			if output, err := Caddyfile([]storage.NetworkSite{existing, ready}, deployments); err == nil || output != nil {
				t.Fatalf("invalid preview returned config %q, error %v", output, err)
			}
		})
	}
}

func TestCaddyfileSharesExactOriginsWithinOneSite(t *testing.T) {
	for _, sharedDesk := range []bool{false, true} {
		site := existing
		if sharedDesk {
			site.DeskOrigin = site.PublicOrigin
		}
		for _, preview := range []string{site.PublicOrigin, site.DeskOrigin} {
			mapping := backendBytes(fmt.Sprintf(`{"site_id":%q,"upstream":"127.0.0.1:8081","preview_origin":%q}`, site.SiteID, preview))
			output, err := Caddyfile([]storage.NetworkSite{site}, mapping)
			if err != nil {
				t.Fatal(err)
			}
			want := 2
			if sharedDesk {
				want = 1
			}
			if strings.Count(string(output), "reverse_proxy") != want {
				t.Fatalf("shared routes were not deduplicated: %s", output)
			}
		}
	}
}

func TestCaddyfileKeepsPendingHostnamesReserved(t *testing.T) {
	pending := ready
	pending.ProvisionState = "pending"
	for _, preview := range []string{pending.PublicOrigin, "https://[::1]:9443"} {
		mapping := backendBytes(fmt.Sprintf(`{"site_id":%q,"upstream":"127.0.0.1:8081","preview_origin":%q}`, existing.SiteID, preview))
		for _, entries := range [][]storage.NetworkSite{{pending, existing}, {existing, pending}} {
			if output, err := Caddyfile(entries, mapping); err == nil || output != nil {
				t.Fatalf("preview %q used a reserved hostname: %s", preview, output)
			}
		}
	}
}

func TestCaddyfileRejectsInvalidBackendMaps(t *testing.T) {
	for name, data := range map[string][]byte{
		"absent list":        []byte(`{}`),
		"null list":          []byte(`{"sites":null}`),
		"wrong type":         []byte(`{"sites":{}}`),
		"null item":          []byte(`{"sites":[null]}`),
		"unknown field":      []byte(`{"sites":[],"discover":true}`),
		"unknown item field": backendBytes(`{"site_id":"` + existing.SiteID.String() + `","upstream":"127.0.0.1:3000","origin":"https://elsewhere.example"}`),
		"duplicate field":    []byte(`{"sites":[],"sites":[]}`),
		"trailing data":      []byte(`{"sites":[]} {}`),
		"missing deployment": backendBytes(),
		"duplicate site":     backendBytes(backendJSON(existing.SiteID, "127.0.0.1:3000"), backendJSON(existing.SiteID, "127.0.0.1:3001")),
		"unknown site":       backendBytes(backendJSON(existing.SiteID, "127.0.0.1:3000"), backendJSON(ready.SiteID, "127.0.0.1:3001")),
	} {
		t.Run(name, func(t *testing.T) {
			if output, err := Caddyfile([]storage.NetworkSite{existing}, data); err == nil || output != nil {
				t.Fatalf("invalid backend map returned config %q, error %v", output, err)
			}
		})
	}
	for _, address := range []string{"localhost:80", "example.com:80", "192.168.0.2:80", "[::]:80", "127.0.0.1:0",
		"127.0.0.1:65536", "127.0.0.1:0000", "http://127.0.0.1:8081", "127.0.0.1:8081/anything",
		"127.0.0.1:8081\nrespond", "127.0.0.1:8081-8082", "[::1%eth0]:8081", "[::ffff:127.0.0.1%eth0]:8081"} {
		t.Run(address, func(t *testing.T) {
			if output, err := Caddyfile([]storage.NetworkSite{existing}, backendBytes(backendJSON(existing.SiteID, address))); err == nil || output != nil {
				t.Fatalf("invalid backend returned config %q, error %v", output, err)
			}
		})
	}
}

func TestCaddyfileRejectsConflictingDirectoryEntries(t *testing.T) {
	testCases := []struct {
		name    string
		change  func(*storage.NetworkSite)
		address string
	}{
		{"duplicate site ID", func(site *storage.NetworkSite) { site.SiteID = existing.SiteID }, ""},
		{"duplicate host ID", func(site *storage.NetworkSite) { site.HostID = existing.HostID }, ""},
		{"missing host ID", func(site *storage.NetworkSite) { site.HostID = uuid.Nil }, ""},
		{"mapped pending entry", func(site *storage.NetworkSite) { site.ProvisionState = "pending" }, ""},
		{"duplicate cross-role origin", func(site *storage.NetworkSite) { site.PublicOrigin = existing.DeskOrigin }, ""},
		{"shared desk cookie hostname on another port", func(site *storage.NetworkSite) { site.PublicOrigin = "https://desk.example.com:9443" }, ""},
		{"duplicate canonical origin", func(site *storage.NetworkSite) { site.DeskOrigin = "https://www.example.com" }, ""},
		{"HTTP and HTTPS on same port", func(site *storage.NetworkSite) { site.DeskOrigin = "http://127.0.0.2:8443" }, ""},
		{"shared backend", func(*storage.NetworkSite) {}, "[::ffff:127.0.0.1]:8081"},
		{"backend on wildcard HTTPS listener", func(*storage.NetworkSite) {}, "127.0.0.1:8443"},
		{"backend on loopback HTTP listener", func(*storage.NetworkSite) {}, "[::1]:9000"},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			other := ready
			tc.change(&other)
			address := tc.address
			if address == "" {
				address = "127.0.0.1:8082"
			}
			mapping := backendBytes(backendJSON(existing.SiteID, "127.0.0.1:8081"), backendJSON(ready.SiteID, address))
			if output, err := Caddyfile([]storage.NetworkSite{existing, other}, mapping); err == nil || output != nil {
				t.Fatalf("invalid directory returned config %q, error %v", output, err)
			}
		})
	}
	for _, raw := range []string{"https://*.example.com", "http://external.example.com", "https://{env.HOST}",
		"https://desk.example.com\nreverse_proxy 127.0.0.1", "https://desk.example.com/path", "https://desk.example.com#",
		"https://user@desk.example.com", "https://desk.example.com?secret=true"} {
		t.Run(raw, func(t *testing.T) {
			site := existing
			site.DeskOrigin = raw
			if output, err := Caddyfile([]storage.NetworkSite{site}, backendBytes(backendJSON(site.SiteID, "127.0.0.1:8081"))); err == nil || output != nil {
				t.Fatalf("invalid origin returned config %q, error %v", output, err)
			}
		})
	}
}
