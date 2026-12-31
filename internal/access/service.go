// Package access authenticates site-local accounts and evaluates editorial grants.
package access

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/netip"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/language"

	"github.com/RCooLeR/Pressprout/internal/federationidentity"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

var (
	ErrCredentials = errors.New("invalid credentials")
	ErrRateLimited = errors.New("too many sign-in attempts")
	ErrPassword    = errors.New("password must contain at least 15 characters and at most 1024 UTF-8 bytes")
	rawBase64      = base64.RawURLEncoding.Strict()
)

// RateLimitError indicates when another sign-in attempt can be made.
type RateLimitError struct{ RetryAfter time.Duration }

func (*RateLimitError) Error() string { return ErrRateLimited.Error() }
func (*RateLimitError) Unwrap() error { return ErrRateLimited }

// Role groups related site or editorial capabilities.
type Role string

const (
	Admin       Role = "admin"
	Editor      Role = "editor"
	Translator  Role = "translator"
	Publisher   Role = "publisher"
	Viewer      Role = "viewer"
	Author      Role = "author"
	Reviewer    Role = "reviewer"
	GardenAdmin Role = "garden_admin"
)

// Capability is an area of the site a role may work in. Each holds its whole
// area: content (every field of every type), SEO, publishing, media, menus,
// taxonomy, discussion, forms, themes, analytics, downloads, users and settings.
type Capability = storage.Capability

const (
	Content    Capability = storage.CapContent
	SEO        Capability = storage.CapSEO
	Publish    Capability = storage.CapPublish
	Media      Capability = storage.CapMedia
	Menus      Capability = storage.CapMenus
	Taxonomy   Capability = storage.CapTaxonomy
	Discussion Capability = storage.CapDiscussion
	Forms      Capability = storage.CapForms
	Themes     Capability = storage.CapThemes
	Analytics  Capability = storage.CapAnalytics
	Downloads  Capability = storage.CapDownloads
	Users      Capability = storage.CapUsers
	Settings   Capability = storage.CapSettings
	// Agents lets the user connect an AI agent over remote MCP. It is not an
	// area and works inside the grant's language like the editorial areas.
	Agents Capability = storage.CapAgents
	// AdminBar lets a signed-in user see the public frontend admin bar.
	AdminBar Capability = storage.CapAdminBar
	// DebugBar lets a signed-in user enable the in-page debug bar and inspect
	// request diagnostics and warning/error logs.
	DebugBar Capability = storage.CapDebugBar
	// View lets a user read and preview drafts without editing.
	View Capability = storage.CapView
	// OwnContent lets a user create and edit their own drafts.
	OwnContent Capability = storage.CapOwnContent
	// Review lets a user approve or request changes on editorial reviews
	// without publish access.
	Review Capability = storage.CapReview
	// Trash lets a user move unpublished drafts to Trash and restore from Trash.
	Trash Capability = storage.CapTrash
	// Comment lets a user post comments on editorial reviews.
	Comment Capability = storage.CapComment

	// ReadDraft and Preview come with Content, SEO, Publish, View, Review or
	// Trash (and with OwnContent on the user's own drafts).
	ReadDraft Capability = storage.CapReadDraft
	Preview   Capability = storage.CapPreview
)

// Principal identifies the account and its current grant on one site.
type Principal struct {
	UserID, SiteID uuid.UUID
	Username       string
	Role           Role
	Locale         string
	Capabilities   storage.RoleCapabilities
	Grants         []storage.Grant
	Access         storage.Access
}

// CanViewAdminBar reports whether the principal may see the public frontend admin bar.
func (p Principal) CanViewAdminBar() bool {
	return p.Access.Anywhere(AdminBar)
}

// CanUseDebugBar reports whether the principal may toggle the per-user debug bar
// and inspect request traces and error/warning logs.
func (p Principal) CanUseDebugBar() bool {
	return p.Access.Site(DebugBar) || p.Access.Site(Settings)
}

// Session is a new bearer credential shown once when sign-in succeeds.
type Session struct {
	Token     string
	ExpiresAt time.Time
}

// Attempt limits are storage.SignInLimits, the same for every site.
const sessionLifetime = 8 * time.Hour

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// Service manages local users, short-lived sessions and sign-in attempts.
type Service struct {
	store         *storage.Store
	now           func() time.Time
	hashSlots     chan struct{}
	authenticator *AuthenticatorKey
	breached      *BreachedPasswords
	limits        LimitObserver
}

