package httpapi

import (
	"context"
	"net/http"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/diagnosticsservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"time"
)

func (a *API) nativeDiagnosticRead(w http.ResponseWriter, r *http.Request, p access.Principal, operation string) {
	if !p.Access.Site(access.Settings) {
		problem(w, 403, "forbidden", "This report requires a site-wide operator grant.")
		return
	}
	if r.URL.RawQuery != "" || (operation == "getCrawlerReadiness" && r.URL.ForceQuery) {
		problem(w, 400, "query", "This report takes no query parameters.")
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if ok {
		a.authorityDiagnosticRead(w, r, storage.OperationAuthority(authority), operation)
	}
}
func (a *API) authorityDiagnosticRead(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, operation string) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	if r.URL.RawQuery != "" || r.URL.ForceQuery && (authority.Kind != storage.EditorialSession || operation == "getCrawlerReadiness") {
		problem(w, 400, "query", "This report takes no query parameters.")
		return
	}
	service := diagnosticsservice.Service{Store: a.store, Crawler: &a.crawlerReadinessInfo}
	result, err := service.Read(r.Context(), authority, operation)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := service.EncodeAndFence(r.Context(), result)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	_, _ = w.Write(body)
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(ctx, result.Release)
}
