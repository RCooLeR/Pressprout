package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) registerGardens() {
	a.mux.HandleFunc("GET /api/v1/gardens", a.auth(a.listGardens))
	a.mux.HandleFunc("POST /api/v1/gardens", a.auth(a.createGarden))
	a.mux.HandleFunc("PUT /api/v1/gardens/{id}", a.auth(a.updateGarden))
	a.mux.HandleFunc("DELETE /api/v1/gardens/{id}", a.auth(a.deleteGarden))
	a.mux.HandleFunc("DELETE /api/v1/gardens/{id}/former-addresses", a.auth(a.deleteGardenFormerAddress))
	a.mux.HandleFunc("GET /api/v1/gardens/{id}/archives", a.auth(a.listGardenArchives))
	a.mux.HandleFunc("PUT /api/v1/gardens/{id}/archives/{type_id}", a.auth(a.saveGardenArchive))
	a.mux.HandleFunc("POST /api/v1/gardens/{id}/move/preview", a.auth(a.previewGardenMove))
	a.mux.HandleFunc("POST /api/v1/gardens/{id}/move", a.auth(a.moveContentToGarden))
	a.mux.HandleFunc("POST /api/v1/gardens/{id}/copy", a.auth(a.copyGarden))
	a.mux.HandleFunc("GET /api/v1/gardens/{id}/users", a.auth(a.listGardenUsers))
	a.mux.HandleFunc("GET /api/v1/gardens/{id}/users/{user_id}", a.auth(a.getGardenUser))
	a.mux.HandleFunc("PUT /api/v1/gardens/{id}/users/{user_id}/grants", a.auth(a.setGardenUserGrants))
	a.mux.HandleFunc("GET /api/v1/gardens/{id}/roles", a.auth(a.listGardenAssignableRoles))
}

type gardenLanguagesSummary struct {
	Default string            `json:"default"`
	Locales []string          `json:"locales"`
	Codes   map[string]string `json:"codes,omitempty"`
}

type gardenSessionSummary struct {
	GardenID               uuid.UUID              `json:"garden_id"`
	Key                    string                 `json:"key"`
	Name                   string                 `json:"name"`
	Main                   bool                   `json:"main"`
	ParentGardenID         uuid.UUID              `json:"parent_garden_id,omitempty"`
	Address                string                 `json:"address"`
	FullAddress            string                 `json:"full_address"`
	SegmentsBeforeLanguage int                    `json:"segments_before_language"`
	State                  string                 `json:"state"`
	EffectiveState         string                 `json:"effective_state"`
	AllTypes               bool                   `json:"all_types"`
	TypeIDs                []uuid.UUID            `json:"type_ids,omitempty"`
	Layout                 string                 `json:"layout,omitempty"`
	TokenSet               string                 `json:"token_set,omitempty"`
	Navigation             string                 `json:"navigation,omitempty"`
	MenuKey                string                 `json:"menu_key,omitempty"`
	EffectiveLayout        string                 `json:"effective_layout,omitempty"`
	EffectiveTokenSet      string                 `json:"effective_token_set,omitempty"`
	EffectiveNavigation    string                 `json:"effective_navigation,omitempty"`
	EffectiveMenuKey       string                 `json:"effective_menu_key,omitempty"`
	Languages              gardenLanguagesSummary `json:"languages"`
	// Manages* tell the desk which per-garden capabilities this account exercises here.
	ManagesTerms     bool `json:"manages_terms"`
	ManagesUsers     bool `json:"manages_users"`
	ManagesSettings  bool `json:"manages_settings"`
	ManagesSEO       bool `json:"manages_seo"`
	ManagesDownloads bool `json:"manages_downloads"`
	ManagesThemes    bool `json:"manages_themes"`
}

