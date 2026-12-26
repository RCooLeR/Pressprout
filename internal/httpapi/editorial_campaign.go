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

func (a *API) proposeEditorialCampaign(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !campaignAccess(w, p, access.Content) {
		return
	}
	var proposal storage.CampaignProposal
	if !decode(w, r, &proposal, 512<<10) {
		return
	}
	result, err := a.store.ProposeCampaign(r.Context(), p.SiteID, a.hostID, p.UserID, proposal)
	var conflict *storage.CampaignPathConflict
	if errors.As(err, &conflict) {
		problem(w, http.StatusConflict, "campaign-path-conflict", conflict.Error())
		return
	}
	if err != nil {
		failure(w, err)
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
	if r.ContentLength != 0 && !decode(w, r, &consent, 4096) {
		return
	}
	result, err := a.store.AuthorizeCampaignReplacing(r.Context(), scope(p, access.Publish), a.hostID, p.UserID, id, consent.Replace)
	if err != nil {
		failure(w, err)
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
	result, err := a.store.LaunchCampaignNow(r.Context(), scope(p, access.Publish), a.hostID, p.UserID, id)
	var conflict *storage.CampaignPathConflict
	if errors.As(err, &conflict) {
		problem(w, http.StatusConflict, "campaign-path-conflict", conflict.Error())
		return
	}
	if err != nil {
		failure(w, err)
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
	result, err := a.store.WithdrawCampaign(r.Context(), scope(p, access.Publish), a.hostID, p.UserID, id)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *API) campaignArticle(w http.ResponseWriter, r *http.Request, p access.Principal) {
	status, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if !p.Access.Item(access.Content, storage.Target{Locale: status.Locale}) || status.TypeID == storage.SectionTypeID(p.SiteID) {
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
