package editorialservice

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// PatchValue distinguishes an omitted JSON field from an explicit null or value.
// Using a field-level custom unmarshaler lets encoding/json/v2 keep strict
// unknown-member rejection and accurate JSON pointers on the enclosing struct.
type PatchValue[T any] struct {
	Set   bool
	Valid bool
	Value T
}

func (p *PatchValue[T]) UnmarshalJSON(data []byte) error {
	p.Set = true
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		p.Valid = false
		var zero T
		p.Value = zero
		return nil
	}
	if err := json.Unmarshal(data, &p.Value); err != nil {
		return err
	}
	p.Valid = true
	return nil
}

func (p PatchValue[T]) MarshalJSON() ([]byte, error) {
	if !p.Set || !p.Valid {
		return []byte("null"), nil
	}
	return json.Marshal(p.Value)
}

// SetFieldValue updates the typed payload of an existing scalar FieldValue in place.
// Pass explicit null for the matching typed key, or clear: true, to clear an optional field.
type SetFieldValue struct {
	ValueID   uuid.UUID                   `json:"value_id"`
	Clear     bool                        `json:"clear,omitzero"`
	Text      PatchValue[string]          `json:"text_value,omitzero"`
	Integer   PatchValue[int64]           `json:"integer_value,omitzero"`
	Decimal   PatchValue[string]          `json:"decimal_value,omitzero"`
	Boolean   PatchValue[bool]            `json:"boolean_value,omitzero"`
	Date      PatchValue[string]          `json:"date_value,omitzero"`
	Instant   PatchValue[time.Time]       `json:"instant_value,omitzero"`
	Reference PatchValue[uuid.UUID]       `json:"reference_value,omitzero"`
	JSON      PatchValue[json.RawMessage] `json:"json_value,omitzero"`
	Currency  PatchValue[string]          `json:"currency,omitzero"`
}

// AddFieldValue inserts a new scalar or container value (with optional nested children).
// The server derives kind, state and layout from the active schema and allocates
// value_id, row_id and ordinal.
type AddFieldValue struct {
	FieldID   uuid.UUID                   `json:"field_id"`
	ParentID  *uuid.UUID                  `json:"parent_value_id,omitempty"`
	After     *uuid.UUID                  `json:"after,omitempty"`
	Before    *uuid.UUID                  `json:"before,omitempty"`
	Position  string                      `json:"position,omitempty"`
	Clear     bool                        `json:"clear,omitzero"`
	Text      PatchValue[string]          `json:"text_value,omitzero"`
	Integer   PatchValue[int64]           `json:"integer_value,omitzero"`
	Decimal   PatchValue[string]          `json:"decimal_value,omitzero"`
	Boolean   PatchValue[bool]            `json:"boolean_value,omitzero"`
	Date      PatchValue[string]          `json:"date_value,omitzero"`
	Instant   PatchValue[time.Time]       `json:"instant_value,omitzero"`
	Reference PatchValue[uuid.UUID]       `json:"reference_value,omitzero"`
	JSON      PatchValue[json.RawMessage] `json:"json_value,omitzero"`
	Currency  PatchValue[string]          `json:"currency,omitzero"`
	Children  []AddFieldValue             `json:"children,omitempty"`
}

// ValuePatch describes incremental custom-field edits against the current draft.
type ValuePatch struct {
	SetValues    []SetFieldValue `json:"set_values,omitempty"`
	AddValues    []AddFieldValue `json:"add_values,omitempty"`
	RemoveValues []uuid.UUID     `json:"remove_values,omitempty"`
}

func (p ValuePatch) Present() bool {
	return p.SetValues != nil || p.AddValues != nil || p.RemoveValues != nil
}

// ValueChangeEntry summarizes one updated or newly allocated custom field value.
type ValueChangeEntry struct {
	ValueID  uuid.UUID  `json:"value_id"`
	FieldID  uuid.UUID  `json:"field_id"`
	FieldKey string     `json:"field_key,omitempty"`
	ParentID *uuid.UUID `json:"parent_value_id,omitempty"`
	RowID    *uuid.UUID `json:"row_id,omitempty"`
	Ordinal  *int64     `json:"ordinal,omitempty"`
	Layout   *string    `json:"layout,omitempty"`
}

// ValuePatchSummary is the compact write receipt for partial custom-field saves.
type ValuePatchSummary struct {
	UpdatedValues []ValueChangeEntry `json:"updated_values,omitempty"`
	AddedValues   []ValueChangeEntry `json:"added_values,omitempty"`
	RemovedCount  int                `json:"removed_count,omitempty"`
	HasRemovals   bool               `json:"-"`
}

