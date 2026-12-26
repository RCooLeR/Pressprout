package httpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type publicNavigationReader interface {
	ReadPublicNavigation(context.Context, uuid.UUID, uuid.UUID, string, string, string, func(context.Context, *storage.ThemeReference, string) (bool, string, error)) (storage.PublicNavigationProjection, error)
}

type publicNavigationByKeyReader interface {
	ReadPublicNavigationByKey(context.Context, uuid.UUID, uuid.UUID, string, string, string) (storage.PublicNavigationProjection, error)
}

// SetNavigationLocations supplies the immutable theme release resolver.
func (a *ContentAPI) SetNavigationLocations(resolve func(context.Context, *storage.ThemeReference, string) (bool, string, error)) {
	a.navigationLocation = resolve
}

func (a *ContentAPI) serveNavigation(ctx context.Context, w http.ResponseWriter, r *http.Request, values url.Values) {
	locale, location, menuKey := values.Get("locale"), values.Get("location"), values.Get("menu")
	canonical, err := storage.CanonicalLocale(locale)
	if err != nil || canonical != locale {
		a.problem(w, r, 400)
		return
	}
	if menuKey != "" && location != "" {
		a.problem(w, r, 400)
		return
	}
	if menuKey != "" {
		if !content.ValidNavigationKey(menuKey) {
			a.problem(w, r, 400)
			return
		}
		keyReader, ok := a.reader.(publicNavigationByKeyReader)
		if !ok {
			a.problem(w, r, 404)
			return
		}
		read := func() (storage.PublicNavigationProjection, error) {
			return keyReader.ReadPublicNavigationByKey(ctx, a.site, a.host, locale, menuKey, a.origin.String())
		}
		first, err := read()
		if err != nil {
			a.failure(w, r, err)
			return
		}
		second, err := read()
		if err != nil {
			a.failure(w, r, err)
			return
		}
		if !reflect.DeepEqual(first, second) {
			a.problem(w, r, 503)
			return
		}
		body, err := json.Marshal(struct {
			Locale string                   `json:"locale"`
			Menu   string                   `json:"menu"`
			Items  []content.NavigationLink `json:"items"`
		}{locale, menuKey, second.Links})
		if err != nil || len(body) > maxContentAPIBytes {
			a.problem(w, r, 503)
			return
		}
		a.writeScoped(w, r, body, locale, second.Epoch, "navigation/menu/"+menuKey)
		return
	}
	if !content.ValidNavigationKey(location) {
		a.problem(w, r, 400)
		return
	}
	reader, ok := a.reader.(publicNavigationReader)
	if !ok || a.navigationLocation == nil {
		a.problem(w, r, 404)
		return
	}
	read := func() (storage.PublicNavigationProjection, error) {
		return reader.ReadPublicNavigation(ctx, a.site, a.host, locale, location, a.origin.String(), a.navigationLocation)
	}
	first, err := read()
	if err != nil {
		a.failure(w, r, err)
		return
	}
	second, err := read()
	if err != nil {
		a.failure(w, r, err)
		return
	}
	if !reflect.DeepEqual(first, second) {
		a.problem(w, r, 503)
		return
	}
	body, err := json.Marshal(struct {
		Locale   string                   `json:"locale"`
		Location string                   `json:"location"`
		Items    []content.NavigationLink `json:"items"`
	}{locale, location, second.Links})
	if err != nil || len(body) > maxContentAPIBytes {
		a.problem(w, r, 503)
		return
	}
	theme := "builtin"
	if second.Theme != nil {
		theme = fmt.Sprintf("%s/%s/%s", second.Theme.ID, second.Theme.Version, second.Theme.Digest)
	}
	a.writeScoped(w, r, body, locale, second.Epoch, "navigation/"+location+"/"+theme+"/"+second.MenuKey+"/"+second.ThemeScope)
}