func (a *API) gardensSessionInfo(r *http.Request, p access.Principal) []gardenSessionSummary {
	if a.store == nil {
		return nil
	}
	list, err := a.store.ListGardens(r.Context(), a.siteID)
	if err != nil || len(list) == 0 {
		return nil
	}
	out := make([]gardenSessionSummary, 0, len(list))
	for _, g := range list {
		layout, err := a.store.LanguageLayout(r.Context(), a.siteID, g.GardenID)
		if err != nil {
			layout = storage.LanguageLayout{Default: "en", Locales: []string{"en"}}
		}
		place := storage.PlaceIn(g.GardenID)
		out = append(out, gardenSessionSummary{
			ManagesTerms:           p.Access.Place(access.Taxonomy, place),
			ManagesUsers:           p.Access.Place(access.Users, place),
			ManagesSettings:        p.Access.Place(access.Settings, place),
			ManagesSEO:             p.Access.Place(access.SEO, place),
			ManagesDownloads:       p.Access.Place(access.Downloads, place),
			ManagesThemes:          p.Access.Place(access.Themes, place),
			GardenID:               g.GardenID,
			Key:                    g.Key,
			Name:                   g.Name,
			Main:                   g.Main,
			ParentGardenID:         g.ParentGardenID,
			Address:                g.Address,
			FullAddress:            g.FullAddress,
			SegmentsBeforeLanguage: g.SegmentsBeforeLanguage,
			State:                  g.State,
			EffectiveState:         g.EffectiveState,
			AllTypes:               g.AllTypes,
			TypeIDs:                g.TypeIDs,
			Layout:                 g.Layout,
			TokenSet:               g.TokenSet,
			Navigation:             g.Navigation,
			MenuKey:                g.MenuKey,
			EffectiveLayout:        g.EffectiveLayout,
			EffectiveTokenSet:      g.EffectiveTokenSet,
			EffectiveNavigation:    g.EffectiveNavigation,
			EffectiveMenuKey:       g.EffectiveMenuKey,
			Languages: gardenLanguagesSummary{
				Default: layout.Default,
				Locales: layout.Locales,
				Codes:   layout.Codes,
			},
		})
	}
	return out
}

// gardenPlace converts a resolved garden ID into a storage.Place, falling back
// to the site's main host when gardenID is uuid.Nil (or WholeSite in synthetic
// unit tests where HostID is unset).
func (a *API) gardenPlace(gardenID uuid.UUID) storage.Place {
	if gardenID != uuid.Nil {
		return storage.PlaceIn(gardenID)
	}
	if a.hostID != uuid.Nil {
		return storage.PlaceIn(a.hostID)
	}
	return storage.WholeSite
}

// resolveGardenHost resolves an optional ?garden=<key> or ?garden_id=<uuid> query parameter
// to a single garden's host ID, defaulting to a.hostID when omitted or "all".
func (a *API) resolveGardenHost(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return uuid.Nil, false
	}
	if id == uuid.Nil {
		return a.hostID, true
	}
	return id, true
}

// resolveGardenFilter resolves an optional ?garden=<key> or ?garden_id=<uuid> query parameter.
// Omitted or ?garden=all returns (uuid.Nil, true) meaning "all gardens".
func (a *API) resolveGardenFilter(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	q := r.URL.Query()
	rawID := strings.TrimSpace(q.Get("garden_id"))
	rawKey := strings.TrimSpace(q.Get("garden"))
	if rawID == "" && (rawKey == "" || rawKey == "all") {
		return uuid.Nil, true
	}
	if rawID != "" {
		id, err := uuid.Parse(rawID)
		if err != nil || id == uuid.Nil {
			problem(w, http.StatusBadRequest, "garden", "Invalid garden_id parameter.")
			return uuid.Nil, false
		}
		if a.store == nil {
			return id, true
		}
		g, err := a.store.Garden(r.Context(), a.siteID, id)
		if errors.Is(err, storage.ErrNotFound) {
			problem(w, http.StatusNotFound, "garden-not-found", "Garden not found.")
			return uuid.Nil, false
		}
		if err != nil {
			failure(w, err)
			return uuid.Nil, false
		}
		return g.GardenID, true
	}
	if !storage.ValidGardenKey(rawKey) {
		problem(w, http.StatusBadRequest, "garden", "Invalid garden parameter.")
		return uuid.Nil, false
	}
	if a.store == nil {
		return a.hostID, true
	}
	g, err := a.store.GardenByKey(r.Context(), a.siteID, rawKey)
	if errors.Is(err, storage.ErrNotFound) {
		problem(w, http.StatusNotFound, "garden-not-found", "Garden not found.")
		return uuid.Nil, false
	}
	if err != nil {
		failure(w, err)
		return uuid.Nil, false
	}
	return g.GardenID, true
}

