package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

var (
	ErrModuleManagementForbidden = errors.New("module management requires an active unrestricted operator")
	ErrAggregatePurged           = errors.New("module aggregate identity was purged")
)

// ModuleManagementAuthority is prepared from a live HTTP session or explicit
// local operator command. SessionDigest must be supplied by HTTP callers.
type ModuleManagementAuthority struct {
	SiteID, ActorID uuid.UUID
	SessionDigest   *[32]byte
	// Optional legacy-compatible client preconditions, never permissions.
	ExpectedSiteID, ExpectedActorID uuid.UUID
	ExpectedGeneration              int64
}
type ModuleManagementRequest struct {
	Command         string          `json:"command,omitzero"`
	RecordID        uuid.UUID       `json:"record_id"`
	ExpectedVersion int64           `json:"expected_version"`
	RequestID       uuid.UUID       `json:"request_id"`
	Payload         json.RawMessage `json:"payload"`
}

// ModuleManagementReceipt contains no submitted, private or public record data.
type ModuleManagementReceipt struct {
	RequestID uuid.UUID               `json:"request_id"`
	RecordID  uuid.UUID               `json:"record_id"`
	Version   int64                   `json:"version"`
	Purged    bool                    `json:"purged"`
	Command   string                  `json:"command"`
	Package   extension.ModulePackage `json:"package"`
}

type PreparedModuleManagement struct {
	Snapshot              extension.AggregateSnapshot
	Receipt               *ModuleManagementReceipt
	authority             ModuleManagementAuthority
	request               ModuleManagementRequest
	binding               extension.ManagementBinding
	activation            moduleActivation
	fingerprint           string
	publicDependencies    []managementPublicDependency
	preparedAt, expiresAt time.Time
	recovery              recoveryState
}

func (s *Store) managementRegistry() (*extension.Registry, error) {
	r := s.referenceBlocks.Load()
	if r == nil {
		return nil, ErrInvalid
	}
	return r, nil
}

func (s *Store) lockModuleManagementGrant(ctx context.Context, tx *sql.Tx, in ModuleManagementAuthority) error {
	_, err := s.lockModuleCapabilityGrant(ctx, tx, in, string(CapSettings))
	return err
}

func (s *Store) lockModuleCapabilityGrant(ctx context.Context, tx *sql.Tx, in ModuleManagementAuthority, requiredCap string) (UserGrant, error) {
	if in.SiteID == uuid.Nil || in.ActorID == uuid.Nil {
		return UserGrant{}, ErrInvalid
	}
	conditioned := in.ExpectedGeneration != 0 || in.ExpectedSiteID != uuid.Nil || in.ExpectedActorID != uuid.Nil
	if conditioned && (in.ExpectedGeneration < 1 || in.ExpectedSiteID != in.SiteID || in.ExpectedActorID != in.ActorID) {
		return UserGrant{}, ErrConflict
	}
	var grant UserGrant
	var err error
	if in.SessionDigest != nil {
		grant, _, err = s.lockSessionGrant(ctx, tx, in.SiteID, in.ActorID, *in.SessionDigest)
	} else {
		grant, err = s.lockSiteUserGrant(ctx, tx, in.SiteID, in.ActorID)
	}
	if errors.Is(err, ErrNotFound) {
		return UserGrant{}, ErrModuleManagementForbidden
	}
	if err != nil {
		return UserGrant{}, err
	}
	if requiredCap == "" {
		return grant, nil
	}
	capReq := Capability(requiredCap)
	if capReq == CapSettings {
		if !grant.Access().Site(CapSettings) {
			return UserGrant{}, ErrModuleManagementForbidden
		}
		return grant, nil
	}
	if !grant.Access().Site(CapSettings) && !grant.Access().Anywhere(capReq) {
		return UserGrant{}, ErrModuleManagementForbidden
	}
	return grant, nil
}

func aggregateTable(binding extension.AggregateBinding, receipts bool) string {
	suffix := binding.Spec.Table
	if receipts {
		suffix = binding.Spec.Receipts
	}
	return extension.ModuleStoragePrefix(binding.Owner) + suffix
}

