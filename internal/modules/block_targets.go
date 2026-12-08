package modules

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

// BlockTargetSummary is an editorial selection label, never a private snapshot,
// price quote or guarantee that the offer will remain available.
type BlockTargetSummary struct {
	RecordID uuid.UUID `json:"record_id"`
	Label    string    `json:"label"`
}
type BlockTargetPage struct {
	Items      []BlockTargetSummary `json:"items"`
	NextCursor string               `json:"next_cursor,omitempty"`
}

func (s *Service) BlockTargetAggregate(block string) (string, bool) {
	binding, ok := s.registry.PublicAggregateBlock(block, 1)
	if !ok {
		return "", false
	}
	return binding.Spec.PublicAggregate.Aggregate, true
}

// BlockTargets retains the unrestricted operator policy of ListAggregates.
// Callers additionally authorize the saved article and supply its native locale.
// Cursors have the existing session/site/actor/module/aggregate scope; callers
// must reauthorize the article on every page, including selected-ID lookups.
func (s *Service) BlockTargets(ctx context.Context, authority storage.ModuleManagementAuthority, block, locale, cursor string, selected uuid.UUID) (BlockTargetPage, error) {
	result := BlockTargetPage{Items: []BlockTargetSummary{}}
	aggregate, ok := s.BlockTargetAggregate(block)
	if !ok {
		return result, storage.ErrNotFound
	}
	if authority.ExpectedGeneration < 1 || authority.ExpectedSiteID != authority.SiteID || authority.ExpectedActorID != authority.ActorID {
		return result, storage.ErrConflict
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var items []AggregateListItem
	if selected != uuid.Nil {
		if cursor != "" {
			return result, storage.ErrInvalid
		}
		record, err := s.ReadAggregate(ctx, authority, aggregate, selected)
		if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrAggregatePurged) {
			return result, nil
		}
		if err != nil {
			return result, err
		}
		items = []AggregateListItem{{RecordID: selected, PublicData: record.PublicData}}
	} else {
		page, err := s.ListAggregates(ctx, authority, aggregate, cursor, 10)
		if err != nil {
			return result, err
		}
		items, result.NextCursor = page.Items, page.NextCursor
	}
	for _, item := range items {
		view, err := s.registry.PresentPublicAggregate(ctx, block, 1, extension.PublicAggregateInput{RecordID: item.RecordID, Locale: locale, PublicData: item.PublicData})
		if ctx.Err() != nil {
			return BlockTargetPage{}, ctx.Err()
		}
		if err != nil {
			continue
		}
		label := view.Text
		for _, row := range view.Rows {
			if row.Text != "" {
				label = row.Text
				break
			}
		}
		runes := []rune(label)
		if len(runes) > 256 {
			label = string(runes[:256])
		}
		result.Items = append(result.Items, BlockTargetSummary{RecordID: item.RecordID, Label: label})
	}
	// Recheck the live session/grant and exact package/generation after callbacks.
	// No callback runs while SQL rows or a transaction remain open.
	if _, err := s.ListAggregates(ctx, authority, aggregate, "", 1); err != nil {
		return BlockTargetPage{}, err
	}
	return result, nil
}
