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
	for _, fields := range []string{`"changes":{}`, `"changes":{"version":2}`, `"changes":{"title":"New"},"draft":{}`, `"changes":{"term_ids":["bad"]}`} {
		if _, p := parse(fields); p == nil || p.Code != "invalid_input" {
			t.Errorf("accepted %s", fields)
		}
	}
}
