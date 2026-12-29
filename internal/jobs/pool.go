package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// JobHandler executes one durable BackgroundJob. Returning an error triggers
// exponential backoff retries up to MaxAttempts.
type JobHandler func(ctx context.Context, job storage.BackgroundJob) error

type registeredJob struct {
	handler JobHandler
	module  storage.ModulePackage
}

// DefaultQueues defines the out-of-the-box queue lanes and goroutine concurrency
// when no custom queue flags are provided.
func DefaultQueues() map[string]int {
	return map[string]int{
		"critical": 4,
		"default":  4,
		"webhooks": 4,
		"bulk":     2,
	}
}

// Pool supervises concurrent goroutine workers across named durable queues,
// runs automatic lease heartbeats, dispatches recurring scheduled tasks, and
// reports worker liveness to worker_heartbeats.
type Pool struct {
	store        *storage.Store
	siteID       uuid.UUID
	workerID     uuid.UUID
	hostname     string
	buildVersion string
	startedAt    time.Time

	mu            sync.RWMutex
	queues        map[string]int
	handlers      map[string]registeredJob
	wake          map[string]chan struct{}
	webhookClient *http.Client

	active atomic.Int32
}

// NewPool creates an out-of-the-box concurrent job worker pool for siteID.
func NewPool(store *storage.Store, siteID uuid.UUID, buildVersion string) *Pool {
	host, _ := os.Hostname()
	queues := DefaultQueues()
	wake := make(map[string]chan struct{}, len(queues))
	for q := range queues {
		wake[q] = make(chan struct{}, 1)
	}
	return &Pool{
		store:        store,
		siteID:       siteID,
		workerID:     uuid.New(),
		hostname:     host,
		buildVersion: buildVersion,
		startedAt:    time.Now().UTC(),
		queues:       queues,
		handlers:     make(map[string]registeredJob),
		wake:         wake,
	}
}

// Register binds a job type to its handler and ensures its queue has a worker lane.
func (p *Pool) Register(jobType, queue string, handler JobHandler) {
	p.RegisterModule(jobType, queue, storage.ModulePackage{}, handler)
}

// RegisterModule binds the handler to the compiled release that owns it.
func (p *Pool) RegisterModule(jobType, queue string, pkg storage.ModulePackage, handler JobHandler) {
	if p == nil || jobType == "" || handler == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.handlers[jobType] = registeredJob{handler, pkg}
	if queue != "" {
		if _, ok := p.queues[queue]; !ok {
			p.queues[queue] = 2
			p.wake[queue] = make(chan struct{}, 1)
		}
	}
}

// EnsureQueue guarantees a worker lane exists for queue (used when a schedule
// routes a job to a distinct queue from the job's default queue).
func (p *Pool) EnsureQueue(queue string) {
	if p == nil || queue == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.queues[queue]; !ok {
		p.queues[queue] = 2
		p.wake[queue] = make(chan struct{}, 1)
	}
}

