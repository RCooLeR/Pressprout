package extension

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/blockrender"
)

const (
	MaxBlockAttributesBytes = 16 << 10
	MaxBlockTextBytes       = 4 << 10
)

var (
	ErrUnknownBlock      = errors.New("unknown module block version")
	ErrInvalidBlockInput = errors.New("invalid module block input")
	ErrBlockRenderFailed = errors.New("module block renderer failed")
)

// BlockSpec describes one version of a native module block. The ID shares the
// first namespace segment of its owning package. A nonempty TargetType requires
// the host to provide an authorized public target.
type BlockSpec struct {
	ID              string                 `json:"id"`
	Version         int                    `json:"version"`
	TargetType      string                 `json:"target_type,omitempty"`
	PublicAggregate *PublicAggregateTarget `json:"public_aggregate,omitempty"`
}

// BlockInput contains the prepared block and, when declared, its authorized
// target. The registry supplies Version from the selected declaration.
type BlockInput struct {
	ID         uuid.UUID
	Version    int
	Locale     string
	Attributes json.RawMessage
	Target     *BlockTarget
}

// BlockTarget identifies a public target already authorized by the host.
type BlockTarget struct {
	ID    uuid.UUID
	Title string
}

// BlockOutput contains text to be escaped by the host. Link requests a link
// to the authorized target, using the URL resolved by the host.
type BlockOutput struct {
	Text string
	Link bool
}

// BlockRenderer renders the declared version using only prepared values.
// The renderer must honor context cancellation.
type BlockRenderer func(context.Context, BlockInput) (BlockOutput, error)

type blockBinding struct {
	owner    string
	versions map[int]BlockSpec
	run      BlockRenderer
	present  PublicAggregatePresenter
}

type blockVersion struct {
	id      string
	version int
}

func validateBlocks(m Manifest, renderers map[string]BlockRenderer, presenters map[string]PublicAggregatePresenter, capabilities, seenHooks map[string]bool) error {
	if len(m.Blocks) > 32 {
		return errors.New("blocks allow up to 32 version declarations")
	}
	namespace, _, _ := strings.Cut(m.ID, ".")
	renderIDs, presentIDs := map[string]bool{}, map[string]bool{}
	versions := make(map[blockVersion]bool)
	for _, spec := range m.Blocks {
		key := blockVersion{spec.ID, spec.Version}
		if spec.ID == "wordpress.source" || !strings.HasPrefix(spec.ID, namespace+".") || !namePattern.MatchString(spec.ID) || len(spec.ID) > 64 || spec.Version < 1 || spec.Version > math.MaxInt32 || seenHooks[spec.ID] || versions[key] {
			return fmt.Errorf("invalid or duplicate block %q version %d", spec.ID, spec.Version)
		}
		if spec.TargetType != "" && !typePattern.MatchString(spec.TargetType) {
			return fmt.Errorf("invalid target type for block %q", spec.ID)
		}
		if spec.TargetType != "" && !capabilities[ContentReadPublished] {
			return fmt.Errorf("block %q requires the %s capability", spec.ID, ContentReadPublished)
		}
		if err := validatePublicAggregateTarget(m, spec, capabilities); err != nil {
			return err
		}
		if spec.PublicAggregate != nil {
			if presenters[spec.ID] == nil {
				return fmt.Errorf("public aggregate block %q lacks a presenter", spec.ID)
			}
			presentIDs[spec.ID] = true
		} else {
			if renderers[spec.ID] == nil {
				return fmt.Errorf("block %q lacks a renderer", spec.ID)
			}
			renderIDs[spec.ID] = true
		}
		versions[key] = true
	}
	if len(renderers) != len(renderIDs) || len(presenters) != len(presentIDs) {
		return errors.New("blocks require exactly their declared renderers and presenters")
	}
	return nil
}

// Block returns the owner and the exact declared version of a block ID.
func (r *Registry) Block(id string, version int) (owner string, spec BlockSpec, ok bool) {
	binding := r.blocks[id]
	spec, ok = binding.versions[version]
	if !ok {
		return "", BlockSpec{}, false
	}
	return binding.owner, cloneBlock(spec), true
}

// RenderBlock invokes a registered renderer with host-authorized input.
func (r *Registry) RenderBlock(ctx context.Context, id string, version int, input BlockInput) (BlockOutput, error) {
	binding := r.blocks[id]
	spec, ok := binding.versions[version]
	if !ok || spec.PublicAggregate != nil {
		return BlockOutput{}, ErrUnknownBlock
	}
	target := input.Target
	if input.ID == uuid.Nil || (spec.TargetType != "") != (target != nil) ||
		len(input.Attributes) > MaxBlockAttributesBytes || len(input.Locale) > 64 || !utf8.ValidString(input.Locale) {
		return BlockOutput{}, ErrInvalidBlockInput
	}
	if target != nil {
		if target.ID == uuid.Nil || len(target.Title) > MaxBlockTextBytes || !utf8.ValidString(target.Title) {
			return BlockOutput{}, ErrInvalidBlockInput
		}
		targetCopy := *target
		input.Target = &targetCopy
	}
	if len(input.Attributes) == 0 {
		input.Attributes = json.RawMessage(`{}`)
	} else {
		raw := bytes.TrimSpace(input.Attributes)
		if len(raw) == 0 || raw[0] != '{' || !utf8.Valid(raw) || !json.Valid(raw) {
			return BlockOutput{}, ErrInvalidBlockInput
		}
		input.Attributes = bytes.Clone(raw)
	}
	input.Version = spec.Version
	timing := blockrender.FromContext(ctx)
	output, err := runBoundedHook(ctx, r.slots, ErrBlockRenderFailed, func(ctx context.Context) (BlockOutput, error) {
		if timing != nil && !timing.Start(binding.owner, spec.ID, spec.Version) {
			return BlockOutput{}, ctx.Err()
		}
		output, err := binding.run(ctx, input)
		if err != nil || !validBlockText(output.Text) || output.Link && target == nil {
			return BlockOutput{}, ErrBlockRenderFailed
		}
		return output, nil
	})
	if timing != nil {
		timing.Finish(err != nil)
	}
	return output, err
}

func validBlockText(text string) bool {
	return len(text) <= MaxBlockTextBytes && utf8.ValidString(text) && strings.TrimSpace(text) != "" &&
		!strings.ContainsFunc(text, unicode.IsControl)
}