// LimitObserver hears about each attempt a sign-in or recovery limit
// refused: the refusing limit's scope ("source", "account",
// "password-reset-source", ...) and the client's address.
type LimitObserver func(site uuid.UUID, scope, address string)

// ObserveLimits sets the observer of refused attempts. Call it before serving.
func (s *Service) ObserveLimits(observer LimitObserver) { s.limits = observer }

// reserve records an attempt in each bucket and reports a refusal to the
// observer when the client's address is known.
func (s *Service) reserve(ctx context.Context, site uuid.UUID, window time.Duration, client string, buckets ...storage.SignInBucket) (time.Duration, error) {
	wait, scope, err := s.store.ReserveSignInScope(ctx, site, s.now().UTC(), window, buckets...)
	if err == nil && wait > 0 && s.limits != nil {
		if address := clientAddress(client); address != "" {
			s.limits(site, scope, address)
		}
	}
	return wait, err
}

type Option func(*Service)

// WithClock supplies the instant used for sessions, sign-in limits and authenticator checks.
func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

// WithBreachedPasswords configures an offline breached-password list for this service.
func WithBreachedPasswords(list *BreachedPasswords) Option {
	return func(s *Service) { s.breached = list }
}

// TOTPConfigured reports whether this server has an authenticator key configured.
func (s *Service) TOTPConfigured() bool {
	return s != nil && s.authenticator != nil
}

func (s *Service) breachedList() *BreachedPasswords {
	if s != nil && s.breached != nil {
		return s.breached
	}
	return configuredBreachedPasswords.Load()
}

func (s *Service) checkAccountPassword(secret string) error {
	if len(secret) > maxPasswordBytes || !utf8.ValidString(secret) || utf8.RuneCountInString(secret) < 15 {
		return ErrPassword
	}
	if s.breachedList().Contains(secret) {
		return ErrPasswordBreached
	}
	return nil
}

// New constructs the identity service for a schema-ready store.
func New(store *storage.Store, options ...Option) *Service {
	s := &Service{store: store, now: time.Now, hashSlots: make(chan struct{}, 4)}
	for _, option := range options {
		option(s)
	}
	return s
}

// SignIn verifies a password and issues a fresh site-local session. The optional
// client key is the direct client's network address, with or without a port.
func (s *Service) SignIn(ctx context.Context, siteID uuid.UUID, username, password string, clientKey ...string) (Session, error) {
	return s.SignInWithAuthenticator(ctx, siteID, username, password, "", clientKey...)
}

// NewWithAuthenticator enables enrollment and local second-factor verification for this server.
func NewWithAuthenticator(store *storage.Store, key *AuthenticatorKey, options ...Option) *Service {
	svc := New(store, options...)
	svc.authenticator = key
	return svc
}

func (s *Service) signInPolicy() storage.SignInPolicy {
	if s == nil || s.store == nil {
		return storage.SignInLimits
	}
	return s.store.Limits().SignInPolicy()
}

func (s *Service) verifyLocalPassword(ctx context.Context, siteID uuid.UUID, username, password string, clientKey ...string) (storage.UserCredential, error) {
	if siteID == uuid.Nil || !ValidUsername(username) || len(password) > maxPasswordBytes || len(clientKey) > 1 {
		return storage.UserCredential{}, ErrCredentials
	}
	username = strings.ToLower(username)
	policy := s.signInPolicy()
	buckets := signInBucketsFor(policy, siteID, username, clientKey...)
	client := ""
	if len(clientKey) == 1 {
		client = clientKey[0]
	}
	wait, err := s.reserve(ctx, siteID, policy.Window(), client, buckets...)
	if err != nil {
		return storage.UserCredential{}, err
	}
	if wait > 0 {
		return storage.UserCredential{}, &RateLimitError{RetryAfter: wait}
	}
	account, err := s.store.SiteUserCredential(ctx, siteID, username)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return storage.UserCredential{}, err
	}
	select {
	case s.hashSlots <- struct{}{}:
	case <-ctx.Done():
		return storage.UserCredential{}, ctx.Err()
	}
	matches := PasswordMatches(account.Verifier, password)
	<-s.hashSlots
	if !matches || err != nil {
		return storage.UserCredential{}, ErrCredentials
	}
	return account, nil
}

// signInBuckets are the buckets a local password check reserves: the source
// first, so one address cannot create unlimited account buckets by rotating
// attempted usernames, then the account paired with that source so failures
// from one IP cannot lock out the account from another IP. Callers without a
// client address fall back to the bare account bucket.
func signInBuckets(siteID uuid.UUID, username string, clientKey ...string) []storage.SignInBucket {
	return signInBucketsFor(storage.SignInLimits, siteID, username, clientKey...)
}

