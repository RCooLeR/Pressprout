package storage

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// FieldTab groups sibling definitions in the editor without changing their values.
type FieldTab struct {
	GroupID   uuid.UUID `json:"group_id"`
	ID        uuid.UUID `json:"id"`
	Label     string    `json:"label"`
	Placement string    `json:"placement"`
}

func validateFieldTabs(fields []FieldDefinition) error {
	type group struct {
		parent    uuid.UUID
		placement string
	}
	var groups map[uuid.UUID]group
	var tabs map[uuid.UUID]FieldTab
	for _, field := range fields {
		tab := field.EditorTab
		if tab == (FieldTab{}) {
			continue
		}
		if tab.GroupID == uuid.Nil || tab.ID == uuid.Nil || strings.TrimSpace(tab.Label) == "" ||
			!utf8.ValidString(tab.Label) || utf8.RuneCountInString(tab.Label) > 160 ||
			strings.IndexFunc(tab.Label, unicode.IsControl) >= 0 ||
			(tab.Placement != "top" && tab.Placement != "left") {
			return fmt.Errorf("%w: invalid editor tab", ErrInvalid)
		}
		if groups == nil {
			groups = make(map[uuid.UUID]group)
			tabs = make(map[uuid.UUID]FieldTab)
		}
		scope := group{field.ParentID, tab.Placement}
		if prior, exists := groups[tab.GroupID]; exists && prior != scope {
			return fmt.Errorf("%w: conflicting editor tab group scope or placement", ErrInvalid)
		}
		if prior, exists := tabs[tab.ID]; exists && prior != tab {
			return fmt.Errorf("%w: conflicting editor tab identity or label", ErrInvalid)
		}
		groups[tab.GroupID], tabs[tab.ID] = scope, tab
	}
	return nil
}
