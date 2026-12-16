package extension

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	MaxAggregateBytes       = 64 << 10
	MaxAggregatePublicBytes = 16 << 10
	ModuleManagement        = "module.management"
)

var ErrManagementFailed = errors.New("module management computation failed")

// AggregateSpec declares a module-owned, versioned record and receipt table.
// Table names are suffixes under ModuleStoragePrefix, never SQL expressions.
type AggregateSpec struct {
	ID       string `json:"id"`
	Version  int    `json:"version"`
	Table    string `json:"table"`
	Receipts string `json:"receipts"`
}

type ManagementSpec struct {
	ID                      string   `json:"id"`
	Version                 int      `json:"version"`
	Aggregate               string   `json:"aggregate"`
	Permission              string   `json:"permission"`
	ReadPublicAggregates    []string `json:"read_public_aggregates,omitempty"`
	ProposalLifetimeSeconds int      `json:"proposal_lifetime_seconds,omitempty"`
}

// AggregateSnapshot is private operator data; it must never enter a public
// consumer, trace or receipt. Empty data and version zero mean an absent record.
type AggregateSnapshot struct {
	RecordID    uuid.UUID       `json:"record_id"`
	Version     int64           `json:"version"`
	PrivateData json.RawMessage `json:"private_data"`
	PublicData  json.RawMessage `json:"public_data"`
	// Ephemeral trusted preparation context, excluded from operator JSON and backups.
	PreparedAt time.Time `json:"-"`
	ExpiresAt  time.Time `json:"-"`
}

type ManagementInput struct {
	SiteID, ActorID, RecordID uuid.UUID
	Payload                   json.RawMessage
	Current                   AggregateSnapshot
	PreparedAt, ExpiresAt     time.Time
	PublicRecords             []ManagementPublicRecord
}

// AggregateChange explicitly separates private state and its public projection.
// Purge clears both payloads while retaining a non-reusable identity tombstone.
type AggregateChange struct {
	PrivateData json.RawMessage
	PublicData  json.RawMessage
	Purge       bool
}

// ManagementCommand computes a proposal without a transaction or host handle.
// Native modules remain trusted process code and must honor cancellation.
type ManagementCommand func(context.Context, ManagementInput) (AggregateChange, error)

// AggregateValidator checks the module's typed private/public record contract.
// The host invokes it outside SQL transactions, including during recovery.
type AggregateValidator func(context.Context, AggregateSnapshot) error

type AggregateBinding struct {
	Owner   string
	Spec    AggregateSpec
	Package ModulePackage
}
type ManagementBinding struct {
	Owner     string
	Spec      ManagementSpec
	Aggregate AggregateSpec
	Package   ModulePackage
}
type managementHandler struct {
	binding    ManagementBinding
	run        ManagementCommand
	references ManagementReferenceSelector
}

// CanonicalManagementObject validates one bounded unambiguous JSON object.
// Numeric lexemes remain exact. It is CMS command data, not executable SQL.
func CanonicalManagementObject(raw []byte, limit int) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(raw) == 0 || len(raw) > limit || len(trimmed) == 0 || trimmed[0] != '{' || !jsontext.Value(raw).IsValid() {
		return nil, ErrInvalidInput
	}
	value := jsontext.Value(bytes.Clone(raw))
	if err := value.Canonicalize(jsontext.CanonicalizeRawInts(false), jsontext.CanonicalizeRawFloats(false)); err != nil {
		return nil, ErrInvalidInput
	}
	return value, nil
}

