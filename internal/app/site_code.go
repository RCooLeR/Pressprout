package app

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/host/pages"
)

// siteCode is what the own code of a custom host gets of this site.
type siteCode struct {
	store  *storage.Store
	siteID uuid.UUID
}

func (s siteCode) ContentVersion(ctx context.Context) (string, error) {
	return s.store.PublishedContentVersion(ctx, s.siteID)
}

func (s siteCode) address(origin *url.URL) func(context.Context, uuid.UUID, string) (string, error) {
	return func(ctx context.Context, garden uuid.UUID, path string) (string, error) {
		policy, err := s.store.AddressPolicy(ctx, s.siteID, garden)
		if err != nil {
			return "", err
		}
		address, ok := policy.PublicURL(*origin, path)
		if !ok {
			return "", nil
		}
		return address.String(), nil
	}
}

// wrap puts the site's own handler before the public pages. It may call them
// for itself, outside a visitor's request, so they find the state of the
// built-in modules here.
func (s siteCode) wrap(ctx context.Context, hooks pages.Hooks, public http.Handler) (http.Handler, error) {
	if hooks.Handler == nil {
		return public, nil
	}
	own, err := hooks.Handler(ctx, s, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		public.ServeHTTP(w, r.WithContext(builtinmodules.NewContext(r.Context(), s.store.Modules(r.Context()))))
	}))
	if err == nil && own == nil {
		err = errors.New("the site's own code returned no handler")
	}
	return own, err
}
