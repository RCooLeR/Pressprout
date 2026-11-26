package importer

import (
	"bytes"
	"strings"

	"github.com/google/uuid"
)

type cloneReview struct {
	resolved int
	issues   []ACFSchemaIssue
}

type cloneResolver struct {
	groups    map[string][]ACFGroup
	fields    acfDefinitions
	allowed   map[string]bool
	active    map[string]bool
	remaining int
	review    cloneReview
}

// Expand only occurrences chosen for the destination screen. Targets may be
// declared in a separate Local JSON group with different location rules.
func resolveACFClones(selected, full acfCatalog) (acfCatalog, cloneReview, error) {
	if full.inventory.CloneReferences["total"] == 0 && full.inventory.FieldKinds["clone"] == 0 {
		return selected, cloneReview{}, nil
	}
	r := cloneResolver{groups: map[string][]ACFGroup{}, fields: full.definitions, allowed: map[string]bool{},
		active: map[string]bool{}, remaining: 10000}
	for _, group := range full.groups {
		r.groups[group.Key] = append(r.groups[group.Key], group)
		var scratch ACFCompilation
		permitted := scratch.compileACFPermissions(group.Permissions, group.Path) == 0 &&
			scratch.compileACFEGroupPermissions(group.ACFE, group.Path) == 0
		for _, field := range group.Fields {
			if strings.HasPrefix(field.Key, "field_") && permitted {
				r.allowed[field.Key] = true
			}
		}
	}
	groups := append([]ACFGroup(nil), selected.groups...)
	for i := range groups {
		groups[i].Fields, _ = r.expand(groups[i].Fields, uuid.Nil, "", 1)
	}
	conflicts := conflictingACFClonePaths(groups)
	for i := range groups {
		groups[i].Fields = omitConflictingACFClones(groups[i].Fields, conflicts)
	}
	for path := range conflicts {
		r.review.issues = append(r.review.issues, ACFSchemaIssue{Path: path, Category: "unresolved_clone", Reason: "ambiguous_storage_path"})
		r.review.resolved--
	}
	catalog, err := catalogACFGroups(groups)
	return catalog, r.review, err
}

func (r *cloneResolver) expand(fields []ACFField, namespace uuid.UUID, site string, depth int) ([]ACFField, string) {
	if depth > 16 && len(fields) != 0 {
		return nil, "expansion_depth_exceeded"
	}
	var out []ACFField
	for _, field := range fields {
		if field.Type == "clone" {
			expanded, reason := r.clone(field, namespace, site, depth)
			if reason != "" {
				if site != "" {
					return nil, reason
				}
				r.review.issues = append(r.review.issues, ACFSchemaIssue{Path: field.Path, Category: "unresolved_clone", Reason: reason})
				continue
			}
			if site == "" {
				r.review.resolved++
			}
			out = append(out, expanded...)
			continue
		}
		if site != "" {
			if r.remaining == 0 {
				return nil, "expansion_budget_exceeded"
			}
			r.remaining--
			if !mappingKey.MatchString(field.Key) || !strings.HasPrefix(field.Key, "field_") || field.Name == "" ||
				activeACFCondition(field.ConditionalLogic) || field.Type == "tab" || field.Type == "accordion" || field.Type == "message" {
				return nil, "unsupported_target_field"
			}
			field.cloneSite, field.cloneOrigin = site, field.Key
			field.Key = cloneFieldKey(namespace, field.Key)
		}
		var reason string
		field.SubFields, reason = r.expand(field.SubFields, namespace, site, depth+1)
		if reason != "" {
			return nil, reason
		}
		field.Layouts = append([]ACFLayout(nil), field.Layouts...)
		for i := range field.Layouts {
			layout := &field.Layouts[i]
			if site != "" && activeACFCondition(layout.ConditionalLogic) {
				return nil, "unsupported_target_layout_condition"
			}
			layout.Fields, reason = r.expand(layout.Fields, namespace, site, depth+1)
			if reason != "" {
				return nil, reason
			}
		}
		out = append(out, field)
	}
	return out, ""
}

func cloneFieldKey(namespace uuid.UUID, key string) string {
	return "field_clone_" + strings.ReplaceAll(uuid.NewSHA1(namespace, []byte(key)).String(), "-", "")
}

