package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
)

func (s *Store) campaignVisibility(scope EditorialScope) (string, []any) {
	query := "c.site_id=?"
	args := []any{s.id(scope.SiteID)}
	if scope.Locale == "" && scope.ContentID == uuid.Nil {
		return query, args
	}
	query += ` AND NOT EXISTS (SELECT 1 FROM editorial_campaign_members m
		WHERE m.site_id=c.site_id AND m.campaign_id=c.campaign_id AND (`
	var visibility string
	if scope.Locale != "" {
		visibility = "m.locale<>?"
		args = append(args, scope.Locale)
	}
	if scope.ContentID != uuid.Nil {
		if visibility != "" {
			visibility += " OR "
		}
		visibility += "m.content_id<>?"
		args = append(args, s.id(scope.ContentID))
	}
	return query + visibility + "))", args
}

const campaignColumns = "c.campaign_id,c.title,c.proposer_id,c.proposed_at,c.publisher_id,c.authorized_at"

type campaignHeader struct {
	summary    CampaignSummary
	publisher  uuid.NullUUID
	authorized sql.NullTime
}

func (h *campaignHeader) scan() []any {
	return []any{&h.summary.ID, &h.summary.Title, &h.summary.ProposerID, &h.summary.ProposedAt, &h.publisher, &h.authorized}
}

func (h *campaignHeader) result() CampaignSummary {
	h.summary.ProposedAt = h.summary.ProposedAt.UTC()
	if h.publisher.Valid {
		h.summary.PublisherID = &h.publisher.UUID
		authorized := h.authorized.Time.UTC()
		h.summary.AuthorizedAt = &authorized
	}
	return h.summary
}

func (s *Store) EditorialCampaigns(ctx context.Context, scope EditorialScope, after uuid.UUID, limit int) ([]CampaignSummary, error) {
	if scope.SiteID == uuid.Nil || limit < 1 || limit > 51 {
		return nil, ErrInvalid
	}
	where, args := s.campaignVisibility(scope)
	if after != uuid.Nil {
		where += " AND c.campaign_id<?"
		args = append(args, s.id(after))
	}
	rows, err := s.db.QueryContext(ctx, s.bind("SELECT "+campaignColumns+
		" FROM editorial_campaigns c WHERE "+where+" ORDER BY c.campaign_id DESC LIMIT ?"), append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]CampaignSummary, 0, limit)
	for rows.Next() {
		var header campaignHeader
		if err := rows.Scan(header.scan()...); err != nil {
			return nil, err
		}
		result = append(result, header.result())
	}
	return result, rows.Err()
}

func (s *Store) EditorialCampaign(ctx context.Context, scope EditorialScope, campaign uuid.UUID) (EditorialCampaign, error) {
	if scope.SiteID == uuid.Nil || campaign == uuid.Nil {
		return EditorialCampaign{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return EditorialCampaign{}, err
	}
	defer tx.Rollback()
	result, err := s.readCampaign(ctx, tx, scope, campaign, "")
	if err != nil {
		return EditorialCampaign{}, err
	}
	return result, tx.Commit()
}

func (s *Store) readCampaign(ctx context.Context, tx *sql.Tx, scope EditorialScope, campaign uuid.UUID, lock string) (EditorialCampaign, error) {
	var out EditorialCampaign
	var header campaignHeader
	var receipt sql.NullString
	where, args := s.campaignVisibility(scope)
	err := tx.QueryRowContext(ctx, s.bind("SELECT "+campaignColumns+
		",c.host_id,c.receipt FROM editorial_campaigns c WHERE "+where+" AND c.campaign_id=?"+lock), append(args, s.id(campaign))...).
		Scan(append(header.scan(), &out.hostID, &receipt)...)
	if errors.Is(err, sql.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	out.CampaignSummary = header.result()
	if receipt.Valid {
		if err := json.Unmarshal([]byte(receipt.String), &out.Receipt); err != nil {
			return EditorialCampaign{}, err
		}
	}
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT locale,title,intent FROM editorial_campaign_members
		WHERE site_id=? AND campaign_id=? ORDER BY content_id`), s.id(scope.SiteID), s.id(campaign))
	if err != nil {
		return EditorialCampaign{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var member CampaignMember
		var raw []byte
		if err := rows.Scan(&member.Locale, &member.Title, &raw); err != nil {
			return EditorialCampaign{}, err
		}
		if err := json.Unmarshal(raw, &member.CampaignAction); err != nil {
			return EditorialCampaign{}, err
		}
		out.Members = append(out.Members, member)
	}
	if err := rows.Err(); err != nil || lock != "" || out.AuthorizedAt != nil {
		return out, err
	}
	return out, s.campaignPending(ctx, tx, scope.SiteID, out.Members)
}

// Authorization rechecks the displayed generation under the schedule lock.
func (s *Store) campaignPending(ctx context.Context, tx *sql.Tx, site uuid.UUID, members []CampaignMember) error {
	for i, member := range members {
		if member.ExpectedGeneration == 0 {
			continue
		}
		p, err := readSchedule(tx.QueryRowContext(ctx, s.bind("SELECT "+scheduleColumns+
			" FROM publication_schedules WHERE site_id=? AND content_id=? AND state='pending'"), s.id(site), s.id(member.ContentID)))
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		members[i].Pending = &p
	}
	return nil
}
