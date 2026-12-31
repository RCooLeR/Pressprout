package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/analytics"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/forms"
	"github.com/RCooLeR/Pressprout/internal/geoip"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/jobs"
	"github.com/RCooLeR/Pressprout/internal/mail"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/provideranalytics"
	"github.com/RCooLeR/Pressprout/internal/recaptcha"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/host/metadata"
)

func newsPublicationFlag() *cli.StringFlag {
	return &cli.StringFlag{Name: "news-publication-name", Usage: "Enable the Google News sitemap for core Posts under this publication name",
		Sources: cli.EnvVars("PRESSPROUT_NEWS_PUBLICATION_NAME")}
}

func publicCacheOptions(c *cli.Command) httpserver.PublicCacheOptions {
	return httpserver.PublicCacheOptions{
		MaxEntries: c.Int("html-cache-entries"), MaxBytes: c.Int("html-cache-bytes"), MaxEntryBytes: c.Int("html-cache-entry-bytes"),
		RenderSlots: c.Int("html-render-slots"), MaxFills: c.Int("html-cache-fills"), Disable: c.Bool("disable-html-cache"),
	}
}

func serveCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name: "serve", Usage: "Serve published pages and a separate operations endpoint",
		Flags: append([]cli.Flag{
			installedSiteFlag(), publicationHostFlag(),
			autoMigrateFlag(),
			&cli.StringFlag{Name: "aegrail-gate-state", Usage: "Aegrail Gate's private state file; without it the firewall lets every request through", Sources: cli.EnvVars("PRESSPROUT_AEGRAIL_GATE_STATE")},
			&cli.StringFlag{Name: "aegrail-gate-history-dir", Usage: "Private directory for Aegrail Gate request history and sanitized paths (defaults to sibling history/ dir)", Sources: cli.EnvVars("PRESSPROUT_AEGRAIL_GATE_HISTORY_DIR")},
			&cli.StringFlag{Name: "geoip-city-db", Usage: "Local MaxMind GeoLite2-City / GeoIP2-City / DB-IP City MMDB file for offline geolocation (defaults to <private-files-dir>/geoip/GeoLite2-City.mmdb when private-files-dir is set)", Sources: cli.EnvVars("PRESSPROUT_GEOIP_CITY_DB")},
			&cli.StringFlag{Name: "maxmind-license-key-file", Usage: "Private file containing the MaxMind license key for automatic GeoIP database updates (secret; non-secret settings live in the desk)", Sources: cli.EnvVars("PRESSPROUT_MAXMIND_LICENSE_KEY_FILE")},
			&cli.StringFlag{Name: "public-origin", Usage: "Public origin used for host matching and canonical URLs", Value: "http://localhost:8080", Sources: cli.EnvVars("PRESSPROUT_PUBLIC_ORIGIN")},
			&cli.BoolFlag{Name: "public-video-cors", Usage: "Allow configured public API origins to read published MP4 and WebVTT anonymously", Sources: cli.EnvVars("PRESSPROUT_PUBLIC_VIDEO_CORS")},
			&cli.StringSliceFlag{Name: "public-content-api-origin", Usage: "Allow anonymous public API browser reads from this HTTPS or loopback HTTP origin; repeat up to 32 times", Sources: cli.EnvVars("PRESSPROUT_PUBLIC_CONTENT_API_ORIGINS")},
			&cli.StringSliceFlag{Name: "public-form-origin", Usage: "Allow credential-free URL-encoded public form submissions with JSON responses from this HTTPS or loopback HTTP origin; repeat up to 32 times", Sources: cli.EnvVars("PRESSPROUT_PUBLIC_FORM_ORIGINS")},
			&cli.StringFlag{Name: "recaptcha-secret-file", Usage: "Private file with the Google reCAPTCHA v2 secret key that public forms verify tokens with (the site key is set in the desk)", Sources: cli.EnvVars("PRESSPROUT_RECAPTCHA_SECRET_FILE")},
			&cli.StringSliceFlag{Name: "public-discussion-origin", Usage: "Allow credential-free URL-encoded visitor comments with JSON responses from this HTTPS or loopback HTTP origin; repeat up to 32 times", Sources: cli.EnvVars("PRESSPROUT_PUBLIC_DISCUSSION_ORIGINS")},
			&cli.StringSliceFlag{Name: "llms-path", Usage: "Select a local published article route for /llms.txt (headless-api module); repeat up to 32 times"},
			&cli.StringFlag{Name: "search-fallback-locale", Usage: "Offer a link to search this language when another edition returns no articles", Sources: cli.EnvVars("PRESSPROUT_SEARCH_FALLBACK_LOCALE")},
			&cli.StringFlag{Name: "content-fallback-locale", Usage: "Offer this published edition for missing article translations", Sources: cli.EnvVars("PRESSPROUT_CONTENT_FALLBACK_LOCALE")},
			&cli.StringFlag{Name: "postmark-event-username", Usage: "Basic authentication username for the optional Postmark webhook", Sources: cli.EnvVars("PRESSPROUT_POSTMARK_EVENT_USERNAME")},
			&cli.StringFlag{Name: "postmark-event-password-file", Usage: "File with the independent Postmark webhook Basic password", Sources: cli.EnvVars("PRESSPROUT_POSTMARK_EVENT_PASSWORD_FILE")},
			&cli.StringFlag{Name: "listen", Usage: "Public HTTP listen address", Value: "127.0.0.1:8080", Sources: cli.EnvVars("PRESSPROUT_LISTEN")},
			&cli.StringFlag{Name: "ops-listen", Usage: "Operations HTTP listen address", Value: "127.0.0.1:8081", Sources: cli.EnvVars("PRESSPROUT_OPS_LISTEN")},
			&cli.StringSliceFlag{Name: "consent-region-proxy", Usage: "Immediate proxy address or CIDR trusted to overwrite consent country/subdivision headers; disabled by default", Sources: cli.EnvVars("PRESSPROUT_CONSENT_REGION_PROXIES")},
			&cli.StringSliceFlag{Name: "trusted-proxy", Usage: "Proxy address, CIDR, or private/docker trusted to append forwarding headers; repeat for each proxy network", Sources: cli.EnvVars("PRESSPROUT_TRUSTED_PROXIES")},
			&cli.StringFlag{Name: "client-ip-header", Usage: "Optional single-IP header from a trusted proxy: x-forwarded-for (default), x-real-ip, or cf-connecting-ip", Sources: cli.EnvVars("PRESSPROUT_CLIENT_IP_HEADER")},
			&cli.StringSliceFlag{Name: "analytics-exclude-ip", Usage: "Client IP address or CIDR excluded from first-party statistics, 404 monitoring and optional vendor tags; repeat or comma-separate", Sources: cli.EnvVars("PRESSPROUT_ANALYTICS_EXCLUDE_IPS")},
			&cli.BoolFlag{Name: "watch-theme", Usage: "Reload a selected local theme or prepared source on requests during development"},
			&cli.StringFlag{Name: "theme-dir", Usage: "Directory containing a trusted local theme", Sources: cli.EnvVars("PRESSPROUT_THEME_DIR")},
			&cli.StringFlag{Name: "theme-source", Usage: "Preview a prepared theme package and assets without installing (development)"},
			themesDirFlag(),
			privateFilesDirFlag(),
			downloadMirrorFlag(),
			&cli.IntFlag{Name: "html-cache-entries", Usage: "Article cache entries per process (zero uses Settings > Limits default of 1000)", Sources: cli.EnvVars("PRESSPROUT_HTML_CACHE_ENTRIES")},
			&cli.IntFlag{Name: "html-cache-bytes", Usage: "Article cache bytes per process (zero uses Settings > Limits default of 128 MiB)", Sources: cli.EnvVars("PRESSPROUT_HTML_CACHE_BYTES")},
			&cli.IntFlag{Name: "html-cache-entry-bytes", Usage: "Maximum cache entry size in bytes (zero uses Settings > Limits default of 1024 KiB)", Sources: cli.EnvVars("PRESSPROUT_HTML_CACHE_ENTRY_BYTES")},
			&cli.IntFlag{Name: "html-render-slots", Usage: "Simultaneous article renders (zero uses 8)", Sources: cli.EnvVars("PRESSPROUT_HTML_RENDER_SLOTS")},
			&cli.IntFlag{Name: "html-cache-fills", Usage: "Concurrent distinct cache fills (zero uses 64)", Sources: cli.EnvVars("PRESSPROUT_HTML_CACHE_FILLS")},
			&cli.BoolFlag{Name: "disable-html-cache", Usage: "Bypass the anonymous article cache", Sources: cli.EnvVars("PRESSPROUT_DISABLE_HTML_CACHE")},
			&cli.StringFlag{Name: "cache-epoch", Usage: "Installation tag for public cache keys", Sources: cli.EnvVars("PRESSPROUT_CACHE_EPOCH")},
			&cli.StringFlag{Name: "env", Usage: "Deployment environment label shown to signed-in staff (local, development, staging, production)", Sources: cli.EnvVars("PRESSPROUT_ENV")},
			&cli.Uint64Flag{Name: "trace-every", Value: 16, Usage: "Record one public trace per N requests, or zero to disable", Sources: cli.EnvVars("PRESSPROUT_TRACE_EVERY")},
			&cli.IntFlag{Name: "trace-capacity", Value: diagnostics.DefaultCapacity, Usage: "Maximum sampled requests retained per instance", Sources: cli.EnvVars("PRESSPROUT_TRACE_CAPACITY")},
			&cli.DurationFlag{Name: "trace-retention", Value: diagnostics.DefaultRetention, Usage: "How long a sampled request can be retrieved (1 to 1440 whole minutes)", Sources: cli.EnvVars("PRESSPROUT_TRACE_RETENTION")},
			&cli.StringFlag{Name: "download-grant-key-file", Usage: "File with 32 to 256 bytes of private key material for issuing download grants from the desk (the download grant key)",
				Sources: cli.EnvVars("PRESSPROUT_DOWNLOAD_GRANT_KEY_FILE")},
			&cli.StringFlag{Name: "backup-dir", Usage: "Local folder of backup bundles whose manifests the desk lists and where desk/MCP backups are created", Sources: cli.EnvVars("PRESSPROUT_BACKUP_DIR")},
			&cli.BoolFlag{Name: "backup-allow-download", Usage: "Allow site operators to download backup bundles as .tar.gz archives from the desk", Sources: cli.EnvVars("PRESSPROUT_BACKUP_ALLOW_DOWNLOAD")},
			&cli.StringFlag{Name: "import-dir", Usage: "Private folder for the uploads of desk import jobs until they finish (default: a folder in the system temp directory)", Sources: cli.EnvVars("PRESSPROUT_IMPORT_DIR")},
			&cli.StringFlag{Name: "ai-text-model", Usage: "Locally installed Ollama model for editorial suggestions", Sources: cli.EnvVars("PRESSPROUT_AI_TEXT_MODEL")},

			&cli.StringFlag{Name: "remote-mcp-config-file", Usage: "Validated remote MCP public client configuration file", Sources: cli.EnvVars("PRESSPROUT_REMOTE_MCP_CONFIG_FILE")},
			&cli.BoolFlag{Name: "remote-mcp-allow-loopback-http", Usage: "Permit remote MCP loopback HTTP for development only", Sources: cli.EnvVars("PRESSPROUT_REMOTE_MCP_ALLOW_LOOPBACK_HTTP")},
			&cli.StringFlag{Name: "ai-ollama-origin", Usage: "Origin of the Ollama server for editorial AI (default http://127.0.0.1:11434): plain HTTP on loopback, a private network or a single-label container name such as ollama, else HTTPS", Sources: cli.EnvVars("PRESSPROUT_AI_OLLAMA_ORIGIN")},
			&cli.StringFlag{Name: "ai-ollama-key-file", Usage: "Private file with a bearer key for ai-ollama-origin, such as an Llm gateway llmk_ key", Sources: cli.EnvVars("PRESSPROUT_AI_OLLAMA_KEY_FILE")},
			&cli.StringFlag{Name: "ai-image-model-file", Usage: "JSON model recipe and component selections for the local image generator", Sources: cli.EnvVars("PRESSPROUT_AI_IMAGE_MODEL_FILE")},
			&cli.StringFlag{Name: "ai-image-provider-id", Usage: "Stable UUID identifying the image daemon shared by this site's workers", Sources: cli.EnvVars("PRESSPROUT_AI_IMAGE_PROVIDER_ID")},
			&cli.StringFlag{Name: "ai-image-origin", Usage: "Origin of the stable-diffusion.cpp server (default http://127.0.0.1:1234): plain HTTP on loopback, a private network or a single-label container name such as ollama, else HTTPS", Sources: cli.EnvVars("PRESSPROUT_AI_IMAGE_ORIGIN")},
			&cli.StringFlag{Name: "ai-image-key-file", Usage: "Private file with a bearer key for ai-image-origin", Sources: cli.EnvVars("PRESSPROUT_AI_IMAGE_KEY_FILE")},
			&cli.IntFlag{Name: "ai-image-daily-limit", Usage: "Maximum new image requests per site per UTC day", Value: 10, Sources: cli.EnvVars("PRESSPROUT_AI_IMAGE_DAILY_LIMIT")},

			&cli.StringFlag{Name: "wordpress-feed-source", Usage: "Serve the imported WordPress main RSS2 and Atom subscriptions for this source key", Sources: cli.EnvVars("PRESSPROUT_WORDPRESS_FEED_SOURCE")},
			wordPressEventFeedSourceFlag(), wordPressEventFeedBaseFlag(),
			newsPublicationFlag(),
			&cli.StringFlag{Name: "wordpress-feed-base", Usage: "Original WordPress site path for article subscriptions (defaults to /)", Sources: cli.EnvVars("PRESSPROUT_WORDPRESS_FEED_BASE")},
			&cli.StringFlag{Name: "admin-origin", Usage: "Enable /admin/ on the given origin or 'public' for the public site", Sources: cli.EnvVars("PRESSPROUT_ADMIN_ORIGIN")},
			&cli.StringFlag{Name: "oidc-config-file", Usage: "Private JSON settings for the desk's optional OpenID Connect provider", Sources: cli.EnvVars("PRESSPROUT_OIDC_CONFIG_FILE")},
			accountRecoveryKeyFlag(),
			&cli.StringFlag{Name: "authenticator-key-file", Usage: "File containing a base64 AES-256 key for local authenticator enrollment", Sources: cli.EnvVars("PRESSPROUT_AUTHENTICATOR_KEY_FILE")},
			breachedPasswordsFlag(),
			&cli.StringFlag{Name: "account-recovery-from", Usage: "Sender mailbox for password reset emails", Sources: cli.EnvVars("PRESSPROUT_ACCOUNT_RECOVERY_FROM")},
			&cli.StringFlag{Name: "mail-from", Usage: "Sender mailbox for test messages from the desk (defaults to account-recovery-from)", Sources: cli.EnvVars("PRESSPROUT_MAIL_FROM")},
			mailSecretsDirFlag(),
			&cli.StringFlag{Name: "preview-origin", Usage: "Enable private /preview/ links on the given origin or 'public' for the public site (requires the desk)", Sources: cli.EnvVars("PRESSPROUT_PREVIEW_ORIGIN")},
			&cli.StringFlag{Name: "public-content-security-policy", Usage: "Optional Content-Security-Policy header for ordinary public pages", Sources: cli.EnvVars("PRESSPROUT_PUBLIC_CONTENT_SECURITY_POLICY")},
		}, searchFlags()...),
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.IsSet("breached-passwords-file") || (c.String("breached-passwords-file") != "" && access.BreachedPasswordsList() == nil) {
				if err := configureBreachedPasswords(c.String("breached-passwords-file")); err != nil {
					return err
				}
			}
			cache := publicCacheOptions(c)
			if err := cache.Validate(); err != nil {
				return err
			}
			if err := httpserver.ValidateAgentDiscovery(c.StringSlice("llms-path")); err != nil {
				return err
			}
			if err := httpserver.ValidateContentAPIOrigins(c.StringSlice("public-content-api-origin")); err != nil {
				return err
			}
			if err := forms.ValidateOrigins(c.StringSlice("public-form-origin")); err != nil {
				return err
			}
			if _, err := httpserver.NewVisitorCommandOrigins("public-discussion-origin", c.StringSlice("public-discussion-origin")); err != nil {
				return err
			}
			if err := validateDevelopmentTheme(c.String("theme-dir"), c.String("theme-source"), c.Bool("watch-theme")); err != nil {
				return err
			}
			capacity, retention := c.Int("trace-capacity"), c.Duration("trace-retention")
			if capacity < 1 || capacity > diagnostics.MaxCapacity {
				return fmt.Errorf("trace-capacity must be between 1 and %d", diagnostics.MaxCapacity)
			}
			if retention%time.Minute != 0 || retention < storage.MinTraceRetentionMinutes*time.Minute || retention > storage.MaxTraceRetentionMinutes*time.Minute {
				return fmt.Errorf("trace-retention must be between %d and %d whole minutes", storage.MinTraceRetentionMinutes, storage.MaxTraceRetentionMinutes)
			}
			if c.String("listen") == "" || c.String("ops-listen") == "" {
				return errors.New("listen and ops-listen must each specify a TCP address")
			}
			environment := strings.ToLower(strings.TrimSpace(c.String("env")))
			switch environment {
			case "", "local", "development", "staging", "production":
			default:
				return fmt.Errorf("env must be local, development, staging or production, got %q", environment)
			}
			logStore := diagnostics.NewLogStore(diagnostics.DefaultLogCapacity)
			restoreLogger := installDiagnosticsLogger(logStore)
			defer restoreLogger()
			proxies, err := httpserver.ParseTrustedProxies(c.StringSlice("trusted-proxy"))
			if err != nil {
				return err
			}
			clientIPHeader, err := httpserver.ParseClientIPHeader(c.String("client-ip-header"))
			if err != nil {
				return err
			}
			envExcludedIPs, _, err := storage.ParseAnalyticsExcludedIPs(strings.Join(c.StringSlice("analytics-exclude-ip"), "\n"))
			if err != nil {
				return fmt.Errorf("analytics-exclude-ip: %w", err)
			}
			proxyConfig := httpserver.NewDynamicProxyConfig(proxies, clientIPHeader)
			resolveClientIP := proxyConfig.Resolve
			geoDBPath := c.String("geoip-city-db")
			privateFilesDir := c.String("private-files-dir")
			maxMindKeyFile := c.String("maxmind-license-key-file")
			geoKeyWritable := false
			if geoDBPath == "" && privateFilesDir != "" {
				geoDBPath = filepath.Join(privateFilesDir, "geoip", geoip.DefaultEdition+".mmdb")
			}
			if maxMindKeyFile == "" && privateFilesDir != "" {
				maxMindKeyFile = filepath.Join(privateFilesDir, "geoip", "maxmind.license-key")
				geoKeyWritable = true
			}
			var geoDB *geoip.Database
			if geoDBPath != "" {
				if c.String("geoip-city-db") != "" && maxMindKeyFile == "" {
					var err error
					geoDB, err = geoip.Open(geoDBPath)
					if err != nil {
						return fmt.Errorf("geoip-city-db: %w", err)
					}
				} else {
					geoDB = geoip.NewDatabase(geoDBPath)
				}
			}
			consentRegions, err := newConsentRegionResolverWithGeoIP(c.StringSlice("consent-region-proxy"), geoDB)
			if err != nil {
				return err
			}
			recoveryFrom := c.String("account-recovery-from")
			if c.IsSet("account-recovery-from") || c.IsSet("account-recovery-key-file") {
				if !c.IsSet("account-recovery-key-file") || !storage.ValidMailAddress(recoveryFrom) || c.String("admin-origin") == "" {
					return errors.New("account recovery requires admin-origin, account-recovery-key-file and a valid account-recovery-from mailbox")
				}
			}
			mailFrom := c.String("mail-from")
			if mailFrom == "" {
				mailFrom = recoveryFrom
			} else if !storage.ValidMailAddress(mailFrom) {
				return errors.New("mail-from must be a bare mailbox")
			}
			recoveryKey, err := accountRecoveryKey(c)
			if err != nil {
				return err
			}
			dbEngine, dbDSN, err := databaseConfig(c)
			if err != nil {
				return err
			}
			if err := applyPendingMigrations(ctx, c, commandRegistry(c)); err != nil {
				return err
			}
			store, err := openCommandStore(ctx, c)
			if err != nil {
				return err
			}
			defer store.Close()

			epoch, err := store.RuntimeEpoch(ctx)
			if err != nil {
				return err
			}
			if err = store.CheckSchema(ctx); err != nil {
				return err
			}
			if err := prepareWebhookSecrets(ctx, c, store); err != nil {
				return err
			}
			siteID, hostID, err := publicationIdentity(ctx, c, store)
			if err != nil {
				return err
			}
			activeLimits := storage.DefaultLimitsSettings()
			if savedLimits, limErr := store.ReadLimitsSettings(ctx, siteID); limErr != nil {
				slog.WarnContext(ctx, "could not read site limits; using defaults", "error", limErr)
			} else if savedLimits.Version > 0 {
				activeLimits = savedLimits
			} else {
				candidate := activeLimits
				if c.IsSet("ai-image-daily-limit") {
					candidate.AIImageDailyLimit = c.Int("ai-image-daily-limit")
				}
				if c.IsSet("html-cache-entries") && c.Int("html-cache-entries") > 0 {
					candidate.HTMLCacheMaxEntries = c.Int("html-cache-entries")
				}
				if c.IsSet("html-cache-bytes") && c.Int("html-cache-bytes") > 0 {
					candidate.HTMLCacheMaxMiB = max(1, c.Int("html-cache-bytes")>>20)
				}
				if c.IsSet("html-cache-entry-bytes") && c.Int("html-cache-entry-bytes") > 0 {
					candidate.HTMLCacheMaxEntryKiB = max(1, c.Int("html-cache-entry-bytes")>>10)
				}
				validated, valErr := storage.ValidateLimitsSettings(candidate)
				if valErr != nil {
					return fmt.Errorf("invalid CLI limit flag values: %w", valErr)
				}
				activeLimits = validated
			}
			store.SetLimits(activeLimits)
			downloads.ConfigurePublicImageVariants(activeLimits.ImageVariantCacheEntries, activeLimits.ImageVariantCacheBytes(), activeLimits.ImageQuality)
			if activeLimits.Version > 0 || !c.IsSet("html-cache-entries") {
				cache.MaxEntries = activeLimits.HTMLCacheMaxEntries
			}
			if activeLimits.Version > 0 || !c.IsSet("html-cache-bytes") {
				cache.MaxBytes = activeLimits.HTMLCacheMaxBytes()
			}
			if activeLimits.Version > 0 || !c.IsSet("html-cache-entry-bytes") {
				cache.MaxEntryBytes = activeLimits.HTMLCacheMaxEntryBytes()
			}
			var postmarkEvents http.Handler
			username, passwordFile := c.String("postmark-event-username"), c.String("postmark-event-password-file")
			if username != "" || passwordFile != "" {
				if username == "" || passwordFile == "" || c.String("postmark-event-key-file") == "" {
					return errors.New("Postmark event hook requires username, password file and event key file")
				}
				key, err := mail.LoadPostmarkEventKey(c.String("postmark-event-key-file"))
				if err != nil {
					return err
				}
				if _, err := mail.PostmarkAuthFingerprintFromFile(username, passwordFile); err != nil {
					return err
				}
				postmarkEvents = &mail.PostmarkEventHandler{Store: store, SiteID: siteID, Username: username, PasswordFile: passwordFile, Key: key}
			}
			registry := commandRegistry(c)
			if err = checkActiveModules(ctx, store, registry); err != nil {
				return err
			}
			ready := func(ctx context.Context) error {
				if err := store.CheckReady(ctx); err != nil {
					return err
				}
				plans, err := activeModulePlans(ctx, store, registry)
				if err != nil {
					return err
				}
				return store.CheckModuleHistory(ctx, plans)
			}
			cacheTag := c.String("cache-epoch")
			if epoch != uuid.Nil {
				// Operator rotations and the destination's permanent restore epoch
				// must both participate in validators on every service instance.
				if len(cacheTag) > 128 {
					return errors.New("cache epoch exceeds 128 bytes")
				}
				cacheTag = fmt.Sprintf("%x", sha256.Sum256([]byte(epoch.String()+"/"+cacheTag)))
			}
			// The 404 monitor, excluded IPs and site statistics follow the desk settings
			// (Analytics › Analytics settings), both on by default.
			recorder := httpserver.NewNotFoundRecorder(store)
			statistics := analytics.NewRecorder(store)
			analyticsExclusions, err := analytics.NewExclusionFilter(envExcludedIPs, func(ctx context.Context) (string, error) {
				setting, err := store.GetAnalyticsSetting(ctx, siteID)
				if err != nil {
					return "", err
				}
				return setting.ExcludedIPs, nil
			})
			if err != nil {
				return fmt.Errorf("analytics-exclude-ip: %w", err)
			}
			if err := analyticsExclusions.Refresh(ctx); err != nil {
				slog.WarnContext(ctx, "could not load site analytics IP exclusions; using server defaults", "error", err)
			}
			statistics.SetExclusions(analyticsExclusions, resolveClientIP)
			var grantKey []byte
			if path := c.String("download-grant-key-file"); path != "" {
				key, err := readBoundedTextFile(path, 256)
				if err != nil || len(key) < 32 {
					return errors.New("read the download grant key file: it holds 32 to 256 bytes")
				}
				grantKey = []byte(key)
			}
			// Without the secret, forms keep working until the Desk turns reCAPTCHA on; then
			// every submission is refused until a secret is configured.
			var formCheck *recaptcha.Verifier
			if path := c.String("recaptcha-secret-file"); path != "" {
				secret, err := recaptcha.ReadSecretFile(path)
				if err != nil {
					return fmt.Errorf("recaptcha-secret-file: %w", err)
				}
				formCheck = recaptcha.New(secret)
			}
			images, err := configuredImageGeneration(c, store, siteID)
			if err != nil {
				return err
			}
			search, index, err := configuredSearch(c, store, epoch)
			if err != nil {
				return err
			}
			if index != nil {
				defer index.Close()
			}
			mirror, err := configuredDownloadMirror(c)
			if err != nil {
				return err
			}
			if c.String("aegrail-gate-state") != "" && c.String("admin-origin") == "" {
				return errors.New("Aegrail Gate requires admin-origin for policy management")
			}
			securityGate, err := configuredGate(c.String("aegrail-gate-state"), c.String("aegrail-gate-history-dir"), siteID.String())
			if err != nil {
				return err
			}
			defer closeGate(securityGate)
			publicOrigin := c.String("public-origin")
			featureOrigin := func(flag string) string {
				if value := c.String(flag); value != "public" {
					return value
				}
				return publicOrigin
			}
			adminOrigin := featureOrigin("admin-origin")
			setGateDeployment(securityGate, siteID.String(), publicOrigin, c.String("listen"), adminOrigin, c.StringSlice("trusted-proxy"))
			ipAccess := siteIPAccess(store, siteID)
			if err := ipAccess.Refresh(ctx); err != nil {
				return fmt.Errorf("load the site's IP lists: %w", err)
			}
			securityEvents := securityEventRecorder(store, siteID, ipAccess)
			go securityEvents.Run(ctx, func(err error) {
				slog.WarnContext(ctx, "could not record security events", "error", err)
			})
			var geoUpdater *geoip.Updater
			if geoDB != nil {
				geoSettings, geoErr := store.ReadGeoIPSettings(ctx, siteID)
				if geoErr != nil {
					slog.WarnContext(ctx, "could not read GeoIP update settings", "error", geoErr)
					geoSettings = storage.DefaultGeoIPSettings()
				}
				geoUpdater, err = geoip.NewUpdater(geoDB, geoip.UpdaterConfig{
					Enabled:        false,
					AccountID:      geoSettings.AccountID,
					LicenseKeyFile: maxMindKeyFile,
					Edition:        geoSettings.Edition,
					Interval:       time.Duration(geoSettings.IntervalHours) * time.Hour,
				})
				if err != nil {
					slog.WarnContext(ctx, "could not initialize GeoIP updater", "error", err)
				} else {
					if geoSettings.AutoUpdate && geoUpdater.LicenseKeyConfigured() {
						_ = geoUpdater.Configure(geoip.UpdaterConfig{
							Enabled:   true,
							AccountID: geoSettings.AccountID,
							Edition:   geoSettings.Edition,
							Interval:  time.Duration(geoSettings.IntervalHours) * time.Hour,
						})
					}
					go geoUpdater.Run(ctx)
				}
			}
			envOpDefaults := storage.OperationalSettings{
				TrustedProxies:              strings.Join(c.StringSlice("trusted-proxy"), "\n"),
				ClientIPHeader:              strings.ToLower(strings.TrimSpace(c.String("client-ip-header"))),
				NewsPublicationName:         c.String("news-publication-name"),
				SearchFallbackLocale:        c.String("search-fallback-locale"),
				ContentFallbackLocale:       c.String("content-fallback-locale"),
				TraceEvery:                  int(c.Uint64("trace-every")),
				TraceRetentionMinutes:       int(retention / time.Minute),
				BackupAllowDownload:         c.Bool("backup-allow-download"),
				PublicContentSecurityPolicy: strings.TrimSpace(c.String("public-content-security-policy")),
			}
			if _, err := storage.ValidateOperationalSettings(envOpDefaults); err != nil {
				return fmt.Errorf("operational settings flags: %w", err)
			}
			activeOp := envOpDefaults
			if savedOp, opErr := store.ReadOperationalSettings(ctx, siteID); opErr != nil {
				slog.WarnContext(ctx, "could not read operational settings; using server defaults", "error", opErr)
			} else if savedOp.Version > 0 {
				activeOp = savedOp
				var savedProxyLines []string
				for line := range strings.FieldsFuncSeq(savedOp.TrustedProxies, func(r rune) bool { return r == '\n' || r == '\r' || r == ',' }) {
					if v := strings.TrimSpace(line); v != "" {
						savedProxyLines = append(savedProxyLines, v)
					}
				}
				if p, err := httpserver.ParseTrustedProxies(savedProxyLines); err == nil {
					if h, err := httpserver.ParseClientIPHeader(savedOp.ClientIPHeader); err == nil {
						proxyConfig.Update(p, h)
					}
				}
			}
			jobPool := jobs.NewPool(store, siteID, "")
			if err := modules.RegisterPoolJobs(ctx, registry, store, siteID, jobPool); err != nil {
				return err
			}
			var cacheCtrl httpserver.CacheController
			var mcpServer *remotemcp.Server
			var applyOperational func(storage.OperationalSettings)
			var applyLimits func(storage.LimitsSettings)
			var providerAnalytics *provideranalytics.Service
			hooks, _ := c.Root().Metadata[metadataKey].(metadata.Hooks)
			public, err := newSiteHandler(ctx, siteID, hostID, store, registry, siteConfig{adminBundle: commandAdminBundle(c), gate: securityGate, gatePeer: func(r *http.Request) string { return resolveClientIP(r).String() },
				metadata: hooks, pages: commandPages(c),
				logs:     logStore, jobPool: jobPool, environment: environment, onCacheController: func(cc httpserver.CacheController) { cacheCtrl = cc }, onRemoteMCP: func(rm *remotemcp.Server) { mcpServer = rm }, onOperationalApplier: func(fn func(storage.OperationalSettings)) { applyOperational = fn }, onLimitsApplier: func(fn func(storage.LimitsSettings)) { applyLimits = fn }, onProviderAnalytics: func(pa *provideranalytics.Service) { providerAnalytics = pa },
				ipAccess: ipAccess, securityEvents: securityEvents, clientAddr: resolveClientIP, trustedProxies: proxies, proxyConfig: proxyConfig, operationalEnvDefaults: envOpDefaults, geoIP: geoDB, geoIPUpdater: geoUpdater, geoIPLicenseKeyFile: maxMindKeyFile, geoIPLicenseKeyWritable: geoKeyWritable, consentRegionResolver: consentRegions, public: publicOrigin, admin: adminOrigin, hybridSearch: search, postmarkEvents: postmarkEvents,
				searchFallbackLocale:    activeOp.SearchFallbackLocale,
				publicVideoCORS:         c.Bool("public-video-cors"),
				publicContentAPIOrigins: c.StringSlice("public-content-api-origin"),
				publicFormOrigins:       c.StringSlice("public-form-origin"),
				recaptcha:               formCheck,
				publicDiscussionOrigins: c.StringSlice("public-discussion-origin"),
				llmsPaths:               c.StringSlice("llms-path"),
				moduleConfig: moduleServerConfig{
					"private-files-dir":      c.String("private-files-dir") != "",
					"remote-mcp-config-file": adminOrigin != "", "ai-text-model": c.String("ai-text-model") != "",
					"ai-image-model-file": images != nil, "search-vector-dsn-file": search != nil, "oidc-config-file": c.String("oidc-config-file") != "",
					"aegrail-gate-state": securityGate != nil,
				},
				contentFallbackLocale: activeOp.ContentFallbackLocale,
				newsPublicationName:   activeOp.NewsPublicationName,
				maintenanceMode:             activeOp.MaintenanceMode,
				maintenanceMessage:          activeOp.MaintenanceMessage,
				publicContentSecurityPolicy: activeOp.PublicContentSecurityPolicy,
				preview:               featureOrigin("preview-origin"), themeDir: c.String("theme-dir"), themeSource: c.String("theme-source"), watchTheme: c.Bool("watch-theme"), themesDir: c.String("themes-dir"), privateFiles: c.String("private-files-dir"),
				downloadMirror: mirror, cacheEpoch: cacheTag, publicCache: cache, traceEvery: uint64(max(0, activeOp.TraceEvery)), traceCapacity: capacity, traceRetention: time.Duration(max(1, activeOp.TraceRetentionMinutes)) * time.Minute, notFoundRecorder: recorder, analytics: statistics, analyticsExclusions: analyticsExclusions, downloadGrantKey: grantKey, backupDir: c.String("backup-dir"), backupAllowDownload: activeOp.BackupAllowDownload, dbEngine: dbEngine, dbDSN: dbDSN, importDir: c.String("import-dir"),
				aiModel:             c.String("ai-text-model"),
				wordpressFeedSource: c.String("wordpress-feed-source"), wordpressFeedBase: c.String("wordpress-feed-base"),
				wordpressEventFeedSource: c.String("wordpress-event-feed-source"), wordpressEventFeedBase: c.String("wordpress-event-feed-base"),
				aiOrigin: c.String("ai-ollama-origin"), aiKeyFile: c.String("ai-ollama-key-file"), imageGeneration: images, remoteMCPFile: c.String("remote-mcp-config-file"), remoteMCPLoopback: c.Bool("remote-mcp-allow-loopback-http"),
				authenticatorKeyFile: c.String("authenticator-key-file"), recoveryKey: recoveryKey, recoveryFrom: recoveryFrom, mailFrom: mailFrom, mailSecretsDir: c.String("mail-secrets-dir"), oidcFile: c.String("oidc-config-file")})
			if err != nil {
				return err
			}
			httpMetrics := &httpRequestMetrics{}
			public = httpMetrics.wrap(proxyConfig.Handler(public))
			var config net.ListenConfig
			pub, err := config.Listen(ctx, "tcp", c.String("listen"))
			if err != nil {
				return fmt.Errorf("listen for public HTTP: %w", err)
			}
			defer pub.Close()
			ops, err := config.Listen(ctx, "tcp", c.String("ops-listen"))
			if err != nil {
				return fmt.Errorf("listen for operations HTTP: %w", err)
			}
			defer ops.Close()
			if _, err = fmt.Fprintf(output, "Public HTTP listening on %s\nOperations HTTP listening on %s\n", pub.Addr(), ops.Addr()); err != nil {
				return err
			}
			if images != nil {
				// The worker may have an acknowledgement to persist during shutdown.
				// Join it before closing the shared database connection.
				work, stop := context.WithCancel(ctx)
				done := make(chan struct{})
				go func() { defer close(done); images.Run(work) }()
				defer func() { stop(); <-done }()
			}
			// Run the durable job queue pool automatically out of the box alongside HTTP serving.
			poolCtx, stopPool := context.WithCancel(ctx)
			poolDone := make(chan struct{})
			go func() { defer close(poolDone); jobPool.Run(poolCtx) }()
			defer func() { stopPool(); <-poolDone }()

			// Keep operational settings (maintenance mode, proxies, trace retention,
			// backup downloads) synchronized across multiple serving processes.
			if applyOperational != nil {
				syncCtx, stopSync := context.WithCancel(ctx)
				syncDone := make(chan struct{})
				go func() {
					defer close(syncDone)
					runOperationalSettingsSync(syncCtx, store.ReadOperationalSettings, siteID, activeOp.Version, 5*time.Second, applyOperational)
				}()
				defer func() { stopSync(); <-syncDone }()
			}

			// Keep configurable site limits synchronized across multiple serving processes.
			if applyLimits != nil {
				limSyncCtx, stopLimSync := context.WithCancel(ctx)
				limSyncDone := make(chan struct{})
				go func() {
					defer close(limSyncDone)
					runLimitsSettingsSync(limSyncCtx, store.ReadLimitsSettings, siteID, activeLimits.Version, 5*time.Second, applyLimits)
				}()
				defer func() { stopLimSync(); <-limSyncDone }()
			}

			// Periodically refresh stale Google (GA4 / Search Console) and Bing
			// Webmaster caches so /metrics stays current without waiting for a Desk visit.
			if providerAnalytics != nil {
				provCtx, stopProv := context.WithCancel(ctx)
				provDone := make(chan struct{})
				go func() {
					defer close(provDone)
					runProviderMetricsRefresh(provCtx, providerAnalytics, siteID, publicOrigin)
				}()
				defer func() { stopProv(); <-provDone }()
			}

			// Requests draining after a shutdown signal can still return a page or
			// a 404. Keep the recorders alive until the HTTP servers finish, and the
			// store open until their final batches have reached the database.
			recording, stopRecording := context.WithCancel(context.WithoutCancel(ctx))
			flushed := make(chan error, 2)
			go func() { flushed <- statistics.Run(recording) }()
			go func() { flushed <- recorder.Run(recording) }()
			serveErr := runServers(ctx, pub, public, ops, operationsHandler(ready, metricsSources{
				store:        store,
				siteID:       siteID,
				hostID:       hostID,
				publicOrigin: publicOrigin,
				environment:  environment,
				cache:        cacheCtrl,
				logs:         logStore,
				mcp:          mcpServer,
				http:         httpMetrics,
				analytics:    statistics,
				notFound:     recorder,
			}))
			stopRecording()
			for range 2 {
				serveErr = errors.Join(serveErr, <-flushed)
			}
			return serveErr
		},
	}
}

