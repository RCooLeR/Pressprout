package storage

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

// AggregateListPage contains bounded internal snapshots; callers must not expose private data.
type AggregateListPage struct {
	Records    []extension.AggregateSnapshot
	After      uuid.UUID
	More       bool
	Generation int64
}

func (s *Store) ListOwnedAggregates(ctx context.Context, authority ModuleManagementAuthority, aggregate string, after uuid.UUID, limit int, compiled extension.ModulePackage) (AggregateListPage, error) {
	var empty AggregateListPage
	if limit < 1 || limit > 10 {
		return empty, ErrInvalid
	}
	registry, err := s.managementRegistry()
	if err != nil {
		return empty, err
	}
	binding, ok := registry.Aggregate(aggregate)
	if !ok {
		return empty, ErrNotFound
	}
	if binding.Package != compiled || !validModulePackage(compiled) {
		return empty, ErrModulePackageMismatch
	}
	if err := s.CheckReady(ctx); err != nil {
		return empty, err
	}
	page, err := withModuleAuthority(ctx, s, binding.Owner, moduleActivation{}, func(tx *sql.Tx, activation moduleActivation) (AggregateListPage, error) {
		result := AggregateListPage{Records: []extension.AggregateSnapshot{}, Generation: activation.generation}
		if authority.ExpectedGeneration != 0 && authority.ExpectedGeneration != activation.generation {
			return empty, ErrConflict
		}
		if err := s.requireManagementPackage(ctx, tx, binding.Owner, compiled); err != nil {
			return empty, err
		}
		if _, err := s.lockModuleCapabilityGrant(ctx, tx, authority, registry.ModuleAdminCapability(binding.Owner)); err != nil {
			return empty, err
		}
		query := "SELECT record_id,version,private_data,public_data,purged FROM " + aggregateTable(binding, false) + " WHERE site_id=?"
		args := []any{s.id(authority.SiteID)}
		if after != uuid.Nil {
			query += " AND record_id>?"
			args = append(args, s.id(after))
		}
		query += " ORDER BY record_id LIMIT ?"
		args = append(args, limit+1)
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return empty, err
		}
		defer rows.Close()
		n := 0
		for rows.Next() {
			var record extension.AggregateSnapshot
			var purged bool
			var private, public []byte
			if err := rows.Scan(&record.RecordID, &record.Version, &private, &public, &purged); err != nil {
				return empty, err
			}
			record.PrivateData, record.PublicData = private, public
			if n == limit {
				result.More = true
				break
			}
			n++
			if record.RecordID == uuid.Nil || record.Version < 1 {
				return empty, ErrInvalid
			}
			result.After = record.RecordID
			if purged {
				if record.PrivateData != nil || record.PublicData != nil {
					return empty, ErrInvalid
				}
				continue
			}
			record.PrivateData, err = extension.CanonicalManagementObject(record.PrivateData, extension.MaxAggregateBytes)
			if err != nil {
				return empty, ErrInvalid
			}
			record.PublicData, err = extension.CanonicalManagementObject(record.PublicData, extension.MaxAggregatePublicBytes)
			if err != nil {
				return empty, ErrInvalid
			}
			result.Records = append(result.Records, record)
		}
		if err := rows.Err(); err != nil {
			return empty, err
		}
		return result, nil
	})
	if err != nil {
		return empty, err
	}
	for _, record := range page.Records {
		if err := registry.ValidateAggregate(ctx, aggregate, record); err != nil {
			return empty, ErrInvalid
		}
	}
	return page, nil
}
