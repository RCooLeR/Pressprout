package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

const maxExternalRedirectTargetBytes = 2048

// ExternalRedirect maps an exact path or /* prefix on one host to an external
// https:// URL or a site-relative path (optionally with query, #fragment, or
// trailing /* rest-of-path forwarding).
type ExternalRedirect struct {
	Source string `json:"source"`
	Target string `json:"target"`
	// TargetGardenID is the garden in which a site-relative Target starts. Nil
	// is the garden of the rule. The public address follows that garden when it
	// gets another address.
	TargetGardenID *uuid.UUID `json:"target_garden_id,omitempty"`
	Status         int        `json:"status"`
	Version        int64      `json:"version"`
	IsPrefix       bool       `json:"is_prefix"`
	UpdatedAt      time.Time  `json:"updated_at,omitzero"`
	UpdatedBy      *uuid.UUID `json:"updated_by,omitempty"`
}

// ExternalRedirectAudit records one immutable operator change to an external,
// prefix-rest, or fragment redirect rule.
type ExternalRedirectAudit struct {
	Source  string `json:"source"`
	Version int64  `json:"version"`
	Action  string `json:"action"`
	Target  string `json:"target"`
	// TargetGardenID is the garden of the target, when it was not the rule's own.
	TargetGardenID *uuid.UUID `json:"target_garden_id,omitempty"`
	Status         int        `json:"status"`
	ActorID        *uuid.UUID `json:"actor_id,omitempty"`
	OccurredAt     time.Time  `json:"occurred_at"`
}

// NormalizeExternalRedirectSource validates an exact redirect path or a prefix
// rule ending in /* on a host root.
func NormalizeExternalRedirectSource(raw string) (source string, isPrefix bool, err error) {
	return NormalizeExternalRedirectSourceForHost(raw, true)
}

// NormalizeExternalRedirectSourceForHost validates an exact redirect path or a
// prefix rule ending in /* on a host root (hostRoot=true) or sub-garden
// (hostRoot=false).
func NormalizeExternalRedirectSourceForHost(raw string, hostRoot bool) (source string, isPrefix bool, err error) {
	if strings.HasSuffix(raw, "/*") {
		prefix, err := patternRedirectPrefixForHost(raw, hostRoot)
		if err != nil {
			return "", false, err
		}
		full := prefix + "/*"
		if len(full) > 512 {
			return "", false, fmt.Errorf("%w: redirect source exceeds 512 bytes", ErrInvalid)
		}
		return full, true, nil
	}
	normalized, err := NormalizeArticleRedirectPathForHost(raw, hostRoot)
	if err != nil {
		return "", false, err
	}
	if normalized == "/" || strings.ContainsRune(normalized, '*') || len(normalized) > 512 {
		return "", false, fmt.Errorf("%w: invalid redirect source path", ErrInvalid)
	}
	return normalized, false, nil
}

// NormalizeExternalRedirectTarget validates an external https:// URL or a
// site-relative /path target, supporting optional query strings, #fragments,
// and (when isPrefix is true) a trailing /* rest-of-path placeholder.
func NormalizeExternalRedirectTarget(raw string, isPrefix bool) (string, error) {
	return NormalizeExternalRedirectTargetForHost(raw, isPrefix, true)
}

