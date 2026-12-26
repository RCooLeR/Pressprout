package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/redirectservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func stripGardenQuery(raw string) string {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return raw
	}
	if !values.Has("garden") && !values.Has("garden_id") {
		return raw
	}
	values.Del("garden")
	values.Del("garden_id")
	return values.Encode()
}

func redirectReadFailure(w http.ResponseWriter, err error) {
	var query *redirectservice.QueryError
	if errors.As(err, &query) {
		problem(w, 400, query.Category, query.Detail)
	} else {
		editorialAuthorityFailure(w, err)
	}
}
func (a *API) nativeRedirectRead(w http.ResponseWriter, r *http.Request, p access.Principal, operation string) {
	if _, err := redirectservice.ParseQuery(operation, stripGardenQuery(r.URL.RawQuery)); err != nil {
		redirectReadFailure(w, err)
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if ok {
		a.authorityRedirectRead(w, r, storage.OperationAuthority(authority), operation)
	}
}
func (a *API) authorityRedirectRead(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, operation string) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	hostID, ok := a.resolveGardenHost(w, r)
	if !ok {
		return
	}
	service := redirectservice.Service{Store: a.store, HostID: hostID}
	result, err := service.Read(r.Context(), authority, operation, stripGardenQuery(r.URL.RawQuery))
	if err != nil {
		redirectReadFailure(w, err)
		return
	}
	body, err := service.EncodeAndFence(r.Context(), result)
	if err != nil {
		redirectReadFailure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	_, _ = w.Write(body)
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(ctx, result.Release)
}
