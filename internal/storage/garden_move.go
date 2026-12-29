package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/address"
)

// MaxGardenMoveGroups bounds one atomic move request. Large moves are split into
// batches by the caller so each group moves completely or not at all.
const MaxGardenMoveGroups = 200

// GardenMoveInput describes a preview or execution of moving translation groups
// (or a whole page-tree branch) into TargetGardenID.
type GardenMoveInput struct {
	SiteID              uuid.UUID
	ActorID             uuid.UUID
	TargetGardenID      uuid.UUID
	GroupIDs            []uuid.UUID
	BranchRootGroupID   uuid.UUID
	TargetParentGroupID *uuid.UUID
	PathOverrides       map[uuid.UUID]string
	// RemovePathPrefix leaves this start of an address out in the target garden,
	// so that /products/pump becomes /pump in a garden that will answer at
	// /products. A page at the prefix itself, and one outside it, keep their paths.
	RemovePathPrefix    string
	ExpectedTreeVersion *int64
	ExpectedVersions    map[uuid.UUID]int64
	Origin              *url.URL
	// Access, when non-nil, enforces per-language edit/create rights and
	// Owner Decision Q1: moving any published article requires publish rights
	// on both the source and target gardens.
	Access *Access
}

// GardenMoveBlocker describes a single reason a move cannot proceed.
type GardenMoveBlocker struct {
	Code         string    `json:"code"`
	Message      string    `json:"message"`
	GroupID      uuid.UUID `json:"translation_group_id,omitzero"`
	ContentID    uuid.UUID `json:"content_id,omitzero"`
	Locale       string    `json:"locale,omitempty"`
	ProposedPath string    `json:"proposed_path,omitempty"`
}

// GardenMoveItemPreview describes what moving one localized article will do.
type GardenMoveItemPreview struct {
	GroupID          uuid.UUID `json:"translation_group_id"`
	ContentID        uuid.UUID `json:"content_id"`
	TypeID           uuid.UUID `json:"type_id"`
	SourceGardenID   uuid.UUID `json:"source_garden_id"`
	Locale           string    `json:"locale"`
	Title            string    `json:"title"`
	Version          int64     `json:"version"`
	Trashed          bool      `json:"trashed,omitempty"`
	Published        bool      `json:"published"`
	CurrentPath      string    `json:"current_path,omitempty"`
	CurrentPublicURL string    `json:"current_public_url,omitempty"`
	TargetPath       string    `json:"target_path,omitempty"`
	TargetPublicURL  string    `json:"target_public_url,omitempty"`
	HasSchedule      bool      `json:"has_schedule,omitempty"`
	HasPassword      bool      `json:"has_password,omitempty"`
	PathConflict     bool      `json:"path_conflict,omitempty"`
}

// GardenMovePreview summarizes the planned changes and any blockers before execution.
type GardenMovePreview struct {
	TargetGardenID   uuid.UUID               `json:"target_garden_id"`
	CanMove          bool                    `json:"can_move"`
	TreeVersion      int64                   `json:"tree_version"`
	MovedGroups      int                     `json:"moved_groups"`
	PublishedCount   int                     `json:"published_count"`
	DetachedFromTree int                     `json:"detached_from_tree"`
	AttachedToTree   int                     `json:"attached_to_tree"`
	Blockers         []GardenMoveBlocker     `json:"blockers"`
	Items            []GardenMoveItemPreview `json:"items"`
}

// GardenMoveItemResult reports the post-move state of one article.
type GardenMoveItemResult struct {
	GroupID   uuid.UUID `json:"translation_group_id"`
	ContentID uuid.UUID `json:"content_id"`
	Locale    string    `json:"locale"`
	Version   int64     `json:"version"`
	Path      string    `json:"path,omitempty"`
	Published bool      `json:"published"`
}

// GardenMoveResult summarizes one completed move batch.
type GardenMoveResult struct {
	TargetGardenID   uuid.UUID              `json:"target_garden_id"`
	MovedGroups      int                    `json:"moved_groups"`
	MovedItems       int                    `json:"moved_items"`
	RepublishedItems int                    `json:"republished_items"`
	UpdatedSchedules int                    `json:"updated_schedules"`
	UpdatedPasswords int                    `json:"updated_passwords"`
	TreeVersion      int64                  `json:"tree_version"`
	Items            []GardenMoveItemResult `json:"items"`
}

// GardenMoveBlockedError wraps a failed move execution with its live preview blockers.
type GardenMoveBlockedError struct {
	Preview GardenMovePreview
	Cause   error
}

func (e *GardenMoveBlockedError) Error() string {
	if len(e.Preview.Blockers) > 0 {
		return e.Preview.Blockers[0].Message
	}
	if e.Cause != nil {
		return e.Cause.Error()
	}
	return "content cannot be moved to the target garden"
}

func (e *GardenMoveBlockedError) Unwrap() error {
	if e.Cause != nil {
		return e.Cause
	}
	return ErrConflict
}

type moveBranchNode struct {
	groupID       uuid.UUID
	parentGroupID uuid.UUID // uuid.Nil for the branch root itself
	sourceGarden  uuid.UUID
	ordinal       int
	relDepth      int
	origAncestry  string
	origParent    uuid.UUID
}

type moveItemRecord struct {
	groupID             uuid.UUID
	contentID           uuid.UUID
	typeID              uuid.UUID
	ownerID             uuid.UUID
	sourceGardenID      uuid.UUID
	locale              string
	title               string
	version             int64
	draftRevision       int64
	trashed             bool
	originalPublishedAt sql.NullTime
	published           bool
	pubRevision         int64
	pubPath             string
	pubVisibility       string
	pubAt               time.Time
	targetPath          string
	hasSchedule         bool
	hasPassword         bool
}

type movePlan struct {
	preview        GardenMovePreview
	targetGarden   Garden
	targetLayout   LanguageLayout
	targetPolicy   address.Policy
	groupIDs       []uuid.UUID
	branchNodes    []moveBranchNode
	placedGroups   map[uuid.UUID]pageTreeRow
	items          []moveItemRecord
	sourceLayouts  map[uuid.UUID]LanguageLayout
	sourcePolicies map[uuid.UUID]address.Policy
	touchesTree    bool
}

