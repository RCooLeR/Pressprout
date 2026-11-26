package extension

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"
)

const (
	ContentPublished           = "content.published"
	ContentUnpublished         = "content.unpublished"
	OwnedProjectionStorage     = "owned"
	MinProjectionFieldValue    = 1
	MaxProjectionFieldValue    = 1_000_000
	MaxProjectionFieldsPerType = 64
)

// ConsumerSpec declares supported events and the module's projection format.
type ConsumerSpec struct {
	ID                string               `json:"id"`
	Events            []string             `json:"events"`
	Version           int64                `json:"version"`
	ContentType       string               `json:"content_type"`
	ProjectionVersion int64                `json:"projection_version"`
	ProjectionStorage string               `json:"projection_storage,omitempty"`
	ThemeField        *ProjectionFieldSpec `json:"theme_field,omitempty"`
}

var projectionPropertyPattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,63}$`)

// ProjectionFieldSpec exposes one bounded integer member of a projection to themes.
type ProjectionFieldSpec struct {
	ID       string `json:"id"`
	Property string `json:"property"`
	Label    string `json:"label"`
}

// ValidProjectionFieldID reports whether an identifier names a theme projection field.
func ValidProjectionFieldID(id string) bool {
	return len(id) <= 64 && namePattern.MatchString(id)
}

// ProjectionFieldBinding identifies the exact compiled release and projection a field reads.
type ProjectionFieldBinding struct {
	Field             ProjectionFieldSpec
	Package           ModulePackage
	ConsumerID        string
	ContentType       string
	ProjectionVersion int64
	Owned             bool
}

// Publication includes the immutable event identity and prepared text only
// while the named revision and publication generation are still public.
// EventID is nil for a projection rebuilt directly from current publication.
type Publication struct {
	SiteID, EventID, ContentID    uuid.UUID
	Name, TypeKey, Locale, Text   string
	Version, Revision, Generation int64
	Public                        bool
}

// Consumer derives a repeatable, bounded JSON-object projection. A nil
// result records absence. The host owns the lease and atomic completion.
type Consumer func(context.Context, Publication) (json.RawMessage, error)

type consumerBinding struct {
	owner string
	spec  ConsumerSpec
	run   Consumer
}

func validateConsumers(m Manifest, handlers map[string]Consumer, capabilities, seen map[string]bool) error {
	if len(m.Consumers) > 32 || len(handlers) != len(m.Consumers) {
		return errors.New("consumers require one binding per declaration and allow up to 32 entries")
	}
	for _, spec := range m.Consumers {
		if !strings.HasPrefix(spec.ID, m.ID+".") || !namePattern.MatchString(spec.ID) || len(spec.ID) > 64 ||
			seen[spec.ID] || handlers[spec.ID] == nil || !typePattern.MatchString(spec.ContentType) ||
			spec.Version != 1 || spec.ProjectionVersion < 1 || !capabilities[ModuleStorage] || !capabilities[ContentReadPublished] {
			return fmt.Errorf("invalid or unbound consumer %q", spec.ID)
		}
		if spec.ProjectionStorage != "" && spec.ProjectionStorage != OwnedProjectionStorage {
			return fmt.Errorf("consumer %q has unsupported projection storage", spec.ID)
		}
		// Both transitions are required to maintain a projection pointer.
		if len(spec.Events) != 2 || !slices.Contains(spec.Events, ContentPublished) ||
			!slices.Contains(spec.Events, ContentUnpublished) {
			return fmt.Errorf("consumer %q must subscribe to both publication transitions", spec.ID)
		}
		seen[spec.ID] = true
	}
	namespace, _, _ := strings.Cut(m.ID, ".")
	for _, spec := range m.Consumers {
		field := spec.ThemeField
		if field == nil {
			continue
		}
		if !strings.HasPrefix(field.ID, namespace+".") || !ValidProjectionFieldID(field.ID) ||
			seen[field.ID] || !projectionPropertyPattern.MatchString(field.Property) ||
			field.Label == "" || strings.TrimSpace(field.Label) != field.Label || len(field.Label) > 128 ||
			strings.ContainsAny(field.Label, "<>") || strings.ContainsFunc(field.Label, unicode.IsControl) {
			return fmt.Errorf("invalid or duplicate theme projection field %q", field.ID)
		}
		seen[field.ID] = true
	}
	return nil
}

func validateProjectionStorage(m Manifest, plan ModuleMigrationPlan) error {
	for _, consumer := range m.Consumers {
		if consumer.ProjectionStorage == OwnedProjectionStorage {
			if !hasOwnedProjectionTable(plan) {
				return fmt.Errorf("consumer %q requires a compatible projections table migration", consumer.ID)
			}
			break
		}
	}
	return nil
}

func hasOwnedProjectionTable(plan ModuleMigrationPlan) bool {
	for _, step := range plan.Steps {
		if step.IsCopy() || step.IsAddColumn() {
			continue
		}
		pg, pgErr := step.Table(plan.Prefix, true)
		my, myErr := step.Table(plan.Prefix, false)
		if pgErr == nil && myErr == nil && pg.Name == plan.Prefix+"projections" && my.Name == pg.Name &&
			projectionTableShape(pg, "UUID", "TEXT") && projectionTableShape(my, "BINARY(16)", "MEDIUMTEXT") {
			return true
		}
	}
	return false
}

func projectionTableShape(table ModuleMigrationTable, idType, dataType string) bool {
	key := []string{"site_id", "consumer", "content_id", "projection_version"}
	expected := map[string]string{
		"site_id": idType, "consumer": "VARCHAR(64)", "content_id": idType, "projection_version": "BIGINT",
		"publication_generation": "BIGINT", "revision": "BIGINT", "projection_data": dataType,
	}
	if len(table.Columns) != len(expected) || !slices.Equal(table.PrimaryKey, key) {
		return false
	}
	for _, column := range table.Columns {
		if column.Nullable || !strings.EqualFold(column.Type, expected[column.Name]) {
			return false
		}
	}
	return true
}

func cloneConsumer(spec ConsumerSpec) ConsumerSpec {
	spec.Events = slices.Clone(spec.Events)
	if spec.ThemeField != nil {
		field := *spec.ThemeField
		spec.ThemeField = &field
	}
	return spec
}

// ProjectionFields lists theme field bindings in the registry's dependency order.
func (r *Registry) ProjectionFields() []ProjectionFieldBinding {
	return slices.Clone(r.projectionFields)
}

// Consumers lists bindings in the registry's dependency order.
func (r *Registry) Consumers() []ConsumerSpec {
	specs := make([]ConsumerSpec, 0, len(r.consumerOrder))
	for _, id := range r.consumerOrder {
		specs = append(specs, cloneConsumer(r.consumers[id].spec))
	}
	return specs
}

func (r *Registry) Consumer(id string) (ConsumerSpec, bool) {
	binding, ok := r.consumers[id]
	return cloneConsumer(binding.spec), ok
}

// ConsumerOwner identifies the module whose state governs this delivery.
func (r *Registry) ConsumerOwner(id string) (string, bool) {
	binding, ok := r.consumers[id]
	return binding.owner, ok
}

// RunConsumer invokes one registered derivation. It never writes storage.
func (r *Registry) RunConsumer(ctx context.Context, id string, event Publication) (json.RawMessage, error) {
	binding, ok := r.consumers[id]
	if !ok || event.SiteID == uuid.Nil || event.ContentID == uuid.Nil || event.Generation < 1 ||
		event.Version != binding.spec.Version || !slices.Contains(binding.spec.Events, event.Name) ||
		event.TypeKey != binding.spec.ContentType || len(event.Text) > 2<<20 ||
		(event.Public && (event.Revision < 1 || event.Name != ContentPublished)) {
		return nil, ErrInvalidInput
	}
	if !event.Public {
		event.Text = ""
	}
	return r.runHook(ctx, true, func(ctx context.Context) (json.RawMessage, error) {
		raw, err := binding.run(ctx, event)
		if !event.Public {
			// A consumer cannot emit output for a withdrawn revision.
			return nil, err
		}
		return raw, err
	})
}
