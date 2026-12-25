package httpapi

import (
	"bufio"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) queueOverview(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Queue management requires the settings capability.")
		return
	}
	overview, err := a.store.QueueOverviewPage(r.Context(), a.siteID, r.URL.Query().Get("schedule_after"))
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, overview)
}

func (a *API) listQueueJobs(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Queue management requires the settings capability.")
		return
	}
	q := r.URL.Query()
	limit := 50
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 200 {
			problem(w, http.StatusBadRequest, "invalid", "limit must be between 1 and 200.")
			return
		}
		limit = n
	}
	exact := q.Get("exact_queue")
	if exact != "" && exact != "true" && exact != "false" {
		problem(w, http.StatusBadRequest, "invalid", "exact_queue must be true or false.")
		return
	}
	jobs, err := a.store.BackgroundJobsPage(r.Context(), a.siteID, storage.BackgroundJobFilter{
		Queue: q.Get("queue"), ExactQueue: exact == "true",
		State:   q.Get("state"),
		JobType: q.Get("job_type"),
		Limit:   limit,
	}, q.Get("before"))
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, jobs)
}

func (a *API) getQueueJob(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Queue management requires the settings capability.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	detail, err := a.store.GetBackgroundJobDetail(r.Context(), a.siteID, id)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (a *API) retryQueueJob(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Queue management requires the settings capability.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := a.store.RetryBackgroundJob(r.Context(), a.siteID, id); err != nil {
		failure(w, err)
		return
	}
	if a.jobPool != nil {
		for q := range map[string]bool{"critical": true, "default": true, "webhooks": true, "bulk": true} {
			a.jobPool.Notify(q)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"retried": true})
}

func (a *API) cancelQueueJob(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Queue management requires the settings capability.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := a.store.CancelBackgroundJob(r.Context(), a.siteID, id); err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"canceled": true})
}

// Empty requests use the bulk defaults. A streamed body has no known
// length, so check for EOF before applying the same strict JSON decoder.
func decodeQueueFilter[T any](w http.ResponseWriter, r *http.Request, dst *T) bool {
	if r.ContentLength == 0 {
		return true
	}
	if r.ContentLength < 0 {
		reader := bufio.NewReader(r.Body)
		if _, err := reader.Peek(1); err == io.EOF {
			return true
		} else if err != nil {
			problem(w, http.StatusBadRequest, "json", "Could not read the request body.")
			return false
		}
		r.Body = struct {
			io.Reader
			io.Closer
		}{reader, r.Body}
	}
	return decode(w, r, dst, 4<<10)
}

func (a *API) retryFailedQueueJobs(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Queue management requires the settings capability.")
		return
	}
	var in struct {
		Queue      string `json:"queue"`
		ExactQueue bool   `json:"exact_queue"`
	}
	if !decodeQueueFilter(w, r, &in) {
		return
	}
	count, skipped, err := a.store.RetryFailedBackgroundJobs(r.Context(), a.siteID, in.Queue, in.ExactQueue)
	if err != nil {
		failure(w, err)
		return
	}
	if a.jobPool != nil && count > 0 {
		if in.Queue != "" && (in.ExactQueue || in.Queue != "all") {
			a.jobPool.Notify(in.Queue)
		} else {
			for _, q := range []string{"critical", "default", "webhooks", "bulk"} {
				a.jobPool.Notify(q)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"retried": count, "skipped": skipped})
}

func (a *API) purgeQueueJobs(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Queue management requires the settings capability.")
		return
	}
	var in struct {
		OlderThanHours int `json:"older_than_hours"`
	}
	if !decodeQueueFilter(w, r, &in) {
		return
	}
	older := time.Duration(max(0, in.OlderThanHours)) * time.Hour
	deleted, err := a.store.PurgeBackgroundJobs(r.Context(), a.siteID, older)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}

func (a *API) setQueueControl(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Queue management requires the settings capability.")
		return
	}
	queue := r.PathValue("queue")
	var in struct {
		Paused bool `json:"paused"`
	}
	if !decode(w, r, &in, 4<<10) {
		return
	}
	if err := a.store.SetQueuePaused(r.Context(), a.siteID, queue, in.Paused); err != nil {
		failure(w, err)
		return
	}
	if !in.Paused && a.jobPool != nil {
		a.jobPool.Notify(queue)
	}
	writeJSON(w, http.StatusOK, map[string]any{"queue": queue, "paused": in.Paused})
}

func (a *API) setQueueSchedule(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Queue management requires the settings capability.")
		return
	}
	key := r.PathValue("key")
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if !decode(w, r, &in, 4<<10) {
		return
	}
	if err := a.store.SetScheduledTaskEnabled(r.Context(), a.siteID, key, in.Enabled); err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task_key": key, "enabled": in.Enabled})
}

func (a *API) runQueueScheduleNow(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Queue management requires the settings capability.")
		return
	}
	key := r.PathValue("key")
	job, err := a.store.TriggerScheduledTaskNow(r.Context(), a.siteID, key)
	if err != nil {
		failure(w, err)
		return
	}
	if a.jobPool != nil && job.JobID != uuid.Nil {
		a.jobPool.Notify(job.Queue)
	}
	writeJSON(w, http.StatusOK, job)
}
