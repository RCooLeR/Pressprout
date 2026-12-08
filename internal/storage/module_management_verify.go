package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

const moduleAggregateVerificationPage = 64

type aggregateVerificationRecord struct {
	site, lastRequest           uuid.UUID
	data                        extension.AggregateSnapshot
	purged                      bool
	privateLength, publicLength sql.NullInt64
	receipt                     aggregateVerificationReceipt
}

type aggregateVerificationReceipt struct {
	site, request, record, actor uuid.UUID
	fingerprint                  string
	raw                          []byte
	currentVersion               sql.NullInt64
	currentPurged                sql.NullBool
	currentRequest               uuid.NullUUID
}

func verifiedAggregateReceipt(binding extension.AggregateBinding, row aggregateVerificationReceipt) (ModuleManagementReceipt, error) {
	var receipt ModuleManagementReceipt
	if row.site == uuid.Nil || row.request == uuid.Nil || row.record == uuid.Nil || row.actor == uuid.Nil || !promotionHash(row.fingerprint) || len(row.raw) == 0 || len(row.raw) > 4096 || extension.DecodeManagementData(row.raw, &receipt) != nil || !validManagementReceipt(receipt) || receipt.RequestID != row.request || receipt.RecordID != row.record || receipt.Package.ID != binding.Owner || !strings.HasPrefix(receipt.Command, binding.Owner+".") {
		return receipt, errors.New("invalid owned aggregate metadata receipt")
	}
	return receipt, nil
}

// VerifyModuleAggregates uses bounded keyset pages and indexed metadata joins.
// No SQL cursor or transaction is held while trusted validators execute. A
// compiled optional module without an installation record has no data authority.
func (s *Store) VerifyModuleAggregates(ctx context.Context, registry *extension.Registry) error {
	if registry == nil {
		return ErrInvalid
	}
	for _, manifest := range registry.Manifests() {
		if len(manifest.Aggregates) == 0 {
			continue
		}
		state, err := s.installedModuleState(ctx, s.db, manifest.ID, "")
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if !validModulePackage(state.ModulePackage) {
			return ErrModulePackageMismatch
		}
		for _, spec := range manifest.Aggregates {
			expected, known := registry.Aggregate(spec.ID)
			if !known || expected.Package != state.ModulePackage {
				return ErrModulePackageMismatch
			}
			binding := extension.AggregateBinding{Owner: manifest.ID, Spec: spec}
			var afterSite, afterRecord uuid.UUID
			started := false
			for {
				page, err := s.aggregateVerificationRecords(ctx, binding, afterSite, afterRecord, started)
				if err != nil {
					return err
				}
				if len(page) == 0 {
					break
				}
				current, err := s.installedModuleState(ctx, s.db, manifest.ID, "")
				if err != nil {
					return err
				}
				if current.ModulePackage != expected.Package {
					return ErrModulePackageMismatch
				}
				for _, row := range page {
					if row.site == uuid.Nil || row.data.RecordID == uuid.Nil || row.lastRequest == uuid.Nil || row.data.Version < 1 {
						return errors.New("invalid owned aggregate identity")
					}
					receipt, err := verifiedAggregateReceipt(binding, row.receipt)
					if err != nil {
						return err
					}
					if receipt.RequestID != row.lastRequest || receipt.RecordID != row.data.RecordID || receipt.Version != row.data.Version || receipt.Purged != row.purged {
						return errors.New("aggregate latest receipt disagrees with retained identity or tombstone")
					}
					if row.purged {
						if row.privateLength.Valid || row.publicLength.Valid {
							return errors.New("purged aggregate retains data")
						}
					} else {
						if !row.privateLength.Valid || row.privateLength.Int64 > extension.MaxAggregateBytes || !row.publicLength.Valid || row.publicLength.Int64 > extension.MaxAggregatePublicBytes {
							return errors.New("owned aggregate exceeds its data bounds")
						}
						if err := registry.ValidateAggregate(ctx, spec.ID, row.data); err != nil {
							return errors.New("invalid typed aggregate or public projection")
						}
					}
				}
				last := page[len(page)-1]
				afterSite, afterRecord, started = last.site, last.data.RecordID, true
			}
			var afterRequest uuid.UUID
			afterSite, started = uuid.Nil, false
			for {
				page, err := s.aggregateVerificationReceipts(ctx, binding, afterSite, afterRequest, started)
				if err != nil {
					return err
				}
				if len(page) == 0 {
					break
				}
				for _, row := range page {
					receipt, err := verifiedAggregateReceipt(binding, row)
					if err != nil {
						return err
					}
					if !row.currentVersion.Valid || row.currentVersion.Int64 < receipt.Version || !row.currentPurged.Valid || !row.currentRequest.Valid {
						return errors.New("aggregate receipt references a missing or regressed record")
					}
					latest := row.currentVersion.Int64 == receipt.Version && row.currentRequest.UUID == receipt.RequestID
					if receipt.Version == row.currentVersion.Int64 && (!latest || receipt.Purged != row.currentPurged.Bool) {
						return errors.New("aggregate receipt disagrees with its current record")
					}
					if receipt.Purged && (!latest || !row.currentPurged.Bool) {
						return errors.New("a purged aggregate identity was resurrected after its purge receipt")
					}
				}
				last := page[len(page)-1]
				afterSite, afterRequest, started = last.site, last.request, true
			}
		}
	}
	return nil
}

