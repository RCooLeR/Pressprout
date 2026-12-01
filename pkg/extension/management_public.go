package extension

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	MaxManagementPublicReferences = 16
	MaxManagementPreparedBytes    = 256 << 10
	MaxManagementProposalSeconds  = 900
)

type AggregateReference struct {
	Aggregate string
	RecordID  uuid.UUID
}

// ManagementPublicRecord never contains a dependency's private data or current
// aggregate version. Domain approval identities remain in its public envelope.
type ManagementPublicRecord struct {
	Aggregate  string
	RecordID   uuid.UUID
	PublicData json.RawMessage
}

// ManagementReferenceSelector only resolves bounded identities from the input.
// It has no host/SQL handle and runs outside transactions with hook admission.
type ManagementReferenceSelector func(context.Context, json.RawMessage) ([]AggregateReference, error)

func cloneManagementSpec(spec ManagementSpec) ManagementSpec {
	spec.ReadPublicAggregates = slices.Clone(spec.ReadPublicAggregates)
	return spec
}

func validateManagementReferences(m Manifest, handlers map[string]ManagementReferenceSelector) error {
	count := 0
	for _, spec := range m.Management {
		reads := spec.ReadPublicAggregates
		if len(reads) == 0 {
			if spec.ProposalLifetimeSeconds != 0 || handlers[spec.ID] != nil {
				return errors.New("public reference handler or lifetime without declared reads")
			}
			continue
		}
		count++
		minimum, valid := CompareVersions(strings.TrimPrefix(m.ExtensionAPI, "^"), "1.3.0")
		if !valid || minimum < 0 || len(reads) > 8 || spec.ProposalLifetimeSeconds < 1 || spec.ProposalLifetimeSeconds > MaxManagementProposalSeconds || handlers[spec.ID] == nil {
			return errors.New("public aggregate reads require API 1.3, bounded lifetime and a selector")
		}
		seen := map[string]bool{}
		for _, id := range reads {
			found := false
			for _, aggregate := range m.Aggregates {
				if aggregate.ID == id {
					found = true
				}
			}
			if !found || id == spec.Aggregate || seen[id] {
				return errors.New("public reads must name distinct same-module source aggregates")
			}
			seen[id] = true
		}
	}
	if len(handlers) != count {
		return errors.New("undeclared public reference selector")
	}
	return nil
}

func (r *Registry) ManagementPublicReferences(ctx context.Context, command string, payload json.RawMessage) ([]AggregateReference, error) {
	h, ok := r.management[command]
	if !ok {
		return nil, ErrInvalidInput
	}
	if len(h.binding.Spec.ReadPublicAggregates) == 0 {
		return nil, nil
	}
	raw, err := CanonicalManagementObject(payload, MaxAggregateBytes)
	if err != nil {
		return nil, err
	}
	return runBoundedHook(ctx, r.slots, ErrManagementFailed, func(ctx context.Context) ([]AggregateReference, error) {
		refs, err := h.references(ctx, bytes.Clone(raw))
		if err != nil || len(refs) == 0 || len(refs) > 32 {
			return nil, ErrManagementFailed
		}
		refs = slices.Clone(refs)
		for _, ref := range refs {
			if ref.RecordID == uuid.Nil || !slices.Contains(h.binding.Spec.ReadPublicAggregates, ref.Aggregate) {
				return nil, ErrManagementFailed
			}
		}
		slices.SortFunc(refs, func(a, b AggregateReference) int {
			if c := cmp.Compare(a.Aggregate, b.Aggregate); c != 0 {
				return c
			}
			return bytes.Compare(a.RecordID[:], b.RecordID[:])
		})
		refs = slices.Compact(refs)
		if len(refs) > MaxManagementPublicReferences {
			return nil, ErrManagementFailed
		}
		return refs, nil
	})
}

func cloneManagementPublicInput(spec ManagementSpec, in ManagementInput) (ManagementInput, error) {
	if len(spec.ReadPublicAggregates) == 0 {
		if len(in.PublicRecords) > 0 || !in.PreparedAt.IsZero() || !in.ExpiresAt.IsZero() {
			return ManagementInput{}, ErrInvalidInput
		}
		return in, nil
	}
	if in.PreparedAt.IsZero() || in.PreparedAt.Nanosecond() != 0 || in.ExpiresAt.Nanosecond() != 0 || in.PreparedAt.Location() != time.UTC || in.ExpiresAt.Location() != time.UTC ||
		in.ExpiresAt.Sub(in.PreparedAt) != time.Duration(spec.ProposalLifetimeSeconds)*time.Second ||
		len(in.PublicRecords) == 0 || len(in.PublicRecords) > MaxManagementPublicReferences {
		return ManagementInput{}, ErrInvalidInput
	}
	records := make([]ManagementPublicRecord, len(in.PublicRecords))
	seen := map[AggregateReference]bool{}
	total := 0
	for index, record := range in.PublicRecords {
		ref := AggregateReference{record.Aggregate, record.RecordID}
		if ref.RecordID == uuid.Nil || seen[ref] || !slices.Contains(spec.ReadPublicAggregates, ref.Aggregate) {
			return ManagementInput{}, ErrInvalidInput
		}
		seen[ref] = true
		raw, err := CanonicalManagementObject(record.PublicData, MaxAggregatePublicBytes)
		if err != nil {
			return ManagementInput{}, err
		}
		total += len(raw)
		if total > MaxManagementPreparedBytes {
			return ManagementInput{}, ErrInvalidInput
		}
		record.PublicData = raw
		records[index] = record
	}
	in.PublicRecords = records
	return in, nil
}
