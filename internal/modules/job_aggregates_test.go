package modules

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func TestJobAggregateErrors(t *testing.T) {
	transient := errors.New("connection reset")
	for _, tc := range []struct{ in, want error }{
		{nil, nil},
		{storage.ErrConflict, extension.ErrAggregateConflict},
		{storage.ErrAggregatePurged, extension.ErrAggregatePurged},
		{storage.ErrModuleJobRefused, extension.ErrAggregateRefused},
		{fmt.Errorf("%w: example.feed", storage.ErrModuleDisabled), extension.ErrAggregateRefused},
		{storage.ErrModulePackageMismatch, extension.ErrAggregateRefused},
		{storage.ErrInvalid, extension.ErrInvalidInput},
		{transient, transient},
		{context.Canceled, context.Canceled},
	} {
		if got := jobAggregateError(tc.in); got != tc.want {
			t.Fatalf("jobAggregateError(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestClosedJobAggregatesRefuse(t *testing.T) {
	writer := newJobAggregates(nil, storage.BackgroundJob{SiteID: uuid.New(), JobID: uuid.New(), LeaseToken: uuid.New()}, "example.feed.sync")
	writer.close()
	if _, err := writer.Read(t.Context(), "example.feed.queues", uuid.New()); err != extension.ErrAggregateRefused {
		t.Fatalf("closed Read = %v", err)
	}
	if _, err := writer.Apply(t.Context(), extension.JobAggregateChange{Aggregate: "example.feed.queues", RecordID: uuid.New(), RequestID: uuid.New()}); err != extension.ErrAggregateRefused {
		t.Fatalf("closed Apply = %v", err)
	}
}
