package storage

import (
	"errors"
	"reflect"
	"strconv"
	"testing"

	"github.com/google/uuid"
)

func TestValidateEditorPreferences(t *testing.T) {
	typeID := uuid.New().String()
	valid := EditorPreferences{
		Boxes: map[string]PostBoxLayout{
			"default": {Order: []string{"publish", "fields:main"}, Collapsed: []string{"seo"}, Opened: []string{"tools"}, Hidden: []string{"discussion"}, Shown: []string{"field-data"}},
			typeID:    {Order: []string{"fields:side_notes", "featured"}},
		},
		Editors: []ArticleEditorChoice{{ContentID: uuid.New(), Editor: "block"}, {ContentID: uuid.New(), Editor: "classic"}},
	}
	if err := ValidateEditorPreferences(valid); err != nil {
		t.Fatal(err)
	}
	if err := ValidateEditorPreferences(EditorPreferences{}); err != nil {
		t.Fatal(err)
	}
	repeated := uuid.New()
	tooMany := make([]string, MaxEditorBoxIDs+1)
	for i := range tooMany {
		tooMany[i] = "box-" + strconv.Itoa(i)
	}
	for name, invalid := range map[string]EditorPreferences{
		"layout key":    {Boxes: map[string]PostBoxLayout{"Book": {}}},
		"nil type":      {Boxes: map[string]PostBoxLayout{uuid.Nil.String(): {}}},
		"upper type":    {Boxes: map[string]PostBoxLayout{"0A5E1B4C-7A2B-4C3D-8E9F-001122334455": {}}},
		"box id":        {Boxes: map[string]PostBoxLayout{"default": {Order: []string{"SEO"}}}},
		"repeated box":  {Boxes: map[string]PostBoxLayout{"default": {Hidden: []string{"seo", "seo"}}}},
		"too many":      {Boxes: map[string]PostBoxLayout{"default": {Collapsed: tooMany}}},
		"editor":        {Editors: []ArticleEditorChoice{{ContentID: uuid.New(), Editor: "gutenberg"}}},
		"nil article":   {Editors: []ArticleEditorChoice{{Editor: "block"}}},
		"repeated item": {Editors: []ArticleEditorChoice{{ContentID: repeated, Editor: "block"}, {ContentID: repeated, Editor: "classic"}}},
	} {
		if err := ValidateEditorPreferences(invalid); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestEditorPreferencesContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	site := uuid.New()
	editor, err := s.CreateSiteUser(ctx, site, "layout-editor", "fixture-verifier", UserGrant{Role: "editor"}, false)
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateSiteUser(ctx, site, "layout-other", "fixture-verifier", UserGrant{Role: "editor"}, false)
	if err != nil {
		t.Fatal(err)
	}
	status, err := s.EditorPreferencesOf(ctx, site, editor)
	if err != nil || status.Version != 0 || !reflect.DeepEqual(status.Preferences, EditorPreferences{}) {
		t.Fatalf("unsaved: %+v %v", status, err)
	}
	if _, err := s.EditorPreferencesOf(ctx, site, uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
	if _, err := s.SaveEditorPreferences(ctx, uuid.New(), editor, 0, EditorPreferences{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other site: %v", err)
	}
	article := uuid.New()
	prefs := EditorPreferences{
		Boxes:   map[string]PostBoxLayout{"default": {Order: []string{"seo", "fields:fields"}, Collapsed: []string{"tags"}, Opened: []string{"tools"}}},
		Editors: []ArticleEditorChoice{{ContentID: article, Editor: "block"}},
	}
	saved, err := s.SaveEditorPreferences(ctx, site, editor, 0, prefs)
	if err != nil || saved.Version != 1 {
		t.Fatalf("first save: %+v %v", saved, err)
	}
	if _, err := s.SaveEditorPreferences(ctx, site, editor, 0, prefs); !errors.Is(err, ErrConflict) {
		t.Fatalf("second first save: %v", err)
	}
	if same, err := s.SaveEditorPreferences(ctx, site, editor, 1, prefs); err != nil || same.Version != 1 {
		t.Fatalf("unchanged save: %+v %v", same, err)
	}
	changed := prefs
	changed.Boxes = map[string]PostBoxLayout{"default": prefs.Boxes["default"], uuid.New().String(): {Hidden: []string{"discussion"}}}
	if saved, err = s.SaveEditorPreferences(ctx, site, editor, 1, changed); err != nil || saved.Version != 2 {
		t.Fatalf("changed save: %+v %v", saved, err)
	}
	if _, err := s.SaveEditorPreferences(ctx, site, editor, 1, prefs); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale save: %v", err)
	}
	if _, err := s.SaveEditorPreferences(ctx, site, editor, 2, EditorPreferences{Editors: []ArticleEditorChoice{{Editor: "block"}}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid save: %v", err)
	}
	status, err = s.EditorPreferencesOf(ctx, site, editor)
	if err != nil || status.Version != 2 || !reflect.DeepEqual(status.Preferences, changed) {
		t.Fatalf("read back: %+v %v", status, err)
	}
	// Each account keeps its own document.
	if status, err = s.EditorPreferencesOf(ctx, site, other); err != nil || status.Version != 0 {
		t.Fatalf("other account: %+v %v", status, err)
	}
}