// NormalizeExternalRedirectTargetForHost validates an external https:// URL or
// site-relative /path target for a host root (hostRoot=true) or sub-garden
// (hostRoot=false).
func NormalizeExternalRedirectTargetForHost(raw string, isPrefix, hostRoot bool) (string, error) {
	if raw == "" || len(raw) > maxExternalRedirectTargetBytes || !utf8.ValidString(raw) ||
		strings.IndexFunc(raw, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 {
		return "", fmt.Errorf("%w: invalid redirect target", ErrInvalid)
	}
	if strings.HasPrefix(raw, "https://") {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Opaque != "" || parsed.Hostname() == "" {
			return "", fmt.Errorf("%w: external redirect target must be a valid https:// URL", ErrInvalid)
		}
		if len(parsed.Fragment) > 256 || strings.ContainsRune(parsed.Fragment, '#') {
			return "", fmt.Errorf("%w: invalid redirect target fragment", ErrInvalid)
		}
		if strings.HasSuffix(parsed.Path, "/*") {
			if !isPrefix {
				return "", fmt.Errorf("%w: target /* requires a prefix source ending in /*", ErrInvalid)
			}
			prefixPath := strings.TrimSuffix(parsed.Path, "/*")
			if strings.ContainsRune(prefixPath, '*') {
				return "", fmt.Errorf("%w: target may contain at most one trailing /*", ErrInvalid)
			}
		} else if strings.ContainsRune(parsed.Path, '*') {
			return "", fmt.Errorf("%w: target path must not contain wildcard characters except trailing /*", ErrInvalid)
		}
		return parsed.String(), nil
	}
	if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return "", fmt.Errorf("%w: redirect target must start with https:// or /", ErrInvalid)
	}
	beforeFrag, fragment, hasFrag := strings.Cut(raw, "#")
	if hasFrag && (len(fragment) > 256 || strings.ContainsRune(fragment, '#')) {
		return "", fmt.Errorf("%w: invalid redirect target fragment", ErrInvalid)
	}
	pathPart, queryPart, hasQuery := strings.Cut(beforeFrag, "?")
	var normalizedPath string
	if strings.HasSuffix(pathPart, "/*") {
		if !isPrefix {
			return "", fmt.Errorf("%w: target /* requires a prefix source ending in /*", ErrInvalid)
		}
		// A lone /* keeps the whole rest, for a section that became a garden.
		if pathPart != "/*" {
			prefix, err := patternRedirectPrefixForHost(pathPart, hostRoot)
			if err != nil {
				return "", err
			}
			pathPart = prefix + "/*"
		}
		normalizedPath = pathPart
	} else {
		if strings.ContainsRune(pathPart, '*') {
			return "", fmt.Errorf("%w: invalid wildcard in redirect target", ErrInvalid)
		}
		if pathPart == "/" {
			normalizedPath = "/"
		} else {
			var err error
			normalizedPath, err = NormalizeArticleRedirectPathForHost(pathPart, hostRoot)
			if err != nil {
				return "", err
			}
		}
	}
	out := normalizedPath
	if hasQuery {
		out += "?" + queryPart
	}
	if hasFrag {
		out += "#" + fragment
	}
	if len(out) > maxExternalRedirectTargetBytes {
		return "", fmt.Errorf("%w: redirect target exceeds 2048 bytes", ErrInvalid)
	}
	return out, nil
}