// The caller already holds this owner's shared module lock. Compare the exact
// computation package independently of mutable process registry expectations.
func (s *Store) requireManagementPackage(ctx context.Context, tx *sql.Tx, owner string, compiled extension.ModulePackage) error {
	state, err := s.installedModuleState(ctx, tx, owner, "")
	if err != nil {
		return err
	}
	if state.ModulePackage != compiled {
		return ErrModulePackageMismatch
	}
	return nil
}

func (s *Store) readOwnedAggregate(ctx context.Context, tx *sql.Tx, binding extension.AggregateBinding, site, id uuid.UUID, lock bool) (extension.AggregateSnapshot, bool, error) {
	result := extension.AggregateSnapshot{RecordID: id}
	var purged bool
	var private, public []byte
	query := "SELECT version,private_data,public_data,purged FROM " + aggregateTable(binding, false) + " WHERE site_id=? AND record_id=?"
	if lock {
		query += " FOR UPDATE"
	}
	err := tx.QueryRowContext(ctx, s.bind(query), s.id(site), s.id(id)).Scan(&result.Version, &private, &public, &purged)
	result.PrivateData, result.PublicData = private, public
	if errors.Is(err, sql.ErrNoRows) {
		return result, false, nil
	}
	if err != nil {
		return result, false, err
	}
	if result.Version < 1 {
		return result, false, ErrInvalid
	}
	if purged {
		if result.PrivateData != nil || result.PublicData != nil {
			return result, true, ErrInvalid
		}
		return result, true, nil
	}
	var validation error
	result.PrivateData, validation = extension.CanonicalManagementObject(result.PrivateData, extension.MaxAggregateBytes)
	if validation != nil {
		return result, false, ErrInvalid
	}
	result.PublicData, validation = extension.CanonicalManagementObject(result.PublicData, extension.MaxAggregatePublicBytes)
	if validation != nil {
		return result, false, ErrInvalid
	}
	return result, false, nil
}

// ReadOwnedAggregate is an authorized private operator read. There is no raw
// aggregate endpoint for public readers, projections or module consumers.
func (s *Store) ReadOwnedAggregate(ctx context.Context, authority ModuleManagementAuthority, aggregate string, id uuid.UUID, compiled extension.ModulePackage) (extension.AggregateSnapshot, error) {
	if id == uuid.Nil {
		return extension.AggregateSnapshot{}, ErrInvalid
	}
	r, err := s.managementRegistry()
	if err != nil {
		return extension.AggregateSnapshot{}, err
	}
	binding, ok := r.Aggregate(aggregate)
	if !ok {
		return extension.AggregateSnapshot{}, ErrNotFound
	}
	if binding.Package != compiled || !validModulePackage(compiled) {
		return extension.AggregateSnapshot{}, ErrModulePackageMismatch
	}
	if err := s.CheckReady(ctx); err != nil {
		return extension.AggregateSnapshot{}, err
	}
	if s.provisionHook != nil {
		if err := s.provisionHook("module-management:before-authority"); err != nil {
			return extension.AggregateSnapshot{}, err
		}
	}
	record, err := withModuleAuthority(ctx, s, binding.Owner, moduleActivation{}, func(tx *sql.Tx, activation moduleActivation) (extension.AggregateSnapshot, error) {
		if authority.ExpectedGeneration != 0 && authority.ExpectedGeneration != activation.generation {
			return extension.AggregateSnapshot{}, ErrConflict
		}
		if err := s.requireManagementPackage(ctx, tx, binding.Owner, compiled); err != nil {
			return extension.AggregateSnapshot{}, err
		}
		if _, err := s.lockModuleCapabilityGrant(ctx, tx, authority, r.ModuleAdminCapability(binding.Owner)); err != nil {
			return extension.AggregateSnapshot{}, err
		}
		record, purged, err := s.readOwnedAggregate(ctx, tx, binding, authority.SiteID, id, false)
		if err != nil {
			return record, err
		}
		if purged {
			return extension.AggregateSnapshot{}, ErrAggregatePurged
		}
		if record.Version == 0 {
			return record, ErrNotFound
		}
		return record, nil
	})
	if err != nil {
		return extension.AggregateSnapshot{}, err
	}
	if err := r.ValidateAggregate(ctx, aggregate, record); err != nil {
		return extension.AggregateSnapshot{}, ErrInvalid
	}
	return record, nil
}

