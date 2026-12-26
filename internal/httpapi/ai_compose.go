package httpapi

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/editorialai"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const composePath = "/api/v1/content/ai-compose"
const composeRoute = "POST " + composePath

// A provider can offer saved-field suggestions without offering composition.
// The model receives the brief, language and any selected guide. Form and type
// identities remain inside Pressprout and let the desk match the open editor.
type draftComposer interface {
	Compose(context.Context, editorialai.CompositionInput) (editorialai.Composition, error)
}

func (a *API) canComposeAnywhere(p access.Principal) bool {
	return a.draftComposer != nil && p.Access.Anywhere(access.Content)
}

func (a *API) canCompose(p access.Principal, gardenID uuid.UUID, locale string, typeID uuid.UUID) bool {
	return a.draftComposer != nil && p.Access.CoversDraftCreate(gardenID, locale, typeID)
}

func (a *API) composeTarget(w http.ResponseWriter, r *http.Request, p access.Principal, gardenID, typeID uuid.UUID, locale string) bool {
	// A grant scoped to an existing article cannot create a new one. Use the
	// same empty object identity as the ordinary creation endpoint.
	if !a.canCompose(p, gardenID, locale, typeID) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot compose a new draft in the requested language.")
		return false
	}
	if _, err := a.store.ActiveTypeKey(r.Context(), a.siteID, typeID); err != nil {
		failure(w, err)
		return false
	}
	return true
}

func (a *API) aiCompose(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !a.canComposeAnywhere(p) {
		problem(w, http.StatusForbidden, "forbidden", "Draft composition is unavailable for this account.")
		return
	}
	var request struct {
		writingGuideSelection
		GardenID uuid.UUID `json:"garden_id"`
		DraftID  uuid.UUID `json:"draft_id"`
		TypeID   uuid.UUID `json:"type_id"`
		Locale   string    `json:"locale"`
		Brief    string    `json:"brief"`
	}
	if !decode(w, r, &request, 32<<10) {
		return
	}
	gardenID := request.GardenID
	if gardenID == uuid.Nil {
		var ok bool
		gardenID, ok = a.resolveGardenFilter(w, r)
		if !ok {
			return
		}
	}
	locale, err := storage.CanonicalLocale(request.Locale)
	input := editorialai.CompositionInput{Locale: locale, Brief: request.Brief}
	if err != nil || request.DraftID == uuid.Nil || request.TypeID == uuid.Nil || editorialai.ValidateCompositionInput(input) != nil {
		problem(w, http.StatusUnprocessableEntity, "invalid_composition", "Supply a new form ID, content type, language and a brief within the size limit.")
		return
	}
	if !a.composeTarget(w, r, p, gardenID, request.TypeID, locale) {
		return
	}
	release := a.reserveAssistant(w)
	if release == nil {
		return
	}
	defer release()
	instructions, ok := a.selectedWritingGuide(w, r, locale, request.writingGuideSelection)
	if !ok {
		return
	}
	input.WritingGuide = instructions
	providerCtx := a.beginAssistantTrace(r.Context(), diagnostics.AssistantCompose)
	proposal, err := a.draftComposer.Compose(providerCtx, input)
	if err == nil {
		err = editorialai.ValidateComposition(proposal)
	}
	if !a.assistantResult(w, r, providerCtx, p, diagnostics.AssistantCompose, err, slog.String("draft_id", request.DraftID.String()), slog.String("type_id", request.TypeID.String())) {
		return
	}
	current, err := a.requestPrincipal(r)
	if err != nil {
		failure(w, err)
		return
	}
	if !a.composeTarget(w, r, current, gardenID, request.TypeID, locale) {
		return
	}
	if _, ok := a.selectedWritingGuide(w, r, locale, request.writingGuideSelection); !ok {
		return
	}
	// This identifier addresses a local form, never an article row. Only the
	// normal create command allocates a content identity and first revision.
	writeJSON(w, http.StatusOK, struct {
		DraftID         uuid.UUID `json:"draft_id"`
		TypeID          uuid.UUID `json:"type_id"`
		RequestedLocale string    `json:"requested_locale"`
		Locale          string    `json:"locale"`
		editorialai.Composition
	}{request.DraftID, request.TypeID, request.Locale, locale, proposal})
}
