package importer

import (
	"encoding/json"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// acfTabs scans one sibling list. The current group persists through
// unsupported fields, but cannot cross field groups or parent definitions.
type acfTabs struct {
	typeID        uuid.UUID
	sourceGroup   string
	review        *ACFSchemaReview
	groupID       uuid.UUID
	placement     string
	current       storage.FieldTab
	rendered      bool
	path          string
	renderedPaths map[string]bool
}

func (t *acfTabs) next(field ACFField) {
	t.current, t.rendered = storage.FieldTab{}, false
	t.path = field.Path
	switch {
	case activeACFCondition(field.ConditionalLogic):
		// Keep conditional tabs in the unresolved condition report. Never
		// place their following fields under a preceding unconditional tab.
		t.groupID = uuid.Nil
		return
	case field.Key == "" || strings.TrimSpace(field.Label) == "" ||
		!utf8.ValidString(field.Label) || utf8.RuneCountInString(field.Label) > 160 ||
		strings.IndexFunc(field.Label, unicode.IsControl) >= 0:
		t.groupID = uuid.Nil
		return
	}
	if enabledFlag(field.Endpoint) || t.groupID == uuid.Nil {
		t.groupID = t.identity("acf-tab-group:", field.Key)
		t.placement = "top"
		var placement string
		if json.Unmarshal(field.Placement, &placement) == nil && placement == "left" {
			t.placement = "left"
		}
	}
	t.current = storage.FieldTab{
		GroupID: t.groupID, ID: t.identity("acf-tab:", field.Key), Label: field.Label, Placement: t.placement,
	}
}

func (t *acfTabs) identity(kind, key string) uuid.UUID {
	return uuid.NewSHA1(t.typeID, []byte(kind+strconv.Quote(t.sourceGroup)+":"+strconv.Quote(key)))
}

func (t *acfTabs) fieldTab() storage.FieldTab {
	if t.current.ID != uuid.Nil && !t.rendered {
		t.rendered = true
		t.review.RenderableTabs++
		t.renderedPaths[t.path] = true
	}
	return t.current
}
