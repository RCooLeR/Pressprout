package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	"github.com/google/uuid"
)

// AdminEmailChange is available only for the Desk session form.
type AdminEmailChange struct {
	Action string
	Code   string
}

type pendingAdminEmail struct {
	address string
	sender  string
	changed bool
}

// PendingAdminEmail reads only the pending address for the version just displayed.
func (s *Store) PendingAdminEmail(ctx context.Context, site uuid.UUID, version int64) (string, error) {
	var address string
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT p.address FROM pending_admin_emails p
		JOIN site_general_settings g ON g.site_id=p.site_id WHERE p.site_id=? AND g.version=?`), s.id(site), version).Scan(&address)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return address, err
}

func (s *Store) prepareAdminEmailTx(ctx context.Context, tx *sql.Tx, site uuid.UUID, current string, next *SiteGeneralSettings, change AdminEmailChange) (pendingAdminEmail, error) {
	var pending pendingAdminEmail
	var hash string
	var expires time.Time
	err := tx.QueryRowContext(ctx, s.bind(`SELECT address,code_hash,expires_at FROM pending_admin_emails WHERE site_id=?`), s.id(site)).Scan(&pending.address, &hash, &expires)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return pending, err
	}
	if change.Action != "" && (pending.address == "" || next.AdminEmail != current) || change.Action != "confirm" && change.Code != "" {
		return pending, ErrInvalid
	}
	switch change.Action {
	case "cancel":
		return pendingAdminEmail{changed: true}, nil
	case "confirm":
		digest := sha256.Sum256([]byte(change.Code))
		if !s.now().Before(expires) || hex.EncodeToString(digest[:]) != hash {
			return pending, ErrInvalid
		}
		next.AdminEmail = pending.address
		return pendingAdminEmail{changed: true}, nil
	case "resend":
		next.AdminEmail = pending.address
	case "":
		if next.AdminEmail == current {
			return pending, nil
		}
		if next.AdminEmail == "" {
			return pendingAdminEmail{changed: pending.address != ""}, nil
		}
	default:
		return pending, ErrInvalid
	}
	settings, err := s.mailSettingsTx(ctx, tx, site)
	if err != nil {
		return pending, err
	}
	if settings.NotificationSender == "" {
		if change.Action == "resend" {
			return pending, ErrInvalid
		}
		return pendingAdminEmail{changed: pending.address != ""}, nil
	}
	pending = pendingAdminEmail{changed: true, address: next.AdminEmail, sender: settings.NotificationSender}
	next.AdminEmail = current
	return pending, nil
}

// Only queue the confirmation after the versioned settings write succeeds.
func (s *Store) savePendingAdminEmailTx(ctx context.Context, tx *sql.Tx, site uuid.UUID, pending pendingAdminEmail) error {
	if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM pending_admin_emails WHERE site_id=?"), s.id(site)); err != nil || pending.address == "" {
		return err
	}
	code := rand.Text()
	digest := sha256.Sum256([]byte(code))
	_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO pending_admin_emails(site_id,address,code_hash,expires_at) VALUES (?,?,?,?)`),
		s.id(site), pending.address, hex.EncodeToString(digest[:]), s.now().UTC().Add(24*time.Hour))
	if err != nil {
		return err
	}
	_, err = s.enqueueMailTx(ctx, tx, MailIntent{SiteID: site, Key: "admin-email:" + uuid.NewString(), From: pending.sender, To: pending.address,
		Action: "admin-email-confirmation", Template: "admin-email-confirmation-v1", Locale: "en", Subject: "Confirm the administration email address",
		Body: "To approve this address for site notices, enter this code in General settings within 24 hours. If you did not expect this request, ignore this message.\n\n" + code})
	return err
}
