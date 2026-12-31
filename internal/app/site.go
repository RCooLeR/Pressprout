package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/RCooLeR/consent"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/admin"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/aiorigin"
	"github.com/RCooLeR/Pressprout/internal/analytics"
	"github.com/RCooLeR/Pressprout/internal/backupjob"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/editorialai"
	"github.com/RCooLeR/Pressprout/internal/forms"
	"github.com/RCooLeR/Pressprout/internal/geoip"
	"github.com/RCooLeR/Pressprout/internal/httpapi"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/imagegen"
	"github.com/RCooLeR/Pressprout/internal/importjob"
	"github.com/RCooLeR/Pressprout/internal/ipaccess"
	"github.com/RCooLeR/Pressprout/internal/jobs"
	"github.com/RCooLeR/Pressprout/internal/mail"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/origin"
	"github.com/RCooLeR/Pressprout/internal/preview"
	"github.com/RCooLeR/Pressprout/internal/provideranalytics"
	"github.com/RCooLeR/Pressprout/internal/recaptcha"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/semantic"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
	"github.com/RCooLeR/Pressprout/pkg/extension"
	"github.com/RCooLeR/Pressprout/pkg/host/metadata"
	"github.com/RCooLeR/Pressprout/pkg/host/pages"
)

type siteConfig struct {
	publicCache             httpserver.PublicCacheOptions
	publicVideoCORS         bool
	publicContentAPIOrigins []string
	publicFormOrigins       []string
	// recaptcha verifies public form tokens; nil refuses submissions while reCAPTCHA is on.
	recaptcha               *recaptcha.Verifier
	publicDiscussionOrigins []string
	llmsPaths               []string
	// moduleConfig reports which built-in modules have their serve settings.
	moduleConfig   moduleServerConfig
	adminBundle    *admin.Bundle
	metadata       metadata.Hooks
	pages          pages.Hooks
	postmarkEvents http.Handler
	watchTheme     bool
	themeSource    string
	gate           siteGate
	gatePeer       func(*http.Request) string
	// ipAccess enforces the site's own IP lists; clientAddr resolves the client behind trusted proxies.
	ipAccess *ipaccess.Guard
	// securityEvents records refused requests; nil records none.
	securityEvents                                                        *ipaccess.Recorder
	clientAddr                                                            func(*http.Request) netip.Addr
	trustedProxies                                                        httpserver.TrustedProxies
	proxyConfig                                                           *httpserver.DynamicProxyConfig
	operationalEnvDefaults                                                storage.OperationalSettings
	geoIP                                                                 *geoip.Database
	geoIPUpdater                                                          *geoip.Updater
	geoIPLicenseKeyFile                                                   string
	geoIPLicenseKeyWritable                                               bool
	consentRegionResolver                                                 func(*http.Request) (consent.Location, error)
	hybridSearch                                                          *semantic.Search
	searchFallbackLocale                                                  string
	contentFallbackLocale                                                 string
	newsPublicationName                                                   string
	maintenanceMode             bool
	maintenanceMessage          string
	publicContentSecurityPolicy string
	remoteMCPFile                                                         string
	remoteMCPLoopback                                                     bool
	public, admin, preview, themeDir, themesDir, privateFiles, cacheEpoch string
	downloadMirror                                                        *downloads.S3Mirror
	traceEvery                                                            uint64
	traceCapacity                                                         int
	traceRetention                                                        time.Duration
	logs                                                                  *diagnostics.LogStore
	jobPool                                                               *jobs.Pool
	environment                                                           string
	onCacheController                                                     func(httpserver.CacheController)
	onRemoteMCP                                                           func(*remotemcp.Server)
	onOperationalApplier                                                  func(func(storage.OperationalSettings))
	onLimitsApplier                                                       func(func(storage.LimitsSettings))
	onProviderAnalytics                                                   func(*provideranalytics.Service)
	notFoundRecorder                                                      *httpserver.NotFoundRecorder
	analytics                                                             *analytics.Recorder
	analyticsExclusions                                                   *analytics.ExclusionFilter
	downloadGrantKey                                                      []byte
	backupDir                                                             string
	backupAllowDownload                                                   bool
	dbEngine                                                              storage.Engine
	dbDSN                                                                 string
	importDir                                                             string
	wordpressFeedSource, wordpressFeedBase                                string
	wordpressEventFeedSource, wordpressEventFeedBase                      string
	aiModel, aiOrigin                                                     string
	aiKeyFile                                                             string
	imageGeneration                                                       *imagegen.Service
	recoveryKey                                                           *mail.RecoveryKey
	recoveryFrom                                                          string
	mailFrom                                                              string
	mailSecretsDir                                                        string
	authenticatorKeyFile                                                  string
	oidcFile                                                              string
}

