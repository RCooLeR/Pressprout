package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"pressprout/admin"
	"pressprout/internal/access"
	"pressprout/internal/analytics"
	"pressprout/internal/content"
	"pressprout/internal/diagnostics"
	"pressprout/internal/downloads"
	"pressprout/internal/editorialai"
	"pressprout/internal/forms"
	"pressprout/internal/httpapi"
	"pressprout/internal/httpserver"
	"pressprout/internal/imagegen"
	"pressprout/internal/importjob"
	"pressprout/internal/ipaccess"
	"pressprout/internal/mail"
	"pressprout/internal/modules"
	"pressprout/internal/preview"
	"pressprout/internal/rendering"
	"pressprout/internal/semantic"
	"pressprout/internal/storage"
	"pressprout/internal/themes"
	"pressprout/pkg/extension"
)

type siteConfig struct {
	gate     siteGate
	gatePeer func(*http.Request) string
	// ipAccess enforces the site's own IP lists; clientAddr resolves the client behind trusted proxies.
	ipAccess *ipaccess.Guard
	// securityEvents records refused requests; nil records none.
	securityEvents                                                        *ipaccess.Recorder
	clientAddr                                                            func(*http.Request) netip.Addr
	hybridSearch                                                          *semantic.Search
	searchFallbackLocale                                                  string
	contentFallbackLocale                                                 string
	newsPublicationName                                                   string
	externalEditorial                                                     bool
	public, admin, preview, themeDir, themesDir, privateFiles, cacheEpoch string
	downloadMirror                                                        *downloads.S3Mirror
	traceEvery                                                            uint64
	traceCapacity                                                         int
	traceRetention                                                        time.Duration
	notFoundRecorder                                                      *httpserver.NotFoundRecorder
	analytics                                                             *analytics.Recorder
	downloadGrantKey                                                      []byte
	backupDir                                                             string
	importDir                                                             string
	wordpressCommentFeeds                                                 bool
	patternRedirects                                                      bool
	wordpressFeedSource, wordpressFeedBase                                string
	wordpressEventFeedSource, wordpressEventFeedBase                      string
	aiModel, aiOrigin                                                     string
	aiRoles                                                               []string
	imageGeneration                                                       *imagegen.Service
	recoveryKey                                                           *mail.RecoveryKey
	recoveryFrom                                                          string
	mailFrom                                                              string
	authenticatorKeyFile                                                  string
	oidcFile                                                              string
}

