// Package httpapi exposes the site-scoped, authenticated editorial API.
package httpapi

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"math"
	"mime"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/RCooLeR/kit/jsonhttp"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/analytics"
	"github.com/RCooLeR/Pressprout/internal/backupjob"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/geoip"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/imagegen"
	"github.com/RCooLeR/Pressprout/internal/importjob"
	"github.com/RCooLeR/Pressprout/internal/ipaccess"
	"github.com/RCooLeR/Pressprout/internal/jobs"
	"github.com/RCooLeR/Pressprout/internal/mail"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/presence"
	"github.com/RCooLeR/Pressprout/internal/preview"
	"github.com/RCooLeR/Pressprout/internal/provideranalytics"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/semantic"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

//go:embed openapi.json
var openAPI []byte

// The route contract test observes registrations on the same ServeMux that
// dispatches requests, including routes enabled only by configuration.
type editorialMux interface {
	http.Handler
	Handler(*http.Request) (http.Handler, string)
	HandleFunc(string, func(http.ResponseWriter, *http.Request))
}

type API struct {
	personalKeys                 *personalKeyRequests
	presence                     *presence.Hub
	crawlerReadinessInfo         crawlerReadinessResponse
	securityAdmin                http.Handler
	ipAccess                     *ipaccess.Guard
	siteID, hostID               uuid.UUID
	store                        *storage.Store
	identity                     *access.Service
	origin                       *url.URL
	publicOrigin                 *url.URL
	cookie                       string
	preview                      *preview.Service
	traces                       *diagnostics.Store
	logs                         *diagnostics.LogStore
	jobPool                      *jobs.Pool
	cache                        httpserver.CacheController
	environment                  string
	traceEvery                   uint64
	liveOptions                  *httpserver.LiveOptions
	publicationRequests          atomic.Uint64
	assistantRequests            atomic.Uint64
	moduleActionRequests         atomic.Uint64
	notFoundExport               atomic.Bool
	analyticsExport              atomic.Bool
	downloadLogExport            atomic.Bool
	auditExport                  atomic.Bool
	formSubmissionExport         atomic.Bool
	downloadGrantKey             []byte
	importRunning                atomic.Bool
	backupDir                    string
	backupJobs                   *backupjob.Runner
	importJobs                   *importjob.Runner
	modules                      *modules.Service
	privateFilesDir              string
	imageGeneration              *imagegen.Service
	providerAnalytics            *provideranalytics.Service
	analyticsExclusions          *analytics.ExclusionFilter
	currentTheme                 func(context.Context) (*rendering.Renderer, error)
	themes                       *themes.Repository
	publicHandler                http.Handler
	textAssistant                TextAssistant
	draftComposer                draftComposer
	blockProposer                blockProposer
	mediaRecommender             mediaRecommender
	assistantSlots               chan struct{}
	remoteMCP                    *remotemcp.Server
	moduleConfigured             func(string) bool
	search                       *semantic.Search
	recoveryKey                  *mail.RecoveryKey
	recoveryFrom                 string
	mailFrom                     string
	mailSecretsDir               string
	federation                   FederatedProvider
	securityEvents               SecurityEventSink
	trustedProxies               httpserver.TrustedProxies
	proxyConfig                  *httpserver.DynamicProxyConfig
	operationalEnvDefaults       storage.OperationalSettings
	onOperationalSettingsChanged func(storage.OperationalSettings)
	onLimitsSettingsChanged      func(storage.LimitsSettings)
	geoIP                        *geoip.Database
	geoIPUpdater                 *geoip.Updater
	geoIPLicenseKeyFile          string
	geoIPLicenseKeyWritable      bool
	mux                          editorialMux

	// recaptchaSecretConfigured is shown in the Desk; the secret stays with the forms handler.
	recaptchaSecretConfigured bool
}

type Config struct {
	// CrawlerReadiness supplies runtime facts; nil means not reported.
	CrawlerReadiness *CrawlerReadinessConfig
	AuthenticatorKey *access.AuthenticatorKey
	// SecurityAdmin is a site-scoped handler protected by editorial session, operator and origin checks.
	SecurityAdmin             http.Handler
	SiteID, HostID            uuid.UUID
	Store                     *storage.Store
	AdminOrigin, PublicOrigin *url.URL
	Previews                  *preview.Service
	Traces                    *diagnostics.Store
	Logs                      *diagnostics.LogStore
	JobPool                   *jobs.Pool
	Cache                     httpserver.CacheController
	Environment               string
	TraceEvery                uint64
	LiveOptions               *httpserver.LiveOptions
	Modules                   *modules.Service
	PrivateFilesDir           string
	ImageGeneration           *imagegen.Service
	CurrentTheme              func(context.Context) (*rendering.Renderer, error)
	Themes                    *themes.Repository
	PublicHandler             http.Handler
	TextAssistant             TextAssistant
	RemoteMCP                 *remotemcp.Server
	// ModuleConfigured reports whether this process has the serve settings a
	// built-in module needs; nil reports every module configured.
	ModuleConfigured func(string) bool
	Search           *semantic.Search
	RecoveryKey      *mail.RecoveryKey
	RecoveryFrom     string
	Federation       FederatedProvider
	// BackupDir is the local folder whose backup bundles the desk lists.
	BackupDir string
	// BackupJobs runs async backups and bundle management inside BackupDir.
	BackupJobs *backupjob.Runner
	// IPAccess enforces the site's own IP lists; the security endpoints edit them
	// and allow-listed clients skip per-address sign-in limits. Nil disables both.
	IPAccess *ipaccess.Guard
	// TrustedProxies reports the server's configured proxy prefixes for security diagnostics.
	TrustedProxies httpserver.TrustedProxies
	// ProxyConfig, when non-nil, supplies live trusted proxy settings for diagnostics.
	ProxyConfig *httpserver.DynamicProxyConfig
	// OperationalEnvDefaults supplies initial env/CLI values shown before the first desk save.
	OperationalEnvDefaults storage.OperationalSettings
	// OnOperationalSettingsChanged applies saved operational settings live without restart.
	OnOperationalSettingsChanged func(storage.OperationalSettings)
	// OnLimitsSettingsChanged applies saved site limits live without restart.
	OnLimitsSettingsChanged func(storage.LimitsSettings)
	// GeoIP resolves local MaxMind City geolocation for security events and Gate traffic.
	GeoIP *geoip.Database
	// GeoIPUpdater refreshes the local MaxMind City database on schedule when configured.
	GeoIPUpdater *geoip.Updater
	// GeoIPLicenseKeyFile is the private file storing the MaxMind license key.
	GeoIPLicenseKeyFile string
	// GeoIPLicenseKeyWritable permits the desk to write or delete GeoIPLicenseKeyFile (0600).
	GeoIPLicenseKeyWritable bool
	// RecaptchaSecretConfigured reports that serve loaded a reCAPTCHA secret key file.
	RecaptchaSecretConfigured bool
	// MailFrom is the sender of desk test messages; empty disables them.
	MailFrom string
	// MailSecretsDir is an optional private directory where operators can write mail credential files from the desk.
	MailSecretsDir string
	// SecurityEvents records refused sign-in and recovery attempts; nil records none.
	SecurityEvents SecurityEventSink
	// AnalyticsExclusions holds deployment- and site-level IP prefixes excluded
	// from first-party statistics, 404 counts and optional vendor tags.
	AnalyticsExclusions *analytics.ExclusionFilter
	// ImportJobs is the background WordPress import worker; nil disables desk import jobs.
	ImportJobs *importjob.Runner

	// DownloadGrantKey is the private key material (32 to 256 bytes) grant tokens
	// derive from, as for the download grant command; empty disables issuing
	// grants from the desk.
	DownloadGrantKey []byte
}

func New(c Config) (*API, error) {
	return newAPI(c, http.NewServeMux())
}

