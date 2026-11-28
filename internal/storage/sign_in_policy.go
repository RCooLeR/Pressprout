package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

// SignInPolicy holds a site's attempt limits for password sign-in and account
// recovery. Every limit counts attempts in one fixed window that starts with
// the first attempt; a bucket that reaches its limit refuses attempts until the
// window ends, so the window is also the longest lockout. Version 0 is the
// built-in default before an operator saves the policy.
type SignInPolicy struct {
	WindowMinutes        int       `json:"window_minutes"`
	AccountAttempts      int       `json:"account_attempts"`
	SourceAttempts       int       `json:"source_attempts"`
	ResetAccountAttempts int       `json:"reset_account_attempts"`
	ResetSourceAttempts  int       `json:"reset_source_attempts"`
	ResetConfirmAttempts int       `json:"reset_confirm_attempts"`
	Version              int64     `json:"version"`
	UpdatedAt            time.Time `json:"updated_at,omitzero"`
	UpdatedBy            uuid.UUID `json:"updated_by,omitzero"`
}

// DefaultSignInPolicy is the policy every site uses until an operator saves one.
func DefaultSignInPolicy() SignInPolicy {
	return SignInPolicy{WindowMinutes: 15, AccountAttempts: 10, SourceAttempts: 40,
		ResetAccountAttempts: 5, ResetSourceAttempts: 30, ResetConfirmAttempts: 40}
}

// Valid applies the same bounds as the stored CHECK constraints.
func (p SignInPolicy) Valid() bool {
	within := func(value, low, high int) bool { return value >= low && value <= high }
	return within(p.WindowMinutes, 1, 1440) && within(p.AccountAttempts, 3, 100) && within(p.SourceAttempts, 5, 1000) &&
		within(p.ResetAccountAttempts, 1, 100) && within(p.ResetSourceAttempts, 5, 1000) && within(p.ResetConfirmAttempts, 5, 1000)
}

// Window is the counting window of every limit in the policy.
func (p SignInPolicy) Window() time.Duration { return time.Duration(p.WindowMinutes) * time.Minute }

// FixedSignInLimit is a built-in attempt limit outside the sign-in policy.
type FixedSignInLimit struct {
	Scope    string
	Attempts int
	Window   time.Duration
}

// Bucket derives the limit's bucket for one identifier.
func (l FixedSignInLimit) Bucket(siteID uuid.UUID, value string) SignInBucket {
	return NewSignInBucket(siteID, l.Scope, value, l.Attempts)
}

// The built-in limits of linked sign-in and of password-protected articles and
// downloads. The desk lists them read-only beside the editable policy.
var (
	OIDCSourceLimit              = FixedSignInLimit{"oidc-source", 40, 15 * time.Minute}
	ArticlePasswordSourceLimit   = FixedSignInLimit{"article-password-source", 40, 15 * time.Minute}
	ArticlePasswordEditionLimit  = FixedSignInLimit{"article-password-edition", 100, 15 * time.Minute}
	DownloadPasswordSourceLimit  = FixedSignInLimit{"download-password-source", 40, 15 * time.Minute}
	DownloadPasswordPackageLimit = FixedSignInLimit{"download-password-package", 100, 15 * time.Minute}
)

// FixedSignInLimits lists the built-in limits in a stable order.
func FixedSignInLimits() []FixedSignInLimit {
	return []FixedSignInLimit{OIDCSourceLimit, ArticlePasswordSourceLimit, ArticlePasswordEditionLimit, DownloadPasswordSourceLimit, DownloadPasswordPackageLimit}
}

const signInPolicyColumns = `window_minutes,account_attempts,source_attempts,reset_account_attempts,reset_source_attempts,reset_confirm_attempts,version,updated_at,updated_by`

func scanSignInPolicy(row interface{ Scan(...any) error }) (SignInPolicy, error) {
	var p SignInPolicy
	var actor uuid.NullUUID
	err := row.Scan(&p.WindowMinutes, &p.AccountAttempts, &p.SourceAttempts, &p.ResetAccountAttempts, &p.ResetSourceAttempts,
		&p.ResetConfirmAttempts, &p.Version, &p.UpdatedAt, &actor)
	p.UpdatedAt, p.UpdatedBy = p.UpdatedAt.UTC(), actor.UUID
	return p, err
}

// SignInPolicy reads the site's limits, or the defaults with version 0.
func (s *Store) SignInPolicy(ctx context.Context, siteID uuid.UUID) (SignInPolicy, error) {
	if siteID == uuid.Nil {
		return SignInPolicy{}, ErrInvalid
	}
	p, err := scanSignInPolicy(s.db.QueryRowContext(ctx, s.bind(`SELECT `+signInPolicyColumns+` FROM sign_in_policies WHERE site_id=?`), s.id(siteID)))
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultSignInPolicy(), nil
	}
	return p, err
}

// SetSignInPolicy saves new limits when expectedVersion is still current.
// Counts already recorded stay, so a change never grants a fresh allowance.
func (s *Store) SetSignInPolicy(ctx context.Context, siteID, actorID uuid.UUID, expectedVersion int64, p SignInPolicy) (SignInPolicy, error) {
	if siteID == uuid.Nil || actorID == uuid.Nil || expectedVersion < 0 || !p.Valid() {
		return SignInPolicy{}, ErrInvalid
	}
	p.Version, p.UpdatedAt, p.UpdatedBy = expectedVersion+1, s.now().UTC().Truncate(time.Microsecond), actorID
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var current int64
		err := tx.QueryRowContext(ctx, s.bind(`SELECT version FROM sign_in_policies WHERE site_id=? FOR UPDATE`), s.id(siteID)).Scan(&current)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if expectedVersion != 0 {
				return ErrConflict
			}
			_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO sign_in_policies(site_id,`+signInPolicyColumns+`) VALUES (?,?,?,?,?,?,?,?,?,?)`),
				s.id(siteID), p.WindowMinutes, p.AccountAttempts, p.SourceAttempts, p.ResetAccountAttempts, p.ResetSourceAttempts,
				p.ResetConfirmAttempts, p.Version, p.UpdatedAt, s.id(actorID))
			if uniqueViolation(err) {
				return ErrConflict
			}
			return err
		case err != nil:
			return err
		case current != expectedVersion:
			return ErrConflict
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE sign_in_policies SET window_minutes=?,account_attempts=?,source_attempts=?,
			reset_account_attempts=?,reset_source_attempts=?,reset_confirm_attempts=?,version=?,updated_at=?,updated_by=? WHERE site_id=?`),
			p.WindowMinutes, p.AccountAttempts, p.SourceAttempts, p.ResetAccountAttempts, p.ResetSourceAttempts, p.ResetConfirmAttempts,
			p.Version, p.UpdatedAt, s.id(actorID), s.id(siteID))
		return err
	})
	if err != nil {
		return SignInPolicy{}, err
	}
	return p, nil
}
