package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"github.com/google/uuid"
)

const schemaTransferFormat = "pressprout.schema"

// Reserve framing for the name, identity, version and target selector in
// addition to the independently validated field and group documents.
const (
	MaxFieldGroupTransferBytes = MaxJSONBytes + 4096
	MaxSchemaTransferBytes     = MaxFieldGroupTransferBytes + maxFieldGroupDocumentBytes
)

var (
	ErrSchemaFormat          = errors.New("unsupported schema transfer format")
	ErrSchemaVersionMismatch = errors.New("schema transfer version precondition failed")
)

// SchemaEnvelope is the portable single-type schema export.
type SchemaEnvelope struct {
	Format              string         `json:"format"`
	Version             int            `json:"version"`
	SourceSchemaVersion int64          `json:"source_schema_version"`
	Definition          TypeDefinition `json:"definition"`
}

// NewSchemaEnvelope exports the currently active definition.
func NewSchemaEnvelope(status TypeSchemaStatus) SchemaEnvelope {
	return SchemaEnvelope{Format: schemaTransferFormat, Version: 1,
		SourceSchemaVersion: status.Version, Definition: status.Definition}
}

// Encode returns a complete, newline-terminated CLI or HTTP export.
func (e SchemaEnvelope) Encode() ([]byte, error) {
	raw, err := json.Marshal(e)
	if err != nil {
		return nil, err
	}
	if len(raw) >= MaxSchemaTransferBytes {
		return nil, fmt.Errorf("%w: schema export exceeds %d bytes", ErrInvalid, MaxSchemaTransferBytes)
	}
	return append(raw, '\n'), nil
}

// Destination applies the caller's site and optional target type identity.
// Source metadata never selects an authorization scope or a precondition.
func (e SchemaEnvelope) Destination(siteID, targetTypeID uuid.UUID) (TypeDefinition, error) {
	if e.Format != schemaTransferFormat || e.Version != 1 || e.SourceSchemaVersion < 1 || e.Definition.TypeID == uuid.Nil {
		return TypeDefinition{}, ErrSchemaFormat
	}
	def := e.Definition
	def.SiteID = siteID
	if targetTypeID != uuid.Nil {
		def.TypeID = targetTypeID
	}
	if _, err := schemaImportDefinition(def); err != nil {
		return TypeDefinition{}, err
	}
	return def, nil
}

// SchemaWarning reports a non-blocking compatibility or rollback notice.
type SchemaWarning struct {
	Code                   string     `json:"code"`
	FieldID                *uuid.UUID `json:"field_id,omitempty"`
	OldKey                 string     `json:"old_key,omitempty"`
	NewKey                 string     `json:"new_key,omitempty"`
	AffectedPublishedCount int64      `json:"affected_published_count,omitempty"`
	Message                string     `json:"message"`
}

// SchemaImportPlan describes the destination before the operation. Schema is
// present only when apply completed successfully.
type SchemaImportPlan struct {
	Action         string            `json:"action"`
	TypeID         uuid.UUID         `json:"type_id"`
	CurrentVersion int64             `json:"current_version,omitempty"`
	Conflicts      []SchemaConflict  `json:"conflicts,omitempty"`
	Warnings       []SchemaWarning   `json:"warnings,omitempty"`
	Schema         *TypeSchemaStatus `json:"schema,omitempty"`
}

// RenamedSchemaFields reports every field (scalar, group, repeater, or flexible
// layout container) whose stable ID matches between base and target while its
// API/template key changed.
func RenamedSchemaFields(base, target []FieldDefinition) []SchemaWarning {
	prior := make(map[uuid.UUID]FieldDefinition, len(base))
	for _, field := range base {
		prior[field.ID] = field
	}
	var warnings []SchemaWarning
	for _, field := range target {
		old, exists := prior[field.ID]
		if !exists || old.Key == field.Key {
			continue
		}
		id := field.ID
		warnings = append(warnings, SchemaWarning{
			Code:    "field_key_renamed",
			FieldID: &id,
			OldKey:  old.Key,
			NewKey:  field.Key,
			Message: formatRenameWarningMessage(old.Key, field.Key, 0),
		})
	}
	return warnings
}

