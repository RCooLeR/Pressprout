package schemaservice

import (
	"context"
	"encoding/json"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

// FieldGroup is the private operator definition, never a saved field edition.
type FieldGroup struct {
	Location string                    `json:"location"`
	Key      string                    `json:"key"`
	Title    string                    `json:"title"`
	Version  int64                     `json:"version"`
	Fields   []storage.FieldDefinition `json:"fields"`
}
type ConfigurationTarget struct {
	TypeID        uuid.UUID
	Location, Key string
}
type ConfigurationResult struct {
	Data    any
	Version int64
	Release storage.OperationRelease
}

func ValidFieldGroupLocation(location string) bool {
	switch location {
	case "options", "category", "tag", "users":
		return true
	}
	return false
}

// ReadFieldGroupDefinition is also used by native write-conflict responses.
func ReadFieldGroupDefinition(ctx context.Context, store *storage.Store, site uuid.UUID, location, key string) (FieldGroup, error) {
	document := FieldGroup{Location: location, Key: key}
	if !ValidFieldGroupLocation(location) || !storage.ValidOptionPageKey(key) {
		return document, storage.ErrNotFound
	}
	var err error
	switch location {
	case "options":
		var page storage.OptionPageDefinition
		page, err = store.OptionPage(ctx, site, key)
		document.Title, document.Version, document.Fields = page.Title, page.Version, page.Fields
	case "users":
		var group storage.UserFieldGroupDefinition
		group, err = store.UserFieldGroup(ctx, site, key)
		document.Title, document.Version, document.Fields = group.Title, group.Version, group.Fields
	default:
		var group storage.TaxonomyFieldGroupDefinition
		group, err = store.TaxonomyFieldGroup(ctx, site, location, key)
		document.Title, document.Version, document.Fields = group.Title, group.Version, group.Fields
	}
	if document.Fields == nil {
		document.Fields = []storage.FieldDefinition{}
	}
	return document, err
}
func ReadConfiguration(ctx context.Context, store *storage.Store, a storage.OperationAuthority, operation string, target ConfigurationTarget) (ConfigurationResult, error) {
	if operation != "getTypeSettings" && operation != "getFieldGroup" {
		return ConfigurationResult{}, storage.ErrInvalid
	}
	proof, err := store.PrepareSiteOperation(ctx, a, operation)
	if err != nil {
		return ConfigurationResult{}, err
	}
	result := ConfigurationResult{Release: proof}
	if operation == "getTypeSettings" {
		var status storage.TypeSettingsStatus
		if target.TypeID == uuid.Nil || target.Location != "" || target.Key != "" {
			err = storage.ErrNotFound
		} else {
			status, err = store.TypeSettings(ctx, a.SiteID, target.TypeID)
		}
		result.Data, result.Version = status, status.Version
	} else {
		var document FieldGroup
		if target.TypeID != uuid.Nil {
			err = storage.ErrNotFound
		} else {
			document, err = ReadFieldGroupDefinition(ctx, store, a.SiteID, target.Location, target.Key)
		}
		result.Data, result.Version = document, document.Version
	}
	if err != nil {
		if fence := store.FenceOperationRelease(ctx, proof); fence != nil {
			return ConfigurationResult{}, fence
		}
		return ConfigurationResult{}, err
	}
	return result, nil
}
func EncodeConfigurationAndFence(ctx context.Context, store *storage.Store, result ConfigurationResult) ([]byte, error) {
	body, err := json.Marshal(result.Data)
	if fence := store.FenceOperationRelease(ctx, result.Release); fence != nil {
		return nil, fence
	}
	if err != nil {
		return nil, err
	}
	if len(body) > ResponseLimit {
		return nil, storage.ErrInvalid
	}
	return body, nil
}

// DefineFieldGroup creates or revises a group outside an article type.
func DefineFieldGroup(ctx context.Context, store *storage.Store, site uuid.UUID, location, key string, expected int64, title string, fields []storage.FieldDefinition) (FieldGroup, error) {
	if !ValidFieldGroupLocation(location) || !storage.ValidOptionPageKey(key) || fields == nil || expected < 0 {
		return FieldGroup{}, storage.ErrInvalid
	}
	document := FieldGroup{Location: location, Key: key}
	switch location {
	case "options":
		page, err := store.DefineOptionPage(ctx, site, expected, storage.OptionPageDefinition{
			OptionPageSummary: storage.OptionPageSummary{Key: key, Title: title}, Fields: fields})
		document.Title, document.Version, document.Fields = page.Title, page.Version, page.Fields
		return document, err
	case "users":
		group, err := store.DefineUserFieldGroup(ctx, site, expected, storage.UserFieldGroupDefinition{
			UserFieldGroupSummary: storage.UserFieldGroupSummary{Key: key, Title: title}, Fields: fields})
		document.Title, document.Version, document.Fields = group.Title, group.Version, group.Fields
		return document, err
	default:
		group, err := store.DefineTaxonomyFieldGroup(ctx, site, location, expected, storage.TaxonomyFieldGroupDefinition{
			TaxonomyFieldGroupSummary: storage.TaxonomyFieldGroupSummary{Kind: location, Key: key, Title: title}, Fields: fields})
		document.Title, document.Version, document.Fields = group.Title, group.Version, group.Fields
		return document, err
	}
}
