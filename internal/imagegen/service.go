package imagegen

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Service links one installation of the native image provider to a site's
// durable queue. Workers sharing a provider ID must reach the same job catalog.
type Service struct {
	store       *storage.Store
	site        uuid.UUID
	provider    *Local
	fingerprint string
	directory   string
	dailyLimit  atomic.Int64
	wake        chan struct{}
}

func NewService(store *storage.Store, site, providerID uuid.UUID, directory string, dailyLimit int, provider *Local) (*Service, error) {
	if store == nil || site == uuid.Nil || providerID == uuid.Nil || directory == "" || dailyLimit < 0 || dailyLimit > storage.MaxImageJobsPerDay || provider == nil {
		return nil, errors.New("image generation requires a site, provider identity, model selection, private file store and a daily limit from 0 to 1000")
	}
	// Loopback URLs can denote different daemons on different hosts. An
	// operator-assigned identity also lets an endpoint move without losing jobs.
	digest := sha256.Sum256([]byte("pressprout:sdcpp:512x512:v1/" + providerID.String() + "/" + provider.SelectionFingerprint()))
	svc := &Service{store: store, site: site, provider: provider, fingerprint: hex.EncodeToString(digest[:]),
		directory: directory, wake: make(chan struct{}, 1)}
	svc.dailyLimit.Store(int64(dailyLimit))
	return svc, nil
}

// DailyLimit returns the currently active UTC daily generation allowance.
func (s *Service) DailyLimit() int {
	if s == nil {
		return 0
	}
	return int(s.dailyLimit.Load())
}

// SetDailyLimit updates the UTC daily generation allowance live (0 pauses new jobs).
func (s *Service) SetDailyLimit(limit int) {
	if s == nil {
		return
	}
	if limit < 0 {
		limit = 0
	}
	if limit > storage.MaxImageJobsPerDay {
		limit = storage.MaxImageJobsPerDay
	}
	s.dailyLimit.Store(int64(limit))
}

// MatchesProvider reports whether this worker can pick up a stored job.
func (s *Service) MatchesProvider(job storage.ImageJob) bool {
	return s != nil && s.fingerprint == job.ProviderFingerprint
}

func (s *Service) Create(ctx context.Context, actor, id uuid.UUID, brief string) (storage.ImageJob, bool, error) {
	limit := s.DailyLimit()
	if limit <= 0 {
		in := s.jobInput(actor, id, 0)
		in.Prompt = brief
		job, err := s.store.ReplayImageJob(ctx, in)
		return job, false, err
	}
	in := s.jobInput(actor, id, limit)
	in.Prompt = brief
	job, created, err := s.store.CreateImageJob(ctx, in)
	if err == nil && created {
		s.Notify()
	}
	return job, created, err
}

// ApproveEditorialMCPArtwork queues the operator-reviewed brief. Storage reads
// the held proposal and reserves the site's allowance in the same transaction.
// The external client never supplies a model, job identity or provider endpoint.
func (s *Service) ApproveEditorialMCPArtwork(ctx context.Context, binding storage.EditorialMCPBinding, connectionID uuid.UUID) (storage.ImageJob, bool, error) {
	if binding.SiteID != s.site {
		return storage.ImageJob{}, false, storage.ErrNotFound
	}
	limit := s.DailyLimit()
	if limit <= 0 {
		return storage.ImageJob{}, false, storage.ErrImageJobQuota
	}
	job, created, err := s.store.ApproveEditorialMCPArtwork(ctx, binding, connectionID, s.jobInput(binding.ActorID, connectionID, limit))
	if err == nil && created {
		s.Notify()
	}
	return job, created, err
}

func (s *Service) jobInput(actor, requestID uuid.UUID, dailyLimit int) storage.ImageJobInput {
	return storage.ImageJobInput{SiteID: s.site, ActorID: actor, RequestID: requestID,
		Model: s.provider.Recipe(), ProviderFingerprint: s.fingerprint, DailyLimit: dailyLimit}
}

// Notify shortens the local desk's wait. Database polling also discovers work
// submitted by another instance or committed immediately before a restart.
func (s *Service) Notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run processes at most one provider operation at a time on this instance.
// Every lease is fenced in SQL, including the transaction that installs media.
func (s *Service) Run(ctx context.Context) {
	worker := uuid.New()
	for ctx.Err() == nil {
		var err error
		// Jobs wait while the image-generation module is off.
		if s.store.ModuleOn(ctx, builtinmodules.ImageGeneration) {
			work, cancel := context.WithTimeout(ctx, 45*time.Second)
			err = s.Step(work, worker)
			cancel()
		} else {
			err = storage.ErrNotFound
		}
		if err == nil || errors.Is(err, storage.ErrConflict) || errors.Is(err, storage.ErrImageJobForbidden) {
			continue
		}
		if ctx.Err() != nil {
			return
		}
		if !errors.Is(err, storage.ErrNotFound) {
			// Provider replies and filesystem errors can contain private input.
			slog.WarnContext(ctx, "image generation worker unavailable", "site_id", s.site, "code", "image_worker_unavailable")
		}
		select {
		case <-ctx.Done():
		case <-s.wake:
		case <-time.After(3 * time.Second):
		}
	}
}