func newSiteHandler(ctx context.Context, siteID, hostID uuid.UUID, store *storage.Store, registry *extension.Registry, c siteConfig) (http.Handler, error) {
	if err := httpserver.ValidateAgentDiscovery(c.llmsPaths); err != nil {
		return nil, err
	}
	videoOrigins, originErr := httpserver.ContentAPIOrigins(c.publicContentAPIOrigins)
	if originErr != nil {
		return nil, originErr
	}
	if !c.publicVideoCORS {
		videoOrigins = nil
	}

	if err := forms.ValidateOrigins(c.publicFormOrigins); err != nil {
		return nil, err
	}
	if _, err := httpserver.NewVisitorCommandOrigins("public-discussion-origin", c.publicDiscussionOrigins); err != nil {
		return nil, err
	}
	var assistant httpapi.TextAssistant
	if c.aiModel != "" || c.aiOrigin != "" {
		if c.admin == "" || c.aiModel == "" {
			return nil, errors.New("AI suggestions require admin-origin and ai-text-model")
		}
		origin := c.aiOrigin
		if origin == "" {
			origin = "http://127.0.0.1:11434"
		}
		provider, err := editorialai.NewOllama(origin, c.aiModel)
		if err != nil {
			return nil, fmt.Errorf("configure editorial assistant: %w", err)
		}
		key, err := aiorigin.ReadKey(c.aiKeyFile)
		if err != nil {
			return nil, fmt.Errorf("configure editorial assistant: %w", err)
		}
		provider.Authorize(key)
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
	useThemeModules(store, repo)
	if err := validateDevelopmentTheme(c.themeDir, c.themeSource, c.watchTheme); err != nil {
		return nil, err
	}
	developmentMode := c.themeDir != "" || c.themeSource != ""
	var development *themes.Development
	var base *rendering.Renderer
	if c.themeSource != "" {
		development, err = repo.NewDevelopment(c.themeSource)
		if err == nil {
			base = development.Renderer()
		}
	} else {
		base, err = rendering.Load(c.themeDir)
	}
	if err != nil {
		return nil, fmt.Errorf("load theme: %w", err)
	}
	blocks := modules.NewBlockPresenter(registry, store, siteID, hostID)
	var traces *diagnostics.Store
	currentTheme := func(context.Context) (*rendering.Renderer, error) { return base, nil }
	if c.watchTheme {
		watch := newLocalThemeWatch(c.themeDir, base)
		if development != nil {
			watch.load = development.Reload
		}
		currentTheme = watch.theme
	}
	selected := &activeTheme{store: store, site: siteID, repo: repo, fallback: base}
	passwordTheme := selected.renderReference
	if developmentMode {
		passwordTheme = func(ctx context.Context, _ *storage.ThemeReference) (*rendering.Renderer, error) {
			return currentTheme(ctx)
		}
	}
	if c.admin != "" {
		traces = diagnostics.NewStore(c.traceCapacity, c.traceRetention)
	}
	liveOpts := httpserver.NewLiveOptions(httpserver.LiveOptionsSnapshot{
		SearchFallbackLocale:  c.searchFallbackLocale,
		ContentFallbackLocale: c.contentFallbackLocale,
		NewsPublicationName:   c.newsPublicationName,
		TraceEvery:            c.traceEvery,
		MaintenanceMode:             c.maintenanceMode,
		MaintenanceMessage:          c.maintenanceMessage,
		PublicContentSecurityPolicy: c.publicContentSecurityPolicy,
	})
	pageOptions := httpserver.PublicPageOptions{Measurement: true, TraceStore: traces, TraceEvery: c.traceEvery,
		Metadata:              c.metadata,
		SearchFallbackLocale:  c.searchFallbackLocale,
		ContentFallbackLocale: c.contentFallbackLocale,
		NewsPublicationName:   c.newsPublicationName,
		LiveOptions:           liveOpts,
		WordPressFeedSource:   c.wordpressFeedSource, WordPressFeedBase: c.wordpressFeedBase,
		WordPressEventFeedSource: c.wordpressEventFeedSource, WordPressEventFeedBase: c.wordpressEventFeedBase,
		OmitArticleImages: c.privateFiles == "", NotFoundRecorder: c.notFoundRecorder, Analytics: c.analytics}
	if c.hybridSearch != nil {
		pageOptions.HybridSearch = c.hybridSearch
	}
	var protectedImage func(http.ResponseWriter, *http.Request, storage.FeaturedRendition)
	if c.privateFiles != "" {
		protectedImage = func(w http.ResponseWriter, r *http.Request, rendition storage.FeaturedRendition) {
			downloads.ServePrivateFeaturedRendition(w, r, c.privateFiles, rendition)
		}
	}
	ownCode := siteCode{store: store, siteID: siteID}
	printer := &httpserver.PagePrinter{Hooks: c.pages, ContentVersion: ownCode.ContentVersion, Address: ownCode.address(publicOrigin)}
	pageOptions.Pages = printer
	var sharedCache *httpserver.SharedHTMLCache
	if !developmentMode {
		currentTheme = selected.current
		if _, err := currentTheme(ctx); err != nil {
			return nil, fmt.Errorf("load active theme: %w", err)
		}
		sharedCache, err = httpserver.NewSharedHTMLCache(c.publicCache)
		if err != nil {
			return nil, err
		}
	}
	assets := repo.AssetHandler()
	if development != nil {
		assets = development
	}
	publicForms, err := forms.NewProtectedHandler(siteID, c.public, store, forms.Recaptcha{Settings: store, Verifier: c.recaptcha}, c.publicFormOrigins...)
	if err != nil {
		return nil, err
	}
	var files http.Handler
	// Reserve all article-media paths even on nodes without the private store.
	unavailableImage := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		http.NotFound(w, r)
	})
	var featured, inline, gallery, video, siteImages http.Handler = unavailableImage, unavailableImage, unavailableImage, unavailableImage, unavailableImage
	if c.privateFiles != "" {
		files, err = downloads.NewHandlerWithOptions(siteID, c.public, store, c.privateFiles, downloads.HandlerOptions{HostID: hostID, Mirror: c.downloadMirror, LinkKey: c.downloadGrantKey})
		if err != nil {
			return nil, err
		}
		featured = downloads.FeaturedHandler(siteID, hostID, store, c.privateFiles)
		inline = downloads.InlineHandler(siteID, hostID, store, c.privateFiles)
		gallery = downloads.GalleryHandler(siteID, hostID, store, c.privateFiles)
		video = downloads.VideoHandler(siteID, hostID, store, c.privateFiles, videoOrigins)
		siteImages = downloads.SiteImageHandler(siteID, store, c.privateFiles)
	}
	resolveRegion := c.consentRegionResolver
	if resolveRegion == nil {
		resolveRegion, err = newConsentRegionResolver(nil)
		if err != nil {
			return nil, err
		}
	}
	consentPublic, err := consentHandler(siteID, hostID, publicOrigin, store, passwordTheme, resolveRegion)
	if err != nil {
		return nil, err
	}
	measurementPublic := measurementHandler(siteID, hostID, publicOrigin, store)
	var announcementCountry func(*http.Request) string
	if c.geoIP != nil {
		announcementCountry = func(r *http.Request) string {
			return c.geoIP.Lookup(httpserver.ClientIP(r), "en").CountryCode
		}
	}
	announcements := httpserver.AnnouncementHandlerWithCountry(siteID, store, announcementCountry)
	events := announcementEvents(siteID, publicOrigin.Scheme+"://"+publicOrigin.Host, store, resolveRegion)
	postmarkHooks := http.NewServeMux()
	if c.postmarkEvents != nil {
		postmarkHooks.Handle("POST /hooks/postmark/{generation}", c.postmarkEvents)
	}
	var cacheCtrl httpserver.CacheController
	buildHostPublic := func(targetHostID uuid.UUID) (http.Handler, error) {
		hostTheme := currentTheme
		if !developmentMode {
			hostTheme = func(ctx context.Context) (*rendering.Renderer, error) {
				return selected.currentForHost(ctx, targetHostID)
			}
		}
		hostBlocks := modules.NewBlockPresenter(registry, store, siteID, targetHostID)
		opts := pageOptions
		opts.ModuleBlocks = hostBlocks
		opts.PasswordAccess = httpserver.NewArticlePasswordAccess(siteID, targetHostID, *publicOrigin, store,
			httpserver.NewPasswordArticleRenderer(store, passwordTheme, hostBlocks, protectedImage, printer))
		var hostPages http.Handler
		if developmentMode {
			hostPages, err = httpserver.NewPublicWithThemes(siteID, targetHostID, c.public, store, hostTheme, opts)
		} else {
			cache := c.publicCache
			cache.PublicPageOptions, cache.Epoch, cache.CurrentTheme, cache.SharedCache = opts, c.cacheEpoch, hostTheme, sharedCache
			hostPages, err = httpserver.NewCachedPublic(siteID, targetHostID, c.public, store, selected.renderReference, cache)
		}
		if err != nil {
			return nil, err
		}
		if targetHostID == hostID {
			if cc, ok := hostPages.(httpserver.CacheController); ok {
				cacheCtrl = cc
				if c.onCacheController != nil {
					c.onCacheController(cc)
				}
			}
		}
		terms, err := httpserver.NewTaxonomyWithThemes(siteID, targetHostID, c.public, store, hostTheme, c.analytics)
		if err != nil {
			return nil, err
		}
		discussion, err := httpserver.NewDiscussionWithThemes(siteID, targetHostID, c.public, store, hostTheme, c.publicDiscussionOrigins...)
		if err != nil {
			return nil, err
		}
		var publicContent, agentDiscovery http.Handler
		{
			api, err := httpserver.NewContentAPI(siteID, targetHostID, c.public, store, c.privateFiles != "", c.cacheEpoch, c.publicContentAPIOrigins...)
			if err != nil {
				return nil, err
			}
			api.SetCollectionThemes(func(ctx context.Context, ref *storage.ThemeReference) (*rendering.Renderer, error) {
				if developmentMode {
					return currentTheme(ctx)
				}
				return selected.renderReference(ctx, ref)
			})
			api.SetNavigationLocations(func(ctx context.Context, ref *storage.ThemeReference, location string) (bool, string, error) {
				var renderer *rendering.Renderer
				var err error
				if developmentMode {
					renderer, err = currentTheme(ctx)
				} else {
					renderer, err = selected.renderReference(ctx, ref)
				}
				if err != nil {
					return false, "", err
				}
				locations := renderer.NavigationLocations()
				for _, key := range locations {
					if key == location {
						return true, fmt.Sprintf("%q", locations), nil
					}
				}
				return false, "", nil
			})
			if c.hybridSearch != nil {
				api.SetPublicSearchHybrid(c.hybridSearch)
			}
			publicContent = api
			agentDiscovery, err = api.AgentDiscovery(c.llmsPaths)
			if err != nil {
				return nil, err
			}
		}
		hostHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path := r.URL.EscapedPath()
			modules := builtinmodules.FromContext(r.Context())
			if strings.HasPrefix(path, httpserver.DiscussionPrefix) {
				if !modules.On(builtinmodules.Discussion) {
					publicModuleDisabled(w, builtinmodules.Discussion)
					return
				}
				discussion.ServeHTTP(w, r)
				return
			}
			if strings.HasPrefix(path, httpserver.AnnouncementsPrefix) {
				if !modules.On(builtinmodules.Announcements) {
					publicModuleDisabled(w, builtinmodules.Announcements)
				} else if path == httpserver.AnnouncementsPrefix+"event" {
					events(w, r)
				} else {
					announcements.ServeHTTP(w, r)
				}
				return
			}
			if strings.HasPrefix(path, consentPrefix) || strings.HasPrefix(path, measurementPrefix) {
				if !modules.On(builtinmodules.Consent) {
					publicModuleDisabled(w, builtinmodules.Consent)
				} else if strings.HasPrefix(path, consentPrefix) {
					consentPublic.ServeHTTP(w, r)
				} else {
					measurementPublic.ServeHTTP(w, r)
				}
				return
			}
			if strings.HasPrefix(path, "/hooks/postmark/") {
				postmarkHooks.ServeHTTP(w, r)
				return
			}
			if path == httpserver.AgentDiscoveryPath || path == httpserver.ContentAPIPath || strings.HasPrefix(path, httpserver.ContentAPIPath+"/") {
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("X-Robots-Tag", "noindex")
				switch {
				// The site's own code reads its content without opening it to visitors.
				case !modules.On(builtinmodules.HeadlessAPI) && !pages.IsRaw(r.Context()):
					publicModuleDisabled(w, builtinmodules.HeadlessAPI)
				case path == httpserver.AgentDiscoveryPath:
					agentDiscovery.ServeHTTP(w, r)
				default:
					publicContent.ServeHTTP(w, r)
				}
				return
			}
			// WordPress comment feed addresses belong to the import module's
			// WordPress compatibility and lead to the discussion feed.
			if modules.On(builtinmodules.Import) && modules.On(builtinmodules.Discussion) && wordpressCommentFeedAlias(r.URL) {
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
			case strings.HasPrefix(path, content.VideoPrefix):
				video.ServeHTTP(w, r)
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
				if !modules.On(builtinmodules.Forms) {
					publicModuleDisabled(w, builtinmodules.Forms)
					return
				}
				publicForms.ServeHTTP(w, r)
				return
			}
			if strings.HasPrefix(r.URL.EscapedPath(), downloads.PathPrefix) && (files != nil || !modules.On(builtinmodules.Downloads)) {
				if !modules.On(builtinmodules.Downloads) {
					publicModuleDisabled(w, builtinmodules.Downloads)
					return
				}
				files.ServeHTTP(w, r)
				return
			}
			if strings.HasPrefix(r.URL.EscapedPath(), themes.AssetPrefix) {
				assets.ServeHTTP(w, r)
				return
			}
			hostPages.ServeHTTP(w, r)
		})
		return liveOpts.TraceArchives(siteID, traces, hostHandler), nil
	}
	mainPublic, err := buildHostPublic(hostID)
	if err != nil {
		return nil, err
	}
	var pagesWithTraces http.Handler = mainPublic
	// Only route sub-gardens when this process serves the main garden (not a separate --host-id host).
	separateHost := false
	if g, gErr := store.Garden(ctx, siteID, hostID); gErr == nil && g.State == storage.GardenStateSeparate {
		separateHost = true
	}
	if !separateHost {
		gardenRouter, err := httpserver.NewGardenRouter(siteID, hostID, c.public, store, buildHostPublic)
		if err != nil {
			return nil, err
		}
		gardenRouter.SetMainHandler(mainPublic)
		pagesWithTraces = gardenRouter
	}
	pagesWithTraces, err = ownCode.wrap(ctx, c.pages, pagesWithTraces)
	if err != nil {
		return nil, err
	}
	qualityPublic := httpserver.AtOrigin(publicOrigin, httpserver.PublicSecurityHeadersMiddleware(liveOpts, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Every public request carries the module state its renderers read
		// (.Modules.<id>, consent slots).
		modules := store.Modules(r.Context())
		ctx := builtinmodules.NewContext(r.Context(), modules)
		if c.analyticsExclusions != nil && c.analyticsExclusions.ExcludedIP(c.clientAddress(r)) {
			ctx = analytics.WithExcludedIP(ctx, true)
		}
		r = r.WithContext(ctx)
		pagesWithTraces.ServeHTTP(w, r)
	})), http.NotFoundHandler())
	addresses := protectPublicAddresses(c.ipAccess, publicOrigin.Host, qualityPublic, c.clientAddress)
	publicSite := gateWhileOn(store, c.gate, protectPublicGate(c.gate, siteID.String(), publicOrigin.Host, addresses, c.gatePeer), addresses)
	var backupJobs *backupjob.Runner
	applyOperational := func(saved storage.OperationalSettings) {
		if c.proxyConfig != nil {
			var lines []string
			for line := range strings.FieldsFuncSeq(saved.TrustedProxies, func(r rune) bool { return r == '\n' || r == '\r' || r == ',' }) {
				if v := strings.TrimSpace(line); v != "" {
					lines = append(lines, v)
				}
			}
			if p, err := httpserver.ParseTrustedProxies(lines); err == nil {
				if h, err := httpserver.ParseClientIPHeader(saved.ClientIPHeader); err == nil {
					c.proxyConfig.Update(p, h)
				}
			}
		}
		liveOpts.Update(httpserver.LiveOptionsSnapshot{
			SearchFallbackLocale:  saved.SearchFallbackLocale,
			ContentFallbackLocale: saved.ContentFallbackLocale,
			NewsPublicationName:   saved.NewsPublicationName,
			TraceEvery:            uint64(max(0, saved.TraceEvery)),
			MaintenanceMode:             saved.MaintenanceMode,
			MaintenanceMessage:          saved.MaintenanceMessage,
			PublicContentSecurityPolicy: saved.PublicContentSecurityPolicy,
		})
		if traces != nil {
			traces.SetRetention(time.Duration(max(1, saved.TraceRetentionMinutes)) * time.Minute)
		}
		if backupJobs != nil {
			backupJobs.SetAllowDownload(saved.BackupAllowDownload)
		}
	}
	if c.onOperationalApplier != nil {
		c.onOperationalApplier(applyOperational)
	}
	var remote *remotemcp.Server
	applyLimits := func(saved storage.LimitsSettings) {
		store.SetLimits(saved)
		sharedCache.SetLimits(saved.HTMLCacheMaxEntries, saved.HTMLCacheMaxBytes(), saved.HTMLCacheMaxEntryBytes())
		downloads.ConfigurePublicImageVariants(saved.ImageVariantCacheEntries, saved.ImageVariantCacheBytes(), saved.ImageQuality)
		if remote != nil {
			remote.SetLimits(saved)
		}
		if c.imageGeneration != nil {
			c.imageGeneration.SetDailyLimit(saved.AIImageDailyLimit)
		}
	}
	if c.onLimitsApplier != nil {
		c.onLimitsApplier(applyLimits)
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
		// Enforce persisted maintenance mode and panic/5xx recovery on public-only instances too.
		publicOnly := httpserver.CompressMiddleware(httpserver.MaintenanceMiddleware(liveOpts, siteID, nil, publicSite))
		return httpserver.RecoverAndLog(c.logs, publicOnly), nil
	}
	adminOrigin, err := httpserver.ParseOrigin(c.admin)
	if err != nil {
		return nil, fmt.Errorf("admin-origin: %w", err)
	}
	if !origin.Compatible(publicOrigin, adminOrigin) {
		return nil, errors.New("admin must share the exact public origin or use a different hostname")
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
	var previews *preview.Service
	var previewOrigin *url.URL
	var draftHandler http.Handler
	if c.preview != "" {
		if developmentMode {
			return nil, errors.New("draft previews require the built-in theme or an installed theme release")
		}
		previewOrigin, err = httpserver.ParseOrigin(c.preview)
		if err != nil {
			return nil, fmt.Errorf("preview-origin: %w", err)
		}
		previews, err = preview.New(siteID, hostID, previewOrigin, adminOrigin, publicOrigin, store, repo, c.privateFiles, blocks)
		if err != nil {
			return nil, err
		}
		previews.Printer = printer
		draftHandler = previews.Handler()
	}
	// A fixed development theme bypasses managed selection in public rendering.
	// Only advertise changes that can affect the site served by this process.
	managedThemes := repo
	if developmentMode {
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
	if c.remoteMCPFile != "" {
		resolver := remotemcp.NewClientResolver(store, siteID)
		protocol, err := loadRemoteMCPFile(c.remoteMCPFile, c.remoteMCPLoopback, resolver.Resolve)
		if err != nil {
			return nil, err
		}
		authMeta, resourceMeta := protocol.Metadata()
		if authMeta.Issuer != adminOrigin.String()+"/oauth" || resourceMeta.Resource != adminOrigin.String()+"/mcp" {
			return nil, errors.New("remote MCP issuer and resource must match the configured admin origin")
		}
		state, err := store.ReadRemoteMCPConfig(ctx, siteID)
		if err != nil {
			return nil, err
		}
		if !state.Enabled || state.Fingerprint != protocol.Fingerprint() {
			if epoch, rErr := store.RuntimeEpoch(ctx); rErr == nil && epoch != uuid.Nil && !state.Enabled {
				return nil, errors.New("remote MCP and connected agents were disabled by database restore; re-enable Remote MCP explicitly with 'pressprout remote-mcp configure' before starting with --remote-mcp-config")
			}
			return nil, errors.New("remote MCP configuration must be explicitly activated and match this process")
		}
		remote, err = remotemcp.New(store, siteID, protocol, state.Generation, adminOrigin.String(), hostID)
		if err != nil {
			return nil, err
		}
		remote.Clients, remote.PrivateFilesDir, remote.ImageGeneration = resolver, c.privateFiles, c.imageGeneration
	} else {
		// Zero-config Remote MCP: automatically derive issuer/resource from admin-origin
		// so enabling Settings › Modules › Agents works immediately without a separate JSON file.
		resolver := remotemcp.NewClientResolver(store, siteID)
		if protocol, pErr := defaultRemoteMCPProtocol(adminOrigin, resolver.Resolve); pErr == nil {
			state, sErr := store.ReadRemoteMCPConfig(ctx, siteID)
			if sErr == nil && state.Generation == 0 {
				if configured, cErr := store.ConfigureRemoteMCP(ctx, siteID, 0, true, protocol.Fingerprint()); cErr == nil {
					state = configured
				} else if refreshed, rErr := store.ReadRemoteMCPConfig(ctx, siteID); rErr == nil {
					state = refreshed
				}
			}
			if sErr == nil && state.Enabled && state.Fingerprint == protocol.Fingerprint() {
				if rm, nErr := remotemcp.New(store, siteID, protocol, state.Generation, adminOrigin.String(), hostID); nErr == nil {
					rm.Clients, rm.PrivateFilesDir, rm.ImageGeneration = resolver, c.privateFiles, c.imageGeneration
					remote = rm
				}
			} else if sErr == nil && !state.Enabled {
				if epoch, rErr := store.RuntimeEpoch(ctx); rErr == nil && epoch != uuid.Nil {
					msg := "Remote MCP and previously connected agents are disabled after database restore; re-enable Remote MCP explicitly and reconnect agents when ready."
					fmt.Fprintln(os.Stderr, "pressprout warning:", msg)
					if c.logs != nil {
						c.logs.Record(diagnostics.LogEntry{Level: "warn", Source: "remote_mcp", Message: msg})
					}
				}
			}
		}
	}
	if remote != nil {
		remote.Traces, remote.Logs, remote.Cache, remote.JobPool = traces, c.logs, cacheCtrl, c.jobPool
		remote.MailFrom, remote.DownloadMirror = c.mailFrom, c.downloadMirror
		remote.Themes, remote.PublicOrigin, remote.PublicHandler, remote.Modules = managedThemes, publicOrigin, qualityPublic, registry
		remote.AnalyticsExclusions = c.analyticsExclusions
		if c.onRemoteMCP != nil {
			c.onRemoteMCP(remote)
		}
		if previews != nil {
			remote.Previews = previews
		}
		remote.Layouts = func(ctx context.Context) ([]rendering.Layout, error) {
			theme, err := currentTheme(ctx)
			if err != nil {
				return nil, err
			}
			if theme == nil {
				return nil, nil
			}
			return theme.Layouts(), nil
		}
	}
	if c.backupDir != "" {
		backupJobs = backupjob.New(backupjob.Config{
			SiteID: siteID, Engine: c.dbEngine, DSN: c.dbDSN, BackupDir: c.backupDir,
			AllowDownload: c.backupAllowDownload,
			Create: func(ctx context.Context, output string) error {
				return createSiteBackup(ctx, store, registry, siteID, c.dbEngine, c.dbDSN, output, c.privateFiles, c.themesDir)
			},
		})
	}
	if remote != nil {
		remote.BackupJobs = backupJobs
	}
	api, err := httpapi.New(httpapi.Config{CrawlerReadiness: &httpapi.CrawlerReadinessConfig{SelectedPaths: c.llmsPaths}, ModuleConfigured: c.moduleConfig.configured, SiteID: siteID, HostID: hostID, Store: store, AdminOrigin: adminOrigin, PublicOrigin: publicOrigin, Previews: previews, Traces: traces, Logs: c.logs, JobPool: c.jobPool, Cache: cacheCtrl, Environment: c.environment, LiveOptions: liveOpts, Themes: managedThemes,
		Modules: modules.NewService(registry, store), PrivateFilesDir: c.privateFiles, CurrentTheme: currentTheme,
		DownloadGrantKey: c.downloadGrantKey, BackupDir: c.backupDir, BackupJobs: backupJobs, PublicHandler: qualityPublic,
		TextAssistant: assistant, ImageGeneration: c.imageGeneration, RemoteMCP: remote, Search: c.hybridSearch,
		AuthenticatorKey: key, RecoveryKey: c.recoveryKey, RecoveryFrom: c.recoveryFrom, MailFrom: c.mailFrom, MailSecretsDir: c.mailSecretsDir, Federation: sharedLogin, SecurityAdmin: gateAdmin(c.gate, siteID.String()),
		IPAccess: c.ipAccess, TrustedProxies: c.trustedProxies, ProxyConfig: c.proxyConfig, OperationalEnvDefaults: c.operationalEnvDefaults, OnOperationalSettingsChanged: applyOperational, OnLimitsSettingsChanged: applyLimits, GeoIP: c.geoIP, GeoIPUpdater: c.geoIPUpdater, GeoIPLicenseKeyFile: c.geoIPLicenseKeyFile, GeoIPLicenseKeyWritable: c.geoIPLicenseKeyWritable, RecaptchaSecretConfigured: c.recaptcha.Configured(), ImportJobs: imports, SecurityEvents: c.securityEventSink(), AnalyticsExclusions: c.analyticsExclusions})
	if err != nil {
		return nil, err
	}
	if c.onProviderAnalytics != nil {
		c.onProviderAnalytics(api.ProviderAnalytics())
	}
	mux := http.NewServeMux()
	if remote != nil {
		// Remote MCP and its OAuth endpoints are the agents module.
		agents := func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !store.ModuleOn(r.Context(), builtinmodules.Agents) {
					publicModuleDisabled(w, builtinmodules.Agents)
					return
				}
				next.ServeHTTP(w, r)
			})
		}
		mux.Handle("/mcp", agents(remote.Handler()))
		mux.Handle("/oauth/authorize", agents(remote.AuthorizationHandler()))
		mux.Handle("/oauth/token", agents(remote.TokenHandler()))
		mux.Handle("/oauth/register", agents(remote.RegistrationHandler()))
		mux.Handle("/.well-known/oauth-protected-resource/mcp", agents(remote.ResourceMetadataHandler()))
		mux.Handle("/.well-known/oauth-authorization-server/oauth", agents(remote.AuthorizationMetadataHandler()))
	}
	mux.Handle("/admin/", httpserver.CompressMiddleware(admin.HandlerWithBundle(c.adminBundle)))
	mux.Handle("/api/v1/", api)
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/admin/", http.StatusSeeOther) })
	editor := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; media-src 'self' blob:; font-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		if c.gate != nil {
			w.Header().Set("Content-Security-Policy", w.Header().Get("Content-Security-Policy")+"; frame-src 'self'")
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("CDN-Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")
		mux.ServeHTTP(w, r)
	})
	// Gate inspects first; the site's own lists refuse what it lets through.
	authentication := protectAuthenticationAddresses(c.ipAccess, editor, c.clientAddress)
	desk := gateWhileOn(store, c.gate, protectGateAuthentication(c.gate, siteID.String(), authentication, c.gatePeer), authentication)
	if remote != nil && *adminOrigin == *publicOrigin {
		publicSite = mountPaths(desk, publicSite, "/mcp/", "/oauth/", "/.well-known/oauth-protected-resource/mcp/", "/.well-known/oauth-authorization-server/oauth/")
	}
	barIdentity := access.NewWithAuthenticator(store, key)
	publicSite = httpserver.MaintenanceMiddleware(liveOpts, siteID, barIdentity, publicSite)
	if c.watchTheme {
		watchDir := c.themeDir
		if watchDir == "" {
			watchDir = c.themeSource
		}
		publicSite = httpserver.DevReloadMiddleware(watchDir, publicSite)
	}
	publicSite = httpserver.AdminBarMiddleware(httpserver.AdminBarConfig{
		SiteID:      siteID,
		HostID:      hostID,
		Store:       store,
		Identity:    barIdentity,
		AdminOrigin: adminOrigin,
		Traces:      traces,
		Logs:        c.logs,
		Environment: c.environment,
	}, publicSite)
	publicSite = httpserver.CompressMiddleware(publicSite)
	return httpserver.RecoverAndLog(c.logs, siteRoutes(publicOrigin, adminOrigin, previewOrigin, publicSite, desk, draftHandler)), nil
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