func managementFingerprint(authority ModuleManagementAuthority, binding extension.ManagementBinding, in ModuleManagementRequest) (string, error) {
	data, err := json.Marshal(struct {
		Site, Actor      uuid.UUID
		Spec             extension.ManagementSpec
		AggregateVersion int
		Request          ModuleManagementRequest
	}{authority.SiteID, authority.ActorID, binding.Spec, binding.Aggregate.Version, in})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func (s *Store) readManagementReceipt(ctx context.Context, tx *sql.Tx, binding extension.AggregateBinding, authority ModuleManagementAuthority, request ModuleManagementRequest, fingerprint string) (*ModuleManagementReceipt, error) {
	var owner uuid.UUID
	var record uuid.UUID
	var digest string
	var raw []byte
	err := tx.QueryRowContext(ctx, s.bind("SELECT actor_id,record_id,fingerprint,receipt FROM "+aggregateTable(binding, true)+" WHERE site_id=? AND request_id=?"), s.id(authority.SiteID), s.id(request.RequestID)).Scan(&owner, &record, &digest, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if owner != authority.ActorID || digest != fingerprint {
		return nil, ErrConflict
	}
	var receipt ModuleManagementReceipt
	if len(raw) > 4096 || extension.DecodeManagementData(raw, &receipt) != nil || !validManagementReceipt(receipt) || receipt.RequestID != request.RequestID || record != request.RecordID || receipt.RecordID != request.RecordID || receipt.Command != request.Command || receipt.Package.ID != binding.Owner {
		return nil, ErrInvalid
	}
	return &receipt, nil
}

// PrepareModuleManagement releases every SQL lock before native computation.
func (s *Store) prepareModuleManagement(ctx context.Context, authority ModuleManagementAuthority, in ModuleManagementRequest, compiled extension.ModulePackage) (PreparedModuleManagement, error) {
	var result PreparedModuleManagement
	if in.RecordID == uuid.Nil || in.RequestID == uuid.Nil || in.ExpectedVersion < 0 || in.ExpectedVersion == math.MaxInt64 {
		return result, ErrInvalid
	}
	r, err := s.managementRegistry()
	if err != nil {
		return result, err
	}
	binding, ok := r.Management(in.Command)
	if !ok {
		return result, ErrNotFound
	}
	if binding.Package != compiled || !validModulePackage(compiled) {
		return result, ErrModulePackageMismatch
	}
	in.Payload, err = extension.CanonicalManagementObject(in.Payload, extension.MaxAggregateBytes)
	if err != nil {
		return result, ErrInvalid
	}
	fingerprint, err := managementFingerprint(authority, binding, in)
	if err != nil {
		return result, err
	}
	if err := s.CheckReady(ctx); err != nil {
		return result, err
	}
	if s.provisionHook != nil {
		if err := s.provisionHook("module-management:before-authority"); err != nil {
			return result, err
		}
	}
	return withModuleAuthority(ctx, s, binding.Owner, moduleActivation{}, func(tx *sql.Tx, activation moduleActivation) (PreparedModuleManagement, error) {
		if authority.ExpectedGeneration != 0 && authority.ExpectedGeneration != activation.generation {
			return result, ErrConflict
		}
		if err := s.requireManagementPackage(ctx, tx, binding.Owner, compiled); err != nil {
			return PreparedModuleManagement{}, err
		}
		prepared := PreparedModuleManagement{authority: authority, request: in, binding: binding, activation: activation, fingerprint: fingerprint}
		if authority.SessionDigest != nil {
			digest := *authority.SessionDigest
			prepared.authority.SessionDigest = &digest
		}
		if _, err := s.lockModuleCapabilityGrant(ctx, tx, authority, r.ModuleAdminCapability(binding.Owner)); err != nil {
			return prepared, err
		}
		aggregate := extension.AggregateBinding{Owner: binding.Owner, Spec: binding.Aggregate}
		prepared.Receipt, err = s.readManagementReceipt(ctx, tx, aggregate, authority, in, fingerprint)
		if err != nil || prepared.Receipt != nil {
			return prepared, err
		}
		var purged bool
		prepared.Snapshot, purged, err = s.readOwnedAggregate(ctx, tx, aggregate, authority.SiteID, in.RecordID, false)
		if err != nil {
			return prepared, err
		}
		if purged || prepared.Snapshot.Version != in.ExpectedVersion {
			prepared.Receipt, err = s.readManagementReceipt(ctx, tx, aggregate, authority, in, fingerprint)
			if err != nil || prepared.Receipt != nil {
				return prepared, err
			}
		}
		if purged {
			return prepared, ErrAggregatePurged
		}
		if prepared.Snapshot.Version != in.ExpectedVersion {
			return prepared, ErrConflict
		}
		return prepared, nil
	})
}

// CommitModuleManagement fences a proposal against live actor/module authority
// and the exact original record version. Only metadata is retained in receipts.
func (s *Store) CommitModuleManagement(ctx context.Context, prepared PreparedModuleManagement, change extension.AggregateChange) (ModuleManagementReceipt, error) {
	var zero ModuleManagementReceipt
	if prepared.activation.owner == "" || prepared.request.RequestID == uuid.Nil {
		return zero, ErrInvalid
	}
	if err := s.CheckReady(ctx); err != nil {
		return zero, err
	}
	registry, registryErr := s.managementRegistry()
	if registryErr != nil {
		return zero, registryErr
	}
	aggregateBinding, known := registry.Aggregate(prepared.binding.Aggregate.ID)
	if !known || aggregateBinding.Package != prepared.binding.Package || aggregateBinding.Spec != prepared.binding.Aggregate {
		return zero, ErrModulePackageMismatch
	}
	if change.Purge {
		if len(change.PrivateData) > 0 || len(change.PublicData) > 0 || prepared.request.ExpectedVersion == 0 {
			return zero, ErrInvalid
		}
	} else {
		var err error
		change.PrivateData, err = extension.CanonicalManagementObject(change.PrivateData, extension.MaxAggregateBytes)
		if err != nil {
			return zero, ErrInvalid
		}
		change.PublicData, err = extension.CanonicalManagementObject(change.PublicData, extension.MaxAggregatePublicBytes)
		if err != nil {
			return zero, ErrInvalid
		}
		if err := registry.ValidateAggregate(ctx, prepared.binding.Aggregate.ID, extension.AggregateSnapshot{RecordID: prepared.request.RecordID, Version: prepared.request.ExpectedVersion + 1, PrivateData: change.PrivateData, PublicData: change.PublicData, PreparedAt: prepared.preparedAt, ExpiresAt: prepared.expiresAt}); err != nil {
			return zero, ErrInvalid
		}
	}
	var result ModuleManagementReceipt
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		result, err = withModuleAuthority(ctx, s, prepared.binding.Owner, prepared.activation, func(tx *sql.Tx, activation moduleActivation) (ModuleManagementReceipt, error) {
			if prepared.authority.ExpectedGeneration != 0 && prepared.authority.ExpectedGeneration != activation.generation {
				return zero, ErrConflict
			}
			if err := s.requireManagementPackage(ctx, tx, prepared.binding.Owner, prepared.binding.Package); err != nil {
				return zero, err
			}
			authority, in := prepared.authority, prepared.request
			if _, err := s.lockModuleCapabilityGrant(ctx, tx, authority, registry.ModuleAdminCapability(prepared.binding.Owner)); err != nil {
				return zero, err
			}
			aggregate := extension.AggregateBinding{Owner: prepared.binding.Owner, Spec: prepared.binding.Aggregate}
			prior, err := s.readManagementReceipt(ctx, tx, aggregate, authority, in, prepared.fingerprint)
			if err != nil {
				return zero, err
			}
			if prior != nil {
				return *prior, nil
			}
			var lockedRecovery recoveryState
			if len(prepared.publicDependencies) > 0 {
				lockedRecovery, err = s.lockManagementRecovery(ctx, tx)
				if err != nil {
					return zero, err
				}
				if s.provisionHook != nil {
					if err := s.provisionHook("module-management:before-public-locks"); err != nil {
						return zero, err
					}
				}
				if err := s.lockManagementRows(ctx, tx, &prepared, "locks"); err != nil {
					return zero, err
				}
			}
			current, purged, err := s.readOwnedAggregate(ctx, tx, aggregate, authority.SiteID, in.RecordID, true)
			if err != nil {
				return zero, err
			}
			// A contender may have completed the same request while this caller
			// waited for the record lock; receipt replay wins over stale state.
			prior, err = s.readManagementReceipt(ctx, tx, aggregate, authority, in, prepared.fingerprint)
			if err != nil {
				return zero, err
			}
			if prior != nil {
				return *prior, nil
			}
			if err := s.fenceManagementPublic(ctx, tx, prepared, lockedRecovery); err != nil {
				return zero, err
			}
			if purged {
				return zero, ErrAggregatePurged
			}
			if current.Version != in.ExpectedVersion {
				return zero, ErrConflict
			}
			return s.writeOwnedAggregate(ctx, tx, aggregate, authority, in, prepared.fingerprint, change)
		})
		if !uniqueViolation(err) {
			break
		}
	}
	return result, err
}

// writeOwnedAggregate stores the next record version and its metadata receipt
// for management commands and module jobs alike. The caller holds the record
// lock, has found no receipt for the request and has checked the version.
func (s *Store) writeOwnedAggregate(ctx context.Context, tx *sql.Tx, aggregate extension.AggregateBinding, authority ModuleManagementAuthority, in ModuleManagementRequest, fingerprint string, change extension.AggregateChange) (ModuleManagementReceipt, error) {
	var private, public any
	if !change.Purge {
		private, public = string(change.PrivateData), string(change.PublicData)
	}
	version := in.ExpectedVersion + 1
	var err error
	if in.ExpectedVersion == 0 {
		_, err = tx.ExecContext(ctx, s.bind("INSERT INTO "+aggregateTable(aggregate, false)+" (site_id,record_id,version,last_request_id,private_data,public_data,purged) VALUES (?,?,?,?,?,?,?)"), s.id(authority.SiteID), s.id(in.RecordID), version, s.id(in.RequestID), private, public, change.Purge)
	} else {
		_, err = tx.ExecContext(ctx, s.bind("UPDATE "+aggregateTable(aggregate, false)+" SET version=?,last_request_id=?,private_data=?,public_data=?,purged=? WHERE site_id=? AND record_id=?"), version, s.id(in.RequestID), private, public, change.Purge, s.id(authority.SiteID), s.id(in.RecordID))
	}
	if err != nil {
		return ModuleManagementReceipt{}, err
	}
	if s.provisionHook != nil {
		if err := s.provisionHook("module-management:after-record"); err != nil {
			return ModuleManagementReceipt{}, err
		}
	}
	pkg, err := s.installedModuleState(ctx, tx, aggregate.Owner, "")
	if err != nil {
		return ModuleManagementReceipt{}, err
	}
	receipt := ModuleManagementReceipt{RequestID: in.RequestID, RecordID: in.RecordID, Version: version, Purged: change.Purge, Command: in.Command, Package: pkg.ModulePackage}
	_, err = tx.ExecContext(ctx, s.bind("INSERT INTO "+aggregateTable(aggregate, true)+" (site_id,request_id,record_id,actor_id,fingerprint,receipt) VALUES (?,?,?,?,?,?)"), s.id(authority.SiteID), s.id(in.RequestID), s.id(in.RecordID), s.id(authority.ActorID), fingerprint, string(rawPromotionValue(receipt)))
	return receipt, err
}

func validManagementReceipt(receipt ModuleManagementReceipt) bool {
	return receipt.RequestID != uuid.Nil && receipt.RecordID != uuid.Nil && receipt.Version > 0 && validModulePackage(receipt.Package) && len(receipt.Command) <= 64 && moduleActionID.MatchString(receipt.Command)
}
