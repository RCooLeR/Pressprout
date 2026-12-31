package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// LimitRange describes the safe server-enforced floor, ceiling, and default of one limit.
type LimitRange struct {
	Min     int `json:"min"`
	Max     int `json:"max"`
	Default int `json:"default"`
}

// LimitsSettings stores configurable site-wide operational limits managed from
// Settings › Limits with server-enforced min/max guardrails.
type LimitsSettings struct {
	// Media, Images & Downloads
	MaxUploadMiB                 int `json:"max_upload_mib"`
	MaxImageMegapixels           int `json:"max_image_megapixels"`
	MaxImageEdgePx               int `json:"max_image_edge_px"`
	ImageQuality                 int `json:"image_quality"`
	MaxSVGKiB                    int `json:"max_svg_kib"`
	MaxDownloadPackageFiles      int `json:"max_download_package_files"`
	SignedDownloadLinkTTLMinutes int `json:"signed_download_link_ttl_minutes"`
	AIImageDailyLimit            int `json:"ai_image_daily_limit"`

	// Content, Navigation & Structure
	MaxArticleBlocks    int `json:"max_article_blocks"`
	MaxArticleBodyMiB   int `json:"max_article_body_mib"`
	MaxTermsPerRevision int `json:"max_terms_per_revision"`
	MaxMenuItems        int `json:"max_menu_items"`
	MaxMenuDepth        int `json:"max_menu_depth"`
	MaxPageTreeNodes    int `json:"max_page_tree_nodes"`
	MaxPageTreeDepth    int `json:"max_page_tree_depth"`
	MaxGardens          int `json:"max_gardens"`
	MaxAnnouncements    int `json:"max_announcements"`
	MaxBlockPatterns    int `json:"max_block_patterns"`

	// Publishing, Forms & Imports
	PreviewLinkTTLMinutes    int `json:"preview_link_ttl_minutes"`
	MaxCampaignMembers       int `json:"max_campaign_members"`
	MaxContentPackageItems   int `json:"max_content_package_items"`
	MaxWXRImportMiB          int `json:"max_wxr_import_mib"`
	MaxFormFields            int `json:"max_form_fields"`
	FormSubmissionsPerMinute int `json:"form_submissions_per_minute"`
	MaxPublicAPIPageSize     int `json:"max_public_api_page_size"`
	MaxSiteLocales           int `json:"max_site_locales"`

	// Agents, Remote MCP & API Keys
	MCPMaxConcurrentCalls    int `json:"mcp_max_concurrent_calls"`
	MCPRequestTimeoutSeconds int `json:"mcp_request_timeout_seconds"`
	MCPMaxUploadMiB          int `json:"mcp_max_upload_mib"`
	MCPMaxReadChunkKiB       int `json:"mcp_max_read_chunk_kib"`
	AgentInboxPerConnection  int `json:"agent_inbox_per_connection"`
	AgentInboxPerSite        int `json:"agent_inbox_per_site"`
	AgentRequestTTLDays      int `json:"agent_request_ttl_days"`
	AgentConnectionsPerUser  int `json:"agent_connections_per_user"`
	AgentMaxPreviewLinks     int `json:"agent_max_preview_links"`
	PersonalKeyMaxDays       int `json:"personal_key_max_days"`

	// Sessions, Security & Rate Limits
	DeskSessionHours           int `json:"desk_session_hours"`
	ArticlePasswordCookieHours int `json:"article_password_cookie_hours"`
	InvitationTTLHours         int `json:"invitation_ttl_hours"`
	PasswordResetTTLMinutes    int `json:"password_reset_ttl_minutes"`
	SignInWindowMinutes        int `json:"sign_in_window_minutes"`
	SignInAccountAttempts      int `json:"sign_in_account_attempts"`
	SignInSourceAttempts       int `json:"sign_in_source_attempts"`
	MaxIPRulesPerList          int `json:"max_ip_rules_per_list"`

	// Performance, Caching, SEO & Retention
	HTMLCacheMaxEntries          int `json:"html_cache_max_entries"`
	HTMLCacheMaxMiB              int `json:"html_cache_max_mib"`
	HTMLCacheMaxEntryKiB         int `json:"html_cache_max_entry_kib"`
	ImageVariantCacheEntries     int `json:"image_variant_cache_entries"`
	ImageVariantCacheMiB         int `json:"image_variant_cache_mib"`
	SEOOverviewScanLimit         int `json:"seo_overview_scan_limit"`
	AnalyticsRetentionDays       int `json:"analytics_retention_days"`
	AnalyticsSearchRetentionDays int `json:"analytics_search_retention_days"`
	AnalyticsTermThreshold       int `json:"analytics_term_threshold"`
	NotFoundRetentionDays        int `json:"not_found_retention_days"`
	SecurityEventRetentionDays   int `json:"security_event_retention_days"`
	JobRetentionDays             int `json:"job_retention_days"`
	RevisionKeepLatest           int `json:"revision_keep_latest"`
	RevisionKeepDays             int `json:"revision_keep_days"`

	Version   int64     `json:"version"`
	UpdatedAt time.Time `json:"updated_at,omitzero"`
}

