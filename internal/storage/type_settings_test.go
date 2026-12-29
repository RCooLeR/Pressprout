package storage

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestValidateTypeSettings(t *testing.T) {
	valid := TypeSettings{SingularLabel: "Book", PluralLabel: "Books", MenuLabel: "Library", AllItemsLabel: "All books", AddNewLabel: "Add new book",
		Description: "Reviews\nand reading lists", MenuPosition: 99, MenuIcon: "types", Supports: []string{"editor", "tags"}, Editor: "block"}
	if err := ValidateTypeSettings(valid); err != nil {
		t.Fatal(err)
	}
	if err := ValidateTypeSettings(TypeSettings{Supports: []string{}}); err != nil {
		t.Fatal(err)
	}
	for name, settings := range map[string]TypeSettings{
		"untrimmed singular": {SingularLabel: " Book"},
		"long singular":      {SingularLabel: strings.Repeat("б", 161)},
		"untrimmed label":    {PluralLabel: " Books"},
		"long label":        {AddNewLabel: strings.Repeat("ж", 161)},
		"long menu label":   {MenuLabel: strings.Repeat("m", 65)},
		"label line break":  {AllItemsLabel: "All\nbooks"},
		"description tab":   {Description: "Reviews\tlists"},
		"long description":  {Description: strings.Repeat("d", 1001)},
		"negative position": {MenuPosition: -1},
		"large position":    {MenuPosition: 100},
		"icon":              {MenuIcon: "Types"},
		"unknown box":       {Supports: []string{"excerpt"}},
		"repeated box":      {Supports: []string{"seo", "seo"}},
		"unknown editor":    {Editor: "gutenberg"},
		"invalid text":      {PluralLabel: "Bo\x00oks"},
	} {
		if err := ValidateTypeSettings(settings); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestTypeSettingsContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	site, other := uuid.New(), uuid.New()
	book := TypeDefinition{SiteID: site, TypeID: uuid.New(), Namespace: "library", Key: "book", Label: "Book", Fields: []FieldDefinition{}}
	event := TypeDefinition{SiteID: site, TypeID: uuid.New(), Namespace: "site", Key: "event", Label: "Event", Fields: []FieldDefinition{}}
	for _, def := range []TypeDefinition{book, event} {
		if err := s.CreateType(ctx, def); err != nil {
			t.Fatal(err)
		}
	}
	status, err := s.TypeSettings(ctx, site, book.TypeID)
	if err != nil || status.Version != 0 || !reflect.DeepEqual(status.Settings, TypeSettings{}) || status.TypeID != book.TypeID {
		t.Fatalf("unsaved settings: %+v %v", status, err)
	}
	for _, missing := range [][2]uuid.UUID{{other, book.TypeID}, {site, uuid.New()}} {
		if _, err := s.TypeSettings(ctx, missing[0], missing[1]); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing type: %v", err)
		}
		if _, err := s.SaveTypeSettings(ctx, missing[0], missing[1], 0, TypeSettings{}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("save missing type: %v", err)
		}
	}

	settings := TypeSettings{SingularLabel: "Hardcover", PluralLabel: "Books", MenuLabel: "Library", AllItemsLabel: "All books", AddNewLabel: "Add new book",
		Description: "Reviews and reading lists.\nEach book has an ISBN.", MenuPosition: 8, MenuIcon: "types", Supports: []string{"editor", "tags"}, Editor: "block"}
	saved, err := s.SaveTypeSettings(ctx, site, book.TypeID, 0, settings)
	if err != nil || saved.Version != 1 {
		t.Fatalf("first save: %+v %v", saved, err)
	}
	if _, err := s.SaveTypeSettings(ctx, site, book.TypeID, 0, settings); !errors.Is(err, ErrConflict) {
		t.Fatalf("second first save: %v", err)
	}
	if _, err := s.SaveTypeSettings(ctx, site, book.TypeID, 2, settings); !errors.Is(err, ErrConflict) {
		t.Fatalf("future version: %v", err)
	}
	if same, err := s.SaveTypeSettings(ctx, site, book.TypeID, 1, settings); err != nil || same.Version != 1 {
		t.Fatalf("unchanged save: %+v %v", same, err)
	}
	if _, err := s.SaveTypeSettings(ctx, site, book.TypeID, 1, TypeSettings{Supports: []string{"excerpt"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid save: %v", err)
	}
	read, err := s.TypeSettings(ctx, site, book.TypeID)
	if err != nil || read.Version != 1 || !reflect.DeepEqual(read.Settings, settings) {
		t.Fatalf("read back: %+v %v", read, err)
	}

	// An empty list switches every box off; leaving supports out restores them all.
	none := TypeSettings{HideFromMenu: true, Supports: []string{}}
	if saved, err = s.SaveTypeSettings(ctx, site, event.TypeID, 0, none); err != nil || saved.Version != 1 {
		t.Fatalf("event save: %+v %v", saved, err)
	}
	if read, err = s.TypeSettings(ctx, site, event.TypeID); err != nil || read.Settings.Supports == nil || len(read.Settings.Supports) != 0 || !read.Settings.HideFromMenu {
		t.Fatalf("empty supports: %+v %v", read, err)
	}
	if saved, err = s.SaveTypeSettings(ctx, site, event.TypeID, 1, TypeSettings{}); err != nil || saved.Version != 2 {
		t.Fatalf("reset: %+v %v", saved, err)
	}
	if read, err = s.TypeSettings(ctx, site, event.TypeID); err != nil || read.Settings.Supports != nil || read.Version != 2 {
		t.Fatalf("reset read: %+v %v", read, err)
	}

	items, err := s.EditorialTypes(ctx, EditorialScope{SiteID: site, Reach: EverythingReach()}, uuid.Nil, 10)
	if err != nil || len(items) != 2 {
		t.Fatalf("listing: %+v %v", items, err)
	}
	byKey := map[string]TypeSummary{}
	for _, item := range items {
		byKey[item.Key] = item
	}
	if got := byKey["book"]; got.Namespace != "library" || got.Settings == nil || !reflect.DeepEqual(*got.Settings, settings) {
		t.Fatalf("book summary: %+v", got)
	}
	if got := byKey["event"]; got.Namespace != "site" || got.Settings == nil || got.Settings.Supports != nil {
		t.Fatalf("event summary: %+v", got)
	}
	if foreign, err := s.EditorialTypes(ctx, EditorialScope{SiteID: other, Reach: EverythingReach()}, uuid.Nil, 10); err != nil || len(foreign) != 0 {
		t.Fatalf("other site: %+v %v", foreign, err)
	}
}