func newAPI(c Config, mux editorialMux) (*API, error) {
	catalog, catalogErr := OperationCatalog()
	if catalogErr != nil {
		return nil, catalogErr
	}
	registrations := &operationMux{editorialMux: mux, catalog: catalog}
	mux = registrations
	siteID, hostID, store, origin, publicOrigin := c.SiteID, c.HostID, c.Store, c.AdminOrigin, c.PublicOrigin
	if siteID == uuid.Nil || hostID == uuid.Nil || store == nil || origin == nil || origin.Host == "" || publicOrigin == nil || publicOrigin.Host == "" {
		return nil, errors.New("admin requires a site, host, store and configured origin")
	}
	registrations.modules = store
	host := origin.Hostname()
	ip := net.ParseIP(host)
	if origin.Scheme != "https" && !(origin.Scheme == "http" && (host == "localhost" || strings.HasSuffix(host, ".localhost") || ip != nil && ip.IsLoopback())) {
		return nil, errors.New("admin origin requires HTTPS or a loopback development host")
	}
	composer, _ := c.TextAssistant.(draftComposer)
	inserter, _ := c.TextAssistant.(blockProposer)
	media, _ := c.TextAssistant.(mediaRecommender)
	api := &API{siteID: siteID, hostID: hostID, store: store, identity: access.NewWithAuthenticator(store, c.AuthenticatorKey), origin: origin.Clone(), publicOrigin: publicOrigin.Clone(),
		textAssistant: c.TextAssistant, draftComposer: composer, blockProposer: inserter, mediaRecommender: media, assistantSlots: make(chan struct{}, 2), imageGeneration: c.ImageGeneration,
		cookie: "__Host-pressprout", preview: c.Previews, traces: c.Traces, logs: c.Logs, jobPool: c.JobPool, cache: c.Cache, environment: c.Environment, traceEvery: c.TraceEvery, liveOptions: c.LiveOptions, backupDir: c.BackupDir, backupJobs: c.BackupJobs, modules: c.Modules, privateFilesDir: c.PrivateFilesDir, currentTheme: c.CurrentTheme, publicHandler: c.PublicHandler, mux: mux}
	var err error
	api.crawlerReadinessInfo, err = prepareCrawlerReadiness(c.CrawlerReadiness, publicOrigin)
	if err != nil {
		return nil, err
	}
	api.securityAdmin, api.ipAccess, api.trustedProxies, api.proxyConfig, api.geoIP = c.SecurityAdmin, c.IPAccess, c.TrustedProxies, c.ProxyConfig, c.GeoIP
	api.analyticsExclusions = c.AnalyticsExclusions
	api.operationalEnvDefaults, api.onOperationalSettingsChanged = c.OperationalEnvDefaults, c.OnOperationalSettingsChanged
	api.onLimitsSettingsChanged = c.OnLimitsSettingsChanged
	api.geoIPUpdater, api.geoIPLicenseKeyFile, api.geoIPLicenseKeyWritable = c.GeoIPUpdater, c.GeoIPLicenseKeyFile, c.GeoIPLicenseKeyWritable
	api.recaptchaSecretConfigured = c.RecaptchaSecretConfigured
	api.search = c.Search
	api.observeSecurityEvents(c.SecurityEvents)
	api.registerSecurity()
	api.registerGeoIP()
	api.registerOperationalSettings()
	api.registerLimitsSettings()
	api.mux.HandleFunc("GET /api/v1/site/announcements", api.auth(api.announcements))
	api.mux.HandleFunc("PUT /api/v1/site/announcements", api.auth(api.announcements))
	api.registerPermalinkSettings()
	api.registerGardens()
	api.importJobs = c.ImportJobs
	if len(c.DownloadGrantKey) > 0 {
		if len(c.DownloadGrantKey) < 32 || len(c.DownloadGrantKey) > 256 {
			return nil, errors.New("the download grant key holds 32 to 256 bytes")
		}
		api.downloadGrantKey = slices.Clone(c.DownloadGrantKey)
	}
	if c.SecurityAdmin != nil {
		api.mux.HandleFunc("GET /api/v1/security/aegrail-gate", api.auth(api.aegrailGate))
		api.mux.HandleFunc("POST /api/v1/security/aegrail-gate", api.auth(api.aegrailGate))
	}
	api.moduleConfigured = c.ModuleConfigured
	api.remoteMCP = c.RemoteMCP
	if api.remoteMCP != nil {
		api.remoteMCP.Search = c.Search
		report := api.crawlerReadinessInfo
		api.remoteMCP.CrawlerReadiness = &report
		api.registerRemoteMCP()
		api.registerAgents()
	}
	api.federation = c.Federation
	api.mux.HandleFunc("GET /api/v1/federation", api.federationStatus)
	api.mux.HandleFunc("POST /api/v1/federation/start", api.startFederation)
	api.mux.HandleFunc("GET /api/v1/federation/callback", api.finishFederation)
	api.themes = c.Themes
	if api.remoteMCP != nil {
		api.remoteMCP.Themes = c.Themes
		api.remoteMCP.CurrentTheme = c.CurrentTheme
	}
	api.registerFormSubmissions()
	api.registerOverview()
	api.registerBlockPatterns()
	api.registerEditing()
	api.registerModules()
	api.mux.HandleFunc("GET /api/v1/themes/releases", api.auth(api.themeReleases))
	api.mux.HandleFunc("GET /api/v1/themes/releases/{id}/{version}", api.auth(api.themeReleaseDetails))
	api.mux.HandleFunc("GET /api/v1/themes/releases/{id}/{version}/screenshot", api.auth(api.themeReleaseScreenshot))
	api.mux.HandleFunc("GET /api/v1/themes/selection/history", api.auth(api.themeActivationHistory))
	api.mux.HandleFunc("POST /api/v1/themes/customizations", api.auth(api.customizeTheme))
	api.mux.HandleFunc("GET /api/v1/themes/design", api.auth(api.readVisualDesign))
	api.mux.HandleFunc("POST /api/v1/themes/design", api.auth(api.saveVisualDesign))
	api.mux.HandleFunc("GET /api/v1/themes/design/menus/{locale}", api.auth(api.listVisualMenus))
	api.mux.HandleFunc("GET /api/v1/themes/selection", api.auth(api.themeSelection))
	api.mux.HandleFunc("PUT /api/v1/themes/selection", api.auth(api.activateTheme))
	api.mux.HandleFunc("POST /api/v1/themes/selection/rollback", api.auth(api.rollbackTheme))
	if (c.RecoveryKey == nil) != (c.RecoveryFrom == "") || c.RecoveryKey != nil && (!storage.ValidMailAddress(c.RecoveryFrom) || origin.User != nil || origin.RawQuery != "" || origin.Fragment != "" || origin.Path != "") {
		return nil, errors.New("account recovery requires a key, sender mailbox and admin origin without a path or credentials")
	}
	api.recoveryKey, api.recoveryFrom = c.RecoveryKey, c.RecoveryFrom
	if c.MailFrom != "" && !storage.ValidMailAddress(c.MailFrom) {
		return nil, errors.New("the desk test message sender must be a bare mailbox")
	}
	api.mailFrom = c.MailFrom
	api.mailSecretsDir = c.MailSecretsDir
	api.registerExternalEditorial()
	if origin.Scheme == "http" {
		api.cookie = "pressprout_dev"
	}
	api.mux.HandleFunc("GET /api/v1/openapi.json", api.auth(func(w http.ResponseWriter, r *http.Request, _ access.Principal) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(len(openAPI)))
		if r.Method == http.MethodGet {
			w.Write(openAPI)
		}
	}))
	api.mux.HandleFunc("POST /api/v1/session", api.signIn)
	api.mux.HandleFunc("GET /api/v1/session/authenticator", api.auth(api.authenticatorStatus))
	api.mux.HandleFunc("POST /api/v1/session/authenticator/setup", api.auth(api.beginAuthenticator))
	api.mux.HandleFunc("POST /api/v1/session/authenticator", api.auth(api.enableAuthenticator))
	api.mux.HandleFunc("DELETE /api/v1/session/authenticator", api.auth(api.disableAuthenticator))
	api.mux.HandleFunc("POST /api/v1/session/authenticator/recovery-codes", api.auth(api.replaceRecoveryCodes))
	api.mux.HandleFunc("PUT /api/v1/session/password", api.auth(api.changePassword))
	api.mux.HandleFunc("GET /api/v1/session/sessions", api.auth(api.accountSessions))
	api.mux.HandleFunc("DELETE /api/v1/session/sessions", api.auth(api.endOtherSessions))
	api.mux.HandleFunc("DELETE /api/v1/session/sessions/{id}", api.auth(api.endAccountSession))
	api.mux.HandleFunc("GET /api/v1/session/preferences/editor", api.auth(api.editorPreferences))
	api.mux.HandleFunc("PUT /api/v1/session/preferences/editor", api.auth(api.editorPreferences))
	api.mux.HandleFunc("GET /api/v1/session/preferences/toolbar", api.auth(api.toolbarPreferences))
	api.mux.HandleFunc("PUT /api/v1/session/preferences/toolbar", api.auth(api.toolbarPreferences))
	api.mux.HandleFunc("GET /api/v1/session/federation", api.auth(api.accountFederation))
	api.mux.HandleFunc("DELETE /api/v1/session/federation", api.auth(api.unlinkAccountFederation))
	api.mux.HandleFunc("POST /api/v1/session/federation/link", api.auth(api.startFederationLink))
	api.mux.HandleFunc("GET /api/v1/session/recovery-email", api.auth(api.accountRecoveryEmail))
	api.mux.HandleFunc("PUT /api/v1/session/recovery-email", api.auth(api.requestRecoveryEmail))
	api.mux.HandleFunc("DELETE /api/v1/session/recovery-email", api.auth(api.removeRecoveryEmail))
	api.mux.HandleFunc("GET /api/v1/account-recovery", api.passwordRecoveryStatus)
	api.mux.HandleFunc("POST /api/v1/account-recovery/request", api.requestPasswordReset)
	api.mux.HandleFunc("POST /api/v1/account-recovery/reset", api.resetPassword)
	api.mux.HandleFunc("POST /api/v1/account-recovery/email/confirm", api.confirmRecoveryEmail)
	api.mux.HandleFunc("GET /api/v1/session", api.auth(api.session))
	api.mux.HandleFunc("GET /api/v1/session/export", api.exportAccount)
	api.mux.HandleFunc("GET /api/v1/session/export/fields", api.auth(api.accountFieldExport))
	api.mux.HandleFunc("GET /api/v1/session/export/fields/{key}", api.auth(api.accountFieldExport))
	api.mux.HandleFunc("DELETE /api/v1/session", api.auth(api.signOut))
	api.mux.HandleFunc("GET /api/v1/ai/writing-guides/{locale}", api.auth(api.writingGuide))
	api.mux.HandleFunc("PUT /api/v1/ai/writing-guides/{locale}", api.auth(api.writingGuide))
	api.mux.HandleFunc("GET /api/v1/users", api.auth(api.listSiteUsers))
	api.mux.HandleFunc("GET /api/v1/session/display-name", api.auth(api.staffDisplayName))
	api.mux.HandleFunc("PUT /api/v1/session/display-name", api.auth(api.staffDisplayName))
	api.mux.HandleFunc("PUT /api/v1/content/{id}/owner", api.auth(api.transferArticleOwner))
	api.mux.HandleFunc("POST /api/v1/users", api.auth(api.createSiteUser))
	api.mux.HandleFunc("GET /api/v1/users/counts", api.auth(api.siteUserCounts))
	api.mux.HandleFunc("GET /api/v1/users/capabilities", api.auth(api.grantCapabilityMatrix))
	api.mux.HandleFunc("GET /api/v1/users/{id}", api.auth(api.siteUser))
	api.mux.HandleFunc("GET /api/v1/user-field-groups", api.auth(api.listUserFieldGroups))
	api.mux.HandleFunc("GET /api/v1/users/{id}/fields/{key}", api.auth(api.userFieldEdition))
	api.mux.HandleFunc("PUT /api/v1/users/{id}/fields/{key}", api.auth(api.userFieldEdition))
	api.mux.HandleFunc("GET /api/v1/users/roles", api.auth(api.listGrantRoles))
	api.mux.HandleFunc("POST /api/v1/users/roles", api.auth(api.createGrantRole))
	api.mux.HandleFunc("PUT /api/v1/roles/{role}", api.auth(api.updateGrantRole))
	api.mux.HandleFunc("DELETE /api/v1/roles/{role}", api.auth(api.deleteGrantRole))
	api.mux.HandleFunc("GET /api/v1/users/activity", api.auth(api.accountActivity))
	api.mux.HandleFunc("GET /api/v1/users/{id}/grant-history", api.auth(api.siteUserGrantHistory))
	api.mux.HandleFunc("PUT /api/v1/users/{id}/grant", api.auth(api.setSiteUserGrant))
	api.mux.HandleFunc("GET /api/v1/users/{id}/check-access", api.auth(api.checkUserArticleAccess))
	api.mux.HandleFunc("DELETE /api/v1/users/{id}/authenticator", api.auth(api.resetUserAuthenticator))
	api.mux.HandleFunc("POST /api/v1/users/{id}/password-reset", api.auth(api.sendUserPasswordReset))
	api.mux.HandleFunc("GET /api/v1/mail", api.auth(api.mailLog))
	api.mux.HandleFunc("GET /api/v1/mail/{id}", api.auth(api.mailLog))
	api.mux.HandleFunc("POST /api/v1/mail/{id}/reconcile", api.auth(api.mailLog))
	api.registerMailTemplates()
	api.registerNotifications()
	api.mux.HandleFunc("GET /api/v1/media/files", api.auth(api.mediaFiles))
	api.mux.HandleFunc("GET /api/v1/media/image-generations", api.auth(api.listImageGenerations))
	api.mux.HandleFunc("POST /api/v1/media/image-generations", api.auth(api.createImageGeneration))
	api.mux.HandleFunc("GET /api/v1/media/image-generations/{id}", api.auth(api.imageGenerationStatus))
	api.mux.HandleFunc("POST /api/v1/media/image-generations/{id}/cancel", api.auth(api.cancelImageGeneration))
	api.mux.HandleFunc(mediaUploadRoute, api.auth(api.mediaFiles))
	api.mux.HandleFunc("GET /api/v1/media/files/{id}/versions", api.auth(api.mediaFiles))
	api.mux.HandleFunc("GET /api/v1/media/files/months", api.auth(api.mediaFileMonths))
	api.mux.HandleFunc("DELETE /api/v1/media/files/{id}", api.auth(api.deleteMediaFile))
	api.mux.HandleFunc("PUT /api/v1/media/files/{id}/sharing", api.auth(api.setMediaFileSharing))
	api.mux.HandleFunc("PUT /api/v1/media/files/{id}/garden", api.auth(api.moveMediaFileGarden))
	api.mux.HandleFunc(mediaReplacementRoute, api.auth(api.mediaFiles))
	api.mux.HandleFunc("POST /api/v1/media/packages", api.auth(api.mediaPackage))
	api.mux.HandleFunc("GET /api/v1/media/selections", api.auth(api.mediaSelections))
	api.mux.HandleFunc("GET /api/v1/media/selections/summaries", api.auth(api.mediaSelectionSummaries))
	api.mux.HandleFunc("GET /api/v1/media/versions/{id}/usage", api.auth(api.mediaReferenceUsage))
	api.mux.HandleFunc("GET /api/v1/media/versions/{id}/preview", api.auth(api.privateMediaPreview))
	api.mux.HandleFunc("GET /api/v1/media/versions/{id}/thumbnail", api.auth(api.mediaThumbnail))
	api.mux.HandleFunc("PUT /api/v1/media/versions/{id}/editorial", api.auth(api.setMediaEditorial))
	api.mux.HandleFunc("PUT /api/v1/media/versions/{id}/featured-rendition", api.auth(api.setFeaturedRendition))
	api.mux.HandleFunc("PUT /api/v1/media/versions/{id}/inline-rendition", api.auth(api.setInlineRendition))
	api.mux.HandleFunc("PUT /api/v1/media/versions/{id}/public-image", api.auth(api.setPublicImage))
	api.mux.HandleFunc("PUT /api/v1/media/versions/{id}/public-video", api.auth(api.setPublicVideo))
	api.mux.HandleFunc("GET /api/v1/media/versions/{id}/video-companions", api.auth(api.videoCompanions))
	api.mux.HandleFunc("PUT /api/v1/media/versions/{id}/video-companions", api.auth(api.videoCompanions))
	api.mux.HandleFunc("GET /api/v1/media/versions/{id}/rights", api.auth(api.mediaRights))
	api.mux.HandleFunc("GET /api/v1/media/versions/{id}/description", api.auth(api.imageDescription))
	api.mux.HandleFunc("PUT /api/v1/media/versions/{id}/description", api.auth(api.imageDescription))
	api.mux.HandleFunc("GET /api/v1/media/versions/{id}/texts", api.auth(api.mediaTexts))
	api.mux.HandleFunc("PUT /api/v1/media/versions/{id}/texts", api.auth(api.mediaTexts))
	api.mux.HandleFunc("PUT /api/v1/media/versions/{id}/rights", api.auth(api.mediaRights))
	api.mux.HandleFunc("GET /api/v1/media/versions/{id}/rights/history", api.auth(api.mediaRightsHistory))
	api.mux.HandleFunc("GET /api/v1/media/rights/expiring", api.auth(api.expiringMediaRights))
	api.mux.HandleFunc("GET /api/v1/editorial/media-rights/expiring", api.auth(api.editorialMediaExpiry))
	api.mux.HandleFunc("POST /api/v1/content/{id}/media-replacement-preview", api.auth(api.previewSelectedMedia))
	api.mux.HandleFunc("GET /api/v1/content", api.auth(api.list))
	api.mux.HandleFunc("GET /api/v1/content/summaries", api.auth(api.articleSummaries))
	api.mux.HandleFunc("GET /api/v1/content/filters", api.auth(api.contentLibraryFilters))
	api.registerBulkReplaceRoutes()
	api.mux.HandleFunc("GET /api/v1/seo/drafts", api.auth(api.editorialSEODrafts))
	api.mux.HandleFunc("GET /api/v1/seo/overview", api.auth(api.seoOverview))
	api.mux.HandleFunc("GET /api/v1/site/crawler-readiness", api.auth(api.crawlerReadiness))
	api.mux.HandleFunc("GET /api/v1/site/seo", api.auth(api.siteSEO))
	api.mux.HandleFunc("PUT /api/v1/site/seo", api.auth(api.siteSEO))
	api.mux.HandleFunc("GET /api/v1/editorial-calendar", api.auth(api.editorialCalendar))
	api.mux.HandleFunc("GET /api/v1/editorial-campaigns", api.auth(api.editorialCampaigns))
	api.mux.HandleFunc("POST /api/v1/editorial-campaigns", api.auth(api.proposeEditorialCampaign))
	api.mux.HandleFunc("GET /api/v1/editorial-campaigns/{id}", api.auth(api.editorialCampaign))
	api.mux.HandleFunc("GET /api/v1/editorial-campaigns/article/{id}", api.auth(api.campaignArticle))
	api.mux.HandleFunc("POST /api/v1/editorial-campaigns/{id}/authorize", api.auth(api.authorizeEditorialCampaign))
	api.mux.HandleFunc("POST /api/v1/editorial-campaigns/{id}/launch", api.auth(api.launchEditorialCampaign))
	api.mux.HandleFunc("POST /api/v1/editorial-campaigns/{id}/withdraw", api.auth(api.withdrawEditorialCampaign))
	api.mux.HandleFunc("POST /api/v1/content", api.auth(api.create))
	api.mux.HandleFunc("POST /api/v1/content-packages/export", api.auth(api.exportContentPackage))
	api.mux.HandleFunc("POST /api/v1/content-packages/preview", api.auth(api.contentPromotion))
	api.mux.HandleFunc("POST /api/v1/content-packages/apply", api.auth(api.contentPromotion))
	api.mux.HandleFunc("GET /api/v1/content/{id}/promotion-link", api.auth(api.contentPromotionLink))
	api.mux.HandleFunc("DELETE /api/v1/content/{id}/promotion-link", api.auth(api.contentPromotionLink))
	api.mux.HandleFunc("GET /api/v1/content-syndication/identity", api.auth(api.syndicationIdentity))
	api.mux.HandleFunc("GET /api/v1/content/{id}/syndication", api.auth(api.contentSyndication))
	api.mux.HandleFunc("POST /api/v1/content/{id}/syndication", api.auth(api.contentSyndication))
	api.mux.HandleFunc("GET /api/v1/content/{id}", api.auth(api.content))
	api.mux.HandleFunc("PATCH /api/v1/content/{id}/seo", api.auth(api.saveEditorialSEO))
	api.mux.HandleFunc("GET /api/v1/content/{id}/seo-focus", api.auth(api.articleSEOFocus))
	api.mux.HandleFunc("PUT /api/v1/content/{id}/seo-focus", api.auth(api.articleSEOFocus))
	api.mux.HandleFunc(assistantRoute, api.auth(api.aiSuggestions))
	api.mux.HandleFunc(insertionsRoute, api.auth(api.aiInsertions))
	api.mux.HandleFunc(mediaAssistantRoute, api.auth(api.aiMediaSuggestions))
	api.mux.HandleFunc("GET /api/v1/content/{id}/ai-media-preview/{placement}/{version}", api.auth(api.aiMediaPreview))
	api.mux.HandleFunc(composeRoute, api.auth(api.aiCompose))
	api.mux.HandleFunc("POST /api/v1/content/{id}/diagnostics", api.auth(api.articleDiagnostic))
	api.mux.HandleFunc("POST /api/v1/content/{id}/wordpress-classic-preview", api.auth(api.previewClassicReview))
	api.mux.HandleFunc("POST /api/v1/content/html-conversion", api.auth(api.convertHTMLFragment))
	api.mux.HandleFunc("POST /api/v1/content/{id}/acf-body-review", api.auth(api.previewACFBody))
	api.mux.HandleFunc("GET /api/v1/content/{id}/usage", api.auth(api.articleReferenceUsage))
	api.mux.HandleFunc("POST /api/v1/content/{id}/reference-change/{action}", api.auth(api.referenceChange))
	api.mux.HandleFunc("GET /api/v1/sections", api.auth(api.sectionChoices))
	api.mux.HandleFunc("POST /api/v1/sections/enable", api.auth(api.enableSections))
	api.mux.HandleFunc("GET /api/v1/sections/{id}/revisions/{revision}/copy", api.auth(api.copySection))
	api.mux.HandleFunc("GET /api/v1/content/{id}/section-approval", api.auth(api.sectionApproval))
	api.mux.HandleFunc("PUT /api/v1/content/{id}/section-approval", api.auth(api.sectionApproval))
	api.mux.HandleFunc("GET /api/v1/discussion/pending", api.auth(api.pendingDiscussion))
	api.mux.HandleFunc("GET /api/v1/content/{id}/discussion", api.auth(api.discussion))
	api.mux.HandleFunc("PUT /api/v1/content/{id}/discussion/{comment}", api.auth(api.moderateDiscussion))
	api.mux.HandleFunc("GET /api/v1/content/{id}/discussion/policy", api.auth(api.discussionPolicy))
	api.mux.HandleFunc("PUT /api/v1/content/{id}/discussion/policy", api.auth(api.discussionPolicy))
	api.mux.HandleFunc("GET /api/v1/content/{id}/revisions", api.auth(api.revisions))
	api.mux.HandleFunc("GET /api/v1/content/{id}/revisions/{revision}", api.auth(api.revision))
	api.mux.HandleFunc("GET /api/v1/content/{id}/revisions/{revision}/unprepared-pictures", api.auth(api.unpreparedPictures))
	api.mux.HandleFunc("POST /api/v1/content/{id}/revisions/{revision}/restore", api.auth(api.restoreRevision))
	api.mux.HandleFunc("GET /api/v1/reviews", api.auth(api.reviewQueue))
	api.mux.HandleFunc("GET /api/v1/content/{id}/reviews", api.auth(api.articleReviews))
	api.mux.HandleFunc("POST /api/v1/content/{id}/reviews", api.auth(api.requestReview))
	api.mux.HandleFunc("POST /api/v1/content/{id}/reviews/{revision}/assignment", api.auth(api.assignReview))
	api.mux.HandleFunc("POST /api/v1/content/{id}/reviews/{revision}/decision", api.auth(api.decideReview))
	api.mux.HandleFunc("GET /api/v1/content/{id}/reviews/{revision}/comments", api.auth(api.reviewComments))
	api.mux.HandleFunc("POST /api/v1/content/{id}/reviews/{revision}/comments", api.auth(api.reviewComments))
	api.mux.HandleFunc("GET /api/v1/content/{id}/reviewers", api.auth(api.reviewers))
	api.mux.HandleFunc("GET /api/v1/quality", api.auth(api.qualityQueue))
	api.mux.HandleFunc("GET /api/v1/content/{id}/quality", api.auth(api.articleQuality))
	api.mux.HandleFunc("POST /api/v1/content/{id}/quality/check", api.auth(api.checkQuality))
	api.mux.HandleFunc("PUT /api/v1/content/{id}/quality/{finding}/assignment", api.auth(api.assignQuality))
	api.mux.HandleFunc("GET /api/v1/content/{id}/quality/assignees", api.auth(api.qualityAssignees))
	api.mux.HandleFunc("GET /api/v1/content/{id}/quality/policy", api.auth(api.articleQualityPolicy))
	api.mux.HandleFunc("PUT /api/v1/content/{id}/quality/policy", api.auth(api.articleQualityPolicy))
	api.mux.HandleFunc("GET /api/v1/taxonomy/terms", api.auth(api.taxonomyTerms))
	api.mux.HandleFunc("GET /api/v1/taxonomy/field-groups/{kind}", api.auth(api.listTaxonomyFieldGroups))
	api.mux.HandleFunc("GET /api/v1/taxonomy/terms/{id}/fields/{kind}/{key}/{locale}", api.auth(api.taxonomyFieldEdition))
	api.mux.HandleFunc("PUT /api/v1/taxonomy/terms/{id}/fields/{kind}/{key}/{locale}", api.auth(api.taxonomyFieldEdition))
	api.mux.HandleFunc("POST /api/v1/taxonomy/terms", api.auth(api.taxonomyTerms))
	api.mux.HandleFunc("PUT /api/v1/taxonomy/terms/{id}", api.auth(api.updateTaxonomyTerm))
	api.mux.HandleFunc("DELETE /api/v1/taxonomy/terms/{id}", api.auth(api.deleteTaxonomyTerm))
	api.mux.HandleFunc("GET /api/v1/taxonomy/terms/{id}/usage", api.auth(api.taxonomyTermUsage))
	api.mux.HandleFunc("GET /api/v1/taxonomy/terms/{id}/aliases", api.auth(api.taxonomyAliases))
	api.mux.HandleFunc("DELETE /api/v1/taxonomy/terms/{id}/aliases", api.auth(api.taxonomyAliases))
	api.mux.HandleFunc("GET /api/v1/taxonomy/terms/{id}/translations", api.auth(api.taxonomyTranslations))
	api.mux.HandleFunc("POST /api/v1/taxonomy/terms/{id}/translations", api.auth(api.taxonomyTranslations))
	api.mux.HandleFunc("GET /api/v1/content/{id}/translations", api.auth(api.translations))
	api.mux.HandleFunc("POST /api/v1/content/{id}/translations", api.auth(api.translations))
	api.mux.HandleFunc("PUT /api/v1/content/{id}/translation-group", api.auth(api.moveTranslationGroup))
	api.mux.HandleFunc("POST /api/v1/routes/rename-prefix/preview", api.auth(api.previewPathPrefixRename))
	api.mux.HandleFunc("POST /api/v1/routes/rename-prefix", api.auth(api.renamePathPrefix))
	api.mux.HandleFunc("GET /api/v1/content/{id}/shared-editions", api.auth(api.sharedEditions))
	api.mux.HandleFunc("POST /api/v1/content/{id}/shared-editions", api.auth(api.sharedEditions))
	api.mux.HandleFunc("PUT /api/v1/content/{id}", api.auth(api.content))
	api.mux.HandleFunc("POST /api/v1/content/{id}/duplicate", api.auth(api.duplicateArticle))
	api.mux.HandleFunc("DELETE /api/v1/content/{id}", api.auth(api.purgeContent))
	api.mux.HandleFunc("POST /api/v1/content/{id}/publication", api.auth(api.content))
	api.mux.HandleFunc("DELETE /api/v1/content/{id}/publication", api.auth(api.content))
	api.mux.HandleFunc("GET /api/v1/content/{id}/publication/password", api.auth(api.articlePassword))
	api.mux.HandleFunc("PUT /api/v1/content/{id}/publication/password", api.auth(api.articlePassword))
	api.mux.HandleFunc("DELETE /api/v1/content/{id}/publication/password", api.auth(api.articlePassword))
	api.mux.HandleFunc("GET /api/v1/content/{id}/redirects", api.auth(api.articleRedirects))
	api.mux.HandleFunc("PUT /api/v1/content/{id}/redirects", api.auth(api.articleRedirects))
	api.mux.HandleFunc("DELETE /api/v1/content/{id}/redirects", api.auth(api.articleRedirects))
	api.mux.HandleFunc("PUT /api/v1/content/{id}/trash", api.auth(api.trash))
	api.mux.HandleFunc("DELETE /api/v1/content/{id}/trash", api.auth(api.trash))
	api.mux.HandleFunc("GET /api/v1/content/{id}/previews", api.auth(api.listPreviews))
	api.mux.HandleFunc("POST /api/v1/content/{id}/previews", api.auth(api.issuePreview))
	api.mux.HandleFunc("DELETE /api/v1/content/{id}/previews/{preview}", api.auth(api.revokePreview))
	api.mux.HandleFunc("GET /api/v1/content/{id}/schedule", api.auth(api.schedule))
	api.mux.HandleFunc("PUT /api/v1/content/{id}/schedule", api.auth(api.schedule))
	api.mux.HandleFunc("DELETE /api/v1/content/{id}/schedule", api.auth(api.schedule))
	api.mux.HandleFunc("GET /api/v1/types", api.auth(api.types))
	api.mux.HandleFunc("GET /api/v1/layouts", api.auth(api.layouts))
	api.mux.HandleFunc("GET /api/v1/layouts/{key}/preview", api.auth(api.layoutPreview))
	api.mux.HandleFunc("GET /api/v1/options", api.auth(api.listOptionPages))
	api.mux.HandleFunc("GET /api/v1/options/{key}/{locale}", api.auth(api.optionEdition))
	api.mux.HandleFunc("PUT /api/v1/options/{key}/{locale}", api.auth(api.optionEdition))
	api.mux.HandleFunc("DELETE /api/v1/options/{key}/{locale}", api.auth(api.optionEdition))
	api.mux.HandleFunc("GET /api/v1/navigation/{locale}", api.auth(api.listNavigation))
	api.mux.HandleFunc("GET /api/v1/site/reading", api.auth(api.reading))
	api.mux.HandleFunc("PUT /api/v1/site/reading", api.auth(api.reading))
	api.mux.HandleFunc("GET /api/v1/site/reading/targets", api.auth(api.readingTargets))
	api.mux.HandleFunc("GET /api/v1/site/discussion", api.auth(api.discussionSettings))
	api.mux.HandleFunc("PUT /api/v1/site/discussion", api.auth(api.discussionSettings))
	api.mux.HandleFunc("GET /api/v1/site/general", api.auth(api.siteGeneral))
	api.mux.HandleFunc("PUT /api/v1/site/general", api.auth(api.siteGeneral))
	api.mux.HandleFunc("GET /api/v1/site/search", api.auth(api.searchSettings))
	api.mux.HandleFunc("PUT /api/v1/site/search", api.auth(api.searchSettings))
	api.mux.HandleFunc("GET /api/v1/navigation/{locale}/{key}", api.auth(api.navigation))
	api.mux.HandleFunc("PUT /api/v1/navigation/{locale}/{key}", api.auth(api.navigation))
	api.mux.HandleFunc("DELETE /api/v1/navigation/{locale}/{key}", api.auth(api.deleteNavigation))
	api.mux.HandleFunc("GET /api/v1/navigation/{locale}/{key}/history", api.auth(api.listNavigationHistory))
	api.mux.HandleFunc("POST /api/v1/navigation/{locale}/{key}/history/{version}/restore", api.auth(api.restoreNavigationVersion))
	api.mux.HandleFunc("GET /api/v1/navigation-locations/{locale}", api.auth(api.navigationLocations))
	api.mux.HandleFunc("PUT /api/v1/navigation-locations/{locale}", api.auth(api.navigationLocations))
	api.mux.HandleFunc("GET /api/v1/page-tree", api.auth(api.pageTree))
	api.mux.HandleFunc("PUT /api/v1/page-tree/{group}", api.auth(api.placePageTreeNode))
	api.mux.HandleFunc("DELETE /api/v1/page-tree/{group}", api.auth(api.removePageTreeNode))
	api.mux.HandleFunc("POST /api/v1/types", api.auth(api.createType))
	api.mux.HandleFunc("POST /api/v1/types/import", api.auth(api.importSchema))
	api.mux.HandleFunc("GET /api/v1/types/{id}/export", api.auth(api.exportSchema))
	api.mux.HandleFunc("GET /api/v1/diagnostics", api.auth(api.diagnostics))
	api.mux.HandleFunc("GET /api/v1/diagnostics/{id}", api.auth(api.diagnostics))
	api.mux.HandleFunc("GET /api/v1/diagnostics/events/{id}", api.auth(api.publicationEvent))
	api.mux.HandleFunc("GET /api/v1/diagnostics/logs", api.auth(api.diagnosticLogs))
	api.mux.HandleFunc("DELETE /api/v1/diagnostics/logs", api.auth(api.clearDiagnosticLogs))
	api.mux.HandleFunc("GET /api/v1/cache/stats", api.auth(api.cacheStats))
	api.mux.HandleFunc("POST /api/v1/cache/purge", api.auth(api.purgeCache))
	api.mux.HandleFunc("GET /api/v1/queue/overview", api.auth(api.queueOverview))
	api.mux.HandleFunc("GET /api/v1/queue/jobs", api.auth(api.listQueueJobs))
	api.mux.HandleFunc("GET /api/v1/queue/jobs/{id}", api.auth(api.getQueueJob))
	api.mux.HandleFunc("POST /api/v1/queue/jobs/{id}/retry", api.auth(api.retryQueueJob))
	api.mux.HandleFunc("POST /api/v1/queue/jobs/{id}/cancel", api.auth(api.cancelQueueJob))
	api.mux.HandleFunc("POST /api/v1/queue/jobs/retry-failed", api.auth(api.retryFailedQueueJobs))
	api.mux.HandleFunc("POST /api/v1/queue/jobs/purge", api.auth(api.purgeQueueJobs))
	api.mux.HandleFunc("PUT /api/v1/queue/controls/{queue}", api.auth(api.setQueueControl))
	api.mux.HandleFunc("PUT /api/v1/queue/schedules/{key}", api.auth(api.setQueueSchedule))
	api.mux.HandleFunc("POST /api/v1/queue/schedules/{key}/run", api.auth(api.runQueueScheduleNow))
	api.mux.HandleFunc("GET /api/v1/audit", api.auth(api.listAuditEntries))
	api.mux.HandleFunc("GET /api/v1/audit.csv", api.auth(api.exportAuditEntriesCSV))
	api.mux.HandleFunc("GET /api/v1/webhooks", api.auth(api.listWebhooks))
	api.mux.HandleFunc("POST /api/v1/webhooks", api.auth(api.createWebhook))
	api.mux.HandleFunc("PUT /api/v1/webhooks/{id}/enabled", api.auth(api.setWebhookEnabled))
	api.mux.HandleFunc("PUT /api/v1/webhooks/{id}", api.auth(api.updateWebhook))
	api.mux.HandleFunc("DELETE /api/v1/webhooks/{id}", api.auth(api.deleteWebhook))
	api.mux.HandleFunc("POST /api/v1/webhooks/{id}/test", api.auth(api.testWebhook))
	api.mux.HandleFunc("GET /api/v1/webhooks/{id}/deliveries", api.auth(api.listWebhookDeliveries))
	api.mux.HandleFunc("GET /api/v1/forms", api.auth(api.listPublicForms))
	api.mux.HandleFunc("PUT /api/v1/forms/{key}", api.auth(api.savePublicForm))
	api.mux.HandleFunc("POST /api/v1/forms/{key}/disable", api.auth(api.disablePublicForm))
	api.mux.HandleFunc("DELETE /api/v1/forms/{key}", api.auth(api.deletePublicForm))
	api.registerRecaptcha()
	api.mux.HandleFunc("GET /api/v1/downloads/packages", api.auth(api.downloadReports))
	api.mux.HandleFunc("POST /api/v1/downloads/packages", api.auth(api.createDownloadPackage))
	api.mux.HandleFunc("GET /api/v1/downloads/packages/counts", api.auth(api.downloadPackageCounts))
	api.mux.HandleFunc("GET /api/v1/downloads/packages/{id}", api.auth(api.downloadPackage))
	api.mux.HandleFunc("POST /api/v1/downloads/packages/{id}/files", api.auth(api.addDownloadPackageFile))
	api.mux.HandleFunc("POST /api/v1/downloads/packages/{id}/revoke", api.auth(api.revokeDownloadPackage))
	api.mux.HandleFunc("GET /api/v1/downloads/packages/{id}/grants", api.auth(api.downloadPackageGrants))
	api.mux.HandleFunc("GET /api/v1/downloads/packages/{id}/password", api.auth(api.downloadPassword))
	api.mux.HandleFunc("PUT /api/v1/downloads/packages/{id}/password", api.auth(api.downloadPassword))
	api.mux.HandleFunc("GET /api/v1/downloads/packages/{id}/statistics", api.auth(api.downloadReports))
	api.mux.HandleFunc("GET /api/v1/downloads/packages/{id}/statistics/daily", api.auth(api.downloadDaily))
	api.mux.HandleFunc("POST /api/v1/downloads/grants/{id}/revoke", api.auth(api.revokeDownloadGrant))
	api.mux.HandleFunc("GET /api/v1/downloads/log", api.auth(api.downloadLog))
	api.mux.HandleFunc("GET /api/v1/downloads/log.csv", api.auth(api.downloadLogCSV))
	api.mux.HandleFunc("GET /api/v1/downloads/packages/{id}/terms", api.auth(api.downloadTerms))
	api.mux.HandleFunc("PUT /api/v1/downloads/packages/{id}/terms", api.auth(api.downloadTerms))
	api.mux.HandleFunc("GET /api/v1/reports/not-found", api.auth(api.notFoundReport))
	api.mux.HandleFunc("GET /api/v1/reports/not-found.csv", api.auth(api.notFoundReportCSV))
	if box, boxErr := provideranalytics.NewSecretBox(c.AuthenticatorKey, c.PrivateFilesDir); boxErr == nil {
		api.providerAnalytics = provideranalytics.NewService(store, box)
	}
	api.registerAnalytics()
	api.registerMeasurement()
	api.registerConsent()
	api.registerAnalyticsProviders()
	api.registerDownloadEdits()
	api.mux.HandleFunc("GET /api/v1/redirects", api.auth(api.siteRedirects))
	api.mux.HandleFunc("GET /api/v1/redirects/patterns", api.auth(api.patternRedirects))
	api.mux.HandleFunc("PUT /api/v1/redirects/patterns", api.auth(api.patternRedirects))
	api.mux.HandleFunc("DELETE /api/v1/redirects/patterns", api.auth(api.patternRedirects))
	api.mux.HandleFunc("GET /api/v1/redirects/external", api.auth(api.externalRedirects))
	api.mux.HandleFunc("PUT /api/v1/redirects/external", api.auth(api.externalRedirects))
	api.mux.HandleFunc("DELETE /api/v1/redirects/external", api.auth(api.externalRedirects))
	api.mux.HandleFunc("GET /api/v1/redirects/external/history", api.auth(api.externalRedirectHistory))
	api.mux.HandleFunc("GET /api/v1/backups", api.auth(api.backups))
	api.mux.HandleFunc("POST /api/v1/backups", api.auth(api.startBackup))
	api.mux.HandleFunc("GET /api/v1/backups/jobs/{id}", api.auth(api.backupJobStatus))
	api.mux.HandleFunc("POST /api/v1/backups/bundles/{name}/verify", api.auth(api.verifyBackup))
	api.mux.HandleFunc("DELETE /api/v1/backups/bundles/{name}", api.auth(api.deleteBackup))
	api.mux.HandleFunc("GET /api/v1/backups/bundles/{name}/archive", api.auth(api.downloadBackupArchive))
	api.mux.HandleFunc(wordpressInventoryRoute, api.auth(api.wordpressInventory))
	api.mux.HandleFunc(wordpressApplyRoute, api.auth(api.wordpressApply))
	api.mux.HandleFunc(wordpressExportRoute, api.auth(api.wordpressExport))
	api.mux.HandleFunc("GET /api/v1/import/jobs", api.auth(api.listImportJobs))
	api.mux.HandleFunc(importJobsRoute, api.auth(api.createImportJob))
	api.mux.HandleFunc("GET /api/v1/import/jobs/{id}", api.auth(api.importJob))
	api.mux.HandleFunc("POST /api/v1/import/jobs/{id}/{action}", api.auth(api.changeImportJob))
	api.mux.HandleFunc("POST /api/v1/modules/actions/{id}", api.auth(api.moduleAction))
	api.registerModuleManagement()
	api.mux.HandleFunc("GET /api/v1/content/{id}/module-actions", api.auth(api.articleModuleActions))
	api.mux.HandleFunc("GET /api/v1/types/{id}", api.auth(api.schema))
	api.mux.HandleFunc("GET /api/v1/types/{id}/module-fields", api.auth(api.moduleFields))
	api.mux.HandleFunc("PUT /api/v1/types/{id}", api.auth(api.schema))
	api.mux.HandleFunc("GET /api/v1/types/{id}/settings", api.auth(api.typeSettings))
	api.mux.HandleFunc("PUT /api/v1/types/{id}/settings", api.auth(api.typeSettings))
	api.mux.HandleFunc("GET /api/v1/field-groups/{location}/{key}", api.auth(api.fieldGroup))
	api.mux.HandleFunc("PUT /api/v1/field-groups/{location}/{key}", api.auth(api.fieldGroup))
	api.personalKeys = newPersonalKeyRequests()
	api.registerPersonalKeys()
	if err := validateOperationRegistrations(catalog, registrations, c); err != nil {
		return nil, err
	}
	return api, nil
}