// DefaultLimitsSettings returns the unsaved defaults (version 0).
func DefaultLimitsSettings() LimitsSettings {
	return LimitsSettings{
		// Media, Images & Downloads
		MaxUploadMiB:                 128,
		MaxImageMegapixels:           50,
		MaxImageEdgePx:               2560,
		ImageQuality:                 82,
		MaxSVGKiB:                    2048,
		MaxDownloadPackageFiles:      50,
		SignedDownloadLinkTTLMinutes: 15,
		AIImageDailyLimit:            10,

		// Content, Navigation & Structure
		MaxArticleBlocks:    1000,
		MaxArticleBodyMiB:   2,
		MaxTermsPerRevision: 50,
		MaxMenuItems:        300,
		MaxMenuDepth:        4,
		MaxPageTreeNodes:    5000,
		MaxPageTreeDepth:    8,
		MaxGardens:          64,
		MaxAnnouncements:    64,
		MaxBlockPatterns:    200,

		// Publishing, Forms & Imports
		PreviewLinkTTLMinutes:    60,
		MaxCampaignMembers:       200,
		MaxContentPackageItems:   100,
		MaxWXRImportMiB:          128,
		MaxFormFields:            64,
		FormSubmissionsPerMinute: 120,
		MaxPublicAPIPageSize:     50,
		MaxSiteLocales:           64,

		// Agents, Remote MCP & API Keys
		MCPMaxConcurrentCalls:    4,
		MCPRequestTimeoutSeconds: 60,
		MCPMaxUploadMiB:          4,
		MCPMaxReadChunkKiB:       512,
		AgentInboxPerConnection:  200,
		AgentInboxPerSite:        2000,
		AgentRequestTTLDays:      7,
		AgentConnectionsPerUser:  25,
		AgentMaxPreviewLinks:     50,
		PersonalKeyMaxDays:       90,

		// Sessions, Security & Rate Limits
		DeskSessionHours:           8,
		ArticlePasswordCookieHours: 24,
		InvitationTTLHours:         72,
		PasswordResetTTLMinutes:    30,
		SignInWindowMinutes:        15,
		SignInAccountAttempts:      10,
		SignInSourceAttempts:       40,
		MaxIPRulesPerList:          256,

		// Performance, Caching, SEO & Retention
		HTMLCacheMaxEntries:          1000,
		HTMLCacheMaxMiB:              128,
		HTMLCacheMaxEntryKiB:         1024,
		ImageVariantCacheEntries:     512,
		ImageVariantCacheMiB:         128,
		SEOOverviewScanLimit:         20000,
		AnalyticsRetentionDays:       730,
		AnalyticsSearchRetentionDays: 90,
		AnalyticsTermThreshold:       3,
		NotFoundRetentionDays:        30,
		SecurityEventRetentionDays:   14,
		JobRetentionDays:             7,
		RevisionKeepLatest:           0,
		RevisionKeepDays:             0,
	}
}