// SetExternalRedirect creates, reactivates, or updates an external, prefix-rest,
// or fragment redirect rule using optimistic concurrency (expected=0 creates
// or reactivates a tombstoned rule) and records an immutable audit row.
func (s *Store) SetExternalRedirect(ctx context.Context, site, host, actor uuid.UUID, expected int64, rule ExternalRedirect) (ExternalRedirect, error) {
	if site == uuid.Nil || host == uuid.Nil || expected < 0 || expected == math.MaxInt64 || !ValidArticleRedirectStatus(rule.Status) {
		return ExternalRedirect{}, ErrInvalid
	}
	hostRoot, err := s.HostIsRoot(ctx, site, host)
	if err != nil {
		return ExternalRedirect{}, err
	}
	source, isPrefix, err := NormalizeExternalRedirectSourceForHost(rule.Source, hostRoot)
	if err != nil {
		return ExternalRedirect{}, err
	}
	targetGarden, targetRoot := rule.TargetGardenID, hostRoot
	if targetGarden != nil && *targetGarden == host {
		targetGarden = nil
	}
	if targetGarden != nil {
		if strings.HasPrefix(rule.Target, "https://") {
			return ExternalRedirect{}, fmt.Errorf("%w: a target in a garden starts with /", ErrInvalid)
		}
		if err := s.checkRedirectGarden(ctx, site, *targetGarden); err != nil {
			return ExternalRedirect{}, err
		}
		if targetRoot, err = s.HostIsRoot(ctx, site, *targetGarden); err != nil {
			return ExternalRedirect{}, err
		}
	}
	target, err := NormalizeExternalRedirectTargetForHost(rule.Target, isPrefix, targetRoot)
	if err != nil {
		return ExternalRedirect{}, err
	}
	// Strip #fragment before checking self-redirection: HTTP clients never send
	// fragments to the server, so /foo -> /foo#top would cause an infinite loop.
	targetNoFrag, _, _ := strings.Cut(target, "#")
	if targetGarden == nil && targetNoFrag == source {
		return ExternalRedirect{}, fmt.Errorf("%w: redirect target cannot match source", ErrInvalid)
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	var actorArg any
	var actorPtr *uuid.UUID
	if actor != uuid.Nil {
		actorArg = s.id(actor)
		a := actor
		actorPtr = &a
	}
	saved := ExternalRedirect{
		Source:         source,
		Target:         target,
		TargetGardenID: targetGarden,
		Status:         rule.Status,
		IsPrefix:       isPrefix,
		UpdatedAt:      now,
		UpdatedBy:      actorPtr,
	}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		checkPath := strings.TrimSuffix(source, "/*")
		if err := s.checkGardenAddressClaimTx(ctx, tx, site, host, checkPath); err != nil {
			return err
		}
		if targetGarden != nil {
			var state string
			lock := " FOR SHARE"
			if s.engine != PostgreSQL {
				lock = " LOCK IN SHARE MODE"
			}
			gErr := tx.QueryRowContext(ctx, s.bind(`SELECT state FROM gardens WHERE site_id=? AND garden_id=?`+lock),
				s.id(site), s.id(*targetGarden)).Scan(&state)
			if errors.Is(gErr, sql.ErrNoRows) {
				return ErrNotFound
			}
			if gErr != nil {
				return gErr
			}
			if state == GardenStateSeparate {
				return fmt.Errorf("%w: target garden uses its own domain; enter its full https:// address instead", ErrInvalid)
			}
		}
		var oldTarget string
		var oldGarden uuid.NullUUID
		var oldStatus int
		var oldVersion int64
		var active bool
		err := tx.QueryRowContext(ctx, s.bind(`SELECT target_url,target_garden_id,status,version,active FROM external_redirects
			WHERE site_id=? AND host_id=? AND source_path=? FOR UPDATE`), s.id(site), s.id(host), source).
			Scan(&oldTarget, &oldGarden, &oldStatus, &oldVersion, &active)
		if errors.Is(err, sql.ErrNoRows) {
			if expected != 0 {
				return ErrConflict
			}
			saved.Version = 1
			_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO external_redirects
				(site_id,host_id,source_path,is_prefix,target_url,target_garden_id,status,version,active,updated_at,updated_by)
				VALUES (?,?,?,?,?,?,?,1,TRUE,?,?)`),
				s.id(site), s.id(host), source, isPrefix, target, s.nullID(targetGarden), saved.Status, now, actorArg)
			if uniqueViolation(err) {
				return ErrConflict
			}
			if err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else {
			if (active && expected != oldVersion) || (!active && expected != 0) {
				return ErrConflict
			}
			if active && oldTarget == target && oldStatus == saved.Status && sameGarden(oldGarden, targetGarden) {
				saved.Version = oldVersion
				return nil
			}
			if oldVersion == math.MaxInt64 {
				return ErrConflict
			}
			saved.Version = oldVersion + 1
			_, err = tx.ExecContext(ctx, s.bind(`UPDATE external_redirects
				SET is_prefix=?,target_url=?,target_garden_id=?,status=?,version=?,active=TRUE,updated_at=?,updated_by=?
				WHERE site_id=? AND host_id=? AND source_path=?`),
				isPrefix, target, s.nullID(targetGarden), saved.Status, saved.Version, now, actorArg, s.id(site), s.id(host), source)
			if err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO external_redirect_audit
			(site_id,host_id,source_path,version,action,target_url,target_garden_id,status,actor_id,occurred_at)
			VALUES (?,?,?,?,'set',?,?,?,?,?)`),
			s.id(site), s.id(host), source, saved.Version, target, s.nullID(targetGarden), saved.Status, actorArg, now)
		return err
	})
	if err != nil {
		return ExternalRedirect{}, err
	}
	return saved, nil
}

