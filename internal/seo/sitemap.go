package seo

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/host/metadata"
)

const (
	xmlns       = "http://www.sitemaps.org/schemas/sitemap/0.9"
	indexPath   = "/sitemap.xml"
	shardPrefix = "/sitemap-"
	robotsPath  = "/robots.txt"
	// The shard can absorb publications made after the crawl fetched its index.
	nominalRows  = 1024
	maxURLLength = 2047
)

type SitemapReader interface {
	SitemapAnchors(context.Context, uuid.UUID, uuid.UUID, int) ([]uuid.UUID, error)
	SitemapEntries(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID) ([]storage.SitemapEntry, error)
}

// SiteSEOReader reads the site's SEO settings, which own robots.txt.
type SiteSEOReader interface {
	SiteSEOSettings(context.Context, uuid.UUID) (storage.SiteSEOSettings, error)
}

// GardenDiscoveryReader lists the site's gardens so the main host's robots.txt
// and root sitemap indexes include every open same-host sub-garden.
type GardenDiscoveryReader interface {
	ListGardens(context.Context, uuid.UUID) ([]storage.Garden, error)
}

type Discovery struct {
	SiteID, HostID uuid.UUID
	Origin         url.URL
	Reader         SitemapReader
	ImageReader    ImageSitemapReader
	NewsReader     NewsSitemapReader
	Gardens        GardenDiscoveryReader
	NewsName       string
	NewsNameFunc   func() string
	// SitemapLastModified applies only to ordinary indexable page entries.
	SitemapLastModified func(context.Context, metadata.Identity) (time.Time, error)
	// Settings supplies the site's own robots.txt rules; without it, or
	// without rules, robots.txt allows every crawler.
	Settings SiteSEOReader
	// AddressPolicy formats inside page paths into public URLs (trailing slash,
	// language address codes, garden prefix). When nil, AbsoluteURL is used directly.
	AddressPolicy func(context.Context) (address.Policy, error)
}

// openSubGardens returns the open, path-prefixed sub-gardens hosted on the
// main origin when d serves the main garden. Sub-gardens and separate-host
// gardens return nil so each names only itself.
func (d Discovery) openSubGardens(ctx context.Context) ([]storage.Garden, error) {
	if d.Gardens == nil || d.SiteID == uuid.Nil || d.HostID == uuid.Nil {
		return nil, nil
	}
	gardens, err := d.Gardens.ListGardens(ctx, d.SiteID)
	if err != nil {
		return nil, err
	}
	isMain := false
	for _, g := range gardens {
		if g.GardenID == d.HostID {
			isMain = g.Main
			break
		}
	}
	if !isMain {
		return nil, nil
	}
	var open []storage.Garden
	for _, g := range gardens {
		if g.Main || g.EffectiveState != storage.GardenStateOpen || len(g.Segments) == 0 {
			continue
		}
		open = append(open, g)
	}
	slices.SortFunc(open, func(a, b storage.Garden) int {
		if c := strings.Compare(a.FullAddress, b.FullAddress); c != 0 {
			return c
		}
		return strings.Compare(a.Key, b.Key)
	})
	return open, nil
}

func (d Discovery) pageURL(ctx context.Context, policy *address.Policy, loaded *bool, insidePath string) (url.URL, bool, error) {
	if d.AddressPolicy == nil {
		u, ok := AbsoluteURL(d.Origin, insidePath)
		return u, ok, nil
	}
	if !*loaded {
		p, err := d.AddressPolicy(ctx)
		if err != nil {
			return url.URL{}, false, err
		}
		*policy = p
		*loaded = true
	}
	u, ok := policy.PublicURL(d.Origin, insidePath)
	return u, ok, nil
}

// defaultRobots allows every crawler everything.
const defaultRobots = "User-agent: *\nDisallow:\n"