// PreviewGardenMove evaluates moving the chosen translation groups or page-tree
// branch to TargetGardenID without modifying data.
func (s *Store) PreviewGardenMove(ctx context.Context, in GardenMoveInput) (GardenMovePreview, error) {
	if in.SiteID == uuid.Nil || in.TargetGardenID == uuid.Nil {
		return GardenMovePreview{}, ErrInvalid
	}
	if in.BranchRootGroupID == uuid.Nil && len(in.GroupIDs) == 0 {
		return GardenMovePreview{}, ErrInvalid
	}
	if in.BranchRootGroupID != uuid.Nil && len(in.GroupIDs) > 0 {
		return GardenMovePreview{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return GardenMovePreview{}, err
	}
	defer tx.Rollback()
	plan, err := s.buildGardenMovePlan(ctx, tx, in, false)
	if err != nil {
		return GardenMovePreview{}, err
	}
	if err := tx.Commit(); err != nil {
		return GardenMovePreview{}, err
	}
	return plan.preview, nil
}

// MoveContentToGarden atomically moves all languages of the chosen translation
// groups (or page-tree branch) into TargetGardenID, republishing live items
// with their existing revisions and original dates without notifications,
// leaving 308 redirects on the source garden, and updating schedules, passwords,
// and page-tree placements.
func (s *Store) MoveContentToGarden(ctx context.Context, in GardenMoveInput) (GardenMoveResult, error) {
	if in.SiteID == uuid.Nil || in.ActorID == uuid.Nil || in.TargetGardenID == uuid.Nil {
		return GardenMoveResult{}, ErrInvalid
	}
	if in.BranchRootGroupID == uuid.Nil && len(in.GroupIDs) == 0 {
		return GardenMoveResult{}, ErrInvalid
	}
	if in.BranchRootGroupID != uuid.Nil && len(in.GroupIDs) > 0 {
		return GardenMoveResult{}, ErrInvalid
	}
	var result GardenMoveResult
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		result = GardenMoveResult{TargetGardenID: in.TargetGardenID, Items: []GardenMoveItemResult{}}
		plan, err := s.buildGardenMovePlan(ctx, tx, in, true)
		if err != nil {
			return err
		}
		if !plan.preview.CanMove {
			cause := ErrConflict
			for _, b := range plan.preview.Blockers {
				if b.Code == "permission_denied" {
					cause = ErrForbidden
					break
				}
				if b.Code == "section_root" {
					cause = ErrSiteSectionRoot
					break
				}
			}
			return &GardenMoveBlockedError{Preview: plan.preview, Cause: cause}
		}

		// 1. Detach moving groups from page_tree BEFORE updating translation_groups.garden_id,
		// because page_tree's composite FK intentionally has no ON UPDATE CASCADE.
		if in.BranchRootGroupID != uuid.Nil && len(plan.branchNodes) > 0 {
			rootNode := plan.branchNodes[0]
			if err := s.shiftSiblings(ctx, tx, in.SiteID, rootNode.sourceGarden, rootNode.origParent, rootNode.groupID, rootNode.ordinal+1, -1); err != nil {
				return err
			}
			// Delete descendants before parents to satisfy any self-referencing ordering.
			for i := len(plan.branchNodes) - 1; i >= 0; i-- {
				if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM page_tree WHERE site_id=? AND translation_group_id=?`),
					s.id(in.SiteID), s.id(plan.branchNodes[i].groupID)); err != nil {
					return err
				}
			}
		} else {
			for _, gid := range plan.groupIDs {
				if _, placed := plan.placedGroups[gid]; placed {
					if _, err := s.detachPageTreeNode(ctx, tx, in.SiteID, gid); err != nil {
						return err
					}
				}
			}
		}

		// 2. Update translation_groups.garden_id -> ON UPDATE CASCADE moves every content_items row in the group!
		for _, gid := range plan.groupIDs {
			if _, err := tx.ExecContext(ctx, s.bind(`UPDATE translation_groups SET garden_id=? WHERE site_id=? AND translation_group_id=?`),
				s.id(in.TargetGardenID), s.id(in.SiteID), s.id(gid)); err != nil {
				return err
			}
		}

		// 3. Republish live items in the target garden (preserving revision & original date,
		// suppressing notifications, leaving 308 redirects on the source garden) and update
		// schedules, passwords, and posts-page pointers.
		now := s.now().UTC().Truncate(time.Microsecond)
		for _, item := range plan.items {
			// Keep section_public_approvals aligned with the moved content_items row.
			if _, err := tx.ExecContext(ctx, s.bind(`UPDATE section_public_approvals SET garden_id=? WHERE site_id=? AND content_id=?`),
				s.id(in.TargetGardenID), s.id(in.SiteID), s.id(item.contentID)); err != nil {
				return err
			}
			// Keep attached download packages aligned with the moved article's garden.
			if _, err := tx.ExecContext(ctx, s.bind(`UPDATE download_packages SET garden_id=? WHERE site_id=? AND content_id=?`),
				s.id(in.TargetGardenID), s.id(in.SiteID), s.id(item.contentID)); err != nil {
				return err
			}
			// Taxonomies are per-garden; drop source-garden term assignments so
			// subsequent draft saves in the destination garden remain valid.
			if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM term_assignments WHERE site_id=? AND content_id=?`),
				s.id(in.SiteID), s.id(item.contentID)); err != nil {
				return err
			}
			// Clear posts-page and static homepage assignments if the moved page
			// was configured in the source garden's reading settings.
			if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM reading_posts_pages WHERE site_id=? AND host_id=? AND content_id=?`),
				s.id(in.SiteID), s.id(item.sourceGardenID), s.id(item.contentID)); err != nil {
				return err
			}
			if err := s.clearMovedReadingHomepageTx(ctx, tx, in.SiteID, item.sourceGardenID, item.contentID); err != nil {
				return err
			}

			var newVersion int64
			var finalPath string
			if item.published {
				change := PublicationChange{
					SiteID:          in.SiteID,
					ContentID:       item.contentID,
					ActorID:         in.ActorID,
					ExpectedVersion: item.version,
				}
				t, err := s.lockPublication(ctx, tx, change)
				if err != nil {
					return err
				}
				t.suppressNotifications = true
				origAt := item.pubAt
				if item.originalPublishedAt.Valid {
					origAt = item.originalPublishedAt.Time.UTC()
				}
				t.originalPublishedAt = sql.NullTime{Time: origAt, Valid: true}

				pubIn := PublishInput{
					PublicationChange: change,
					HostID:            in.TargetGardenID,
					Revision:          item.pubRevision,
					Path:              item.targetPath,
					Visibility:        item.pubVisibility,
				}
				var published PublishedItem
				if err := s.publishLocked(ctx, tx, pubIn, item.targetPath, t, &published, nil); err != nil {
					return err
				}
				// Also advance source garden's feed checkpoint so its feeds drop the moved item.
				srcTransition := transition{
					PublicationChange: PublicationChange{SiteID: in.SiteID},
					gardenID:          item.sourceGardenID,
					locale:            item.locale,
					typeID:            item.typeID,
				}
				if err := s.advanceFeed(ctx, tx, srcTransition, now); err != nil {
					return err
				}
				// Update article password policy if one exists.
				if item.hasPassword {
					res, err := tx.ExecContext(ctx, s.bind(`UPDATE article_password_policies
						SET host_id=?,canonical_path=?,publication_generation=?
						WHERE site_id=? AND content_id=?`),
						s.id(in.TargetGardenID), item.targetPath, published.Generation, s.id(in.SiteID), s.id(item.contentID))
					if err != nil {
						return err
					}
					if n, _ := res.RowsAffected(); n > 0 {
						result.UpdatedPasswords += int(n)
					}
				}
				newVersion = item.version + 1
				finalPath = published.Path
				result.RepublishedItems++
			} else {
				// Bump concurrency_version on unpublished items so open editors notice the move.
				if _, err := tx.ExecContext(ctx, s.bind(`UPDATE content_items SET concurrency_version=concurrency_version+1 WHERE site_id=? AND content_id=?`),
					s.id(in.SiteID), s.id(item.contentID)); err != nil {
					return err
				}
				newVersion = item.version + 1
				if item.hasPassword {
					res, err := tx.ExecContext(ctx, s.bind(`UPDATE article_password_policies SET host_id=? WHERE site_id=? AND content_id=?`),
						s.id(in.TargetGardenID), s.id(in.SiteID), s.id(item.contentID))
					if err != nil {
						return err
					}
					if n, _ := res.RowsAffected(); n > 0 {
						result.UpdatedPasswords += int(n)
					}
				}
			}

			// Update pending publication schedules to target the new garden.
			if item.hasSchedule {
				updatedScheds, err := s.retargetPendingSchedulesTx(ctx, tx, in.SiteID, item.contentID, item.locale,
					plan.sourceLayouts[item.sourceGardenID], plan.targetLayout, in.TargetGardenID, in.PathOverrides[item.contentID], in.RemovePathPrefix)
				if err != nil {
					return err
				}
				result.UpdatedSchedules += updatedScheds
			}

			result.MovedItems++
			result.Items = append(result.Items, GardenMoveItemResult{
				GroupID:   item.groupID,
				ContentID: item.contentID,
				Locale:    item.locale,
				Version:   newVersion,
				Path:      finalPath,
				Published: item.published,
			})
		}

		// 4. Re-attach into the target garden's page tree if requested.
		if in.TargetParentGroupID != nil {
			targetParent := *in.TargetParentGroupID
			parentAncestry := "/"
			if targetParent != uuid.Nil {
				parentRow, ok, err := s.readPageTreeRow(ctx, tx, in.SiteID, targetParent)
				if err != nil {
					return err
				}
				if !ok || parentRow.garden != in.TargetGardenID {
					return ErrPageTreePlacement
				}
				parentAncestry = childAncestry(parentRow)
			}
			clause, pArgs := s.parentClause(targetParent)
			countArgs := append([]any{s.id(in.SiteID), s.id(in.TargetGardenID)}, pArgs...)
			var startOrdinal int
			if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM page_tree WHERE site_id=? AND garden_id=? AND `+clause), countArgs...).Scan(&startOrdinal); err != nil {
				return err
			}

			if in.BranchRootGroupID != uuid.Nil && len(plan.branchNodes) > 0 {
				ancestryByGroup := make(map[uuid.UUID]string, len(plan.branchNodes))
				for i, node := range plan.branchNodes {
					var parentID uuid.UUID
					var anc string
					var ord int
					if i == 0 {
						parentID = targetParent
						anc = parentAncestry
						ord = startOrdinal
					} else {
						parentID = node.parentGroupID
						anc = ancestryByGroup[node.parentGroupID] + node.parentGroupID.String() + "/"
						ord = node.ordinal
					}
					if len(anc) > 768 || pageTreeDepth(anc) >= s.Limits().MaxPageTreeDepth {
						return ErrPageTreePlacement
					}
					ancestryByGroup[node.groupID] = anc
					if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO page_tree(site_id,translation_group_id,parent_group_id,garden_id,ordinal,ancestry) VALUES (?,?,?,?,?,?)`),
						s.id(in.SiteID), s.id(node.groupID), s.nullableID(parentID), s.id(in.TargetGardenID), ord, anc); err != nil {
						return err
					}
				}
			} else {
				if len(parentAncestry) > 768 || pageTreeDepth(parentAncestry) >= s.Limits().MaxPageTreeDepth {
					return ErrPageTreePlacement
				}
				for i, gid := range plan.groupIDs {
					if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO page_tree(site_id,translation_group_id,parent_group_id,garden_id,ordinal,ancestry) VALUES (?,?,?,?,?,?)`),
						s.id(in.SiteID), s.id(gid), s.nullableID(targetParent), s.id(in.TargetGardenID), startOrdinal+i, parentAncestry); err != nil {
						return err
					}
				}
			}
		}

		if plan.touchesTree {
			treeVer, err := s.advancePageTree(ctx, tx, in.SiteID)
			if err != nil {
				return err
			}
			result.TreeVersion = treeVer
		} else {
			result.TreeVersion = plan.preview.TreeVersion
		}
		if err := s.advanceSettingsGeneration(ctx, tx, in.SiteID); err != nil {
			return err
		}
		result.MovedGroups = len(plan.groupIDs)
		return nil
	})
	if err != nil {
		return GardenMoveResult{}, err
	}
	return result, nil
}

