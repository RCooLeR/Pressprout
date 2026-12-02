package storage

import (
	"bytes"
	"context"
	"database/sql"
	jsonv2 "encoding/json/v2"

	"github.com/google/uuid"
)

// ContentPackageSource identifies an authored namespace, not repository
// ownership. Import never fetches a repository or executes its contents.
type ContentPackageSource struct {
	Kind string    `json:"kind"`
	ID   uuid.UUID `json:"id"`
}

const repositoryContentPackageVersion = 3

// Shadow only the two small identity fields, so Entries are decoded once and
// explicit null/zero/conflicting representations cannot become omission.
type contentPackageIdentityField struct {
	present bool
	raw     []byte
}

func (field *contentPackageIdentityField) UnmarshalJSON(raw []byte) error {
	if field.present || len(raw) > 1024 {
		return ErrInvalid
	}
	field.present = true
	field.raw = bytes.Clone(raw)
	return nil
}

func (artifact *ContentPackage) UnmarshalJSON(raw []byte) error {
	type packageWire ContentPackage
	var value packageWire
	wire := struct {
		*packageWire
		Site       contentPackageIdentityField `json:"source_site_id"`
		Repository contentPackageIdentityField `json:"source"`
	}{packageWire: &value}
	if err := jsonv2.Unmarshal(raw, &wire, jsonv2.RejectUnknownMembers(true)); err != nil {
		return err
	}
	switch value.Version {
	case 1, contentPackageVersion:
		if !wire.Site.present || wire.Repository.present || bytes.Equal(bytes.TrimSpace(wire.Site.raw), []byte("null")) {
			return ErrInvalid
		}
		if err := jsonv2.Unmarshal(wire.Site.raw, &value.SourceSiteID); err != nil {
			return err
		}
	case repositoryContentPackageVersion:
		if wire.Site.present || !wire.Repository.present || bytes.Equal(bytes.TrimSpace(wire.Repository.raw), []byte("null")) {
			return ErrInvalid
		}
		var sourceWire struct {
			Kind contentPackageIdentityField `json:"kind"`
			ID   contentPackageIdentityField `json:"id"`
		}
		if err := jsonv2.Unmarshal(wire.Repository.raw, &sourceWire, jsonv2.RejectUnknownMembers(true)); err != nil {
			return err
		}
		if !sourceWire.Kind.present || !sourceWire.ID.present {
			return ErrInvalid
		}
		value.Source = new(ContentPackageSource)
		if err := jsonv2.Unmarshal(sourceWire.Kind.raw, &value.Source.Kind); err != nil {
			return err
		}
		if err := jsonv2.Unmarshal(sourceWire.ID.raw, &value.Source.ID); err != nil {
			return err
		}
	default:
		return ErrInvalid
	}
	if !ContentPackage(value).validSource() {
		return ErrInvalid
	}
	*artifact = ContentPackage(value)
	return nil
}

func (artifact ContentPackage) validSource() bool {
	switch artifact.Version {
	case 1, contentPackageVersion:
		return artifact.SourceSiteID != uuid.Nil && artifact.Source == nil
	case repositoryContentPackageVersion:
		return artifact.SourceSiteID == uuid.Nil && artifact.Source != nil && artifact.Source.Kind == "repository" && artifact.Source.ID != uuid.Nil
	default:
		return false
	}
}

func (artifact ContentPackage) sourceIdentity() ContentPackageSource {
	if artifact.Source != nil {
		return *artifact.Source
	}
	return ContentPackageSource{Kind: "site", ID: artifact.SourceSiteID}
}

func (artifact ContentPackage) destinationID(site, entry uuid.UUID) uuid.UUID {
	source := artifact.sourceIdentity()
	if source.Kind == "site" {
		return uuid.NewSHA1(site, []byte("content-promotion:"+source.ID.String()+":"+entry.String()))
	}
	return uuid.NewSHA1(site, []byte("content-promotion:repository:"+source.ID.String()+":"+entry.String()))
}

// A fresh statement after the unique link write is essential. Under the native
// READ COMMITTED write transaction it sees the tombstone committed by a purge
// whose deletion the unique-key write waited for. Do not fold it into the write.
func (s *Store) repositoryPromotionRetired(ctx context.Context, tx *sql.Tx, site uuid.UUID, source ContentPackageSource, entry, target uuid.UUID) (bool, error) {
	var retired bool
	err := tx.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM content_purges WHERE site_id=? AND (content_id=? OR (source_kind=? AND source_id=? AND source_content_id=?)))"), s.id(site), s.id(target), source.Kind, s.id(source.ID), s.id(entry)).Scan(&retired)
	return retired, err
}
