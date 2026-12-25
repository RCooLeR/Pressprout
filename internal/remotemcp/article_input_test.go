package remotemcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestSaveArticleReadsArticleShape(t *testing.T) {
	id, media, term, edition := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	article := editorialservice.Article{
		ContentStatus: storage.ContentStatus{ContentID: id, TypeID: uuid.New(), Locale: "en", Version: 2, DraftRevision: 3},
		Title:         "Edited", Slug: "original", Body: json.RawMessage(`[{"number":9007199254740993}]`),
		TranslationGroupID: uuid.New(), PublicationEventID: uuid.New(), SchemaVersion: 5,
		SharedEditionID: &edition, TermIDs: []uuid.UUID{term}, LayoutKey: "full",
		FeaturedImageVersionID: &media, ModuleOverrides: map[string]int64{"feature": 3}, DroppedTermIDs: []uuid.UUID{uuid.New()},
	}
	marshal := func(draft any) []byte {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"content_id": id, "if_match": strongDraftTag(2), "draft": draft})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	got, err := parseSaveArticle(marshal(article))
	if err != nil {
		t.Fatal(err)
	}
	d := got.Draft.Draft
	if d.Title != "Edited" || d.Slug != "original" || string(d.Body) != string(article.Body) || len(d.TermIDs) != 1 || d.TermIDs[0] != term || d.LayoutKey == nil || *d.LayoutKey != "full" || d.FeaturedImage.VersionID == nil || *d.FeaturedImage.VersionID != media || d.ModuleOverrides["feature"] == nil || *d.ModuleOverrides["feature"] != 3 {
		t.Fatal("lost a writable field")
	}
	for _, tc := range []struct {
		draft map[string]any
		want  string
	}{
		{map[string]any{"titel": "typo"}, "/draft/titel"},
		{map[string]any{"content_id": uuid.New()}, "draft.content_id"},
		{map[string]any{"values": []map[string]any{{"unk": 1}}}, "/draft/values/0/unk"},
	} {
		if _, err := parseSaveArticle(marshal(tc.draft)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("want %s, got %v", tc.want, err)
		}
	}
	empty, err := parseSaveArticle(marshal(map[string]any{"title": "Example"}))
	if err != nil || empty.Draft.LayoutKey != nil || empty.Draft.FeaturedImage.VersionID != nil {
		t.Fatal("omitted selections were changed")
	}
	clear, err := parseSaveArticle(marshal(map[string]any{"featured_image_version_id": nil}))
	if err != nil || clear.Draft.FeaturedImage.VersionID == nil || *clear.Draft.FeaturedImage.VersionID != uuid.Nil {
		t.Fatal("explicit clear was lost")
	}
}

func TestArticleChanges(t *testing.T) {
	id, term := uuid.New(), uuid.New()
	snapshot := storage.Snapshot{Title: "Old", Slug: "stable", Body: json.RawMessage(`[{"n":9007199254740993}]`), TermIDs: []uuid.UUID{term}, Values: []storage.FieldValue{{}}}
	parse := func(fields string) (saveArticleInput, *toolProblem) {
		return parseSaveArticle([]byte(`{"content_id":"` + id.String() + `","if_match":"v",` + fields + `}`))
	}
	in, problem := parse(`"changes":{"title":"New"}`)
	if problem != nil {
		t.Fatal(problem)
	}
	d := in.apply(snapshot)
	if d.Title != "New" || d.Slug != snapshot.Slug || string(d.Body) != string(snapshot.Body) || len(d.Values) != 1 || len(d.TermIDs) != 1 || d.TermIDs[0] != term || d.FeaturedImage.VersionID != nil || d.LayoutKey != nil || d.ModuleOverrides != nil {
		t.Fatal("partial edit lost fields")
	}
	in, problem = parse(`"changes":{"term_ids":[],"values":[],"featured_image_version_id":null,"layout_key":""}`)
	if problem != nil {
		t.Fatal(problem)
	}
	d = in.apply(snapshot)
	if len(d.TermIDs) != 0 || len(d.Values) != 0 || d.FeaturedImage.VersionID == nil || *d.FeaturedImage.VersionID != uuid.Nil || d.LayoutKey == nil || *d.LayoutKey != "" {
		t.Fatal("explicit clear lost")
	}
	for _, fields := range []string{
		`"changes":{}`,
		`"changes":{"version":2}`,
		`"changes":{"title":"New"},"draft":{}`,
		`"changes":{"term_ids":["bad"]}`,
		`"changes":{"values":[],"set_values":[]}`,
		`"changes":{"values":[],"add_values":[]}`,
		`"changes":{"values":[],"remove_values":[]}`,
		`"changes":{"set_values":[]}`,
	} {
		if _, p := parse(fields); p == nil || p.Code != "invalid_input" {
			t.Errorf("accepted %s", fields)
		}
	}
}

func TestSaveArticleAllocatesMissingValueIDs(t *testing.T) {
	articleID := uuid.New()
	containerField, textField := uuid.New(), uuid.New()
	existingContainer, existingRow, existingText := uuid.New(), uuid.New(), uuid.New()

	raw := `{
		"content_id":"` + articleID.String() + `",
		"if_match":"\"2\"",
		"changes":{
			"values":[
				{"value_id":"` + existingContainer.String() + `","field_id":"` + containerField.String() + `","row_id":"` + existingRow.String() + `","ordinal":0,"state":"container","kind":"container","layout":"group"},
				{"value_id":"` + existingText.String() + `","field_id":"` + textField.String() + `","parent_value_id":"` + existingContainer.String() + `","ordinal":0,"state":"scalar","kind":"text","text_value":"existing"},
				{"field_id":"` + textField.String() + `","parent_value_id":"` + existingContainer.String() + `","state":"scalar","kind":"text","text_value":"added without id"},
				{"field_id":"` + containerField.String() + `","state":"container","kind":"container","layout":"group"}
			]
		}
	}`
	in, problem := parseSaveArticle([]byte(raw))
	if problem != nil {
		t.Fatalf("parseSaveArticle failed: %+v", problem)
	}
	vals := *in.Changes.Values
	if vals[0].ID != existingContainer || vals[1].ID != existingText {
		t.Fatal("existing value_ids were not preserved")
	}
	if vals[2].ID == uuid.Nil || vals[2].Ordinal != 1 {
		t.Fatalf("new child value did not get ID and non-colliding ordinal: %+v", vals[2])
	}
	if vals[3].ID == uuid.Nil || vals[3].RowID == nil || *vals[3].RowID == uuid.Nil || vals[3].Ordinal != 1 {
		t.Fatalf("new container did not get ID, row_id and non-colliding ordinal: %+v", vals[3])
	}
	if len(in.allocated) != 2 || in.allocated[0].ValueID != vals[2].ID || in.allocated[1].ValueID != vals[3].ID {
		t.Fatalf("unexpected allocated list: %+v", in.allocated)
	}
}
