package modules

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/blockrender"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

type publicBlockStore interface {
	PublicModuleBlocks(context.Context, uuid.UUID, uuid.UUID, string, []string, []uuid.UUID) (map[string]storage.ModulePackage, map[uuid.UUID]storage.ModuleBlockTarget, error)
}

type pendingBlock struct {
	block  content.ModuleBlock
	owner  string
	spec   extension.BlockSpec
	target uuid.UUID
}

// NewBlockPresenter binds the compiled packages to a public site and host.
// All occurrences on the page share one read of activation and target state.
// Unknown versions stay in the revision but never enter the theme's model.
func NewBlockPresenter(registry *extension.Registry, store publicBlockStore, site, host uuid.UUID) rendering.ModuleBlocks {
	packages := make(map[string]extension.ModulePackage)
	for _, pkg := range registry.Packages() {
		packages[pkg.ID] = pkg
	}
	return func(ctx context.Context, locale string, body json.RawMessage, allowDynamic bool) ([]content.Block, bool, error) {
		var pending []pendingBlock
		var owners []string
		var targets []uuid.UUID
		omitted := 0
		blocks := content.PublicBlocksWithModules(body, func(b content.ModuleBlock) bool {
			owner, spec, known := registry.Block(b.Type, b.Version)
			if known && spec.PublicAggregate != nil {
				return false
			} // Prepared only by the anonymous native page snapshot.
			if !known || !b.Leaf || len(b.Attributes) > extension.MaxBlockAttributesBytes {
				omitted++
				return false
			}
			p := pendingBlock{block: b, owner: owner, spec: spec}
			if spec.TargetType != "" {
				var ref struct {
					ID uuid.UUID `json:"content_id"`
				}
				if jsonv2.Unmarshal(b.Attributes, &ref) != nil || ref.ID == uuid.Nil {
					omitted++
					return false
				}
				p.target = ref.ID
				targets = append(targets, ref.ID)
			}
			owners = append(owners, owner)
			pending = append(pending, p)
			return true
		})
		if len(pending) == 0 {
			diagnostics.FromContext(ctx).OmittedModuleBlocks(omitted)
			return blocks, false, nil
		}
		if !allowDynamic {
			// Package state and target visibility can change independently of
			// the source article's cache key, including while it is disabled.
			return nil, true, nil
		}
		enabled, publicTargets, err := store.PublicModuleBlocks(ctx, site, host, locale, owners, targets)
		if err != nil {
			return nil, true, err
		}
		visible := blocks[:0]
		capture := diagnostics.FromContext(ctx)
		renderCtx := ctx
		if capture != nil {
			renderCtx = blockrender.WithTiming(ctx, func() blockrender.Timing { return capture.BlockRenderTiming() })
		}
		for _, b := range blocks {
			// Core presentation types have no namespace. Reserve the UUID
			// comparison for module blocks, especially in mostly native pages.
			if len(pending) == 0 || b.Type != pending[0].block.Type || b.ID != pending[0].block.ID.String() {
				visible = append(visible, b)
				continue
			}
			p := pending[0]
			pending = pending[1:]
			if enabled[p.owner] != packages[p.owner] {
				omitted++
				continue
			}
			input := extension.BlockInput{ID: p.block.ID, Locale: locale, Attributes: p.block.Attributes}
			target := publicTargets[p.target]
			if p.spec.TargetType != "" {
				if target.TypeKey != p.spec.TargetType {
					omitted++
					continue
				}
				input.Target = &extension.BlockTarget{ID: p.target, Title: target.Title}
			}
			output, err := registry.RenderBlock(renderCtx, p.block.Type, p.block.Version, input)
			if err != nil {
				if ctx.Err() != nil {
					return nil, true, ctx.Err()
				}
				omitted++
				continue
			}
			b.Text = output.Text
			if output.Link {
				b.URL = target.Path
			}
			visible = append(visible, b)
		}
		capture.OmittedModuleBlocks(omitted)
		return visible, true, nil
	}
}
