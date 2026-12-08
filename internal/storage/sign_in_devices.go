package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/mail/templates"
)

// SignInDevice describes the browser of a sign-in. Digest is the SHA-256 of
// the random secret in the browser's long-lived device cookie: a browser keeps
// it across sessions, so the store can tell a browser the account used before
// from a new one. Address and Browser only fill the notification; neither is
// stored with the device.
type SignInDevice struct {
	Digest  [32]byte
	Address string
	Browser string
}

type signInDeviceKey struct{}

// WithSignInDevice attaches the browser of a sign-in to the request context.
// The session the sign-in creates records the device in the same
// transaction and, when the account has signed in before from other browsers
// only, queues the account's new-device notification.
func WithSignInDevice(ctx context.Context, device SignInDevice) context.Context {
	return context.WithValue(ctx, signInDeviceKey{}, device)
}

const (
	// maxSignInDevices bounds the browsers remembered per account; the least
	// recently used one is forgotten first.
	maxSignInDevices = 32
	// signInDeviceRetention forgets a browser that has not signed in for this long.
	signInDeviceRetention = 180 * 24 * time.Hour
)

// recordSignInDeviceTx remembers the sign-in's browser, if the context has
// one, and reports a browser the account had not used before.
func (s *Store) recordSignInDeviceTx(ctx context.Context, tx *sql.Tx, site, user uuid.UUID) error {
	device, ok := ctx.Value(signInDeviceKey{}).(SignInDevice)
	if !ok || device.Digest == ([32]byte{}) {
		return nil
	}
	now, err := s.outboxNow(ctx, tx)
	if err != nil {
		return err
	}
	siteID, userID := s.id(site), s.id(user)
	var known int
	err = tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM site_user_devices WHERE site_id=? AND user_id=? AND device_digest=?`),
		siteID, userID, device.Digest[:]).Scan(&known)
	if err != nil {
		return err
	}
	if known > 0 {
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE site_user_devices SET last_seen_at=? WHERE site_id=? AND user_id=? AND device_digest=?`),
			now, siteID, userID, device.Digest[:])
		return err
	}
	var others int
	if err = tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM site_user_devices WHERE site_id=? AND user_id=? AND last_seen_at>?`),
		siteID, userID, now.Add(-signInDeviceRetention)).Scan(&others); err != nil {
		return err
	}
	if others >= maxSignInDevices {
		var oldest []byte
		if err = tx.QueryRowContext(ctx, s.bind(`SELECT device_digest FROM site_user_devices WHERE site_id=? AND user_id=?
			ORDER BY last_seen_at,device_digest LIMIT 1`), siteID, userID).Scan(&oldest); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM site_user_devices WHERE site_id=? AND user_id=? AND device_digest=?`),
			siteID, userID, oldest); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, s.bind(`INSERT INTO site_user_devices(site_id,user_id,device_digest,first_seen_at,last_seen_at) VALUES (?,?,?,?,?)`),
		siteID, userID, device.Digest[:], now, now); err != nil {
		if uniqueViolation(err) {
			return nil
		}
		return err
	}
	// The first browser an account remembers is not news: it is the account's
	// first sign-in since browsers were remembered.
	if others == 0 {
		return nil
	}
	username, err := s.accountName(ctx, tx, site, user)
	if err != nil {
		return err
	}
	general, err := scanSiteGeneral(tx.QueryRowContext(ctx, s.bind(readSiteGeneral), siteID))
	if err != nil {
		return err
	}
	dates := general.Dates()
	address, browser := device.Address, device.Browser
	if address == "" {
		address = "—"
	}
	if browser == "" {
		browser = "—"
	}
	return s.notifyAccountTx(ctx, tx, site, user, notice{key: templates.NewDeviceSignIn, ref: uuid.NewString(),
		values: map[string]string{"username": username, "signed_in_at": dates.DateTime(now) + " " + dates.Zone(now),
			"ip_address": address, "browser": browser}})
}

// PruneSignInDevices forgets, one batch at a time, browsers that have not
// signed in within the retention. A full batch signals that more work remains.
func (s *Store) PruneSignInDevices(ctx context.Context, siteID uuid.UUID) (bool, error) {
	const batchSize = 128
	if siteID == uuid.Nil {
		return false, ErrInvalid
	}
	var more bool
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, s.bind(`SELECT user_id,device_digest FROM site_user_devices WHERE site_id=? AND last_seen_at<=?
			ORDER BY last_seen_at LIMIT ? FOR UPDATE SKIP LOCKED`), s.id(siteID), now.Add(-signInDeviceRetention), batchSize)
		if err != nil {
			return err
		}
		type device struct {
			user   uuid.UUID
			digest []byte
		}
		var expired []device
		for rows.Next() {
			var d device
			if err = rows.Scan(&d.user, &d.digest); err != nil {
				rows.Close()
				return err
			}
			expired = append(expired, d)
		}
		if err = rows.Close(); err != nil {
			return err
		}
		more = len(expired) == batchSize
		for _, d := range expired {
			if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM site_user_devices WHERE site_id=? AND user_id=? AND device_digest=?`),
				s.id(siteID), s.id(d.user), d.digest); err != nil {
				return err
			}
		}
		return nil
	})
	return more, err
}
