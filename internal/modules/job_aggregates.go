package modules

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

// jobAggregates is the extension.JobAggregates writer of one leased job run.
// It holds the lease token the module never sees, serializes the run's calls
// and refuses every call once the handler has returned.
type jobAggregates struct {
	store     *storage.Store
	mu        sync.Mutex
	authority storage.ModuleJobAuthority
	closed    atomic.Bool
}

func newJobAggregates(store *storage.Store, job storage.BackgroundJob, id string) *jobAggregates {
	return &jobAggregates{store: store, authority: storage.ModuleJobAuthority{SiteID: job.SiteID, JobID: job.JobID, LeaseToken: job.LeaseToken, Job: id}}
}

func (w *jobAggregates) Read(ctx context.Context, aggregate string, record uuid.UUID) (extension.AggregateSnapshot, error) {
	if w.closed.Load() {
		return extension.AggregateSnapshot{}, extension.ErrAggregateRefused
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	snapshot, err := w.store.ReadModuleJobAggregate(ctx, &w.authority, aggregate, record)
	return snapshot, jobAggregateError(err)
}

func (w *jobAggregates) Apply(ctx context.Context, change extension.JobAggregateChange) (extension.JobAggregateReceipt, error) {
	if w.closed.Load() {
		return extension.JobAggregateReceipt{}, extension.ErrAggregateRefused
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	receipt, err := w.store.ApplyModuleJobAggregate(ctx, &w.authority, change)
	if err != nil {
		return extension.JobAggregateReceipt{}, jobAggregateError(err)
	}
	return extension.JobAggregateReceipt{RequestID: receipt.RequestID, RecordID: receipt.RecordID, Version: receipt.Version, Purged: receipt.Purged}, nil
}

func (w *jobAggregates) close() {
	w.closed.Store(true)
}

// jobAggregateError maps storage outcomes to the extension's stable errors.
// Transient failures, such as restore maintenance or a lost connection, keep
// their own error so the job is retried.
func jobAggregateError(err error) error {
	switch {
	case err == nil:
		return nil
	// A package mismatch is also a storage conflict; it is a refusal here.
	case errors.Is(err, storage.ErrModuleJobRefused), errors.Is(err, storage.ErrModuleDisabled), errors.Is(err, storage.ErrModulePackageMismatch):
		return extension.ErrAggregateRefused
	case errors.Is(err, storage.ErrConflict):
		return extension.ErrAggregateConflict
	case errors.Is(err, storage.ErrAggregatePurged):
		return extension.ErrAggregatePurged
	case errors.Is(err, storage.ErrInvalid):
		return extension.ErrInvalidInput
	}
	return err
}
