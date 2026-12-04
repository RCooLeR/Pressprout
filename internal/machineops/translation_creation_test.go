package machineops

import "testing"

func TestTranslationCreationIndependentAuthority(t *testing.T) {
	for _, ids := range [][]string{{"article"}, {"article", "save", "history"}, {"createDraft"}, {"listTranslations"}} {
		set, err := New(ids)
		if err != nil || set.Has("createTranslation") {
			t.Fatal("existing grants gained creation", err)
		}
	}
	read, _ := Requested("admin:read")
	write, _ := Requested("admin:write")
	if read.Has("createTranslation") || !write.Has("createTranslation") {
		t.Fatal("translation is not independent write")
	}
	if TranslationOperation("POST", "POST /api/v1/content/{id}/translations") != "createTranslation" || TranslationOperation("POST", "POST /api/v1/content/{id}/shared-editions") != "" {
		t.Fatal("translation escaped exact route")
	}
}
