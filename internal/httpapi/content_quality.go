package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/quality"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) qualityQueue(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.ReadDraft) {
		failure(w, storage.ErrQualityForbidden)
		return
	}
	a.qualityPage(w, r, p, uuid.Nil)
}

func (a *API) articleQuality(w http.ResponseWriter, r *http.Request, p access.Principal) {
	item, ok := a.target(w, r, p)
	if ok {
		a.qualityPage(w, r, p, item.ContentID)
	}
}

func (a *API) qualityPage(w http.ResponseWriter, r *http.Request, p access.Principal, content uuid.UUID) {
	query, ok := qualityQueryValues(w, r, "after", "limit", "locale", "state", "rule", "assigned_to_me")
	if !ok {
		return
	}
	after, limit, ok := pageParams(w, query)
	if !ok {
		return
	}
	assigned := query.Get("assigned_to_me")
	if assigned != "" && assigned != "true" && assigned != "false" {
		problem(w, 400, "quality-query", "The assignment filter must be true or false.")
		return
	}
	items, err := a.store.ContentQualityFindings(r.Context(), storage.QualityQuery{
		SiteID: a.siteID, ActorID: p.UserID, ContentID: content, After: after, Limit: limit + 1,
		CredentialLocale: p.Locale,
		Locale:           query.Get("locale"), State: query.Get("state"), Rule: query.Get("rule"), AssignedToMe: assigned == "true",
	})
	if err != nil {
		failure(w, err)
		return
	}
	var recheck *storage.QualityWorkStatus
	if content != uuid.Nil {
		recheck, err = a.store.ContentQualityWorkStatus(r.Context(), a.siteID, p.UserID, content)
		if err != nil {
			failure(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, struct {
		uuidPage[storage.QualityFinding]
		Recheck *storage.QualityWorkStatus `json:"recheck,omitempty"`
	}{paginateUUID(items, limit, func(finding storage.QualityFinding) uuid.UUID { return finding.ID }), recheck})
}

func (a *API) checkQuality(w http.ResponseWriter, r *http.Request, p access.Principal) {
	item, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if !p.Access.Item(access.Content, storage.TargetOf(item)) {
		failure(w, storage.ErrQualityForbidden)
		return
	}
	if !condition(w, r, item.Version) {
		return
	}
	var request struct{}
	if !decode(w, r, &request, 256) {
		return
	}
	ctx := r.Context()
	draft, err := a.store.QualityDraft(ctx, storage.EditorialScope{SiteID: a.siteID, Reach: storage.EverythingReach(), Locale: item.Locale}, item.ContentID, item.DraftRevision)
	if err != nil {
		failure(w, err)
		return
	}
	publicURL := a.publicOrigin.Clone()
	if item.Path != nil {
		if policy, pErr := a.store.AddressPolicy(ctx, a.siteID, item.GardenID); pErr == nil {
			if full, ok := policy.PublicURL(*publicURL, *item.Path); ok {
				publicURL = &full
			} else {
				publicURL.Path = *item.Path
			}
		} else {
			publicURL.Path = *item.Path
		}
	}
	report, err := quality.Analyze(ctx, quality.Document(draft), publicURL, quality.HandlerChecker(a.publicHandler, a.publicOrigin))
	if err != nil {
		failure(w, err)
		return
	}
	findings := make([]storage.QualityCandidate, 0, len(report.Findings))
	for _, finding := range report.Findings {
		findings = append(findings, storage.QualityCandidate{Rule: finding.Rule, Occurrence: finding.Occurrence, Path: finding.Path})
	}
	result, err := a.store.ReconcileContentQuality(ctx, storage.QualityCheck{
		SiteID: a.siteID, ActorID: p.UserID, ContentID: item.ContentID, Revision: item.DraftRevision,
		ExpectedVersion: item.Version,
		CompleteRules:   report.CompleteRules, Findings: findings, ClearedLinks: report.ClearedLinks, UncheckedOccurrences: report.UncheckedOccurrences,
	})
	if err != nil {
		a.transitionError(w, r, item, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		storage.QualityCheckResult
		UncheckedLinks    int `json:"unchecked_links"`
		UncheckedSections int `json:"unchecked_sections"`
	}{result, report.UncheckedLinks, report.UncheckedSections})
}

func (a *API) assignQuality(w http.ResponseWriter, r *http.Request, p access.Principal) {
	item, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if !p.Access.Item(access.Content, storage.TargetOf(item)) {
		failure(w, storage.ErrQualityForbidden)
		return
	}
	id, err := uuid.Parse(r.PathValue("finding"))
	if err != nil || id == uuid.Nil {
		failure(w, storage.ErrNotFound)
		return
	}
	expected, ok := requiredVersion(w, r, 1, "finding")
	if !ok {
		return
	}
	var input struct {
		Assignee json.RawMessage `json:"assignee_id"`
	}
	if !decode(w, r, &input, 1024) {
		return
	}
	var assignee *uuid.UUID
	if len(input.Assignee) == 0 || json.Unmarshal(input.Assignee, &assignee) != nil || assignee != nil && *assignee == uuid.Nil {
		failure(w, storage.ErrInvalid)
		return
	}
	assignment := storage.QualityAssignment{SiteID: a.siteID, ActorID: p.UserID, ContentID: item.ContentID, FindingID: id, ExpectedVersion: expected}
	if assignee != nil {
		assignment.AssigneeID = *assignee
	}
	finding, err := a.store.SetContentQualityAssignee(r.Context(), assignment)
	if errors.Is(err, storage.ErrQualityStale) {
		w.Header().Set("ETag", versionTag(finding.Version))
		problem(w, 412, "stale", "This finding has changed. Reload it before assigning it.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(finding.Version))
	writeJSON(w, http.StatusOK, finding)
}

func (a *API) qualityAssignees(w http.ResponseWriter, r *http.Request, p access.Principal) {
	item, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if !p.Access.Item(access.Content, storage.TargetOf(item)) {
		failure(w, storage.ErrQualityForbidden)
		return
	}
	query, ok := qualityQueryValues(w, r, "after", "limit")
	if !ok {
		return
	}
	after, limit, ok := pageParams(w, query)
	if !ok {
		return
	}
	items, err := a.store.ContentQualityAssignees(r.Context(), a.siteID, p.UserID, item.ContentID, after, limit+1)
	if err != nil {
		failure(w, err)
		return
	}
	writeUUIDPage(w, items, limit, func(assignee storage.QualityAssignee) uuid.UUID { return assignee.ID })
}

func qualityQueryValues(w http.ResponseWriter, r *http.Request, keys ...string) (url.Values, bool) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		problem(w, 400, "quality-query", "Invalid query encoding.")
		return nil, false
	}
	for key, values := range query {
		if len(values) != 1 || values[0] == "" || !slices.Contains(keys, key) {
			problem(w, 400, "quality-query", "Invalid quality filter.")
			return nil, false
		}
	}
	return query, true
}
