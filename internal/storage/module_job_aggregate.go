package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"

	"github.com/RCooLeR/Pressprout/pkg/extension"
	"github.com/google/uuid"
)

// ErrModuleJobRefused reports a job aggregate call outside the job's declared
// scope or after the run lost the lease it was issued under.
var ErrModuleJobRefused = errors.New("module job aggregate scope or lease refused")

// ModuleJobAuthority identifies one leased run of a declared module job. The
// host builds it from the claimed job; modules never receive the lease token.
// Dispatch or the first successful call pins the module activation, so a disable and
// re-enable cycle during the run refuses its later calls. It is not safe for
// concurrent use.
type ModuleJobAuthority struct {
	SiteID, JobID, LeaseToken uuid.UUID
	Job                       string
	activation                moduleActivation
}

func (job BackgroundJob) ModuleAuthority(id string) ModuleJobAuthority {
	return ModuleJobAuthority{SiteID: job.SiteID, JobID: job.JobID, LeaseToken: job.LeaseToken, Job: id, activation: job.activation}
}

func (s *Store) moduleJobAggregate(authority *ModuleJobAuthority, aggregate string) (*extension.Registry, extension.AggregateBinding, error) {
	if authority == nil || authority.SiteID == uuid.Nil || authority.JobID == uuid.Nil || authority.LeaseToken == uuid.Nil || authority.Job == "" {
		return nil, extension.AggregateBinding{}, ErrInvalid
	}
	registry, err := s.managementRegistry()
	if err != nil {
		return nil, extension.AggregateBinding{}, err
	}
	binding, ok := registry.JobAggregate(authority.Job, aggregate)
	if !ok {
		return nil, extension.AggregateBinding{}, ErrModuleJobRefused
	}
	if !validModulePackage(binding.Package) {
		return nil, extension.AggregateBinding{}, ErrModulePackageMismatch
	}
	return registry, binding, nil
}

// withModuleJobAuthority runs use after rechecking the enabled module, its
// exact installed package, the pinned activation and the job's live lease.
func withModuleJobAuthority[T any](ctx context.Context, s *Store, authority *ModuleJobAuthority, binding extension.AggregateBinding, use func(*sql.Tx) (T, error)) (T, error) {
	var zero T
	if err := s.CheckReady(ctx); err != nil {
		return zero, err
	}
	result, err := withModuleAuthority(ctx, s, binding.Owner, authority.activation, func(tx *sql.Tx, activation moduleActivation) (T, error) {
		if err := s.requireManagementPackage(ctx, tx, binding.Owner, binding.Package); err != nil {
			return zero, err
		}
		if err := s.lockModuleJobLease(ctx, tx, *authority); err != nil {
			return zero, err
		}
		result, err := use(tx)
		if err == nil {
			authority.activation = activation
		}
		return result, err
	})
	return result, err
}

// lockModuleJobLease shares the job row lock until commit, so the lease cannot
// be renewed away, claimed by another worker or settled underneath the change.
func (s *Store) lockModuleJobLease(ctx context.Context, tx *sql.Tx, authority ModuleJobAuthority) error {
	now, err := s.outboxNow(ctx, tx)
	if err != nil {
		return err
	}
	lock := " FOR SHARE"
	if s.engine != PostgreSQL {
		lock = " LOCK IN SHARE MODE"
	}
	var job string
	err = tx.QueryRowContext(ctx, s.bind("SELECT job_type FROM background_jobs WHERE site_id=? AND job_id=? AND state='leased' AND lease_token=? AND lease_expires_at>?"+lock),
		s.id(authority.SiteID), s.id(authority.JobID), s.id(authority.LeaseToken), now).Scan(&job)
	if errors.Is(err, sql.ErrNoRows) || err == nil && job != authority.Job {
		return ErrModuleJobRefused
	}
	return err
}

// ReadModuleJobAggregate reads one record of an aggregate the job declares.
// An absent record has version zero. Private data is returned only to the
// owning module's own job, as management commands receive it.
func (s *Store) ReadModuleJobAggregate(ctx context.Context, authority *ModuleJobAuthority, aggregate string, id uuid.UUID) (extension.AggregateSnapshot, error) {
	if id == uuid.Nil {
		return extension.AggregateSnapshot{}, ErrInvalid
	}
	registry, binding, err := s.moduleJobAggregate(authority, aggregate)
	if err != nil {
		return extension.AggregateSnapshot{}, err
	}
	record, err := withModuleJobAuthority(ctx, s, authority, binding, func(tx *sql.Tx) (extension.AggregateSnapshot, error) {
		record, purged, err := s.readOwnedAggregate(ctx, tx, binding, authority.SiteID, id, false)
		if err != nil {
			return extension.AggregateSnapshot{}, err
		}
		if purged {
			return extension.AggregateSnapshot{}, ErrAggregatePurged
		}
		return record, nil
	})
	if err != nil {
		return extension.AggregateSnapshot{}, err
	}
	if record.Version > 0 {
		if err := registry.ValidateAggregate(ctx, aggregate, record); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return extension.AggregateSnapshot{}, ctxErr
			}
			return extension.AggregateSnapshot{}, ErrInvalid
		}
	}
	return record, nil
}

