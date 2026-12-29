package storage

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// PathPrefixRenameInput describes a recursive rename of all published articles
// living strictly beneath OldPrefix (e.g. "/products/...") to NewPrefix ("/solutions/...").
type PathPrefixRenameInput struct {
	SiteID    uuid.UUID
	GardenID  uuid.UUID
	ActorID   uuid.UUID
	OldPrefix string
	NewPrefix string
	Locale    string // Optional: limit to one locale; empty checks all languages the actor may publish.
	Access    Access
}

// PathPrefixRenameItem describes one descendant article affected by a prefix rename.
type PathPrefixRenameItem struct {
	ContentID   uuid.UUID `json:"content_id"`
	Locale      string    `json:"locale"`
	Title       string    `json:"title"`
	CurrentPath string    `json:"current_path"`
	NewPath     string    `json:"new_path"`
	Version     int64     `json:"version"`
	Revision    int64     `json:"revision"`
	Visibility  string    `json:"visibility"`
	Conflict    string    `json:"conflict,omitempty"`
}

// PathPrefixRenamePreview summarizes which descendant pages would move and any blockers.
type PathPrefixRenamePreview struct {
	OldPrefix string                 `json:"old_prefix"`
	NewPrefix string                 `json:"new_prefix"`
	CanRename bool                   `json:"can_rename"`
	Items     []PathPrefixRenameItem `json:"items"`
}

// PathPrefixRenameResult reports the outcome of an atomic recursive prefix rename.
type PathPrefixRenameResult struct {
	OldPrefix    string                 `json:"old_prefix"`
	NewPrefix    string                 `json:"new_prefix"`
	RenamedCount int                    `json:"renamed_count"`
	Items        []PathPrefixRenameItem `json:"items"`
}

func normalizePrefixRenameInput(in *PathPrefixRenameInput) error {
	if in.SiteID == uuid.Nil || in.ActorID == uuid.Nil {
		return ErrInvalid
	}
	oldNorm, err := normalizePath(in.OldPrefix)
	if err != nil || oldNorm == "/" {
		return ErrInvalid
	}
	newNorm, err := normalizePath(in.NewPrefix)
	if err != nil || newNorm == "/" || newNorm == oldNorm {
		return ErrInvalid
	}
	in.OldPrefix = oldNorm
	in.NewPrefix = newNorm
	if in.Locale != "" {
		loc, err := normalizeLocale(in.Locale)
		if err != nil {
			return ErrInvalid
		}
		in.Locale = loc
	}
	return nil
}

// PreviewPathPrefixRename returns every descendant published page under OldPrefix
// that the actor has permission to publish, along with its proposed NewPath and
// any conflict preventing an atomic rename.
func (s *Store) PreviewPathPrefixRename(ctx context.Context, in PathPrefixRenameInput) (PathPrefixRenamePreview, error) {
	if err := normalizePrefixRenameInput(&in); err != nil {
		return PathPrefixRenamePreview{}, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return PathPrefixRenamePreview{}, err
	}
	defer tx.Rollback()
	preview, err := s.buildPathPrefixRenamePreviewTx(ctx, tx, in)
	if err != nil {
		return PathPrefixRenamePreview{}, err
	}
	return preview, tx.Commit()
}