// ProviderAnalytics returns the site's external analytics provider service when available.
func (a *API) ProviderAnalytics() *provideranalytics.Service {
	if a == nil {
		return nil
	}
	return a.providerAnalytics
}

func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("CDN-Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !strings.EqualFold(r.Host, a.origin.Host) {
		http.NotFound(w, r)
		return
	}
	if a.handlePersonalKeyRequest(w, r) {
		return
	}
	// Browsers attach the session cookie automatically. Require the full admin
	// origin on every mutation, including sign-in, before reading its payload.
	if isExternalEditorialBearerPath(r.URL.Path) {
		// Dedicated bearer routes accept native clients without Origin.
		origins := r.Header.Values("Origin")
		if len(origins) != 0 && (len(origins) != 1 || origins[0] != a.origin.String()) {
			problem(w, 403, "origin", "The request must originate from the configured admin site.")
			return
		}
	} else if r.Method != http.MethodGet && r.Method != http.MethodHead {
		origins := r.Header.Values("Origin")
		if len(origins) != 1 || origins[0] != a.origin.String() {
			problem(w, 403, "origin", "The request must originate from the configured admin site.")
			return
		}
	}
	timeout := 30 * time.Second
	if a.textAssistant != nil && r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/content/") {
		// Match the registered route before extending this request's budget.
		// A cold local model can take longer than an ordinary editorial action.
		switch _, pattern := a.mux.Handler(r); pattern {
		case assistantRoute, composeRoute, mediaAssistantRoute, insertionsRoute:
			timeout = assistantRequestTimeout
		}
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/import/") || strings.HasPrefix(r.URL.Path, "/api/v1/export/") {
		// An import uploads and parses up to 64 MiB and then writes every item; an export
		// streams every article.
		switch _, pattern := a.mux.Handler(r); pattern {
		case wordpressInventoryRoute, wordpressApplyRoute, wordpressExportRoute, importJobsRoute:
			timeout = importRequestTimeout
		}
	}
	if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/media/files") {
		// A long video takes minutes on an ordinary connection.
		switch _, pattern := a.mux.Handler(r); pattern {
		case mediaUploadRoute, mediaReplacementRoute:
			timeout = mediaUploadTimeout
		}
	}
	if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/live") {
		// The live editing channel is a long stream that ends itself and reconnects.
		if _, pattern := a.mux.Handler(r); pattern == liveRoute {
			timeout = liveStreamDuration
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	a.mux.ServeHTTP(w, r.WithContext(ctx))
}