func formatRenameWarningMessage(oldKey, newKey string, affected int64) string {
	if affected > 0 {
		return fmt.Sprintf("field key renamed from %q to %q; %d published item(s) still use an older schema version and retain the old key until republished (run `pressprout content republish-schema`)", oldKey, newKey, affected)
	}
	return fmt.Sprintf("field key renamed from %q to %q; live pages published on older schema versions retain the old key until republished (run `pressprout content republish-schema`)", oldKey, newKey)
}

// SchemaRenameWarnings detects renamed field keys between base and target and
// annotates each warning with the count of live published items on schema
// versions at or below maxSchemaVersion (pass current.Version before activation
// or newVersion-1 after activation; <=0 counts all live published items of the type).
func (s *Store) SchemaRenameWarnings(ctx context.Context, siteID, typeID uuid.UUID, base, target []FieldDefinition, maxSchemaVersion int64) ([]SchemaWarning, error) {
	warnings := RenamedSchemaFields(base, target)
	if len(warnings) == 0 {
		return nil, nil
	}
	var count int64
	var err error
	if maxSchemaVersion > 0 {
		err = s.db.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM published_items p
			JOIN article_revisions a ON a.content_id=p.content_id AND a.revision=p.revision
			WHERE p.site_id=? AND p.type_id=? AND a.schema_version<=?`),
			s.id(siteID), s.id(typeID), maxSchemaVersion).Scan(&count)
	} else {
		err = s.db.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM published_items
			WHERE site_id=? AND type_id=?`),
			s.id(siteID), s.id(typeID)).Scan(&count)
	}
	if err != nil {
		return nil, err
	}
	for i := range warnings {
		warnings[i].AffectedPublishedCount = count
		warnings[i].Message = formatRenameWarningMessage(warnings[i].OldKey, warnings[i].NewKey, count)
	}
	return warnings, nil
}

// MergeExtraFields carries forward non-required, retired, or required-to-publish
// fields present in current but absent from desired (along with any parent chain
// and referenced field groups) so operators can roll back a schema change without
// triggering a field_removed conflict. Fields listed in desired.DeletedFieldIDs
// are not carried forward.
func MergeExtraFields(current, desired TypeDefinition) (TypeDefinition, []SchemaWarning) {
	merged := desired
	merged.Fields = append([]FieldDefinition(nil), desired.Fields...)
	if len(desired.Groups) > 0 {
		merged.Groups = append([]FieldGroup(nil), desired.Groups...)
	}

	desiredIDs := make(map[uuid.UUID]bool, len(desired.Fields))
	for _, f := range desired.Fields {
		desiredIDs[f.ID] = true
	}
	deletedIDs := make(map[uuid.UUID]bool, len(desired.DeletedFieldIDs))
	for _, id := range desired.DeletedFieldIDs {
		deletedIDs[id] = true
	}
	currentByID := make(map[uuid.UUID]FieldDefinition, len(current.Fields))
	for _, f := range current.Fields {
		currentByID[f.ID] = f
	}

	isDirectlyPreservable := func(f FieldDefinition) bool {
		return (!f.Required && f.MinRows == 0 && f.LayoutMinRows == 0) || f.Retired || f.RequiredToPublish
	}
	hasPreservableMissingAncestor := func(f FieldDefinition) bool {
		seen := make(map[uuid.UUID]bool)
		for parentID := f.ParentID; parentID != uuid.Nil && !seen[parentID]; {
			seen[parentID] = true
			if desiredIDs[parentID] || deletedIDs[parentID] {
				return false
			}
			parent, ok := currentByID[parentID]
			if !ok {
				return false
			}
			if (!parent.Required && parent.MinRows == 0 && parent.LayoutMinRows == 0) || parent.Retired {
				return true
			}
			parentID = parent.ParentID
		}
		return false
	}

	carry := make(map[uuid.UUID]bool)
	for _, f := range current.Fields {
		if desiredIDs[f.ID] || deletedIDs[f.ID] {
			continue
		}
		if !isDirectlyPreservable(f) && !hasPreservableMissingAncestor(f) {
			continue
		}
		carry[f.ID] = true
		seen := make(map[uuid.UUID]bool)
		for parentID := f.ParentID; parentID != uuid.Nil && !seen[parentID]; {
			seen[parentID] = true
			if desiredIDs[parentID] || deletedIDs[parentID] {
				break
			}
			parent, ok := currentByID[parentID]
			if !ok {
				break
			}
			carry[parent.ID] = true
			parentID = parent.ParentID
		}
	}

	if len(carry) == 0 {
		return merged, nil
	}

	groupExists := make(map[string]bool, len(merged.Groups))
	for _, g := range merged.Groups {
		groupExists[g.Key] = true
	}
	currentGroupByKey := make(map[string]FieldGroup, len(current.Groups))
	for _, g := range current.Groups {
		currentGroupByKey[g.Key] = g
	}

	var preserved []SchemaWarning
	for _, f := range current.Fields {
		if !carry[f.ID] {
			continue
		}
		merged.Fields = append(merged.Fields, f)
		if f.ParentID == uuid.Nil && f.Group != "" && !groupExists[f.Group] {
			if g, ok := currentGroupByKey[f.Group]; ok {
				merged.Groups = append(merged.Groups, g)
				groupExists[g.Key] = true
			}
		}
		id := f.ID
		preserved = append(preserved, SchemaWarning{
			Code:    "extra_field_preserved",
			FieldID: &id,
			OldKey:  f.Key,
			Message: fmt.Sprintf("preserved extra field %q (%s) from active schema to allow rollback without field_removed conflict", f.Key, f.ID),
		})
	}
	return merged, preserved
}