// RenamePathPrefix atomically moves every eligible descendant published page
// under OldPrefix to NewPrefix in one transaction, retaining 308 redirects
// from every old address. All or none succeed.
func (s *Store) RenamePathPrefix(ctx context.Context, in PathPrefixRenameInput) (PathPrefixRenameResult, error) {
	if err := normalizePrefixRenameInput(&in); err != nil {
		return PathPrefixRenameResult{}, err
	}
	var result PathPrefixRenameResult
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		hostID, err := s.resolveRenameHostTx(ctx, tx, in.SiteID, in.GardenID)
		if err != nil {
			return err
		}
		preview, err := s.buildPathPrefixRenamePreviewTx(ctx, tx, in)
		if err != nil {
			return err
		}
		if len(preview.Items) == 0 {
			result = PathPrefixRenameResult{OldPrefix: preview.OldPrefix, NewPrefix: preview.NewPrefix, Items: []PathPrefixRenameItem{}}
			return nil
		}
		if !preview.CanRename {
			return fmt.Errorf("%w: one or more descendant paths have conflicts", ErrConflict)
		}
		// Lock all moving items in deterministic ContentID order first to avoid deadlocks.
		lockOrder := slices.Clone(preview.Items)
		slices.SortFunc(lockOrder, func(a, b PathPrefixRenameItem) int {
			return bytes.Compare(a.ContentID[:], b.ContentID[:])
		})
		transitions := make(map[uuid.UUID]transition, len(lockOrder))
		for _, item := range lockOrder {
			change := PublicationChange{
				SiteID: in.SiteID, ContentID: item.ContentID, ActorID: in.ActorID, ExpectedVersion: item.Version,
			}
			t, err := s.lockPublication(ctx, tx, change)
			if err != nil {
				return err
			}
			transitions[item.ContentID] = t
		}
		// Order publications to prevent self-collisions on overlapping prefix
		// renames (e.g., /docs -> /docs/sub): expand longest source path first;
		// shrink shortest source path first.
		execOrder := slices.Clone(preview.Items)
		expanding := strings.HasPrefix(preview.NewPrefix, preview.OldPrefix+"/")
		slices.SortFunc(execOrder, func(a, b PathPrefixRenameItem) int {
			if len(a.CurrentPath) != len(b.CurrentPath) {
				if expanding {
					if len(a.CurrentPath) > len(b.CurrentPath) {
						return -1
					}
					return 1
				}
				if len(a.CurrentPath) < len(b.CurrentPath) {
					return -1
				}
				return 1
			}
			return bytes.Compare(a.ContentID[:], b.ContentID[:])
		})
		for _, item := range execOrder {
			change := PublicationChange{
				SiteID: in.SiteID, ContentID: item.ContentID, ActorID: in.ActorID, ExpectedVersion: item.Version,
			}
			var pub PublishedItem
			var eventID uuid.UUID
			pubIn := PublishInput{
				PublicationChange: change,
				HostID:            hostID,
				Revision:          item.Revision,
				Path:              item.NewPath,
				Visibility:        item.Visibility,
			}
			if err := s.publishLocked(ctx, tx, pubIn, item.NewPath, transitions[item.ContentID], &pub, &eventID); err != nil {
				return err
			}
			if item.Visibility == "private" {
				if _, err := tx.ExecContext(ctx, s.bind(`UPDATE article_password_policies
					SET canonical_path=?,publication_generation=? WHERE site_id=? AND content_id=?`),
					pub.Path, pub.Generation, s.id(in.SiteID), s.id(item.ContentID)); err != nil {
					return err
				}
			}
		}
		result = PathPrefixRenameResult{
			OldPrefix:    preview.OldPrefix,
			NewPrefix:    preview.NewPrefix,
			RenamedCount: len(execOrder),
			Items:        execOrder,
		}
		return nil
	})
	if err != nil {
		return PathPrefixRenameResult{}, err
	}
	return result, nil
}