// ApplyModuleJobAggregate validates one job change outside SQL, then commits
// the record and its metadata receipt atomically under the job's system
// identity. It shares versioning, purge tombstones and receipts with
// CommitModuleManagement; a receipt's command is the job ID.
func (s *Store) ApplyModuleJobAggregate(ctx context.Context, authority *ModuleJobAuthority, in extension.JobAggregateChange) (ModuleManagementReceipt, error) {
	var zero ModuleManagementReceipt
	if in.RecordID == uuid.Nil || in.RequestID == uuid.Nil || in.ExpectedVersion < 0 || in.ExpectedVersion == math.MaxInt64 {
		return zero, ErrInvalid
	}
	registry, binding, err := s.moduleJobAggregate(authority, in.Aggregate)
	if err != nil {
		return zero, err
	}
	change := in.Change
	if change.Purge {
		if len(change.PrivateData) > 0 || len(change.PublicData) > 0 || in.ExpectedVersion == 0 {
			return zero, ErrInvalid
		}
		change.PrivateData, change.PublicData = nil, nil
	} else {
		if change.PrivateData, err = extension.CanonicalManagementObject(change.PrivateData, extension.MaxAggregateBytes); err != nil {
			return zero, ErrInvalid
		}
		if change.PublicData, err = extension.CanonicalManagementObject(change.PublicData, extension.MaxAggregatePublicBytes); err != nil {
			return zero, ErrInvalid
		}
		if err := registry.ValidateAggregate(ctx, in.Aggregate, extension.AggregateSnapshot{RecordID: in.RecordID, Version: in.ExpectedVersion + 1, PrivateData: change.PrivateData, PublicData: change.PublicData}); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return zero, ctxErr
			}
			return zero, ErrInvalid
		}
	}
	actor := ModuleManagementAuthority{SiteID: authority.SiteID, ActorID: extension.JobActorID(authority.Job)}
	request := ModuleManagementRequest{Command: authority.Job, RecordID: in.RecordID, ExpectedVersion: in.ExpectedVersion, RequestID: in.RequestID}
	fingerprint, err := moduleJobFingerprint(*authority, binding, request, change)
	if err != nil {
		return zero, err
	}
	var result ModuleManagementReceipt
	for attempt := 0; attempt < 2; attempt++ {
		result, err = withModuleJobAuthority(ctx, s, authority, binding, func(tx *sql.Tx) (ModuleManagementReceipt, error) {
			prior, err := s.readManagementReceipt(ctx, tx, binding, actor, request, fingerprint)
			if err != nil || prior != nil {
				return derefReceipt(prior), err
			}
			current, purged, err := s.readOwnedAggregate(ctx, tx, binding, authority.SiteID, in.RecordID, true)
			if err != nil {
				return zero, err
			}
			// A concurrent run of the same request may have committed while
			// this one waited for the record lock; its receipt wins.
			prior, err = s.readManagementReceipt(ctx, tx, binding, actor, request, fingerprint)
			if err != nil || prior != nil {
				return derefReceipt(prior), err
			}
			if purged {
				return zero, ErrAggregatePurged
			}
			if current.Version != in.ExpectedVersion {
				return zero, ErrConflict
			}
			return s.writeOwnedAggregate(ctx, tx, binding, actor, request, fingerprint, change)
		})
		if !uniqueViolation(err) {
			break
		}
	}
	return result, err
}

func derefReceipt(receipt *ModuleManagementReceipt) ModuleManagementReceipt {
	if receipt == nil {
		return ModuleManagementReceipt{}
	}
	return *receipt
}

// moduleJobFingerprint binds a request ID to the exact change, so a replay
// returns the first receipt and a different change under it conflicts.
func moduleJobFingerprint(authority ModuleJobAuthority, binding extension.AggregateBinding, request ModuleManagementRequest, change extension.AggregateChange) (string, error) {
	data, err := json.Marshal(struct {
		Site      uuid.UUID
		Job       string
		Aggregate extension.AggregateSpec
		Request   ModuleManagementRequest
		Purge     bool
		Private   json.RawMessage
		Public    json.RawMessage
	}{authority.SiteID, authority.Job, binding.Spec, request, change.Purge, change.PrivateData, change.PublicData})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
