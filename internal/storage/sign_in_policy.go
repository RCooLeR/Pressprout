package storage

import (
	"time"

	"github.com/google/uuid"
)

// SignInPolicy holds the attempt limits of password sign-in and account
// recovery. Every limit counts attempts in one fixed window that starts with
// the first attempt; a bucket that reaches its limit refuses attempts until the
// window ends, so the window is also the longest lockout.
type SignInPolicy struct {
	WindowMinutes        int
	AccountAttempts      int
	SourceAttempts       int
	ResetAccountAttempts int
	ResetSourceAttempts  int
	ResetConfirmAttempts int
}

// SignInLimits are the limits every site uses.
var SignInLimits = SignInPolicy{WindowMinutes: 15, AccountAttempts: 10, SourceAttempts: 40,
	ResetAccountAttempts: 5, ResetSourceAttempts: 30, ResetConfirmAttempts: 40}

// Window is the counting window of every limit in the policy.
func (p SignInPolicy) Window() time.Duration { return time.Duration(p.WindowMinutes) * time.Minute }

// FixedSignInLimit is one built-in attempt limit and the scope of its buckets.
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
// downloads.
var (
	OIDCSourceLimit              = FixedSignInLimit{"oidc-source", 40, 15 * time.Minute}
	ArticlePasswordSourceLimit   = FixedSignInLimit{"article-password-source", 40, 15 * time.Minute}
	ArticlePasswordEditionLimit  = FixedSignInLimit{"article-password-edition", 100, 15 * time.Minute}
	DownloadPasswordSourceLimit  = FixedSignInLimit{"download-password-source", 40, 15 * time.Minute}
	DownloadPasswordPackageLimit = FixedSignInLimit{"download-password-package", 100, 15 * time.Minute}
)

// AllSignInLimits lists every attempt limit in a stable order: password
// sign-in and recovery first, then the other built-in limits.
func AllSignInLimits() []FixedSignInLimit {
	window := SignInLimits.Window()
	return []FixedSignInLimit{
		{"account", SignInLimits.AccountAttempts, window}, {"source", SignInLimits.SourceAttempts, window},
		{"password-reset-account", SignInLimits.ResetAccountAttempts, window}, {"password-reset-source", SignInLimits.ResetSourceAttempts, window},
		{"password-reset-confirm", SignInLimits.ResetConfirmAttempts, window},
		OIDCSourceLimit, ArticlePasswordSourceLimit, ArticlePasswordEditionLimit, DownloadPasswordSourceLimit, DownloadPasswordPackageLimit,
	}
}