// ValuePatchResult holds the merged value slice, receipt summary, and pointer maps
// so subsequent storage.FieldValidationError failures can report the exact input entry.
type ValuePatchResult struct {
	Values        []storage.FieldValue
	Summary       ValuePatchSummary
	pointerByID   map[uuid.UUID]string
	removedBySlot map[patchFieldSlot]string
}

type patchFieldSlot struct {
	parent uuid.UUID
	field  uuid.UUID
}

// ValuePatchError reports an invalid partial field edit while wrapping storage.ErrInvalid.
type ValuePatchError struct {
	Pointer  string
	ValueID  uuid.UUID
	FieldID  uuid.UUID
	FieldKey string
	Reason   string
}

func (e *ValuePatchError) Error() string {
	switch {
	case e.FieldKey != "" && e.ValueID != uuid.Nil:
		return fmt.Sprintf("field %q (value %s): %s", e.FieldKey, e.ValueID, e.Reason)
	case e.FieldKey != "":
		return fmt.Sprintf("field %q: %s", e.FieldKey, e.Reason)
	case e.ValueID != uuid.Nil:
		return fmt.Sprintf("value %s: %s", e.ValueID, e.Reason)
	default:
		return e.Reason
	}
}

func (e *ValuePatchError) Unwrap() error { return storage.ErrInvalid }

// MapFieldValidationError enriches a storage.FieldValidationError with the exact
// JSON pointer from a ValuePatchResult when available.
func (r ValuePatchResult) MapFieldValidationError(err error) *ValuePatchError {
	fv, ok := errors.AsType[*storage.FieldValidationError](err)
	if !ok {
		return nil
	}
	pointer := ""
	if fv.FieldKey == "term_ids" && fv.FieldID == uuid.Nil {
		pointer = "/changes/term_ids"
	}
	if fv.ValueID != uuid.Nil {
		pointer = r.pointerByID[fv.ValueID]
	}
	if pointer == "" && fv.FieldID != uuid.Nil {
		pointer = r.removedBySlot[patchFieldSlot{fv.ParentID, fv.FieldID}]
	}
	return &ValuePatchError{
		Pointer:  pointer,
		ValueID:  fv.ValueID,
		FieldID:  fv.FieldID,
		FieldKey: fv.FieldKey,
		Reason:   fv.Reason,
	}
}

// FormatFieldValidationError returns a ValuePatchError for any storage.FieldValidationError,
// even when no incremental ValuePatch was used.
func FormatFieldValidationError(err error, defaultPointer string) *ValuePatchError {
	fv, ok := errors.AsType[*storage.FieldValidationError](err)
	if !ok {
		return nil
	}
	if fv.FieldKey == "term_ids" && fv.FieldID == uuid.Nil {
		// Terms stand beside the values, not among them.
		defaultPointer = strings.TrimSuffix(defaultPointer, "/values") + "/term_ids"
	}
	return &ValuePatchError{
		Pointer:  defaultPointer,
		ValueID:  fv.ValueID,
		FieldID:  fv.FieldID,
		FieldKey: fv.FieldKey,
		Reason:   fv.Reason,
	}
}

type scalarPatchPayload struct {
	clear     bool
	text      PatchValue[string]
	integer   PatchValue[int64]
	decimal   PatchValue[string]
	boolean   PatchValue[bool]
	date      PatchValue[string]
	instant   PatchValue[time.Time]
	reference PatchValue[uuid.UUID]
	json      PatchValue[json.RawMessage]
	currency  PatchValue[string]
}

func (s SetFieldValue) payload() scalarPatchPayload {
	return scalarPatchPayload{
		clear: s.Clear, text: s.Text, integer: s.Integer, decimal: s.Decimal,
		boolean: s.Boolean, date: s.Date, instant: s.Instant, reference: s.Reference,
		json: s.JSON, currency: s.Currency,
	}
}

func (a AddFieldValue) payload() scalarPatchPayload {
	return scalarPatchPayload{
		clear: a.Clear, text: a.Text, integer: a.Integer, decimal: a.Decimal,
		boolean: a.Boolean, date: a.Date, instant: a.Instant, reference: a.Reference,
		json: a.JSON, currency: a.Currency,
	}
}

func (p scalarPatchPayload) anySet() bool {
	return p.clear || p.text.Set || p.integer.Set || p.decimal.Set || p.boolean.Set ||
		p.date.Set || p.instant.Set || p.reference.Set || p.json.Set || p.currency.Set
}

