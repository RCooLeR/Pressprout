package storage

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"maps"
	"slices"

	"github.com/google/uuid"
)

// MaxWordPressImportGroupItems matches the bounded WXR item count.
const MaxWordPressImportGroupItems = 100_000

type wordPressGroupMember struct {
	input WordPressImportInput
	id    uuid.UUID
}

// ImportWordPressGroup imports a connected set of posts atomically. Explicit
// targets inside the group become valid only after all member drafts exist.
// Results follow input order regardless of the order used to acquire locks.
func (s *Store) ImportWordPressGroup(ctx context.Context, inputs []WordPressImportInput) ([]WordPressImportResult, error) {
	return s.importWordPressGroup(ctx, inputs, nil)
}

// ImportWordPressGroupFrom prelocks an atomic import from lightweight headers.
// Each header leaves Draft.Body and Draft.Values empty. The loader receives the
// original input index and supplies one draft after the locks are held. It
// must be side-effect free and repeatable because a transaction can retry.
func (s *Store) ImportWordPressGroupFrom(ctx context.Context, manifest []WordPressImportInput, load func(int) (WordPressImportInput, error)) ([]WordPressImportResult, error) {
	if load == nil {
		return nil, ErrInvalid
	}
	return s.importWordPressGroup(ctx, manifest, load)
}