// RemoveExternalRedirect soft-deletes an active redirect rule under optimistic
// concurrency and records a removal audit row so versions are never reused.
func (s *Store) RemoveExternalRedirect(ctx context.Context, site, host, actor uuid.UUID, rawSource string, expected int64) error {
	if site == uuid.Nil || host == uuid.Nil || expected < 1 || expected == math.MaxInt64 {
		return ErrInvalid
	}
	hostRoot, err := s.HostIsRoot(ctx, site, host)
	if err != nil {
		return err
	}
	source, _, err := NormalizeExternalRedirectSourceForHost(rawSource, hostRoot)
	if err != nil {
		return err
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	var actorArg any
	if actor != uuid.Nil {
		actorArg = s.id(actor)
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		var oldTarget string
		var oldGarden uuid.NullUUID
		var oldStatus int
		var oldVersion int64
		var active bool
		err := tx.QueryRowContext(ctx, s.bind(`SELECT target_url,target_garden_id,status,version,active FROM external_redirects
			WHERE site_id=? AND host_id=? AND source_path=? FOR UPDATE`), s.id(site), s.id(host), source).
			Scan(&oldTarget, &oldGarden, &oldStatus, &oldVersion, &active)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && (!active || oldVersion != expected || oldVersion == math.MaxInt64)) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		nextVersion := oldVersion + 1
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE external_redirects
			SET active=FALSE,version=?,updated_at=?,updated_by=?
			WHERE site_id=? AND host_id=? AND source_path=?`),
			nextVersion, now, actorArg, s.id(site), s.id(host), source); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO external_redirect_audit
			(site_id,host_id,source_path,version,action,target_url,target_garden_id,status,actor_id,occurred_at)
			VALUES (?,?,?,?,'remove',?,?,?,?,?)`),
			s.id(site), s.id(host), source, nextVersion, oldTarget, s.nullID(gardenPointer(oldGarden)), oldStatus, actorArg, now)
		return err
	})
}