// Step advances one durable transition. A provider submission is the only
// operation that cannot be replayed. A lost acknowledgement leaves its marker
// for reconciliation. Reads, cancellation and result ingestion can be retried.
func (s *Service) Step(ctx context.Context, worker uuid.UUID) error {
	claim, err := s.store.ClaimImageJob(ctx, s.site, worker, s.fingerprint)
	if err != nil {
		return err
	}
	switch claim.State {
	case "leased":
		if _, err := s.store.BeginImageJobSubmission(ctx, claim); err != nil {
			return err
		}
		providerID, err := s.provider.Submit(ctx, claim.Prompt)
		// A shutdown signal may arrive just as the daemon accepts the job.
		// Spend a bounded interval recording its answer before releasing SQL.
		receipt, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer done()
		if errors.Is(err, ErrRejected) {
			return s.finish(receipt, claim, "failed", "provider_rejected")
		}
		if err != nil {
			return s.finish(receipt, claim, "uncertain", "submission_unconfirmed")
		}
		_, err = s.store.AcceptImageJobSubmission(receipt, claim, providerID)
		return err
	case "running", "cancel_requested":
		return s.poll(ctx, claim)
	default:
		return storage.ErrInvalid
	}
}

func (s *Service) poll(ctx context.Context, claim storage.ImageJobClaim) error {
	cancelling := claim.State == "cancel_requested"
	if cancelling {
		// Cancellation is idempotent at the daemon. Acknowledgement can mean
		// an interruption was requested; polling establishes the terminal state.
		// A conflict or a terminal response containing the whole image may
		// race cancellation. Consult the status endpoint to resolve either.
		if err := s.provider.Cancel(ctx, claim.ProviderID); err != nil && !errors.Is(err, ErrCancelConflict) && !errors.Is(err, ErrProtocol) {
			return s.pollError(ctx, claim, err)
		}
	}
	result, err := s.provider.Poll(ctx, claim.ProviderID)
	if err != nil {
		return s.pollError(ctx, claim, err)
	}
	switch result.State {
	case StateQueued, StateGenerating:
		return s.retry(ctx, claim, "awaiting_provider", 3*time.Second)
	case StateCancelled:
		return s.finish(ctx, claim, "cancelled", "provider_cancelled")
	case StateFailed:
		return s.finish(ctx, claim, "failed", "provider_failed")
	case StateCompleted:
		if cancelling {
			return s.finish(ctx, claim, "cancelled", "result_discarded")
		}
		file, err := downloads.StageGeneratedImage(ctx, s.directory, result.Image)
		if errors.Is(err, storage.ErrInvalid) {
			return s.finish(ctx, claim, "failed", "invalid_provider_image")
		}
		if err != nil {
			return s.retry(ctx, claim, "private_store_unavailable", 15*time.Second)
		}
		// Derive the library display name from the durable request. A retry
		// gets the identical name, and private prompt text never enters it.
		file.Name = "generated-" + claim.ID.String() + ".jpg"
		_, err = s.store.CompleteImageJob(ctx, claim, file)
		return err
	default:
		return s.finish(ctx, claim, "uncertain", "invalid_provider_reply")
	}
}

func (s *Service) pollError(ctx context.Context, claim storage.ImageJobClaim, err error) error {
	switch {
	case errors.Is(err, ErrJobMissing):
		return s.finish(ctx, claim, "uncertain", "provider_job_missing")
	case errors.Is(err, ErrJobCancelled):
		return s.finish(ctx, claim, "cancelled", "provider_cancelled")
	case errors.Is(err, ErrJobFailed):
		return s.finish(ctx, claim, "failed", "provider_failed")
	case errors.Is(err, ErrPollRetry), errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return s.retry(ctx, claim, "provider_unavailable", 15*time.Second)
	default:
		return s.finish(ctx, claim, "uncertain", "invalid_provider_reply")
	}
}

func (s *Service) finish(ctx context.Context, claim storage.ImageJobClaim, state, code string) error {
	_, err := s.store.FinishImageJob(ctx, claim, state, code)
	return err
}

func (s *Service) retry(ctx context.Context, claim storage.ImageJobClaim, code string, delay time.Duration) error {
	_, err := s.store.RetryImageJob(ctx, claim, code, delay)
	return err
}
