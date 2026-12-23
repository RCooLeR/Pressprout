package httpapi

import (
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/geoip"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) registerGeoIP() {
	a.mux.HandleFunc("GET /api/v1/security/geoip", a.auth(a.readGeoIPSettings))
	a.mux.HandleFunc("PUT /api/v1/security/geoip", a.auth(a.saveGeoIPSettings))
	a.mux.HandleFunc("POST /api/v1/security/geoip/check", a.auth(a.checkGeoIPUpdate))
	a.mux.HandleFunc("PUT /api/v1/security/geoip/license-key", a.auth(a.saveGeoIPLicenseKey))
	a.mux.HandleFunc("DELETE /api/v1/security/geoip/license-key", a.auth(a.deleteGeoIPLicenseKey))
}

type geoIPView struct {
	Settings           storage.GeoIPSettings `json:"settings"`
	Database           geoIPDatabaseView     `json:"database"`
	Updater            *geoip.UpdateStatus   `json:"updater,omitempty"`
	LicenseKeyWritable bool                  `json:"license_key_writable"`
	LicenseKeySource   string                `json:"license_key_source"`
}

type geoIPDatabaseView struct {
	Configured   bool       `json:"configured"`
	Loaded       bool       `json:"loaded"`
	DatabaseType string     `json:"database_type,omitempty"`
	BuiltAt      *time.Time `json:"built_at,omitempty"`
}

func (a *API) buildGeoIPView(settings storage.GeoIPSettings) geoIPView {
	info := a.geoIP.Info()
	view := geoIPView{
		Settings: settings,
		Database: geoIPDatabaseView{
			Configured:   a.geoIP != nil,
			Loaded:       info.Loaded,
			DatabaseType: info.DatabaseType,
			BuiltAt:      info.BuiltAt,
		},
		LicenseKeyWritable: a.geoIPLicenseKeyWritable && a.geoIPLicenseKeyFile != "",
		LicenseKeySource:   "none",
	}
	if a.geoIPUpdater != nil {
		st := a.geoIPUpdater.Status()
		view.Updater = &st
		if st.LicenseKeyConfigured {
			if a.geoIPLicenseKeyWritable {
				view.LicenseKeySource = "managed_file"
			} else {
				view.LicenseKeySource = "server_file"
			}
		}
	}
	return view
}

func (a *API) readGeoIPSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !securityOperator(w, p) {
		return
	}
	settings, err := a.store.ReadGeoIPSettings(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a.buildGeoIPView(settings))
}

func (a *API) saveGeoIPSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !securityOperator(w, p) {
		return
	}
	var in struct {
		ExpectedVersion *int64 `json:"expected_version"`
		AutoUpdate      bool   `json:"auto_update"`
		AccountID       string `json:"account_id"`
		Edition         string `json:"edition"`
		IntervalHours   int    `json:"interval_hours"`
	}
	if !decode(w, r, &in, 4<<10) {
		return
	}
	if in.ExpectedVersion == nil || *in.ExpectedVersion < 0 {
		problem(w, http.StatusUnprocessableEntity, "expected-version", "Provide the current GeoIP settings version (0 before the first save).")
		return
	}
	saved, err := a.store.SaveGeoIPSettings(r.Context(), a.siteID, *in.ExpectedVersion, storage.GeoIPSettings{
		AutoUpdate:    in.AutoUpdate,
		AccountID:     in.AccountID,
		Edition:       in.Edition,
		IntervalHours: in.IntervalHours,
	})
	switch {
	case errors.Is(err, storage.ErrInvalid):
		problem(w, http.StatusUnprocessableEntity, "invalid-geoip-settings", err.Error())
		return
	case errors.Is(err, storage.ErrConflict):
		problem(w, http.StatusConflict, "stale", "GeoIP settings changed elsewhere. Reload and try again.")
		return
	case err != nil:
		failure(w, err)
		return
	}
	if a.geoIPUpdater != nil {
		enabled := saved.AutoUpdate && a.geoIPUpdater.LicenseKeyConfigured()
		_ = a.geoIPUpdater.Configure(geoip.UpdaterConfig{
			Enabled:   enabled,
			AccountID: saved.AccountID,
			Edition:   saved.Edition,
			Interval:  time.Duration(saved.IntervalHours) * time.Hour,
		})
	}
	writeJSON(w, http.StatusOK, a.buildGeoIPView(saved))
}

