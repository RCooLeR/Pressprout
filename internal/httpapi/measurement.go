package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"
	"pressprout/internal/access"
	"pressprout/internal/storage"
)

func (a *API) registerMeasurement() {
	a.mux.HandleFunc("GET /api/v1/measurement/settings", a.auth(a.measurementSettings))
	a.mux.HandleFunc("PUT /api/v1/measurement/settings", a.auth(a.measurementSettings))
}

func (a *API) measurementSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "Measurement settings require a site-wide operator grant.")
		return
	}
	ctx := r.Context()
	var setting storage.MeasurementSetting
	var err error
	if r.Method == http.MethodGet {
		setting, err = a.store.GetMeasurementSetting(ctx, a.siteID)
	} else {
		expected, ok := requiredVersion(w, r, 0, "measurement settings")
		if !ok {
			return
		}
		var in struct {
			Enabled *bool   `json:"enabled"`
			ID      *string `json:"measurement_id"`
		}
		if !decode(w, r, &in, 1024) {
			return
		}
		if in.Enabled == nil || in.ID == nil || (*in.Enabled && !storage.ValidGA4MeasurementID(*in.ID)) || (*in.ID != "" && !storage.ValidGA4MeasurementID(*in.ID)) {
			problem(w, http.StatusUnprocessableEntity, "measurement", "Choose whether to enable measurement and provide a valid GA4 ID.")
			return
		}
		setting, err = a.store.SetMeasurementSetting(ctx, a.siteID, expected, *in.Enabled, *in.ID)
		if errors.Is(err, storage.ErrConflict) {
			if current, e := a.store.GetMeasurementSetting(ctx, a.siteID); e == nil {
				w.Header().Set("ETag", versionTag(current.Version))
			}
			problem(w, http.StatusConflict, "stale", "Measurement settings changed. Reload before saving.")
			return
		}
	}
	if err != nil {
		failure(w, err)
		return
	}
	slot := "unknown"
	if a.currentTheme != nil {
		if theme, e := a.currentTheme(ctx); e == nil && theme != nil {
			if present, e := theme.DefaultMeasurementSlot(); e == nil {
				if present {
					slot = "present"
				} else {
					slot = "missing"
				}
			}
		}
	}
	w.Header().Set("ETag", versionTag(setting.Version))
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, struct {
		storage.MeasurementSetting
		DefaultArticleSlot string `json:"default_article_slot"`
	}{setting, slot})
}
