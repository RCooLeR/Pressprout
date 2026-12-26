package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/editorialai"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const mediaAssistantRoute = "POST /api/v1/content/{id}/ai-media-suggestions"

type mediaRecommender interface {
	RecommendMedia(context.Context, editorialai.MediaInput) (editorialai.MediaChoice, error)
}

// aiMediaPreview serves the JPEG approved for the chosen placement. Article
// editors can inspect that rendition without receiving access to the original.
func (a *API) aiMediaPreview(w http.ResponseWriter, r *http.Request, p access.Principal) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	if a.mediaRecommender == nil || !a.canUseAssistant(p) {
		problem(w, http.StatusForbidden, "forbidden", "Media recommendations are unavailable for this account.")
		return
	}
	status, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if !p.Access.Item(access.Content, storage.TargetOf(status)) {
		problem(w, http.StatusForbidden, "forbidden", "Draft editing access is required.")
		return
	}
	query := r.URL.Query()
	expected, ok := revisionNumber(query.Get("article_version"))
	if !ok || len(query["article_version"]) != 1 {
		failure(w, storage.ErrInvalid)
		return
	}
	if expected != status.Version {
		problem(w, http.StatusPreconditionFailed, "stale", "The article changed. Request another image suggestion.")
		return
	}
	id, err := uuid.Parse(r.PathValue("version"))
	placement := r.PathValue("placement")
	if err != nil || id == uuid.Nil || id.String() != r.PathValue("version") || (placement != "featured" && placement != "inline") {
		failure(w, storage.ErrNotFound)
		return
	}
	rendition, err := a.store.AssistantMediaRendition(r.Context(), a.siteID, id, placement, p.Access.Place(access.Media, storage.PlaceIn(status.GardenID)))
	if err != nil {
		failure(w, err)
		return
	}
	if a.privateFilesDir == "" {
		problem(w, http.StatusServiceUnavailable, "media-store", "Private file storage is not configured.")
		return
	}
	downloads.ServePrivateFeaturedRendition(w, r, a.privateFilesDir, rendition)
}

func (a *API) aiMediaSuggestions(w http.ResponseWriter, r *http.Request, p access.Principal) {
	status, ok := a.assistantDraft(w, r, p)
	if !ok {
		return
	}
	if a.mediaRecommender == nil {
		problem(w, http.StatusForbidden, "forbidden", "Media recommendations are unavailable.")
		return
	}
	var in struct {
		Brief            string `json:"brief"`
		Prefix           string `json:"prefix"`
		DescriptionQuery string `json:"description_query"`
		Placement        string `json:"placement"`
	}
	if !decode(w, r, &in, 32<<10) {
		return
	}
	if !editorialai.ValidBrief(in.Brief) || (in.Placement != "featured" && in.Placement != "inline") {
		problem(w, http.StatusUnprocessableEntity, "invalid_selection", "Enter a brief and choose an image placement.")
		return
	}
	release := a.reserveAssistant(w)
	if release == nil {
		return
	}
	defer release()
	ctx := r.Context()
	rows, err := a.store.SearchAssistantMediaCandidates(ctx, a.siteID, in.Prefix, in.DescriptionQuery, in.Placement, p.Access.Place(access.Media, storage.PlaceIn(status.GardenID)), 12)
	if err != nil {
		failure(w, err)
		return
	}
	reply := map[string]any{"revision": status.DraftRevision, "placement": in.Placement}
	if len(rows) > 0 {
		// Ordinals belong to this request. The model cannot invent a version
		// ID, fetch a URL, or select a file outside the authorized result set.
		input := editorialai.MediaInput{Locale: status.Locale, Brief: in.Brief, Placement: in.Placement,
			Candidates: make([]editorialai.MediaCandidate, len(rows))}
		for i, row := range rows {
			input.Candidates[i] = editorialai.MediaCandidate{Choice: i + 1, Name: row.Name, Description: row.Description}
		}
		providerCtx := a.beginAssistantTrace(ctx, diagnostics.AssistantRecommendMedia)
		choice, err := a.mediaRecommender.RecommendMedia(providerCtx, input)
		if err == nil {
			err = editorialai.ValidateMediaChoice(input, choice)
		}
		if !a.assistantResult(w, r, providerCtx, p, diagnostics.AssistantRecommendMedia, err, slog.String("content_id", status.ContentID.String()), slog.Int64("revision", status.DraftRevision)) {
			return
		}
		// An editor can sign out, save another revision, or lose access while
		// the model is running. A rendition may also have been revoked.
		current, ok := a.recheckAssistantDraft(w, r)
		if !ok {
			return
		}
		if choice.Choice > 0 {
			selected := rows[choice.Choice-1]
			row, err := a.store.SearchAssistantMediaCandidate(ctx, a.siteID, selected.VersionID, in.Prefix, in.DescriptionQuery, in.Placement, current.Access.Place(access.Media, storage.PlaceIn(status.GardenID)))
			if err != nil && !errors.Is(err, storage.ErrNotFound) {
				failure(w, err)
				return
			}
			// A corrected description may still match the words but contradict
			// the evidence used by the model. Only return the choice it reviewed.
			if err == nil && row.Description == selected.Description {
				reply["image"] = row
			}
		}
	}
	w.Header().Set("ETag", versionTag(status.Version))
	writeJSON(w, http.StatusOK, reply)
}