func signInBucketsFor(policy storage.SignInPolicy, siteID uuid.UUID, username string, clientKey ...string) []storage.SignInBucket {
	account := strings.ToLower(username)
	if len(clientKey) == 1 {
		source := clientAddress(clientKey[0])
		buckets := []storage.SignInBucket{
			storage.NewSignInBucket(siteID, "source", source, policy.SourceAttempts),
		}
		if source != "" {
			return append(buckets, storage.NewSignInAccountSourceBucket(siteID, "account", account, source, policy.AccountAttempts))
		}
		return append(buckets, storage.NewSignInBucket(siteID, "account", account, policy.AccountAttempts))
	}
	return []storage.SignInBucket{storage.NewSignInBucket(siteID, "account", account, policy.AccountAttempts)}
}

// settleSignIn returns the attempt a sign-in reserved once it has issued a
// session. Only failures count toward the limits, as in Aegrail Gate's
// brute-force guard; refunding earlier, after the password alone, would let a
// holder of a stolen password guess authenticator codes without limit. A failed
// refund only leaves the success counted.
func (s *Service) settleSignIn(ctx context.Context, siteID uuid.UUID, username string, clientKey ...string) {
	_ = s.store.RefundSignIn(ctx, siteID, s.now().UTC(), signInBucketsFor(s.signInPolicy(), siteID, username, clientKey...)...)
}

// SignInFederated issues a site session for a verified provider identity. The
// caller must have authenticated the issuer and subject before calling it.
func (s *Service) SignInFederated(ctx context.Context, siteID uuid.UUID, issuer, subject string) (Session, error) {
	return s.SignInWithFederatedAssurance(ctx, siteID, issuer, subject, false)
}

// SignInWithFederatedAssurance accepts MFA only after the configured identity provider
// verified its required authentication context in the signed ID token.
func (s *Service) SignInWithFederatedAssurance(ctx context.Context, siteID uuid.UUID, issuer, subject string, verifiedMFA bool) (Session, error) {
	if siteID == uuid.Nil || !federationidentity.ValidIssuer(issuer) || !federationidentity.ValidSubject(subject) {
		return Session{}, ErrCredentials
	}
	return s.issueSession(func(digest [sha256.Size]byte, expires time.Time) error {
		if verifiedMFA {
			return s.store.CreateFederatedSessionWithMFA(ctx, siteID, issuer, subject, digest, expires)
		}
		return s.store.CreateFederatedSession(ctx, siteID, issuer, subject, digest, expires)
	})
}

func clientAddress(value string) string {
	var addr netip.Addr
	if endpoint, err := netip.ParseAddrPort(value); err == nil {
		addr = endpoint.Addr().Unmap().WithZone("")
	} else if parsed, err := netip.ParseAddr(value); err == nil {
		addr = parsed.Unmap().WithZone("")
	} else {
		return ""
	}
	// Normalize IPv6 client addresses to /64 so rotating interface IDs within
	// a single /64 allocation cannot bypass per-source or account+source limits.
	if addr.Is6() {
		return netip.PrefixFrom(addr, 64).Masked().String()
	}
	return addr.String()
}

func (s *Service) issueSession(save func([sha256.Size]byte, time.Time) error) (Session, error) {
	var random [sha256.Size]byte
	if _, err := rand.Read(random[:]); err != nil {
		return Session{}, err
	}
	lifetime := sessionLifetime
	if s.store != nil {
		lifetime = s.store.Limits().DeskSessionLifetime()
	}
	expires := s.now().UTC().Add(lifetime).Truncate(time.Microsecond)
	err := save(sha256.Sum256(random[:]), expires)
	if errors.Is(err, storage.ErrNotFound) {
		return Session{}, ErrCredentials
	}
	if err != nil {
		return Session{}, err
	}
	return Session{Token: rawBase64.EncodeToString(random[:]), ExpiresAt: expires}, nil
}

