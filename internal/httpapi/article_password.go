package httpapi

import (
	"errors"
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type articlePasswordStatus struct {
	Enabled bool `json:"enabled"`
}

func (a *API) articlePassword(w http.ResponseWriter, r *http.Request, p access.Principal) {
	status, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if !p.Access.Item(access.Publish, storage.Target{Locale: status.Locale}) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot manage the publication password.")
		return
	}
	if status.TypeID == storage.SectionTypeID(a.siteID) {
		failure(w, storage.ErrNotFound)
		return
	}
	ctx := r.Context()
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if !condition(w, r, status.Version) {
			return
		}
		if status.PublishedRevision == nil || status.Visibility == nil || *status.Visibility != "private" {
			problem(w, http.StatusConflict, "private_publication_required", "Publish the article privately before managing its password.")
			return
		}
		var verifier string
		if r.Method == http.MethodPut {
			var in struct {
				Password string `json:"password"`
			}
			if !decode(w, r, &in, 8<<10) {
				return
			}
			var err error
			verifier, err = access.NewPasswordVerifier(in.Password)
			if errors.Is(err, access.ErrPassword) {
				problem(w, http.StatusBadRequest, "password-policy", "Use at least 15 characters and at most 1024 UTF-8 bytes.")
				return
			}
			if err != nil {
				failure(w, err)
				return
			}
		}
		change := storage.PublicationChange{SiteID: a.siteID, ContentID: status.ContentID, ActorID: p.UserID, ExpectedVersion: status.Version}
		if err := a.store.SetArticlePassword(ctx, change, verifier); err != nil {
			a.transitionError(w, r, status, err)
			return
		}
		status, ok = a.target(w, r, p)
		if !ok {
			return
		}
	}
	// Read the policy between version reads so a concurrent publication or
	// password change cannot pair a policy with the wrong article version.
	for range 3 {
		enabled, err := a.store.ArticlePasswordStatus(ctx, a.siteID, status.ContentID)
		if err != nil {
			failure(w, err)
			return
		}
		current, ok := a.target(w, r, p)
		if !ok {
			return
		}
		if current.Version == status.Version {
			w.Header().Set("ETag", versionTag(current.Version))
			writeJSON(w, http.StatusOK, articlePasswordStatus{Enabled: enabled})
			return
		}
		status = current
	}
	failure(w, storage.ErrConflict)
}
