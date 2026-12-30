package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

// The page tree is shared by every language (decision D7), so changing it
// needs content on a grant without a language restriction. Reading it needs
// draft access in any language.

func pageTreeReadable(w http.ResponseWriter, p access.Principal) bool {
	if !p.Access.Anywhere(access.ReadDraft) {
		problem(w, http.StatusForbidden, "forbidden", "Reading the page tree requires editorial access.")
		return false
	}
	return true
}

func (a *API) pageTreeWritableInGarden(w http.ResponseWriter, p access.Principal, gardenID uuid.UUID) bool {
	if !p.Access.Place(access.Content, a.gardenPlace(gardenID)) {
		problem(w, http.StatusForbidden, "forbidden", "Changing the page tree requires content access for every language.")
		return false
	}
	return true
}

func (a *API) pageTreeWritableForGroup(w http.ResponseWriter, r *http.Request, p access.Principal, group uuid.UUID) bool {
	if !p.Access.AnyPlace(access.Content) {
		problem(w, http.StatusForbidden, "forbidden", "Changing the page tree requires content access for every language.")
		return false
	}
	if p.Access.Place(access.Content, storage.WholeSite) {
		return true
	}
	groupGarden, err := a.store.TranslationGroupGarden(r.Context(), a.siteID, group)
	if err != nil {
		failure(w, err)
		return false
	}
	return a.pageTreeWritableInGarden(w, p, groupGarden)
}

func pageTreeFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, storage.ErrPageTreePlacement):
		problem(w, http.StatusUnprocessableEntity, "page-tree-placement", "Choose a parent in the page tree that is not the page itself or below it, within eight levels.")
	case errors.Is(err, storage.ErrPageTreeFull):
		problem(w, http.StatusUnprocessableEntity, "page-tree-full", "The page tree holds at most 2000 pages.")
	default:
		failure(w, err)
	}
}

// A missing filter keeps the default. Reject ambiguous or malformed values
// instead of falling back to another type or the first page.
func pageTreeFilterID(values []string) (uuid.UUID, bool) {
	if len(values) == 0 {
		return uuid.Nil, true
	}
	id, err := uuid.Parse(values[0])
	return id, len(values) == 1 && err == nil && id != uuid.Nil && id.String() == values[0]
}

func (a *API) pageTree(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !pageTreeReadable(w, p) {
		return
	}
	query := r.URL.Query()
	after, ok := pageTreeFilterID(query["outside_after"])
	if !ok {
		problem(w, http.StatusBadRequest, "outside-after", "Use the cursor from the previous page of unplaced items.")
		return
	}
	outsideType, ok := pageTreeFilterID(query["outside_type_id"])
	if !ok {
		problem(w, http.StatusBadRequest, "outside-type-id", "Use one content type ID for the unplaced items.")
		return
	}
	gardenID, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	s := scope(p, access.ReadDraft)
	s.GardenID = gardenID
	tree, err := a.store.PageTreeForScope(r.Context(), s, after, outsideType)
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(tree.Version))
	writeJSON(w, http.StatusOK, tree)
}

// pageTreeVersion answers a tree write with the version afterwards.
func pageTreeVersion(w http.ResponseWriter, version int64) {
	w.Header().Set("ETag", versionTag(version))
	writeJSON(w, http.StatusOK, struct {
		Version int64 `json:"version"`
	}{version})
}

// pageTreeStale answers a write against an old tree with the current version.
func (a *API) pageTreeStale(w http.ResponseWriter, r *http.Request) {
	version, err := a.store.PageTreeVersion(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(version))
	problem(w, http.StatusPreconditionFailed, "stale", "The page tree changed. Reload it before moving pages again.")
}

func (a *API) placePageTreeNode(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.AnyPlace(access.Content) {
		problem(w, http.StatusForbidden, "forbidden", "Changing the page tree requires content access for every language.")
		return
	}
	group, err := uuid.Parse(r.PathValue("group"))
	if err != nil {
		failure(w, storage.ErrNotFound)
		return
	}
	if !a.pageTreeWritableForGroup(w, r, p, group) {
		return
	}
	expected, ok := requiredVersion(w, r, 1, "page tree")
	if !ok {
		return
	}
	var input struct {
		ParentGroupID uuid.UUID `json:"parent_group_id"`
		Position      int       `json:"position"`
	}
	if !decode(w, r, &input, 4<<10) {
		return
	}
	version, err := a.store.PlacePageTreeNode(r.Context(), a.siteID, group, input.ParentGroupID, input.Position, expected)
	if errors.Is(err, storage.ErrConflict) {
		a.pageTreeStale(w, r)
		return
	}
	if err != nil {
		pageTreeFailure(w, err)
		return
	}
	pageTreeVersion(w, version)
}

func (a *API) removePageTreeNode(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.AnyPlace(access.Content) {
		problem(w, http.StatusForbidden, "forbidden", "Changing the page tree requires content access for every language.")
		return
	}
	group, err := uuid.Parse(r.PathValue("group"))
	if err != nil {
		failure(w, storage.ErrNotFound)
		return
	}
	if !a.pageTreeWritableForGroup(w, r, p, group) {
		return
	}
	expected, ok := requiredVersion(w, r, 1, "page tree")
	if !ok {
		return
	}
	version, err := a.store.RemovePageTreeNode(r.Context(), a.siteID, group, expected)
	if errors.Is(err, storage.ErrConflict) {
		a.pageTreeStale(w, r)
		return
	}
	if err != nil {
		pageTreeFailure(w, err)
		return
	}
	pageTreeVersion(w, version)
}

// siteSectionTheme is what the active theme offers gardens: its layout
// families, token sets and the tokens they override.
type siteSectionTheme struct {
	SectionLayouts []themes.SectionLayoutDeclaration `json:"section_layouts"`
	TokenSets      []themes.TokenSetDeclaration      `json:"token_sets"`
	Tokens         []themes.TokenDetails             `json:"tokens"`
}

func (a *API) activeSectionTheme(ctx context.Context) (siteSectionTheme, error) {
	offer := siteSectionTheme{SectionLayouts: []themes.SectionLayoutDeclaration{}, TokenSets: []themes.TokenSetDeclaration{}, Tokens: []themes.TokenDetails{}}
	if a.themes == nil {
		return offer, nil
	}
	ref, err := a.store.ThemeSelection(ctx, a.siteID)
	if err != nil || ref == nil {
		return offer, err
	}
	details, err := a.themes.Details(*ref)
	if err != nil {
		return offer, err
	}
	offer.SectionLayouts, offer.TokenSets, offer.Tokens = details.SectionLayouts, details.TokenSets, details.Tokens
	return offer, nil
}