func (s *Store) buildGardenMovePlan(ctx context.Context, tx *sql.Tx, in GardenMoveInput, forWrite bool) (movePlan, error) {
	plan := movePlan{
		preview: GardenMovePreview{
			TargetGardenID: in.TargetGardenID,
			Blockers:       []GardenMoveBlocker{},
			Items:          []GardenMoveItemPreview{},
		},
		placedGroups:   map[uuid.UUID]pageTreeRow{},
		sourceLayouts:  map[uuid.UUID]LanguageLayout{},
		sourcePolicies: map[uuid.UUID]address.Policy{},
	}

	// Load all gardens so we know target existence, allowed types, and main/sub status.
	gardens, err := s.listGardensTx(ctx, tx, in.SiteID, forWrite)
	if err != nil {
		return plan, err
	}
	var targetFound bool
	for _, g := range gardens {
		if g.GardenID == in.TargetGardenID {
			plan.targetGarden = g
			targetFound = true
			break
		}
	}
	if !targetFound {
		return plan, ErrNotFound
	}
	if plan.targetGarden.State == GardenStateSeparate {
		return plan, fmt.Errorf("%w: cannot move content to a separate host garden", ErrInvalid)
	}

	targetLayout, err := s.languageLayout(ctx, tx, in.SiteID, in.TargetGardenID)
	if err != nil {
		return plan, err
	}
	plan.targetLayout = targetLayout
	targetPolicy, err := s.addressPolicy(ctx, tx, in.SiteID, in.TargetGardenID)
	if err != nil {
		return plan, err
	}
	plan.targetPolicy = targetPolicy

	// Lock or read page tree version first if requested or branch mode.
	treeVersion, err := s.readPageTreeVersion(ctx, tx, in.SiteID)
	if err != nil {
		return plan, err
	}
	plan.preview.TreeVersion = treeVersion

	if in.BranchRootGroupID != uuid.Nil {
		plan.touchesTree = true
		if forWrite {
			exp := int64(-1)
			if in.ExpectedTreeVersion != nil {
				exp = *in.ExpectedTreeVersion
			}
			if err := s.lockPageTree(ctx, tx, in.SiteID, exp); err != nil {
				return plan, err
			}
		} else if in.ExpectedTreeVersion != nil && *in.ExpectedTreeVersion != treeVersion {
			return plan, ErrConflict
		}
		rootRow, ok, err := s.readPageTreeRow(ctx, tx, in.SiteID, in.BranchRootGroupID)
		if err != nil {
			return plan, err
		}
		if !ok {
			return plan, ErrNotFound
		}
		rootDepth := pageTreeDepth(rootRow.ancestry)
		plan.branchNodes = append(plan.branchNodes, moveBranchNode{
			groupID:      rootRow.group,
			sourceGarden: rootRow.garden,
			ordinal:      rootRow.ordinal,
			relDepth:     0,
			origAncestry: rootRow.ancestry,
			origParent:   rootRow.parent,
		})
		plan.placedGroups[rootRow.group] = rootRow
		plan.groupIDs = append(plan.groupIDs, rootRow.group)

		prefix := childAncestry(rootRow)
		descRows, err := tx.QueryContext(ctx, s.bind(`SELECT translation_group_id,parent_group_id,garden_id,ordinal,ancestry
			FROM page_tree WHERE site_id=? AND ancestry LIKE ? ORDER BY LENGTH(ancestry),ordinal,translation_group_id`),
			s.id(in.SiteID), prefix+"%")
		if err != nil {
			return plan, err
		}
		for descRows.Next() {
			var r pageTreeRow
			var parent uuid.NullUUID
			if err := descRows.Scan(&r.group, &parent, &r.garden, &r.ordinal, &r.ancestry); err != nil {
				descRows.Close()
				return plan, err
			}
			r.parent = parent.UUID
			plan.branchNodes = append(plan.branchNodes, moveBranchNode{
				groupID:       r.group,
				parentGroupID: r.parent,
				sourceGarden:  r.garden,
				ordinal:       r.ordinal,
				relDepth:      pageTreeDepth(r.ancestry) - rootDepth,
				origAncestry:  r.ancestry,
				origParent:    r.parent,
			})
			plan.placedGroups[r.group] = r
			plan.groupIDs = append(plan.groupIDs, r.group)
		}
		if err := descRows.Err(); err != nil {
			descRows.Close()
			return plan, err
		}
		if err := descRows.Close(); err != nil {
			return plan, err
		}
	} else {
		seen := map[uuid.UUID]bool{}
		for _, gid := range in.GroupIDs {
			if gid == uuid.Nil {
				return plan, ErrInvalid
			}
			if !seen[gid] {
				seen[gid] = true
				plan.groupIDs = append(plan.groupIDs, gid)
			}
		}
	}

	if len(plan.groupIDs) == 0 || len(plan.groupIDs) > MaxGardenMoveGroups {
		return plan, ErrInvalid
	}

	// For non-branch moves, check which groups are placed in page_tree.
	if in.BranchRootGroupID == uuid.Nil {
		for _, gid := range plan.groupIDs {
			if row, placed, err := s.readPageTreeRow(ctx, tx, in.SiteID, gid); err != nil {
				return plan, err
			} else if placed {
				plan.placedGroups[gid] = row
				plan.touchesTree = true
			}
		}
		if in.TargetParentGroupID != nil {
			plan.touchesTree = true
		}
		if plan.touchesTree {
			if forWrite {
				exp := int64(-1)
				if in.ExpectedTreeVersion != nil {
					exp = *in.ExpectedTreeVersion
				}
				if err := s.lockPageTree(ctx, tx, in.SiteID, exp); err != nil {
					return plan, err
				}
			} else if in.ExpectedTreeVersion != nil && *in.ExpectedTreeVersion != treeVersion {
				return plan, ErrConflict
			}
		}
	}

	plan.preview.DetachedFromTree = len(plan.placedGroups)
	if in.TargetParentGroupID != nil {
		plan.preview.AttachedToTree = len(plan.groupIDs)
	}

	// Verify target parent placement and depth/capacity limits if attaching to target tree.
	if in.TargetParentGroupID != nil {
		if in.Access != nil && !in.Access.Place(CapContent, PlaceIn(in.TargetGardenID)) {
			plan.preview.Blockers = append(plan.preview.Blockers, GardenMoveBlocker{
				Code:    "permission_denied",
				Message: "Placing pages in the target garden's page tree requires all-language content access in the target garden.",
			})
		}
		targetParent := *in.TargetParentGroupID
		parentDepth := -1
		if targetParent != uuid.Nil {
			parentRow, ok, err := s.readPageTreeRow(ctx, tx, in.SiteID, targetParent)
			if err != nil {
				return plan, err
			}
			if !ok || parentRow.garden != in.TargetGardenID {
				plan.preview.Blockers = append(plan.preview.Blockers, GardenMoveBlocker{
					Code:    "target_parent_invalid",
					Message: "Selected target parent page is not in the target garden's page tree.",
				})
			} else {
				parentDepth = pageTreeDepth(parentRow.ancestry)
			}
		}
		maxRelDepth := 0
		for _, bn := range plan.branchNodes {
			if bn.relDepth > maxRelDepth {
				maxRelDepth = bn.relDepth
			}
		}
		limits := s.Limits()
		if parentDepth+1+maxRelDepth >= limits.MaxPageTreeDepth {
			plan.preview.Blockers = append(plan.preview.Blockers, GardenMoveBlocker{
				Code:    "tree_depth",
				Message: fmt.Sprintf("Moving this branch here would exceed the maximum page tree depth of %d levels.", limits.MaxPageTreeDepth),
			})
		}
		newlyPlaced := len(plan.groupIDs) - len(plan.placedGroups)
		if newlyPlaced > 0 {
			var existingCount int
			if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM page_tree WHERE site_id=? AND garden_id=?`),
				s.id(in.SiteID), s.id(in.TargetGardenID)).Scan(&existingCount); err != nil {
				return plan, err
			}
			if existingCount+newlyPlaced > limits.MaxPageTreeNodes {
				plan.preview.Blockers = append(plan.preview.Blockers, GardenMoveBlocker{
					Code:    "tree_full",
					Message: fmt.Sprintf("Placing these pages would exceed the %d-page tree limit.", limits.MaxPageTreeNodes),
				})
			}
		}
	}

	// Check translation_groups exist and load their garden/type.
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(plan.groupIDs)), ",")
	groupArgs := make([]any, 0, len(plan.groupIDs)+1)
	groupArgs = append(groupArgs, s.id(in.SiteID))
	for _, gid := range plan.groupIDs {
		groupArgs = append(groupArgs, s.id(gid))
	}
	lockSuffix := ""
	if forWrite {
		lockSuffix = " FOR UPDATE"
	}
	gRows, err := tx.QueryContext(ctx, s.bind(`SELECT translation_group_id,type_id,garden_id FROM translation_groups
		WHERE site_id=? AND translation_group_id IN (`+placeholders+`) ORDER BY translation_group_id`+lockSuffix), groupArgs...)
	if err != nil {
		return plan, err
	}
	type groupMeta struct {
		typeID   uuid.UUID
		gardenID uuid.UUID
	}
	groupsMeta := make(map[uuid.UUID]groupMeta, len(plan.groupIDs))
	for gRows.Next() {
		var gid, tid, gard uuid.UUID
		if err := gRows.Scan(&gid, &tid, &gard); err != nil {
			gRows.Close()
			return plan, err
		}
		groupsMeta[gid] = groupMeta{typeID: tid, gardenID: gard}
	}
	if err := gRows.Err(); err != nil {
		gRows.Close()
		return plan, err
	}
	if err := gRows.Close(); err != nil {
		return plan, err
	}
	if len(groupsMeta) != len(plan.groupIDs) {
		return plan, ErrNotFound
	}

	// Refuse moving the root of any site section.
	secRows, err := tx.QueryContext(ctx, s.bind(`SELECT root_group_id FROM site_sections WHERE site_id=? AND root_group_id IN (`+placeholders+`)`), groupArgs...)
	if err != nil {
		return plan, err
	}
	for secRows.Next() {
		var rootID uuid.UUID
		if err := secRows.Scan(&rootID); err != nil {
			secRows.Close()
			return plan, err
		}
		plan.preview.Blockers = append(plan.preview.Blockers, GardenMoveBlocker{
			Code:    "section_root",
			GroupID: rootID,
			Message: "A site section root cannot be moved to another garden. Remove the site section first.",
		})
	}
	if err := secRows.Err(); err != nil {
		secRows.Close()
		return plan, err
	}
	if err := secRows.Close(); err != nil {
		return plan, err
	}

	// Check each group's garden & allowed content types.
	allowedTypes := map[uuid.UUID]bool{}
	if !plan.targetGarden.AllTypes {
		for _, tid := range plan.targetGarden.TypeIDs {
			allowedTypes[tid] = true
		}
	}
	for _, gid := range plan.groupIDs {
		gm := groupsMeta[gid]
		if gm.gardenID == in.TargetGardenID {
			plan.preview.Blockers = append(plan.preview.Blockers, GardenMoveBlocker{
				Code:    "already_in_target",
				GroupID: gid,
				Message: "This article is already in the selected target garden.",
			})
		}
		if !plan.targetGarden.AllTypes && !allowedTypes[gm.typeID] {
			plan.preview.Blockers = append(plan.preview.Blockers, GardenMoveBlocker{
				Code:    "type_not_allowed",
				GroupID: gid,
				Message: "The target garden does not accept this content type.",
			})
		}
		if _, loaded := plan.sourceLayouts[gm.gardenID]; !loaded {
			sl, err := s.languageLayout(ctx, tx, in.SiteID, gm.gardenID)
			if err != nil {
				return plan, err
			}
			plan.sourceLayouts[gm.gardenID] = sl
			sp, err := s.addressPolicy(ctx, tx, in.SiteID, gm.gardenID)
			if err != nil {
				return plan, err
			}
			plan.sourcePolicies[gm.gardenID] = sp
		}
	}

	// Lock every content_items row in deterministic content_id order before joining optional tables
	// (PostgreSQL forbids FOR UPDATE on the nullable side of a LEFT JOIN).
	if forWrite {
		lockRows, err := tx.QueryContext(ctx, s.bind(`SELECT content_id FROM content_items
			WHERE site_id=? AND translation_group_id IN (`+placeholders+`) ORDER BY content_id FOR UPDATE`), groupArgs...)
		if err != nil {
			return plan, err
		}
		for lockRows.Next() {
			var cid uuid.UUID
			if err := lockRows.Scan(&cid); err != nil {
				lockRows.Close()
				return plan, err
			}
		}
		if err := lockRows.Err(); err != nil {
			lockRows.Close()
			return plan, err
		}
		if err := lockRows.Close(); err != nil {
			return plan, err
		}
	}

	// Load every content_items row of every moving group in deterministic content_id order.
	itemRows, err := tx.QueryContext(ctx, s.bind(`SELECT c.content_id,c.translation_group_id,c.type_id,c.owner_id,c.garden_id,
		c.locale,c.draft_revision,c.concurrency_version,c.trashed,c.original_published_at,
		COALESCE(ar.title,''),
		p.revision,p.canonical_path,p.visibility,p.published_at,
		EXISTS (SELECT 1 FROM publication_schedules ps WHERE ps.site_id=c.site_id AND ps.content_id=c.content_id AND ps.state='pending'),
		EXISTS (SELECT 1 FROM article_password_policies ap WHERE ap.site_id=c.site_id AND ap.content_id=c.content_id)
		FROM content_items c
		LEFT JOIN article_revisions ar ON ar.content_id=c.content_id AND ar.revision=c.draft_revision
		LEFT JOIN published_items p ON p.site_id=c.site_id AND p.content_id=c.content_id
		WHERE c.site_id=? AND c.translation_group_id IN (`+placeholders+`)
		ORDER BY c.content_id`), groupArgs...)
	if err != nil {
		return plan, err
	}
	for itemRows.Next() {
		var rec moveItemRecord
		var pubRev sql.NullInt64
		var pubPath, pubVis sql.NullString
		var pubAt sql.NullTime
		if err := itemRows.Scan(&rec.contentID, &rec.groupID, &rec.typeID, &rec.ownerID, &rec.sourceGardenID,
			&rec.locale, &rec.draftRevision, &rec.version, &rec.trashed, &rec.originalPublishedAt,
			&rec.title, &pubRev, &pubPath, &pubVis, &pubAt, &rec.hasSchedule, &rec.hasPassword); err != nil {
			itemRows.Close()
			return plan, err
		}
		if pubRev.Valid && pubPath.Valid {
			rec.published = true
			rec.pubRevision = pubRev.Int64
			rec.pubPath = pubPath.String
			rec.pubVisibility = pubVis.String
			if pubAt.Valid {
				rec.pubAt = pubAt.Time.UTC()
			}
		}
		plan.items = append(plan.items, rec)
	}
	if err := itemRows.Err(); err != nil {
		itemRows.Close()
		return plan, err
	}
	if err := itemRows.Close(); err != nil {
		return plan, err
	}

	// Verify optimistic expected concurrency versions if supplied.
	if len(in.ExpectedVersions) > 0 {
		for _, rec := range plan.items {
			if exp, ok := in.ExpectedVersions[rec.contentID]; ok && exp != rec.version {
				return plan, ErrConflict
			}
		}
	}

	// Validate per-item languages, Q1 permissions, and target paths / collisions.
	claimedInBatch := map[string]uuid.UUID{}
	for i := range plan.items {
		rec := &plan.items[i]
		srcLayout := plan.sourceLayouts[rec.sourceGardenID]
		srcPolicy := plan.sourcePolicies[rec.sourceGardenID]

		// Non-trashed items must use a language offered by the target garden.
		if !rec.trashed && !slices.Contains(plan.targetLayout.Locales, rec.locale) {
			plan.preview.Blockers = append(plan.preview.Blockers, GardenMoveBlocker{
				Code:      "locale_not_enabled",
				GroupID:   rec.groupID,
				ContentID: rec.contentID,
				Locale:    rec.locale,
				Message:   fmt.Sprintf("Target garden does not offer language %q.", rec.locale),
			})
		}

		// Access checks (including Owner Decision Q1: publish on BOTH source and target for live items).
		if in.Access != nil {
			srcTarget := TargetFor(rec.sourceGardenID, rec.locale, rec.typeID, rec.ownerID)
			dstTarget := TargetFor(in.TargetGardenID, rec.locale, rec.typeID, rec.ownerID)
			if !in.Access.Item(CapContent, srcTarget) || !in.Access.Item(CapContent, dstTarget) {
				plan.preview.Blockers = append(plan.preview.Blockers, GardenMoveBlocker{
					Code:      "permission_denied",
					GroupID:   rec.groupID,
					ContentID: rec.contentID,
					Locale:    rec.locale,
					Message:   fmt.Sprintf("Content editing access is required on both source and target gardens for %s.", rec.locale),
				})
			} else if (rec.published || rec.hasSchedule) && (!in.Access.Item(CapPublish, srcTarget) || !in.Access.Item(CapPublish, dstTarget)) {
				plan.preview.Blockers = append(plan.preview.Blockers, GardenMoveBlocker{
					Code:      "permission_denied",
					GroupID:   rec.groupID,
					ContentID: rec.contentID,
					Locale:    rec.locale,
					Message:   fmt.Sprintf("Moving a published or scheduled article requires publishing rights on both source and target gardens for %s.", rec.locale),
				})
			}
		}

		itemPrev := GardenMoveItemPreview{
			GroupID:        rec.groupID,
			ContentID:      rec.contentID,
			TypeID:         rec.typeID,
			SourceGardenID: rec.sourceGardenID,
			Locale:         rec.locale,
			Title:          rec.title,
			Version:        rec.version,
			Trashed:        rec.trashed,
			Published:      rec.published,
			HasSchedule:    rec.hasSchedule,
			HasPassword:    rec.hasPassword,
		}

		if rec.published {
			plan.preview.PublishedCount++
			itemPrev.CurrentPath = rec.pubPath
			if in.Origin != nil {
				if u, ok := srcPolicy.PublicURL(*in.Origin, rec.pubPath); ok {
					itemPrev.CurrentPublicURL = u.String()
				}
			}

			// Compute target inside path (applying override if supplied, otherwise adapting default-locale prefix).
			rawTarget := in.PathOverrides[rec.contentID]
			var proposed string
			var pathErr error
			if rawTarget != "" {
				proposed, pathErr = normalizePath(rawTarget)
			} else {
				_, rest := srcLayout.LocaleOf(rec.pubPath)
				rest = withoutPathPrefix(rest, in.RemovePathPrefix)
				proposed, pathErr = normalizePath(plan.targetLayout.Path(rec.locale, rest))
			}
			if pathErr != nil {
				itemPrev.PathConflict = true
				plan.preview.Blockers = append(plan.preview.Blockers, GardenMoveBlocker{
					Code:         "path_invalid",
					GroupID:      rec.groupID,
					ContentID:    rec.contentID,
					Locale:       rec.locale,
					ProposedPath: rawTarget,
					Message:      "Invalid target path.",
				})
			} else {
				rec.targetPath = proposed
				itemPrev.TargetPath = proposed
				if in.Origin != nil {
					if u, ok := plan.targetPolicy.PublicURL(*in.Origin, proposed); ok {
						itemPrev.TargetPublicURL = u.String()
					}
				}
				if !plan.targetLayout.Fits(proposed, rec.locale) {
					itemPrev.PathConflict = true
					plan.preview.Blockers = append(plan.preview.Blockers, GardenMoveBlocker{
						Code:         "path_invalid",
						GroupID:      rec.groupID,
						ContentID:    rec.contentID,
						Locale:       rec.locale,
						ProposedPath: proposed,
						Message:      fmt.Sprintf("Target path %q does not match language %s in the target garden.", proposed, rec.locale),
					})
				} else if IsReservedPathForHost(proposed, plan.targetGarden.Main || plan.targetGarden.State == GardenStateSeparate) {
					itemPrev.PathConflict = true
					plan.preview.Blockers = append(plan.preview.Blockers, GardenMoveBlocker{
						Code:         "path_invalid",
						GroupID:      rec.groupID,
						ContentID:    rec.contentID,
						Locale:       rec.locale,
						ProposedPath: proposed,
						Message:      fmt.Sprintf("Target path %q is reserved by Pressprout.", proposed),
					})
				} else if other, dup := claimedInBatch[proposed]; dup && other != rec.contentID {
					itemPrev.PathConflict = true
					plan.preview.Blockers = append(plan.preview.Blockers, GardenMoveBlocker{
						Code:         "path_conflict",
						GroupID:      rec.groupID,
						ContentID:    rec.contentID,
						Locale:       rec.locale,
						ProposedPath: proposed,
						Message:      fmt.Sprintf("Two moved articles would claim %q in the target garden. Choose another path.", proposed),
					})
				} else {
					claimedInBatch[proposed] = rec.contentID
					conflictMsg, err := s.checkTargetGardenPathConflictTx(ctx, tx, in.SiteID, in.TargetGardenID, rec.contentID, proposed)
					if err != nil {
						return plan, err
					}
					if conflictMsg != "" {
						itemPrev.PathConflict = true
						plan.preview.Blockers = append(plan.preview.Blockers, GardenMoveBlocker{
							Code:         "path_conflict",
							GroupID:      rec.groupID,
							ContentID:    rec.contentID,
							Locale:       rec.locale,
							ProposedPath: proposed,
							Message:      conflictMsg,
						})
					}
				}
			}
		}

		// Block move if any attached download package contains unshared files
		// owned by another garden (since download_packages.garden_id moves with
		// the article and packages may not hold unshared foreign-garden files).
		var unsharedDownloadFiles bool
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (
			SELECT 1 FROM download_packages p
			JOIN download_package_files f ON f.site_id=p.site_id AND f.package_id=p.package_id AND NOT f.archived
			JOIN private_file_versions v ON v.site_id=f.site_id AND v.version_id=f.version_id
			WHERE p.site_id=? AND p.content_id=? AND NOT v.all_gardens AND v.garden_id<>?)`),
			s.id(in.SiteID), s.id(rec.contentID), s.id(in.TargetGardenID)).Scan(&unsharedDownloadFiles); err != nil {
			return plan, err
		}
		if unsharedDownloadFiles {
			plan.preview.Blockers = append(plan.preview.Blockers, GardenMoveBlocker{
				Code:      "download_files_unshared",
				GroupID:   rec.groupID,
				ContentID: rec.contentID,
				Locale:    rec.locale,
				Message:   "An attached download package uses unshared files from another garden. Share those files across all gardens or detach the package before moving.",
			})
		}

		// Validate retargeted pending schedule paths so moving does not leave
		// schedules pointing at invalid or colliding destination addresses.
		if rec.hasSchedule {
			schedRows, err := tx.QueryContext(ctx, s.bind(`SELECT normalized_path FROM publication_schedules
				WHERE site_id=? AND content_id=? AND state='pending'`), s.id(in.SiteID), s.id(rec.contentID))
			if err != nil {
				return plan, err
			}
			var schedPaths []string
			for schedRows.Next() {
				var p string
				if err := schedRows.Scan(&p); err != nil {
					schedRows.Close()
					return plan, err
				}
				schedPaths = append(schedPaths, p)
			}
			if err := errors.Join(schedRows.Err(), schedRows.Close()); err != nil {
				return plan, err
			}
			override := in.PathOverrides[rec.contentID]
			for _, sp := range schedPaths {
				var proposed string
				var pathErr error
				if override != "" {
					proposed, pathErr = normalizePath(override)
				} else {
					_, rest := srcLayout.LocaleOf(sp)
					rest = withoutPathPrefix(rest, in.RemovePathPrefix)
					proposed, pathErr = normalizePath(plan.targetLayout.Path(rec.locale, rest))
				}
				switch {
				case pathErr != nil || !plan.targetLayout.Fits(proposed, rec.locale):
					plan.preview.Blockers = append(plan.preview.Blockers, GardenMoveBlocker{
						Code:         "schedule_path_invalid",
						GroupID:      rec.groupID,
						ContentID:    rec.contentID,
						Locale:       rec.locale,
						ProposedPath: proposed,
						Message:      fmt.Sprintf("Pending schedule path %q does not match language %s in the target garden.", proposed, rec.locale),
					})
				case IsReservedPathForHost(proposed, plan.targetGarden.Main || plan.targetGarden.State == GardenStateSeparate):
					plan.preview.Blockers = append(plan.preview.Blockers, GardenMoveBlocker{
						Code:         "schedule_path_invalid",
						GroupID:      rec.groupID,
						ContentID:    rec.contentID,
						Locale:       rec.locale,
						ProposedPath: proposed,
						Message:      fmt.Sprintf("Pending schedule path %q is reserved by Pressprout.", proposed),
					})
				default:
					conflictMsg, err := s.checkTargetGardenPathConflictTx(ctx, tx, in.SiteID, in.TargetGardenID, rec.contentID, proposed)
					if err != nil {
						return plan, err
					}
					if conflictMsg != "" {
						plan.preview.Blockers = append(plan.preview.Blockers, GardenMoveBlocker{
							Code:         "schedule_path_conflict",
							GroupID:      rec.groupID,
							ContentID:    rec.contentID,
							Locale:       rec.locale,
							ProposedPath: proposed,
							Message:      conflictMsg,
						})
					}
				}
			}
		}

		plan.preview.Items = append(plan.preview.Items, itemPrev)
	}

	plan.preview.MovedGroups = len(plan.groupIDs)
	plan.preview.CanMove = len(plan.preview.Blockers) == 0
	return plan, nil
}

