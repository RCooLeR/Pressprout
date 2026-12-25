package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/seo"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) registerOperationalSettings() {
	a.mux.HandleFunc("GET /api/v1/settings/operations", a.auth(a.readOperationalSettings))
	a.mux.HandleFunc("PUT /api/v1/settings/operations", a.auth(a.saveOperationalSettings))
}

type operationalSettingsView struct {
	Settings            storage.OperationalSettings `json:"settings"`
	EnvDefaults         storage.OperationalSettings `json:"env_defaults"`
	BackupDirConfigured bool                        `json:"backup_dir_configured"`
}

func (a *API) readOperationalSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot view operational settings.")
		return
	}
	settings, err := a.store.ReadOperationalSettings(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	if settings.Version == 0 {
		// Pre-populate the form with server env/CLI defaults before the first desk save.
		settings = a.operationalEnvDefaults
		settings.Version = 0
	}
	writeJSON(w, http.StatusOK, operationalSettingsView{
		Settings:            settings,
		EnvDefaults:         a.operationalEnvDefaults,
		BackupDirConfigured: a.backupDir != "",
	})
}

func (a *API) saveOperationalSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot change operational settings.")
		return
	}
	var in struct {
		ExpectedVersion       *int64 `json:"expected_version"`
		TrustedProxies        string `json:"trusted_proxies"`
		ClientIPHeader        string `json:"client_ip_header"`
		NewsPublicationName   string `json:"news_publication_name"`
		SearchFallbackLocale  string `json:"search_fallback_locale"`
		ContentFallbackLocale string `json:"content_fallback_locale"`
		TraceEvery            int    `json:"trace_every"`
		TraceRetentionMinutes int    `json:"trace_retention_minutes"`
		BackupAllowDownload   bool   `json:"backup_allow_download"`
		MaintenanceMode             bool   `json:"maintenance_mode"`
		MaintenanceMessage          string `json:"maintenance_message"`
		PublicContentSecurityPolicy string `json:"public_content_security_policy"`
	}
	if !decode(w, r, &in, 8<<10) {
		return
	}
	if in.ExpectedVersion == nil || *in.ExpectedVersion < 0 {
		problem(w, http.StatusUnprocessableEntity, "expected-version", "Provide the current operational settings version (0 before the first save).")
		return
	}
	proxyEntries := splitProxyLines(in.TrustedProxies)
	if _, err := httpserver.ParseTrustedProxies(proxyEntries); err != nil {
		problem(w, http.StatusUnprocessableEntity, "invalid-trusted-proxies", err.Error())
		return
	}
	if _, err := httpserver.ParseClientIPHeader(in.ClientIPHeader); err != nil {
		problem(w, http.StatusUnprocessableEntity, "invalid-client-ip-header", err.Error())
		return
	}
	if name := strings.TrimSpace(in.NewsPublicationName); name != "" {
		if err := seo.ValidateNewsName(name); err != nil {
			problem(w, http.StatusUnprocessableEntity, "invalid-news-name", err.Error())
			return
		}
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	saved, err := a.store.SaveOperationalSettings(r.Context(), authority, *in.ExpectedVersion, storage.OperationalSettings{
		TrustedProxies:        strings.Join(proxyEntries, "\n"),
		ClientIPHeader:        in.ClientIPHeader,
		NewsPublicationName:   in.NewsPublicationName,
		SearchFallbackLocale:  in.SearchFallbackLocale,
		ContentFallbackLocale: in.ContentFallbackLocale,
		TraceEvery:            in.TraceEvery,
		TraceRetentionMinutes: in.TraceRetentionMinutes,
		BackupAllowDownload:   in.BackupAllowDownload,
		MaintenanceMode:             in.MaintenanceMode,
		MaintenanceMessage:          in.MaintenanceMessage,
		PublicContentSecurityPolicy: in.PublicContentSecurityPolicy,
	})
	switch {
	case errors.Is(err, storage.ErrInvalid):
		problem(w, http.StatusUnprocessableEntity, "invalid-operational-settings", err.Error())
		return
	case errors.Is(err, storage.ErrConflict):
		problem(w, http.StatusConflict, "stale", "Operational settings changed elsewhere. Reload and try again.")
		return
	case err != nil:
		editorialAuthorityFailure(w, err)
		return
	}
	if a.onOperationalSettingsChanged != nil {
		a.onOperationalSettingsChanged(saved)
	}
	writeJSON(w, http.StatusOK, operationalSettingsView{
		Settings:            saved,
		EnvDefaults:         a.operationalEnvDefaults,
		BackupDirConfigured: a.backupDir != "",
	})
}

func splitProxyLines(raw string) []string {
	var out []string
	for line := range strings.FieldsFuncSeq(raw, func(r rune) bool { return r == '\n' || r == '\r' || r == ',' }) {
		if v := strings.TrimSpace(line); v != "" {
			out = append(out, v)
		}
	}
	return out
}