// LimitsBounds returns the hard server-enforced min, max, and default for every
// configurable limit field, keyed by JSON field name.
func LimitsBounds() map[string]LimitRange {
	d := DefaultLimitsSettings()
	return map[string]LimitRange{
		// Media, Images & Downloads
		"max_upload_mib":                   {Min: 1, Max: 2048, Default: d.MaxUploadMiB},
		"max_image_megapixels":             {Min: 4, Max: 100, Default: d.MaxImageMegapixels},
		"max_image_edge_px":                {Min: 1280, Max: 4096, Default: d.MaxImageEdgePx},
		"image_quality":                    {Min: 60, Max: 95, Default: d.ImageQuality},
		"max_svg_kib":                      {Min: 256, Max: 16384, Default: d.MaxSVGKiB},
		"max_download_package_files":       {Min: 10, Max: 500, Default: d.MaxDownloadPackageFiles},
		"signed_download_link_ttl_minutes": {Min: 1, Max: 1440, Default: d.SignedDownloadLinkTTLMinutes},
		"ai_image_daily_limit":             {Min: 0, Max: MaxImageJobsPerDay, Default: d.AIImageDailyLimit},

		// Content, Navigation & Structure
		"max_article_blocks":     {Min: 100, Max: 5000, Default: d.MaxArticleBlocks},
		"max_article_body_mib":   {Min: 1, Max: 16, Default: d.MaxArticleBodyMiB},
		"max_terms_per_revision": {Min: 10, Max: 250, Default: d.MaxTermsPerRevision},
		"max_menu_items":         {Min: 50, Max: 2000, Default: d.MaxMenuItems},
		"max_menu_depth":         {Min: 2, Max: 8, Default: d.MaxMenuDepth},
		"max_page_tree_nodes":    {Min: 500, Max: 50000, Default: d.MaxPageTreeNodes},
		"max_page_tree_depth":    {Min: 2, Max: 16, Default: d.MaxPageTreeDepth},
		"max_gardens":            {Min: 1, Max: 500, Default: d.MaxGardens},
		"max_announcements":      {Min: 10, Max: 256, Default: d.MaxAnnouncements},
		"max_block_patterns":     {Min: 50, Max: 1000, Default: d.MaxBlockPatterns},

		// Publishing, Forms & Imports
		"preview_link_ttl_minutes":    {Min: 5, Max: 10080, Default: d.PreviewLinkTTLMinutes},
		"max_campaign_members":        {Min: 20, Max: 2000, Default: d.MaxCampaignMembers},
		"max_content_package_items":   {Min: 10, Max: 500, Default: d.MaxContentPackageItems},
		"max_wxr_import_mib":          {Min: 16, Max: 1024, Default: d.MaxWXRImportMiB},
		"max_form_fields":             {Min: 10, Max: 200, Default: d.MaxFormFields},
		"form_submissions_per_minute": {Min: 10, Max: 10000, Default: d.FormSubmissionsPerMinute},
		"max_public_api_page_size":    {Min: 10, Max: 250, Default: d.MaxPublicAPIPageSize},
		"max_site_locales":            {Min: 1, Max: 100, Default: d.MaxSiteLocales},

		// Agents, Remote MCP & API Keys
		"mcp_max_concurrent_calls":    {Min: 1, Max: 32, Default: d.MCPMaxConcurrentCalls},
		"mcp_request_timeout_seconds": {Min: 15, Max: 300, Default: d.MCPRequestTimeoutSeconds},
		"mcp_max_upload_mib":          {Min: 1, Max: 16, Default: d.MCPMaxUploadMiB},
		"mcp_max_read_chunk_kib":      {Min: 64, Max: 2048, Default: d.MCPMaxReadChunkKiB},
		"agent_inbox_per_connection":  {Min: 10, Max: 1000, Default: d.AgentInboxPerConnection},
		"agent_inbox_per_site":        {Min: 100, Max: 10000, Default: d.AgentInboxPerSite},
		"agent_request_ttl_days":      {Min: 1, Max: 30, Default: d.AgentRequestTTLDays},
		"agent_connections_per_user":  {Min: 1, Max: 100, Default: d.AgentConnectionsPerUser},
		"agent_max_preview_links":     {Min: 5, Max: 200, Default: d.AgentMaxPreviewLinks},
		"personal_key_max_days":       {Min: 1, Max: 365, Default: d.PersonalKeyMaxDays},

		// Sessions, Security & Rate Limits
		"desk_session_hours":            {Min: 1, Max: 168, Default: d.DeskSessionHours},
		"article_password_cookie_hours": {Min: 1, Max: 720, Default: d.ArticlePasswordCookieHours},
		"invitation_ttl_hours":          {Min: 1, Max: 720, Default: d.InvitationTTLHours},
		"password_reset_ttl_minutes":    {Min: 10, Max: 120, Default: d.PasswordResetTTLMinutes},
		"sign_in_window_minutes":        {Min: 5, Max: 60, Default: d.SignInWindowMinutes},
		"sign_in_account_attempts":      {Min: 3, Max: 50, Default: d.SignInAccountAttempts},
		"sign_in_source_attempts":       {Min: 10, Max: 500, Default: d.SignInSourceAttempts},
		"max_ip_rules_per_list":         {Min: 50, Max: 2048, Default: d.MaxIPRulesPerList},

		// Performance, Caching, SEO & Retention
		"html_cache_max_entries":          {Min: 64, Max: 50000, Default: d.HTMLCacheMaxEntries},
		"html_cache_max_mib":              {Min: 8, Max: 2048, Default: d.HTMLCacheMaxMiB},
		"html_cache_max_entry_kib":        {Min: 128, Max: 8192, Default: d.HTMLCacheMaxEntryKiB},
		"image_variant_cache_entries":     {Min: 64, Max: 10000, Default: d.ImageVariantCacheEntries},
		"image_variant_cache_mib":         {Min: 16, Max: 2048, Default: d.ImageVariantCacheMiB},
		"seo_overview_scan_limit":         {Min: 1000, Max: 100000, Default: d.SEOOverviewScanLimit},
		"analytics_retention_days":        {Min: 30, Max: 1825, Default: d.AnalyticsRetentionDays},
		"analytics_search_retention_days": {Min: 7, Max: 730, Default: d.AnalyticsSearchRetentionDays},
		"analytics_term_threshold":        {Min: 1, Max: 50, Default: d.AnalyticsTermThreshold},
		"not_found_retention_days":        {Min: 7, Max: 180, Default: d.NotFoundRetentionDays},
		"security_event_retention_days":   {Min: 1, Max: 365, Default: d.SecurityEventRetentionDays},
		"job_retention_days":              {Min: 1, Max: 90, Default: d.JobRetentionDays},
		"revision_keep_latest":            {Min: 0, Max: 1000, Default: d.RevisionKeepLatest},
		"revision_keep_days":              {Min: 0, Max: 3650, Default: d.RevisionKeepDays},
	}
}

