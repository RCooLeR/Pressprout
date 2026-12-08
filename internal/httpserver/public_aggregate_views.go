package httpserver

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const publicAggregatePageDeadline = 3 * time.Second

type publicAggregateFencer interface {
	RecheckPublicAggregates(context.Context, *storage.PublicAggregatePage) error
}
type aggregatePresentationKey struct {
	block   string
	version int
	record  uuid.UUID
}

// All callbacks share one page deadline; repeated exact targets reuse one
// closed view. SQL preparation and response fencing are separate host phases.
func presentPublicAggregates(ctx context.Context, page storage.PublicPage, legacy []content.Block) ([]content.Block, error) {
	ctx, cancel := context.WithTimeout(ctx, publicAggregatePageDeadline)
	defer cancel()
	prepared := page.PublicAggregates
	legacyByID := map[string]content.Block{}
	for _, block := range legacy {
		legacyByID[block.ID] = block
	}
	results := map[aggregatePresentationKey]*content.PublicAggregatePresentation{}
	var presentationErr error
	envelopes := map[uuid.UUID]content.ModuleBlock{}
	blocks := content.PublicBlocksWithModules(page.Body, func(block content.ModuleBlock) bool {
		accepted := prepared.Recognizes(block) || legacyByID[block.ID.String()].Type == block.Type
		if accepted {
			envelopes[block.ID] = block
		}
		return accepted
	})
	visible := blocks[:0]
	for _, block := range blocks {
		moduleID, parseErr := uuid.Parse(block.ID)
		if parseErr != nil {
			visible = append(visible, block)
			continue
		}
		// Recognize from the declaration, including an invalid target or non-leaf
		// occurrence. No attributes enter the reader's presentation or DTO.
		module := envelopes[moduleID]
		if !prepared.Recognizes(module) {
			if prior, ok := legacyByID[block.ID]; ok {
				block = prior
			}
			visible = append(visible, block)
			continue
		}
		fallback := &content.PublicAggregatePresentation{BlockType: block.Type, Status: "unavailable"}
		binding, input, available := prepared.Input(moduleID)
		if available {
			key := aggregatePresentationKey{block: binding.Spec.ID, version: binding.Spec.Version, record: input.RecordID}
			if previous, exists := results[key]; exists {
				fallback = previous
			} else {
				view, err := prepared.Present(ctx, moduleID)
				if err == nil {
					record := input.RecordID
					fallback = &content.PublicAggregatePresentation{BlockType: block.Type, Status: "available", RecordID: &record, View: &view}
				}
				if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					presentationErr = err
				}
				results[key] = fallback
			}
		}
		block.Text, block.URL = "", ""
		block.PublicAggregate = fallback
		visible = append(visible, block)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return visible, presentationErr
}

func recheckPublicAggregateResponse(ctx context.Context, reader any, page *storage.PublicAggregatePage) error {
	if page == nil {
		return nil
	}
	fencer, ok := reader.(publicAggregateFencer)
	if !ok {
		return errors.New("public aggregate response requires a native freshness fence")
	}
	return fencer.RecheckPublicAggregates(ctx, page)
}