func schemaImportDefinition(def TypeDefinition) ([]byte, error) {
	if err := ValidateTypeDefinition(def); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(def.Fields)
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxJSONBytes {
		return nil, fmt.Errorf("%w: field definition exceeds size limit", ErrInvalid)
	}
	return raw, nil
}

// PlanSchemaImport reads the destination without reserving it. Apply checks
// the same contracts again when making a change.
func (s *Store) PlanSchemaImport(ctx context.Context, def TypeDefinition) (SchemaImportPlan, error) {
	if _, err := schemaImportDefinition(def); err != nil {
		return SchemaImportPlan{}, err
	}
	return s.planSchemaImport(ctx, def)
}

func (s *Store) planSchemaImport(ctx context.Context, def TypeDefinition) (SchemaImportPlan, error) {
	plan := SchemaImportPlan{Action: "create", TypeID: def.TypeID}
	// An existing destination is selected by ID. Even if the file names
	// another registered type, report this destination's version and immutable
	// identity mismatch, as apply will do under its row lock.
	current, err := s.TypeSchemaStatus(ctx, def.SiteID, def.TypeID)
	if err == nil {
		plan = compareSchemaImport(current, def)
		if plan.Action == "update" {
			warnings, warnErr := s.SchemaRenameWarnings(ctx, def.SiteID, def.TypeID, current.Definition.Fields, def.Fields, current.Version)
			if warnErr != nil {
				return plan, warnErr
			}
			plan.Warnings = warnings
		}
		return plan, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return plan, err
	}
	conflicts, err := s.TypeRegistrationConflicts(ctx, def)
	if err != nil {
		return plan, err
	}
	if len(conflicts) > 0 {
		plan.Action, plan.Conflicts = "conflict", conflicts
	}
	return plan, nil
}

func compareSchemaImport(current TypeSchemaStatus, def TypeDefinition) SchemaImportPlan {
	plan := SchemaImportPlan{Action: "update", TypeID: def.TypeID, CurrentVersion: current.Version,
		Conflicts: CompareTypeDefinitions(current.Definition, def)}
	switch {
	case len(plan.Conflicts) > 0:
		plan.Action = "conflict"
	case current.Update != nil:
		if !sameSchemaDefinition(current.Update.Definition.Fields, current.Update.Definition.Groups, def.Fields, def.Groups) {
			plan.Action = "conflict"
			plan.Conflicts = []SchemaConflict{{Code: "schema_update_pending"}}
		}
	case sameSchemaDefinition(current.Definition.Fields, current.Definition.Groups, def.Fields, def.Groups):
		plan.Action = "unchanged"
	}
	return plan
}

