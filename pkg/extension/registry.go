// Package extension defines the compiled Pressprout module registration contract.
// Native modules are trusted Go code. The contract supplies prepared values
// through scoped host handlers and does not provide process isolation.
package extension

import (
	"cmp"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/RCooLeR/Pressprout/internal/apiversion"
)

const (
	ContentReadPublished = "content.read-published"
	AuditRecord          = "audit.record"
	ModuleStorage        = "module.storage"
	// Operate is the manifest permission of module actions and management
	// operations. The host lets accounts with the settings capability run them.
	Operate = "site.operate"
)

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)+$`)
var typePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)

// ActionSpec declares an editorial action supported by this host version.
type ActionSpec struct {
	ID          string `json:"id"`
	Permission  string `json:"permission"`
	ContentType string `json:"content_type,omitempty"`
	Label       string `json:"label,omitempty"`
}

// Manifest declares the package and the host services its hooks require.
type Manifest struct {
	ID              string            `json:"id"`
	Version         string            `json:"version"`
	ExtensionAPI    string            `json:"extension_api"`
	Kind            string            `json:"kind"`
	Order           int               `json:"order,omitempty"`
	AdminCapability string            `json:"admin_capability,omitempty"`
	Dependencies    map[string]string `json:"dependencies,omitempty"`
	Capabilities []string          `json:"capabilities,omitempty"`
	Actions      []ActionSpec      `json:"actions,omitempty"`
	Consumers    []ConsumerSpec    `json:"consumers,omitempty"`
	Migrations   []string          `json:"migrations,omitempty"`
	Blocks       []BlockSpec       `json:"blocks,omitempty"`
	Aggregates   []AggregateSpec   `json:"aggregates,omitempty"`
	Management   []ManagementSpec  `json:"management,omitempty"`
	Jobs         []JobSpec         `json:"jobs,omitempty"`
	Schedules    []ScheduleSpec    `json:"schedules,omitempty"`
}

type registration struct {
	manifest  Manifest
	handlers  Handlers
	migration ModuleMigrationPlan
}

// Handlers binds hooks to the IDs in a module manifest.
type Handlers struct {
	Actions              map[string]Action
	Consumers            map[string]Consumer
	Renderers            map[string]BlockRenderer
	Management           map[string]ManagementCommand
	Aggregates           map[string]AggregateValidator
	PublicAggregates     map[string]PublicAggregatePresenter
	ManagementReferences map[string]ManagementReferenceSelector
	Jobs                 map[string]JobHandler
}

// Builder collects registrations before validating and freezing a graph.
type Builder struct{ registered map[string]registration }

func NewBuilder() *Builder {
	return &Builder{registered: map[string]registration{
		"core.content": {manifest: Manifest{ID: "core.content", Version: coreContentVersion, ExtensionAPI: "1.0.0", Kind: "host"}},
	}}
}

// Module reads module.json and binds one handler to each declared action.
func (b *Builder) Module(files fs.FS, handlers map[string]Action) error {
	return b.ModuleWithHandlers(files, Handlers{Actions: handlers})
}

// ModuleWithHandlers binds the hooks declared by a compiled module.
func (b *Builder) ModuleWithHandlers(files fs.FS, handlers Handlers) error {
	if files == nil || b.registered == nil {
		return errors.New("module registration requires an initialized builder and embedded files")
	}
	manifest, err := readManifest(files)
	if err != nil {
		return err
	}
	if err := validateManifest(manifest, handlers); err != nil {
		return fmt.Errorf("module %q: %w", manifest.ID, err)
	}
	if _, exists := b.registered[manifest.ID]; exists {
		return fmt.Errorf("duplicate module %q", manifest.ID)
	}
	migration, err := readModuleMigrations(files, manifest)
	if err != nil {
		return fmt.Errorf("module %q: %w", manifest.ID, err)
	}
	if err := validateProjectionStorage(manifest, migration); err != nil {
		return fmt.Errorf("module %q: %w", manifest.ID, err)
	}
	if err := validateAggregateStorage(manifest, migration); err != nil {
		return fmt.Errorf("module %q: %w", manifest.ID, err)
	}
	b.registered[manifest.ID] = registration{manifest: manifest, handlers: Handlers{
		Actions: maps.Clone(handlers.Actions), Consumers: maps.Clone(handlers.Consumers), Renderers: maps.Clone(handlers.Renderers),
		Management:           maps.Clone(handlers.Management),
		Aggregates:           maps.Clone(handlers.Aggregates),
		PublicAggregates:     maps.Clone(handlers.PublicAggregates),
		ManagementReferences: maps.Clone(handlers.ManagementReferences),
		Jobs:                 maps.Clone(handlers.Jobs),
	}, migration: migration}
	return nil
}

func readManifest(files fs.FS) (Manifest, error) {
	const limit = 64 << 10
	file, err := files.Open("module.json")
	if err != nil {
		return Manifest{}, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return Manifest{}, err
	}
	if len(raw) > limit {
		return Manifest{}, errors.New("module.json exceeds 64 KiB")
	}
	var manifest Manifest
	if err := jsonv2.Unmarshal(raw, &manifest, jsonv2.RejectUnknownMembers(true)); err != nil {
		return Manifest{}, fmt.Errorf("read module.json: %w", err)
	}
	return manifest, nil
}

func validateManifest(m Manifest, handlers Handlers) error {
	if !namePattern.MatchString(m.ID) || len(m.ID) > 48 || strings.HasPrefix(m.ID, "core.") {
		return errors.New("invalid or reserved module ID")
	}
	if !ValidVersion(m.Version) || m.Kind != "trusted-go" ||
		!apiversion.Accepts(m.ExtensionAPI, HostVersion) {
		return errors.New("invalid package version, kind or host extension API range")
	}
	if m.AdminCapability != "" {
		switch m.AdminCapability {
		case "settings", "content", "publish", "menus", "forms", "media", "taxonomy", "analytics", "users", "themes":
		default:
			return fmt.Errorf("unsupported admin_capability %q", m.AdminCapability)
		}
	}
	capabilities := make(map[string]bool)
	for _, capability := range m.Capabilities {
		if capabilities[capability] || capability != ContentReadPublished && capability != AuditRecord && capability != ModuleStorage && capability != ModuleManagement && capability != ModulePublicAggregate && capability != JobsEnqueue && capability != JobsSchedule {
			return fmt.Errorf("unsupported or repeated capability %q", capability)
		}
		capabilities[capability] = true
	}
	if capabilities[ModulePublicAggregate] {
		minimum, valid := apiversion.Compare(strings.TrimPrefix(m.ExtensionAPI, "^"), "1.2.0")
		if !valid || minimum < 0 {
			return errors.New("public aggregate capability requires extension API 1.2.0 or newer")
		}
	}
	if len(m.Actions) > 32 || len(handlers.Actions) != len(m.Actions) {
		return errors.New("actions require exactly one binding per declaration and allow up to 32 entries")
	}
	seen := make(map[string]bool)
	for _, action := range m.Actions {
		if !strings.HasPrefix(action.ID, m.ID+".") || !namePattern.MatchString(action.ID) || len(action.ID) > 64 ||
			seen[action.ID] || handlers.Actions[action.ID] == nil {
			return fmt.Errorf("invalid, duplicate or unbound action %q", action.ID)
		}
		if action.ContentType != "" && !typePattern.MatchString(action.ContentType) {
			return fmt.Errorf("invalid content type for action %q", action.ID)
		}
		if len(action.Label) > 128 || strings.TrimSpace(action.Label) != action.Label ||
			strings.ContainsAny(action.Label, "<>") || strings.ContainsFunc(action.Label, unicode.IsControl) {
			return fmt.Errorf("invalid label for action %q", action.ID)
		}
		if action.Permission != Operate || !capabilities[ContentReadPublished] || !capabilities[AuditRecord] {
			return fmt.Errorf("action %q requires an operator grant and both host capabilities", action.ID)
		}
		seen[action.ID] = true
	}
	if err := validateConsumers(m, handlers.Consumers, capabilities, seen); err != nil {
		return err
	}
	if err := validateBlocks(m, handlers.Renderers, handlers.PublicAggregates, capabilities, seen); err != nil {
		return err
	}
	if len(m.Aggregates) > 0 || len(m.Management) > 0 || capabilities[ModuleManagement] {
		minimum, valid := apiversion.Compare(strings.TrimPrefix(m.ExtensionAPI, "^"), "1.1.0")
		if !valid || minimum < 0 {
			return errors.New("management requires extension API 1.1.0 or newer")
		}
	}
	if err := validateManagement(m, handlers.Management, handlers.Aggregates, handlers.ManagementReferences, capabilities, seen); err != nil {
		return err
	}
	return validateJobsAndSchedules(m, handlers.Jobs, capabilities, seen)
}

// Registry contains validated immutable declarations and bounded hook bindings.
type Registry struct {
	packages            []ModulePackage
	ordered             []Manifest
	actions             map[string]actionBinding
	consumers           map[string]consumerBinding
	consumerOrder       []string
	projectionFields    []ProjectionFieldBinding
	blocks              map[string]blockBinding
	management          map[string]managementHandler
	aggregateValidators map[string]AggregateValidator
	jobs                map[string]jobBinding
	jobOrder            []string
	schedules           []ScheduleSpec
	scheduleBindings    []scheduleBinding
	migrations          []ModuleMigrationPlan
	slots               chan struct{}
}

type actionBinding struct {
	owner string
	spec  ActionSpec
	run   Action
}

// Build validates every dependency before enabling an immutable registry.
func (b *Builder) Build() (*Registry, error) {
	if b.registered == nil {
		return nil, errors.New("module registration requires an initialized builder")
	}
	names := slices.Sorted(maps.Keys(b.registered))
	for _, id := range names {
		m := b.registered[id].manifest
		for _, target := range slices.Sorted(maps.Keys(m.Dependencies)) {
			dependency, exists := b.registered[target]
			if !exists || !apiversion.Accepts(m.Dependencies[target], dependency.manifest.Version) {
				return nil, fmt.Errorf("module %q needs %s %q", id, target, m.Dependencies[target])
			}
		}
	}
	registry := &Registry{
		actions: make(map[string]actionBinding), consumers: make(map[string]consumerBinding),
		blocks: make(map[string]blockBinding), management: make(map[string]managementHandler), aggregateValidators: make(map[string]AggregateValidator), jobs: make(map[string]jobBinding), slots: make(chan struct{}, 8),
	}
	enabled := make(map[string]bool)
	for len(enabled) < len(names) {
		var tier []Manifest
		for _, id := range names {
			m := b.registered[id].manifest
			if !enabled[id] && dependenciesEnabled(m, enabled) {
				tier = append(tier, m)
			}
		}
		if len(tier) == 0 {
			return nil, errors.New("module dependency cycle")
		}
		// Each dependency tier is fully enabled before assembling the next.
		slices.SortStableFunc(tier, func(a, b Manifest) int {
			if c := cmp.Compare(a.Order, b.Order); c != 0 {
				return c
			}
			return strings.Compare(a.ID, b.ID)
		})
		for _, module := range tier {
			enabled[module.ID] = true
			registry.ordered = append(registry.ordered, cloneManifest(module))
			for _, spec := range module.Aggregates {
				registry.aggregateValidators[spec.ID] = b.registered[module.ID].handlers.Aggregates[spec.ID]
			}
			for _, spec := range module.Management {
				if _, exists := registry.management[spec.ID]; exists {
					return nil, fmt.Errorf("duplicate management command %q", spec.ID)
				}
				var aggregate AggregateSpec
				for _, candidate := range module.Aggregates {
					if candidate.ID == spec.Aggregate {
						aggregate = candidate
						break
					}
				}
				registry.management[spec.ID] = managementHandler{binding: ManagementBinding{Owner: module.ID, Spec: cloneManagementSpec(spec), Aggregate: aggregate}, run: b.registered[module.ID].handlers.Management[spec.ID], references: b.registered[module.ID].handlers.ManagementReferences[spec.ID]}
			}
			if plan := b.registered[module.ID].migration; len(plan.Steps) != 0 {
				registry.migrations = append(registry.migrations, plan)
			}
			for _, action := range module.Actions {
				if _, exists := registry.actions[action.ID]; exists {
					return nil, fmt.Errorf("duplicate action %q", action.ID)
				}
				registry.actions[action.ID] = actionBinding{owner: module.ID, spec: action, run: b.registered[module.ID].handlers.Actions[action.ID]}
			}
			for _, consumer := range module.Consumers {
				if _, exists := registry.consumers[consumer.ID]; exists {
					return nil, fmt.Errorf("duplicate consumer %q", consumer.ID)
				}
				registry.consumers[consumer.ID] = consumerBinding{owner: module.ID, spec: cloneConsumer(consumer), run: b.registered[module.ID].handlers.Consumers[consumer.ID]}
				registry.consumerOrder = append(registry.consumerOrder, consumer.ID)
			}
			for _, block := range module.Blocks {
				binding, exists := registry.blocks[block.ID]
				if exists && binding.owner != module.ID {
					return nil, fmt.Errorf("duplicate block %q", block.ID)
				}
				if !exists {
					binding = blockBinding{owner: module.ID, versions: make(map[int]BlockSpec), run: b.registered[module.ID].handlers.Renderers[block.ID], present: b.registered[module.ID].handlers.PublicAggregates[block.ID]}
					registry.blocks[block.ID] = binding
				}
				binding.versions[block.Version] = cloneBlock(block)
			}
			for _, job := range module.Jobs {
				if _, exists := registry.jobs[job.ID]; exists {
					return nil, fmt.Errorf("duplicate job %q", job.ID)
				}
				registry.jobs[job.ID] = jobBinding{owner: module.ID, spec: cloneJobSpec(job), run: b.registered[module.ID].handlers.Jobs[job.ID]}
				registry.jobOrder = append(registry.jobOrder, job.ID)
			}
			for _, sched := range module.Schedules {
				registry.schedules = append(registry.schedules, sched)
				registry.scheduleBindings = append(registry.scheduleBindings, scheduleBinding{owner: module.ID, spec: sched})
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(registry.blocks)) {
		if _, exists := registry.actions[id]; exists {
			return nil, fmt.Errorf("block %q collides with an action", id)
		}
		if _, exists := registry.consumers[id]; exists {
			return nil, fmt.Errorf("block %q collides with a consumer", id)
		}
	}
	seenAggregates := map[string]bool{}
	for _, manifest := range registry.ordered {
		for _, spec := range manifest.Aggregates {
			if seenAggregates[spec.ID] || registry.actions[spec.ID].owner != "" || registry.consumers[spec.ID].owner != "" || registry.blocks[spec.ID].owner != "" || registry.management[spec.ID].binding.Owner != "" {
				return nil, fmt.Errorf("duplicate aggregate %q", spec.ID)
			}
			seenAggregates[spec.ID] = true
		}
	}
	for id := range registry.management {
		if registry.actions[id].owner != "" || registry.consumers[id].owner != "" || registry.blocks[id].owner != "" {
			return nil, fmt.Errorf("management command %q collides with a hook", id)
		}
	}
	if err := registry.fingerprintPackages(); err != nil {
		return nil, err
	}
	if err := registry.bindProjectionFields(); err != nil {
		return nil, err
	}
	return registry, nil
}

func (r *Registry) bindProjectionFields() error {
	seen := make(map[string]bool)
	counts := make(map[string]int)
	for index, module := range r.ordered {
		for _, spec := range module.Consumers {
			field := spec.ThemeField
			if field == nil {
				continue
			}
			if seen[field.ID] || r.actions[field.ID].owner != "" || r.consumers[field.ID].owner != "" ||
				r.blocks[field.ID].owner != "" || r.management[field.ID].binding.Owner != "" {
				return fmt.Errorf("duplicate theme projection field %q", field.ID)
			}
			counts[spec.ContentType]++
			if counts[spec.ContentType] > MaxProjectionFieldsPerType {
				return fmt.Errorf("content type %q exceeds %d theme projection fields", spec.ContentType, MaxProjectionFieldsPerType)
			}
			seen[field.ID] = true
			r.projectionFields = append(r.projectionFields, ProjectionFieldBinding{
				Field: *field, Package: r.packages[index], ConsumerID: spec.ID, ContentType: spec.ContentType,
				ProjectionVersion: spec.ProjectionVersion, Owned: spec.ProjectionStorage == OwnedProjectionStorage,
			})
		}
	}
	return nil
}

func dependenciesEnabled(m Manifest, enabled map[string]bool) bool {
	for dependency := range m.Dependencies {
		if !enabled[dependency] {
			return false
		}
	}
	return true
}

func cloneManifest(m Manifest) Manifest {
	m.Dependencies = maps.Clone(m.Dependencies)
	m.Capabilities = slices.Clone(m.Capabilities)
	m.Actions = slices.Clone(m.Actions)
	m.Migrations = slices.Clone(m.Migrations)
	m.Blocks = slices.Clone(m.Blocks)
	for index := range m.Blocks {
		m.Blocks[index] = cloneBlock(m.Blocks[index])
	}
	m.Aggregates = slices.Clone(m.Aggregates)
	m.Management = slices.Clone(m.Management)
	for index := range m.Management {
		m.Management[index] = cloneManagementSpec(m.Management[index])
	}
	m.Consumers = slices.Clone(m.Consumers)
	for i := range m.Consumers {
		m.Consumers[i] = cloneConsumer(m.Consumers[i])
	}
	m.Jobs = slices.Clone(m.Jobs)
	for index := range m.Jobs {
		m.Jobs[index] = cloneJobSpec(m.Jobs[index])
	}
	m.Schedules = slices.Clone(m.Schedules)
	return m
}

// Manifests returns a copy in dependency and activation order.
func (r *Registry) Manifests() []Manifest {
	manifests := make([]Manifest, len(r.ordered))
	for i, m := range r.ordered {
		manifests[i] = cloneManifest(m)
	}
	return manifests
}

// Action returns the declared permission of a registered action.
func (r *Registry) Action(id string) (ActionSpec, bool) {
	binding, ok := r.actions[id]
	return binding.spec, ok
}

// ActionOwner returns the registering module even when two installed modules
// share a namespace prefix. A dotted hook ID alone cannot identify its owner.
func (r *Registry) ActionOwner(id string) (string, bool) {
	binding, ok := r.actions[id]
	return binding.owner, ok
}