func problem(w http.ResponseWriter, status int, code, title string) {
	problemWithDetails(w, status, code, title, nil)
}

func problemWithDetails(w http.ResponseWriter, status int, code, title string, details map[string]any) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	body := map[string]any{"type": "urn:pressprout:problem:" + code, "status": status, "title": title}
	for k, v := range details {
		body[k] = v
	}
	json.NewEncoder(w).Encode(body)
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	_ = jsonhttp.WriteJSON(w, status, data)
}

func failure(w http.ResponseWriter, err error) {
	if required, ok := errors.AsType[*storage.ModuleRequiredError](err); ok {
		moduleFailure(w, required)
		return
	}
	if errors.Is(err, storage.ErrModuleDisabled) {
		problem(w, http.StatusNotFound, "module_disabled", "This module is off on this site.")
		return
	}
	if missing, ok := errors.AsType[*storage.CapabilityError](err); ok {
		problem(w, http.StatusForbidden, "forbidden", missing.Error()+".")
		return
	}
	switch {
	case errors.Is(err, storage.ErrReferenceUsageRebuilding):
		problem(w, http.StatusConflict, "reference-usage-rebuild", "Reference usage is unavailable until a site operator finishes the index rebuild.")
	case errors.Is(err, storage.ErrMediaReferenceUnavailable):
		problem(w, 422, "media-reference-unavailable", "A selected file version is unavailable for this field. Choose an available version and save again.")
	case errors.Is(err, storage.ErrArticleReferenceUnavailable):
		problem(w, 422, "article-reference-unavailable", "A selected article is unavailable. Choose an article you can access and save again.")
	case errors.Is(err, storage.ErrSEOFieldsForbidden):
		problem(w, 403, "seo-fields", "Changing SEO fields needs the SEO capability.")
	case errors.Is(err, storage.ErrReservedPath):
		problem(w, 422, "reserved-path", storage.ReservedPathMessage)
	case errors.Is(err, storage.ErrInvalid):
		if fv, ok := errors.AsType[*storage.FieldValidationError](err); ok {
			extra := map[string]any{"reason": fv.Reason}
			if fv.ValueID != uuid.Nil {
				extra["value_id"] = fv.ValueID
			}
			if fv.FieldID != uuid.Nil {
				extra["field_id"] = fv.FieldID
			}
			if fv.FieldKey != "" {
				extra["field_key"] = fv.FieldKey
			}
			title := fv.Reason
			if fv.FieldKey != "" {
				title = "field " + fv.FieldKey + ": " + fv.Reason
			}
			problemWithDetails(w, 422, "invalid", title, extra)
			return
		}
		refusal(w, 422, "invalid", "The submitted content is invalid.", err)
	case errors.Is(err, storage.ErrNotFound):
		problem(w, 404, "not-found", "The resource was not found.")
	case errors.Is(err, storage.ErrReviewRequired):
		problem(w, 409, "review_required", "This revision needs an approved editorial review before publication.")
	case errors.Is(err, storage.ErrPromotionPrecondition):
		problem(w, 412, "promotion_preview_changed", "The destination changed. Preview the package again before applying it.")
	case errors.Is(err, storage.ErrPromotionConflict):
		problem(w, 409, "promotion_conflict", "Resolve the reported changes and dependencies before applying the package.")
	case errors.Is(err, storage.ErrSyndicationSignature):
		problem(w, 422, "syndication_signature", "The signed update does not match the trusted source.")
	case errors.Is(err, storage.ErrSyndicationUnavailable):
		problem(w, 404, "syndication_unavailable", "The source signing identity is unavailable.")
	case errors.Is(err, storage.ErrEditingLocked):
		problem(w, http.StatusLocked, "editing-locked", "Another editor is editing this article exclusively. Save again after they leave or take over in the desk.")
	case errors.Is(err, storage.ErrConflict):
		refusal(w, 409, "conflict", "The requested change conflicts with the current state.", err)
	case errors.Is(err, access.ErrPasswordBreached):
		problem(w, http.StatusUnprocessableEntity, "password-breached", "Choose a password that does not appear in known data breaches.")
	case errors.Is(err, access.ErrAuthenticatorRequired):
		problem(w, 401, "authenticator-required", "Enter your authenticator code.")
	case errors.Is(err, access.ErrAuthenticatorUnavailable):
		problem(w, 503, "authenticator-unavailable", "The authenticator service is unavailable.")
	case errors.Is(err, access.ErrCredentials), errors.Is(err, storage.ErrEditorialCredentials):
		problem(w, 401, "credentials", "Sign in with a valid account.")
	case errors.Is(err, storage.ErrForbidden), errors.Is(err, storage.ErrScheduleForbidden), errors.Is(err, storage.ErrReviewForbidden), errors.Is(err, storage.ErrQualityForbidden), errors.Is(err, storage.ErrPromotionForbidden), errors.Is(err, preview.ErrForbidden):
		problem(w, 403, "forbidden", "This account cannot perform this action.")
	case errors.Is(err, storage.ErrRestoreMaintenance), errors.Is(err, storage.ErrPersonalKeyUnavailable),
		errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled), isNetworkTimeout(err):
		problem(w, http.StatusServiceUnavailable, "unavailable", "The service is temporarily unavailable.")
	case errors.Is(err, storage.ErrWriteOutcomeUnknown):
		problem(w, http.StatusInternalServerError, "unknown-outcome", "The change may have completed. Check the current state before retrying.")
	default:
		problem(w, http.StatusInternalServerError, "internal", "The request could not be completed.")
	}
}