func (r *cloneResolver) clone(field ACFField, namespace uuid.UUID, site string, depth int) ([]ACFField, string) {
	if depth > 16 || r.active[field.Key] {
		return nil, "cyclic_or_deep_reference"
	}
	if strings.TrimSpace(field.Name) == "" || !mappingKey.MatchString(field.Key) || len(field.Clone) == 0 || len(field.Clone) > 64 ||
		len(field.SubFields) != 0 || len(field.Layouts) != 0 || activeACFCondition(field.ConditionalLogic) ||
		!cloneFlag(field.ClonePrefixName) || !cloneFlag(field.ClonePrefixLabel) {
		return nil, "unsupported_clone_settings"
	}
	if site == "" {
		site = field.Path
	}
	display := string(bytes.TrimSpace(field.CloneDisplay))
	group := display == `"group"`
	if !group && display != "" && display != `"seamless"` {
		return nil, "unsupported_clone_display"
	}
	prefix := enabledFlag(field.ClonePrefixName)
	switch layout := string(bytes.TrimSpace(field.CloneLayout)); {
	case group && layout != "" && layout != `""` && layout != `"block"`:
		return nil, "unsupported_group_presentation"
	}
	copied := namespace != uuid.Nil
	r.active[field.Key] = true
	defer delete(r.active, field.Key)
	namespace = uuid.NewSHA1(namespace, []byte("acf-clone:"+field.Key))
	var selected []ACFField
	seen := map[string]bool{}
	for _, target := range field.Clone {
		if seen[target] {
			return nil, "repeated_target"
		}
		seen[target] = true
		switch {
		case strings.HasPrefix(target, "field_"):
			match := r.fields[target]
			if len(match) != 1 {
				return nil, cloneTargetReason(len(match))
			}
			if !r.allowed[target] {
				return nil, "nested_or_restricted_target"
			}
			selected = append(selected, match[0])
		case strings.HasPrefix(target, "group_"):
			match := r.groups[target]
			if len(match) != 1 {
				return nil, cloneTargetReason(len(match))
			}
			var scratch ACFCompilation
			if scratch.compileACFPermissions(match[0].Permissions, match[0].Path) != 0 ||
				scratch.compileACFEGroupPermissions(match[0].ACFE, match[0].Path) != 0 {
				return nil, "restricted_target_group"
			}
			selected = append(selected, match[0].Fields...)
		default:
			return nil, "unsupported_target_reference"
		}
	}
	distinct := map[string]bool{}
	for _, target := range selected {
		if distinct[target.Key] {
			return nil, "repeated_target"
		}
		distinct[target.Key] = true
	}
	if len(selected) == 0 {
		return nil, "missing_target"
	}
	expanded, reason := r.expand(selected, namespace, site, depth+1)
	if reason != "" {
		return nil, reason
	}
	for i := range expanded {
		child := &expanded[i]
		if !group && prefix {
			child.Name = field.Name + "_" + child.Name
		}
		if enabledFlag(field.ClonePrefixLabel) {
			child.Label = strings.TrimSpace(field.Label + " " + child.Label)
		}
	}
	if group {
		field.Type, field.SubFields, field.Clone, field.cloneSite = "group", expanded, nil, site
		field.cloneWrapper, field.cloneUnprefixed = true, !prefix
		// A clone declared on the selected screen keeps its own key.
		// A clone copied through another clone needs its own identity.
		if copied {
			field.cloneOrigin = field.Key
			field.Key = cloneFieldKey(namespace, field.Key)
		}
		return []ACFField{field}, ""
	}
	if !disabledACFChoiceFlag(field.Permissions) {
		return nil, "seamless_clone_permissions_require_review"
	}
	return expanded, ""
}

func cloneFlag(raw []byte) bool {
	return disabledACFChoiceFlag(raw) || enabledFlag(raw)
}

func cloneTargetReason(matches int) string {
	if matches == 0 {
		return "missing_target"
	}
	return "ambiguous_target"
}

// Treat prefixed ordinary fields and expanded group children as sharing one
// WordPress storage space. Remove every involved clone rather than choosing a
// winner based on the ordering of Local JSON.
func conflictingACFClonePaths(groups []ACFGroup) map[string]bool {
	seen := map[string][]string{}
	conflicts := map[string]bool{}
	var walk func([]ACFField, string)
	walk = func(fields []ACFField, prefix string) {
		for _, field := range fields {
			if field.Name == "" || field.Type == "tab" || field.Type == "message" || field.Type == "accordion" {
				continue
			}
			name := prefix + field.Name
			if field.cloneUnprefixed {
				walk(field.SubFields, prefix)
				continue
			}
			for _, other := range seen[name] {
				if other != "" {
					conflicts[other] = true
				}
				if field.cloneSite != "" {
					conflicts[field.cloneSite] = true
				}
			}
			seen[name] = append(seen[name], field.cloneSite)
			switch field.Type {
			case "group":
				walk(field.SubFields, name+"_")
			case "repeater":
				walk(field.SubFields, name+"_{row}_")
			case "flexible_content":
				for _, layout := range field.Layouts {
					walk(layout.Fields, name+"_{row:"+layout.Name+"}_")
				}
			}
		}
	}
	for _, group := range groups {
		walk(group.Fields, "")
	}
	return conflicts
}

func omitConflictingACFClones(fields []ACFField, conflicts map[string]bool) []ACFField {
	out := fields[:0]
	for _, field := range fields {
		if conflicts[field.cloneSite] {
			continue
		}
		field.SubFields = omitConflictingACFClones(field.SubFields, conflicts)
		for i := range field.Layouts {
			field.Layouts[i].Fields = omitConflictingACFClones(field.Layouts[i].Fields, conflicts)
		}
		out = append(out, field)
	}
	return out
}