// ValidateLimitsSettings checks every field against its hard min/max bounds and
// enforces cross-field invariants.
func ValidateLimitsSettings(in LimitsSettings) (LimitsSettings, error) {
	bounds := LimitsBounds()
	check := func(name string, value int) error {
		b := bounds[name]
		if value < b.Min || value > b.Max {
			return fmt.Errorf("%w: %s must be between %d and %d", ErrInvalid, name, b.Min, b.Max)
		}
		return nil
	}
	checks := []struct {
		name  string
		value int
	}{
		{"max_upload_mib", in.MaxUploadMiB},
		{"max_image_megapixels", in.MaxImageMegapixels},
		{"max_image_edge_px", in.MaxImageEdgePx},
		{"image_quality", in.ImageQuality},
		{"max_svg_kib", in.MaxSVGKiB},
		{"max_download_package_files", in.MaxDownloadPackageFiles},
		{"signed_download_link_ttl_minutes", in.SignedDownloadLinkTTLMinutes},
		{"ai_image_daily_limit", in.AIImageDailyLimit},
		{"max_article_blocks", in.MaxArticleBlocks},
		{"max_article_body_mib", in.MaxArticleBodyMiB},
		{"max_terms_per_revision", in.MaxTermsPerRevision},
		{"max_menu_items", in.MaxMenuItems},
		{"max_menu_depth", in.MaxMenuDepth},
		{"max_page_tree_nodes", in.MaxPageTreeNodes},
		{"max_page_tree_depth", in.MaxPageTreeDepth},
		{"max_gardens", in.MaxGardens},
		{"max_announcements", in.MaxAnnouncements},
		{"max_block_patterns", in.MaxBlockPatterns},
		{"preview_link_ttl_minutes", in.PreviewLinkTTLMinutes},
		{"max_campaign_members", in.MaxCampaignMembers},
		{"max_content_package_items", in.MaxContentPackageItems},
		{"max_wxr_import_mib", in.MaxWXRImportMiB},
		{"max_form_fields", in.MaxFormFields},
		{"form_submissions_per_minute", in.FormSubmissionsPerMinute},
		{"max_public_api_page_size", in.MaxPublicAPIPageSize},
		{"max_site_locales", in.MaxSiteLocales},
		{"mcp_max_concurrent_calls", in.MCPMaxConcurrentCalls},
		{"mcp_request_timeout_seconds", in.MCPRequestTimeoutSeconds},
		{"mcp_max_upload_mib", in.MCPMaxUploadMiB},
		{"mcp_max_read_chunk_kib", in.MCPMaxReadChunkKiB},
		{"agent_inbox_per_connection", in.AgentInboxPerConnection},
		{"agent_inbox_per_site", in.AgentInboxPerSite},
		{"agent_request_ttl_days", in.AgentRequestTTLDays},
		{"agent_connections_per_user", in.AgentConnectionsPerUser},
		{"agent_max_preview_links", in.AgentMaxPreviewLinks},
		{"personal_key_max_days", in.PersonalKeyMaxDays},
		{"desk_session_hours", in.DeskSessionHours},
		{"article_password_cookie_hours", in.ArticlePasswordCookieHours},
		{"invitation_ttl_hours", in.InvitationTTLHours},
		{"password_reset_ttl_minutes", in.PasswordResetTTLMinutes},
		{"sign_in_window_minutes", in.SignInWindowMinutes},
		{"sign_in_account_attempts", in.SignInAccountAttempts},
		{"sign_in_source_attempts", in.SignInSourceAttempts},
		{"max_ip_rules_per_list", in.MaxIPRulesPerList},
		{"html_cache_max_entries", in.HTMLCacheMaxEntries},
		{"html_cache_max_mib", in.HTMLCacheMaxMiB},
		{"html_cache_max_entry_kib", in.HTMLCacheMaxEntryKiB},
		{"image_variant_cache_entries", in.ImageVariantCacheEntries},
		{"image_variant_cache_mib", in.ImageVariantCacheMiB},
		{"seo_overview_scan_limit", in.SEOOverviewScanLimit},
		{"analytics_retention_days", in.AnalyticsRetentionDays},
		{"analytics_search_retention_days", in.AnalyticsSearchRetentionDays},
		{"analytics_term_threshold", in.AnalyticsTermThreshold},
		{"not_found_retention_days", in.NotFoundRetentionDays},
		{"security_event_retention_days", in.SecurityEventRetentionDays},
		{"job_retention_days", in.JobRetentionDays},
		{"revision_keep_latest", in.RevisionKeepLatest},
		{"revision_keep_days", in.RevisionKeepDays},
	}
	for _, c := range checks {
		if err := check(c.name, c.value); err != nil {
			return LimitsSettings{}, err
		}
	}
	if in.AgentInboxPerSite < in.AgentInboxPerConnection {
		return LimitsSettings{}, fmt.Errorf("%w: agent_inbox_per_site must be at least agent_inbox_per_connection", ErrInvalid)
	}
	if in.SignInSourceAttempts < in.SignInAccountAttempts {
		return LimitsSettings{}, fmt.Errorf("%w: sign_in_source_attempts must be at least sign_in_account_attempts", ErrInvalid)
	}
	if in.HTMLCacheMaxEntryKiB > in.HTMLCacheMaxMiB*1024 {
		return LimitsSettings{}, fmt.Errorf("%w: html_cache_max_entry_kib cannot exceed html_cache_max_mib", ErrInvalid)
	}
	if in.AnalyticsSearchRetentionDays > in.AnalyticsRetentionDays {
		return LimitsSettings{}, fmt.Errorf("%w: analytics_search_retention_days cannot exceed analytics_retention_days", ErrInvalid)
	}
	return in, nil
}

