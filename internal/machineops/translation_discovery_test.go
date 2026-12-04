package machineops

import "testing"

func TestTranslationDiscoveryExactAuthority(t *testing.T) {
	old, err := New([]string{"article", "save", "history"})
	if err != nil {
		t.Fatal(err)
	}
	if old.Has("listTranslations") {
		t.Fatal("selected article grant gained translation discovery")
	}
	read, err := Requested("admin:read")
	if err != nil {
		t.Fatal(err)
	}
	write, err := Requested("admin:write")
	if err != nil {
		t.Fatal(err)
	}
	if !read.Has("listTranslations") || write.Has("listTranslations") {
		t.Fatal("incorrect read preset")
	}
	if TranslationOperation("GET", "GET /api/v1/content/{id}/translations") != "listTranslations" || TranslationOperation("HEAD", "GET /api/v1/content/{id}/translations") != "listTranslations" || TranslationOperation("POST", "POST /api/v1/content/{id}/translations") != "createTranslation" {
		t.Fatal("wrong translation binding")
	}
}