// refusal says what stands in the way when storage knows it, and which field.
func refusal(w http.ResponseWriter, status int, code, general string, err error) {
	reason := storage.RefusalReason(err)
	if reason == "" {
		problem(w, status, code, general)
		return
	}
	details := map[string]any{"reason": reason}
	if _, ok := errors.AsType[*storage.PathError](err); ok {
		details["field_key"] = "path"
	}
	problemWithDetails(w, status, code, reason, details)
}

func isNetworkTimeout(err error) bool {
	failure, ok := errors.AsType[net.Error](err)
	return ok && failure.Timeout()
}

func decode[T any](w http.ResponseWriter, r *http.Request, dst *T, max int64) bool {
	return decodeJSON(w, r, dst, max, false)
}

func decodeJSON[T any](w http.ResponseWriter, r *http.Request, dst *T, max int64, optional bool) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		problem(w, 415, "media-type", "Send an application/json object.")
		return false
	}
	if r.ContentLength > max {
		problem(w, 413, "size", "The request body is too large.")
		return false
	}
	body := http.MaxBytesReader(w, r.Body, max)
	defer body.Close()
	// A write has one interpretation. Reject duplicate keys, invalid UTF-8,
	// unknown members and trailing input before mutating any editor state.
	var value *T
	err = jsonv2.UnmarshalRead(body, &value, jsonv2.RejectUnknownMembers(true))
	if err == nil && (value != nil || optional) {
		if value != nil {
			*dst = *value
		}
		return true
	}
	if _, large := errors.AsType[*http.MaxBytesError](err); large {
		problem(w, 413, "size", "The request body is too large.")
	} else {
		problem(w, 400, "json", "Send exactly one valid JSON object with known fields.")
	}
	return false
}