func (a *API) listGardens(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.ReadDraft) && !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot view gardens.")
		return
	}
	list, err := a.store.ListGardens(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	type gardenThemeSummary struct {
		ID        string `json:"id,omitempty"`
		Version   string `json:"version,omitempty"`
		Digest    string `json:"digest,omitempty"`
		Inherited bool   `json:"inherited"`
	}
	type gardenDetail struct {
		storage.Garden
		Languages   gardenLanguagesSummary `json:"languages"`
		ActiveTheme *gardenThemeSummary    `json:"active_theme,omitempty"`
	}
	items := make([]gardenDetail, 0, len(list))
	for _, g := range list {
		layout, lErr := a.store.LanguageLayout(r.Context(), a.siteID, g.GardenID)
		if lErr != nil {
			layout = storage.LanguageLayout{Default: "en", Locales: []string{"en"}}
		}
		var themeSummary *gardenThemeSummary
		if ts, tErr := a.store.ThemeStatusForGarden(r.Context(), a.siteID, g.GardenID); tErr == nil {
			themeSummary = &gardenThemeSummary{Inherited: ts.Inherited}
			if ts.Active != nil {
				themeSummary.ID = ts.Active.ID
				themeSummary.Version = ts.Active.Version
				themeSummary.Digest = ts.Active.Digest
			}
		}
		items = append(items, gardenDetail{
			Garden:      g,
			ActiveTheme: themeSummary,
			Languages: gardenLanguagesSummary{
				Default: layout.Default,
				Locales: layout.Locales,
				Codes:   layout.Codes,
			},
		})
	}
	offer, err := a.activeSectionTheme(r.Context())
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "theme": offer})
}

func (a *API) createGarden(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Creating gardens requires site settings access.")
		return
	}
	var in struct {
		ParentGardenID         uuid.UUID   `json:"parent_garden_id"`
		Key                    string      `json:"key"`
		Name                   string      `json:"name"`
		Address                string      `json:"address"`
		SegmentsBeforeLanguage int         `json:"segments_before_language"`
		AllTypes               *bool       `json:"all_types"`
		TypeIDs                []uuid.UUID `json:"type_ids"`
		Layout                 string      `json:"layout"`
		TokenSet               string      `json:"token_set"`
		Navigation             string      `json:"navigation"`
		MenuKey                string      `json:"menu_key"`
		DefaultLocale          string      `json:"default_locale"`
		Locales                []string    `json:"locales"`
	}
	if !decode(w, r, &in, 16<<10) {
		return
	}
	allTypes := true
	if in.AllTypes != nil {
		allTypes = *in.AllTypes
	}
	created, err := a.store.CreateGarden(r.Context(), storage.CreateGardenInput{
		SiteID:                 a.siteID,
		ParentGardenID:         in.ParentGardenID,
		ActorID:                p.UserID,
		Key:                    strings.TrimSpace(in.Key),
		Name:                   in.Name,
		Address:                strings.TrimSpace(in.Address),
		SegmentsBeforeLanguage: in.SegmentsBeforeLanguage,
		AllTypes:               allTypes,
		TypeIDs:                in.TypeIDs,
		Layout:                 strings.TrimSpace(in.Layout),
		TokenSet:               strings.TrimSpace(in.TokenSet),
		Navigation:             strings.TrimSpace(in.Navigation),
		MenuKey:                strings.TrimSpace(in.MenuKey),
		DefaultLocale:          strings.TrimSpace(in.DefaultLocale),
		Locales:                in.Locales,
	})
	if err != nil {
		gardenMutationFailure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(created.Version))
	writeJSON(w, http.StatusCreated, created)
}

