package app

import (
	"context"
	"sync"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

const maxCompiledThemeCache = 32

// activeTheme keeps compiled theme releases in a bounded per-process cache so
// multiple gardens can render different themes (or per-garden customizations)
// concurrently. The SQL reference is checked on render so activation and
// rollback propagate across processes.
type activeTheme struct {
	store    *storage.Store
	site     uuid.UUID
	repo     *themes.Repository
	fallback *rendering.Renderer
	mu       sync.Mutex
	compiled map[storage.ThemeReference]*rendering.Renderer
	order    []storage.ThemeReference
}

func (s *activeTheme) current(ctx context.Context) (*rendering.Renderer, error) {
	ref, err := s.store.ThemeSelection(ctx, s.site)
	if err != nil {
		return nil, err
	}
	return s.renderReference(ctx, ref)
}

func (s *activeTheme) currentForHost(ctx context.Context, hostID uuid.UUID) (*rendering.Renderer, error) {
	ref, err := s.store.ThemeSelectionForHost(ctx, s.site, hostID)
	if err != nil {
		return nil, err
	}
	return s.renderReference(ctx, ref)
}

// renderReference uses the selection from the same SQL snapshot as the public
// article. Looking up the active theme again here could mix two generations.
func (s *activeTheme) renderReference(ctx context.Context, ref *storage.ThemeReference) (*rendering.Renderer, error) {
	if ref == nil || ref.ID == "" {
		return s.fallback, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cached, ok := s.compiled[*ref]; ok {
		return cached, nil
	}
	theme, err := s.repo.Load(*ref)
	if err != nil {
		return nil, err
	}
	if s.compiled == nil {
		s.compiled = make(map[storage.ThemeReference]*rendering.Renderer)
	}
	if len(s.order) >= maxCompiledThemeCache {
		evict := s.order[0]
		s.order = s.order[1:]
		delete(s.compiled, evict)
	}
	s.compiled[*ref] = theme
	s.order = append(s.order, *ref)
	return theme, nil
}
