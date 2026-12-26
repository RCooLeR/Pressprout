package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

// ErrArticleRedirectRemoved tells a CSV operator to review an explicit
// publisher removal. Other callers can handle it as an ordinary conflict.
var ErrArticleRedirectRemoved = fmt.Errorf("%w: a publisher explicitly removed this redirect", ErrConflict)

type ArticleRedirect struct {
	Path   string `json:"path"`
	Status int    `json:"status"`
}

type ArticleRedirectPage struct {
	Items   []ArticleRedirect `json:"items"`
	Next    string            `json:"next,omitempty"`
	Version int64             `json:"version"`
}

const redirectListingColumns = `SELECT normalized_path,redirect_status FROM routes`
const redirectListingOwner = ` WHERE content_id=? AND site_id=? AND host_id=? AND kind='redirect'`

// ArticleRedirects reads one page and its editorial version in one snapshot.
// Locale restricts the page to aliases below the article's language prefix; an article in the
// host's default language has no prefix, so every alias is listed.
func (s *Store) ArticleRedirects(ctx context.Context, site, host, contentID uuid.UUID, locale, after string, limit int) (ArticleRedirectPage, error) {
	if site == uuid.Nil || host == uuid.Nil || contentID == uuid.Nil || limit < 1 || limit > 100 {
		return ArticleRedirectPage{}, ErrInvalid
	}
	if after != "" {
		hostRoot, err := s.HostIsRoot(ctx, site, host)
		if err != nil {
			return ArticleRedirectPage{}, err
		}
		normalized, err := NormalizeArticleRedirectPathForHost(after, hostRoot)
		if err != nil || normalized != after {
			return ArticleRedirectPage{}, ErrInvalid
		}
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ArticleRedirectPage{}, err
	}
	defer tx.Rollback()
	current, err := s.articleRedirectPublication(ctx, tx, site, host, contentID)
	if err != nil {
		return ArticleRedirectPage{}, err
	}
	page := ArticleRedirectPage{Items: make([]ArticleRedirect, 0, limit), Version: current.version}
	base := redirectListingColumns
	if s.engine != PostgreSQL {
		// MySQL-family optimizers can prefer the route primary key or an
		// index intersection and scan rows for other article owners.
		base += " FORCE INDEX (routes_redirect_listing_idx)"
	}
	base += redirectListingOwner
	query := base + " AND normalized_path>? ORDER BY normalized_path LIMIT ?"
	args := []any{s.id(contentID), s.id(site), s.id(host), after, limit + 1}
	root := ""
	if locale != "" {
		if locale != current.locale {
			return ArticleRedirectPage{}, ErrNotFound
		}
		layout, err := s.languageLayout(ctx, tx, site, host)
		if err != nil {
			return ArticleRedirectPage{}, err
		}
		root = layout.Prefix(locale)
	}
	if root != "" {
		// Routes sort by bytes on all engines. The byte immediately after
		// '/' bounds all paths below this locale without a wildcard scan.
		// The locale root is a point lookup. Bound the descendant range
		// before sorting the union of both results.
		query = `SELECT normalized_path,redirect_status FROM (` + base + ` AND normalized_path=? AND normalized_path>?
			UNION ALL
			SELECT normalized_path,redirect_status FROM (` + base + `
				AND normalized_path>=? AND normalized_path<? AND normalized_path>?
				ORDER BY normalized_path LIMIT ?
			) AS descendants
		) AS matching ORDER BY normalized_path LIMIT ?`
		args = []any{s.id(contentID), s.id(site), s.id(host), root, after,
			s.id(contentID), s.id(site), s.id(host), root + "/", root + "0", after, limit + 1, limit + 1}
	}
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return ArticleRedirectPage{}, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(page.Items) == limit {
			page.Next = page.Items[limit-1].Path
			break
		}
		var item ArticleRedirect
		if err := rows.Scan(&item.Path, &item.Status); err != nil {
			return ArticleRedirectPage{}, err
		}
		page.Items = append(page.Items, item)
	}
	if err := rows.Close(); err != nil {
		return ArticleRedirectPage{}, err
	}
	if err := rows.Err(); err != nil {
		return ArticleRedirectPage{}, err
	}
	return page, tx.Commit()
}

