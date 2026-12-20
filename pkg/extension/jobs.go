package extension

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/apiversion"
)

const (
	JobsEnqueue  = "jobs.enqueue"
	JobsSchedule = "jobs.schedule"
	// MaxJobAggregates bounds the owned aggregates one job may change.
	MaxJobAggregates = 8
	// MaxJobTimeoutSeconds bounds a single worker attempt.
	MaxJobTimeoutSeconds = 3600
	// MinScheduleIntervalSeconds is the fastest recurring module schedule.
	MinScheduleIntervalSeconds = 60
	// MaxScheduleIntervalSeconds fits interval_seconds on every supported database.
	MaxScheduleIntervalSeconds = math.MaxInt32
)

var (
	// ErrAggregateConflict reports that a record no longer has the expected
	// version, or that a request ID was already used for a different change.
	ErrAggregateConflict = errors.New("module aggregate version or request conflict")
	// ErrAggregatePurged reports a purged record identity, which is never reused.
	ErrAggregatePurged = errors.New("module aggregate identity was purged")
	// ErrAggregateRefused reports a change outside the job's authority: an
	// aggregate the job does not declare, a disabled or replaced module, or a
	// run that has finished or lost its lease.
	ErrAggregateRefused = errors.New("module aggregate change refused")
)

var queueNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

// jobActorNamespace scopes the system identities of module jobs. It is a
// published constant: changing it would orphan the actor of existing receipts.
var jobActorNamespace = uuid.MustParse("6f1c2d9e-5b7a-4c3e-9a8d-2e4f6b1c0a57")