func (a *API) checkGeoIPUpdate(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !securityOperator(w, p) {
		return
	}
	if a.geoIPUpdater == nil {
		problem(w, http.StatusConflict, "geoip-not-configured", "No GeoIP database path is configured on this server. Mount --private-files-dir or set --geoip-city-db.")
		return
	}
	settings, err := a.store.ReadGeoIPSettings(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	// Ensure runtime config matches the latest saved settings before checking.
	_ = a.geoIPUpdater.Configure(geoip.UpdaterConfig{
		Enabled:   settings.AutoUpdate && a.geoIPUpdater.LicenseKeyConfigured(),
		AccountID: settings.AccountID,
		Edition:   settings.Edition,
		Interval:  time.Duration(settings.IntervalHours) * time.Hour,
	})
	updated, checkErr := a.geoIPUpdater.Check(r.Context())
	resp := struct {
		geoIPView
		Updated bool   `json:"updated"`
		Error   string `json:"error,omitempty"`
	}{
		geoIPView: a.buildGeoIPView(settings),
		Updated:   updated,
	}
	if checkErr != nil {
		resp.Error = checkErr.Error()
	}
	writeJSON(w, http.StatusOK, resp)
}

func (a *API) saveGeoIPLicenseKey(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !securityOperator(w, p) {
		return
	}
	if !a.geoIPLicenseKeyWritable || a.geoIPLicenseKeyFile == "" {
		problem(w, http.StatusConflict, "license-key-readonly", "The MaxMind license key is managed by a server file (PRESSPROUT_MAXMIND_LICENSE_KEY_FILE) or no writable private files directory is configured.")
		return
	}
	var in struct {
		LicenseKey string `json:"license_key"`
	}
	if !decode(w, r, &in, 2<<10) {
		return
	}
	key := strings.TrimSpace(in.LicenseKey)
	if key == "" || len(key) > 256 || strings.ContainsAny(key, "\r\n\t ") {
		problem(w, http.StatusUnprocessableEntity, "invalid-license-key", "Provide a single-line MaxMind license key of up to 256 characters.")
		return
	}
	dir := filepath.Dir(a.geoIPLicenseKeyFile)
	base := filepath.Base(a.geoIPLicenseKeyFile)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		problem(w, http.StatusInternalServerError, "secret-write-failed", "Could not prepare the GeoIP secrets folder.")
		return
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		problem(w, http.StatusInternalServerError, "secret-write-failed", "Could not open the GeoIP secrets folder.")
		return
	}
	defer root.Close()
	tmpName := "." + base + ".tmp"
	f, err := root.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		problem(w, http.StatusInternalServerError, "secret-write-failed", "Could not write the MaxMind license key file.")
		return
	}
	if _, err := f.WriteString(key + "\n"); err != nil {
		_ = f.Close()
		_ = root.Remove(tmpName)
		problem(w, http.StatusInternalServerError, "secret-write-failed", "Could not write the MaxMind license key file.")
		return
	}
	if err := f.Close(); err != nil {
		_ = root.Remove(tmpName)
		problem(w, http.StatusInternalServerError, "secret-write-failed", "Could not save the MaxMind license key file.")
		return
	}
	if err := root.Rename(tmpName, base); err != nil {
		_ = root.Remove(tmpName)
		problem(w, http.StatusInternalServerError, "secret-write-failed", "Could not install the MaxMind license key file.")
		return
	}
	settings, err := a.store.ReadGeoIPSettings(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	if a.geoIPUpdater != nil {
		_ = a.geoIPUpdater.Configure(geoip.UpdaterConfig{
			Enabled:   settings.AutoUpdate,
			AccountID: settings.AccountID,
			Edition:   settings.Edition,
			Interval:  time.Duration(settings.IntervalHours) * time.Hour,
		})
	}
	writeJSON(w, http.StatusOK, a.buildGeoIPView(settings))
}

// removeManagedFile deletes a file the desk manages. A file that is already
// gone counts as removed.
func removeManagedFile(path string) error {
	root, err := os.OpenRoot(filepath.Dir(path))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Remove(filepath.Base(path)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (a *API) deleteGeoIPLicenseKey(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !securityOperator(w, p) {
		return
	}
	if !a.geoIPLicenseKeyWritable || a.geoIPLicenseKeyFile == "" {
		problem(w, http.StatusConflict, "license-key-readonly", "The MaxMind license key is managed by a server file and cannot be deleted from the desk.")
		return
	}
	settings, err := a.store.ReadGeoIPSettings(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	if err := removeManagedFile(a.geoIPLicenseKeyFile); err != nil {
		slog.ErrorContext(r.Context(), "could not remove the managed GeoIP license key", "error", err)
		problem(w, http.StatusInternalServerError, "secret-delete-failed", "Could not remove the MaxMind license key file. The key is still stored on the server.")
		return
	}
	if a.geoIPUpdater != nil {
		_ = a.geoIPUpdater.Configure(geoip.UpdaterConfig{
			Enabled:   false,
			AccountID: settings.AccountID,
			Edition:   settings.Edition,
			Interval:  time.Duration(settings.IntervalHours) * time.Hour,
		})
	}
	writeJSON(w, http.StatusOK, a.buildGeoIPView(settings))
}
