package app

import (
	"context"
	"sync"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

// activeTheme keeps one compiled release per instance. The SQL reference is
// checked for every render so activation and rollback also reach other servers.
type activeTheme struct {
	store    *storage.Store
	site     uuid.UUID
	repo     *themes.Repository
	fallback *rendering.Renderer
	mu       sync.Mutex
	ref      storage.ThemeReference
	compiled *rendering.Renderer
}

func (s *activeTheme) current(ctx context.Context) (*rendering.Renderer, error) {
	ref, err := s.store.ThemeSelection(ctx, s.site)
	if err != nil {
		return nil, err
	}
	return s.renderReference(ctx, ref)
}

// renderReference uses the selection from the same SQL snapshot as the public
// article. Looking up the active theme again here could mix two generations.
func (s *activeTheme) renderReference(ctx context.Context, ref *storage.ThemeReference) (*rendering.Renderer, error) {
	if ref == nil {
		return s.fallback, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.compiled != nil && s.ref == *ref {
		return s.compiled, nil
	}
	theme, err := s.repo.Load(*ref)
	if err != nil {
		return nil, err
	}
	s.compiled, s.ref = theme, *ref
	return theme, nil
}