func (s *Store) resolveRenameHostTx(ctx context.Context, tx *sql.Tx, siteID, gardenID uuid.UUID) (uuid.UUID, error) {
	if gardenID != uuid.Nil {
		var exists bool
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM gardens WHERE site_id=? AND garden_id=?)`),
			s.id(siteID), s.id(gardenID)).Scan(&exists); err != nil {
			return uuid.Nil, err
		}
		if !exists {
			return uuid.Nil, ErrNotFound
		}
		return gardenID, nil
	}
	return s.ensureMainGardenTx(ctx, tx, siteID, uuid.Nil)
}

func (s *Store) buildPathPrefixRenamePreviewTx(ctx context.Context, tx *sql.Tx, in PathPrefixRenameInput) (PathPrefixRenamePreview, error) {
	hostID, err := s.resolveRenameHostTx(ctx, tx, in.SiteID, in.GardenID)
	if err != nil {
		return PathPrefixRenamePreview{}, err
	}
	layout, err := s.languageLayout(ctx, tx, in.SiteID, hostID)
	if err != nil {
		return PathPrefixRenamePreview{}, err
	}
	query := `SELECT p.content_id,p.locale,p.title,p.canonical_path,p.revision,p.visibility,i.concurrency_version,i.type_id,i.owner_id,i.garden_id
		FROM published_items p
		JOIN content_items i ON i.site_id=p.site_id AND i.content_id=p.content_id AND i.trashed=FALSE
		WHERE p.site_id=? AND p.host_id=?`
	args := []any{s.id(in.SiteID), s.id(hostID)}
	if in.Locale != "" {
		query += " AND p.locale=?"
		args = append(args, in.Locale)
	}
	query += " ORDER BY p.canonical_path, p.content_id"
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return PathPrefixRenamePreview{}, err
	}
	type candidate struct {
		item     PathPrefixRenameItem
		typeID   uuid.UUID
		ownerID  uuid.UUID
		gardenID uuid.UUID
	}
	var matched []candidate
	prefixSlash := in.OldPrefix + "/"
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.item.ContentID, &c.item.Locale, &c.item.Title, &c.item.CurrentPath,
			&c.item.Revision, &c.item.Visibility, &c.item.Version, &c.typeID, &c.ownerID, &c.gardenID); err != nil {
			rows.Close()
			return PathPrefixRenamePreview{}, err
		}
		if !strings.HasPrefix(c.item.CurrentPath, prefixSlash) {
			continue
		}
		if !in.Access.Item(CapPublish, TargetFor(c.gardenID, c.item.Locale, c.typeID, c.ownerID)) {
			continue
		}
		c.item.NewPath = in.NewPrefix + strings.TrimPrefix(c.item.CurrentPath, in.OldPrefix)
		matched = append(matched, c)
	}
	if err := rows.Close(); err != nil {
		return PathPrefixRenamePreview{}, err
	}
	if err := rows.Err(); err != nil {
		return PathPrefixRenamePreview{}, err
	}

	movingIDs := make(map[uuid.UUID]bool, len(matched))
	for _, c := range matched {
		movingIDs[c.item.ContentID] = true
	}

	out := PathPrefixRenamePreview{
		OldPrefix: in.OldPrefix,
		NewPrefix: in.NewPrefix,
		CanRename: true,
		Items:     make([]PathPrefixRenameItem, 0, len(matched)),
	}
	hostRoot, err := s.hostIsRootTx(ctx, tx, in.SiteID, hostID)
	if err != nil {
		return PathPrefixRenamePreview{}, err
	}
	seenTargets := make(map[string]bool, len(matched))
	for _, c := range matched {
		item := c.item
		switch {
		case IsReservedPathForHost(item.NewPath, hostRoot):
			item.Conflict = "Target address belongs to Pressprout."
		case !layout.Fits(item.NewPath, item.Locale):
			item.Conflict = "Target address does not match the language layout."
		case seenTargets[item.NewPath]:
			item.Conflict = "Multiple descendant pages resolve to the same target address."
		default:
			if claimed, err := s.archiveClaimsPathForHost(ctx, tx, in.SiteID, hostID, item.NewPath); err != nil {
				return PathPrefixRenamePreview{}, err
			} else if claimed {
				item.Conflict = "Target address is used by a content type archive."
			} else if err := s.checkGardenAddressClaimTx(ctx, tx, in.SiteID, hostID, item.NewPath); err != nil {
				item.Conflict = "Target address conflicts with another garden."
			} else {
				var owner uuid.UUID
				var kind string
				err := tx.QueryRowContext(ctx, s.bind(`SELECT content_id,kind FROM routes WHERE site_id=? AND host_id=? AND normalized_path=?`),
					s.id(in.SiteID), s.id(hostID), item.NewPath).Scan(&owner, &kind)
				if err == nil && kind == "canonical" && owner != item.ContentID && !movingIDs[owner] {
					item.Conflict = "Target address is already in use by another published page."
				} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return PathPrefixRenamePreview{}, err
				}
			}
		}
		seenTargets[item.NewPath] = true
		if item.Conflict != "" {
			out.CanRename = false
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}