// Derived unit helpers.
func (l LimitsSettings) MaxUploadBytes() int64 { return int64(l.MaxUploadMiB) << 20 }
func (l LimitsSettings) MaxImagePixels() int   { return l.MaxImageMegapixels * 1_000_000 }
func (l LimitsSettings) MaxSVGBytes() int      { return l.MaxSVGKiB << 10 }
func (l LimitsSettings) SignedDownloadLinkTTL() time.Duration {
	return time.Duration(l.SignedDownloadLinkTTLMinutes) * time.Minute
}
func (l LimitsSettings) MaxArticleBodyBytes() int { return l.MaxArticleBodyMiB << 20 }
func (l LimitsSettings) PreviewLinkLifetime() time.Duration {
	return time.Duration(l.PreviewLinkTTLMinutes) * time.Minute
}
func (l LimitsSettings) MaxWXRImportBytes() int64 { return int64(l.MaxWXRImportMiB) << 20 }
func (l LimitsSettings) MCPRequestTimeout() time.Duration {
	return time.Duration(l.MCPRequestTimeoutSeconds) * time.Second
}
func (l LimitsSettings) MCPMaxUploadBytes() int    { return l.MCPMaxUploadMiB << 20 }
func (l LimitsSettings) MCPMaxReadChunkBytes() int { return l.MCPMaxReadChunkKiB << 10 }
func (l LimitsSettings) AgentRequestLifetime() time.Duration {
	return time.Duration(l.AgentRequestTTLDays) * 24 * time.Hour
}
func (l LimitsSettings) PersonalKeyMaxLifetime() time.Duration {
	return time.Duration(l.PersonalKeyMaxDays) * 24 * time.Hour
}
func (l LimitsSettings) DeskSessionLifetime() time.Duration {
	return time.Duration(l.DeskSessionHours) * time.Hour
}
func (l LimitsSettings) ArticlePasswordCookieLifetime() time.Duration {
	return time.Duration(l.ArticlePasswordCookieHours) * time.Hour
}
func (l LimitsSettings) InvitationLifetime() time.Duration {
	return time.Duration(l.InvitationTTLHours) * time.Hour
}
func (l LimitsSettings) PasswordResetLifetime() time.Duration {
	return time.Duration(l.PasswordResetTTLMinutes) * time.Minute
}
func (l LimitsSettings) HTMLCacheMaxBytes() int      { return l.HTMLCacheMaxMiB << 20 }
func (l LimitsSettings) HTMLCacheMaxEntryBytes() int { return l.HTMLCacheMaxEntryKiB << 10 }
func (l LimitsSettings) ImageVariantCacheBytes() int { return l.ImageVariantCacheMiB << 20 }
func (l LimitsSettings) SecurityEventRetention() time.Duration {
	return time.Duration(l.SecurityEventRetentionDays) * 24 * time.Hour
}
func (l LimitsSettings) JobRetention() time.Duration {
	return time.Duration(l.JobRetentionDays) * 24 * time.Hour
}
func (l LimitsSettings) SignInPolicy() SignInPolicy {
	return SignInPolicy{
		WindowMinutes:        l.SignInWindowMinutes,
		AccountAttempts:      l.SignInAccountAttempts,
		SourceAttempts:       l.SignInSourceAttempts,
		ResetAccountAttempts: SignInLimits.ResetAccountAttempts,
		ResetSourceAttempts:  SignInLimits.ResetSourceAttempts,
		ResetConfirmAttempts: SignInLimits.ResetConfirmAttempts,
	}
}