// Authenticate resolves a session and returns its current site grant.
func (s *Service) Authenticate(ctx context.Context, siteID uuid.UUID, token string) (Principal, error) {
	digest, ok := tokenDigest(token)
	if siteID == uuid.Nil || !ok {
		return Principal{}, ErrCredentials
	}
	user, err := s.store.UserForSession(ctx, siteID, digest, s.now().UTC())
	if errors.Is(err, storage.ErrNotFound) {
		return Principal{}, ErrCredentials
	}
	if err != nil {
		return Principal{}, err
	}
	var acc storage.Access
	if user.UserID != uuid.Nil && user.SiteID != uuid.Nil {
		acc = user.UserGrant.Access()
	}
	return Principal{UserID: user.UserID, SiteID: user.SiteID, Username: user.Username,
		Role: Role(user.Role), Locale: user.Locale, Capabilities: user.Capabilities, Grants: user.Grants, Access: acc}, nil
}

// Revoke invalidates a bearer session, also for a desk sign-out. Agent
// connections stay: they end on sign-out everywhere or their own revoke.
// Repeated requests are safe.
func (s *Service) Revoke(ctx context.Context, siteID uuid.UUID, token string) error {
	digest, ok := tokenDigest(token)
	if siteID == uuid.Nil || !ok {
		return nil
	}
	return s.store.RevokeUserSession(ctx, siteID, digest)
}

func tokenDigest(token string) ([32]byte, bool) {
	if len(token) != rawBase64.EncodedLen(sha256.Size) {
		return [32]byte{}, false
	}
	random, err := rawBase64.DecodeString(token)
	return sha256.Sum256(random), err == nil && len(random) == sha256.Size
}

// CreateUser registers an account with an initial password and editorial grant.
// Trusted local operators may require it to be the site's first account.
func (s *Service) CreateUser(ctx context.Context, siteID uuid.UUID, username, password string, role Role, locale string, bootstrap bool) (uuid.UUID, error) {
	grant, err := userGrant(siteID, username, role, locale)
	if err != nil {
		return uuid.Nil, err
	}
	if err := s.checkAccountPassword(password); err != nil {
		return uuid.Nil, err
	}
	verifier, err := NewPasswordVerifier(password)
	if err != nil {
		return uuid.Nil, err
	}
	return s.store.CreateSiteUser(ctx, siteID, strings.ToLower(username), verifier, grant, bootstrap)
}

// ChangeGrant changes an account's effective authorization and expires its sessions.
func (s *Service) ChangeGrant(ctx context.Context, siteID uuid.UUID, username string, role Role, locale string) error {
	grant, err := userGrant(siteID, username, role, locale)
	if err != nil {
		return err
	}
	return s.store.ChangeSiteUserGrant(ctx, siteID, strings.ToLower(username), grant)
}

// RecoverUser sets a replacement password and expires the account's sessions.
func (s *Service) RecoverUser(ctx context.Context, siteID uuid.UUID, username, password string) error {
	if siteID == uuid.Nil || !ValidUsername(username) {
		return storage.ErrInvalid
	}
	if err := s.checkAccountPassword(password); err != nil {
		return err
	}
	verifier, err := NewPasswordVerifier(password)
	if err != nil {
		return err
	}
	return s.store.RecoverSiteUser(ctx, siteID, strings.ToLower(username), verifier)
}

func userGrant(siteID uuid.UUID, username string, role Role, locale string) (storage.UserGrant, error) {
	if siteID == uuid.Nil || !ValidUsername(username) {
		return storage.UserGrant{}, storage.ErrInvalid
	}
	return ParseUserGrant(role, locale)
}

// ValidUsername reports whether a site account name has the supported syntax.
func ValidUsername(username string) bool { return usernamePattern.MatchString(username) }

// ParseUserGrant validates the role and language syntax and canonicalizes the
// locale. The store validates site-specific role references.
func ParseUserGrant(role Role, locale string) (storage.UserGrant, error) {
	if len(locale) > 64 {
		return storage.UserGrant{}, storage.ErrInvalid
	}
	if locale != "" {
		tag, err := language.Parse(locale)
		if err != nil || tag == language.Und {
			return storage.UserGrant{}, storage.ErrInvalid
		}
		// Content is stored with canonical BCP 47 tags. Use the same spelling
		// in the grant so SQL list predicates and per-item checks agree.
		locale = tag.String()
	}
	switch role {
	case Admin:
		if locale != "" {
			return storage.UserGrant{}, storage.ErrInvalid
		}
	case Translator:
		if locale == "" {
			return storage.UserGrant{}, storage.ErrInvalid
		}
	case Editor, Publisher, Viewer, Author, Reviewer:
	default:
		if !storage.IsCustomRole(string(role)) {
			return storage.UserGrant{}, storage.ErrInvalid
		}
	}
	return storage.UserGrant{Role: string(role), Locale: locale}, nil
}
