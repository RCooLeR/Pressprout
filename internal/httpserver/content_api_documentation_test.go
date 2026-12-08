package httpserver

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestContentAPILegacyAndDocumentationCursorScopes(t *testing.T) {
	api, err := NewContentAPI(uuid.MustParse("00000000-0000-4000-8000-000000000001"), uuid.MustParse("00000000-0000-4000-8000-000000000002"), "https://public.example", &contentAPIFixture{}, false, "")
	if err != nil {
		t.Fatal(err)
	}
	// Issued by API-1 before documentation filters existed.
	const old = "eyJ2IjoxLCJzIjoiMzBlOGM0MmQyNWY5YTE0N2ExZjI3OGI1MjdiMDhiNzU0NTNhOGFmZmU3NWJmYzc1MWRmODAzM2U3ZjkwMjRlZCIsImlkIjoiMDAwMDAwMDAtMDAwMC00MDAwLTgwMDAtMDAwMDAwMDAwMDAzIiwiYXQiOiIyMDI2LTEyLTAxVDAwOjAwOjAwWiJ9"
	q := storage.PublicContentQuery{Locale: "en"}
	cursor, err := api.readCursor(old, "content", q)
	if err != nil || cursor.ID != uuid.MustParse("00000000-0000-4000-8000-000000000003") {
		t.Fatal("existing unfiltered cursor compatibility changed")
	}
	q.SoftwareRelease = "v0.1.0"
	if _, err = api.readCursor(old, "content", q); err == nil {
		t.Fatal("unfiltered cursor entered a release-filtered scope")
	}
	first := api.cursorScope("content", q)
	q.SoftwareRelease = "v0.2.0"
	if api.cursorScope("content", q) == first {
		t.Fatal("release identity omitted from cursor scope")
	}
	q.SoftwareRelease = "v0.1.0"
	q.TopicID = "other.topic"
	if api.cursorScope("content", q) == first {
		t.Fatal("topic identity omitted from cursor scope")
	}
}

func TestContentAPIDocumentationMetadataHasNoImportProvenance(t *testing.T) {
	for _, release := range []string{"v1.0.0", "next"} {
		identity := apiDocumentation(&storage.PublicDocumentationIdentity{SoftwareRelease: release, TopicID: "get-started.first-article"})
		if identity.Development != (release == "next") {
			t.Fatal("development release marker incorrect")
		}
		raw, err := json.Marshal(identity)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err = json.Unmarshal(raw, &fields); err != nil || len(fields) != 3 {
			t.Fatal("documentation metadata exposed mutable import state")
		}
	}
}