// Limits returns this store's active runtime limits, or defaults when none have been applied.
func (s *Store) Limits() LimitsSettings {
	if s == nil {
		return DefaultLimitsSettings()
	}
	if active := s.limits.Load(); active != nil {
		return *active
	}
	return DefaultLimitsSettings()
}

// SetLimits updates this store's active runtime limits in memory, guarding
// against stale lower-version overwrites from concurrent saves or pollers.
func (s *Store) SetLimits(l LimitsSettings) {
	if s == nil {
		return
	}
	copyVal := l
	for {
		cur := s.limits.Load()
		if cur != nil && copyVal.Version > 0 && cur.Version > copyVal.Version {
			return
		}
		if s.limits.CompareAndSwap(cur, &copyVal) {
			return
		}
	}
}

// VerifyLimitsSettings verifies every persisted site_limits_settings row after restore.
func (s *Store) VerifyLimitsSettings(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT site_id, limits, version FROM site_limits_settings`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var siteID uuid.UUID
		var raw string
		var version int64
		if err := rows.Scan(&siteID, &raw, &version); err != nil {
			return err
		}
		if siteID == uuid.Nil || version < 1 {
			return fmt.Errorf("%w: invalid site limits row", ErrInvalid)
		}
		if _, err := decodeLimitsOverlay([]byte(raw)); err != nil {
			return fmt.Errorf("%w: site limits JSON: %v", ErrInvalid, err)
		}
	}
	return rows.Err()
}

// decodeLimitsOverlay starts from defaults so newly added fields inherit their
// defaults when reading a JSON blob persisted by an earlier release.
func decodeLimitsOverlay(raw []byte) (LimitsSettings, error) {
	out := DefaultLimitsSettings()
	if err := json.Unmarshal(raw, &out); err != nil {
		return LimitsSettings{}, err
	}
	return ValidateLimitsSettings(out)
}

// ReadLimitsSettings returns the site's saved limits settings, or defaults (version 0).
func (s *Store) ReadLimitsSettings(ctx context.Context, siteID uuid.UUID) (LimitsSettings, error) {
	if siteID == uuid.Nil {
		return LimitsSettings{}, ErrInvalid
	}
	var raw string
	var version int64
	var updatedAt time.Time
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT limits, version, updated_at FROM site_limits_settings WHERE site_id = ?`),
		s.id(siteID)).Scan(&raw, &version, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultLimitsSettings(), nil
	}
	if err != nil {
		return LimitsSettings{}, err
	}
	out, err := decodeLimitsOverlay([]byte(raw))
	if err != nil {
		return LimitsSettings{}, err
	}
	out.Version = version
	out.UpdatedAt = updatedAt.UTC()
	return out, nil
}