// Notify wakes idle goroutines on queue immediately (used after local Enqueue).
func (p *Pool) Notify(queue string) {
	if p == nil {
		return
	}
	if queue == "" {
		queue = "default"
	}
	p.mu.RLock()
	ch := p.wake[queue]
	p.mu.RUnlock()
	if ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Enqueue persists a durable job and immediately wakes the local worker pool.
func (p *Pool) Enqueue(ctx context.Context, in storage.BackgroundJobInput) (storage.BackgroundJob, bool, error) {
	if in.SiteID == uuid.Nil {
		in.SiteID = p.siteID
	}
	job, created, err := p.store.EnqueueJob(ctx, in)
	if err == nil {
		p.Notify(job.Queue)
	}
	return job, created, err
}

// Run starts all queue worker goroutines, the recurring task scheduler, and
// heartbeat reporting, blocking until ctx is canceled and active jobs drain.
func (p *Pool) Run(ctx context.Context) {
	if p == nil || p.store == nil || p.siteID == uuid.Nil {
		return
	}
	if err := p.registerBuiltinTasks(ctx); err != nil {
		slog.WarnContext(ctx, "scheduled task registration failed", "error", err)
	}

	p.mu.RLock()
	snapshot := make(map[string]int, len(p.queues))
	maxConc := 0
	for q, c := range p.queues {
		snapshot[q] = c
		maxConc += c
	}
	p.mu.RUnlock()

	var wg sync.WaitGroup
	// Heartbeat & scheduler goroutine
	wg.Go(func() {
		p.runCoordinator(ctx, snapshot, maxConc)
	})
	// Per-queue goroutine pools
	for queue, concurrency := range snapshot {
		for range max(1, concurrency) {
			qName := queue
			wg.Go(func() {
				p.runQueueWorker(ctx, qName)
			})
		}
	}
	wg.Wait()
}

// RunOnce dispatches due schedules and runs one batch of ready jobs. Use
// each queue's lane count as its budget so a producer cannot keep the
// one-shot command alive. Claims, pauses, leases and retries work as in Run.
func (p *Pool) RunOnce(ctx context.Context) error {
	if err := p.registerBuiltinTasks(ctx); err != nil {
		return err
	}
	if _, err := p.store.DispatchDueScheduledTasks(ctx, p.siteID); err != nil {
		return err
	}
	p.mu.RLock()
	queues := maps.Clone(p.queues)
	p.mu.RUnlock()
	for _, queue := range slices.Sorted(maps.Keys(queues)) {
		for range max(1, queues[queue]) {
			job, err := p.claim(ctx, queue)
			if errors.Is(err, storage.ErrNotFound) {
				break
			}
			if err != nil {
				return err
			}
			p.execute(ctx, job, jobLease)
		}
	}
	return nil
}

func (p *Pool) registerBuiltinTasks(ctx context.Context) error {
	p.RegisterWebhooks()
	p.Register("core.jobs.purge_settled", "bulk", func(ctx context.Context, _ storage.BackgroundJob) error {
		_, err := p.store.PurgeBackgroundJobs(ctx, p.siteID, p.store.Limits().JobRetention())
		return err
	})
	return p.store.UpsertScheduledTask(ctx, storage.ScheduledTask{
		SiteID:          p.siteID,
		TaskKey:         "core.jobs.purge_settled",
		JobType:         "core.jobs.purge_settled",
		Queue:           "bulk",
		IntervalSeconds: 3600,
		Enabled:         true,
	})
}

func (p *Pool) runCoordinator(ctx context.Context, queues map[string]int, maxConc int) {
	report := func() {
		hbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = p.store.ReportWorkerHeartbeat(hbCtx, p.siteID, storage.WorkerHeartbeat{
			WorkerID:       p.workerID,
			Hostname:       p.hostname,
			Queues:         queues,
			ActiveJobs:     int(p.active.Load()),
			MaxConcurrency: maxConc,
			StartedAt:      p.startedAt,
			BuildVersion:   p.buildVersion,
		})
	}
	tickSchedules := func() {
		schedCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		n, err := p.store.DispatchDueScheduledTasks(schedCtx, p.siteID)
		if err != nil {
			slog.WarnContext(ctx, "scheduled task dispatch failed", "error", err)
			return
		}
		if n > 0 {
			for q := range queues {
				p.Notify(q)
			}
		}
	}

	report()
	tickSchedules()

	hbTicker := time.NewTicker(30 * time.Second)
	schedTicker := time.NewTicker(10 * time.Second)
	defer hbTicker.Stop()
	defer schedTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-hbTicker.C:
			report()
		case <-schedTicker.C:
			tickSchedules()
		}
	}
}

const jobLease = 60 * time.Second

func (p *Pool) claim(ctx context.Context, queue string) (storage.BackgroundJob, error) {
	claimCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return p.store.ClaimBackgroundJob(claimCtx, p.siteID, p.workerID, queue, jobLease)
}