func (s *Store) importWordPressGroup(ctx context.Context, inputs []WordPressImportInput, load func(int) (WordPressImportInput, error)) ([]WordPressImportResult, error) {
	if len(inputs) == 0 || len(inputs) > MaxWordPressImportGroupItems {
		return nil, ErrInvalid
	}
	site := inputs[0].Draft.SiteID
	members := make([]wordPressGroupMember, len(inputs))
	memberTypes := make(map[uuid.UUID]uuid.UUID, len(inputs))
	typeIDs := make(map[uuid.UUID]bool)
	for i, input := range inputs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if load != nil && (len(input.Draft.Body) != 0 || len(input.Draft.Values) != 0) {
			return nil, ErrInvalid
		}
		input, err := normalizeWordPressImport(input)
		if err != nil {
			return nil, err
		}
		id := WordPressContentID(site, input.SourceKey, input.ExternalID)
		if input.Draft.SiteID != site || memberTypes[id] != uuid.Nil {
			return nil, ErrInvalid
		}
		memberTypes[id] = input.Draft.TypeID
		typeIDs[input.Draft.TypeID] = true
		members[i] = wordPressGroupMember{input, id}
	}
	external, internal, err := splitWordPressGroupTargets(members, memberTypes)
	if err != nil {
		return nil, err
	}
	types := slices.SortedFunc(maps.Keys(typeIDs), func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	order := make([]int, len(inputs))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(i, j int) int {
		a, b := members[i].input, members[j].input
		if key := cmp.Compare(a.SourceKey, b.SourceKey); key != 0 {
			return key
		}
		return cmp.Compare(a.ExternalID, b.ExternalID)
	})

	var results []WordPressImportResult
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		for _, typeID := range types {
			if err := s.lockActiveDraftType(ctx, tx, site, typeID); err != nil {
				return err
			}
		}
		targets := maps.Clone(external)
		for _, index := range order {
			member := members[index]
			existing, err := s.lockWordPressCheckpoint(ctx, tx, member.input)
			if err != nil {
				return err
			}
			if existing != uuid.Nil {
				if existing != member.id {
					return ErrImportEdited
				}
				// An existing member is already proven by its checkpoint.
				// Its ordinary import checks the exact draft/type and trash state.
				targets[existing] = WordPressPostTarget{ContentID: existing}
			}
		}
		if err := s.verifyWordPressPostTargets(ctx, tx, site, sortWordPressTargets(targets), true); err != nil {
			return err
		}
		results = make([]WordPressImportResult, len(inputs))
		for _, index := range order {
			member := members[index]
			input := member.input
			if load != nil {
				var err error
				input, err = loadWordPressGroupDraft(ctx, member.input, load, index)
				if err != nil {
					return err
				}
			}
			input.PostTargets, input.PublishPath = nil, ""
			body, err := s.prepareRevisionBody(input.Draft.Body)
			if err != nil {
				return err
			}
			result, err := s.importWordPressItem(ctx, tx, input, body)
			if err != nil {
				return err
			}
			if result.ContentID != member.id {
				return ErrImportEdited
			}
			results[index] = result
		}
		if err := s.verifyWordPressPostTargets(ctx, tx, site, internal, false); err != nil {
			return err
		}
		for _, index := range order {
			input := members[index].input
			if input.PublishPath == "" {
				continue
			}
			result := &results[index]
			result.PreviousPublic = false
			if err := s.publishImportedDraft(ctx, tx, input, result); err != nil {
				return err
			}
			if result.Published {
				if err := s.updateWordPressCheckpoint(ctx, tx, input, *result); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return results, nil
}

func loadWordPressGroupDraft(ctx context.Context, header WordPressImportInput, load func(int) (WordPressImportInput, error), index int) (WordPressImportInput, error) {
	if err := ctx.Err(); err != nil {
		return WordPressImportInput{}, err
	}
	input, err := load(index)
	if err != nil {
		return WordPressImportInput{}, err
	}
	input, err = normalizeWordPressImport(input)
	if err != nil {
		return WordPressImportInput{}, err
	}
	if !matchesWordPressGroupHeader(header, input) {
		return WordPressImportInput{}, ErrInvalid
	}
	return input, nil
}

func matchesWordPressGroupHeader(header, input WordPressImportInput) bool {
	a, b := header.Draft, input.Draft
	return header.SourceKey == input.SourceKey && header.ExternalID == input.ExternalID && header.GroupKey == input.GroupKey &&
		header.Fingerprint == input.Fingerprint && header.HostID == input.HostID && header.PublishPath == input.PublishPath &&
		header.SEOProvider == input.SEOProvider && header.FeaturedImages == input.FeaturedImages &&
		sameWordPressSEOFocus(header.SEOFocus, input.SEOFocus) &&
		header.ConvertLists == input.ConvertLists && header.ListsIncomplete == input.ListsIncomplete &&
		header.Attribution == input.Attribution &&
		a.SiteID == b.SiteID && a.GardenID == b.GardenID && a.TypeID == b.TypeID && a.ContentID == b.ContentID && a.TranslationGroupID == b.TranslationGroupID &&
		a.OwnerID == b.OwnerID && a.EditorID == b.EditorID && a.Locale == b.Locale &&
		a.Title == b.Title && a.Slug == b.Slug && a.LayoutKey == b.LayoutKey &&
		(header.TermTargets == nil) == (input.TermTargets == nil) &&
		slices.Equal(header.TermTargets, input.TermTargets) && slices.Equal(header.PostTargets, input.PostTargets)
}

func sameWordPressSEOFocus(a, b *SEOFocusGroups) bool {
	if a == nil || b == nil {
		return a == b
	}
	return equalSEOFocusGroups(*a, *b)
}

func splitWordPressGroupTargets(members []wordPressGroupMember, types map[uuid.UUID]uuid.UUID) (map[uuid.UUID]WordPressPostTarget, []WordPressPostTarget, error) {
	external := make(map[uuid.UUID]WordPressPostTarget)
	internal := make(map[uuid.UUID]WordPressPostTarget)
	for _, member := range members {
		for _, target := range member.input.PostTargets {
			if inGroup := types[target.ContentID]; inGroup != uuid.Nil {
				if inGroup != target.TypeID {
					return nil, nil, ErrNotFound
				}
				internal[target.ContentID] = target
			} else {
				if prior, exists := external[target.ContentID]; exists && prior.TypeID != target.TypeID {
					return nil, nil, ErrInvalid
				}
				external[target.ContentID] = target
			}
		}
	}
	return external, sortWordPressTargets(internal), nil
}