func versionTag(version int64) string { return `"` + strconv.FormatInt(version, 10) + `"` }

func requiredVersion(w http.ResponseWriter, r *http.Request, minimum int64, resource string) (int64, bool) {
	values := r.Header.Values("If-Match")
	if len(values) == 0 {
		problem(w, http.StatusPreconditionRequired, "precondition-required", "Supply the "+resource+" version in If-Match.")
		return 0, false
	}
	if len(values) == 1 {
		token := values[0]
		if len(token) >= 3 && token[0] == '"' && token[len(token)-1] == '"' {
			version, err := strconv.ParseInt(token[1:len(token)-1], 10, 64)
			if err == nil && version >= minimum && versionTag(version) == token {
				return version, true
			}
		}
	}
	problem(w, http.StatusPreconditionFailed, "stale", "Supply one strong "+resource+" version in If-Match.")
	return 0, false
}

func condition(w http.ResponseWriter, r *http.Request, actual int64) bool {
	values := r.Header.Values("If-Match")
	if len(values) == 0 {
		problem(w, 428, "precondition-required", "Supply the version in If-Match.")
		return false
	}
	if len(values) != 1 || values[0] != versionTag(actual) {
		w.Header().Set("ETag", versionTag(actual))
		problem(w, 412, "stale", "This version has changed. Reload it before saving again.")
		return false
	}
	return true
}