func (s *Store) aggregateVerificationRecords(ctx context.Context, binding extension.AggregateBinding, afterSite, afterRecord uuid.UUID, started bool) ([]aggregateVerificationRecord, error) {
	query := `SELECT r.site_id,r.record_id,r.version,r.last_request_id,r.purged,
		OCTET_LENGTH(r.private_data),CASE WHEN OCTET_LENGTH(r.private_data)<=65536 THEN r.private_data ELSE NULL END,
		OCTET_LENGTH(r.public_data),CASE WHEN OCTET_LENGTH(r.public_data)<=16384 THEN r.public_data ELSE NULL END,
		q.request_id,q.record_id,q.actor_id,q.fingerprint,CASE WHEN OCTET_LENGTH(q.receipt)<=4096 THEN q.receipt ELSE NULL END
		FROM ` + aggregateTable(binding, false) + ` r LEFT JOIN ` + aggregateTable(binding, true) + ` q ON q.site_id=r.site_id AND q.request_id=r.last_request_id`
	var args []any
	if started {
		query += ` WHERE (r.site_id>? OR (r.site_id=? AND r.record_id>?))`
		args = []any{s.id(afterSite), s.id(afterSite), s.id(afterRecord)}
	}
	query += ` ORDER BY r.site_id,r.record_id LIMIT 64`
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := make([]aggregateVerificationRecord, 0, moduleAggregateVerificationPage)
	for rows.Next() {
		var row aggregateVerificationRecord
		var private, public []byte
		var receiptRequest, receiptRecord, actor uuid.NullUUID
		var fingerprint sql.NullString
		if err := rows.Scan(&row.site, &row.data.RecordID, &row.data.Version, &row.lastRequest, &row.purged, &row.privateLength, &private, &row.publicLength, &public, &receiptRequest, &receiptRecord, &actor, &fingerprint, &row.receipt.raw); err != nil {
			return nil, err
		}
		row.data.PrivateData, row.data.PublicData = private, public
		row.receipt.site, row.receipt.request, row.receipt.record, row.receipt.actor, row.receipt.fingerprint = row.site, receiptRequest.UUID, receiptRecord.UUID, actor.UUID, fingerprint.String
		page = append(page, row)
	}
	return page, rows.Err()
}

func (s *Store) aggregateVerificationReceipts(ctx context.Context, binding extension.AggregateBinding, afterSite, afterRequest uuid.UUID, started bool) ([]aggregateVerificationReceipt, error) {
	query := `SELECT q.site_id,q.request_id,q.record_id,q.actor_id,q.fingerprint,
		CASE WHEN OCTET_LENGTH(q.receipt)<=4096 THEN q.receipt ELSE NULL END,r.version,r.purged,r.last_request_id
		FROM ` + aggregateTable(binding, true) + ` q LEFT JOIN ` + aggregateTable(binding, false) + ` r ON r.site_id=q.site_id AND r.record_id=q.record_id`
	var args []any
	if started {
		query += ` WHERE (q.site_id>? OR (q.site_id=? AND q.request_id>?))`
		args = []any{s.id(afterSite), s.id(afterSite), s.id(afterRequest)}
	}
	query += ` ORDER BY q.site_id,q.request_id LIMIT 64`
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := make([]aggregateVerificationReceipt, 0, moduleAggregateVerificationPage)
	for rows.Next() {
		var row aggregateVerificationReceipt
		if err := rows.Scan(&row.site, &row.request, &row.record, &row.actor, &row.fingerprint, &row.raw, &row.currentVersion, &row.currentPurged, &row.currentRequest); err != nil {
			return nil, err
		}
		page = append(page, row)
	}
	return page, rows.Err()
}
