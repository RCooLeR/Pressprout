package machineops

import "testing"

func TestDraftCreationIndependentAuthority(t *testing.T) {
	for _, ids := range [][]string{{"article"}, {"article", "save"}, {"history"}, {"getReadingSettings"}} {
		old, err := New(ids)
		if err != nil {
			t.Fatal(err)
		}
		if old.Has("createDraft") {
			t.Fatal("old permission widened")
		}
	}
	read, _ := Requested("admin:read")
	write, _ := Requested("admin:write")
	if read.Has("createDraft") || !write.Has("createDraft") {
		t.Fatal("create effect is not independent write")
	}
	if DraftCreationOperation("POST", "POST /api/v1/content") != "createDraft" || DraftCreationOperation("PUT", "PUT /api/v1/content/{id}") != "" || DraftCreationOperation("POST", "POST /api/v1/content/{id}/publication") != "" {
		t.Fatal("create gained save/publication routes")
	}
}
