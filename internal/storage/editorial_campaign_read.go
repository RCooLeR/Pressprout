package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
)

func (s *Store) campaignVisibility(scope EditorialScope) (string, []any) {
	reach := scope.effectiveReach()
	if reach.Empty() {
		return "1=0", nil
	}
	query := "c.site_id=?"
	args := []any{s.id(scope.SiteID)}
	if reach.all && scope.ContentID == uuid.Nil {
		return query, args
	}
	query += ` AND NOT EXISTS (SELECT 1 FROM editorial_campaign_members m
		JOIN content_items i ON i.site_id=m.site_id AND i.content_id=m.content_id
		WHERE m.site_id=c.site_id AND m.campaign_id=c.campaign_id AND (`
	var visibility string
	if clause, reachArgs := s.reachNotWhereCols(reach, "i.garden_id", "m.locale", "i.type_id", "i.owner_id"); clause != "" {
		visibility = clause
		args = append(args, reachArgs...)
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
	if result.AuthorizedAt != nil {
		for i := range result.Members {
			member := &result.Members[i]
			p, err := s.campaignSchedule(ctx, tx, scope.SiteID, member.ContentID)
			if err != nil {
				return EditorialCampaign{}, err
			}
			member.Outcome = "superseded"
			for _, receipt := range result.Receipt {
				if receipt.ContentID != member.ContentID || receipt.ScheduleID != p.ID {
					continue
				}
				// A launch with an end arms one withdrawal. Canceling also
				// increments generation without replacing the schedule.
				generation := receipt.Generation
				if member.EndAt != nil && p.WindowStartedAt != nil && p.DueAt.Equal(*member.EndAt) {
					generation++
				}
				if p.State == "canceled" {
					generation++
				}
				if generation == p.Generation {
					member.Outcome, member.FailureReason = p.State, p.FailureReason
					if p.State == "pending" && p.WindowStartedAt != nil {
						member.Outcome = "active"
					}
				}
				break
			}
		}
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
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT m.locale,m.title,m.intent,i.garden_id,i.type_id,i.owner_id
		FROM editorial_campaign_members m
		LEFT JOIN content_items i ON i.site_id=m.site_id AND i.content_id=m.content_id
		WHERE m.site_id=? AND m.campaign_id=? ORDER BY m.content_id`), s.id(scope.SiteID), s.id(campaign))
	if err != nil {
		return EditorialCampaign{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var member CampaignMember
		var raw []byte
		var gardenID, typeID, ownerID uuid.NullUUID
		if err := rows.Scan(&member.Locale, &member.Title, &raw, &gardenID, &typeID, &ownerID); err != nil {
			return EditorialCampaign{}, err
		}
		member.gardenID, member.typeID, member.ownerID = gardenID.UUID, typeID.UUID, ownerID.UUID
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

func (s *Store) campaignSchedule(ctx context.Context, tx *sql.Tx, site, content uuid.UUID) (PublicationSchedule, error) {
	p, err := readSchedule(tx.QueryRowContext(ctx, s.bind("SELECT "+scheduleColumns+
		" FROM publication_schedules WHERE site_id=? AND content_id=?"), s.id(site), s.id(content)))
	if errors.Is(err, ErrNotFound) {
		return PublicationSchedule{}, nil
	}
	return p, err
}

// Authorization rechecks the displayed generation under the schedule lock.
func (s *Store) campaignPending(ctx context.Context, tx *sql.Tx, site uuid.UUID, members []CampaignMember) error {
	for i, member := range members {
		p, err := s.campaignSchedule(ctx, tx, site, member.ContentID)
		if err != nil {
			return err
		}
		if p.Generation != member.ExpectedGeneration {
			members[i].ChangedGeneration = &p.Generation
		}
		if p.State == "pending" {
			members[i].Pending = &p
		}
	}
	return nil
}
