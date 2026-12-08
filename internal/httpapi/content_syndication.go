package httpapi

import (
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) syndicationIdentity(w http.ResponseWriter, r *http.Request, principal access.Principal) {
	key, err := a.store.SyndicationIdentity(r.Context(), a.siteID, principal.UserID)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, 200, key)
}

func (a *API) contentSyndication(w http.ResponseWriter, r *http.Request, principal access.Principal) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	in := storage.SyndicationInput{Operation: "status"}
	if r.Method == http.MethodPost && !decode(w, r, &in, storage.MaxSyndicationRequestBytes) {
		return
	}
	in.SiteID, in.ActorID, in.ContentID = a.siteID, principal.UserID, id
	result, err := a.store.Syndication(r.Context(), in)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, 200, result)
}
