package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// Announcements is one versioned priority list per site. The first eligible
// message wins, so moving an item and editing it are a single atomic change.
type Announcements struct {
	Version int64          `json:"version"`
	Items   []Announcement `json:"items"`
}

type Announcement struct {
	ID            uuid.UUID `json:"id,omitzero"`
	Enabled       bool      `json:"enabled"`
	Title         string    `json:"title"`
	Message       string    `json:"message"`
	LinkLabel     string    `json:"link_label"`
	LinkURL       string    `json:"link_url"`
	Placement     string    `json:"placement"`
	DelaySeconds  int       `json:"delay_seconds"`
	Locale        string    `json:"locale"`
	Path          string    `json:"path"`
	Descendants   bool      `json:"descendants"`
	StartsAt      time.Time `json:"starts_at,omitzero"`
	EndsAt        time.Time `json:"ends_at,omitzero"`
	ShowCountdown bool      `json:"show_countdown,omitempty"`
	Countries     []string  `json:"countries,omitempty"`
}

// Key changes with the displayed revision. The stable ID owns the counters.
func (a Announcement) Key() string {
	raw, err := json.Marshal(a)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func (a Announcement) active(now time.Time) bool {
	return a.Enabled && !now.Before(a.StartsAt) && (a.EndsAt.IsZero() || now.Before(a.EndsAt))
}

func (list Announcements) Match(locale, pagePath string, now time.Time) (Announcement, bool) {
	return list.MatchFor(locale, pagePath, "", now)
}

func (list Announcements) MatchFor(locale, pagePath, country string, now time.Time) (Announcement, bool) {
	country = strings.ToUpper(strings.TrimSpace(country))
	for _, item := range list.Items {
		if !item.active(now) || item.Locale != "" && item.Locale != locale {
			continue
		}
		if len(item.Countries) > 0 && (country == "" || !slices.Contains(item.Countries, country)) {
			continue
		}
		if item.Path == "" || pagePath == item.Path ||
			item.Descendants && strings.HasPrefix(pagePath, strings.TrimSuffix(item.Path, "/")+"/") {
			return item, true
		}
	}
	return Announcement{}, false
}

const maxAnnouncementsCeiling = 256

func normalizeAnnouncements(items []Announcement) ([]Announcement, error) {
	return normalizeAnnouncementsWithLimit(items, 32)
}

func normalizeAnnouncementsWithLimit(items []Announcement, maxItems int) ([]Announcement, error) {
	if maxItems < 1 {
		maxItems = 32
	}
	if items == nil || len(items) > maxItems {
		return nil, fmt.Errorf("%w: supply a list of up to %d announcements", ErrInvalid, maxItems)
	}
	clean := slices.Clone(items)
	seen := make(map[uuid.UUID]bool, len(clean))
	for i := range clean {
		if id := clean[i].ID; id != uuid.Nil {
			if seen[id] {
				return nil, fmt.Errorf("%w: repeated announcement ID", ErrInvalid)
			}
			seen[id] = true
		}
		if err := clean[i].normalize(); err != nil {
			return nil, fmt.Errorf("%w: announcement %d: %v", ErrInvalid, i+1, err)
		}
	}
	return clean, nil
}

func (a *Announcement) normalize() error {
	a.Title = strings.TrimSpace(a.Title)
	a.Message = strings.TrimSpace(a.Message)
	a.LinkLabel = strings.TrimSpace(a.LinkLabel)
	a.LinkURL = strings.TrimSpace(a.LinkURL)
	a.Path = strings.TrimSpace(a.Path)
	if a.Message == "" || !portableText(a.Message) || utf8.RuneCountInString(a.Message) > 500 ||
		!portableText(a.Title) || utf8.RuneCountInString(a.Title) > 100 {
		return errors.New("provide a message up to 500 characters and an optional title up to 100")
	}
	if (a.LinkLabel == "") != (a.LinkURL == "") || !portableText(a.LinkLabel) || utf8.RuneCountInString(a.LinkLabel) > 60 ||
		a.LinkURL != "" && !announcementLink(a.LinkURL) {
		return errors.New("provide both a link label and an HTTPS or site-relative URL")
	}
	switch a.Placement {
	case "bar", "card", "dialog", "inline":
	default:
		return errors.New("choose a bar, card, dialog or inline")
	}
	if a.DelaySeconds < 0 || a.DelaySeconds > 60 {
		return errors.New("delay must be between 0 and 60 seconds")
	}
	if a.Locale != "" {
		locale, err := CanonicalLocale(a.Locale)
		if err != nil {
			return errors.New("invalid language tag")
		}
		a.Locale = locale
	}
	if a.Path != "" && !ValidAnnouncementPath(a.Path) || a.Path == "" && a.Descendants {
		return errors.New("use a path starting with / without a query or fragment")
	}
	a.StartsAt, a.EndsAt = a.StartsAt.UTC(), a.EndsAt.UTC()
	if !a.EndsAt.IsZero() && !a.EndsAt.After(a.StartsAt) {
		return errors.New("end must be after start")
	}
	if len(a.Countries) > 64 {
		return errors.New("supply at most 64 country codes")
	}
	if len(a.Countries) > 0 {
		clean := make([]string, 0, len(a.Countries))
		seen := make(map[string]bool, len(a.Countries))
		for _, raw := range a.Countries {
			code := strings.ToUpper(strings.TrimSpace(raw))
			if len(code) != 2 || code[0] < 'A' || code[0] > 'Z' || code[1] < 'A' || code[1] > 'Z' {
				return errors.New("use 2-letter ISO country codes")
			}
			if !seen[code] {
				seen[code] = true
				clean = append(clean, code)
			}
		}
		a.Countries = clean
	} else {
		a.Countries = nil
	}
	return nil
}

// ValidAnnouncementPath accepts the decoded pathname, without a query or fragment.
func ValidAnnouncementPath(value string) bool {
	if len(value) > 2048 || !portableText(value) || !strings.HasPrefix(value, "/") ||
		strings.ContainsAny(value, "\\?#") || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return false
	}
	return value == "/" || path.Clean(value) == strings.TrimSuffix(value, "/") && !strings.HasPrefix(value, "//")
}