// SaveLimitsSettings persists site limits atomically while proving the caller's
// settings grant and session through commit, then updates this store's active limits.
func (s *Store) SaveLimitsSettings(ctx context.Context, a EditorialAuthority, expectedVersion int64, in LimitsSettings) (LimitsSettings, error) {
	if expectedVersion < 0 {
		return LimitsSettings{}, ErrInvalid
	}
	clean, err := ValidateLimitsSettings(in)
	if err != nil {
		return LimitsSettings{}, err
	}
	clean.Version = 0
	clean.UpdatedAt = time.Time{}
	encoded, err := json.Marshal(clean)
	if err != nil {
		return LimitsSettings{}, err
	}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, err := s.lockDeskSession(ctx, tx, a)
		if err != nil {
			return err
		}
		if !grant.Access().Site(CapSettings) {
			return ErrForbidden
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		site := s.id(a.SiteID)
		if expectedVersion == 0 {
			var existing int64
			err = tx.QueryRowContext(ctx, s.bind(`SELECT version FROM site_limits_settings WHERE site_id = ? FOR UPDATE`), site).Scan(&existing)
			if err == nil {
				return ErrConflict
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_limits_settings (site_id, limits, version, updated_at) VALUES (?, ?, 1, ?)`),
				site, string(encoded), now); err != nil {
				if uniqueViolation(err) {
					return ErrConflict
				}
				return err
			}
			clean.Version = 1
		} else {
			res, err := tx.ExecContext(ctx, s.bind(`UPDATE site_limits_settings SET limits = ?, version = version + 1, updated_at = ? WHERE site_id = ? AND version = ?`),
				string(encoded), now, site, expectedVersion)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n == 0 {
				return ErrConflict
			}
			clean.Version = expectedVersion + 1
		}
		clean.UpdatedAt = now
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return LimitsSettings{}, err
	}
	s.SetLimits(clean)
	return clean, nil
}