type httpRequestMetrics struct {
	requestsTotal atomic.Int64
	durationNanos atomic.Int64
	bucket10ms    atomic.Int64
	bucket50ms    atomic.Int64
	bucket250ms   atomic.Int64
	bucket1s      atomic.Int64
	bucket5s      atomic.Int64
	bucketInf     atomic.Int64
}

func (m *httpRequestMetrics) wrap(next http.Handler) http.Handler {
	if m == nil || next == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		next.ServeHTTP(w, r)
		m.observe(time.Since(started))
	})
}

func (m *httpRequestMetrics) observe(d time.Duration) {
	m.requestsTotal.Add(1)
	m.durationNanos.Add(d.Nanoseconds())
	if d <= 10*time.Millisecond {
		m.bucket10ms.Add(1)
	}
	if d <= 50*time.Millisecond {
		m.bucket50ms.Add(1)
	}
	if d <= 250*time.Millisecond {
		m.bucket250ms.Add(1)
	}
	if d <= time.Second {
		m.bucket1s.Add(1)
	}
	if d <= 5*time.Second {
		m.bucket5s.Add(1)
	}
	m.bucketInf.Add(1)
}

func runOperationalSettingsSync(
	ctx context.Context,
	read func(context.Context, uuid.UUID) (storage.OperationalSettings, error),
	siteID uuid.UUID,
	initialVersion int64,
	interval time.Duration,
	apply func(storage.OperationalSettings),
) {
	if read == nil || apply == nil || siteID == uuid.Nil || interval <= 0 {
		return
	}
	lastVersion := initialVersion
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			rCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			saved, err := read(rCtx, siteID)
			cancel()
			if err != nil {
				continue
			}
			if saved.Version > lastVersion {
				lastVersion = saved.Version
				apply(saved)
			}
		}
	}
}