// Dispatch shared origins by path before public access rules, analytics and caches.
// Dedicated origins continue to own their entire namespace, including the desk's root redirect.
func siteRoutes(publicOrigin, adminOrigin, previewOrigin *url.URL, public, desk, drafts http.Handler) http.Handler {
	otherwise := http.NotFoundHandler()
	if previewOrigin != nil {
		switch *previewOrigin {
		case *publicOrigin:
			public = mountPaths(drafts, public, preview.PathPrefix)
		case *adminOrigin:
			desk = mountPaths(drafts, desk, preview.PathPrefix, themes.AssetPrefix)
		default:
			otherwise = httpserver.AtOrigin(previewOrigin, drafts, otherwise)
		}
	}
	if *adminOrigin == *publicOrigin {
		public = mountPaths(desk, public, "/admin/", "/api/v1/")
	} else {
		otherwise = httpserver.AtOrigin(adminOrigin, desk, otherwise)
	}
	return httpserver.AtOrigin(publicOrigin, public, otherwise)
}

func mountPaths(handler, next http.Handler, prefixes ...string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.EscapedPath()
		for _, prefix := range prefixes {
			if strings.HasPrefix(path, prefix) || path == strings.TrimSuffix(prefix, "/") {
				handler.ServeHTTP(w, r)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