// ListExternalRedirects lists active external, prefix-rest, and fragment rules
// in keyset order by source path.
func (s *Store) ListExternalRedirects(ctx context.Context, site, host uuid.UUID, after string, limit int) ([]ExternalRedirect, error) {
	if site == uuid.Nil || host == uuid.Nil || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	if after != "" {
		hostRoot, err := s.HostIsRoot(ctx, site, host)
		if err != nil {
			return nil, err
		}
		after, _, err = NormalizeExternalRedirectSourceForHost(after, hostRoot)
		if err != nil {
			return nil, err
		}
	}
	const query = `SELECT source_path,is_prefix,target_url,target_garden_id,status,version,updated_at,updated_by
		FROM external_redirects
		WHERE site_id=? AND host_id=? AND source_path>? AND active=TRUE
		ORDER BY source_path LIMIT ?`
	rows, err := s.db.QueryContext(ctx, s.bind(query), s.id(site), s.id(host), after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ExternalRedirect, 0, limit)
	for rows.Next() {
		var item ExternalRedirect
		var actor, garden uuid.NullUUID
		if err := rows.Scan(&item.Source, &item.IsPrefix, &item.Target, &garden, &item.Status, &item.Version, &item.UpdatedAt, &actor); err != nil {
			return nil, err
		}
		item.TargetGardenID = gardenPointer(garden)
		item.UpdatedAt = item.UpdatedAt.UTC()
		if actor.Valid {
			a := actor.UUID
			item.UpdatedBy = &a
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ListExternalRedirectHistory lists immutable audit entries for one source (or
// all sources on the host when rawSource is empty), newest first.
func (s *Store) ListExternalRedirectHistory(ctx context.Context, site, host uuid.UUID, rawSource string, limit int) ([]ExternalRedirectAudit, error) {
	if site == uuid.Nil || host == uuid.Nil || limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}
	var query string
	var args []any
	if rawSource != "" {
		hostRoot, err := s.HostIsRoot(ctx, site, host)
		if err != nil {
			return nil, err
		}
		source, _, err := NormalizeExternalRedirectSourceForHost(rawSource, hostRoot)
		if err != nil {
			return nil, err
		}
		query = `SELECT source_path,version,action,target_url,target_garden_id,status,actor_id,occurred_at
			FROM external_redirect_audit
			WHERE site_id=? AND host_id=? AND source_path=?
			ORDER BY version DESC LIMIT ?`
		args = []any{s.id(site), s.id(host), source, limit}
	} else {
		query = `SELECT source_path,version,action,target_url,target_garden_id,status,actor_id,occurred_at
			FROM external_redirect_audit
			WHERE site_id=? AND host_id=?
			ORDER BY occurred_at DESC, source_path ASC, version DESC LIMIT ?`
		args = []any{s.id(site), s.id(host), limit}
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ExternalRedirectAudit, 0, limit)
	for rows.Next() {
		var entry ExternalRedirectAudit
		var actor, garden uuid.NullUUID
		if err := rows.Scan(&entry.Source, &entry.Version, &entry.Action, &entry.Target, &garden, &entry.Status, &actor, &entry.OccurredAt); err != nil {
			return nil, err
		}
		entry.TargetGardenID = gardenPointer(garden)
		entry.OccurredAt = entry.OccurredAt.UTC()
		if actor.Valid {
			a := actor.UUID
			entry.ActorID = &a
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}

func gardenPointer(garden uuid.NullUUID) *uuid.UUID {
	if !garden.Valid {
		return nil
	}
	return &garden.UUID
}

func sameGarden(old uuid.NullUUID, garden *uuid.UUID) bool {
	return old.Valid == (garden != nil) && (garden == nil || old.UUID == *garden)
}

// checkRedirectGarden refuses a garden whose public address this site does not
// know: one that does not exist, or one that runs on a host of its own.
func (s *Store) checkRedirectGarden(ctx context.Context, site, garden uuid.UUID) error {
	var state string
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT state FROM gardens WHERE site_id=? AND garden_id=?`), s.id(site), s.id(garden)).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: the garden of the redirect target does not exist", ErrInvalid)
	}
	if err == nil && state == GardenStateSeparate {
		return fmt.Errorf("%w: use the complete https:// address for a garden on its own host", ErrInvalid)
	}
	return err
}

// ResolvedExternalRedirect is the target of a rule for one request.
type ResolvedExternalRedirect struct {
	Target string
	Status int
	// GardenID is the garden in which a site-relative Target starts, or uuid.Nil
	// for the garden of the request.
	GardenID uuid.UUID
}

// ResolveExternalRedirect resolves an exact rule or longest matching prefix
// rule for escapedPath on (site, host), never shadowing a live route row.
func (s *Store) ResolveExternalRedirect(ctx context.Context, site, host uuid.UUID, escapedPath string) (ResolvedExternalRedirect, error) {
	if site == uuid.Nil || host == uuid.Nil {
		return ResolvedExternalRedirect{}, ErrInvalid
	}
	hostRoot, err := s.HostIsRoot(ctx, site, host)
	if err != nil {
		return ResolvedExternalRedirect{}, err
	}
	path, err := NormalizeArticleRedirectPathForHost(escapedPath, hostRoot)
	if err != nil {
		return ResolvedExternalRedirect{}, ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ResolvedExternalRedirect{}, err
	}
	defer tx.Rollback()

	// Live canonical/article-redirect routes always take precedence.
	var routeExists bool
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM routes WHERE site_id=? AND host_id=? AND normalized_path=?)`),
		s.id(site), s.id(host), path).Scan(&routeExists); err != nil {
		return ResolvedExternalRedirect{}, err
	}
	if routeExists {
		return ResolvedExternalRedirect{}, ErrNotFound
	}

	// 1. Exact source path match takes precedence over any prefix rule.
	var target string
	var status int
	var garden uuid.NullUUID
	started := time.Now()
	const exactSQL = `SELECT target_url,target_garden_id,status FROM external_redirects
		WHERE site_id=? AND host_id=? AND source_path=? AND is_prefix=FALSE AND active=TRUE`
	err = tx.QueryRowContext(ctx, s.bind(exactSQL), s.id(site), s.id(host), path).Scan(&target, &garden, &status)
	diagnostics.SQL(ctx, "public_external_redirect_exact", exactSQL, started)
	if err == nil {
		if garden.Valid && garden.UUID != uuid.Nil {
			open, oErr := s.isGardenOpenTx(ctx, tx, site, garden.UUID)
			if oErr != nil {
				return ResolvedExternalRedirect{}, oErr
			}
			if !open {
				return ResolvedExternalRedirect{}, ErrNotFound
			}
		}
		if err := tx.Commit(); err != nil {
			return ResolvedExternalRedirect{}, err
		}
		return ResolvedExternalRedirect{target, status, garden.UUID}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return ResolvedExternalRedirect{}, err
	}

	// 2. Longest matching prefix rule ending in /*.
	prefixes := make([]any, 0, maxPatternPrefixSegments)
	for i := 1; i < len(path) && len(prefixes) < maxPatternPrefixSegments; i++ {
		if path[i] == '/' {
			prefixes = append(prefixes, path[:i]+"/*")
		}
	}
	if len(prefixes) == 0 {
		return ResolvedExternalRedirect{}, ErrNotFound
	}
	prefixArgs := append([]any{s.id(site), s.id(host)}, prefixes...)
	prefixSQL := `SELECT source_path,target_url,target_garden_id,status FROM external_redirects
		WHERE site_id=? AND host_id=? AND is_prefix=TRUE AND active=TRUE AND source_path IN (` +
		strings.Repeat("?,", len(prefixes)-1) + `?) ORDER BY OCTET_LENGTH(source_path) DESC LIMIT 1`
	var source string
	started = time.Now()
	err = tx.QueryRowContext(ctx, s.bind(prefixSQL), prefixArgs...).Scan(&source, &target, &garden, &status)
	diagnostics.SQL(ctx, "public_external_redirect_prefix", prefixSQL, started)
	if errors.Is(err, sql.ErrNoRows) {
		return ResolvedExternalRedirect{}, ErrNotFound
	}
	if err != nil {
		return ResolvedExternalRedirect{}, err
	}
	if garden.Valid && garden.UUID != uuid.Nil {
		open, oErr := s.isGardenOpenTx(ctx, tx, site, garden.UUID)
		if oErr != nil {
			return ResolvedExternalRedirect{}, oErr
		}
		if !open {
			return ResolvedExternalRedirect{}, ErrNotFound
		}
	}
	if err := tx.Commit(); err != nil {
		return ResolvedExternalRedirect{}, err
	}
	sourcePrefix := strings.TrimSuffix(source, "/*")
	suffix, found := strings.CutPrefix(path, sourcePrefix+"/")
	if !found || suffix == "" {
		return ResolvedExternalRedirect{}, ErrNotFound
	}
	resolved, ok := expandExternalRedirectTarget(target, suffix)
	if !ok {
		return ResolvedExternalRedirect{}, ErrNotFound
	}
	return ResolvedExternalRedirect{resolved, status, garden.UUID}, nil
}

func expandExternalRedirectTarget(target, suffix string) (string, bool) {
	if strings.HasPrefix(target, "https://") {
		parsed, err := url.Parse(target)
		if err != nil {
			return "", false
		}
		if strings.HasSuffix(parsed.Path, "/*") {
			base := strings.TrimSuffix(parsed.Path, "/*")
			parsed.Path = base + "/" + suffix
			parsed.RawPath = ""
		}
		return parsed.String(), true
	}
	beforeFrag, frag, hasFrag := strings.Cut(target, "#")
	pathPart, queryPart, hasQuery := strings.Cut(beforeFrag, "?")
	if strings.HasSuffix(pathPart, "/*") {
		base := strings.TrimSuffix(pathPart, "/*")
		pathPart = base + "/" + suffix
	}
	out := pathPart
	if hasQuery {
		out += "?" + queryPart
	}
	if hasFrag {
		out += "#" + frag
	}
	return out, true
}