func runLimitsSettingsSync(
	ctx context.Context,
	read func(context.Context, uuid.UUID) (storage.LimitsSettings, error),
	siteID uuid.UUID,
	initialVersion int64,
	interval time.Duration,
	apply func(storage.LimitsSettings),
) {
	if read == nil || apply == nil || siteID == uuid.Nil || interval <= 0 {
		return
	}
	lastVersion := initialVersion
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			rCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			saved, err := read(rCtx, siteID)
			cancel()
			if err != nil {
				continue
			}
			if saved.Version > lastVersion {
				lastVersion = saved.Version
				apply(saved)
			}
		}
	}
}

type metricsSources struct {
	store          *storage.Store
	siteID         uuid.UUID
	hostID         uuid.UUID
	publicOrigin   string
	environment    string
	cache          httpserver.CacheController
	logs           *diagnostics.LogStore
	mcp            *remotemcp.Server
	http           *httpRequestMetrics
	analytics      *analytics.Recorder
	notFound       *httpserver.NotFoundRecorder
	analyticsCache *analyticsMetricsCache
}

func operationsHandler(ready func(context.Context) error, sources ...metricsSources) http.Handler {
	var src metricsSources
	if len(sources) > 0 {
		src = sources[0]
	}
	if src.analyticsCache == nil && src.store != nil && src.siteID != uuid.Nil {
		src.analyticsCache = newAnalyticsMetricsCache(src.store, src.siteID, src.hostID)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if r.Method == http.MethodGet {
			io.WriteString(w, "ok\n")
		}
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := ready(ctx); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			if r.Method == http.MethodGet {
				io.WriteString(w, "not ready\n")
			}
			return
		}
		if r.Method == http.MethodGet {
			io.WriteString(w, "ready\n")
		}
	})
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		if r.Method != http.MethodGet {
			return
		}
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		fmt.Fprintf(w, "# TYPE pressprout_go_goroutines gauge\npressprout_go_goroutines %d\n", runtime.NumGoroutine())
		fmt.Fprintf(w, "# TYPE pressprout_go_mem_alloc_bytes gauge\npressprout_go_mem_alloc_bytes %d\n", mem.Alloc)
		if src.store != nil {
			db := src.store.DBStats()
			fmt.Fprintf(w, "# TYPE pressprout_db_open_connections gauge\npressprout_db_open_connections %d\n", db.OpenConnections)
			fmt.Fprintf(w, "# TYPE pressprout_db_in_use_connections gauge\npressprout_db_in_use_connections %d\n", db.InUse)
			fmt.Fprintf(w, "# TYPE pressprout_db_wait_count_total counter\npressprout_db_wait_count_total %d\n", db.WaitCount)
		}
		if src.cache != nil {
			cs := src.cache.CacheStats()
			fmt.Fprintf(w, "# TYPE pressprout_html_cache_hits_total counter\npressprout_html_cache_hits_total %d\n", cs.Hits)
			fmt.Fprintf(w, "# TYPE pressprout_html_cache_misses_total counter\npressprout_html_cache_misses_total %d\n", cs.Misses)
			fmt.Fprintf(w, "# TYPE pressprout_html_cache_coalesced_total counter\npressprout_html_cache_coalesced_total %d\n", cs.Coalesced)
			fmt.Fprintf(w, "# TYPE pressprout_html_cache_bypasses_total counter\npressprout_html_cache_bypasses_total %d\n", cs.Bypasses)
			fmt.Fprintf(w, "# TYPE pressprout_html_cache_evictions_total counter\npressprout_html_cache_evictions_total %d\n", cs.Evictions)
			fmt.Fprintf(w, "# TYPE pressprout_html_cache_entries gauge\npressprout_html_cache_entries %d\n", cs.Entries)
			fmt.Fprintf(w, "# TYPE pressprout_html_cache_bytes gauge\npressprout_html_cache_bytes %d\n", cs.Bytes)
		}
		if src.logs != nil {
			lc := src.logs.Counts()
			fmt.Fprintf(w, "# TYPE pressprout_log_warnings_total counter\npressprout_log_warnings_total %d\n", lc.TotalWarnings)
			fmt.Fprintf(w, "# TYPE pressprout_log_errors_total counter\npressprout_log_errors_total %d\n", lc.TotalErrors)
		}
		if src.mcp != nil {
			ms := src.mcp.Metrics()
			fmt.Fprintf(w, "# TYPE pressprout_mcp_calls_total counter\npressprout_mcp_calls_total %d\n", ms.CallsTotal)
			fmt.Fprintf(w, "# TYPE pressprout_mcp_errors_total counter\npressprout_mcp_errors_total %d\n", ms.ErrorsTotal)
		}
		if src.http != nil {
			count := src.http.requestsTotal.Load()
			sumSec := float64(src.http.durationNanos.Load()) / float64(time.Second)
			fmt.Fprintf(w, "# TYPE pressprout_http_request_duration_seconds histogram\n")
			fmt.Fprintf(w, "pressprout_http_request_duration_seconds_bucket{le=\"0.01\"} %d\n", src.http.bucket10ms.Load())
			fmt.Fprintf(w, "pressprout_http_request_duration_seconds_bucket{le=\"0.05\"} %d\n", src.http.bucket50ms.Load())
			fmt.Fprintf(w, "pressprout_http_request_duration_seconds_bucket{le=\"0.25\"} %d\n", src.http.bucket250ms.Load())
			fmt.Fprintf(w, "pressprout_http_request_duration_seconds_bucket{le=\"1\"} %d\n", src.http.bucket1s.Load())
			fmt.Fprintf(w, "pressprout_http_request_duration_seconds_bucket{le=\"5\"} %d\n", src.http.bucket5s.Load())
			fmt.Fprintf(w, "pressprout_http_request_duration_seconds_bucket{le=\"+Inf\"} %d\n", src.http.bucketInf.Load())
			fmt.Fprintf(w, "pressprout_http_request_duration_seconds_sum %.6f\n", sumSec)
			fmt.Fprintf(w, "pressprout_http_request_duration_seconds_count %d\n", count)
		}
		if src.store != nil && src.siteID != uuid.Nil {
			qCtx, qCancel := context.WithTimeout(r.Context(), 2*time.Second)
			ov, err := src.store.QueueOverview(qCtx, src.siteID)
			qCancel()
			if err == nil {
				fmt.Fprintf(w, "# TYPE pressprout_queue_jobs gauge\n")
				for _, q := range ov.Queues {
					fmt.Fprintf(w, "pressprout_queue_jobs{queue=%q,state=\"ready\"} %d\n", q.Queue, q.Ready)
					fmt.Fprintf(w, "pressprout_queue_jobs{queue=%q,state=\"delayed\"} %d\n", q.Queue, q.Delayed)
					fmt.Fprintf(w, "pressprout_queue_jobs{queue=%q,state=\"leased\"} %d\n", q.Queue, q.Leased)
					fmt.Fprintf(w, "pressprout_queue_jobs{queue=%q,state=\"failed\"} %d\n", q.Queue, q.Failed)
					fmt.Fprintf(w, "pressprout_queue_jobs{queue=%q,state=\"exhausted\"} %d\n", q.Queue, q.Exhausted)
				}
				fmt.Fprintf(w, "# TYPE pressprout_worker_heartbeats_active gauge\npressprout_worker_heartbeats_active %d\n", len(ov.Workers))
			}
		}
		writeAnalyticsMetrics(w, r.Context(), src.publicOrigin, src.environment, src.analytics, src.notFound, src.analyticsCache)
	})
	return mux
}

