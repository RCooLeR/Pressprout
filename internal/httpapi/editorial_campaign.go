package httpapi

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func campaignAccess(w http.ResponseWriter, p access.Principal, capability access.Capability) bool {
	if p.Access.Anywhere(capability) {
		return true
	}
	problem(w, http.StatusForbidden, "forbidden", "This account lacks permission for this campaign action.")
	return false
}

func (a *API) editorialCampaigns(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !campaignAccess(w, p, access.ReadDraft) {
		return
	}
	var after uuid.UUID
	if r.URL.RawQuery != "" {
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err == nil && len(q) == 1 && len(q["after"]) == 1 {
			after, err = uuid.Parse(q.Get("after"))
		}
		if err != nil || after == uuid.Nil {
			failure(w, storage.ErrInvalid)
			return
		}
	}
	const pageSize = 20
	items, err := a.store.EditorialCampaigns(r.Context(), scope(p, access.ReadDraft), after, pageSize+1)
	if err != nil {
		failure(w, err)
		return
	}
	response := struct {
		Items []storage.CampaignSummary `json:"items"`
		Next  string                    `json:"next,omitempty"`
	}{Items: items}
	if len(items) > pageSize {
		response.Items, response.Next = items[:pageSize], items[pageSize-1].ID.String()
	}
	writeJSON(w, http.StatusOK, response)
}

func campaignFailure(w http.ResponseWriter, err error) {
	var conflict *storage.CampaignPathConflict
	if errors.As(err, &conflict) {
		problem(w, http.StatusConflict, "campaign-path-conflict", conflict.Error())
		return
	}
	var memberErr *storage.CampaignMemberError
	if errors.As(err, &memberErr) {
		details := map[string]any{"content_id": memberErr.ContentID}
		if memberErr.Title != "" {
			details["member_title"] = memberErr.Title
		}
		if memberErr.Reason != "" {
			details["reason"] = memberErr.Reason
		}
		switch {
		case errors.Is(err, storage.ErrScheduleForbidden) || errors.Is(err, storage.ErrForbidden):
			problemWithDetails(w, http.StatusForbidden, "campaign-member-forbidden", memberErr.Error(), details)
		case errors.Is(err, storage.ErrReservedPath):
			problemWithDetails(w, http.StatusUnprocessableEntity, "reserved-path", memberErr.Error(), details)
		case errors.Is(err, storage.ErrReviewRequired):
			problemWithDetails(w, http.StatusConflict, "review_required", memberErr.Error(), details)
		case errors.Is(err, storage.ErrConflict):
			problemWithDetails(w, http.StatusConflict, "campaign-member-conflict", memberErr.Error(), details)
		case errors.Is(err, storage.ErrInvalid):
			problemWithDetails(w, http.StatusUnprocessableEntity, "invalid", memberErr.Error(), details)
		case errors.Is(err, storage.ErrNotFound):
			problemWithDetails(w, http.StatusNotFound, "not-found", memberErr.Error(), details)
		default:
			failure(w, err)
		}
		return
	}
	failure(w, err)
}

func (a *API) proposeEditorialCampaign(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !campaignAccess(w, p, access.Content) {
		return
	}
	var proposal storage.CampaignProposal
	limit := int64(max(512<<10, a.store.Limits().MaxCampaignMembers*4096))
	if !decode(w, r, &proposal, limit) {
		return
	}
	result, err := a.store.ProposeCampaign(r.Context(), p.SiteID, a.hostID, p.UserID, proposal)
	if err != nil {
		campaignFailure(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

func (a *API) editorialCampaign(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !campaignAccess(w, p, access.ReadDraft) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	result, err := a.store.EditorialCampaign(r.Context(), scope(p, access.ReadDraft), id)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *API) authorizeEditorialCampaign(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !campaignAccess(w, p, access.Publish) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var consent struct {
		Replace map[uuid.UUID]int64 `json:"replace_generations"`
	}
	replaceLimit := int64(max(4096, a.store.Limits().MaxCampaignMembers*80+256))
	if r.ContentLength != 0 && !decode(w, r, &consent, replaceLimit) {
		return
	}
	result, err := a.store.AuthorizeCampaignReplacing(r.Context(), scope(p, access.ReadDraft), a.hostID, p.UserID, id, consent.Replace)
	if err != nil {
		campaignFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *API) launchEditorialCampaign(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !campaignAccess(w, p, access.Publish) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	result, err := a.store.LaunchCampaignNow(r.Context(), scope(p, access.ReadDraft), a.hostID, p.UserID, id)
	if err != nil {
		campaignFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *API) withdrawEditorialCampaign(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !campaignAccess(w, p, access.Publish) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	result, err := a.store.WithdrawCampaign(r.Context(), scope(p, access.ReadDraft), a.hostID, p.UserID, id)
	if err != nil {
		campaignFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *API) campaignArticle(w http.ResponseWriter, r *http.Request, p access.Principal) {
	status, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if !p.Access.Item(access.Content, storage.TargetOf(status)) || status.TypeID == storage.SectionTypeID(p.SiteID) {
		failure(w, storage.ErrNotFound)
		return
	}
	generation, err := a.store.PublicationScheduleGeneration(r.Context(), p.SiteID, status.ContentID)
	if err != nil {
		failure(w, err)
		return
	}
	items, err := a.store.EditorialArticleSummaries(r.Context(), scope(p, access.Content), []uuid.UUID{status.ContentID})
	if err != nil {
		failure(w, err)
		return
	}
	if len(items) != 1 {
		failure(w, storage.ErrNotFound)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		storage.ContentStatus
		ScheduleGeneration int64  `json:"schedule_generation"`
		Title              string `json:"title"`
	}{status, generation, items[0].Title})
}