// robots composes robots.txt: the site's own rules, then one Sitemap line
// for each sitemap index this host serves.
func (d Discovery) robots(ctx context.Context) ([]byte, error) {
	body := defaultRobots
	if d.Settings != nil {
		current, err := d.Settings.SiteSEOSettings(ctx, d.SiteID)
		if err != nil {
			return nil, err
		}
		if rules := current.Settings.RobotsTxt; rules != "" {
			body = rules + "\n"
		}
	}
	var sitemaps []string
	indexes := []struct {
		enabled bool
		path    string
	}{{d.Reader != nil, indexPath}, {d.ImageReader != nil, imageIndexPath}, {d.newsEnabled(), newsIndexPath}}
	appendIndexes := func(prefix string) {
		for _, index := range indexes {
			if link, ok := AbsoluteURL(d.Origin, prefix+index.path); index.enabled && ok {
				sitemaps = append(sitemaps, "Sitemap: "+link.String()+"\n")
			}
		}
	}
	appendIndexes("")
	subs, err := d.openSubGardens(ctx)
	if err != nil {
		return nil, err
	}
	for _, g := range subs {
		appendIndexes("/" + strings.Join(g.Segments, "/"))
	}
	if len(sitemaps) != 0 {
		body += "\n" + strings.Join(sitemaps, "")
	}
	return []byte(body), nil
}

type sitemapLoc struct {
	Location string `xml:"loc"`
	LastMod  string `xml:"lastmod,omitempty"`
}

type sitemapIndex struct {
	XMLName xml.Name     `xml:"sitemapindex"`
	XMLNS   string       `xml:"xmlns,attr"`
	Entries []sitemapLoc `xml:"sitemap"`
}

type sitemapURLs struct {
	XMLName xml.Name     `xml:"urlset"`
	XMLNS   string       `xml:"xmlns,attr"`
	Entries []sitemapLoc `xml:"url"`
}

// Route handles discovery on the public origin. Callers match the origin and
// allow only GET/HEAD before invoking it.
func (d Discovery) Route(ctx context.Context, w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.EscapedPath()
	switch p {
	case robotsPath:
		body, err := d.robots(ctx)
		if err != nil {
			sitemapUnavailable(w, r)
			return true
		}
		writeDiscovery(w, r, "text/plain; charset=utf-8", body)
	case indexPath:
		if d.Reader == nil {
			return false
		}
		d.index(ctx, w, r)
	case imageIndexPath:
		if d.ImageReader == nil {
			discoveryNotFound(w, r)
			return true
		}
		d.imageIndex(ctx, w, r)
	case newsIndexPath:
		if !d.newsEnabled() {
			discoveryNotFound(w, r)
			return true
		}
		d.newsIndex(ctx, w, r)
	default:
		if strings.HasPrefix(p, newsShardPrefix) {
			start, end, ok := parseShardPath(p, newsShardPrefix)
			if !d.newsEnabled() || !ok {
				discoveryNotFound(w, r)
				return true
			}
			d.newsShard(ctx, w, r, start, end)
			return true
		}
		if strings.HasPrefix(p, imageShardPrefix) {
			start, end, ok := parseShardPath(p, imageShardPrefix)
			if d.ImageReader == nil || !ok {
				discoveryNotFound(w, r)
				return true
			}
			d.imageShard(ctx, w, r, start, end)
			return true
		}
		if d.Reader == nil || !strings.HasPrefix(p, shardPrefix) {
			return false
		}
		start, end, ok := parseShardPath(p, shardPrefix)
		if !ok {
			http.NotFound(w, r)
			return true
		}
		d.shard(ctx, w, r, start, end)
	}
	return true
}

func discoveryNotFound(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		return
	}
	http.NotFound(w, r)
}

func (d Discovery) index(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	entries, err := d.collectShardEntries(ctx, shardPrefix, func(hostID uuid.UUID) ([]uuid.UUID, error) {
		return d.Reader.SitemapAnchors(ctx, d.SiteID, hostID, nominalRows)
	})
	if err != nil {
		sitemapUnavailable(w, r)
		return
	}
	if len(entries) == 0 {
		writeXML(w, r, sitemapURLs{XMLNS: xmlns})
		return
	}
	writeXML(w, r, sitemapIndex{XMLNS: xmlns, Entries: entries})
}

