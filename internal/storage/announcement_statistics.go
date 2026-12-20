package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/RCooLeR/consent"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

const AnnouncementAnalytics = "announcement-analytics"

// The consent service must describe the local flags used for reach estimates.
// A different custom service with the same ID cannot opt a site in by accident.
func AnnouncementService(service consent.Service) bool {
	return service.ID == AnnouncementAnalytics && service.Kind == "custom" && service.Category == "analytics" &&
		slices.ContainsFunc(service.Storage, func(entry consent.Storage) bool {
			return entry.Type == "localStorage" && entry.Name == "pressprout-announcements"
		})
}

type AnnouncementStatistics struct {
	Views      int64 `json:"views"`
	Clicks     int64 `json:"clicks"`
	Dismissals int64 `json:"dismissals"`
	Viewers    int64 `json:"viewers"`
	Clickers   int64 `json:"clickers"`
	Dismissers int64 `json:"dismissers"`
}

type AnnouncementEvent struct {
	ID           uuid.UUID `json:"id"`
	Key          string    `json:"key"`
	Action       string    `json:"action"`
	First        bool      `json:"first"`
	ConsentEvent uuid.UUID `json:"consent_event"`
}

func (e AnnouncementEvent) increment() (AnnouncementStatistics, bool) {
	var first int64
	if e.First {
		first = 1
	}
	switch e.Action {
	case "view":
		return AnnouncementStatistics{Views: 1, Viewers: first}, true
	case "click":
		return AnnouncementStatistics{Clicks: 1, Clickers: first}, true
	case "dismiss":
		return AnnouncementStatistics{Dismissals: 1, Dismissers: first}, true
	}
	return AnnouncementStatistics{}, false
}

// A receipt authenticates a category choice, never a visitor identity. Its
// reference is used for this check only and never stored with the counts.
func (s *Store) announcementConsent(ctx context.Context, tx *sql.Tx, site, event uuid.UUID, now time.Time) error {
	_, policy, err := s.consentPolicyTx(ctx, tx, site, false)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(policy.Services, AnnouncementService) {
		return ErrForbidden
	}
	var raw []byte
	query := `SELECT receipt_json FROM consent_receipts
		WHERE site_id=? AND epoch=? AND policy_version=? AND event_id=? AND expires_at>?`
	err = tx.QueryRowContext(ctx, s.bind(query), s.id(site), policy.Epoch, policy.Version, event.String(), now).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrForbidden
	}
	if err != nil {
		return err
	}
	var receipt consent.Receipt
	if json.Unmarshal(raw, &receipt) != nil {
		return ErrInvalid
	}
	in := receipt.Submission
	if in.PrivacySignals == nil || in.PrivacySignals.GPC || in.Restrictions == nil || !in.Choices.Analytics ||
		!policy.ChoiceExpiry(in.DecidedAt).After(now) || consent.ValidateRequestPrivacy(ctx, policy, in) != nil {
		return ErrForbidden
	}
	config := consent.Config{Enabled: true, Policy: policy, Region: in.Region, AllowedServices: []string{AnnouncementAnalytics}}
	if !config.ServiceAllowed(AnnouncementAnalytics, in.Choices, *in.Restrictions, false) {
		return ErrForbidden
	}
	return nil
}

// RecordAnnouncementEvent serializes with removal of the announcement. Each
// counter belongs to the saved item across edits, reordering and pauses.
func (s *Store) RecordAnnouncementEvent(ctx context.Context, site uuid.UUID, e AnnouncementEvent) error {
	delta, ok := e.increment()
	if !ok || site == uuid.Nil || e.ID == uuid.Nil || e.ConsentEvent == uuid.Nil || len(e.Key) != 64 {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		for _, module := range []string{builtinmodules.Analytics, builtinmodules.Announcements, builtinmodules.Consent} {
			if on, err := s.moduleOnTx(ctx, tx, module); err != nil {
				return err
			} else if !on {
				return ErrModuleDisabled
			}
		}
		now := s.now().UTC()
		if err := s.announcementConsent(ctx, tx, site, e.ConsentEvent, now); err != nil {
			return err
		}
		list, err := s.readAnnouncements(ctx, tx, site, s.shareLock())
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(list.Items, func(item Announcement) bool {
			return item.ID == e.ID && item.active(now) && (e.Action != "click" || item.LinkURL != "") && item.Key() == e.Key
		}) {
			return ErrNotFound
		}
		general, err := scanSiteGeneral(tx.QueryRowContext(ctx, s.bind(readSiteGeneral), s.id(site)))
		if err != nil {
			return err
		}
		day := SiteDay(now, general.Dates().Location())
		query := `INSERT INTO announcement_statistics
			(site_id,announcement_id,views,clicks,dismissals,viewers,clickers,dismissers) VALUES (?,?,?,?,?,?,?,?)` +
			s.conflictUpdate("announcement_statistics", "site_id,announcement_id", "views", "clicks", "dismissals", "viewers", "clickers", "dismissers")
		_, err = tx.ExecContext(ctx, s.bind(query), s.id(site), s.id(e.ID), delta.Views, delta.Clicks, delta.Dismissals,
			delta.Viewers, delta.Clickers, delta.Dismissers)
		if err != nil {
			return err
		}
		// Commit both counters together. A browser's first action over the
		// life of a message cannot establish its reach for an arbitrary range.
		query = `INSERT INTO analytics_announcement_days
			(site_id,announcement_id,utc_day,views,clicks,dismissals) VALUES (?,?,?,?,?,?)` +
			s.conflictUpdate("analytics_announcement_days", "site_id,announcement_id,utc_day", "views", "clicks", "dismissals")
		_, err = tx.ExecContext(ctx, s.bind(query), s.id(site), s.id(e.ID), day, delta.Views, delta.Clicks, delta.Dismissals)
		return err
	})
}

func (s *Store) AnnouncementStatistics(ctx context.Context, site uuid.UUID) (map[uuid.UUID]AnnouncementStatistics, error) {
	if !s.ModuleOn(ctx, builtinmodules.Analytics) || !s.ModuleOn(ctx, builtinmodules.Announcements) {
		return nil, ErrModuleDisabled
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT announcement_id,views,clicks,dismissals,viewers,clickers,dismissers
		FROM announcement_statistics WHERE site_id=?`), s.id(site))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[uuid.UUID]AnnouncementStatistics)
	for rows.Next() {
		var id uuid.UUID
		var counts AnnouncementStatistics
		if err := rows.Scan(&id, &counts.Views, &counts.Clicks, &counts.Dismissals, &counts.Viewers, &counts.Clickers, &counts.Dismissers); err != nil {
			return nil, err
		}
		result[id] = counts
	}
	return result, rows.Err()
}
