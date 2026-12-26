package storage

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

type managementPublicDependency struct {
	binding extension.AggregateBinding
	id      uuid.UUID
	data    []byte
}

// ComputationInput copies only the authorized target and declared public inputs.
// Host deadlines and restore/dependency stamps remain private in the proposal.
func (p PreparedModuleManagement) ComputationInput() extension.ManagementInput {
	result := extension.ManagementInput{SiteID: p.authority.SiteID, ActorID: p.authority.ActorID, RecordID: p.request.RecordID, Payload: bytes.Clone(p.request.Payload), Current: p.Snapshot, PreparedAt: p.preparedAt, ExpiresAt: p.expiresAt}
	result.Current.PrivateData = bytes.Clone(result.Current.PrivateData)
	result.Current.PublicData = bytes.Clone(result.Current.PublicData)
	for _, dep := range p.publicDependencies {
		result.PublicRecords = append(result.PublicRecords, extension.ManagementPublicRecord{Aggregate: dep.binding.Spec.ID, RecordID: dep.id, PublicData: bytes.Clone(dep.data)})
	}
	return result
}

func (s *Store) PrepareModuleManagement(ctx context.Context, authority ModuleManagementAuthority, in ModuleManagementRequest, compiled extension.ModulePackage) (PreparedModuleManagement, error) {
	prepared, err := s.prepareModuleManagement(ctx, authority, in, compiled)
	if err != nil || prepared.Receipt != nil || len(prepared.binding.Spec.ReadPublicAggregates) == 0 {
		return prepared, err
	}
	registry, err := s.managementRegistry()
	if err != nil {
		return PreparedModuleManagement{}, err
	}
	candidate, known := registry.Management(in.Command)
	if !known || candidate.Package != compiled {
		return PreparedModuleManagement{}, ErrModulePackageMismatch
	}
	refs, err := registry.ManagementPublicReferences(ctx, in.Command, prepared.request.Payload)
	if err != nil {
		return PreparedModuleManagement{}, err
	}
	for _, ref := range refs {
		binding, ok := registry.Aggregate(ref.Aggregate)
		if !ok || binding.Owner != prepared.binding.Owner || binding.Package != compiled || binding.Spec.ID == prepared.binding.Aggregate.ID {
			return PreparedModuleManagement{}, ErrInvalid
		}
		prepared.publicDependencies = append(prepared.publicDependencies, managementPublicDependency{binding: binding, id: ref.RecordID})
	}
	// The selector ran after the initial authority transaction closed. Prepare
	// target and sources again under the original activation with global row locks.
	return withModuleAuthority(ctx, s, prepared.binding.Owner, prepared.activation, func(tx *sql.Tx, activation moduleActivation) (PreparedModuleManagement, error) {
		if err := s.requireManagementPackage(ctx, tx, prepared.binding.Owner, compiled); err != nil {
			return PreparedModuleManagement{}, err
		}
		if _, err := s.lockModuleCapabilityGrant(ctx, tx, authority, registry.ModuleAdminCapability(prepared.binding.Owner)); err != nil {
			return PreparedModuleManagement{}, err
		}
		target := extension.AggregateBinding{Owner: prepared.binding.Owner, Spec: prepared.binding.Aggregate, Package: compiled}
		receipt, err := s.readManagementReceipt(ctx, tx, target, authority, prepared.request, prepared.fingerprint)
		if err != nil {
			return PreparedModuleManagement{}, err
		}
		if receipt != nil {
			prepared.Receipt = receipt
			return prepared, nil
		}
		prepared.recovery, err = s.lockManagementRecovery(ctx, tx)
		if err != nil {
			return PreparedModuleManagement{}, err
		}
		if err := s.lockManagementRows(ctx, tx, &prepared, "prepare"); err != nil {
			return PreparedModuleManagement{}, err
		}
		snapshot, purged, err := s.readOwnedAggregate(ctx, tx, target, authority.SiteID, in.RecordID, false)
		if err != nil {
			return PreparedModuleManagement{}, err
		}
		if purged {
			return PreparedModuleManagement{}, ErrAggregatePurged
		}
		if snapshot.Version != in.ExpectedVersion {
			return PreparedModuleManagement{}, ErrConflict
		}
		prepared.Snapshot = snapshot
		prepared.preparedAt = s.now().UTC().Truncate(time.Second)
		prepared.expiresAt = prepared.preparedAt.Add(time.Duration(prepared.binding.Spec.ProposalLifetimeSeconds) * time.Second)
		return prepared, nil
	})
}

func (s *Store) lockManagementRecovery(ctx context.Context, tx *sql.Tx) (recoveryState, error) {
	return s.lockRuntimeRecovery(ctx, tx)
}