func (s *Store) checkTargetGardenPathConflictTx(ctx context.Context, tx *sql.Tx, siteID, targetGardenID, contentID uuid.UUID, insidePath string) (string, error) {
	if err := s.checkGardenAddressClaimTx(ctx, tx, siteID, targetGardenID, insidePath); err != nil {
		if errors.Is(err, ErrConflict) {
			return fmt.Sprintf("Target path %q collides with a nested garden address.", insidePath), nil
		}
		return "", err
	}
	claimed, err := s.archiveClaimsPathForHost(ctx, tx, siteID, targetGardenID, insidePath)
	if err != nil {
		return "", err
	}
	if claimed {
		return fmt.Sprintf("Target path %q is used by a content type archive in the target garden.", insidePath), nil
	}
	var owner uuid.UUID
	err = tx.QueryRowContext(ctx, s.bind(`SELECT content_id FROM routes WHERE site_id=? AND host_id=? AND normalized_path=?`),
		s.id(siteID), s.id(targetGardenID), insidePath).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if owner != contentID {
		return fmt.Sprintf("Target path %q is already taken in the target garden. Choose another path.", insidePath), nil
	}
	return "", nil
}

func withoutPathPrefix(path, prefix string) string {
	if rest, ok := strings.CutPrefix(path, prefix+"/"); ok && prefix != "" && rest != "" {
		return "/" + rest
	}
	return path
}

