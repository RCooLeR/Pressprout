package extension

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/apiversion"
)

const (
	JobsEnqueue  = "jobs.enqueue"
	JobsSchedule = "jobs.schedule"
)

var queueNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

// JobSpec declares a durable background job handler owned by a compiled module.
type JobSpec struct {
	ID             string `json:"id"`
	Queue          string `json:"queue,omitempty"`
	MaxAttempts    int    `json:"max_attempts,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
	MCPExpose      bool   `json:"mcp_expose,omitempty"`
	Description    string `json:"description,omitempty"`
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
}

// JobHandler executes one module-owned durable background job.
type JobHandler func(context.Context, JobInput) error

type jobBinding struct {
	owner string
	spec  JobSpec
	run   JobHandler
}

type scheduleBinding struct {
	owner string
	spec  ScheduleSpec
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
		if spec.MaxAttempts < 0 || spec.MaxAttempts > 25 || spec.TimeoutSeconds < 0 || spec.TimeoutSeconds > 3600 {
			return fmt.Errorf("job %q has invalid retry or timeout bounds", spec.ID)
		}
		seen[spec.ID] = true
		declaredJobs[spec.ID] = true
	}
	if len(m.Schedules) > 16 {
		return errors.New("schedules allow up to 16 entries per module")
	}
	for _, spec := range m.Schedules {
		if !strings.HasPrefix(spec.ID, m.ID+".") || !namePattern.MatchString(spec.ID) || len(spec.ID) > 64 ||
			seen[spec.ID] || !declaredJobs[spec.Job] || spec.IntervalSeconds < 60 || !capabilities[JobsSchedule] {
			return fmt.Errorf("invalid schedule %q", spec.ID)
		}
		if spec.Queue != "" && !queueNamePattern.MatchString(spec.Queue) {
			return fmt.Errorf("schedule %q has invalid queue %q", spec.ID, spec.Queue)
		}
		seen[spec.ID] = true
	}
	return nil
}

// Jobs lists registered module job specs in dependency order.
func (r *Registry) Jobs() []JobSpec {
	out := make([]JobSpec, 0, len(r.jobOrder))
	for _, id := range r.jobOrder {
		out = append(out, r.jobs[id].spec)
	}
	return out
}

// JobOwner identifies the module owning a registered job ID.
func (r *Registry) JobOwner(id string) (string, bool) {
	b, ok := r.jobs[id]
	return b.owner, ok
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

// RunJob invokes a registered module job handler inside the host's concurrency slot.
func (r *Registry) RunJob(ctx context.Context, id string, input JobInput) error {
	b, ok := r.jobs[id]
	if !ok || input.SiteID == uuid.Nil || input.JobID == uuid.Nil {
		return ErrInvalidInput
	}
	_, err := r.runHook(ctx, true, func(ctx context.Context) (json.RawMessage, error) {
		return nil, b.run(ctx, input)
	})
	return err
}
