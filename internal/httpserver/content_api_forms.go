package httpserver

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"net/http"
	"net/url"
	"regexp"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/formservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

var publicFormKey = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

type publicFormReader interface {
	PublicForm(context.Context, uuid.UUID, string) (storage.PublicForm, error)
}

type publicGardenFormReader interface {
	PublicFormForGarden(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicForm, error)
}

type recaptchaSettingsReader interface {
	ReadRecaptchaSettings(context.Context, uuid.UUID) (storage.RecaptchaSettings, error)
}

func (a *ContentAPI) readFormDefinition(ctx context.Context, key string) (formservice.PublicDefinition, error) {
	var form storage.PublicForm
	var err error
	if gardenReader, ok := a.reader.(publicGardenFormReader); ok {
		form, err = gardenReader.PublicFormForGarden(ctx, a.site, a.host, key)
	} else if reader, ok := a.reader.(publicFormReader); ok {
		form, err = reader.PublicForm(ctx, a.site, key)
	} else {
		return formservice.PublicDefinition{}, storage.ErrNotFound
	}
	if err != nil {
		return formservice.PublicDefinition{}, err
	}
	// The hosted form checks the same settings on every submission, so a client never
	// learns of protection later than the server starts to require it.
	var siteKey string
	if settings, ok := a.reader.(recaptchaSettingsReader); ok {
		protection, err := settings.ReadRecaptchaSettings(ctx, a.site)
		if err != nil {
			return formservice.PublicDefinition{}, err
		}
		if protection.Enabled {
			siteKey = protection.SiteKey
		}
	}
	return formservice.Definition(form, a.absolute("/_pressprout/forms/"+key), siteKey), nil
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
	// following an operator edit, disable, module switch or restored runtime epoch.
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
	if !a.requireModule(ctx, w, r, builtinmodules.Forms) {
		return
	}
	a.writeScoped(w, r, body.Bytes(), definition.Locale, epoch, "forms/"+key)
}