func (s *Store) retargetPendingSchedulesTx(ctx context.Context, tx *sql.Tx, siteID, contentID uuid.UUID, locale string,
	sourceLayout, targetLayout LanguageLayout, targetGardenID uuid.UUID, overridePath, removePrefix string) (int, error) {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT schedule_id,normalized_path FROM publication_schedules
		WHERE site_id=? AND content_id=? AND state='pending'`), s.id(siteID), s.id(contentID))
	if err != nil {
		return 0, err
	}
	type schedRow struct {
		id   uuid.UUID
		path string
	}
	var pending []schedRow
	for rows.Next() {
		var r schedRow
		if err := rows.Scan(&r.id, &r.path); err != nil {
			rows.Close()
			return 0, err
		}
		pending = append(pending, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	updated := 0
	for _, sc := range pending {
		newPath := sc.path
		if overridePath != "" {
			if norm, err := normalizePath(overridePath); err == nil && targetLayout.Fits(norm, locale) {
				newPath = norm
			}
		} else {
			_, rest := sourceLayout.LocaleOf(sc.path)
			rest = withoutPathPrefix(rest, removePrefix)
			if norm, err := normalizePath(targetLayout.Path(locale, rest)); err == nil && targetLayout.Fits(norm, locale) {
				newPath = norm
			}
		}
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE publication_schedules SET host_id=?,normalized_path=? WHERE schedule_id=?`),
			s.id(targetGardenID), newPath, s.id(sc.id)); err != nil {
			return 0, err
		}
		updated++
	}
	return updated, nil
}

