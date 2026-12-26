package importer

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

var gardenRefKey = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)

// GardenTarget describes one destination garden for multi-garden WordPress imports.
type GardenTarget struct {
	GardenID     uuid.UUID
	PathPrefixed bool
	Languages    storage.LanguageLayout
	SuggestPath  func(typeID uuid.UUID, locale, slug string, published time.Time) (string, error)
}

type gardenLoaderStore interface {
	ListGardens(context.Context, uuid.UUID) ([]storage.Garden, error)
	LanguageLayout(context.Context, uuid.UUID, uuid.UUID) (storage.LanguageLayout, error)
	PathSuggester(context.Context, uuid.UUID, uuid.UUID) func(uuid.UUID, string, string, time.Time) (string, error)
}

// LoadGardenTargets builds a lookup table of every garden on siteID keyed by
// both its garden key and its canonical lowercase UUID string.
func LoadGardenTargets(ctx context.Context, store gardenLoaderStore, siteID uuid.UUID, withSuggest bool) (map[string]GardenTarget, error) {
	gardens, err := store.ListGardens(ctx, siteID)
	if err != nil {
		return nil, err
	}
	targets := make(map[string]GardenTarget, len(gardens)*2)
	for _, g := range gardens {
		layout, err := store.LanguageLayout(ctx, siteID, g.GardenID)
		if err != nil {
			return nil, err
		}
		target := GardenTarget{
			GardenID:     g.GardenID,
			PathPrefixed: !g.Main && g.State != storage.GardenStateSeparate,
			Languages:    layout,
		}
		if withSuggest {
			target.SuggestPath = store.PathSuggester(ctx, siteID, g.GardenID)
		}
		targets[g.Key] = target
		targets[g.GardenID.String()] = target
	}
	return targets, nil
}

// ResolveGardenRef resolves a garden key or UUID string against loaded garden targets.
func ResolveGardenRef(ref string, targets map[string]GardenTarget) (GardenTarget, error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return GardenTarget{}, nil
	}
	if t, ok := targets[trimmed]; ok {
		return t, nil
	}
	if id, err := uuid.Parse(trimmed); err == nil && id != uuid.Nil {
		if t, ok := targets[id.String()]; ok {
			return t, nil
		}
		if len(targets) == 0 {
			return GardenTarget{GardenID: id}, nil
		}
	}
	return GardenTarget{}, fmt.Errorf("unknown destination garden %q", ref)
}

func validMappingGardenRef(ref string) bool {
	if ref == "" {
		return true
	}
	if id, err := uuid.Parse(ref); err == nil && id != uuid.Nil && strings.EqualFold(ref, id.String()) {
		return true
	}
	return gardenRefKey.MatchString(ref)
}

func (run *wordpressRun) gardenHostRoot(gardenID uuid.UUID) bool {
	if gardenID == uuid.Nil || len(run.opts.Gardens) == 0 {
		return true
	}
	if target, ok := run.opts.Gardens[gardenID.String()]; ok {
		return !target.PathPrefixed
	}
	return true
}

func (run *wordpressRun) resolveGarden(destination TypeMapping, override ItemMapping) (uuid.UUID, storage.LanguageLayout, func(uuid.UUID, string, string, time.Time) (string, error), error) {
	ref := override.Garden
	if ref == "" {
		ref = destination.Garden
	}
	if ref == "" {
		ref = run.mapping.Garden
	}
	if ref != "" {
		target, err := ResolveGardenRef(ref, run.opts.Gardens)
		if err != nil {
			return uuid.Nil, storage.LanguageLayout{}, nil, err
		}
		layout := target.Languages
		suggest := target.SuggestPath
		if len(run.opts.Gardens) == 0 {
			layout = run.opts.Languages
			suggest = run.opts.SuggestPath
		}
		return target.GardenID, layout, suggest, nil
	}
	gid := run.opts.GardenID
	if gid == uuid.Nil {
		gid = run.opts.HostID
	}
	if gid != uuid.Nil {
		if t, ok := run.opts.Gardens[gid.String()]; ok {
			suggest := t.SuggestPath
			if suggest == nil {
				suggest = run.opts.SuggestPath
			}
			return t.GardenID, t.Languages, suggest, nil
		}
	}
	return gid, run.opts.Languages, run.opts.SuggestPath, nil
}

func (run *wordpressRun) validateMappingGardens() error {
	if run.mapping.Garden != "" {
		if _, err := ResolveGardenRef(run.mapping.Garden, run.opts.Gardens); err != nil {
			return err
		}
	}
	for _, destination := range run.mapping.routes() {
		if destination.Garden != "" {
			if _, err := ResolveGardenRef(destination.Garden, run.opts.Gardens); err != nil {
				return err
			}
		}
	}
	for rawID, entry := range run.mapping.Items {
		if entry.Garden != "" {
			if _, err := ResolveGardenRef(entry.Garden, run.opts.Gardens); err != nil {
				return fmt.Errorf("WXR item %s: %w", rawID, err)
			}
		}
	}
	return nil
}
