package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"
)

// MailDetail contains the redacted status and recent history of one message.
type MailDetail struct {
	MailStatus
	MailNotice
	History   []MailAttempt  `json:"history"`
	Decisions []MailDecision `json:"decisions"`
}

// MailDecision records an operator resolution of an uncertain delivery.
type MailDecision struct {
	ID         uuid.UUID  `json:"decision_id"`
	Attempt    int        `json:"attempt"`
	ActorID    *uuid.UUID `json:"actor_id,omitempty"`
	Resolution string     `json:"resolution"`
	DecidedAt  time.Time  `json:"decided_at"`
}

// MailDetail reads the status, attempts and decisions in one database snapshot.
func (s *Store) MailDetail(ctx context.Context, siteID, mailID uuid.UUID) (MailDetail, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return MailDetail{}, err
	}
	defer tx.Rollback()
	status, history, err := s.readMailStatus(ctx, tx, siteID, mailID)
	if err != nil {
		return MailDetail{}, err
	}
	decisions, err := s.readMailDecisions(ctx, tx, siteID, mailID)
	if err != nil {
		return MailDetail{}, err
	}
	var notice MailNotice
	if err = tx.QueryRowContext(ctx, s.bind(`SELECT initiating_action,template_version,locale FROM mail_intents WHERE site_id=? AND mail_id=?`),
		s.id(siteID), s.id(mailID)).Scan(&notice.Action, &notice.Template, &notice.Locale); err != nil {
		return MailDetail{}, err
	}
	if err := tx.Commit(); err != nil {
		return MailDetail{}, err
	}
	return MailDetail{MailStatus: status, MailNotice: notice, History: history, Decisions: decisions}, nil
}

func (s *Store) readMailDecisions(ctx context.Context, tx *sql.Tx, siteID, mailID uuid.UUID) ([]MailDecision, error) {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT decision_id,attempt,actor_id,resolution,decided_at FROM mail_reconciliations
		WHERE site_id=? AND mail_id=? ORDER BY decision_id DESC LIMIT 20`), s.id(siteID), s.id(mailID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	decisions := make([]MailDecision, 0)
	for rows.Next() {
		var decision MailDecision
		var actor uuid.NullUUID
		if err := rows.Scan(&decision.ID, &decision.Attempt, &actor, &decision.Resolution, &decision.DecidedAt); err != nil {
			return nil, err
		}
		if actor.Valid {
			decision.ActorID = &actor.UUID
		}
		decision.DecidedAt = decision.DecidedAt.UTC()
		decisions = append(decisions, decision)
	}
	return decisions, rows.Err()
}

func (s *Store) recordMailDecision(ctx context.Context, tx *sql.Tx, siteID, mailID, actorID uuid.UUID, attempt int, resolution string, now time.Time) error {
	id, err := s.newID()
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO mail_reconciliations(site_id,mail_id,decision_id,attempt,actor_id,resolution,decided_at)
		VALUES (?,?,?,?,?,?,?)`), s.id(siteID), s.id(mailID), s.id(id), attempt, s.nullableID(actorID), resolution, now)
	return err
}
