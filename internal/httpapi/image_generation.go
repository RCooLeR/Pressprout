package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// A lease is an internal worker reservation. Until a submission has begun it
// appears as queued, including after a worker dies and its lease expires.
func (a *API) imageJobView(job storage.ImageJob) storage.ImageJob {
	if job.State == "leased" {
		job.State = "queued"
	}
	switch job.State {
	case "queued", "submitting", "running", "cancel_requested":
		job.ProviderMismatch = !a.imageGeneration.MatchesProvider(job)
	}
	return job
}

func (a *API) listImageGenerations(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !operatorMedia(w, p) {
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		failure(w, storage.ErrInvalid)
		return
	}
	limit, before, err := mediaPage(query)
	if err != nil {
		failure(w, err)
		return
	}
	items, err := a.store.ImageJobs(r.Context(), a.siteID, before, limit+1)
	if err != nil {
		failure(w, err)
		return
	}
	page := map[string]any{}
	if len(items) > limit {
		items = items[:limit]
		page["next"] = items[limit-1].ID
	}
	for i := range items {
		items[i] = a.imageJobView(items[i])
	}
	if items == nil {
		items = []storage.ImageJob{}
	}
	page["items"] = items
	writeJSON(w, http.StatusOK, page)
}

func (a *API) createImageGeneration(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !operatorMedia(w, p) {
		return
	}
	if a.imageGeneration == nil {
		imageGenerationDisabled(w)
		return
	}
	var in struct {
		RequestID uuid.UUID `json:"request_id"`
		Brief     string    `json:"brief"`
	}
	if !decode(w, r, &in, 32<<10) {
		return
	}
	job, created, err := a.imageGeneration.Create(r.Context(), p.UserID, in.RequestID, in.Brief)
	if err != nil {
		imageJobFailure(w, err)
		return
	}
	a.sendImageJobReceipt(w, job, created)
}

func (a *API) sendImageJobReceipt(w http.ResponseWriter, job storage.ImageJob, created bool) {
	status := http.StatusOK
	if created {
		status = http.StatusAccepted
	}
	w.Header().Set("Location", "/api/v1/media/image-generations/"+job.ID.String())
	writeJSON(w, status, a.imageJobView(job))
}

func imageGenerationDisabled(w http.ResponseWriter) {
	problem(w, http.StatusServiceUnavailable, "image_generation_disabled", "Image generation is not configured for this site.")
}

func (a *API) imageGenerationStatus(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !operatorMedia(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	job, err := a.store.ImageJob(r.Context(), a.siteID, id)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a.imageJobView(job))
}

func (a *API) cancelImageGeneration(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !operatorMedia(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok || !decode(w, r, &struct{}{}, 256) {
		return
	}
	job, err := a.store.CancelImageJob(r.Context(), a.siteID, p.UserID, id)
	if err != nil {
		imageJobFailure(w, err)
		return
	}
	if a.imageGeneration != nil {
		a.imageGeneration.Notify()
	}
	writeJSON(w, http.StatusOK, a.imageJobView(job))
}

func imageJobFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, storage.ErrImageGenerationDisabled):
		imageGenerationDisabled(w)
	case errors.Is(err, storage.ErrImageJobQuota):
		now := time.Now().UTC()
		midnight := now.Truncate(24 * time.Hour).Add(24 * time.Hour)
		w.Header().Set("Retry-After", strconv.Itoa(int(midnight.Sub(now)/time.Second)+1))
		problem(w, http.StatusTooManyRequests, "image_generation_budget", "The site has used its daily image generation budget. It resets at midnight UTC.")
	case errors.Is(err, storage.ErrImageJobForbidden):
		problem(w, http.StatusForbidden, "forbidden", "Image generation requires site operator access.")
	default:
		failure(w, err)
	}
}