// ApplySchemaImport applies a create-only request (expected zero) or checks
// the exact active version under the type lock before starting or resuming an
// update. The check applies even when the supplied definition is unchanged.
func (s *Store) ApplySchemaImport(ctx context.Context, def TypeDefinition, expected int64) (SchemaImportPlan, error) {
	plan := SchemaImportPlan{Action: "create", TypeID: def.TypeID}
	if expected < 0 {
		return plan, ErrInvalid
	}
	if expected == 0 {
		return s.createSchemaImport(ctx, def, plan)
	}
	if len(def.Groups) == 0 {
		def.Groups = nil
	}
	raw, err := schemaImportDefinition(def)
	if err != nil {
		return plan, err
	}
	groups, err := encodeFieldGroups(def.Groups)
	if err != nil {
		return plan, err
	}
	if err := s.CheckSchema(ctx); err != nil {
		return plan, err
	}

	// Keep the entry precondition and the first update batch in one transaction.
	// Later batches reuse the encoded fields and follow the same journal base.
	base := expected
	var baseFields []FieldDefinition
	for first := true; ; first = false {
		var version int64
		var point string
		err := s.runWrite(ctx, func(tx *sql.Tx) error {
			if first {
				current, err := s.lockSchemaImportStatus(ctx, tx, def)
				if err != nil {
					return err
				}
				baseFields = current.Definition.Fields
				plan = compareSchemaImport(current, def)
				if current.Version != expected {
					return ErrSchemaVersionMismatch
				}
				if plan.Action == "conflict" {
					return ErrConflict
				}
				if plan.Action == "unchanged" {
					version = current.Version
					return nil
				}
				base = expected
				if current.Update != nil {
					base = current.Update.BaseVersion
				}
				if base == math.MaxInt64 {
					return ErrInvalid
				}
			}
			var err error
			version, point, err = s.advanceTypeSchema(ctx, tx, def, base, raw, groups)
			return err
		})
		if errors.Is(err, ErrNotFound) || (!first && errors.Is(err, ErrConflict)) {
			return s.refreshSchemaImportConflict(ctx, def, expected)
		}
		if err != nil {
			return plan, err
		}
		if point != "" {
			if err := s.provisionPoint(point); err != nil {
				return plan, err
			}
		}
		if version != 0 {
			if plan.Action == "update" && len(baseFields) > 0 {
				warnings, warnErr := s.SchemaRenameWarnings(ctx, def.SiteID, def.TypeID, baseFields, def.Fields, version-1)
				if warnErr != nil {
					return plan, warnErr
				}
				plan.Warnings = warnings
			}
			plan.Schema = &TypeSchemaStatus{Version: version, Definition: def}
			return plan, nil
		}
	}
}

func (s *Store) createSchemaImport(ctx context.Context, def TypeDefinition, plan SchemaImportPlan) (SchemaImportPlan, error) {
	if err := s.CreateType(ctx, def); err != nil {
		if errors.Is(err, ErrConflict) {
			return s.refreshSchemaImportConflict(ctx, def, 0)
		}
		return plan, err
	}
	plan.Schema = &TypeSchemaStatus{Version: 1, Definition: def}
	return plan, nil
}

func (s *Store) refreshSchemaImportConflict(ctx context.Context, def TypeDefinition, expected int64) (SchemaImportPlan, error) {
	plan, err := s.planSchemaImport(ctx, def)
	if err != nil {
		return plan, err
	}
	if plan.CurrentVersion != expected && (plan.CurrentVersion > 0 || plan.Action == "create") {
		return plan, ErrSchemaVersionMismatch
	}
	if plan.Action != "conflict" {
		code := "schema_update_pending"
		if expected == 0 {
			code = "registration_conflict"
		}
		plan.Action, plan.Conflicts = "conflict", []SchemaConflict{{Code: code}}
	}
	return plan, ErrConflict
}

