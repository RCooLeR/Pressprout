// Package layoutservice shares active-theme layout discovery with editorial authority.
package layoutservice

import (
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"maps"
	"net/url"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const ResponseLimit = 128 << 10

type Provider func(context.Context) (*rendering.Renderer, error)
type Page struct {
	Layouts []rendering.Layout `json:"layouts"`
	// Design is the theme's design scale for the desk; omitted for a theme
	// without one.
	Design *rendering.DesignCatalog `json:"design,omitempty"`
}
type Result struct {
	Data     Page
	Proof    storage.SchemaReadAccess
	theme    *rendering.Renderer
	provider Provider
}

// LayoutPreviewPath is the desk address of a flexible layout's preview image.
func LayoutPreviewPath(key, version string) string {
	return "/api/v1/layouts/" + url.PathEscape(key) + "/preview?v=" + version
}

// withPreviewLinks returns the theme's design catalog with each layout's
// preview asset name replaced by the desk address of its image.
func withPreviewLinks(theme *rendering.Renderer) *rendering.DesignCatalog {
	catalog := theme.DesignCatalog()
	if catalog == nil {
		return nil
	}
	catalog.Layouts = maps.Clone(catalog.Layouts)
	for key, target := range catalog.Layouts {
		target.Preview = ""
		if preview, ok := theme.LayoutPreview(key); ok {
			target.Preview = LayoutPreviewPath(key, preview.Version)
		}
		catalog.Layouts[key] = target
	}
	return catalog
}

func resolve(ctx context.Context, provider Provider) (*rendering.Renderer, error) {
	if provider == nil {
		return nil, nil
	}
	return provider(ctx)
}
func Read(ctx context.Context, store *storage.Store, a storage.OperationAuthority, provider Provider) (Result, error) {
	proof, err := store.PrepareSchemaRead(ctx, a, "listLayouts", uuid.Nil)
	if err != nil {
		return Result{}, err
	}
	result := Result{Data: Page{Layouts: []rendering.Layout{}}, Proof: proof, provider: provider}
	if !proof.Empty {
		result.theme, err = resolve(ctx, provider)
		if err == nil && result.theme != nil {
			result.Data.Layouts = result.theme.Layouts()
			result.Data.Design = withPreviewLinks(result.theme)
		}
	}
	if err != nil {
		if fence := store.FenceSchemaRead(ctx, proof); fence != nil {
			return Result{}, fence
		}
		return Result{}, err
	}
	return result, nil
}
func EncodeAndFence(ctx context.Context, store *storage.Store, result Result) ([]byte, error) {
	body, encodeErr := json.Marshal(result.Data)
	if !result.Proof.Empty {
		current, err := resolve(ctx, result.provider)
		if err != nil {
			if fence := store.FenceSchemaRead(ctx, result.Proof); fence != nil {
				return nil, fence
			}
			return nil, err
		}
		if current != result.theme {
			if fence := store.FenceSchemaRead(ctx, result.Proof); fence != nil {
				return nil, fence
			}
			return nil, storage.ErrEditorialCredentials
		}
	}
	if err := store.FenceSchemaRead(ctx, result.Proof); err != nil {
		return nil, err
	}
	if !result.Proof.Empty {
		current, err := resolve(ctx, result.provider)
		if err != nil {
			if fence := store.FenceSchemaRead(ctx, result.Proof); fence != nil {
				return nil, fence
			}
			return nil, err
		}
		if current != result.theme {
			if fence := store.FenceSchemaRead(ctx, result.Proof); fence != nil {
				return nil, fence
			}
			return nil, storage.ErrEditorialCredentials
		}
	}
	if encodeErr != nil {
		return nil, encodeErr
	}
	if len(result.Data.Layouts) > 128 || len(body) > ResponseLimit {
		return nil, storage.ErrInvalid
	}
	return body, nil
}
