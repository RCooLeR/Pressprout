package importer

import (
	"encoding/json"
	"strings"

	"pressprout/internal/storage"
)

type acfPermissions uint8

const (
	acfAdmin acfPermissions = 1 << iota
	acfEditor
)

func (p acfPermissions) intersect(other acfPermissions) acfPermissions {
	if p == 0 {
		return other
	}
	if other == 0 {
		return p
	}
	if both := p & other; both != 0 {
		return both
	}
	return acfAdmin
}

func (p acfPermissions) editRoles() (storage.FieldEditRoles, error) {
	var roles []string
	if p&acfAdmin != 0 {
		roles = append(roles, "admin")
	}
	if p&acfEditor != 0 {
		roles = append(roles, "editor")
	}
	return storage.NewFieldEditRoles(roles)
}

func (out *ACFCompilation) reviewACFPermissions(path, reason string) {
	out.Review.RoleRestrictionsForReview++
	out.issue(path, "unresolved_field_permissions", reason)
}

func (out *ACFCompilation) compileACFEGroupPermissions(raw json.RawMessage, path string) acfPermissions {
	// Current ACFE uses an object for group settings, sometimes an empty PHP
	// array. Other settings have no bearing on editor field permissions.
	switch strings.TrimSpace(string(raw)) {
	case "", "null", "false", `""`:
		return 0
	}
	var settings struct {
		Permissions json.RawMessage `json:"permissions"`
	}
	if json.Unmarshal(raw, &settings) != nil {
		var empty []json.RawMessage
		if json.Unmarshal(raw, &empty) == nil && len(empty) == 0 {
			return 0
		}
		out.reviewACFPermissions(path, "invalid_group_settings_admin_only")
		return acfAdmin
	}
	return out.compileACFPermissions(settings.Permissions, path)
}

func (out *ACFCompilation) compileACFPermissions(raw json.RawMessage, path string) acfPermissions {
	switch strings.TrimSpace(string(raw)) {
	case "", `""`, "false", "null":
		return 0
	}
	var roles []string
	if len(raw) > 32<<10 || json.Unmarshal(raw, &roles) != nil || len(roles) > 256 {
		out.reviewACFPermissions(path, "invalid_permissions_admin_only")
		return acfAdmin
	}
	if len(roles) == 0 {
		return 0
	}
	var p acfPermissions
	var unknown bool
	for _, role := range roles {
		switch role {
		case "administrator":
			p |= acfAdmin
		case "editor":
			p |= acfEditor
		default:
			unknown = true
		}
	}
	if unknown {
		out.reviewACFPermissions(path, "wordpress_role_mapping_required")
	}
	if p == 0 {
		return acfAdmin
	}
	return p
}
