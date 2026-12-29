// Package preview grants and renders short-lived private editorial previews.
package preview

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/origin"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

const (
	linkLifetime = 10 * time.Minute
	// PathPrefix serves a preview grant and its scoped renditions.
	PathPrefix = "/preview/"
)

var (
	ErrForbidden = errors.New("preview is outside the editorial grant")
	tokenCodec   = base64.RawURLEncoding.Strict()
)

// Request selects one revision and an optional installed theme candidate.
// An omitted theme pins the current managed selection, including built-in.
type Request struct {
	ContentID     uuid.UUID               `json:"-"`
	Revision      int64                   `json:"revision"`
	Theme         *storage.ThemeReference `json:"theme,omitempty"`
	FlexibleRowID *uuid.UUID              `json:"flexible_row_id,omitempty"`
}

// Link is the response containing the credential's only clear-text copy.
type Link struct {
	ID        uuid.UUID `json:"id"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

type previewQueries interface {
	ListPublishedType(context.Context, storage.ArchiveQuery, string, string) (string, []storage.PublishedItem, error)
	PreviewTarget(context.Context, uuid.UUID, [32]byte, uuid.UUID, int64, time.Time) (storage.PreviewTarget, error)
	CreatePreview(context.Context, storage.PreviewGrant, time.Time) error
	CreateAgentPreview(context.Context, storage.RemoteMCPAuthority, storage.PreviewGrant, time.Time) (time.Time, error)
	PreviewPage(context.Context, uuid.UUID, uuid.UUID, [32]byte, time.Time) (storage.PreviewPage, error)
	PreviewFeaturedRendition(context.Context, uuid.UUID, [32]byte, uuid.UUID, time.Time) (storage.PreviewFeaturedAsset, error)
	PreviewInlineRendition(context.Context, uuid.UUID, [32]byte, uuid.UUID, time.Time) (storage.PreviewFeaturedAsset, error)
	PreviewGalleryRendition(context.Context, uuid.UUID, [32]byte, uuid.UUID, time.Time) (storage.PreviewFeaturedAsset, error)
	ListPreviews(context.Context, uuid.UUID, [32]byte, uuid.UUID, time.Time) ([]storage.PreviewSummary, error)
	RevokePreview(context.Context, uuid.UUID, [32]byte, uuid.UUID, uuid.UUID) error
	ThemeStatus(context.Context, uuid.UUID) (storage.ThemeState, error)
	PublicNavigation(context.Context, uuid.UUID, uuid.UUID, string, string) ([]content.NavigationLink, error)
}

type Service struct {
	siteID, hostID       uuid.UUID
	origin, publicOrigin url.URL
	store                previewQueries
	themes               *themes.Repository
	privateFilesDir      string
	builtIn              *rendering.Renderer
	moduleBlocks         rendering.ModuleBlocks
	now                  func() time.Time
	// Printer hands the pages to the site's own code. Nil keeps the theme's.
	Printer *httpserver.PagePrinter
}

// New configures private previews of the selected site.
func New(siteID, hostID uuid.UUID, previewURL, adminOrigin, publicOrigin *url.URL, store *storage.Store, repo *themes.Repository, privateFilesDir string, blocks rendering.ModuleBlocks) (*Service, error) {
	if siteID == uuid.Nil || hostID == uuid.Nil || store == nil || publicOrigin == nil || !allowedOrigin(previewURL) || !allowedOrigin(adminOrigin) {
		return nil, errors.New("preview requires a site, public host, store and valid origins")
	}
	previewOrigin, err := httpserver.ParseOrigin(previewURL.String())
	if err != nil {
		return nil, err
	}
	publishedOrigin, err := httpserver.ParseOrigin(publicOrigin.String())
	if err != nil {
		return nil, err
	}
	if !origin.Compatible(previewOrigin, adminOrigin) || !origin.Compatible(previewOrigin, publishedOrigin) {
		return nil, errors.New("preview must share the exact origin or use a different hostname")
	}
	builtIn, err := rendering.Load("")
	if err != nil {
		return nil, err
	}
	return &Service{siteID: siteID, hostID: hostID, origin: *previewOrigin, publicOrigin: *publishedOrigin,
		store: store, themes: repo, privateFilesDir: privateFilesDir, builtIn: builtIn, now: time.Now, moduleBlocks: blocks}, nil
}

func allowedOrigin(origin *url.URL) bool {
	if origin == nil || origin.Hostname() == "" || origin.User != nil || origin.Opaque != "" ||
		(origin.EscapedPath() != "" && origin.EscapedPath() != "/") ||
		origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" {
		return false
	}
	host := hostname(origin)
	return origin.Scheme == "https" || (origin.Scheme == "http" &&
		(host == "localhost" || strings.HasSuffix(host, ".localhost") || net.ParseIP(host).IsLoopback()))
}

func hostname(origin *url.URL) string {
	host := strings.TrimSuffix(strings.ToLower(origin.Hostname()), ".")
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	return host
}

func authorized(user storage.SiteUser, target storage.Target) bool {
	if user.UserID == uuid.Nil || user.SiteID == uuid.Nil {
		return false
	}
	return user.Access().Item(access.Preview, target)
}

func (s *Service) previewLifetime() time.Duration {
	if lr, ok := s.store.(interface{ Limits() storage.LimitsSettings }); ok {
		return lr.Limits().PreviewLinkLifetime()
	}
	return linkLifetime
}

// Issue validates a live admin session and snapshots the requested presentation.
func (s *Service) Issue(ctx context.Context, sessionToken string, request Request) (Link, error) {
	session, ok := tokenDigest(sessionToken)
	if !ok {
		return Link{}, ErrForbidden
	}
	if request.ContentID == uuid.Nil || request.Revision < 1 || (request.FlexibleRowID != nil && *request.FlexibleRowID == uuid.Nil) {
		return Link{}, storage.ErrInvalid
	}
	target, err := s.store.PreviewTarget(ctx, s.siteID, session, request.ContentID, request.Revision, s.now().UTC())
	if err != nil {
		return Link{}, err
	}
	if !authorized(target.User, storage.TargetFor(target.GardenID, target.Locale, target.TypeID, target.OwnerID)) {
		return Link{}, ErrForbidden
	}
	theme, generation, err := s.selectTheme(ctx, request.Theme)
	if err != nil {
		return Link{}, err
	}
	var random [sha256.Size]byte
	if _, err := rand.Read(random[:]); err != nil {
		return Link{}, err
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return Link{}, err
	}
	now := s.now().UTC()
	// The advertised lifetime cannot outlast its originating admin session.
	expires := minTime(now.Add(s.previewLifetime()), target.SessionExpiry).Truncate(time.Microsecond)
	if !expires.After(now) {
		return Link{}, ErrForbidden
	}
	token := tokenCodec.EncodeToString(random[:])
	if request.FlexibleRowID != nil {
		token = flexibleTokenPrefix + token
	}
	digest, _ := previewDigest(token)
	grant := storage.PreviewGrant{
		ID: id, SiteID: s.siteID, HostID: s.hostID, ContentID: request.ContentID, Revision: request.Revision,
		SessionDigest: session, TokenDigest: digest, ExpiresAt: expires,
		Theme: theme, ThemeGeneration: generation, FlexibleRowID: request.FlexibleRowID,
	}
	if err := s.store.CreatePreview(ctx, grant, now); err != nil {
		return Link{}, err
	}
	address := s.origin
	// The request cannot choose the origin or propagate the bearer in a query.
	address.Path = PathPrefix + token
	return Link{ID: id, URL: address.String(), ExpiresAt: expires}, nil
}

// IssueForAgent snapshots the requested presentation for an agent connection.
// The link lives as long as a desk link at most, never past the connection,
// and the connection's user must be able to preview the revision.
func (s *Service) IssueForAgent(ctx context.Context, authority storage.RemoteMCPAuthority, request Request) (Link, error) {
	if request.ContentID == uuid.Nil || request.Revision < 1 || (request.FlexibleRowID != nil && *request.FlexibleRowID == uuid.Nil) {
		return Link{}, storage.ErrInvalid
	}
	theme, generation, err := s.selectTheme(ctx, request.Theme)
	if err != nil {
		return Link{}, err
	}
	var random [sha256.Size]byte
	if _, err := rand.Read(random[:]); err != nil {
		return Link{}, err
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return Link{}, err
	}
	now := s.now().UTC()
	token := tokenCodec.EncodeToString(random[:])
	if request.FlexibleRowID != nil {
		token = flexibleTokenPrefix + token
	}
	digest, _ := previewDigest(token)
	grant := storage.PreviewGrant{
		ID: id, SiteID: s.siteID, HostID: s.hostID, ContentID: request.ContentID, Revision: request.Revision,
		TokenDigest: digest, ExpiresAt: now.Add(s.previewLifetime()).Truncate(time.Microsecond),
		Theme: theme, ThemeGeneration: generation, FlexibleRowID: request.FlexibleRowID,
	}
	expires, err := s.store.CreateAgentPreview(ctx, authority, grant, now)
	if err != nil {
		return Link{}, err
	}
	address := s.origin
	address.Path = PathPrefix + token
	return Link{ID: id, URL: address.String(), ExpiresAt: expires}, nil
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func (s *Service) selectTheme(ctx context.Context, candidate *storage.ThemeReference) (*storage.ThemeReference, int64, error) {
	if candidate != nil {
		if s.themes == nil || !themes.VisibleToSite(s.siteID, candidate.ID) {
			return nil, 0, storage.ErrInvalid
		}
		release, err := s.themes.Validate(*candidate)
		if err != nil {
			return nil, 0, storage.ErrInvalid
		}
		return &release.Reference, 0, nil
	}
	state, err := s.store.ThemeStatus(ctx, s.siteID)
	if err != nil {
		return nil, 0, err
	}
	if state.Active != nil {
		if s.themes == nil {
			return nil, 0, errors.New("active preview theme repository is unavailable")
		}
		if _, err := s.themes.Validate(*state.Active); err != nil {
			return nil, 0, err
		}
	}
	return state.Active, state.Generation, nil
}

func (s *Service) List(ctx context.Context, sessionToken string, contentID uuid.UUID) ([]storage.PreviewSummary, error) {
	session, ok := tokenDigest(sessionToken)
	if !ok {
		return nil, ErrForbidden
	}
	return s.store.ListPreviews(ctx, s.siteID, session, contentID, s.now().UTC())
}

// Revoke invalidates a link owned by the same session and content item.
func (s *Service) Revoke(ctx context.Context, sessionToken string, contentID, previewID uuid.UUID) error {
	session, ok := tokenDigest(sessionToken)
	if !ok {
		return ErrForbidden
	}
	if contentID == uuid.Nil || previewID == uuid.Nil {
		return storage.ErrInvalid
	}
	return s.store.RevokePreview(ctx, s.siteID, session, contentID, previewID)
}

func tokenDigest(token string) ([32]byte, bool) {
	if len(token) != tokenCodec.EncodedLen(sha256.Size) {
		return [32]byte{}, false
	}
	random, err := tokenCodec.DecodeString(token)
	if err != nil || len(random) != sha256.Size {
		return [32]byte{}, false
	}
	return sha256.Sum256(random), true
}

const flexibleTokenPrefix = "row."

// A server still running the previous release only knows article tokens.
// Stripping the row prefix must not let it find this grant as a full article.
func previewDigest(token string) ([32]byte, bool) {
	if raw, ok := strings.CutPrefix(token, flexibleTokenPrefix); ok {
		if _, valid := tokenDigest(raw); !valid {
			return [32]byte{}, false
		}
		return sha256.Sum256([]byte(token)), true
	}
	return tokenDigest(token)
}
