package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) sectionChoices(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.ReadDraft) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot read reusable sections.")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["locale"]) != 1 {
		failure(w, storage.ErrInvalid)
		return
	}
	after, limit, ok := pageParams(w, query)
	if !ok {
		return
	}
	gardenID, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	s := scope(p, access.ReadDraft)
	s.GardenID = gardenID
	items, err := a.store.EditorialSections(r.Context(), s, query.Get("locale"), after, limit+1)
	if err != nil {
		failure(w, err)
		return
	}
	var next string
	if len(items) > limit {
		items = items[:limit]
		next = items[len(items)-1].ContentID.String()
	}
	writeJSON(w, http.StatusOK, struct {
		Items []storage.SectionChoice `json:"items"`
		Next  string                  `json:"next,omitempty"`
	}{items, next})
}

func (a *API) enableSections(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !requireSchemaOperator(w, p) {
		return
	}
	if err := a.store.EnableReusableSections(r.Context(), p.SiteID); err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]uuid.UUID{"type_id": storage.SectionTypeID(p.SiteID)})
}

func (a *API) copySection(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.ReadDraft) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot read reusable sections.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	revision, err := strconv.ParseInt(r.PathValue("revision"), 10, 64)
	if err != nil || revision < 1 {
		failure(w, storage.ErrInvalid)
		return
	}
	body, err := a.store.CopyReusableSection(r.Context(), scope(p, access.ReadDraft), r.URL.Query().Get("locale"), content.SectionPin{SectionID: id, Revision: revision})
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]json.RawMessage{"body": body})
}

func (a *API) sectionApproval(w http.ResponseWriter, r *http.Request, p access.Principal) {
	target, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if target.TypeID != storage.SectionTypeID(p.SiteID) {
		failure(w, storage.ErrNotFound)
		return
	}
	if r.Method == http.MethodPut {
		if !p.Access.Item(access.Publish, storage.Target{GardenID: target.GardenID, Locale: target.Locale, TypeID: target.TypeID, OwnerID: target.OwnerID}) {
			problem(w, http.StatusForbidden, "forbidden", "This account cannot approve reusable sections.")
			return
		}
		if !condition(w, r, target.Version) {
			return
		}
		allGardens := false
		if r.Body != nil {
			raw, err := io.ReadAll(io.LimitReader(r.Body, 1025))
			if err != nil || len(raw) > 1024 {
				failure(w, storage.ErrInvalid)
				return
			}
			if len(bytes.TrimSpace(raw)) > 0 {
				var in struct {
					AllGardens bool `json:"all_gardens"`
				}
				dec := json.NewDecoder(bytes.NewReader(raw))
				dec.DisallowUnknownFields()
				if err := dec.Decode(&in); err != nil {
					failure(w, storage.ErrInvalid)
					return
				}
				allGardens = in.AllGardens
			}
		}
		if err := a.store.ApproveReusableSectionWithScope(r.Context(), storage.PublicationChange{
			SiteID: p.SiteID, ContentID: target.ContentID, ActorID: p.UserID, ExpectedVersion: target.Version,
		}, target.DraftRevision, allGardens); err != nil {
			failure(w, err)
			return
		}
	}
	approved, allGardens, _, err := a.store.ReusableSectionApprovalStatus(r.Context(), p.SiteID, target.ContentID, target.DraftRevision)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"approved":    approved,
		"revision":    target.DraftRevision,
		"all_gardens": allGardens,
		"garden_id":   target.GardenID,
	})
}
