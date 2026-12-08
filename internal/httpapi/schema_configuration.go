package httpapi

import (
	"context"
	"net/http"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/schemaservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"time"
)

func (a *API) nativeSchemaConfiguration(w http.ResponseWriter, r *http.Request, p access.Principal, operation string) {
	authority, ok := a.draftAuthority(w, r, p)
	if ok {
		a.authoritySchemaConfiguration(w, r, storage.OperationAuthority(authority), operation)
	}
}
func (a *API) authoritySchemaConfiguration(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, operation string) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	if authority.Kind != storage.EditorialSession && (r.URL.RawQuery != "" || r.URL.ForceQuery) {
		problem(w, 400, "query", "This schema read takes no query parameters.")
		return
	}
	target := schemaservice.ConfigurationTarget{Location: r.PathValue("location"), Key: r.PathValue("key")}
	if operation == "getTypeSettings" {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		if authority.Kind != storage.EditorialSession && id.String() != r.PathValue("id") {
			failure(w, storage.ErrNotFound)
			return
		}
		target.TypeID = id
	}
	result, err := schemaservice.ReadConfiguration(r.Context(), a.store, authority, operation, target)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := schemaservice.EncodeConfigurationAndFence(r.Context(), a.store, result)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(result.Version))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	_, _ = w.Write(body)
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(ctx, result.Release)
}