func runServers(ctx context.Context, public net.Listener, pages http.Handler, ops net.Listener, health http.Handler) error {
	server := func(handler http.Handler) *http.Server {
		return &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
			WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	}
	site, probes := server(pages), server(health)
	stopped := make(chan error, 2)
	go func() { stopped <- site.Serve(public) }()
	go func() { stopped <- probes.Serve(ops) }()

	var cause error
	select {
	case <-ctx.Done():
	case cause = <-stopped:
	}
	drain, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	drained := make(chan error, 2)
	for _, srv := range []*http.Server{site, probes} {
		go func() {
			err := srv.Shutdown(drain)
			if err != nil {
				err = errors.Join(err, srv.Close())
			}
			drained <- err
		}()
	}
	return errors.Join(cause, <-drained, <-drained)
}

func healthcheckCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name: "healthcheck", Usage: "Probe the running instance's readiness endpoint",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "url", Usage: "Readiness URL", Value: "http://127.0.0.1:8081/readyz", Sources: cli.EnvVars("PRESSPROUT_READINESS_URL")},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.NArg() != 0 {
				return errors.New("healthcheck accepts named flags only")
			}
			address, err := url.Parse(c.String("url"))
			if err != nil || (address.Scheme != "http" && address.Scheme != "https") || address.Hostname() == "" || address.User != nil || address.Fragment != "" {
				return errors.New("invalid readiness URL")
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, address.String(), nil)
			if err != nil {
				return errors.New("invalid readiness request")
			}
			client := &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			res, err := client.Do(req)
			if err != nil {
				return errors.New("readiness endpoint unavailable")
			}
			defer res.Body.Close()
			if res.StatusCode != http.StatusOK {
				return fmt.Errorf("readiness endpoint returned HTTP %d", res.StatusCode)
			}
			_, err = fmt.Fprintln(output, "Ready.")
			return err
		},
	}
}
