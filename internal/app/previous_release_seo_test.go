package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/storage"
)

func rehearsePreviousReleaseSEO(t *testing.T, candidate string, engine storage.Engine, credential string,
	host, article uuid.UUID, session string, store *storage.Store) {
	t.Helper()
	call := releaseDesk(t, candidate, engine, credential, host, session)
	read := func(method, host, path, body, tag string) (http.Header, []byte) {
		t.Helper()
		return call(method, host, path, body, tag, "", http.StatusOK)
	}
	const path = "/en/release-seo"
	_, original := read(http.MethodGet, "public.example", path, "", "")
	_, list := read(http.MethodGet, "desk.example", "/api/v1/seo/drafts?locale=en", "", "")
	var page struct {
		Items []storage.EditorialSEODraft
	}
	if err := json.Unmarshal(list, &page); err != nil {
		t.Fatal(err)
	}
	var baseline storage.EditorialSEODraft
	for _, row := range page.Items {
		if row.ContentID == article {
			baseline = row
			break
		}
	}
	if !baseline.Editable || baseline.DraftRevision != 1 || baseline.Version != 2 || baseline.SEO.Title != "Original release SEO" {
		t.Fatal("candidate desk did not find the native draft written by the prior CLI")
	}
	header, data := read(http.MethodPatch, "desk.example", "/api/v1/content/"+article.String()+"/seo",
		`{"title":"Candidate draft SEO","noindex":true}`, fmt.Sprintf(`"%d"`, baseline.Version))
	var saved storage.EditorialSEODraft
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.ContentID != article || saved.Version != 3 || saved.DraftRevision != 2 || saved.SEO.Title != "Candidate draft SEO" ||
		!saved.SEO.NoIndex || header.Get("ETag") != `"3"` {
		t.Fatal("candidate did not save the native draft SEO as a new revision")
	}
	_, after := read(http.MethodGet, "public.example", path, "", "")
	status, err := store.ContentStatus(t.Context(), demoType.SiteID, article)
	if err != nil {
		t.Fatal(err)
	}
	if status.PublishedRevision == nil || *status.PublishedRevision != 1 || status.DraftRevision != saved.DraftRevision ||
		!strings.Contains(string(original), "Original release SEO") || !strings.Contains(string(after), "Original release SEO") ||
		strings.Contains(string(after), "Candidate draft SEO") {
		t.Fatal("candidate SEO save altered the previously published article")
	}
	t.Log("candidate served the prior session, saved native SEO as draft revision 2, and kept original public SEO on revision 1")
}
