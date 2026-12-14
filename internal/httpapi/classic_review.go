package httpapi

import (
	"maps"
	"net/http"
	"slices"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type classicReviewInput struct {
	Images []struct {
		ID        uuid.UUID `json:"id"`
		VersionID uuid.UUID `json:"version_id"`
	} `json:"images"`
}

func (a *API) previewClassicReview(w http.ResponseWriter, r *http.Request, p access.Principal) {
	status, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if !p.Allows(access.Content, status.Locale) {
		problem(w, 403, "forbidden", "Previewing WordPress conversion requires draft editing access.")
		return
	}
	if !condition(w, r, status.Version) {
		return
	}
	var in classicReviewInput
	if r.ContentLength != 0 && !decodeJSON(w, r, &in, 32<<10, true) {
		return
	}
	mappings := make(map[uuid.UUID]uuid.UUID, len(in.Images))
	if len(in.Images) > importer.MaxClassicReviewBlocks {
		problem(w, 400, "classic-image-mappings", "Too many Classic image mappings.")
		return
	}
	for _, image := range in.Images {
		if _, duplicate := mappings[image.ID]; duplicate || image.ID == uuid.Nil || image.VersionID == uuid.Nil {
			problem(w, 400, "classic-image-mappings", "Each source image requires a unique ID and a media version ID.")
			return
		}
		mappings[image.ID] = image.VersionID
	}
	snapshot, err := a.store.GetRevision(r.Context(), status.ContentID, status.TypeID, status.DraftRevision)
	if err != nil {
		failure(w, err)
		return
	}
	review := importer.PreviewClassicBodyWithImages(snapshot.Body, mappings)
	p, err = a.requestPrincipal(r)
	if err != nil {
		failure(w, err)
		return
	}
	if !p.Allows(access.ReadDraft, status.Locale) {
		failure(w, storage.ErrNotFound)
		return
	}
	if !p.Allows(access.Content, status.Locale) {
		problem(w, 403, "forbidden", "Previewing WordPress conversion requires draft editing access.")
		return
	}
	if len(mappings) > 0 && (review.Held == "" || review.Held == "image_mapping_required") {
		available, err := a.classicReviewImagesAvailable(r, p, mappings)
		if err != nil {
			failure(w, err)
			return
		}
		if !available {
			review = importer.ClassicReview{Held: "invalid_image_mapping", Images: review.Images}
		}
	}
	current, ok := a.target(w, r, p)
	if !ok || !condition(w, r, current.Version) {
		return
	}
	w.Header().Set("ETag", versionTag(current.Version))
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, review)
}

func (a *API) classicReviewImagesAvailable(r *http.Request, p access.Principal, mappings map[uuid.UUID]uuid.UUID) (bool, error) {
	return a.editorialImagesAvailable(r, p, slices.Collect(maps.Values(mappings)))
}

// editorialImagesAvailable reports whether the account can place every
// version as an inline image.
func (a *API) editorialImagesAvailable(r *http.Request, p access.Principal, versions []uuid.UUID) (bool, error) {
	seen := make(map[uuid.UUID]bool, len(versions))
	ids := make([]uuid.UUID, 0, len(versions))
	for _, id := range versions {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for batch := range slices.Chunk(ids, storage.MaxEditorialSummaryIDs) {
		items, err := a.store.EditorialMediaSummaries(r.Context(), a.siteID, batch, p.Allows(access.Content, ""))
		if err != nil {
			return false, err
		}
		if len(items) != len(batch) {
			return false, nil
		}
		for _, item := range items {
			if !storage.IsEditorialImage(item.DetectedType) {
				return false, nil
			}
		}
	}
	return true, nil
}
