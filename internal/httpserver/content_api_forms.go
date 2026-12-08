package httpserver

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"net/http"
	"net/url"
	"regexp"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/formservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

var publicFormKey = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

type publicFormReader interface {
	PublicForm(context.Context, uuid.UUID, string) (storage.PublicForm, error)
}

func (a *ContentAPI) readFormDefinition(ctx context.Context, key string) (formservice.PublicDefinition, error) {
	reader, ok := a.reader.(publicFormReader)
	if !ok {
		return formservice.PublicDefinition{}, storage.ErrNotFound
	}
	form, err := reader.PublicForm(ctx, a.site, key)
	if err != nil {
		return formservice.PublicDefinition{}, err
	}
	return formservice.Definition(form, a.absolute("/_pressprout/forms/"+key)), nil
}

func (a *ContentAPI) serveFormDefinition(ctx context.Context, w http.ResponseWriter, r *http.Request, values url.Values, epoch uuid.UUID) {
	key := values.Get("key")
	if !publicFormKey.MatchString(key) {
		a.problem(w, r, http.StatusBadRequest)
		return
	}
	definition, err := a.readFormDefinition(ctx, key)
	if err != nil {
		a.failure(w, r, err)
		return
	}
	var body contentAPIBuffer
	if err := json.MarshalWrite(&body, definition, json.Deterministic(true)); err != nil {
		a.problem(w, r, 503)
		return
	}
	// A form is site-owned, like its hosted route. Re-read the complete enabled
	// definition after projection; never return stale controls or a stale 304
	// following an operator edit, disable or restored runtime epoch.
	currentEpoch, err := a.reader.RuntimeEpoch(ctx)
	if err != nil || currentEpoch != epoch {
		a.problem(w, r, 503)
		return
	}
	current, err := a.readFormDefinition(ctx, key)
	if err != nil {
		a.failure(w, r, err)
		return
	}
	var latest contentAPIBuffer
	if err := json.MarshalWrite(&latest, current, json.Deterministic(true)); err != nil || !bytes.Equal(body.Bytes(), latest.Bytes()) {
		a.problem(w, r, 503)
		return
	}
	currentEpoch, err = a.reader.RuntimeEpoch(ctx)
	if err != nil || currentEpoch != epoch {
		a.problem(w, r, 503)
		return
	}
	a.writeScoped(w, r, body.Bytes(), definition.Locale, epoch, "forms/"+key)
}