func validateManagement(m Manifest, handlers map[string]ManagementCommand, validators map[string]AggregateValidator, references map[string]ManagementReferenceSelector, capabilities, seen map[string]bool) error {
	if len(m.Aggregates) > 8 || len(m.Management) > 32 || len(handlers) != len(m.Management) || len(validators) != len(m.Aggregates) {
		return errors.New("management declarations exceed bounds or lack handlers")
	}
	aggregates := map[string]AggregateSpec{}
	tables := map[string]bool{}
	for _, spec := range m.Aggregates {
		if !strings.HasPrefix(spec.ID, m.ID+".") || !namePattern.MatchString(spec.ID) || len(spec.ID) > 64 || spec.Version != 1 || aggregates[spec.ID].ID != "" || seen[spec.ID] ||
			!migrationNamePattern.MatchString(spec.Table) || !migrationNamePattern.MatchString(spec.Receipts) || spec.Table == spec.Receipts || spec.Table == "schema_migrations" || spec.Receipts == "schema_migrations" || tables[spec.Table] || tables[spec.Receipts] || validators[spec.ID] == nil {
			return fmt.Errorf("invalid owned aggregate %q", spec.ID)
		}
		aggregates[spec.ID] = spec
		seen[spec.ID] = true
		tables[spec.Table] = true
		tables[spec.Receipts] = true
	}
	if len(m.Aggregates) > 0 && (!capabilities[ModuleStorage] || !capabilities[ModuleManagement]) {
		return errors.New("owned aggregates require storage and management capabilities")
	}
	for _, spec := range m.Management {
		if !strings.HasPrefix(spec.ID, m.ID+".") || !namePattern.MatchString(spec.ID) || len(spec.ID) > 64 || spec.Version != 1 || spec.Permission != Operate || aggregates[spec.Aggregate].ID == "" || seen[spec.ID] || handlers[spec.ID] == nil {
			return fmt.Errorf("invalid or unbound management command %q", spec.ID)
		}
		seen[spec.ID] = true
	}
	return validateManagementReferences(m, references)
}

func validateAggregateStorage(m Manifest, plan ModuleMigrationPlan) error {
	for _, spec := range m.Aggregates {
		// Format 1 is deliberately fixed. An added payload column or a legacy
		// data copy could bypass typed writes, purge and receipt verification.
		for _, step := range plan.Steps {
			var target string
			if step.IsAddColumn() {
				add, err := step.AddColumn(plan.Prefix, true)
				if err != nil {
					return err
				}
				target = add.Name
			}
			if step.IsCopy() {
				copy, err := step.Copy(plan.Prefix, true)
				if err != nil {
					return err
				}
				target = copy.Name
			}
			if target == plan.Prefix+spec.Table || target == plan.Prefix+spec.Receipts {
				return fmt.Errorf("aggregate %s does not allow added columns or legacy data copies", spec.ID)
			}
		}
		for _, postgres := range []bool{true, false} {
			idType, dataType := "BINARY(16)", "MEDIUMTEXT"
			if postgres {
				idType, dataType = "UUID", "TEXT"
			}
			expected := map[string]string{"site_id": idType, "record_id": idType, "version": "BIGINT", "last_request_id": idType, "private_data": dataType, "public_data": dataType, "purged": "BOOLEAN"}
			if !aggregateTableShape(plan, spec.Table, postgres, expected, []string{"site_id", "record_id"}, map[string]bool{"private_data": true, "public_data": true}) {
				return fmt.Errorf("aggregate %s requires its exact record table shape", spec.ID)
			}
			expected = map[string]string{"site_id": idType, "request_id": idType, "record_id": idType, "actor_id": idType, "fingerprint": "VARCHAR(64)", "receipt": dataType}
			if !aggregateTableShape(plan, spec.Receipts, postgres, expected, []string{"site_id", "request_id"}, nil) {
				return fmt.Errorf("aggregate %s requires its exact receipt table shape", spec.ID)
			}
		}
	}
	return nil
}

func aggregateTableShape(plan ModuleMigrationPlan, suffix string, postgres bool, expected map[string]string, key []string, nullable map[string]bool) bool {
	for _, step := range plan.Steps {
		if step.IsCopy() || step.IsAddColumn() {
			continue
		}
		table, err := step.Table(plan.Prefix, postgres)
		if err != nil || table.Name != plan.Prefix+suffix {
			continue
		}
		if len(table.Columns) != len(expected) || len(table.ForeignKeys) != 0 || !slices.Equal(table.PrimaryKey, key) {
			return false
		}
		for _, column := range table.Columns {
			if expected[column.Name] != strings.ToUpper(column.Type) || column.Nullable != nullable[column.Name] {
				return false
			}
		}
		return true
	}
	return false
}

