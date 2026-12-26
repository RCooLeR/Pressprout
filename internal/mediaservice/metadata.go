package mediaservice

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type MetadataQuery struct {
	VersionID uuid.UUID
	GardenID  uuid.UUID
	Territory string
	Before    int64
	Limit     int
}

type MetadataResult struct {
	Data     any
	Revision *int64
	Release  storage.OperationRelease
}

type Description struct {
	VersionID   uuid.UUID `json:"version_id"`
	Description string    `json:"description"`
	Revision    int64     `json:"revision"`
}

type RightsPage struct {
	Items []storage.MediaRights `json:"items"`
	Next  int64                 `json:"next,omitempty"`
}

// ParseMetadataQuery is the common HTTP and MCP query grammar. Version identity
// comes from the route or tool argument; the site always comes from authority.
func ParseMetadataQuery(operation string, values url.Values) (MetadataQuery, error) {
	q := MetadataQuery{Territory: "GLOBAL", Limit: 50}
	switch operation {
	case "listMediaMonths", "getImageDescription", "getMediaRights", "listMediaRightsHistory":
	default:
		return q, storage.ErrInvalid
	}
	for name, all := range values {
		if len(all) != 1 || all[0] == "" {
			return q, storage.ErrInvalid
		}
		switch {
		case name == "territory" && (operation == "getMediaRights" || operation == "listMediaRightsHistory"):
			if !storage.ValidMediaRightsTerritory(all[0]) {
				return q, storage.ErrInvalid
			}
			q.Territory = all[0]
		case (name == "before" || name == "limit") && operation == "listMediaRightsHistory":
			n, err := strconv.ParseInt(all[0], 10, 64)
			if err != nil || n < 1 || strconv.FormatInt(n, 10) != all[0] || (name == "limit" && n > 100) {
				return q, storage.ErrInvalid
			}
			if name == "limit" {
				q.Limit = int(n)
			} else {
				q.Before = n
			}
		default:
			return q, storage.ErrInvalid
		}
	}
	return q, nil
}

func ReadMetadata(ctx context.Context, store *storage.Store, authority storage.OperationAuthority, operation string, query MetadataQuery) (MetadataResult, error) {
	release, err := store.PrepareSiteOperation(ctx, authority, operation)
	if err != nil {
		return MetadataResult{}, err
	}
	result := MetadataResult{Release: release}
	if (operation == "listMediaMonths") != (query.VersionID == uuid.Nil) {
		return result, storage.ErrInvalid
	}
	if operation != "listMediaMonths" && !release.Access().Place(storage.CapMedia, storage.WholeSite) {
		fileGarden, shared, gErr := store.MediaVersionGarden(ctx, authority.SiteID, query.VersionID)
		if gErr != nil {
			if fence := store.FenceOperationRelease(ctx, release); fence != nil {
				return MetadataResult{}, fence
			}
			return MetadataResult{}, gErr
		}
		if !release.Access().Place(storage.CapMedia, storage.PlaceIn(fileGarden)) && !(shared && release.Access().AnyPlace(storage.CapMedia)) {
			if fence := store.FenceOperationRelease(ctx, release); fence != nil {
				return MetadataResult{}, fence
			}
			return MetadataResult{}, storage.ErrForbidden
		}
	}
	switch operation {
	case "listMediaMonths":
		allGardens, allowedGardens := release.Access().PlaceGardens(storage.CapMedia)
		if !allGardens && query.GardenID != uuid.Nil && !slices.Contains(allowedGardens, query.GardenID) {
			if fence := store.FenceOperationRelease(ctx, release); fence != nil {
				return MetadataResult{}, fence
			}
			return MetadataResult{}, storage.ErrForbidden
		}
		var items []storage.MediaMonth
		items, err = store.MediaLibraryMonthsForGarden(ctx, authority.SiteID, query.GardenID, allowedGardens)
		result.Data = struct {
			Items []storage.MediaMonth `json:"items"`
		}{items}
	case "getImageDescription":
		var item storage.ImageDescription
		item, err = store.GetImageDescription(ctx, authority.SiteID, query.VersionID)
		result.Data = Description{query.VersionID, item.Description, item.Revision}
		result.Revision = &item.Revision
	case "getMediaRights":
		var item storage.MediaRights
		item, err = store.MediaVersionRights(ctx, authority.SiteID, query.VersionID, query.Territory)
		result.Data, result.Revision = item, &item.Revision
	case "listMediaRightsHistory":
		if query.Limit < 1 || query.Limit > 100 || query.Before < 0 {
			return result, storage.ErrInvalid
		}
		var items []storage.MediaRights
		items, err = store.MediaRightsHistory(ctx, authority.SiteID, query.VersionID, query.Territory, query.Before, query.Limit+1)
		if err == nil {
			result.Data, err = rightsHistoryPage(items, query.Limit)
		}
	default:
		return result, storage.ErrInvalid
	}
	if err != nil {
		if fence := store.FenceOperationRelease(ctx, release); fence != nil {
			return MetadataResult{}, fence
		}
		return MetadataResult{}, err
	}
	return result, nil
}

// Valid rights text can expand during JSON escaping. Keep every page within the
// transport bound, retaining a continuation when the byte budget ends first.
func rightsHistoryPage(items []storage.MediaRights, limit int) (RightsPage, error) {
	count, size := 0, 64 // object syntax and the largest possible next revision
	for count < len(items) && count < limit {
		encoded, err := json.Marshal(items[count])
		if err != nil {
			return RightsPage{}, err
		}
		if size+len(encoded)+1 > BodyLimit {
			break
		}
		size += len(encoded) + 1
		count++
	}
	if len(items) > 0 && count == 0 {
		return RightsPage{}, storage.ErrInvalid
	}
	page := RightsPage{Items: items[:count]}
	if count < len(items) {
		page.Next = items[count-1].Revision
	}
	return page, nil
}

func EncodeMetadataAndFence(ctx context.Context, store *storage.Store, result MetadataResult) ([]byte, error) {
	return encodeAndFence(ctx, store, result.Data, result.Release)
}