func (s *Store) lockSchemaImportStatus(ctx context.Context, tx *sql.Tx, def TypeDefinition) (TypeSchemaStatus, error) {
	current := TypeSchemaStatus{Definition: TypeDefinition{SiteID: def.SiteID, TypeID: def.TypeID}}
	identity := &current.Definition
	err := tx.QueryRowContext(ctx, s.bind(`SELECT namespace,api_key,label,active_schema_version
		FROM content_types WHERE site_id=? AND type_id=? AND provisioning_state='active' FOR UPDATE`),
		s.id(def.SiteID), s.id(def.TypeID)).Scan(&identity.Namespace, &identity.Key, &identity.Label, &current.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return TypeSchemaStatus{}, ErrNotFound
	}
	if err != nil {
		return TypeSchemaStatus{}, err
	}
	identity.Fields, identity.Groups, err = s.retainedTypeSchema(ctx, tx, def.TypeID, current.Version)
	if err != nil {
		return TypeSchemaStatus{}, err
	}
	update := TypeSchemaUpdate{Definition: *identity}
	err = tx.QueryRowContext(ctx, s.bind("SELECT base_version,target_version FROM type_schema_updates WHERE type_id=?"), s.id(def.TypeID)).
		Scan(&update.BaseVersion, &update.TargetVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return current, nil
	}
	if err != nil {
		return TypeSchemaStatus{}, err
	}
	update.Definition.Fields, update.Definition.Groups, err = s.retainedTypeSchema(ctx, tx, def.TypeID, update.TargetVersion)
	if err != nil {
		return TypeSchemaStatus{}, err
	}
	current.Update = &update
	return current, nil
}

// SchemaConflict identifies an incompatible type identity or field change.
type SchemaConflict struct {
	Code    string     `json:"code"`
	FieldID *uuid.UUID `json:"field_id,omitempty"`
}