// JobSpec declares a durable background job handler owned by a compiled module.
type JobSpec struct {
	ID             string `json:"id"`
	Queue          string `json:"queue,omitempty"`
	MaxAttempts    int    `json:"max_attempts,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
	MCPExpose      bool   `json:"mcp_expose,omitempty"`
	Description    string `json:"description,omitempty"`
	// Aggregates lists aggregates of the same module that the job may change
	// through JobInput.Aggregates. It requires extension API 1.4.0.
	Aggregates []string `json:"aggregates,omitempty"`
}

// ScheduleSpec declares a recurring background task owned by a compiled module.
type ScheduleSpec struct {
	ID              string `json:"id"`
	Job             string `json:"job"`
	Queue           string `json:"queue,omitempty"`
	IntervalSeconds int    `json:"interval_seconds"`
}

// JobInput supplies bounded durable arguments to a module JobHandler.
type JobInput struct {
	SiteID    uuid.UUID
	JobID     uuid.UUID
	JobType   string
	Queue     string
	Attempt   int
	UniqueKey string
	Payload   json.RawMessage
	// Aggregates is nil unless the JobSpec declares aggregates. It is valid
	// only while the handler runs and must not be retained.
	Aggregates JobAggregates
}

// JobHandler executes one module-owned durable background job.
type JobHandler func(context.Context, JobInput) error

// JobAggregates is the host-issued writer of one job run. It acts under the
// job's system identity (JobActorID) on the aggregates its JobSpec declares,
// with the validators, size limits, versions and receipts of management
// commands. It supplies no SQL handle, session or credential.
type JobAggregates interface {
	// Read returns the current record. An absent record has version zero and
	// no data; a purged identity returns ErrAggregatePurged.
	Read(ctx context.Context, aggregate string, record uuid.UUID) (AggregateSnapshot, error)
	// Apply validates and commits one change and its metadata receipt in one
	// transaction. Repeating a committed request returns its original receipt.
	Apply(ctx context.Context, change JobAggregateChange) (JobAggregateReceipt, error)
}

// JobAggregateChange requests one versioned change. ExpectedVersion zero
// creates RecordID, which the job may choose, for example a stable UUIDv5.
// RequestID makes the change idempotent within the aggregate.
type JobAggregateChange struct {
	Aggregate       string
	RecordID        uuid.UUID
	RequestID       uuid.UUID
	ExpectedVersion int64
	Change          AggregateChange
}

// JobAggregateReceipt describes a committed change without record data.
type JobAggregateReceipt struct {
	RequestID uuid.UUID
	RecordID  uuid.UUID
	Version   int64
	Purged    bool
}

// JobActorID returns the system identity under which the host applies the
// aggregate changes of a declared job. Receipts record it as their actor.
func JobActorID(job string) uuid.UUID {
	return uuid.NewSHA1(jobActorNamespace, []byte(job))
}

type jobBinding struct {
	owner string
	spec  JobSpec
	run   JobHandler
}

type scheduleBinding struct {
	owner string
	spec  ScheduleSpec
}

func cloneJobSpec(spec JobSpec) JobSpec {
	spec.Aggregates = slices.Clone(spec.Aggregates)
	return spec
}

func validateJobsAndSchedules(m Manifest, handlers map[string]JobHandler, capabilities, seen map[string]bool) error {
	if len(m.Jobs) == 0 && len(m.Schedules) == 0 && len(handlers) == 0 {
		return nil
	}
	minimum, valid := apiversion.Compare(strings.TrimPrefix(m.ExtensionAPI, "^"), "1.3.0")
	if !valid || minimum < 0 {
		return errors.New("jobs and schedules require extension API 1.3.0 or newer")
	}
	if len(m.Jobs) > 32 || len(handlers) != len(m.Jobs) {
		return errors.New("jobs require one handler per declaration and allow up to 32 entries")
	}
	declaredJobs := make(map[string]bool, len(m.Jobs))
	for _, spec := range m.Jobs {
		if !strings.HasPrefix(spec.ID, m.ID+".") || !namePattern.MatchString(spec.ID) || len(spec.ID) > 64 ||
			seen[spec.ID] || handlers[spec.ID] == nil || !capabilities[JobsEnqueue] {
			return fmt.Errorf("invalid or unbound job %q", spec.ID)
		}
		if spec.Queue != "" && !queueNamePattern.MatchString(spec.Queue) {
			return fmt.Errorf("job %q has invalid queue %q", spec.ID, spec.Queue)
		}
		if spec.MaxAttempts < 0 || spec.MaxAttempts > 25 || spec.TimeoutSeconds < 0 || spec.TimeoutSeconds > MaxJobTimeoutSeconds {
			return fmt.Errorf("job %q has invalid retry or timeout bounds", spec.ID)
		}
		if err := validateJobAggregates(m, spec); err != nil {
			return err
		}
		seen[spec.ID] = true
		declaredJobs[spec.ID] = true
	}
	if len(m.Schedules) > 16 {
		return errors.New("schedules allow up to 16 entries per module")
	}
	for _, spec := range m.Schedules {
		if !strings.HasPrefix(spec.ID, m.ID+".") || !namePattern.MatchString(spec.ID) || len(spec.ID) > 64 ||
			seen[spec.ID] || !declaredJobs[spec.Job] || !capabilities[JobsSchedule] {
			return fmt.Errorf("invalid schedule %q", spec.ID)
		}
		if spec.IntervalSeconds < MinScheduleIntervalSeconds || spec.IntervalSeconds > MaxScheduleIntervalSeconds {
			return fmt.Errorf("schedule %q requires interval_seconds between %d and %d", spec.ID, MinScheduleIntervalSeconds, MaxScheduleIntervalSeconds)
		}
		if spec.Queue != "" && !queueNamePattern.MatchString(spec.Queue) {
			return fmt.Errorf("schedule %q has invalid queue %q", spec.ID, spec.Queue)
		}
		seen[spec.ID] = true
	}
	return nil
}

// validateJobAggregates admits only distinct aggregates declared by the job's
// own module. Their storage and management capabilities are checked with them.
func validateJobAggregates(m Manifest, spec JobSpec) error {
	if spec.Aggregates == nil {
		return nil
	}
	minimum, valid := apiversion.Compare(strings.TrimPrefix(m.ExtensionAPI, "^"), "1.4.0")
	if !valid || minimum < 0 || len(spec.Aggregates) == 0 || len(spec.Aggregates) > MaxJobAggregates {
		return fmt.Errorf("job %q aggregate changes require extension API 1.4.0 and 1 to %d aggregates", spec.ID, MaxJobAggregates)
	}
	for index, aggregate := range spec.Aggregates {
		owned := slices.ContainsFunc(m.Aggregates, func(candidate AggregateSpec) bool { return candidate.ID == aggregate })
		if !owned || slices.Contains(spec.Aggregates[:index], aggregate) {
			return fmt.Errorf("job %q may change only distinct aggregates declared by its own module", spec.ID)
		}
	}
	return nil
}

// Jobs lists registered module job specs in dependency order.
func (r *Registry) Jobs() []JobSpec {
	out := make([]JobSpec, 0, len(r.jobOrder))
	for _, id := range r.jobOrder {
		out = append(out, cloneJobSpec(r.jobs[id].spec))
	}
	return out
}

// JobOwner identifies the module owning a registered job ID.
func (r *Registry) JobOwner(id string) (string, bool) {
	b, ok := r.jobs[id]
	return b.owner, ok
}

// JobAggregate returns an aggregate binding only when the job declares the
// aggregate and the job's own module owns it. Every other aggregate is outside
// the job's scope.
func (r *Registry) JobAggregate(job, aggregate string) (AggregateBinding, bool) {
	b, ok := r.jobs[job]
	if !ok || !slices.Contains(b.spec.Aggregates, aggregate) {
		return AggregateBinding{}, false
	}
	binding, ok := r.Aggregate(aggregate)
	if !ok || binding.Owner != b.owner {
		return AggregateBinding{}, false
	}
	return binding, true
}

// Schedules lists registered module schedules in dependency order.
func (r *Registry) Schedules() []ScheduleSpec {
	return slices.Clone(r.schedules)
}

// ScheduleOwner returns the owning module for a schedule ID.
func (r *Registry) ScheduleOwner(id string) (string, bool) {
	for _, b := range r.scheduleBindings {
		if b.spec.ID == id {
			return b.owner, true
		}
	}
	return "", false
}

// RunJob invokes a registered module job handler under the caller's deadline,
// which the host derives from the job's declared timeout. Jobs do not hold the
// registry's hook admission slots: worker queue lanes bound their concurrency,
// and the aggregate validators a job triggers take their own slots. Handler
// errors and panics become ErrActionFailed; the aggregate errors above are
// returned as themselves because they carry no module text.
func (r *Registry) RunJob(ctx context.Context, id string, input JobInput) error {
	b, ok := r.jobs[id]
	if !ok || input.SiteID == uuid.Nil || input.JobID == uuid.Nil {
		return ErrInvalidInput
	}
	if len(b.spec.Aggregates) == 0 {
		input.Aggregates = nil
	}
	input.Payload = bytes.Clone(input.Payload)
	if err := ctx.Err(); err != nil {
		return err
	}
	result := make(chan error, 1)
	go func() {
		outcome := ErrActionFailed
		defer func() {
			if recover() != nil {
				outcome = ErrActionFailed
			}
			result <- outcome
		}()
		outcome = jobOutcome(b.run(ctx, input))
	}()
	select {
	case err := <-result:
		if ctxErr := ctx.Err(); ctxErr != nil && err != nil {
			return ctxErr
		}
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func jobOutcome(err error) error {
	if err == nil {
		return nil
	}
	for _, known := range []error{ErrAggregateConflict, ErrAggregatePurged, ErrAggregateRefused, ErrInvalidInput} {
		if errors.Is(err, known) {
			return known
		}
	}
	return ErrActionFailed
}