type redirectPublication struct {
	locale, canonicalPath         string
	version, revision, generation int64
}

func (s *Store) articleRedirectPublication(ctx context.Context, tx *sql.Tx, site, host, contentID uuid.UUID) (redirectPublication, error) {
	var result redirectPublication
	err := tx.QueryRowContext(ctx, s.bind(`SELECT i.locale,p.canonical_path,i.concurrency_version,p.revision,p.publication_generation
		FROM published_items p
		JOIN content_items i ON i.content_id=p.content_id AND i.site_id=p.site_id
		JOIN content_types t ON t.site_id=p.site_id AND t.type_id=p.type_id AND t.provisioning_state='active'
		JOIN routes r ON r.site_id=p.site_id AND r.host_id=p.host_id AND r.normalized_path=p.canonical_path
			AND r.content_id=p.content_id AND r.kind='canonical'
		WHERE p.site_id=? AND p.host_id=? AND p.content_id=? AND p.visibility='public' AND i.trashed=FALSE`),
		s.id(site), s.id(host), s.id(contentID)).
		Scan(&result.locale, &result.canonicalPath, &result.version, &result.revision, &result.generation)
	if errors.Is(err, sql.ErrNoRows) {
		return redirectPublication{}, ErrNotFound
	}
	return result, err
}

type redirectWriteMode int

const (
	redirectEdit redirectWriteMode = iota
	redirectAdd
	redirectImport
)

// ErrArticleRedirectExists identifies the same article's alias with another status.
var ErrArticleRedirectExists = fmt.Errorf("%w: redirect status already set", ErrConflict)

// AddArticleRedirect allows deliberate recreation but never changes an existing status.
func (s *Store) AddArticleRedirect(ctx context.Context, change PublicationChange, host uuid.UUID, path string, status int) (int64, error) {
	if !ValidArticleRedirectStatus(status) {
		return 0, ErrInvalid
	}
	return s.editArticleRedirect(ctx, change, host, path, status, "", redirectAdd)
}

// SetArticleRedirect adds or updates an exact source path for the current
// public article. Status zero removes the alias. No-ops preserve the version.
func (s *Store) SetArticleRedirect(ctx context.Context, change PublicationChange, host uuid.UUID, rawPath string, status int) (int64, error) {
	return s.editArticleRedirect(ctx, change, host, rawPath, status, "", redirectEdit)
}

// ImportArticleRedirect claims an alias without replacing another redirect.
// A nonempty expectedCanonical also pins the destination looked up by path.
func (s *Store) ImportArticleRedirect(ctx context.Context, change PublicationChange, host uuid.UUID, path string, status int, expectedCanonical string) (int64, error) {
	if !ValidArticleRedirectStatus(status) {
		return 0, ErrInvalid
	}
	if expectedCanonical != "" {
		normalized, err := normalizePath(expectedCanonical)
		if err != nil {
			return 0, err
		}
		expectedCanonical = normalized
	}
	return s.editArticleRedirect(ctx, change, host, path, status, expectedCanonical, redirectImport)
}

