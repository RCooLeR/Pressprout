package modules

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/jobs"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

// RegisterPoolJobs binds every compiled module's declared durable jobs and
// recurring schedules to the runtime job pool with module activation gating.
func RegisterPoolJobs(ctx context.Context, registry *extension.Registry, store *storage.Store, siteID uuid.UUID, pool *jobs.Pool) error {
	if registry == nil || store == nil || pool == nil {
		return nil
	}
	packages := map[string]storage.ModulePackage{}
	for _, pkg := range registry.Packages() {
		packages[pkg.ID] = pkg
	}
	jobsByID := make(map[string]extension.JobSpec, len(registry.Jobs()))
	for _, spec := range registry.Jobs() {
		jobSpec := spec
		jobsByID[jobSpec.ID] = jobSpec
		owner, _ := registry.JobOwner(jobSpec.ID)
		queue := jobSpec.Queue
		if queue == "" {
			queue = "default"
		}
		pkg, ok := packages[owner]
		if !ok {
			return storage.ErrModulePackageMismatch
		}
		pool.RegisterModule(jobSpec.ID, queue, pkg, func(ctx context.Context, job storage.BackgroundJob) error {
			input := extension.JobInput{
				SiteID:    job.SiteID,
				JobID:     job.JobID,
				JobType:   job.JobType,
				Queue:     job.Queue,
				Attempt:   job.Attempts,
				UniqueKey: job.UniqueKey,
				Payload:   job.Payload,
			}
			if len(jobSpec.Aggregates) > 0 {
				writer := newJobAggregates(store, job, jobSpec.ID)
				defer writer.close()
				input.Aggregates = writer
			}
			return registry.RunJob(ctx, jobSpec.ID, input)
		})
	}
	tasks := make(map[string][]storage.ScheduledTask)
	for _, sched := range registry.Schedules() {
		owner, _ := registry.ScheduleOwner(sched.ID)
		jobSpec := jobsByID[sched.Job]
		queue := sched.Queue
		if queue == "" {
			queue = jobSpec.Queue
		}
		if queue == "" {
			queue = "default"
		}
		pool.EnsureQueue(queue)
		tasks[owner] = append(tasks[owner], storage.ScheduledTask{
			SiteID:          siteID,
			TaskKey:         sched.ID,
			ModuleOwner:     owner,
			JobType:         sched.Job,
			Queue:           queue,
			IntervalSeconds: sched.IntervalSeconds,
			MaxAttempts:     jobSpec.MaxAttempts,
			TimeoutSeconds:  jobSpec.TimeoutSeconds,
			Enabled:         true,
		})
	}
	for _, pkg := range registry.Packages() {
		if err := store.ReconcileModuleSchedules(ctx, siteID, pkg, tasks[pkg.ID]); err != nil {
			return fmt.Errorf("register schedules for module %s: %w", pkg.ID, err)
		}
	}
	return nil
}