func (a *API) updateGarden(w http.ResponseWriter, r *http.Request, p access.Principal) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct {
		ExpectedVersion        *int64      `json:"expected_version"`
		Name                   *string     `json:"name"`
		Address                *string     `json:"address"`
		SegmentsBeforeLanguage *int        `json:"segments_before_language"`
		State                  *string     `json:"state"`
		AllTypes               *bool       `json:"all_types"`
		TypeIDs                []uuid.UUID `json:"type_ids"`
		Layout                 *string     `json:"layout"`
		TokenSet               *string     `json:"token_set"`
		Navigation             *string     `json:"navigation"`
		MenuKey                *string     `json:"menu_key"`
	}
	if !decode(w, r, &in, 16<<10) {
		return
	}
	onlyLook := in.Name == nil && in.Address == nil && in.SegmentsBeforeLanguage == nil &&
		in.State == nil && in.AllTypes == nil && in.TypeIDs == nil &&
		(in.Layout != nil || in.TokenSet != nil || in.Navigation != nil || in.MenuKey != nil)
	if !p.Access.Site(access.Settings) {
		if !onlyLook || !p.Access.Place(access.Themes, storage.PlaceIn(id)) {
			problem(w, http.StatusForbidden, "forbidden", "Updating gardens requires site settings access or garden theme access for look settings.")
			return
		}
		current, err := a.store.Garden(r.Context(), a.siteID, id)
		if err != nil {
			gardenMutationFailure(w, err)
			return
		}
		nextNav := current.Navigation
		if in.Navigation != nil {
			nextNav = strings.TrimSpace(*in.Navigation)
		}
		nextMenu := current.MenuKey
		if in.MenuKey != nil {
			nextMenu = strings.TrimSpace(*in.MenuKey)
		}
		menuChanged := nextNav != current.Navigation || nextMenu != current.MenuKey
		if menuChanged && !p.Access.Place(access.Menus, storage.PlaceIn(id)) {
			problem(w, http.StatusForbidden, "forbidden", "Changing a garden's navigation menu binding requires menus access.")
			return
		}
	}
	if in.ExpectedVersion == nil || *in.ExpectedVersion < 1 {
		problem(w, http.StatusUnprocessableEntity, "expected-version", "Provide the current garden version.")
		return
	}
	trimOpt := func(v *string) *string {
		if v == nil {
			return nil
		}
		t := strings.TrimSpace(*v)
		return &t
	}
	in.Address = trimOpt(in.Address)
	in.Layout = trimOpt(in.Layout)
	in.TokenSet = trimOpt(in.TokenSet)
	in.Navigation = trimOpt(in.Navigation)
	in.MenuKey = trimOpt(in.MenuKey)
	updated, err := a.store.UpdateGarden(r.Context(), storage.UpdateGardenInput{
		SiteID:                 a.siteID,
		GardenID:               id,
		ActorID:                p.UserID,
		ExpectedVersion:        *in.ExpectedVersion,
		Name:                   in.Name,
		Address:                in.Address,
		SegmentsBeforeLanguage: in.SegmentsBeforeLanguage,
		State:                  in.State,
		AllTypes:               in.AllTypes,
		TypeIDs:                in.TypeIDs,
		Layout:                 in.Layout,
		TokenSet:               in.TokenSet,
		Navigation:             in.Navigation,
		MenuKey:                in.MenuKey,
	})
	if err != nil {
		gardenMutationFailure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(updated.Version))
	writeJSON(w, http.StatusOK, updated)
}

