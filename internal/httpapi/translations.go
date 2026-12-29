package httpapi

import (
	"net/http"
	"strconv"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

func (a *API) translations(w http.ResponseWriter, r *http.Request, p access.Principal) {
	source, ok := a.target(w, r, p)
	if !ok {
		return
	}
	ctx := r.Context()
	if r.Method != http.MethodPost {
		after, limit, ok := pageParams(w, r.URL.Query())
		if !ok {
			return
		}
		items, err := a.store.EditorialTranslations(ctx, scope(p, access.ReadDraft), source.ContentID, after, limit+1)
		if err != nil {
			failure(w, err)
			return
		}
		page := map[string]any{}
		if after == uuid.Nil {
			tags, err := a.store.TrashedTranslationLocales(ctx, scope(p, access.ReadDraft), source.ContentID)
			if err != nil {
				failure(w, err)
				return
			}
			if len(tags) > 0 {
				page["trashed_locales"] = tags
			}
			translatable, err := a.store.TranslatableLocales(ctx, a.siteID, p.Access, source)
			if err != nil {
				failure(w, err)
				return
			}
			if len(translatable) > 0 {
				page["translatable_locales"] = translatable
			}
		}
		if len(items) > limit {
			items = items[:limit]
			page["next"] = items[limit-1].ContentID
		}
		page["items"] = items
		writeJSON(w, http.StatusOK, page)
		return
	}
	var input struct {
		draftFields
		Locale         string `json:"locale"`
		SourceRevision int64  `json:"source_revision"`
	}
	bodyLimit := max(storage.MaxJSONBytes, a.store.Limits().MaxArticleBodyBytes())
	if !decode(w, r, &input, int64(storage.MaxFieldsDocumentBytes+bodyLimit+(1<<20))) {
		return
	}
	locale, err := storage.CanonicalLocale(input.Locale)
	if err != nil {
		failure(w, err)
		return
	}
	if !p.Access.Item(access.Content, storage.TargetFor(source.GardenID, locale, source.TypeID, p.UserID)) {
		problem(w, 403, "forbidden", "This account cannot create an item in the requested locale.")
		return
	}
	if !condition(w, r, source.Version) {
		return
	}
	// An edition may copy fields from a draft. Both source read access and
	// destination create access must be established before storage sees it.
	referenceScope := scope(p, access.ReadDraft)
	snap, err := a.store.CreateTranslationDraft(ctx, storage.TranslationDraftInput{
		SiteID: a.siteID, SourceContentID: source.ContentID, SourceRevision: input.SourceRevision,
		ExpectedSourceVersion: source.Version, OwnerID: p.UserID, EditorID: p.UserID, Locale: locale,
		Title: input.Title, Slug: input.Slug, Body: input.Body, Values: input.Values, TermIDs: input.TermIDs,
		ModuleOverrides:        input.ModuleOverrides,
		FeaturedImageVersionID: input.FeaturedImage.VersionID, ReferenceScope: &referenceScope, CanSelectPrivateMedia: p.Access.MediaIn(a.gardenPlace(source.GardenID)),
	})
	if err != nil {
		a.transitionError(w, r, source, err)
		return
	}
	status := storage.ContentStatus{ContentID: snap.ContentID, GardenID: snap.GardenID, TypeID: snap.TypeID, OwnerID: p.UserID, Locale: locale, Version: snap.Version, DraftRevision: snap.Revision}
	w.Header().Set("Location", "/api/v1/content/"+snap.ContentID.String())
	sendArticle(w, http.StatusCreated, view(status, snap))
}

// unpreparedPictures lists what visitors would miss if the revision went live,
// so that Desk can ask before it publishes.
func (a *API) unpreparedPictures(w http.ResponseWriter, r *http.Request, p access.Principal) {
	status, ok := a.target(w, r, p)
	if !ok {
		return
	}
	revision, err := strconv.ParseInt(r.PathValue("revision"), 10, 64)
	if err != nil || revision < 1 {
		failure(w, storage.ErrNotFound)
		return
	}
	items, err := a.store.UnpreparedPicturesForActor(r.Context(), a.siteID, status.ContentID, p.UserID, revision, p.Access)
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *API) sharedEditions(w http.ResponseWriter, r *http.Request, p access.Principal) {
	// Earlier editions can contain unpublished fields from any locale in
	// the group. A single-locale grant cannot authorize that read.
	if !p.Access.AnyPlace(access.Content) {
		problem(w, 403, "forbidden", "Managing shared field editions requires all-language editorial access.")
		return
	}
	status, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if !p.Access.Place(access.Content, a.gardenPlace(status.GardenID)) {
		problem(w, 403, "forbidden", "Managing shared field editions requires editorial access for this garden.")
		return
	}
	if r.Method != http.MethodPost {
		items, err := a.store.SharedEditions(r.Context(), a.siteID, status.ContentID)
		if err != nil {
			failure(w, err)
			return
		}
		if items == nil {
			items = []storage.SharedEdition{}
		}
		writeJSON(w, 200, map[string]any{"items": items})
		return
	}
	if !condition(w, r, status.Version) {
		return
	}
	var in struct {
		EditionID uuid.UUID `json:"edition_id"`
	}
	if !decode(w, r, &in, 1024) {
		return
	}
	snap, err := a.store.AdoptSharedEdition(r.Context(), storage.SharedAdoptionInput{
		SiteID: a.siteID, ContentID: status.ContentID, EditorID: p.UserID, EditionID: in.EditionID, ExpectedVersion: status.Version,
	})
	if err != nil {
		a.transitionError(w, r, status, err)
		return
	}
	status.DraftRevision, status.Version = snap.Revision, snap.Version
	sendArticle(w, 200, view(status, snap))
}

func (a *API) moveTranslationGroup(w http.ResponseWriter, r *http.Request, p access.Principal) {
	status, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if !condition(w, r, status.Version) {
		return
	}
	var in struct {
		TargetGroupID *uuid.UUID `json:"target_group_id"`
	}
	if !decode(w, r, &in, 1024) {
		return
	}
	var targetGroupID uuid.UUID
	if in.TargetGroupID != nil {
		targetGroupID = *in.TargetGroupID
	}
	updated, err := a.store.MoveArticleTranslationGroup(r.Context(), storage.MoveTranslationGroupInput{
		SiteID:          a.siteID,
		ContentID:       status.ContentID,
		TargetGroupID:   targetGroupID,
		ActorID:         p.UserID,
		ExpectedVersion: status.Version,
		Access:          p.Access,
	})
	if err != nil {
		a.transitionError(w, r, status, err)
		return
	}
	w.Header().Set("ETag", versionTag(updated.Version))
	writeJSON(w, http.StatusOK, updated)
}