// TypeRegistrationConflicts checks identifiers against the shared registry.
// A cross-site collision returns no information about the other registration.
func (s *Store) TypeRegistrationConflicts(ctx context.Context, def TypeDefinition) ([]SchemaConflict, error) {
	const query = `SELECT site_id,type_id,provisioning_state FROM content_types WHERE type_id=? OR (site_id=? AND namespace=? AND api_key=?)`
	rows, err := s.db.QueryContext(ctx, s.bind(query), s.id(def.TypeID), s.id(def.SiteID), def.Namespace, def.Key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var idReserved, nameReserved, pending bool
	for rows.Next() {
		var siteID, typeID uuid.UUID
		var state string
		if err := rows.Scan(&siteID, &typeID, &state); err != nil {
			return nil, err
		}
		idReserved = idReserved || (typeID == def.TypeID && siteID != def.SiteID)
		nameReserved = nameReserved || (siteID == def.SiteID && typeID != def.TypeID)
		pending = pending || (siteID == def.SiteID && typeID == def.TypeID && state != "active")
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var conflicts []SchemaConflict
	if idReserved {
		conflicts = append(conflicts, SchemaConflict{Code: "type_id_unavailable"})
	}
	if nameReserved {
		conflicts = append(conflicts, SchemaConflict{Code: "type_name_in_use"})
	}
	if pending {
		conflicts = append(conflicts, SchemaConflict{Code: "type_registration_pending"})
	}
	return conflicts, nil
}

// CompareTypeDefinitions reports stable identity and field conflicts before a
// schema transfer. The write path still checks under the registry lock.
func CompareTypeDefinitions(current, desired TypeDefinition) []SchemaConflict {
	var conflicts []SchemaConflict
	if current.SiteID != desired.SiteID || current.TypeID != desired.TypeID || current.Namespace != desired.Namespace || current.Key != desired.Key || current.Label != desired.Label {
		conflicts = append(conflicts, SchemaConflict{Code: "type_identity_mismatch"})
	}
	return append(conflicts, fieldConflicts(current.Fields, desired.Fields)...)
}

func fieldConflicts(base, target []FieldDefinition) []SchemaConflict {
	prior := make(map[uuid.UUID]FieldDefinition, len(base))
	existed := make(map[uuid.UUID]bool, len(base))
	for _, field := range base {
		prior[field.ID] = field
		existed[field.ID] = true
	}
	desired := make(map[uuid.UUID]FieldDefinition, len(target))
	for _, field := range target {
		desired[field.ID] = field
	}
	inNewOptionalContainer := func(field FieldDefinition) bool {
		seen := make(map[uuid.UUID]bool)
		for parentID := field.ParentID; parentID != uuid.Nil; {
			if existed[parentID] || seen[parentID] {
				return false
			}
			seen[parentID] = true
			parent, ok := desired[parentID]
			if !ok {
				return false
			}
			if !parent.Required && parent.MinRows == 0 && parent.LayoutMinRows == 0 {
				return true
			}
			parentID = parent.ParentID
		}
		return false
	}
	var conflicts []SchemaConflict
	for _, field := range target {
		old, exists := prior[field.ID]
		if !exists {
			if (field.Required || field.MinRows > 0 || field.LayoutMinRows > 0) && !inNewOptionalContainer(field) {
				id := field.ID
				conflicts = append(conflicts, SchemaConflict{Code: "required_field_added", FieldID: &id})
			}
			continue
		}
		delete(prior, field.ID)
		field.Key, field.Filterable = old.Key, old.Filterable
		field.Label = old.Label
		// Help text and the edit-screen box are presentation only.
		field.Instructions, field.Group = old.Instructions, old.Group
		field.EditorTab = old.EditorTab // Tabs affect presentation only.
		// Publication checks a revision against its own version of the type, so
		// live pages and saved drafts do not change.
		field.RequiredToPublish = old.RequiredToPublish
		field.Public = old.Public                               // Theme visibility does not change the value contract.
		field.Visibility = old.Visibility                       // Disclosure scope does not change the value contract.
		field.FallbackDefaultLocale = old.FallbackDefaultLocale // Link resolution fallback does not change stored UUIDs.
		field.TargetTypes = old.TargetTypes                     // Target type restrictions apply to new selections without invalidating retained revisions.
		// Retiring a field relaxes required checks while preserving old revisions;
		// unretiring is safe whenever the field imposes no unconditional requirement.
		if field.Retired || (!field.Required && field.MinRows == 0 && field.LayoutMinRows == 0) || field.Conditions != "" {
			field.Retired = old.Retired
		}
		if numericBoundsNarrow(old.MinValue, old.MaxValue, field.MinValue, field.MaxValue) {
			id := field.ID
			conflicts = append(conflicts, SchemaConflict{Code: "field_contract_changed", FieldID: &id})
		}
		field.MinValue, field.MaxValue = old.MinValue, old.MaxValue
		field.Searchable = old.Searchable // Public search selection does not change the value contract.
		if field.TextEditor != "color" || old.TextEditor == "color" {
			field.TextEditor = old.TextEditor // The other controls accept the same retained string.
		}
		// An ordered list's editor identifies its target type in retained revisions.
		if !old.ReferenceList && !field.ReferenceList {
			field.ReferenceEditor = old.ReferenceEditor // Single references retain their existing picker compatibility.
		}
		field.EditorDefault = old.EditorDefault // Defaults apply only when an editor adds a value.
		field.ConditionalDefaults = old.ConditionalDefaults
		if !old.Required && field.Conditions != "" {
			// Activating a conditional requirement applies on the next save.
			// Earlier snapshots keep their retained schema.
			field.Required = old.Required
		}
		field.Conditions = old.Conditions
		field.TranslationPolicy = old.TranslationPolicy
		if !choicesCompatible(old.Choices, field.Choices) {
			id := field.ID
			conflicts = append(conflicts, SchemaConflict{Code: "choice_contract_narrowed", FieldID: &id})
		}
		field.Choices = old.Choices
		if presentationNarrows(old.Presentation, field.Presentation) {
			id := field.ID
			conflicts = append(conflicts, SchemaConflict{Code: "field_contract_changed", FieldID: &id})
		}
		field.Presentation = old.Presentation // The rest of the presentation is editor-only.
		if field != old {
			id := field.ID
			conflicts = append(conflicts, SchemaConflict{Code: "field_contract_changed", FieldID: &id})
		}
	}
	for _, old := range base {
		if _, exists := prior[old.ID]; exists {
			id := old.ID
			conflicts = append(conflicts, SchemaConflict{Code: "field_removed", FieldID: &id})
		}
	}
	return conflicts
}