func (p *Pool) runQueueWorker(ctx context.Context, queue string) {
	p.mu.RLock()
	wake := p.wake[queue]
	p.mu.RUnlock()

	const idlePoll = 2 * time.Second

	for ctx.Err() == nil {
		job, err := p.claim(ctx, queue)
		if err == nil {
			p.execute(ctx, job, jobLease)
			continue
		}
		if !errors.Is(err, storage.ErrNotFound) && ctx.Err() == nil {
			slog.WarnContext(ctx, "background job claim failed", "queue", queue, "error", err)
		}
		timer := time.NewTimer(idlePoll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// completionWarning is returned by a handler whose outside effect succeeded but
// whose own record of it did not. The job completes, because another attempt
// would repeat the effect, and its attempt keeps the reason for the operator.
type completionWarning struct{ code, detail string }

func (w *completionWarning) Error() string { return w.detail }

func jobRunContext(parent context.Context, job storage.BackgroundJob) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(parent), job.Timeout())
}

func (p *Pool) execute(parent context.Context, job storage.BackgroundJob, lease time.Duration) {
	p.active.Add(1)
	defer p.active.Add(-1)

	p.mu.RLock()
	binding := p.handlers[job.JobType]
	p.mu.RUnlock()

	started := time.Now().UTC()
	if binding.handler == nil {
		finishCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = p.store.FailBackgroundJob(finishCtx, job, started, 0, "unknown_job_type", fmt.Sprintf("no handler registered for %q", job.JobType))
		slog.ErrorContext(parent, "unregistered background job type", "job_type", job.JobType, "job_id", job.JobID.String())
		return
	}

	runCtx, cancel := jobRunContext(parent, job)
	defer cancel()

	// Renew the database lease periodically for long-running jobs.
	// Cancel execution immediately on confirmed lease loss (ErrConflict) or
	// after bounded consecutive transient renewal failures.
	stopRenew := make(chan struct{})
	var leaseLost atomic.Bool
	go func() {
		ticker := time.NewTicker(lease / 2)
		defer ticker.Stop()
		const maxTransientRenewFailures = 2
		consecutiveFailures := 0
		for {
			select {
			case <-stopRenew:
				return
			case <-runCtx.Done():
				return
			case <-ticker.C:
				rCtx, rCancel := context.WithTimeout(context.Background(), 5*time.Second)
				err := p.store.RenewBackgroundJobLease(rCtx, job.SiteID, job.JobID, job.LeaseToken, lease)
				rCancel()
				if err == nil {
					consecutiveFailures = 0
					continue
				}
				if errors.Is(err, storage.ErrConflict) {
					leaseLost.Store(true)
					slog.WarnContext(parent, "background job lease lost; canceling execution", "job_id", job.JobID.String(), "job_type", job.JobType)
					cancel()
					return
				}
				consecutiveFailures++
				slog.WarnContext(parent, "background job lease renewal failed", "job_id", job.JobID.String(), "consecutive_failures", consecutiveFailures, "error", err)
				if consecutiveFailures >= maxTransientRenewFailures {
					leaseLost.Store(true)
					cancel()
					return
				}
			}
		}
	}()

	var runErr error
	dispatched := false
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				runErr = fmt.Errorf("job panic: %v", rec)
			}
		}()
		if binding.module.ID != "" {
			if runErr = p.store.PinModuleJob(runCtx, &job, binding.module); runErr != nil {
				return
			}
		}
		dispatched = true
		runErr = binding.handler(runCtx, job)
	}()
	close(stopRenew)

	if leaseLost.Load() {
		return
	}

	durationMS := time.Since(started).Milliseconds()
	finishCtx, finishCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer finishCancel()

	warning, _ := errors.AsType[*completionWarning](runErr)
	if runErr == nil || warning != nil {
		if warning == nil {
			warning = &completionWarning{}
		}
		if err := p.store.CompleteBackgroundJobWithWarning(finishCtx, job, started, durationMS, warning.code, warning.detail); err != nil && !errors.Is(err, storage.ErrConflict) {
			slog.WarnContext(parent, "could not record background job completion", "job_id", job.JobID.String(), "error", err)
		}
		return
	}
	if errors.Is(runErr, storage.ErrModuleDisabled) && binding.module.ID != "" && !dispatched {
		_ = p.store.ReleaseDisabledJobClaim(finishCtx, job)
		return
	}
	code := "handler_failed"
	if errors.Is(runErr, context.DeadlineExceeded) {
		code = "timeout"
	}
	detail := runErr.Error()
	if err := p.store.FailBackgroundJob(finishCtx, job, started, durationMS, code, detail); err != nil && !errors.Is(err, storage.ErrConflict) {
		slog.WarnContext(parent, "could not record background job failure", "job_id", job.JobID.String(), "error", err)
	}
	slog.WarnContext(parent, "background job failed", "job_type", job.JobType, "queue", job.Queue, "attempt", job.Attempts, "code", code, "error", detail)
}

// MarshalPayload builds a valid JSON payload for EnqueueJob.
func MarshalPayload(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return raw
}
