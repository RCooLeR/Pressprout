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
	// Resendable says an operator can queue the message again: it failed or
	// its outcome is unknown, and its retention window still holds its data.
	Resendable     bool                `json:"resendable"`
	History        []MailAttempt       `json:"history"`
	Decisions      []MailDecision      `json:"decisions"`
	PostmarkEvents []PostmarkEventFact `json:"postmark_events,omitempty"`
}

// PostmarkEventFact is a privacy-preserving provider report, not an inbox guarantee.
type PostmarkEventFact struct {
	Attempt    int       `json:"attempt"`
	Kind       string    `json:"kind"`
	OccurredAt time.Time `json:"occurred_at"`
	BounceType *int      `json:"bounce_type,omitempty"`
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
	var retained bool
	if err = tx.QueryRowContext(ctx, s.bind(`SELECT initiating_action,template_version,locale,message_body<>'' FROM mail_intents WHERE site_id=? AND mail_id=?`),
		s.id(siteID), s.id(mailID)).Scan(&notice.Action, &notice.Template, &notice.Locale, &retained); err != nil {
		return MailDetail{}, err
	}
	now, err := s.outboxNow(ctx, tx)
	if err != nil {
		return MailDetail{}, err
	}
	if status.RetainUntil.After(now) {
		rows, err := tx.QueryContext(ctx, s.bind(`SELECT attempt,provider FROM mail_attempts WHERE site_id=? AND mail_id=? AND provider_receipt IS NOT NULL ORDER BY attempt DESC LIMIT 20`), s.id(siteID), s.id(mailID))
		if err != nil {
			return MailDetail{}, err
		}
		providers := make(map[int]string)
		for rows.Next() {
			var attempt int
			var provider string
			if err := rows.Scan(&attempt, &provider); err != nil {
				rows.Close()
				return MailDetail{}, err
			}
			providers[attempt] = provider
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return MailDetail{}, err
		}
		if err := rows.Close(); err != nil {
			return MailDetail{}, err
		}
		for i := range history {
			if provider := providers[history[i].Number]; provider != "" {
				history[i].Provider = provider
				history[i].ReceiptAvailable = true
			}
		}
	}
	events, err := s.readPostmarkFacts(ctx, tx, siteID, mailID, now)
	if err != nil {
		return MailDetail{}, err
	}
	if err := tx.Commit(); err != nil {
		return MailDetail{}, err
	}
	body := ""
	if retained {
		body = "retained"
	}
	return MailDetail{MailStatus: status, MailNotice: notice, Resendable: mailResendable(status.State, body, status.RetainUntil, s.now()),
		History: history, Decisions: decisions, PostmarkEvents: events}, nil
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

func (s *Store) readPostmarkFacts(ctx context.Context, tx *sql.Tx, site, mail uuid.UUID, now time.Time) ([]PostmarkEventFact, error) {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT e.attempt,e.kind,e.occurred_at,e.bounce_type FROM postmark_events e JOIN mail_intents m ON m.site_id=e.site_id AND m.mail_id=e.mail_id WHERE e.site_id=? AND e.mail_id=? AND e.state='matched' AND e.expires_at>? AND m.retain_until>? ORDER BY e.occurred_at DESC,e.event_id DESC LIMIT 20`), s.id(site), s.id(mail), now, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var facts []PostmarkEventFact
	for rows.Next() {
		var fact PostmarkEventFact
		var bounce sql.NullInt64
		if err := rows.Scan(&fact.Attempt, &fact.Kind, &fact.OccurredAt, &bounce); err != nil {
			return nil, err
		}
		if bounce.Valid {
			n := int(bounce.Int64)
			fact.BounceType = &n
		}
		fact.OccurredAt = fact.OccurredAt.UTC()
		facts = append(facts, fact)
	}
	return facts, rows.Err()
}
