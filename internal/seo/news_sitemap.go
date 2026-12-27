package seo

import (
	"context"
	"encoding/xml"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/language"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const (
	newsIndexPath   = "/sitemap-news.xml"
	newsShardPrefix = "/sitemap-news-"
	newsXMLNS       = "http://www.google.com/schemas/sitemap-news/0.9"
)

// NewsSitemapReader returns current indexable posts whose first publication
// falls in the news window, even if their title or canonical route has changed.
type NewsSitemapReader interface {
	NewsSitemapAnchors(context.Context, uuid.UUID, uuid.UUID) ([]uuid.UUID, error)
	NewsSitemapEntries(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID) ([]storage.NewsSitemapEntry, error)
}

// ValidateNewsName accepts an empty name to leave this optional sitemap off.
func ValidateNewsName(name string) error {
	if name == "" {
		return nil
	}
	if strings.TrimSpace(name) != name || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 200 ||
		strings.ContainsAny(name, "\uFFFE\uFFFF") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return errors.New("news publication name must be a single line of up to 200 characters without surrounding whitespace")
	}
	return nil
}

type newsPublication struct {
	Name     string `xml:"news:name"`
	Language string `xml:"news:language"`
}

type newsArticle struct {
	Publication newsPublication `xml:"news:publication"`
	PublishedAt string          `xml:"news:publication_date"`
	Title       string          `xml:"news:title"`
}

type newsURL struct {
	Location string      `xml:"loc"`
	Article  newsArticle `xml:"news:news"`
}

type newsURLs struct {
	XMLName xml.Name  `xml:"urlset"`
	XMLNS   string    `xml:"xmlns,attr"`
	NewsNS  string    `xml:"xmlns:news,attr"`
	Entries []newsURL `xml:"url"`
}

func (d Discovery) newsName() string {
	if d.NewsNameFunc != nil {
		return d.NewsNameFunc()
	}
	return d.NewsName
}

func (d Discovery) newsEnabled() bool {
	return d.NewsReader != nil && d.newsName() != ""
}

func (d Discovery) newsIndex(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	entries, err := d.collectShardEntries(ctx, newsShardPrefix, func(hostID uuid.UUID) ([]uuid.UUID, error) {
		return d.NewsReader.NewsSitemapAnchors(ctx, d.SiteID, hostID)
	})
	if err != nil {
		sitemapUnavailable(w, r)
		return
	}
	if len(entries) == 0 {
		writeXML(w, r, newsURLs{XMLNS: xmlns, NewsNS: newsXMLNS})
		return
	}
	writeXML(w, r, sitemapIndex{XMLNS: xmlns, Entries: entries})
}

func (d Discovery) newsShard(ctx context.Context, w http.ResponseWriter, r *http.Request, start, end uuid.UUID) {
	rows, err := d.NewsReader.NewsSitemapEntries(ctx, d.SiteID, d.HostID, start, end)
	if err != nil || len(rows) > storage.MaxNewsSitemapRows {
		// A previously fetched last shard can overflow during a publishing
		// burst. The current index supplies new disjoint ranges for the retry.
		sitemapUnavailable(w, r)
		return
	}
	doc := newsURLs{XMLNS: xmlns, NewsNS: newsXMLNS, Entries: make([]newsURL, 0, len(rows))}
	var policy address.Policy
	var policyLoaded bool
	for _, row := range rows {
		link, ok, err := d.pageURL(ctx, &policy, &policyLoaded, row.Path)
		if err != nil {
			sitemapUnavailable(w, r)
			return
		}
		lang := newsLanguage(row.Locale)
		if !ok || len(link.String()) > maxURLLength || lang == "" || strings.TrimSpace(row.Title) == "" || row.PublishedAt.IsZero() {
			continue
		}
		doc.Entries = append(doc.Entries, newsURL{link.String(), newsArticle{
			Publication: newsPublication{d.newsName(), lang}, PublishedAt: row.PublishedAt.UTC().Format(time.RFC3339), Title: row.Title,
		}})
	}
	writeXML(w, r, doc)
}

// Google News takes an ISO language code, with two script-specific Chinese
// values. Raw preserves an unspecified language instead of inferring English.
func newsLanguage(locale string) string {
	tag, err := language.Parse(locale)
	if err != nil {
		return ""
	}
	base, _, _ := tag.Raw()
	code := base.String()
	switch code {
	case "und", "zxx", "mul", "mis":
		return ""
	case "zh":
		script, _ := tag.Script()
		switch script.String() {
		case "Hans":
			return "zh-cn"
		case "Hant":
			return "zh-tw"
		default:
			return ""
		}
	}
	if base.IsPrivateUse() || (len(code) != 2 && len(code) != 3) {
		return ""
	}
	return code
}