func expectedScalarKey(kind string) string {
	switch kind {
	case "text":
		return "text_value"
	case "integer":
		return "integer_value"
	case "decimal", "price":
		return "decimal_value"
	case "boolean":
		return "boolean_value"
	case "date":
		return "date_value"
	case "instant":
		return "instant_value"
	case "reference":
		return "reference_value"
	case "json":
		return "json_value"
	default:
		return ""
	}
}

func clearScalarFields(v *storage.FieldValue) {
	v.Text = nil
	v.Integer = nil
	v.Decimal = nil
	v.Boolean = nil
	v.Date = nil
	v.Instant = nil
	v.Reference = nil
	v.JSON = nil
	v.Currency = nil
}

func applyScalarPayload(v *storage.FieldValue, def storage.FieldDefinition, p scalarPatchPayload, pointer string, updating bool) error {
	fail := func(reason string) error {
		return &ValuePatchError{Pointer: pointer, ValueID: v.ID, FieldID: def.ID, FieldKey: def.Key, Reason: reason}
	}
	var supplied []string
	if p.text.Set {
		supplied = append(supplied, "text_value")
	}
	if p.integer.Set {
		supplied = append(supplied, "integer_value")
	}
	if p.decimal.Set {
		supplied = append(supplied, "decimal_value")
	}
	if p.boolean.Set {
		supplied = append(supplied, "boolean_value")
	}
	if p.date.Set {
		supplied = append(supplied, "date_value")
	}
	if p.instant.Set {
		supplied = append(supplied, "instant_value")
	}
	if p.reference.Set {
		supplied = append(supplied, "reference_value")
	}
	if p.json.Set {
		supplied = append(supplied, "json_value")
	}
	if p.currency.Set && def.Kind != "price" {
		return fail(fmt.Sprintf("currency is only valid for price fields (kind is %q)", def.Kind))
	}
	if p.clear {
		if len(supplied) > 0 || p.currency.Set {
			return fail("cannot combine clear with a typed value")
		}
		v.State = "null"
		clearScalarFields(v)
		return nil
	}
	wantKey := expectedScalarKey(def.Kind)
	if def.Kind == "price" {
		if len(supplied) == 0 && !p.currency.Set {
			return fail("supply decimal_value (and currency) or clear: true")
		}
		if len(supplied) > 1 {
			return fail("supply only decimal_value (and optional currency) for a price field")
		}
		if len(supplied) == 1 && supplied[0] != "decimal_value" {
			return fail(fmt.Sprintf("wrong value key %q (kind %q expects %s)", supplied[0], def.Kind, wantKey))
		}
		if p.decimal.Set && !p.decimal.Valid {
			if p.currency.Set && p.currency.Valid {
				return fail("cannot set currency while clearing decimal_value")
			}
			v.State = "null"
			clearScalarFields(v)
			return nil
		}
		if p.decimal.Set && p.decimal.Valid {
			prevCurrency := v.Currency
			clearScalarFields(v)
			d := p.decimal.Value
			v.State = "scalar"
			v.Decimal = &d
			if p.currency.Set {
				if !p.currency.Valid {
					return fail("price requires a 3-letter uppercase ISO currency code")
				}
				c := p.currency.Value
				v.Currency = &c
			} else if updating && prevCurrency != nil {
				c := *prevCurrency
				v.Currency = &c
			}
			return nil
		}
		// Only currency was supplied.
		if !p.currency.Valid {
			return fail("price requires a 3-letter uppercase ISO currency code")
		}
		if !updating || v.State != "scalar" || v.Decimal == nil {
			return fail("supply decimal_value together with currency")
		}
		c := p.currency.Value
		v.Currency = &c
		return nil
	}
	if len(supplied) == 0 {
		return fail(fmt.Sprintf("supply %s or clear: true", wantKey))
	}
	if len(supplied) > 1 {
		return fail(fmt.Sprintf("supply only one typed value (%s)", wantKey))
	}
	if supplied[0] != wantKey {
		return fail(fmt.Sprintf("wrong value key %q (kind %q expects %s)", supplied[0], def.Kind, wantKey))
	}
	clearScalarFields(v)
	switch def.Kind {
	case "text":
		if !p.text.Valid {
			v.State = "null"
			return nil
		}
		val := p.text.Value
		v.State = "scalar"
		v.Text = &val
	case "integer":
		if !p.integer.Valid {
			v.State = "null"
			return nil
		}
		val := p.integer.Value
		v.State = "scalar"
		v.Integer = &val
	case "decimal":
		if !p.decimal.Valid {
			v.State = "null"
			return nil
		}
		val := p.decimal.Value
		v.State = "scalar"
		v.Decimal = &val
	case "boolean":
		if !p.boolean.Valid {
			v.State = "null"
			return nil
		}
		val := p.boolean.Value
		v.State = "scalar"
		v.Boolean = &val
	case "date":
		if !p.date.Valid {
			v.State = "null"
			return nil
		}
		val := p.date.Value
		v.State = "scalar"
		v.Date = &val
	case "instant":
		if !p.instant.Valid {
			v.State = "null"
			return nil
		}
		val := p.instant.Value
		v.State = "scalar"
		v.Instant = &val
	case "reference":
		if !p.reference.Valid {
			v.State = "null"
			return nil
		}
		val := p.reference.Value
		v.State = "scalar"
		v.Reference = &val
	case "json":
		if !p.json.Valid {
			v.State = "null"
			return nil
		}
		val := slices.Clone(p.json.Value)
		v.State = "scalar"
		v.JSON = val
	default:
		return fail(fmt.Sprintf("unsupported field kind %q", def.Kind))
	}
	return nil
}

