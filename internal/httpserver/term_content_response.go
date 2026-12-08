package httpserver

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	jsonv2 "encoding/json/v2"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *ContentAPI) fenceTermContentError(ctx context.Context, w http.ResponseWriter, r *http.Request, epoch uuid.UUID, original error, recheck func() error) {
	latest := recheck()
	current, err := a.reader.RuntimeEpoch(ctx)
	if err != nil || current != epoch || !(errors.Is(original, storage.ErrNotFound) && errors.Is(latest, storage.ErrNotFound) || errors.Is(original, storage.ErrInvalid) && errors.Is(latest, storage.ErrInvalid)) {
		a.problem(w, r, http.StatusServiceUnavailable)
		return
	}
	a.failure(w, r, original)
}
func (a *ContentAPI) sendTermContent(ctx context.Context, w http.ResponseWriter, r *http.Request, data any, locale string, epoch uuid.UUID, recheck func() (bool, error)) {
	var out contentAPIBuffer
	encodeErr := jsonv2.MarshalWrite(&out, data, jsonv2.Deterministic(true))
	same, err := recheck()
	current, epochErr := a.reader.RuntimeEpoch(ctx)
	if encodeErr != nil || err != nil || epochErr != nil || current != epoch || !same {
		a.problem(w, r, http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Del("ETag")
	w.Header().Set("Content-Language", locale)
	w.Header().Set("Content-Length", strconv.Itoa(out.Len()))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(out.Bytes())
	}
}