func (d Discovery) collectShardEntries(ctx context.Context, prefix string, anchorsFor func(hostID uuid.UUID) ([]uuid.UUID, error)) ([]sitemapLoc, error) {
	gardenPrefix, err := d.gardenPrefix(ctx)
	if err != nil {
		return nil, err
	}
	var entries []sitemapLoc
	appendHost := func(hostPrefix string, anchors []uuid.UUID) error {
		if len(entries)+len(anchors) > storage.MaxSitemapShards {
			return storage.ErrInvalid
		}
		for i, start := range anchors {
			if i == 0 {
				start = uuid.Nil
			}
			var end uuid.UUID
			if i+1 < len(anchors) {
				// Adjacent half-open ranges remain disjoint as rows are removed.
				end = anchors[i+1]
			}
			link, ok := AbsoluteURL(d.Origin, hostPrefix+prefix+start.String()+"."+end.String()+".xml")
			if !ok {
				return storage.ErrInvalid
			}
			entries = append(entries, sitemapLoc{Location: link.String()})
		}
		return nil
	}
	anchors, err := anchorsFor(d.HostID)
	if err != nil {
		return nil, err
	}
	if err := appendHost(gardenPrefix, anchors); err != nil {
		return nil, err
	}
	subs, err := d.openSubGardens(ctx)
	if err != nil {
		return nil, err
	}
	for _, g := range subs {
		subAnchors, err := anchorsFor(g.GardenID)
		if err != nil {
			return nil, err
		}
		if len(subAnchors) == 0 {
			continue
		}
		if err := appendHost("/"+strings.Join(g.Segments, "/"), subAnchors); err != nil {
			return nil, err
		}
	}
	return entries, nil
}

func (d Discovery) gardenPrefix(ctx context.Context) (string, error) {
	if d.AddressPolicy == nil {
		return "", nil
	}
	policy, err := d.AddressPolicy(ctx)
	if err != nil {
		return "", err
	}
	if len(policy.Garden.Segments) == 0 {
		return "", nil
	}
	return "/" + strings.Join(policy.Garden.Segments, "/"), nil
}

func (d Discovery) shard(ctx context.Context, w http.ResponseWriter, r *http.Request, start, end uuid.UUID) {
	rows, err := d.Reader.SitemapEntries(ctx, d.SiteID, d.HostID, start, end)
	if err != nil || len(rows) > storage.MaxSitemapRows {
		sitemapUnavailable(w, r)
		return
	}
	entries := make([]sitemapLoc, 0, len(rows))
	now := time.Now().UTC()
	var policy address.Policy
	var policyLoaded bool
	for _, row := range rows {
		link, ok, err := d.pageURL(ctx, &policy, &policyLoaded, row.Path)
		if err != nil {
			sitemapUnavailable(w, r)
			return
		}
		if !ok || len(link.String()) > maxURLLength {
			continue
		}
		entry := sitemapLoc{Location: link.String()}
		modified := row.UpdatedAt
		if d.SitemapLastModified != nil {
			override, err := d.SitemapLastModified(ctx, metadata.Identity{
				SiteID: d.SiteID, HostID: d.HostID, ContentID: row.ContentID, TypeID: row.TypeID,
				TypeNamespace: row.TypeNamespace, TypeKey: row.TypeKey, Locale: row.Locale,
				Path: row.Path, CanonicalURL: entry.Location, Revision: row.Revision,
				PublishedAt: row.PublishedAt, UpdatedAt: row.UpdatedAt, RenderedAt: now,
			})
			if err != nil {
				sitemapUnavailable(w, r)
				return
			}
			if !override.IsZero() {
				modified = override
			}
		}
		if !modified.IsZero() {
			entry.LastMod = modified.UTC().Format(time.RFC3339)
		}
		entries = append(entries, entry)
	}
	writeXML(w, r, sitemapURLs{XMLNS: xmlns, Entries: entries})
}

func parseShardPath(p, prefix string) (uuid.UUID, uuid.UUID, bool) {
	base, ok := strings.CutSuffix(strings.TrimPrefix(p, prefix), ".xml")
	if !ok {
		return uuid.Nil, uuid.Nil, false
	}
	lo, hi, ok := strings.Cut(base, ".")
	start, startErr := uuid.Parse(lo)
	end, endErr := uuid.Parse(hi)
	ok = ok && startErr == nil && endErr == nil && start.String() == lo && end.String() == hi &&
		(end == uuid.Nil || bytes.Compare(start[:], end[:]) < 0)
	return start, end, ok
}

func writeXML(w http.ResponseWriter, r *http.Request, root any) {
	body, err := xml.Marshal(root)
	if err != nil {
		sitemapUnavailable(w, r)
		return
	}
	writeDiscovery(w, r, "application/xml; charset=utf-8", append([]byte(xml.Header), body...))
}

func writeDiscovery(w http.ResponseWriter, r *http.Request, contentType string, body []byte) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		w.Write(body)
	}
}

func sitemapUnavailable(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusServiceUnavailable)
	if r.Method != http.MethodHead {
		io.WriteString(w, "Service Unavailable\n")
	}
}