// ApplyValuePatch merges set_values, add_values and remove_values into a copy of
// existing values without touching unrelated FieldValue entries. pointerBase is
// "/changes" for MCP tools and "" for the direct HTTP PUT /api/v1/content/{id} body.
func ApplyValuePatch(defs []storage.FieldDefinition, existing []storage.FieldValue, patch ValuePatch, pointerBase string) (ValuePatchResult, error) {
	result := ValuePatchResult{
		pointerByID:   make(map[uuid.UUID]string),
		removedBySlot: make(map[patchFieldSlot]string),
	}
	defsByID := make(map[uuid.UUID]storage.FieldDefinition, len(defs))
	for _, f := range defs {
		defsByID[f.ID] = f
	}
	existingByID := make(map[uuid.UUID]storage.FieldValue, len(existing))
	childrenOf := make(map[uuid.UUID][]uuid.UUID, len(existing))
	for _, v := range existing {
		existingByID[v.ID] = v
		if v.ParentID != nil {
			childrenOf[*v.ParentID] = append(childrenOf[*v.ParentID], v.ID)
		}
	}

	// Track containers explicitly receiving a new direct child so removing a
	// OneLayout's layout child only cleans up its enclosing row when not replaced.
	replacedParent := make(map[uuid.UUID]bool)
	for _, a := range patch.AddValues {
		if a.ParentID != nil && *a.ParentID != uuid.Nil {
			replacedParent[*a.ParentID] = true
		}
	}

	// 1. Validate remove_values and expand subtrees.
	removed := make(map[uuid.UUID]bool)
	seenRemove := make(map[uuid.UUID]bool, len(patch.RemoveValues))
	removePtr := make(map[uuid.UUID]string, len(patch.RemoveValues))
	if patch.RemoveValues != nil {
		result.Summary.HasRemovals = true
	}
	for i, id := range patch.RemoveValues {
		ptr := pointerBase + "/remove_values/" + strconv.Itoa(i)
		if id == uuid.Nil {
			return result, &ValuePatchError{Pointer: ptr, Reason: "value_id must be a non-nil UUID"}
		}
		if seenRemove[id] {
			return result, &ValuePatchError{Pointer: ptr, ValueID: id, Reason: "duplicate value_id in remove_values"}
		}
		seenRemove[id] = true
		v, ok := existingByID[id]
		if !ok {
			return result, &ValuePatchError{Pointer: ptr, ValueID: id, Reason: "value_id was not found in this article"}
		}
		root := id
		if v.ParentID != nil {
			if parentVal, ok := existingByID[*v.ParentID]; ok && defsByID[parentVal.FieldID].OneLayout && !replacedParent[parentVal.ID] {
				root = parentVal.ID
			}
		}
		stack := []uuid.UUID{root}
		for len(stack) > 0 {
			curr := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if removed[curr] {
				continue
			}
			removed[curr] = true
			removePtr[curr] = ptr
			if rv, ok := existingByID[curr]; ok {
				parent := uuid.Nil
				if rv.ParentID != nil {
					parent = *rv.ParentID
				}
				slot := patchFieldSlot{parent, rv.FieldID}
				if _, exists := result.removedBySlot[slot]; !exists {
					result.removedBySlot[slot] = ptr
				}
			}
			stack = append(stack, childrenOf[curr]...)
		}
	}
	result.Summary.RemovedCount = len(removed)

	// 2. Validate set_values for duplicates, unknown IDs, container targets, and remove conflicts.
	seenSet := make(map[uuid.UUID]bool, len(patch.SetValues))
	setIndex := make(map[uuid.UUID]int, len(patch.SetValues))
	for i, s := range patch.SetValues {
		ptr := pointerBase + "/set_values/" + strconv.Itoa(i)
		if s.ValueID == uuid.Nil {
			return result, &ValuePatchError{Pointer: ptr + "/value_id", Reason: "value_id must be a non-nil UUID"}
		}
		if seenSet[s.ValueID] {
			return result, &ValuePatchError{Pointer: ptr + "/value_id", ValueID: s.ValueID, Reason: "duplicate value_id in set_values"}
		}
		seenSet[s.ValueID] = true
		v, ok := existingByID[s.ValueID]
		if !ok {
			return result, &ValuePatchError{Pointer: ptr + "/value_id", ValueID: s.ValueID, Reason: "value_id was not found in this article"}
		}
		def, defOK := defsByID[v.FieldID]
		if !defOK {
			return result, &ValuePatchError{Pointer: ptr + "/value_id", ValueID: s.ValueID, FieldID: v.FieldID, Reason: "value references an unknown schema field"}
		}
		if removed[s.ValueID] {
			return result, &ValuePatchError{Pointer: ptr + "/value_id", ValueID: s.ValueID, FieldID: def.ID, FieldKey: def.Key, Reason: "value cannot be both updated and removed"}
		}
		if v.State == "container" || def.Kind == "container" {
			return result, &ValuePatchError{Pointer: ptr, ValueID: s.ValueID, FieldID: def.ID, FieldKey: def.Key, Reason: "container values cannot be updated with set_values; update their child values or use add_values/remove_values"}
		}
		setIndex[s.ValueID] = i
		result.pointerByID[s.ValueID] = ptr
	}

	// 3. Build working copy with removed values filtered out and set_values applied in place.
	values := make([]storage.FieldValue, 0, len(existing)-len(removed)+len(patch.AddValues))
	for _, orig := range existing {
		if removed[orig.ID] {
			continue
		}
		v := orig
		if idx, updated := setIndex[v.ID]; updated {
			s := patch.SetValues[idx]
			def := defsByID[v.FieldID]
			ptr := pointerBase + "/set_values/" + strconv.Itoa(idx)
			if err := applyScalarPayload(&v, def, s.payload(), ptr, true); err != nil {
				return result, err
			}
			result.Summary.UpdatedValues = append(result.Summary.UpdatedValues, ValueChangeEntry{
				ValueID:  v.ID,
				FieldID:  def.ID,
				FieldKey: def.Key,
				ParentID: cloneUUIDPtr(v.ParentID),
			})
		}
		values = append(values, v)
	}

	// Maintain live index for add_values positioning and parent lookup.
	liveByID := make(map[uuid.UUID]storage.FieldValue, len(values)+len(patch.AddValues))
	for _, v := range values {
		liveByID[v.ID] = v
	}

	// 4. Apply add_values sequentially.
	for i, add := range patch.AddValues {
		ptr := pointerBase + "/add_values/" + strconv.Itoa(i)
		if err := applyAddValue(&values, liveByID, defsByID, removed, &result, add, ptr); err != nil {
			return result, err
		}
	}

	// Prune optional non-repeatable group containers left with zero children
	// after removals so empty optional groups do not linger as hollow rows.
	if len(removed) > 0 {
		for changed := true; changed; {
			changed = false
			hasChild := make(map[uuid.UUID]bool, len(values))
			for _, v := range values {
				if v.ParentID != nil {
					hasChild[*v.ParentID] = true
				}
			}
			kept := make([]storage.FieldValue, 0, len(values))
			for _, v := range values {
				def, ok := defsByID[v.FieldID]
				if ok && v.State == "container" && def.MaxRows == 1 && !def.OneLayout && !def.Required && def.MinRows == 0 && !hasChild[v.ID] {
					if _, wasExisting := existingByID[v.ID]; wasExisting {
						changed = true
						continue
					}
				}
				kept = append(kept, v)
			}
			values = kept
		}
	}

	result.Values = values
	return result, nil
}