type authenticated func(http.ResponseWriter, *http.Request, access.Principal)

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

func isTOTPEnrollmentAllowedPath(method, path string) bool {
	if path == "/api/v1/session" && (method == http.MethodGet || method == http.MethodDelete) {
		return true
	}
	if path == "/api/v1/auth/sign-out" {
		return true
	}
	if path == "/api/v1/session/authenticator" || strings.HasPrefix(path, "/api/v1/session/authenticator/") {
		return true
	}
	if path == "/api/v1/account/totp" || strings.HasPrefix(path, "/api/v1/account/totp/") {
		return true
	}
	return false
}

func (a *API) totpEnrollmentRequired(ctx context.Context, p access.Principal) (bool, error) {
	if a.identity == nil || !a.identity.TOTPConfigured() || a.store == nil {
		return false, nil
	}
	policy, err := a.store.ReadTOTPPolicy(ctx, a.siteID)
	if err != nil {
		return false, err
	}
	if !storage.TOTPRequiredForAccess(policy, p.Access) {
		return false, nil
	}
	_, err = a.store.UserTOTP(ctx, p.SiteID, p.UserID)
	if errors.Is(err, storage.ErrNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return false, nil
}

func (a *API) auth(next authenticated) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := a.requestPrincipal(r)
		if err != nil {
			failure(w, err)
			return
		}
		if !isTOTPEnrollmentAllowedPath(r.Method, r.URL.Path) {
			required, err := a.totpEnrollmentRequired(r.Context(), p)
			if err != nil {
				failure(w, err)
				return
			}
			if required {
				problem(w, http.StatusForbidden, "totp_enrollment_required", "Enrolling an authenticator is required for your role before using the desk.")
				return
			}
		}
		if a.store != nil && isMutatingMethod(r.Method) {
			authority, ok := a.draftAuthority(w, r, p)
			if !ok {
				return
			}
			r = r.WithContext(storage.WithIssuer(r.Context(), authority, p.Access))
		}
		if a.traces != nil && p.CanUseDebugBar() && !strings.HasPrefix(r.URL.Path, "/api/v1/diagnostics") {
			if status, err := a.store.ToolbarPreferencesOf(r.Context(), a.siteID, p.UserID); err == nil && status.Preferences.DebugBarEnabled {
				ctx := diagnostics.Debug(r.Context())
				ctx, cap := a.traces.Begin(ctx, a.siteID, r.Method, r.URL.Path)
				cap.SetRoutePath(r.URL.Path)
				w.Header().Set("X-Pressprout-Trace-ID", cap.TraceID().String())
				defer func() {
					cap.Decision("api", "bypass_debug", 0, 0, 0, 0, 0)
					a.traces.Finish(cap)
				}()
				r = r.WithContext(ctx)
			}
		}
		next(w, r, p)
	}
}

func (a *API) requestPrincipal(r *http.Request) (access.Principal, error) {
	cookie, err := r.Cookie(a.cookie)
	if err != nil {
		return access.Principal{}, access.ErrCredentials
	}
	return a.identity.Authenticate(r.Context(), a.siteID, cookie.Value)
}

func (a *API) session(w http.ResponseWriter, r *http.Request, p access.Principal) {
	cookie, err := r.Cookie(a.cookie)
	if err != nil {
		failure(w, access.ErrCredentials)
		return
	}
	a.writeSession(w, r, p, cookie.Value)
}

func sessionDigest(token string) ([sha256.Size]byte, error) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(raw) != sha256.Size {
		return [sha256.Size]byte{}, access.ErrCredentials
	}
	return sha256.Sum256(raw), nil
}

func (a *API) writeSession(w http.ResponseWriter, r *http.Request, p access.Principal, _ string) {
	settings := p.Access.Site(access.Settings)
	// The desk hides the screens, menu entries and article panels of modules
	// that are off, and the role editor their capabilities.
	modules := a.store.Modules(r.Context())
	assistant := modules.On(builtinmodules.AIAssistant)
	grants := p.Grants
	if grants == nil {
		grants = []storage.Grant{}
	}
	info := map[string]any{"username": p.Username, "site_id": a.siteID, "user_id": p.UserID, "role": p.Role, "locale": p.Locale, "grants": grants, "public_origin": a.publicOrigin.String(),
		"capabilities": sessionCapabilities(p),
		"modules":      modules.IDs(),
		"can_preview":  a.preview != nil && p.Access.Anywhere(access.Preview),
		"aegrail_gate": a.securityAdmin != nil && modules.On(builtinmodules.AegrailGate) && p.Access.Site(access.Users), "ai_writing_guides": assistant && (settings || a.canUseAssistant(p))}
	info["site_dates"] = a.siteDatesInfo(r)
	limits := a.store.Limits()
	info["limits"] = limits
	info["max_terms_per_revision"] = limits.MaxTermsPerRevision
	info["max_library_offset"] = storage.MaxLibraryOffset
	info["site_languages"] = a.siteLanguagesInfo(r)
	if gardens := a.gardensSessionInfo(r, p); len(gardens) > 0 {
		info["gardens"] = gardens
	}
	info["max_schema_transfer_bytes"] = storage.MaxSchemaTransferBytes
	info["max_field_group_transfer_bytes"] = storage.MaxFieldGroupTransferBytes
	if p.Access.Anywhere(access.ReadDraft) {
		if preview := a.seoPreviewInfo(r, p.Locale); preview != nil {
			info["seo_preview"] = preview
		}
	}
	if a.providerAnalytics != nil && (modules.On(builtinmodules.Consent) || modules.On(builtinmodules.Analytics)) &&
		(settings || p.Access.Place(access.Analytics, storage.WholeSite)) {
		if linked := a.providerAnalytics.LinkedProviders(r.Context(), a.siteID); len(linked) > 0 {
			info["analytics_providers"] = linked
		}
	}
	if a.environment != "" {
		info["environment"] = a.environment
	}
	if a.themes != nil {
		info["can_list_theme_releases"] = p.Access.AnyPlace(access.Themes) || p.Access.Anywhere(access.Preview)
	}
	if a.remoteMCP != nil && modules.On(builtinmodules.Agents) {
		info["remote_mcp"] = true
	} else if settings && modules.On(builtinmodules.Agents) {
		if epoch, eErr := a.store.RuntimeEpoch(r.Context()); eErr == nil && epoch != uuid.Nil {
			if cfg, cErr := a.store.ReadRemoteMCPConfig(r.Context(), a.siteID); cErr == nil && !cfg.Enabled {
				info["remote_mcp_disabled_by_restore"] = true
			}
		}
	}
	if modules.On(builtinmodules.Collaboration) && p.Access.Anywhere(access.ReadDraft) {
		// Article editors join presence and follow the live editing channel.
		info["live_editing"] = true
	}
	if modules.On(builtinmodules.Agents) && p.Access.Anywhere(access.Content) {
		info["external_editorial"] = true
	}
	if assistant && a.canUseAssistant(p) {
		info["ai_assistance"] = true
		if a.blockProposer != nil {
			info["ai_insertions"] = true
		}
		if a.mediaRecommender != nil {
			info["ai_media_suggestions"] = true
		}
	}
	if assistant && a.canComposeAnywhere(p) {
		info["ai_composition"] = true
	}
	if p.Access.AnyPlace(access.Publish) && p.Access.AnyPlace(access.Settings) {
		info["can_purge"] = true
	}
	if a.imageGeneration != nil && modules.On(builtinmodules.ImageGeneration) && p.Access.Place(access.Media, storage.WholeSite) {
		info["ai_image_generation"] = true
	}
	if required, err := a.totpEnrollmentRequired(r.Context(), p); err != nil {
		failure(w, err)
		return
	} else if required {
		info["totp_enrollment_required"] = true
	}
	writeJSON(w, 200, info)
}