func (s *Store) lockRuntimeRecovery(ctx context.Context, tx *sql.Tx) (recoveryState, error) {
	var state recoveryState
	lock := " FOR SHARE"
	if s.engine != PostgreSQL {
		lock = " LOCK IN SHARE MODE"
	}
	err := tx.QueryRowContext(ctx, "SELECT site_id,cache_epoch,phase,runtime_digest FROM "+s.restoreTable()+" WHERE singleton=1"+lock).Scan(&state.site, &state.epoch, &state.phase, &state.runtimeDigest)
	if errors.Is(err, sql.ErrNoRows) {
		s.noteIssuerEpochProof(ctx, tx, state.epoch)
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if state.phase != "ready" || state.site == uuid.Nil || state.epoch == uuid.Nil {
		return state, ErrRestoreMaintenance
	}
	s.noteIssuerEpochProof(ctx, tx, state.epoch)
	return state, nil
}

// lockManagementRows orders the complete target/source set by physical table
// and UUID. A target is exclusive; source rows are shared. No callback runs here.
func (s *Store) lockManagementRows(ctx context.Context, tx *sql.Tx, p *PreparedModuleManagement, mode string) error {
	type row struct {
		table string
		id    uuid.UUID
		dep   int
	}
	target := extension.AggregateBinding{Owner: p.binding.Owner, Spec: p.binding.Aggregate, Package: p.binding.Package}
	rows := []row{{aggregateTable(target, false), p.request.RecordID, -1}}
	for index, dep := range p.publicDependencies {
		rows = append(rows, row{aggregateTable(dep.binding, false), dep.id, index})
	}
	slices.SortFunc(rows, func(a, b row) int {
		if c := cmp.Compare(a.table, b.table); c != 0 {
			return c
		}
		return bytes.Compare(a.id[:], b.id[:])
	})
	total := 0
	for _, r := range rows {
		lock := " FOR UPDATE"
		if r.dep >= 0 {
			lock = " FOR SHARE"
			if s.engine != PostgreSQL {
				lock = " LOCK IN SHARE MODE"
			}
		}
		if r.dep < 0 || mode == "locks" {
			var id uuid.UUID
			err := tx.QueryRowContext(ctx, s.bind("SELECT record_id FROM "+r.table+" WHERE site_id=? AND record_id=?"+lock), s.id(p.authority.SiteID), s.id(r.id)).Scan(&id)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if mode == "locks" && s.provisionHook != nil {
				if err := s.provisionHook("module-management:public-row:" + r.table); err != nil {
					return err
				}
			}
			continue
		}
		var data []byte
		var size int64
		var purged bool
		// Refuse oversized stored data without allocating it, including corrupt rows.
		query := "SELECT COALESCE(OCTET_LENGTH(public_data),0),CASE WHEN OCTET_LENGTH(public_data)<=? THEN public_data ELSE NULL END,purged FROM " + r.table + " WHERE site_id=? AND record_id=?" + lock
		err := tx.QueryRowContext(ctx, s.bind(query), extension.MaxAggregatePublicBytes, s.id(p.authority.SiteID), s.id(r.id)).Scan(&size, &data, &purged)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if purged || size < 2 || size > extension.MaxAggregatePublicBytes || len(data) != int(size) {
			return ErrConflict
		}
		canonical, err := extension.CanonicalManagementObject(data, extension.MaxAggregatePublicBytes)
		if err != nil || !bytes.Equal(canonical, data) {
			return ErrInvalid
		}
		total += len(data)
		if total > extension.MaxManagementPreparedBytes {
			return ErrInvalid
		}
		if mode == "compare" {
			if !bytes.Equal(data, p.publicDependencies[r.dep].data) {
				return ErrConflict
			}
		} else {
			p.publicDependencies[r.dep].data = bytes.Clone(data)
		}
	}
	return nil
}

func (s *Store) fenceManagementPublic(ctx context.Context, tx *sql.Tx, p PreparedModuleManagement, state recoveryState) error {
	if len(p.binding.Spec.ReadPublicAggregates) == 0 {
		return nil
	}
	now := s.now().UTC()
	if p.preparedAt.IsZero() || p.expiresAt.Sub(p.preparedAt) != time.Duration(p.binding.Spec.ProposalLifetimeSeconds)*time.Second || now.Before(p.preparedAt) || !now.Before(p.expiresAt) {
		return ErrConflict
	}
	if state != p.recovery {
		return ErrConflict
	}
	if len(p.publicDependencies) == 0 || len(p.publicDependencies) > extension.MaxManagementPublicReferences {
		return ErrInvalid
	}
	return s.lockManagementRows(ctx, tx, &p, "compare")
}
