package storage

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

// SiteRedirect is one exact article redirect on a publication host together
// with the article it leads to. Version is the article's editorial version,
// which the per-article redirect endpoints require to change the alias.
type SiteRedirect struct {
	Path       string    `json:"path"`
	Status     int       `json:"status"`
	ContentID  uuid.UUID `json:"content_id"`
	Locale     string    `json:"locale"`
	Version    int64     `json:"version"`
	Title      string    `json:"title"`
	TargetPath string    `json:"target_path,omitempty"`
	Public     bool      `json:"public"`
}

type SiteRedirectPage struct {
	Items []SiteRedirect `json:"items"`
	Next  string         `json:"next,omitempty"`
}

// MaxSiteRedirectSearchBytes bounds the path fragment a redirect search accepts.
const MaxSiteRedirectSearchBytes = 256

// SiteRedirects lists a host's exact article redirects in path order, after
// the given normalized path. A non-empty contains keeps only paths holding
// that byte sequence. Retained nonpublic destinations use the publication
// title when present, otherwise the draft title. Withdrawal removes aliases.
func (s *Store) SiteRedirects(ctx context.Context, site, host uuid.UUID, after, contains string, limit int) (SiteRedirectPage, error) {
	if site == uuid.Nil || host == uuid.Nil || limit < 1 || limit > 100 ||
		len(contains) > MaxSiteRedirectSearchBytes || !utf8.ValidString(contains) || strings.ContainsRune(contains, 0) {
		return SiteRedirectPage{}, ErrInvalid
	}
	if after != "" {
		hostRoot, err := s.HostIsRoot(ctx, site, host)
		if err != nil {
			return SiteRedirectPage{}, err
		}
		normalized, err := NormalizeArticleRedirectPathForHost(after, hostRoot)
		if err != nil || normalized != after {
			return SiteRedirectPage{}, ErrInvalid
		}
	}
	// Select the page by the routes primary key first, then hydrate only
	// those rows with their article and current publication.
	selection := `SELECT normalized_path,redirect_status,content_id,site_id,host_id FROM routes
		WHERE site_id=? AND host_id=? AND kind='redirect' AND normalized_path>?`
	args := []any{s.id(site), s.id(host), after}
	if contains != "" {
		selection += ` AND normalized_path LIKE ? ESCAPE '!'`
		args = append(args, "%"+strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(contains)+"%")
	}
	selection += ` ORDER BY normalized_path LIMIT ?`
	args = append(args, limit+1)
	query := `SELECT r.normalized_path,r.redirect_status,i.content_id,i.locale,i.concurrency_version,i.trashed,
		COALESCE(p.title,a.title),COALESCE(p.canonical_path,''),COALESCE(p.visibility,'')
		FROM (` + selection + `) r
		JOIN content_items i ON i.content_id=r.content_id AND i.site_id=r.site_id
		JOIN article_revisions a ON a.content_id=i.content_id AND a.revision=i.draft_revision
		LEFT JOIN published_items p ON p.content_id=r.content_id AND p.site_id=r.site_id AND p.host_id=r.host_id
		ORDER BY r.normalized_path`
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return SiteRedirectPage{}, err
	}
	defer rows.Close()
	page := SiteRedirectPage{Items: make([]SiteRedirect, 0, limit)}
	for rows.Next() {
		if len(page.Items) == limit {
			page.Next = page.Items[limit-1].Path
			break
		}
		var item SiteRedirect
		var trashed bool
		var visibility string
		if err := rows.Scan(&item.Path, &item.Status, &item.ContentID, &item.Locale, &item.Version, &trashed,
			&item.Title, &item.TargetPath, &visibility); err != nil {
			return SiteRedirectPage{}, err
		}
		item.Public = visibility == "public" && !trashed
		if !item.Public {
			item.TargetPath = ""
		}
		page.Items = append(page.Items, item)
	}
	if err := rows.Close(); err != nil {
		return SiteRedirectPage{}, err
	}
	return page, rows.Err()
}
