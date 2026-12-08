package semantic

import (
	"os"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestLanguageRankingRejectsStaleAndCollapsesGroups(t *testing.T) {
	site, kind, group := uuid.New(), uuid.New(), uuid.New()
	edition := func(locale string, g uuid.UUID) storage.SearchEdition {
		return storage.SearchEdition{PublishedItem: storage.PublishedItem{SiteID: site, TypeID: kind, ContentID: uuid.New(), Locale: locale, Revision: 2, Generation: 3, FieldPolicyVersion: 4}, TranslationGroupID: g}
	}
	ar, en, other, stale := edition("ar", group), edition("en", group), edition("uk", uuid.New()), edition("uk", uuid.New())
	old := stale.PublishedItem
	old.Generation--
	got := rankLanguageEditions("shade", uuid.Nil, []storage.PublishedItem{en.PublishedItem}, []storage.PublishedItem{ar.PublishedItem, other.PublishedItem, old}, []storage.SearchEdition{ar, en, other, stale}, "en", 3)
	if len(got) != 2 || got[0].ContentID != en.ContentID || got[1].ContentID != other.ContentID {
		t.Fatalf("unsafe or duplicate language result: %+v", got)
	}
}

func checkLanguageVectorContract(t *testing.T, index VectorIndex) {
	t.Helper()
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(index.Prepare(ctx))
	languages := index.(LanguageVectorIndex)
	scope := Scope{SiteID: uuid.New(), HostID: uuid.New(), Epoch: uuid.New(), Locale: "en", Profile: "languages:fixture"}
	insert := func(locale string, vector []float32) storage.PublishedItem {
		t.Helper()
		s := scope
		s.Locale = locale
		item := storage.PublishedItem{SiteID: s.SiteID, HostID: s.HostID, ContentID: uuid.New(), Locale: locale, Revision: 2, Generation: 3, FieldPolicyVersion: 4}
		must(index.Rebuild(ctx, s, func(_ func(storage.PublishedItem) (bool, error), put func(storage.PublishedItem, [][]float32) error) error {
			return put(item, [][]float32{vector})
		}))
		return item
	}
	en, ar := insert("en", []float32{0, 1}), insert("ar", []float32{1, 0})
	_ = insert("de", []float32{1, 0}) // exists but is outside the requested host language set
	ready, err := languages.ReadyLanguages(ctx, scope, []string{"en", "ar", "uk"})
	must(err)
	if !slices.Equal(ready, []string{"ar", "en"}) {
		t.Fatalf("ready languages %v", ready)
	}
	got, err := languages.NearestLanguages(ctx, scope, []string{"en", "ar", "uk"}, []float32{1, 0}, 1, 2)
	must(err)
	if len(got) != 1 || got[0].ContentID != ar.ContentID || got[0].Locale != "ar" || got[0].FieldPolicyVersion != 4 {
		t.Fatalf("global limit/order/stamps: %+v", got)
	}
	got, err = languages.NearestLanguages(ctx, scope, []string{"en"}, []float32{1, 0}, 10, 2)
	must(err)
	if len(got) != 1 || got[0].ContentID != en.ContentID {
		t.Fatal("unrequested language entered result")
	}
	changed := scope
	changed.Epoch = uuid.New()
	got, err = languages.NearestLanguages(ctx, changed, []string{"en", "ar"}, []float32{1, 0}, 10, 2)
	must(err)
	if len(got) != 0 {
		t.Fatal("vectors crossed restore epoch")
	}
	for _, locales := range [][]string{nil, {"en", "en"}, {"EN"}} {
		if _, err = languages.ReadyLanguages(ctx, scope, locales); err == nil {
			t.Fatal("invalid language list accepted")
		}
	}
}

func TestPostgresSearchLanguagesIndex(t *testing.T) {
	dsn := os.Getenv("PRESSPROUT_TEST_SEMANTIC_DSN")
	if dsn == "" {
		t.Skip("requires disposable pgvector fixture")
	}
	if os.Getenv("PRESSPROUT_TEST_SEMANTIC_DISPOSABLE") != "1" {
		t.Fatal("requires disposable fixture")
	}
	index, err := OpenIndex(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	checkLanguageVectorContract(t, index)
}
func TestMariaDBSearchLanguagesIndex(t *testing.T) {
	index, err := OpenMariaDBIndex(mariaDBSemanticFixture(t, "PRESSPROUT_TEST_SEMANTIC_MARIADB_DSN"), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	checkLanguageVectorContract(t, index)
}
