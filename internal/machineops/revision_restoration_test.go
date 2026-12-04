package machineops

import "testing"

func TestRevisionRestorationIndependentAuthority(t *testing.T) {
	for _, ids := range [][]string{{"article", "history", "save"}, {"restoreTrashedArticle"}, {"createTranslation"}} {
		set, err := New(ids)
		if err != nil || set.Has("restoreRevision") {
			t.Fatal("existing consent gained revision restoration", err)
		}
	}
	read, _ := Requested("admin:read")
	write, _ := Requested("admin:write")
	if read.Has("restoreRevision") || !write.Has("restoreRevision") {
		t.Fatal("restoration is not an independent write")
	}
	if RevisionRestorationOperation("POST", "POST /api/v1/content/{id}/revisions/{revision}/restore") != "restoreRevision" || RevisionRestorationOperation("DELETE", "POST /api/v1/content/{id}/revisions/{revision}/restore") != "" {
		t.Fatal("restoration binding broadened")
	}
}
