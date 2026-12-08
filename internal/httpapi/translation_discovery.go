package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/translationservice"
)

func (a *API) authorityTranslations(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, source uuid.UUID) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	result, err := translationservice.List(r.Context(), a.store, authority, source, r.URL.RawQuery)
	if native, ok := errors.AsType[*translationservice.PageError](err); ok {
		problem(w, 400, native.Category, native.Detail)
		return
	}
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := translationservice.EncodeAndFence(r.Context(), a.store, result)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(ctx, result.Release)
}
