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

// The page tree and site sections are shared by every language (decision
// D7), so changing them needs content on a grant without a language
// restriction. Reading them needs draft access in any language. Binding a
// section to a saved menu, or changing or removing that binding, also needs
// menus: it decides which saved menu visitors see, as a theme location
// assignment does.

func pageTreeReadable(w http.ResponseWriter, p access.Principal) bool {
	if !p.Access.Anywhere(access.ReadDraft) {
		problem(w, http.StatusForbidden, "forbidden", "Reading the page tree requires editorial access.")
		return false
	}
	return true
}

func (a *API) pageTreeWritableInGarden(w http.ResponseWriter, p access.Principal, gardenID uuid.UUID) bool {
	if !p.Access.Place(access.Content, a.gardenPlace(gardenID)) {
		problem(w, http.StatusForbidden, "forbidden", "Changing the page tree or site sections requires content access for every language.")
		return false
	}
	return true
}

func (a *API) pageTreeWritableForGroup(w http.ResponseWriter, r *http.Request, p access.Principal, group uuid.UUID) bool {
	if !p.Access.AnyPlace(access.Content) {
		problem(w, http.StatusForbidden, "forbidden", "Changing the page tree or site sections requires content access for every language.")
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
	var claimed *storage.SiteSectionTypeConflict
	switch {
	case errors.Is(err, storage.ErrSectionTreeChanged):
		problem(w, http.StatusConflict, "section-tree-changed", "Review the updated page tree before saving this section.")
	case errors.As(err, &claimed):
		problem(w, http.StatusConflict, "site-section-type", "A selected type already belongs to site section "+claimed.Section+".")
	case errors.Is(err, storage.ErrSiteSectionRoot):
		problem(w, http.StatusConflict, "site-section-root", "This page is the root of a site section. Delete the section before removing the page from the tree.")
	case errors.Is(err, storage.ErrSiteSectionRootTaken):
		problem(w, http.StatusConflict, "site-section-root-taken", "This page is already the root of a site section.")
	case errors.Is(err, storage.ErrPageTreePlacement):
		problem(w, http.StatusUnprocessableEntity, "page-tree-placement", "Choose a parent in the page tree that is not the page itself or below it, within eight levels.")
	case errors.Is(err, storage.ErrPageTreeFull):
		problem(w, http.StatusUnprocessableEntity, "page-tree-full", "The page tree holds at most 2000 pages.")
	case errors.Is(err, storage.ErrSiteSectionLimit):
		problem(w, http.StatusUnprocessableEntity, "site-section-limit", "A site has at most 64 site sections.")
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
	if !a.store.SiteSectionsEnabled(r.Context()) {
		// Stored sections stay, but the desk shows the tree without them.
		tree.Sections = []storage.SiteSection{}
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
		problem(w, http.StatusForbidden, "forbidden", "Changing the page tree or site sections requires content access for every language.")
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
		problem(w, http.StatusForbidden, "forbidden", "Changing the page tree or site sections requires content access for every language.")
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
	if errors.Is(err, storage.ErrConflict) && !errors.Is(err, storage.ErrSiteSectionRoot) {
		a.pageTreeStale(w, r)
		return
	}
	if err != nil {
		pageTreeFailure(w, err)
		return
	}
	pageTreeVersion(w, version)
}

// siteSectionTheme is what the active theme offers site sections: its layout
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

func (a *API) siteSections(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !pageTreeReadable(w, p) {
		return
	}
	gardenID, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	s := scope(p, access.ReadDraft)
	s.GardenID = gardenID
	sections, err := a.store.SiteSectionsForScope(ctx, s)
	if err != nil {
		failure(w, err)
		return
	}
	offer, err := a.activeSectionTheme(ctx)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Sections []storage.SiteSection `json:"sections"`
		Theme    siteSectionTheme      `json:"theme"`
	}{sections, offer})
}

// siteSectionInput is a section's settings; creation also names the key and root.
type siteSectionInput struct {
	ExpectedTreeVersion int64       `json:"expected_tree_version"`
	GardenID            uuid.UUID   `json:"garden_id"`
	Key                 string      `json:"key"`
	RootGroupID         uuid.UUID   `json:"root_group_id"`
	Layout              string      `json:"layout"`
	TokenSet            string      `json:"token_set"`
	Navigation          string      `json:"navigation"`
	MenuKey             string      `json:"menu_key"`
	TypeIDs             []uuid.UUID `json:"type_ids"`
}

func (in siteSectionInput) settings() storage.SiteSectionSettings {
	return storage.SiteSectionSettings{Layout: in.Layout, TokenSet: in.TokenSet, Navigation: in.Navigation, MenuKey: in.MenuKey, TypeIDs: in.TypeIDs}
}

// menuBindingChanged reports a change to which saved menu a section shows.
func menuBindingChanged(before, after storage.SiteSectionSettings) bool {
	if before.Navigation != storage.SiteSectionNavigationMenu && after.Navigation != storage.SiteSectionNavigationMenu {
		return false
	}
	return before.Navigation != after.Navigation || before.MenuKey != after.MenuKey
}

func siteSectionMenuForbidden(w http.ResponseWriter) {
	problem(w, http.StatusForbidden, "site-section-menu", "Showing a saved menu in a site section requires the menus capability.")
}

func writeSiteSection(w http.ResponseWriter, status int, section storage.SiteSection) {
	w.Header().Set("ETag", versionTag(section.Version))
	writeJSON(w, status, section)
}

func (a *API) createSiteSection(w http.ResponseWriter, r *http.Request, p access.Principal) {
	gardenID, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	var input siteSectionInput
	if !decode(w, r, &input, 8<<10) {
		return
	}
	if gardenID == uuid.Nil && input.GardenID != uuid.Nil {
		gardenID = input.GardenID
	}
	if !a.pageTreeWritableInGarden(w, p, gardenID) {
		return
	}
	if menuBindingChanged(storage.SiteSectionSettings{}, input.settings()) && !p.Access.Place(access.Menus, a.gardenPlace(gardenID)) {
		siteSectionMenuForbidden(w)
		return
	}
	section, _, err := a.store.CreateSiteSectionInGarden(r.Context(), a.siteID, gardenID, p.UserID, input.Key, input.RootGroupID, input.ExpectedTreeVersion, input.settings())
	if errors.Is(err, storage.ErrConflict) && !errors.Is(err, storage.ErrSectionTreeChanged) && !errors.Is(err, storage.ErrSiteSectionRootTaken) && !isTypeConflict(err) {
		problem(w, http.StatusConflict, "site-section-key", "Another site section already uses this key.")
		return
	}
	if err != nil {
		pageTreeFailure(w, err)
		return
	}
	writeSiteSection(w, http.StatusCreated, section)
}

func isTypeConflict(err error) bool {
	var claimed *storage.SiteSectionTypeConflict
	return errors.As(err, &claimed)
}

func (a *API) siteSection(w http.ResponseWriter, r *http.Request, p access.Principal) {
	gardenID, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	if r.Method == http.MethodGet && !pageTreeReadable(w, p) || r.Method != http.MethodGet && !a.pageTreeWritableInGarden(w, p, gardenID) {
		return
	}
	ctx := r.Context()
	key := r.PathValue("key")
	if r.Method == http.MethodGet {
		s := scope(p, access.ReadDraft)
		s.GardenID = gardenID
		current, err := a.store.SiteSectionForScope(ctx, s, key)
		if err != nil {
			failure(w, err)
			return
		}
		writeSiteSection(w, http.StatusOK, current)
		return
	}
	current, err := a.store.SiteSectionInGarden(ctx, a.siteID, gardenID, key)
	if err != nil {
		failure(w, err)
		return
	}
	switch r.Method {
	case http.MethodDelete:
		if !condition(w, r, current.Version) {
			return
		}
		before := storage.SiteSectionSettings{Navigation: current.Navigation, MenuKey: current.MenuKey}
		if menuBindingChanged(before, storage.SiteSectionSettings{}) && !p.Access.Place(access.Menus, a.gardenPlace(gardenID)) {
			siteSectionMenuForbidden(w)
			return
		}
		if _, err := a.store.DeleteSiteSectionInGarden(ctx, a.siteID, gardenID, key, current.Version); err != nil {
			a.siteSectionWriteFailure(w, r, gardenID, key, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !condition(w, r, current.Version) {
		return
	}
	var input siteSectionInput
	if !decode(w, r, &input, 8<<10) {
		return
	}
	if input.Key != "" && input.Key != key || input.RootGroupID != uuid.Nil && input.RootGroupID != current.RootGroupID {
		problem(w, http.StatusUnprocessableEntity, "site-section-identity", "A site section keeps its key and root page.")
		return
	}
	before := storage.SiteSectionSettings{Navigation: current.Navigation, MenuKey: current.MenuKey}
	if menuBindingChanged(before, input.settings()) && !p.Access.Place(access.Menus, a.gardenPlace(gardenID)) {
		siteSectionMenuForbidden(w)
		return
	}
	updated, _, err := a.store.UpdateSiteSectionInGarden(ctx, a.siteID, gardenID, p.UserID, key, current.Version, input.ExpectedTreeVersion, input.settings())
	if err != nil {
		a.siteSectionWriteFailure(w, r, gardenID, key, err)
		return
	}
	writeSiteSection(w, http.StatusOK, updated)
}

// siteSectionWriteFailure answers a lost race with the section's current version.
func (a *API) siteSectionWriteFailure(w http.ResponseWriter, r *http.Request, gardenID uuid.UUID, key string, err error) {
	if errors.Is(err, storage.ErrConflict) && !isTypeConflict(err) {
		latest, readErr := a.store.SiteSectionInGarden(r.Context(), a.siteID, gardenID, key)
		if readErr != nil {
			failure(w, readErr)
			return
		}
		if !condition(w, r, latest.Version) {
			return
		}
	}
	pageTreeFailure(w, err)
}