// sessionCapabilities lists the capabilities the account can use: content,
// SEO, publishing, discussion and forms within the grant's language; the
// site-wide areas only for a grant that is not narrowed.
func sessionCapabilities(p access.Principal) []string {
	editorial := map[access.Capability]bool{
		access.Content: true, access.SEO: true, access.Publish: true, access.Discussion: true,
		access.View: true, access.OwnContent: true, access.Review: true, access.Trash: true, access.Comment: true,
	}
	gardenPlace := map[access.Capability]bool{access.Menus: true, access.Taxonomy: true, access.Downloads: true}
	usable := []string{}
	for _, name := range storage.CapabilityNames() {
		capability := access.Capability(name)
		switch {
		case editorial[capability] && p.Access.Anywhere(capability):
		case (capability == access.Forms || capability == access.Agents || capability == access.AdminBar) && p.Access.Anywhere(capability):
		case capability == access.Media && p.Access.AnyMedia():
		case gardenPlace[capability] && p.Access.AnyPlace(capability):
		case capability == access.Analytics && p.Access.Place(capability, storage.WholeSite):
		case !editorial[capability] && capability != access.Forms && capability != access.Agents && capability != access.AdminBar && capability != access.Media && !gardenPlace[capability] && capability != access.Analytics && p.Access.Site(capability):
		default:
			continue
		}
		usable = append(usable, name)
	}
	return usable
}

func (a *API) setSession(w http.ResponseWriter, token string, expires time.Time, age int) {
	http.SetCookie(w, &http.Cookie{Name: a.cookie, Value: token, Path: "/", HttpOnly: true, Secure: a.origin.Scheme == "https",
		SameSite: http.SameSiteStrictMode, Expires: expires, MaxAge: age})
}

func (a *API) signIn(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Code     string `json:"code"`
		// RecoveryCode stands in for an authenticator code, once.
		RecoveryCode string `json:"recovery_code"`
	}
	if !decode(w, r, &in, 8<<10) {
		return
	}
	if in.Code != "" && in.RecoveryCode != "" {
		problem(w, http.StatusUnprocessableEntity, "sign-in", "Send an authenticator code or a recovery code, not both.")
		return
	}
	// An allow-listed network skips the per-address limit; the account limit always applies.
	var source []string
	if client := httpserver.ClientIP(r); a.ipAccess == nil || !a.ipAccess.Allowed(client) {
		source = append(source, client.String())
	}
	ctx, device := a.signInDevice(r)
	var session access.Session
	var err error
	if in.RecoveryCode != "" {
		session, err = a.identity.SignInWithRecoveryCode(ctx, a.siteID, in.Username, in.Password, in.RecoveryCode, source...)
	} else {
		session, err = a.identity.SignInWithAuthenticator(ctx, a.siteID, in.Username, in.Password, in.Code, source...)
	}
	if limited, ok := errors.AsType[*access.RateLimitError](err); ok {
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(limited.RetryAfter.Seconds())))))
		problem(w, 429, "rate-limit", "Too many sign-in attempts. Try again later.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	p, err := a.identity.Authenticate(r.Context(), a.siteID, session.Token)
	if err != nil {
		failure(w, err)
		return
	}
	if prior, err := r.Cookie(a.cookie); err == nil && prior.Value != "" {
		if err := a.identity.Revoke(r.Context(), a.siteID, prior.Value); err != nil && !errors.Is(err, access.ErrCredentials) {
			failure(w, err)
			return
		}
	}
	a.setSession(w, session.Token, session.ExpiresAt, 0)
	// The session cookie comes first; the device cookie follows.
	if device != nil {
		http.SetCookie(w, device)
	}
	a.writeSession(w, r, p, session.Token)
}

func (a *API) signOut(w http.ResponseWriter, r *http.Request, _ access.Principal) {
	cookie, _ := r.Cookie(a.cookie)
	if err := a.identity.Revoke(r.Context(), a.siteID, cookie.Value); err != nil {
		failure(w, err)
		return
	}
	a.setSession(w, "", time.Unix(1, 0), -1)
	w.WriteHeader(204)
}

func scope(p access.Principal, need access.Capability) storage.EditorialScope {
	return storage.EditorialScope{SiteID: p.SiteID, Reach: p.Access.Reach(need)}
}

func scopeReach(p access.Principal, reach storage.Reach) storage.EditorialScope {
	return storage.EditorialScope{SiteID: p.SiteID, Reach: reach}
}

func (a *API) activeTraceEvery() uint64 {
	if a.liveOptions != nil {
		return a.liveOptions.Snapshot().TraceEvery
	}
	return a.traceEvery
}

func (a *API) diagnostics(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.CanUseDebugBar() {
		problem(w, 403, "forbidden", "Request traces require the debug_bar or settings capability.")
		return
	}
	if id := r.PathValue("id"); id != "" {
		traceID, err := uuid.Parse(id)
		if err != nil || traceID == uuid.Nil {
			problem(w, http.StatusBadRequest, "invalid", "A trace UUID is required.")
			return
		}
		// A diagnostics link belongs to its site and serving instance. Give
		// expired and unknown links the same response as a foreign trace.
		if a.traces != nil {
			if trace, found := a.traces.Get(a.siteID, traceID); found {
				writeJSON(w, http.StatusOK, trace)
				return
			}
		}
		problem(w, http.StatusNotFound, "not_found", "Trace unavailable.")
		return
	}
	const limit = 50
	query := r.URL.Query()
	view := query.Get("view")
	if len(query["view"]) > 1 || (view != "" && view != "full" && view != "summary") {
		problem(w, http.StatusBadRequest, "invalid", "Choose a single diagnostics view, full or summary.")
		return
	}
	if view == "summary" {
		// Expanding a row retrieves its private detail independently. The
		// initial desk request never needs the SQL or renderer arrays.
		list := []diagnostics.Summary{}
		if a.traces != nil {
			list = a.traces.LatestSummaries(a.siteID, limit)
		}
		writeJSON(w, http.StatusOK, map[string]any{"enabled": a.traces != nil && a.activeTraceEvery() > 0, "items": list})
		return
	}
	list := []diagnostics.Trace{}
	if a.traces != nil {
		list = a.traces.Latest(a.siteID, limit)
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": a.traces != nil && a.activeTraceEvery() > 0, "items": list})
}

func pageParams(w http.ResponseWriter, query url.Values) (uuid.UUID, int, bool) {
	var after uuid.UUID
	var err error
	limit := 50
	if value := query.Get("after"); value != "" {
		after, err = uuid.Parse(value)
		if err != nil || after == uuid.Nil {
			problem(w, 400, "cursor", "Invalid page cursor.")
			return after, 0, false
		}
	}
	if value := query.Get("limit"); value != "" {
		limit, err = strconv.Atoi(value)
		if err != nil || limit < 1 {
			problem(w, 400, "limit", "Invalid page size.")
			return after, 0, false
		}
	}
	return after, min(100, limit), true
}

func (a *API) list(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.ReadDraft) {
		problem(w, 403, "forbidden", "This account cannot read drafts.")
		return
	}
	a.sessionContentCollection(w, r, p, "listArticles")
}

func (a *API) types(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !readsSchemas(p) {
		problem(w, 403, "forbidden", "This account cannot read types.")
		return
	}
	after, limit, ok := pageParams(w, r.URL.Query())
	if !ok {
		return
	}
	reach := p.Access.Reach(access.ReadDraft).Union(p.Access.Reach(access.Settings)).Union(p.Access.Reach(access.Forms))
	items, err := a.store.EditorialTypes(r.Context(), scopeReach(p, reach), after, limit+1)
	if err != nil {
		failure(w, err)
		return
	}
	page := map[string]any{}
	if len(items) > limit {
		items = items[:limit]
		page["next"] = items[limit-1].TypeID
	}
	page["items"] = items
	writeJSON(w, 200, page)
}