func newSiteHandler(ctx context.Context, siteID, hostID uuid.UUID, store *storage.Store, registry *extension.Registry, c siteConfig) (http.Handler, error) {
	var assistant httpapi.TextAssistant
	if c.aiModel != "" || c.aiOrigin != "" || len(c.aiRoles) != 0 {
		if c.admin == "" || c.aiModel == "" || len(c.aiRoles) == 0 {
			return nil, errors.New("AI suggestions require admin-origin, ai-text-model and at least one ai-role")
		}
		origin := c.aiOrigin
		if origin == "" {
			origin = "http://127.0.0.1:11434"
		}
		provider, err := editorialai.NewOllama(origin, c.aiModel)
		if err != nil {
			return nil, fmt.Errorf("configure editorial assistant: %w", err)
		}
		assistant = provider
	}
	if err := store.UseModuleRegistry(registry); err != nil {
		return nil, err
	}
	publicOrigin, err := httpserver.ParseOrigin(c.public)
	if err != nil {
		return nil, err
	}
	repo, err := themes.Open(c.themesDir)
	if err != nil {
		return nil, err
	}
	base, err := rendering.Load(c.themeDir)
	if err != nil {
		return nil, fmt.Errorf("load theme: %w", err)
	}
	var pages http.Handler
	blocks := modules.NewBlockPresenter(registry, store, siteID, hostID)
	var traces *diagnostics.Store
	currentTheme := func(context.Context) (*rendering.Renderer, error) { return base, nil }
	selected := &activeTheme{store: store, site: siteID, repo: repo, fallback: base}
	passwordTheme := selected.renderReference
	if c.themeDir != "" {
		passwordTheme = func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) { return base, nil }
	}
	if c.admin != "" && c.traceEvery > 0 {
		traces = diagnostics.NewStore(c.traceCapacity, c.traceRetention)
	}
	pageOptions := httpserver.PublicPageOptions{TraceStore: traces, TraceEvery: c.traceEvery,
		SearchFallbackLocale:  c.searchFallbackLocale,
		ContentFallbackLocale: c.contentFallbackLocale,
		NewsPublicationName:   c.newsPublicationName, PatternRedirects: c.patternRedirects,
		WordPressFeedSource: c.wordpressFeedSource, WordPressFeedBase: c.wordpressFeedBase,
		WordPressEventFeedSource: c.wordpressEventFeedSource, WordPressEventFeedBase: c.wordpressEventFeedBase,
		OmitArticleImages: c.privateFiles == "", NotFoundRecorder: c.notFoundRecorder, Analytics: c.analytics, ModuleBlocks: blocks}
	if c.hybridSearch != nil {
		pageOptions.HybridSearch = c.hybridSearch
	}
	var protectedImage func(http.ResponseWriter, *http.Request, storage.FeaturedRendition)
	if c.privateFiles != "" {
		protectedImage = func(w http.ResponseWriter, r *http.Request, rendition storage.FeaturedRendition) {
			downloads.ServePrivateFeaturedRendition(w, r, c.privateFiles, rendition)
		}
	}
	pageOptions.PasswordAccess = httpserver.NewArticlePasswordAccess(siteID, hostID, *publicOrigin, store,
		httpserver.NewPasswordArticleRenderer(store, passwordTheme, blocks, protectedImage))
	if c.themeDir != "" {
		pages, err = httpserver.NewPublicWithThemes(siteID, hostID, c.public, store, currentTheme, pageOptions)
	} else {
		currentTheme = selected.current
		if _, err := currentTheme(ctx); err != nil {
			return nil, fmt.Errorf("load active theme: %w", err)
		}
		pages, err = httpserver.NewCachedPublic(siteID, hostID, c.public, store, selected.renderReference, httpserver.PublicCacheOptions{
			PublicPageOptions: pageOptions, Epoch: c.cacheEpoch, CurrentTheme: currentTheme,
		})
	}
	if err != nil {
		return nil, err
	}
	assets := repo.AssetHandler()
	terms, err := httpserver.NewTaxonomyWithThemes(siteID, hostID, c.public, store, currentTheme, c.analytics)
	if err != nil {
		return nil, err
	}
	discussion, err := httpserver.NewDiscussionWithThemes(siteID, hostID, c.public, store, currentTheme)
	if err != nil {
		return nil, err
	}
	publicForms, err := forms.NewHandler(siteID, c.public, store)
	if err != nil {
		return nil, err
	}
	var files http.Handler
	// Reserve all article-media paths even on nodes without the private store.
	unavailableImage := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		http.NotFound(w, r)
	})
	var featured, inline, gallery, siteImages http.Handler = unavailableImage, unavailableImage, unavailableImage, unavailableImage
	if c.privateFiles != "" {
		files, err = downloads.NewHandlerWithMirror(siteID, c.public, store, c.privateFiles, c.downloadMirror)
		if err != nil {
			return nil, err
		}
		featured = downloads.FeaturedHandler(siteID, hostID, store, c.privateFiles)
		inline = downloads.InlineHandler(siteID, hostID, store, c.privateFiles)
		gallery = downloads.GalleryHandler(siteID, hostID, store, c.privateFiles)
		siteImages = downloads.SiteImageHandler(siteID, store, c.privateFiles)
	}
	public := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.EscapedPath()
		if c.wordpressCommentFeeds && wordpressCommentFeedAlias(r.URL) {
			w.Header().Set("Cache-Control", "no-store")
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.Header().Set("Allow", "GET, HEAD")
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			w.Header().Set("Location", publicOrigin.JoinPath(httpserver.SiteDiscussionFeedPath).String())
			w.WriteHeader(http.StatusPermanentRedirect)
			return
		}
		switch {
		case strings.HasPrefix(path, content.FeaturedImagePrefix):
			featured.ServeHTTP(w, r)
			return
		case strings.HasPrefix(path, content.InlineImagePrefix):
			inline.ServeHTTP(w, r)
			return
		case strings.HasPrefix(path, content.GalleryImagePrefix):
			gallery.ServeHTTP(w, r)
			return
		case strings.HasPrefix(path, content.SiteImagePrefix):
			siteImages.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.EscapedPath(), httpserver.TaxonomyPrefix) {
			terms.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.EscapedPath(), forms.PathPrefix) {
			publicForms.ServeHTTP(w, r)
			return
		}
		if files != nil && strings.HasPrefix(r.URL.EscapedPath(), downloads.PathPrefix) {
			files.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.EscapedPath(), themes.AssetPrefix) {
			assets.ServeHTTP(w, r)
			return
		}
		pages.ServeHTTP(w, r)
	})
	site := httpserver.AtOrigin(publicOrigin, httpserver.TraceArchives(siteID, traces, c.traceEvery, public), http.NotFoundHandler())
	withDiscussion := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.EscapedPath(), httpserver.DiscussionPrefix) {
				discussion.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	if c.admin == "" {
		if c.authenticatorKeyFile != "" {
			return nil, errors.New("authenticator enrollment requires an admin origin")
		}
		if c.oidcFile != "" {
			return nil, errors.New("OpenID Connect requires an admin origin")
		}
		if c.preview != "" {
			return nil, errors.New("preview-origin requires admin-origin")
		}
		return protectPublicGate(c.gate, siteID.String(), publicOrigin.Host,
			protectPublicAddresses(c.ipAccess, publicOrigin.Host, withDiscussion(site), c.clientAddress), c.gatePeer), nil
	}
	adminOrigin, err := httpserver.ParseOrigin(c.admin)
	if err != nil {
		return nil, fmt.Errorf("admin-origin: %w", err)
	}
	if !separateHost(publicOrigin, adminOrigin) {
		return nil, errors.New("admin and public origins must use distinct hostnames")
	}
	var key *access.AuthenticatorKey
	if c.authenticatorKeyFile != "" {
		encoded, err := readBoundedTextFile(c.authenticatorKeyFile, 128)
		if err != nil {
			return nil, errors.New("cannot read authenticator key file")
		}
		key, err = access.ParseAuthenticatorKey(encoded)
		if err != nil {
			return nil, err
		}
	}
	sharedLogin, err := configuredFederatedLogin(c.oidcFile, adminOrigin)
	if err != nil {
		return nil, err
	}
	qualityPublic := withDiscussion(site)
	var previews *preview.Service
	if c.preview != "" {
		if c.themeDir != "" {
			return nil, errors.New("draft previews require the built-in theme or an installed theme release")
		}
		origin, err := httpserver.ParseOrigin(c.preview)
		if err != nil {
			return nil, fmt.Errorf("preview-origin: %w", err)
		}
		if !separateHost(publicOrigin, origin) || !separateHost(adminOrigin, origin) {
			return nil, errors.New("preview requires its own hostname")
		}
		previews, err = preview.New(siteID, hostID, origin, adminOrigin, publicOrigin, store, repo, c.privateFiles, blocks)
		if err != nil {
			return nil, err
		}
		site = httpserver.AtOrigin(origin, previews.Handler(), site)
	}
	// A fixed development theme bypasses managed selection in public rendering.
	// Only advertise changes that can affect the site served by this process.
	managedThemes := repo
	if c.themeDir != "" {
		managedThemes = nil
	}
	// Desk imports run as background jobs in this process; their uploads wait in the import
	// directory, which survives restarts when --import-dir names a lasting folder.
	importDir := c.importDir
	if importDir == "" {
		importDir = filepath.Join(os.TempDir(), "pressprout-imports")
	}
	imports, err := importjob.New(importjob.Config{Store: store, SiteID: siteID, Dir: importDir, PrivateFilesDir: c.privateFiles})
	if err != nil {
		return nil, err
	}
	go func() {
		imports.Run(ctx)
		imports.Close()
	}()
	api, err := httpapi.New(httpapi.Config{SiteID: siteID, HostID: hostID, Store: store, AdminOrigin: adminOrigin, PublicOrigin: publicOrigin, Previews: previews, Traces: traces, TraceEvery: c.traceEvery, Themes: managedThemes,
		Modules: modules.NewService(registry, store), PrivateFilesDir: c.privateFiles, CurrentTheme: currentTheme,
		DownloadGrantKey: c.downloadGrantKey, BackupDir: c.backupDir, PatternRedirects: c.patternRedirects, PublicHandler: qualityPublic,
		TextAssistant: assistant, AssistantRoles: c.aiRoles, ImageGeneration: c.imageGeneration, ExternalEditorial: c.externalEditorial,
		AuthenticatorKey: key, RecoveryKey: c.recoveryKey, RecoveryFrom: c.recoveryFrom, MailFrom: c.mailFrom, Federation: sharedLogin, SecurityAdmin: gateAdmin(c.gate, siteID.String()),
		IPAccess: c.ipAccess, ImportJobs: imports, SecurityEvents: c.securityEventSink()})
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("/admin/", admin.Handler())
	mux.Handle("/api/v1/", api)
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/admin/", http.StatusSeeOther) })
	editor := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; font-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		if c.gate != nil {
			w.Header().Set("Content-Security-Policy", w.Header().Get("Content-Security-Policy")+"; frame-src 'self'")
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, r)
	})
	// Gate inspects first; the site's own lists refuse what it lets through.
	authentication := protectAuthenticationAddresses(c.ipAccess, editor, c.clientAddress)
	return protectPublicGate(c.gate, siteID.String(), publicOrigin.Host, protectPublicAddresses(c.ipAccess, publicOrigin.Host,
		withDiscussion(httpserver.AtOrigin(adminOrigin, protectGateAuthentication(c.gate, siteID.String(), authentication, c.gatePeer), site)),
		c.clientAddress), c.gatePeer), nil
}

// Match only the site-wide RSS forms. A singular post can use a feed query
// with its own post ID, and installations may already own similar routes.
func wordpressCommentFeedAlias(target *url.URL) bool {
	path := target.EscapedPath()
	if path == "/" || path == "/index.php" {
		return target.RawQuery == "feed=comments-rss2"
	}
	if target.RawQuery != "" || target.ForceQuery {
		return false
	}
	if strings.HasPrefix(path, "/index.php/") {
		path = strings.TrimPrefix(path, "/index.php")
	}
	switch strings.TrimSuffix(path, "/") {
	case "/comments/feed", "/comments/feed/rss2", "/comments/rss2":
		return true
	}
	return false
}

func separateHost(a, b *url.URL) bool {
	left, right := strings.TrimSuffix(a.Hostname(), "."), strings.TrimSuffix(b.Hostname(), ".")
	if ip := net.ParseIP(left); ip != nil && ip.Equal(net.ParseIP(right)) {
		return false
	}
	return !strings.EqualFold(left, right)
}
