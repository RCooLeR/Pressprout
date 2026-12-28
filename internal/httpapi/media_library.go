package httpapi

import (
	"errors"
	"github.com/RCooLeR/Pressprout/internal/mediaservice"
	"net/http"
	"net/url"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// mediaLibraryQuery reads the library filters of GET /media/files:
// view=files (one row per logical file), type, month (YYYY-MM, UTC),
// unattached=1 and a literal filename prefix, besides limit and before.
func mediaLibraryQuery(query url.Values) (storage.MediaLibraryQuery, error) {
	return mediaservice.ParseQuery(query)
}

// mediaFileMonths lists the months for the library's date filter.
func (a *API) mediaFileMonths(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.nativeMediaMetadata(w, r, p, "listMediaMonths")
}

// deleteMediaFile permanently removes a logical file that nothing references.
func (a *API) deleteMediaFile(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !operatorMediaAny(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if !a.operatorMediaFileChange(w, r, p, id) {
		return
	}
	err := a.store.AuthorizeMediaFileDeletion(r.Context(), a.siteID, id, p.UserID, p.Access)
	if errors.Is(err, storage.ErrForbidden) {
		problem(w, http.StatusForbidden, "forbidden", "The SEO settings of a live page or of the site use this picture. Deleting it requires publishing rights there.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	err = a.store.DeleteMediaFile(r.Context(), a.siteID, id)
	if errors.Is(err, storage.ErrMediaInUse) {
		problem(w, http.StatusConflict, "media-in-use",
			"An article revision, a download package or a video uses a version of this file. Remove those references before deleting it.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// mediaTexts reads or replaces a version's library alt text and caption for
// one content language. Editors start from them when they insert the image;
// every placement keeps its own copy. Operators read and write any version;
// editors who may read drafts read the texts of versions shared with them.
func (a *API) mediaTexts(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if r.Method == http.MethodPut {
		a.nativeMediaTextsWrite(w, r, p)
		return
	}
	a.nativeMediaTextsRead(w, r, p)
}
