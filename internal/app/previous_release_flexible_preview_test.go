package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"pressprout/internal/preview"
	"pressprout/internal/storage"
)

// Two occurrences use the same layout and leaf definitions. Their stable row
// identities are the only way to distinguish them across a migration or edit.
func flexibleFixtureFields() ([]storage.FieldDefinition, []storage.FieldValue) {
	outer := storage.FieldDefinition{ID: uuid.New(), Key: "sections", Kind: "container", Layout: "flexible", OneLayout: true, Public: true}
	layout := storage.FieldDefinition{ID: uuid.New(), ParentID: outer.ID, Key: "field_note", Label: "Field note", Kind: "container", Layout: "layout", Public: true}
	note := storage.FieldDefinition{ID: uuid.New(), ParentID: layout.ID, Key: "note", Kind: "text", Public: true}
	private := storage.FieldDefinition{ID: uuid.New(), ParentID: layout.ID, Key: "contact", Kind: "text"}
	var values []storage.FieldValue
	container := func(def storage.FieldDefinition, parent *uuid.UUID, ordinal int64) storage.FieldValue {
		row := uuid.New()
		return storage.FieldValue{ID: uuid.New(), FieldID: def.ID, RowID: &row, ParentID: parent, Layout: &def.Layout,
			Ordinal: ordinal, State: "container", Kind: "container"}
	}
	for i, text := range []string{"Heather beside the path", "Rosemary in a pot"} {
		row := container(outer, nil, int64(i))
		chosen := container(layout, &row.ID, 0)
		contact := "Staff contact only"
		values = append(values, row, chosen,
			storage.FieldValue{ID: uuid.New(), FieldID: note.ID, ParentID: &chosen.ID, Kind: "text", State: "scalar", Text: &text},
			storage.FieldValue{ID: uuid.New(), FieldID: private.ID, ParentID: &chosen.ID, Ordinal: 1, Kind: "text", State: "scalar", Text: &contact})
	}
	return []storage.FieldDefinition{outer, layout, note, private}, values
}

// The old release issues a full article token. The upgraded release must
// keep it working and issue a separate, narrower token for the historical row.
func seedPreviousReleaseFlexiblePreview(t *testing.T, previous string, engine storage.Engine, credential string,
	host, actor uuid.UUID, session string, run func(string, ...string) []byte, write func(string, any) string) func(string) {
	t.Helper()
	fields, values := flexibleFixtureFields()
	typ := storage.TypeDefinition{SiteID: demoType.SiteID, TypeID: uuid.New(), Namespace: "rehearsal", Key: "fieldnote", Label: "Field notes", Fields: fields}
	draft := storage.CreateDraftInput{ContentID: uuid.New(), TypeID: typ.TypeID, SiteID: typ.SiteID, OwnerID: actor,
		EditorID: actor, Locale: "uk", Title: "Private field notebook", Slug: "notebook", Values: values, Body: json.RawMessage("[]")}
	run(previous, "migrate", "--type-file", write("fieldnote-type.json", typ))
	run(previous, "content", "create", "--file", write("fieldnote-draft.json", draft))
	endpoint := "/api/v1/content/" + draft.ContentID.String() + "/previews"
	previewPath := func(t *testing.T, raw []byte) (string, string) {
		t.Helper()
		var link preview.Link
		if err := json.Unmarshal(raw, &link); err != nil || link.ID == uuid.Nil {
			t.Fatal("preview response missing its grant identity")
		}
		u, err := url.Parse(link.URL)
		if err != nil || u.Host != "preview.example" || !strings.HasPrefix(u.Path, "/preview/") {
			t.Fatal("preview response used an unexpected host or path")
		}
		return u.Path, link.ID.String()
	}
	var oldPath string
	if !t.Run("prior_release_pins_article_preview", func(t *testing.T) {
		request := releaseDesk(t, previous, engine, credential, host, session, "--preview-origin", "https://preview.example")
		_, raw := request(http.MethodPost, "desk.example", endpoint, `{"revision":1}`, "", "", http.StatusCreated)
		oldPath, _ = previewPath(t, raw)
	}) {
		t.FailNow()
	}
	return func(candidate string) {
		if !t.Run("upgraded_release_pins_one_flexible_row", func(t *testing.T) {
			request := releaseDesk(t, candidate, engine, credential, host, session, "--preview-origin", "https://preview.example")
			_, old := request(http.MethodGet, "preview.example", oldPath, "", "", "", http.StatusOK)
			if !bytes.Contains(old, []byte(draft.Title)) {
				t.Fatal("the pre-upgrade article preview lost its scope")
			}
			payload, err := json.Marshal(preview.Request{Revision: 1, FlexibleRowID: values[0].RowID})
			if err != nil {
				t.Fatal(err)
			}
			_, raw := request(http.MethodPost, "desk.example", endpoint, string(payload), "", "", http.StatusCreated)
			path, grant := previewPath(t, raw)
			if !strings.HasPrefix(path, "/preview/row.") {
				t.Fatal("row credential is indistinguishable from a legacy article credential")
			}
			request(http.MethodGet, "preview.example", strings.Replace(path, "/preview/row.", "/preview/", 1), "", "", "", http.StatusNotFound)
			header, row := request(http.MethodGet, "preview.example", path, "", "", "", http.StatusOK)
			if !bytes.Contains(row, []byte("Heather beside the path")) || bytes.Contains(row, []byte("Rosemary in a pot")) ||
				bytes.Contains(row, []byte("Staff contact only")) || bytes.Contains(row, []byte(draft.Title)) ||
				header.Get("Content-Language") != "uk" || header.Get("Cache-Control") != "private, no-store" {
				t.Fatal("upgraded row preview changed its disclosure or cache policy")
			}
			request(http.MethodDelete, "desk.example", endpoint+"/"+grant, "{}", "", "", http.StatusNoContent)
			request(http.MethodGet, "preview.example", path, "", "", "", http.StatusNotFound)
			request(http.MethodGet, "preview.example", oldPath, "", "", "", http.StatusOK)
		}) {
			t.FailNow()
		}
	}
}