func (s *Store) editArticleRedirect(ctx context.Context, change PublicationChange, host uuid.UUID, rawPath string, status int, expectedCanonical string, mode redirectWriteMode) (int64, error) {
	if host == uuid.Nil || (status != 0 && !ValidArticleRedirectStatus(status)) {
		return 0, ErrInvalid
	}
	path, err := normalizePath(rawPath)
	if err != nil {
		return 0, err
	}

	var version int64
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		if status != 0 {
			hostRoot, err := s.hostIsRootTx(ctx, tx, change.SiteID, host)
			if err != nil {
				return err
			}
			if IsReservedPathForHost(path, hostRoot) {
				return ErrReservedPath
			}
		}
		t, err := s.lockPublication(ctx, tx, change)
		if err != nil {
			return err
		}
		current, err := s.articleRedirectPublication(ctx, tx, change.SiteID, host, change.ContentID)
		if err != nil {
			return err
		}
		if expectedCanonical != "" && current.canonicalPath != expectedCanonical {
			return ErrConflict
		}
		args := []any{s.id(change.SiteID), s.id(host), path}
		var owner uuid.UUID
		var kind string
		var prior int
		err = tx.QueryRowContext(ctx, s.bind(`SELECT content_id,kind,redirect_status FROM routes
			WHERE site_id=? AND host_id=? AND normalized_path=? FOR UPDATE`), args...).Scan(&owner, &kind, &prior)
		missing := errors.Is(err, sql.ErrNoRows)
		if err != nil && !missing {
			return err
		}
		if !missing && (kind != "redirect" || owner != change.ContentID) {
			return ErrConflict
		}
		if !missing && mode != redirectEdit && status != prior {
			return ErrArticleRedirectExists
		}
		version = current.version
		if missing && status == 0 || !missing && status == prior {
			return nil
		}
		action := "content.redirect_set"
		switch {
		case missing:
			_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO routes(site_id,host_id,normalized_path,content_id,kind,redirect_status)
				VALUES (?,?,?,?,'redirect',?)`), append(args, s.id(change.ContentID), status)...)
			if uniqueViolation(err) {
				return ErrConflict
			}
			if err == nil {
				// Check the recorded removal after claiming the route row.
				// A publisher on another article may have added and removed
				// the same source while this import was waiting to insert it.
				err = s.reconcileRedirectRemoval(ctx, tx, args, mode == redirectImport)
			}
		case status == 0:
			action = "content.redirect_removed"
			_, err = tx.ExecContext(ctx, s.bind("DELETE FROM routes WHERE site_id=? AND host_id=? AND normalized_path=?"), args...)
			if err == nil {
				err = s.recordRedirectRemoval(ctx, tx, args)
			}
		default:
			_, err = tx.ExecContext(ctx, s.bind("UPDATE routes SET redirect_status=? WHERE site_id=? AND host_id=? AND normalized_path=?"),
				status, args[0], args[1], args[2])
		}
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind("UPDATE content_items SET concurrency_version=concurrency_version+1 WHERE site_id=? AND content_id=?"),
			s.id(change.SiteID), s.id(change.ContentID)); err != nil {
			return err
		}
		version++
		// An alias edit leaves an otherwise current WordPress checkpoint
		// eligible for retry. A previously diverged checkpoint stays stale.
		if _, err = tx.ExecContext(ctx, s.bind(`UPDATE wordpress_import_items SET content_version=?
			WHERE site_id=? AND content_id=? AND content_version=? AND draft_revision=?`),
			version, s.id(change.SiteID), s.id(change.ContentID), current.version, t.draftRevision); err != nil {
			return err
		}
		// Alias edits do not publish a revision or enqueue a publication event.
		t.generation = current.generation
		return s.insertPublicationAudit(ctx, tx, t, current.revision, action, s.now().UTC(), &RedirectAudit{
			HostID: host, Path: path, OldStatus: prior, NewStatus: status,
		})
	})
	if err != nil {
		return 0, err
	}
	return version, nil
}

func (s *Store) reconcileRedirectRemoval(ctx context.Context, tx *sql.Tx, pathArgs []any, createOnly bool) error {
	const key = " FROM article_redirect_removals WHERE site_id=? AND host_id=? AND normalized_path=?"
	if !createOnly {
		_, err := tx.ExecContext(ctx, s.bind("DELETE"+key), pathArgs...)
		return err
	}
	var removed bool
	err := tx.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1"+key+")"), pathArgs...).Scan(&removed)
	if err == nil && removed {
		return ErrArticleRedirectRemoved
	}
	return err
}

func (s *Store) recordRedirectRemoval(ctx context.Context, tx *sql.Tx, pathArgs []any) error {
	query := "INSERT INTO article_redirect_removals(site_id,host_id,normalized_path) VALUES (?,?,?)"
	if s.engine == PostgreSQL {
		query += " ON CONFLICT(site_id,host_id,normalized_path) DO NOTHING"
	} else {
		query += " ON DUPLICATE KEY UPDATE normalized_path=normalized_path"
	}
	_, err := tx.ExecContext(ctx, s.bind(query), pathArgs...)
	return err
}