func (r *Registry) Aggregate(id string) (AggregateBinding, bool) {
	for _, manifest := range r.ordered {
		for _, spec := range manifest.Aggregates {
			if spec.ID == id {
				binding := AggregateBinding{Owner: manifest.ID, Spec: spec}
				for _, pkg := range r.packages {
					if pkg.ID == manifest.ID {
						binding.Package = pkg
						break
					}
				}
				return binding, true
			}
		}
	}
	return AggregateBinding{}, false
}

func (r *Registry) Management(id string) (ManagementBinding, bool) {
	h, ok := r.management[id]
	binding := h.binding
	if ok {
		for _, pkg := range r.packages {
			if pkg.ID == binding.Owner {
				binding.Package = pkg
				break
			}
		}
	}
	binding.Spec = cloneManagementSpec(binding.Spec)
	return binding, ok
}

func (r *Registry) ValidateAggregate(ctx context.Context, id string, in AggregateSnapshot) error {
	validator := r.aggregateValidators[id]
	if validator == nil || in.RecordID == uuid.Nil || in.Version < 1 {
		return ErrInvalidInput
	}
	var err error
	in.PrivateData, err = CanonicalManagementObject(in.PrivateData, MaxAggregateBytes)
	if err != nil {
		return err
	}
	in.PublicData, err = CanonicalManagementObject(in.PublicData, MaxAggregatePublicBytes)
	if err != nil {
		return err
	}
	_, err = runBoundedHook(ctx, r.slots, ErrManagementFailed, func(ctx context.Context) (bool, error) {
		if err := validator(ctx, in); err != nil {
			return false, ErrManagementFailed
		}
		return true, nil
	})
	return err
}

func (r *Registry) RunManagement(ctx context.Context, id string, in ManagementInput) (AggregateChange, error) {
	h, ok := r.management[id]
	if !ok || in.SiteID == uuid.Nil || in.ActorID == uuid.Nil || in.RecordID == uuid.Nil {
		return AggregateChange{}, ErrInvalidInput
	}
	payload, err := CanonicalManagementObject(in.Payload, MaxAggregateBytes)
	if err != nil {
		return AggregateChange{}, err
	}
	in.Payload = payload
	in, err = cloneManagementPublicInput(h.binding.Spec, in)
	if err != nil {
		return AggregateChange{}, err
	}
	in.Current.PrivateData = bytes.Clone(in.Current.PrivateData)
	in.Current.PublicData = bytes.Clone(in.Current.PublicData)
	return runBoundedHook(ctx, r.slots, ErrManagementFailed, func(ctx context.Context) (AggregateChange, error) {
		change, err := h.run(ctx, in)
		if err == ErrPublicAggregateTooLarge {
			return AggregateChange{}, err
		}
		if err != nil {
			return AggregateChange{}, ErrManagementFailed
		}
		if change.Purge {
			if len(change.PrivateData) != 0 || len(change.PublicData) != 0 || in.Current.Version == 0 {
				return AggregateChange{}, ErrManagementFailed
			}
			return change, nil
		}
		change.PrivateData, err = CanonicalManagementObject(change.PrivateData, MaxAggregateBytes)
		if err != nil {
			return AggregateChange{}, ErrManagementFailed
		}
		change.PublicData, err = CanonicalManagementObject(change.PublicData, MaxAggregatePublicBytes)
		if err != nil {
			return AggregateChange{}, ErrManagementFailed
		}
		return change, nil
	})
}

// DecodeManagementData lets typed module repositories reject unknown fields.
func DecodeManagementData(raw []byte, target any) error {
	return jsonv2.Unmarshal(raw, target, jsonv2.RejectUnknownMembers(true))
}