func cloneUUIDPtr(id *uuid.UUID) *uuid.UUID {
	if id == nil {
		return nil
	}
	v := *id
	return &v
}

func parentUUID(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil
	}
	return *id
}

func applyAddValue(
	values *[]storage.FieldValue,
	liveByID map[uuid.UUID]storage.FieldValue,
	defsByID map[uuid.UUID]storage.FieldDefinition,
	removed map[uuid.UUID]bool,
	result *ValuePatchResult,
	add AddFieldValue,
	ptr string,
) error {
	if add.FieldID == uuid.Nil {
		return &ValuePatchError{Pointer: ptr + "/field_id", Reason: "field_id is required"}
	}
	def, ok := defsByID[add.FieldID]
	if !ok {
		return &ValuePatchError{Pointer: ptr + "/field_id", FieldID: add.FieldID, Reason: "unknown field_id"}
	}
	// Validate positioning options.
	posSpecs := 0
	if add.After != nil {
		posSpecs++
		if *add.After == uuid.Nil {
			return &ValuePatchError{Pointer: ptr + "/after", FieldID: def.ID, FieldKey: def.Key, Reason: "after must be a non-nil UUID"}
		}
	}
	if add.Before != nil {
		posSpecs++
		if *add.Before == uuid.Nil {
			return &ValuePatchError{Pointer: ptr + "/before", FieldID: def.ID, FieldKey: def.Key, Reason: "before must be a non-nil UUID"}
		}
	}
	if add.Position != "" {
		posSpecs++
		if add.Position != "start" && add.Position != "end" {
			return &ValuePatchError{Pointer: ptr + "/position", FieldID: def.ID, FieldKey: def.Key, Reason: "position must be \"start\" or \"end\""}
		}
	}
	if posSpecs > 1 {
		return &ValuePatchError{Pointer: ptr, FieldID: def.ID, FieldKey: def.Key, Reason: "specify at most one of after, before, or position"}
	}

	// Validate parent_value_id.
	var parentFieldID uuid.UUID
	var targetParent *uuid.UUID
	if add.ParentID != nil {
		if *add.ParentID == uuid.Nil {
			return &ValuePatchError{Pointer: ptr + "/parent_value_id", FieldID: def.ID, FieldKey: def.Key, Reason: "parent_value_id must not be the nil UUID"}
		}
		if removed[*add.ParentID] {
			return &ValuePatchError{Pointer: ptr + "/parent_value_id", ValueID: *add.ParentID, FieldID: def.ID, FieldKey: def.Key, Reason: "parent_value_id is being removed"}
		}
		pv, exists := liveByID[*add.ParentID]
		if !exists {
			return &ValuePatchError{Pointer: ptr + "/parent_value_id", ValueID: *add.ParentID, FieldID: def.ID, FieldKey: def.Key, Reason: "parent_value_id was not found in this article"}
		}
		if pv.State != "container" {
			return &ValuePatchError{Pointer: ptr + "/parent_value_id", ValueID: *add.ParentID, FieldID: def.ID, FieldKey: def.Key, Reason: "parent_value_id must reference a container value"}
		}
		parentFieldID = pv.FieldID
		targetParent = cloneUUIDPtr(add.ParentID)
	}

	// Shorthand support: adding a OneLayout layout choice directly under the
	// OneLayout list's parent automatically creates its enclosing flexible row.
	shorthandWrapped := false
	if def.ParentID != uuid.Nil {
		if schemaParent, ok := defsByID[def.ParentID]; ok && schemaParent.OneLayout && parentFieldID == schemaParent.ParentID {
			inner := add
			inner.ParentID = nil
			inner.After = nil
			inner.Before = nil
			inner.Position = ""
			wrapped := AddFieldValue{
				FieldID:  schemaParent.ID,
				ParentID: targetParent,
				After:    add.After,
				Before:   add.Before,
				Position: add.Position,
				Children: []AddFieldValue{inner},
			}
			def = schemaParent
			add = wrapped
			shorthandWrapped = true
		}
	}

	if parentFieldID != def.ParentID {
		if def.ParentID == uuid.Nil {
			return &ValuePatchError{Pointer: ptr + "/parent_value_id", FieldID: def.ID, FieldKey: def.Key, Reason: "top-level field must not have a parent_value_id"}
		}
		if targetParent == nil {
			return &ValuePatchError{Pointer: ptr + "/parent_value_id", FieldID: def.ID, FieldKey: def.Key, Reason: "nested field requires parent_value_id"}
		}
		return &ValuePatchError{Pointer: ptr + "/parent_value_id", ValueID: *targetParent, FieldID: def.ID, FieldKey: def.Key, Reason: "parent_value_id does not match the parent field in the schema"}
	}

	// Build the subtree (root + children) first so any nested errors abort cleanly.
	var built []storage.FieldValue
	var builtEntries []ValueChangeEntry
	var builtPointers []string
	if err := buildAddedSubtree(defsByID, add, targetParent, ptr, 0, shorthandWrapped, len(*values), &built, &builtEntries, &builtPointers); err != nil {
		return err
	}

	// Compute sibling insertion position and ordinal under targetParent.
	parentKey := parentUUID(targetParent)
	var sibIndices []int
	for idx, v := range *values {
		if parentUUID(v.ParentID) == parentKey {
			sibIndices = append(sibIndices, idx)
		}
	}
	slices.SortStableFunc(sibIndices, func(a, b int) int {
		return cmp.Compare((*values)[a].Ordinal, (*values)[b].Ordinal)
	})

	resolveSibling := func(refID uuid.UUID, fieldName string) (int, error) {
		if removed[refID] {
			return -1, &ValuePatchError{Pointer: ptr + "/" + fieldName, ValueID: refID, FieldID: def.ID, FieldKey: def.Key, Reason: fieldName + " references a value being removed"}
		}
		for pos, idx := range sibIndices {
			if (*values)[idx].ID == refID {
				return pos, nil
			}
		}
		// Allow referencing a OneLayout's layout child ID as the sibling anchor.
		if refVal, ok := liveByID[refID]; ok && refVal.ParentID != nil {
			if enclosing, ok := liveByID[*refVal.ParentID]; ok && defsByID[enclosing.FieldID].OneLayout {
				for pos, idx := range sibIndices {
					if (*values)[idx].ID == enclosing.ID {
						return pos, nil
					}
				}
			}
		}
		return -1, &ValuePatchError{Pointer: ptr + "/" + fieldName, ValueID: refID, FieldID: def.ID, FieldKey: def.Key, Reason: fieldName + " does not reference a sibling under this parent"}
	}

	insertPos := len(sibIndices)
	switch {
	case add.After != nil:
		pos, err := resolveSibling(*add.After, "after")
		if err != nil {
			return err
		}
		insertPos = pos + 1
	case add.Before != nil:
		pos, err := resolveSibling(*add.Before, "before")
		if err != nil {
			return err
		}
		insertPos = pos
	case add.Position == "start":
		found := -1
		for pos, idx := range sibIndices {
			if (*values)[idx].FieldID == def.ID {
				found = pos
				break
			}
		}
		if found >= 0 {
			insertPos = found
		}
	}

	var newOrdinal int64
	if len(sibIndices) == 0 {
		newOrdinal = 0
	} else if insertPos == len(sibIndices) {
		newOrdinal = (*values)[sibIndices[len(sibIndices)-1]].Ordinal + 1
	} else if insertPos == 0 {
		newOrdinal = (*values)[sibIndices[0]].Ordinal
		prevOrd := newOrdinal
		for j := 0; j < len(sibIndices); j++ {
			if (*values)[sibIndices[j]].Ordinal <= prevOrd {
				(*values)[sibIndices[j]].Ordinal = prevOrd + 1
				liveByID[(*values)[sibIndices[j]].ID] = (*values)[sibIndices[j]]
			}
			prevOrd = (*values)[sibIndices[j]].Ordinal
		}
	} else {
		newOrdinal = (*values)[sibIndices[insertPos-1]].Ordinal + 1
		prevOrd := newOrdinal
		for j := insertPos; j < len(sibIndices); j++ {
			if (*values)[sibIndices[j]].Ordinal <= prevOrd {
				(*values)[sibIndices[j]].Ordinal = prevOrd + 1
				liveByID[(*values)[sibIndices[j]].ID] = (*values)[sibIndices[j]]
			}
			prevOrd = (*values)[sibIndices[j]].Ordinal
		}
	}

	built[0].Ordinal = newOrdinal
	ordCopy := newOrdinal
	builtEntries[0].Ordinal = &ordCopy

	// Splice built subtree into the slice at the logical sibling position so both
	// slice order and ordinal order stay consistent.
	if insertPos == len(sibIndices) {
		*values = append(*values, built...)
	} else {
		spliceAt := sibIndices[insertPos]
		updated := make([]storage.FieldValue, 0, len(*values)+len(built))
		updated = append(updated, (*values)[:spliceAt]...)
		updated = append(updated, built...)
		updated = append(updated, (*values)[spliceAt:]...)
		*values = updated
	}

	for i, v := range built {
		liveByID[v.ID] = v
		result.pointerByID[v.ID] = builtPointers[i]
	}
	result.Summary.AddedValues = append(result.Summary.AddedValues, builtEntries...)
	return nil
}

