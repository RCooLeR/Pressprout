package seo

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/storage"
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

type Discovery struct {
	SiteID, HostID uuid.UUID
	Origin         url.URL
	Reader         SitemapReader
	ImageReader    ImageSitemapReader
	NewsReader     NewsSitemapReader
	NewsName       string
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
		body := "User-agent: *\nDisallow:\n"
		if d.Reader != nil {
			link, _ := AbsoluteURL(d.Origin, indexPath)
			body += "Sitemap: " + link.String() + "\n"
		}
		if d.ImageReader != nil {
			imageLink, _ := AbsoluteURL(d.Origin, imageIndexPath)
			body += "Sitemap: " + imageLink.String() + "\n"
		}
		if d.NewsReader != nil {
			newsLink, _ := AbsoluteURL(d.Origin, newsIndexPath)
			body += "Sitemap: " + newsLink.String() + "\n"
		}
		writeDiscovery(w, r, "text/plain; charset=utf-8", []byte(body))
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
		if d.NewsReader == nil {
			discoveryNotFound(w, r)
			return true
		}
		d.newsIndex(ctx, w, r)
	default:
		if strings.HasPrefix(p, newsShardPrefix) {
			start, end, ok := parseShardPath(p, newsShardPrefix)
			if d.NewsReader == nil || !ok {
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
	anchors, err := d.Reader.SitemapAnchors(ctx, d.SiteID, d.HostID, nominalRows)
	if err != nil || len(anchors) > storage.MaxSitemapShards {
		sitemapUnavailable(w, r)
		return
	}
	if len(anchors) == 0 {
		writeXML(w, r, sitemapURLs{XMLNS: xmlns})
		return
	}
	d.writeIndex(w, r, anchors, shardPrefix)
}

func (d Discovery) writeIndex(w http.ResponseWriter, r *http.Request, anchors []uuid.UUID, prefix string) {
	entries := make([]sitemapLoc, 0, len(anchors))
	for i, start := range anchors {
		if i == 0 {
			start = uuid.Nil
		}
		var end uuid.UUID
		if i+1 < len(anchors) {
			// Adjacent half-open ranges remain disjoint as rows are removed.
			end = anchors[i+1]
		}
		link, ok := AbsoluteURL(d.Origin, prefix+start.String()+"."+end.String()+".xml")
		if !ok {
			sitemapUnavailable(w, r)
			return
		}
		entries = append(entries, sitemapLoc{Location: link.String()})
	}
	writeXML(w, r, sitemapIndex{XMLNS: xmlns, Entries: entries})
}

func (d Discovery) shard(ctx context.Context, w http.ResponseWriter, r *http.Request, start, end uuid.UUID) {
	rows, err := d.Reader.SitemapEntries(ctx, d.SiteID, d.HostID, start, end)
	if err != nil || len(rows) > storage.MaxSitemapRows {
		sitemapUnavailable(w, r)
		return
	}
	entries := make([]sitemapLoc, 0, len(rows))
	for _, row := range rows {
		link, ok := AbsoluteURL(d.Origin, row.Path)
		if !ok || len(link.String()) > maxURLLength {
			continue
		}
		entry := sitemapLoc{Location: link.String()}
		if !row.UpdatedAt.IsZero() {
			entry.LastMod = row.UpdatedAt.UTC().Format(time.RFC3339)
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
