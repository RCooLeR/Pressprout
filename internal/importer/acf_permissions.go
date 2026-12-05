package importer

import (
	"encoding/json"
	"strings"
)

// ACF and ACF Extended field permissions name WordPress roles. Pressprout has
// no field-level permissions: a capability holds its whole area. The compiler
// imports a restricted field for everyone who edits the article and reports
// the restriction as presentation it did not transfer.

// acfRestricted reports whether an ACF permissions setting names any role.
// A setting that cannot be read is reported too.
func acfRestricted(raw json.RawMessage) bool {
	switch strings.TrimSpace(string(raw)) {
	case "", `""`, "false", "null":
		return false
	}
	var roles []json.RawMessage
	return json.Unmarshal(raw, &roles) != nil || len(roles) != 0
}

// acfeGroupRestricted reports whether ACF Extended group settings restrict
// the group to roles. Current ACFE stores an object, sometimes an empty PHP
// array; other settings have no bearing on field permissions.
func acfeGroupRestricted(raw json.RawMessage) bool {
	switch strings.TrimSpace(string(raw)) {
	case "", "null", "false", `""`:
		return false
	}
	var settings struct {
		Permissions json.RawMessage `json:"permissions"`
	}
	if json.Unmarshal(raw, &settings) != nil {
		var empty []json.RawMessage
		return json.Unmarshal(raw, &empty) != nil || len(empty) != 0
	}
	return acfRestricted(settings.Permissions)
}

func (out *ACFCompilation) reportACFPermissions(path string) {
	out.issue(path, "presentation_not_transferred", "field_permissions")
}