func buildAddedSubtree(
	defsByID map[uuid.UUID]storage.FieldDefinition,
	add AddFieldValue,
	parentID *uuid.UUID,
	ptr string,
	depth int,
	shorthandWrapped bool,
	existingCount int,
	built *[]storage.FieldValue,
	entries *[]ValueChangeEntry,
	pointers *[]string,
) error {
	if depth > storage.MaxNestingDepth {
		return &ValuePatchError{Pointer: ptr, Reason: "nesting depth limit exceeded"}
	}
	if existingCount+len(*built) >= storage.MaxFieldValues {
		return &ValuePatchError{Pointer: ptr, Reason: fmt.Sprintf("exceeds maximum of %d field values", storage.MaxFieldValues)}
	}
	if add.FieldID == uuid.Nil {
		return &ValuePatchError{Pointer: ptr + "/field_id", Reason: "field_id is required"}
	}
	def, ok := defsByID[add.FieldID]
	if !ok {
		return &ValuePatchError{Pointer: ptr + "/field_id", FieldID: add.FieldID, Reason: "unknown field_id"}
	}
	if depth > 0 {
		if add.ParentID != nil {
			return &ValuePatchError{Pointer: ptr + "/parent_value_id", FieldID: def.ID, FieldKey: def.Key, Reason: "nested children inherit parent_value_id automatically"}
		}
		if add.After != nil || add.Before != nil || add.Position != "" {
			return &ValuePatchError{Pointer: ptr, FieldID: def.ID, FieldKey: def.Key, Reason: "nested children use array order; omit after, before, and position"}
		}
	}

	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	v := storage.FieldValue{
		ID:       id,
		FieldID:  def.ID,
		ParentID: cloneUUIDPtr(parentID),
		Kind:     def.Kind,
	}
	if def.Kind == "container" {
		if add.payload().anySet() {
			return &ValuePatchError{Pointer: ptr, FieldID: def.ID, FieldKey: def.Key, Reason: "container fields must not carry scalar values"}
		}
		rowID, err := uuid.NewV7()
		if err != nil {
			return err
		}
		layout := def.Layout
		v.State = "container"
		v.RowID = &rowID
		v.Layout = &layout
		*built = append(*built, v)
		*entries = append(*entries, ValueChangeEntry{
			ValueID:  v.ID,
			FieldID:  def.ID,
			FieldKey: def.Key,
			ParentID: cloneUUIDPtr(v.ParentID),
			RowID:    cloneUUIDPtr(v.RowID),
			Layout:   &layout,
		})
		*pointers = append(*pointers, ptr)

		for ci, child := range add.Children {
			cPtr := ptr + "/children/" + strconv.Itoa(ci)
			if shorthandWrapped && ci == 0 {
				cPtr = ptr
			}
			if child.FieldID == uuid.Nil {
				return &ValuePatchError{Pointer: cPtr + "/field_id", Reason: "field_id is required"}
			}
			cDef, ok := defsByID[child.FieldID]
			if !ok {
				return &ValuePatchError{Pointer: cPtr + "/field_id", FieldID: child.FieldID, Reason: "unknown field_id"}
			}
			// Nested OneLayout shorthand inside children (e.g., adding a layout child under a repeater row).
			nestedWrapped := false
			if cDef.ParentID != uuid.Nil {
				if cSchemaParent, ok := defsByID[cDef.ParentID]; ok && cSchemaParent.OneLayout && def.ID == cSchemaParent.ParentID {
					child = AddFieldValue{FieldID: cSchemaParent.ID, Children: []AddFieldValue{child}}
					cDef = cSchemaParent
					nestedWrapped = true
				}
			}
			if cDef.ParentID != def.ID {
				return &ValuePatchError{Pointer: cPtr + "/field_id", FieldID: cDef.ID, FieldKey: cDef.Key, Reason: fmt.Sprintf("field %q is not a direct child of %q", cDef.Key, def.Key)}
			}
			childStart := len(*built)
			if err := buildAddedSubtree(defsByID, child, &v.ID, cPtr, depth+1, nestedWrapped, existingCount, built, entries, pointers); err != nil {
				return err
			}
			ord := int64(ci)
			(*built)[childStart].Ordinal = ord
			ordCopy := ord
			(*entries)[childStart].Ordinal = &ordCopy
		}
		return nil
	}

	if len(add.Children) > 0 {
		return &ValuePatchError{Pointer: ptr + "/children", FieldID: def.ID, FieldKey: def.Key, Reason: "only container fields can have children"}
	}
	if err := applyScalarPayload(&v, def, add.payload(), ptr, false); err != nil {
		return err
	}
	*built = append(*built, v)
	*entries = append(*entries, ValueChangeEntry{
		ValueID:  v.ID,
		FieldID:  def.ID,
		FieldKey: def.Key,
		ParentID: cloneUUIDPtr(v.ParentID),
	})
	*pointers = append(*pointers, ptr)
	return nil
}