func (a *API) deleteGarden(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Deleting gardens requires site settings access.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var expected int64
	if raw := strings.TrimSpace(r.URL.Query().Get("expected_version")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 1 {
			problem(w, http.StatusUnprocessableEntity, "expected-version", "Provide a valid expected_version.")
			return
		}
		expected = v
	} else {
		v, ok := requiredVersion(w, r, 1, "garden")
		if !ok {
			return
		}
		expected = v
	}
	if err := a.store.DeleteGarden(r.Context(), a.siteID, id, expected); err != nil {
		gardenMutationFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) deleteGardenFormerAddress(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Managing former garden addresses requires site settings access.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	addr := strings.TrimSpace(r.URL.Query().Get("address"))
	if addr == "" || !strings.HasPrefix(addr, "/") {
		problem(w, http.StatusUnprocessableEntity, "address", "Provide the former full address starting with /.")
		return
	}
	if err := a.store.DeleteGardenFormerAddress(r.Context(), a.siteID, id, addr); err != nil {
		gardenMutationFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) listGardenArchives(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Viewing garden archive settings requires site settings access.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if _, err := a.store.Garden(r.Context(), a.siteID, id); err != nil {
		gardenMutationFailure(w, err)
		return
	}
	types, err := a.store.EditorialTypes(r.Context(), storage.EditorialScope{SiteID: a.siteID, Reach: storage.EverythingReach()}, uuid.Nil, 100)
	if err != nil {
		failure(w, err)
		return
	}
	type gardenArchiveItem struct {
		TypeID    uuid.UUID `json:"type_id"`
		Namespace string    `json:"namespace"`
		Key       string    `json:"key"`
		Label     string    `json:"label"`
		Enabled   bool      `json:"enabled"`
		Slug      string    `json:"slug"`
	}
	items := make([]gardenArchiveItem, 0, len(types))
	for _, t := range types {
		arch, aErr := a.store.TypeArchiveForGarden(r.Context(), a.siteID, id, t.TypeID)
		if aErr != nil && !errors.Is(aErr, storage.ErrNotFound) {
			failure(w, aErr)
			return
		}
		items = append(items, gardenArchiveItem{
			TypeID:    t.TypeID,
			Namespace: t.Namespace,
			Key:       t.Key,
			Label:     t.Label,
			Enabled:   arch.Enabled,
			Slug:      arch.Slug,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"garden_id": id, "items": items})
}

func (a *API) saveGardenArchive(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Saving garden archive settings requires site settings access.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	typeID, err := uuid.Parse(r.PathValue("type_id"))
	if err != nil || typeID == uuid.Nil {
		problem(w, http.StatusBadRequest, "type-id", "Invalid content type ID.")
		return
	}
	if _, err := a.store.Garden(r.Context(), a.siteID, id); err != nil {
		gardenMutationFailure(w, err)
		return
	}
	var in struct {
		Enabled bool   `json:"enabled"`
		Slug    string `json:"slug"`
	}
	if !decode(w, r, &in, 4<<10) {
		return
	}
	saved, err := a.store.SaveGardenTypeArchive(r.Context(), a.siteID, id, typeID, in.Enabled, strings.TrimSpace(in.Slug))
	if err != nil {
		gardenMutationFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

type gardenMoveRequest struct {
	GroupIDs            []uuid.UUID          `json:"translation_group_ids,omitempty"`
	BranchRootGroupID   uuid.UUID            `json:"branch_root_group_id,omitempty"`
	AttachToTree        bool                 `json:"attach_to_tree,omitempty"`
	TargetParentGroupID *uuid.UUID           `json:"target_parent_group_id,omitempty"`
	PathOverrides       map[uuid.UUID]string `json:"path_overrides,omitempty"`
	RemovePathPrefix    string               `json:"remove_path_prefix,omitempty"`
	ExpectedTreeVersion *int64               `json:"expected_tree_version,omitempty"`
	ExpectedVersions    map[uuid.UUID]int64  `json:"expected_versions,omitempty"`
}

func (a *API) decodeGardenMoveInput(w http.ResponseWriter, r *http.Request, p access.Principal, targetGardenID uuid.UUID) (storage.GardenMoveInput, bool) {
	var body gardenMoveRequest
	if !decode(w, r, &body, 256<<10) {
		return storage.GardenMoveInput{}, false
	}
	var targetParent *uuid.UUID
	if body.TargetParentGroupID != nil {
		v := *body.TargetParentGroupID
		targetParent = &v
	} else if body.AttachToTree {
		root := uuid.Nil
		targetParent = &root
	}
	acc := p.Access
	return storage.GardenMoveInput{
		SiteID:              a.siteID,
		ActorID:             p.UserID,
		TargetGardenID:      targetGardenID,
		GroupIDs:            body.GroupIDs,
		BranchRootGroupID:   body.BranchRootGroupID,
		TargetParentGroupID: targetParent,
		PathOverrides:       body.PathOverrides,
		RemovePathPrefix:    strings.TrimRight(body.RemovePathPrefix, "/"),
		ExpectedTreeVersion: body.ExpectedTreeVersion,
		ExpectedVersions:    body.ExpectedVersions,
		Origin:              a.publicOrigin,
		Access:              &acc,
	}, true
}

func (a *API) previewGardenMove(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.Content) {
		problem(w, http.StatusForbidden, "forbidden", "Moving content between gardens requires content editing access.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	in, ok := a.decodeGardenMoveInput(w, r, p, id)
	if !ok {
		return
	}
	preview, err := a.store.PreviewGardenMove(r.Context(), in)
	if err != nil {
		gardenMutationFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (a *API) moveContentToGarden(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.Content) {
		problem(w, http.StatusForbidden, "forbidden", "Moving content between gardens requires content editing access.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	in, ok := a.decodeGardenMoveInput(w, r, p, id)
	if !ok {
		return
	}
	result, err := a.store.MoveContentToGarden(r.Context(), in)
	if err != nil {
		var blocked *storage.GardenMoveBlockedError
		if errors.As(err, &blocked) {
			status := http.StatusConflict
			code := "move-blocked"
			if errors.Is(err, storage.ErrForbidden) {
				status = http.StatusForbidden
				code = "forbidden"
			}
			writeJSON(w, status, map[string]any{
				"type":    "urn:pressprout:problem:" + code,
				"title":   blocked.Error(),
				"status":  status,
				"preview": blocked.Preview,
			})
			return
		}
		gardenMutationFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *API) copyGarden(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Copying a garden requires site-wide settings access.")
		return
	}
	sourceID, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct {
		ParentGardenID         uuid.UUID `json:"parent_garden_id"`
		Key                    string    `json:"key"`
		Name                   string    `json:"name"`
		Address                string    `json:"address"`
		SegmentsBeforeLanguage int       `json:"segments_before_language"`
		PublishCopies          bool      `json:"publish_copies"`
	}
	if !decode(w, r, &in, 8<<10) {
		return
	}
	if in.PublishCopies && !p.Access.Site(access.Publish) {
		problem(w, http.StatusForbidden, "forbidden", "Publishing copies while copying a garden requires site-wide publishing access.")
		return
	}
	result, err := a.store.CopyGarden(r.Context(), storage.CopyGardenInput{
		SiteID:                 a.siteID,
		SourceGardenID:         sourceID,
		ActorID:                p.UserID,
		ParentGardenID:         in.ParentGardenID,
		Key:                    in.Key,
		Name:                   in.Name,
		Address:                in.Address,
		SegmentsBeforeLanguage: in.SegmentsBeforeLanguage,
		PublishCopies:          in.PublishCopies,
	})
	if err != nil {
		gardenMutationFailure(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

func gardenMutationFailure(w http.ResponseWriter, err error) {
	inUse, addressInUse := errors.AsType[*storage.AddressInUseError](err)
	switch {
	case addressInUse:
		problemWithDetails(w, http.StatusConflict, "conflict", err.Error(), map[string]any{"field_key": "address", "conflicts": inUse.Conflicts, "conflicts_total": inUse.Total})
	case errors.Is(err, storage.ErrForbidden):
		problem(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, storage.ErrNotFound):
		problem(w, http.StatusNotFound, "not-found", err.Error())
	case errors.Is(err, storage.ErrConflict):
		problem(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, storage.ErrReservedPath):
		problem(w, http.StatusUnprocessableEntity, "reserved-path", err.Error())
	case errors.Is(err, storage.ErrInvalid):
		problem(w, http.StatusUnprocessableEntity, "invalid-garden", err.Error())
	default:
		failure(w, err)
	}
}
