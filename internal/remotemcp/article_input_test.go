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
