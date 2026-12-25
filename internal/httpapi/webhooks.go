package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/jobs"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func webhookFailure(w http.ResponseWriter, err error) {
	if errors.Is(err, storage.ErrWebhookSecretKey) {
		problem(w, http.StatusServiceUnavailable, "webhook-key", "Configure the webhook encryption key on the server and workers before using signing secrets.")
		return
	}
	failure(w, err)
}

func (a *API) listWebhooks(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Webhook management requires the settings capability.")
		return
	}
	page, err := a.store.ListWebhooks(r.Context(), a.siteID, r.URL.Query().Get("after"))
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		storage.HistoryPage[storage.OutboundWebhook]
		SupportedEvents []string `json:"supported_events"`
	}{page, storage.SupportedWebhookEvents})
}

func (a *API) createWebhook(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Webhook management requires the settings capability.")
		return
	}
	var in struct {
		Name      string   `json:"name"`
		TargetURL string   `json:"target_url"`
		Events    []string `json:"events"`
		Secret    string   `json:"secret"`
		Enabled   *bool    `json:"enabled"`
	}
	if !decode(w, r, &in, 16<<10) {
		return
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	created, err := a.store.CreateWebhook(r.Context(), a.siteID, storage.OutboundWebhookInput{
		Name: in.Name, TargetURL: in.TargetURL, Events: in.Events, Secret: in.Secret, Enabled: enabled,
	})
	if err != nil {
		webhookFailure(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (a *API) setWebhookEnabled(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Webhook management requires the settings capability.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if !decode(w, r, &in, 1024) {
		return
	}
	if in.Enabled == nil {
		failure(w, storage.ErrInvalid)
		return
	}
	if err := a.store.SetWebhookEnabled(r.Context(), a.siteID, id, *in.Enabled); err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) updateWebhook(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Webhook management requires the settings capability.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct {
		Name              string    `json:"name"`
		TargetURL         string    `json:"target_url"`
		Events            []string  `json:"events"`
		Secret            string    `json:"secret"`
		Enabled           bool      `json:"enabled"`
		ExpectedUpdatedAt time.Time `json:"expected_updated_at"`
	}
	if !decode(w, r, &in, 16<<10) {
		return
	}
	updated, err := a.store.UpdateWebhook(r.Context(), a.siteID, id, in.ExpectedUpdatedAt, storage.OutboundWebhookInput{
		Name: in.Name, TargetURL: in.TargetURL, Events: in.Events, Secret: in.Secret, Enabled: in.Enabled,
	})
	if err != nil {
		webhookFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (a *API) deleteWebhook(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Webhook management requires the settings capability.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := a.store.DeleteWebhook(r.Context(), a.siteID, id); err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) testWebhook(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Webhook management requires the settings capability.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	hook, _, err := a.store.ReadWebhookWithSecret(r.Context(), a.siteID, id)
	if err != nil {
		webhookFailure(w, err)
		return
	}
	if !hook.Enabled {
		problem(w, http.StatusConflict, "webhook_disabled", "Enable the webhook before sending a test.")
		return
	}
	job, err := jobs.EnqueueWebhookTest(r.Context(), a.store, a.jobPool, a.siteID, id)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (a *API) listWebhookDeliveries(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Webhook management requires the settings capability.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	items, err := a.store.ListWebhookDeliveries(r.Context(), a.siteID, id, 50)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