func announcementLink(raw string) bool {
	if !portableText(raw) || !validLinkAddress(raw) || strings.Contains(raw, "\\") || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && (strings.HasPrefix(raw, "/") || u.Scheme == "https" && u.Hostname() != "")
}

func decodeAnnouncements(site uuid.UUID, version int64, raw []byte) (Announcements, error) {
	var items []Announcement
	if version < 1 || json.Unmarshal(raw, &items) != nil {
		return Announcements{}, errors.New("invalid stored announcements")
	}
	// Schema 383 stored no IDs. Give each legacy row a stable identity until
	// the next save persists it, even if several messages have the same text.
	for i := range items {
		if items[i].ID == uuid.Nil {
			items[i].ID = uuid.NewSHA1(site, fmt.Appendf(nil, "announcement/%d/%d", version, i))
		}
	}
	clean, err := normalizeAnnouncementsWithLimit(items, maxAnnouncementsCeiling)
	if err != nil {
		return Announcements{}, errors.New("invalid stored announcement fields")
	}
	return Announcements{Version: version, Items: clean}, nil
}

func (s *Store) ReadAnnouncements(ctx context.Context, site uuid.UUID) (Announcements, error) {
	if site == uuid.Nil {
		return Announcements{}, ErrInvalid
	}
	if !s.ModuleOn(ctx, builtinmodules.Announcements) {
		return Announcements{}, ErrModuleDisabled
	}
	return s.readAnnouncements(ctx, s.db, site, "")
}

func (s *Store) readAnnouncements(ctx context.Context, q rowQueryer, site uuid.UUID, lock string) (Announcements, error) {
	var version int64
	var raw []byte
	err := q.QueryRowContext(ctx, s.bind("SELECT version,items FROM site_announcements WHERE site_id=?"+lock), s.id(site)).Scan(&version, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Announcements{Items: []Announcement{}}, nil
	}
	if err != nil {
		return Announcements{}, err
	}
	return decodeAnnouncements(site, version, raw)
}

// SaveAnnouncements rechecks the desk session, site grant and module switch
// in the transaction that replaces the current list.
func (s *Store) SaveAnnouncements(ctx context.Context, a EditorialAuthority, expected int64, items []Announcement) (Announcements, error) {
	if expected < 0 || expected == math.MaxInt64 {
		return Announcements{}, ErrInvalid
	}
	clean, err := normalizeAnnouncementsWithLimit(items, s.Limits().MaxAnnouncements)
	if err != nil {
		return Announcements{}, err
	}
	for i := range clean {
		if clean[i].ID == uuid.Nil {
			clean[i].ID = uuid.New()
		}
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return Announcements{}, ErrInvalid
	}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, err := s.lockDeskSession(ctx, tx, a)
		if err != nil {
			return err
		}
		if !grant.Access().Site(CapSettings) {
			return ErrForbidden
		}
		if on, err := s.moduleOnTx(ctx, tx, builtinmodules.Announcements); err != nil {
			return err
		} else if !on {
			return ErrModuleDisabled
		}
		previous, err := s.readAnnouncements(ctx, tx, a.SiteID, " FOR UPDATE")
		if err != nil {
			return err
		}
		if previous.Version != expected {
			return ErrConflict
		}
		removed := make(map[uuid.UUID]bool, len(previous.Items))
		for _, old := range previous.Items {
			removed[old.ID] = true
		}
		for _, item := range items {
			if item.ID != uuid.Nil && !removed[item.ID] {
				return fmt.Errorf("%w: unknown announcement ID", ErrInvalid)
			}
			delete(removed, item.ID)
		}
		if len(removed) > 0 {
			args := []any{s.id(a.SiteID)}
			for id := range removed {
				args = append(args, s.id(id))
			}
			query := "DELETE FROM announcement_statistics WHERE site_id=? AND announcement_id IN (" + placeholders(len(removed)) + ")"
			if _, err = tx.ExecContext(ctx, s.bind(query), args...); err != nil {
				return err
			}
		}
		if expected == 0 {
			_, err = tx.ExecContext(ctx, s.bind("INSERT INTO site_announcements(site_id,version,items) VALUES (?,1,?)"), s.id(a.SiteID), string(raw))
			if uniqueViolation(err) {
				return ErrConflict
			}
		} else {
			var result sql.Result
			result, err = tx.ExecContext(ctx, s.bind("UPDATE site_announcements SET items=?, version=version+1 WHERE site_id=? AND version=?"),
				string(raw), s.id(a.SiteID), expected)
			if err == nil {
				count, err := result.RowsAffected()
				if err != nil {
					return err
				}
				if count != 1 {
					return ErrConflict
				}
			}
		}
		if err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return Announcements{}, err
	}
	return Announcements{Version: expected + 1, Items: clean}, nil
}

// VerifyAnnouncements also validates retained messages while the module is off.
func (s *Store) VerifyAnnouncements(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, "SELECT site_id,version,items FROM site_announcements")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var site uuid.UUID
		var version int64
		var raw []byte
		if err := rows.Scan(&site, &version, &raw); err != nil {
			return err
		}
		if site == uuid.Nil {
			return errors.New("invalid announcement site")
		}
		if _, err := decodeAnnouncements(site, version, raw); err != nil {
			return err
		}
	}
	return rows.Err()
}