// clearMovedReadingHomepageTx clears any static homepage or posts-page pointer
// referencing movedContentID in sourceHostID's reading_settings JSON.
func (s *Store) clearMovedReadingHomepageTx(ctx context.Context, tx *sql.Tx, siteID, sourceHostID, movedContentID uuid.UUID) error {
	var raw []byte
	var version int64
	err := tx.QueryRowContext(ctx, s.bind(`SELECT locales,version FROM reading_settings WHERE site_id=? AND host_id=? FOR UPDATE`),
		s.id(siteID), s.id(sourceHostID)).Scan(&raw, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var locales []HomepageLocale
	if err := json.Unmarshal(raw, &locales); err != nil {
		return nil
	}
	changed := false
	for i := range locales {
		if locales[i].ContentID != nil && *locales[i].ContentID == movedContentID {
			locales[i].ContentID = nil
			changed = true
		}
		if locales[i].PostsPageID != nil && *locales[i].PostsPageID == movedContentID {
			locales[i].PostsPageID = nil
			changed = true
		}
	}
	if !changed {
		return nil
	}
	encoded, err := json.Marshal(locales)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE reading_settings SET locales=?,version=version+1 WHERE site_id=? AND host_id=?`),
		string(encoded), s.id(siteID), s.id(sourceHostID)); err != nil {
		return err
	}
	return s.advanceSettingsGeneration(ctx, tx, siteID)
}
