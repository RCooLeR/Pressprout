package modules

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

var ErrAggregateCursor = errors.New("invalid aggregate cursor")

type aggregateCursor struct {
	Version     int                     `json:"v"`
	Site        uuid.UUID               `json:"site"`
	Actor       uuid.UUID               `json:"actor"`
	Owner       string                  `json:"owner"`
	Package     extension.ModulePackage `json:"package"`
	Aggregate   string                  `json:"aggregate"`
	SpecVersion int                     `json:"spec_version"`
	Generation  int64                   `json:"generation"`
	After       uuid.UUID               `json:"after"`
}
type AggregateListItem struct {
	RecordID   uuid.UUID       `json:"record_id"`
	Version    int64           `json:"version"`
	PublicData json.RawMessage `json:"public_data"`
}
type AggregateListResult struct {
	Items      []AggregateListItem `json:"items"`
	NextCursor string              `json:"next_cursor,omitempty"`
}

func cursorMAC(session *[32]byte, data []byte) []byte {
	derive := hmac.New(sha256.New, session[:])
	derive.Write([]byte("github.com/RCooLeR/Pressprout/operator-aggregate-cursor/key/v1"))
	mac := hmac.New(sha256.New, derive.Sum(nil))
	mac.Write(data)
	return mac.Sum(nil)
}
func encodeAggregateCursor(c aggregateCursor, session *[32]byte) (string, error) {
	data, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	data = append(data, cursorMAC(session, data)...)
	result := base64.RawURLEncoding.EncodeToString(data)
	if len(result) > 1024 {
		return "", ErrAggregateCursor
	}
	return result, nil
}
func decodeAggregateCursor(token string, session *[32]byte) (aggregateCursor, error) {
	var c aggregateCursor
	if len(token) == 0 || len(token) > 1024 || session == nil {
		return c, ErrAggregateCursor
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(data) <= sha256.Size || base64.RawURLEncoding.EncodeToString(data) != token {
		return c, ErrAggregateCursor
	}
	body, signature := data[:len(data)-sha256.Size], data[len(data)-sha256.Size:]
	if !hmac.Equal(signature, cursorMAC(session, body)) {
		return c, ErrAggregateCursor
	}
	if json.Unmarshal(body, &c) != nil {
		return c, ErrAggregateCursor
	}
	canonical, err := json.Marshal(c)
	if err != nil || !hmac.Equal(canonical, body) {
		return c, ErrAggregateCursor
	}
	if c.Version != 1 || c.Site == uuid.Nil || c.Actor == uuid.Nil || c.After == uuid.Nil || c.Generation < 1 {
		return c, ErrAggregateCursor
	}
	return c, nil
}
func (s *Service) ListAggregates(ctx context.Context, authority storage.ModuleManagementAuthority, aggregate, cursor string, limit int) (AggregateListResult, error) {
	var empty AggregateListResult
	if authority.SessionDigest == nil || limit < 1 || limit > 10 {
		return empty, storage.ErrInvalid
	}
	conditioned := authority.ExpectedGeneration != 0 || authority.ExpectedSiteID != uuid.Nil || authority.ExpectedActorID != uuid.Nil
	if conditioned && (authority.ExpectedGeneration < 1 || authority.ExpectedSiteID != authority.SiteID || authority.ExpectedActorID != authority.ActorID) {
		return empty, storage.ErrConflict
	}
	binding, ok := s.registry.Aggregate(aggregate)
	if !ok {
		return empty, storage.ErrNotFound
	}
	store, ok := s.store.(*storage.Store)
	if !ok {
		return empty, storage.ErrInvalid
	}
	after := uuid.Nil
	if cursor != "" {
		c, err := decodeAggregateCursor(cursor, authority.SessionDigest)
		if err != nil {
			return empty, err
		}
		if c.Site != authority.SiteID || c.Actor != authority.ActorID || c.Owner != binding.Owner || c.Package != binding.Package || c.Aggregate != aggregate || c.SpecVersion != binding.Spec.Version {
			return empty, ErrAggregateCursor
		}
		if authority.ExpectedGeneration != 0 && authority.ExpectedGeneration != c.Generation {
			return empty, ErrAggregateCursor
		}
		authority.ExpectedSiteID, authority.ExpectedActorID, authority.ExpectedGeneration = c.Site, c.Actor, c.Generation
		after = c.After
	}
	page, err := store.ListOwnedAggregates(ctx, authority, aggregate, after, limit, binding.Package)
	if err != nil {
		return empty, err
	}
	result := AggregateListResult{Items: make([]AggregateListItem, 0, len(page.Records))}
	for _, record := range page.Records {
		result.Items = append(result.Items, AggregateListItem{RecordID: record.RecordID, Version: record.Version, PublicData: record.PublicData})
	}
	if page.More {
		c := aggregateCursor{Version: 1, Site: authority.SiteID, Actor: authority.ActorID, Owner: binding.Owner, Package: binding.Package, Aggregate: aggregate, SpecVersion: binding.Spec.Version, Generation: page.Generation, After: page.After}
		result.NextCursor, err = encodeAggregateCursor(c, authority.SessionDigest)
		if err != nil {
			return empty, err
		}
	}
	return result, nil
}
