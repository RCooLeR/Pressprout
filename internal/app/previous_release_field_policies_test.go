package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/google/uuid"
	"pressprout/internal/access"
	"pressprout/internal/storage"
)

func seedPreviousReleaseFieldPolicies(t *testing.T, previous string, engine storage.Engine, dsn, credential string,
	host, actor, otherArticle uuid.UUID, adminSession string, run func(string, ...string) []byte, write func(string, any) string) func(string) {
	t.Helper()
	fields, values := flexibleFixtureFields()
	contact := fields[3].ID
	typ := storage.TypeDefinition{SiteID: demoType.SiteID, TypeID: uuid.New(), Namespace: "rehearsal",
		Key: "field_policies", Label: "Field policies", Fields: fields}
	draft := storage.CreateDraftInput{SiteID: typ.SiteID, TypeID: typ.TypeID, ContentID: uuid.New(),
		OwnerID: actor, EditorID: actor, Locale: "uk", Title: "Staff field notebook", Slug: "staff-notebook",
		Body: json.RawMessage(`[]`), Values: values}
	run(previous, "migrate", "--type-file", write("field-policies-type.json", typ))
	run(previous, "content", "create", "--file", write("field-policies-draft.json", draft))
	const translator = "upgrade-field-translator"
	password := uuid.NewString()
	passwordFile := filepath.Join(t.TempDir(), "field-translator-password")
	if err := os.WriteFile(passwordFile, []byte(password), 0600); err != nil {
		t.Fatal(err)
	}
	run(previous, "user", "create", "--site-id", typ.SiteID.String(), "--username", translator,
		"--role", "translator", "--locale", draft.Locale, "--content-id", draft.ContentID.String(), "--password-file", passwordFile)
	prior, err := storage.Open(t.Context(), engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	session, err := access.New(prior).SignIn(t.Context(), typ.SiteID, translator, password)
	prior.Close()
	if err != nil {
		t.Fatal(err)
	}
	articlePath := "/api/v1/content/" + draft.ContentID.String()
	schemaPath := "/api/v1/types/" + typ.TypeID.String()
	decodeValues := func(t *testing.T, raw []byte) []storage.FieldValue {
		t.Helper()
		var result struct {
			Values []storage.FieldValue `json:"values"`
		}
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		return result.Values
	}
	if !t.Run("prior_translator_reads_populated_nested_fields", func(t *testing.T) {
		request := releaseDesk(t, previous, engine, credential, host, session.Token)
		_, raw := request(http.MethodGet, "desk.example", articlePath, "", "", "", http.StatusOK)
		assertFieldPolicyValues(t, values, decodeValues(t, raw))
	}) {
		t.FailNow()
	}
	return func(candidate string) {
		if !t.Run("administrator_restricts_populated_schema", func(t *testing.T) {
			request := releaseDesk(t, candidate, engine, credential, host, adminSession)
			header, raw := request(http.MethodGet, "desk.example", schemaPath, "", "", "", http.StatusOK)
			var original storage.TypeSchemaStatus
			if err := json.Unmarshal(raw, &original); err != nil || original.Version != 1 ||
				!slices.Equal(original.Definition.Fields, fields) {
				t.Fatal("migration changed the unrestricted type definition")
			}
			typ.Fields[3].EditRoles = `["editor"]`
			typ.Fields[3].HideWhenRestricted = true
			payload, err := json.Marshal(typ)
			if err != nil {
				t.Fatal(err)
			}
			_, raw = request(http.MethodPut, "desk.example", schemaPath, string(payload), header.Get("ETag"), "", http.StatusOK)
			var updated storage.TypeSchemaStatus
			if err := json.Unmarshal(raw, &updated); err != nil || updated.Version != 2 ||
				!slices.Equal(updated.Definition.Fields, typ.Fields) {
				t.Fatal("candidate did not activate the tightened field policy")
			}
		}) {
			t.FailNow()
		}
		edited := slices.Clone(values)
		translatedText := "Верес біля стежки"
		edited[2].Text = &translatedText
		visible := func(all []storage.FieldValue) []storage.FieldValue {
			return slices.DeleteFunc(slices.Clone(all), func(v storage.FieldValue) bool { return v.FieldID == contact })
		}
		if !t.Run("translator_edits_visible_nested_text_with_original_scope", func(t *testing.T) {
			request := releaseDesk(t, candidate, engine, credential, host, session.Token)
			_, schema := request(http.MethodGet, "desk.example", schemaPath, "", "", "", http.StatusOK)
			if bytes.Contains(schema, []byte(contact.String())) || !bytes.Contains(schema, []byte(fields[2].ID.String())) {
				t.Fatal("translator's schema exposed the restricted contact field or omitted the note")
			}
			header, raw := request(http.MethodGet, "desk.example", articlePath, "", "", "", http.StatusOK)
			assertFieldPolicyValues(t, visible(values), decodeValues(t, raw))
			_, raw = request(http.MethodGet, "desk.example", articlePath+"/revisions/1", "", "", "", http.StatusOK)
			assertFieldPolicyValues(t, visible(values), decodeValues(t, raw))

			payload, err := json.Marshal(map[string]any{"title": draft.Title, "slug": draft.Slug, "body": draft.Body, "values": visible(edited)})
			if err != nil {
				t.Fatal(err)
			}
			_, raw = request(http.MethodPut, "desk.example", articlePath, string(payload), header.Get("ETag"), "", http.StatusOK)
			assertFieldPolicyValues(t, visible(edited), decodeValues(t, raw))
			request(http.MethodGet, "desk.example", "/api/v1/content/"+otherArticle.String(), "", "", "", http.StatusNotFound)
		}) {
			t.FailNow()
		}
		if !t.Run("administrator_reads_unchanged_private_occurrences", func(t *testing.T) {
			request := releaseDesk(t, candidate, engine, credential, host, adminSession)
			_, raw := request(http.MethodGet, "desk.example", articlePath, "", "", "", http.StatusOK)
			assertFieldPolicyValues(t, edited, decodeValues(t, raw))
			_, raw = request(http.MethodGet, "desk.example", articlePath+"/revisions/1", "", "", "", http.StatusOK)
			assertFieldPolicyValues(t, values, decodeValues(t, raw))
		}) {
			t.FailNow()
		}
	}
}

func assertFieldPolicyValues(t *testing.T, want, actual []storage.FieldValue) {
	t.Helper()
	if len(actual) != len(want) {
		t.Fatalf("got %d field values, want %d", len(actual), len(want))
	}
	byID := make(map[uuid.UUID]storage.FieldValue, len(actual))
	for _, value := range actual {
		byID[value.ID] = value
	}
	for _, expected := range want {
		if !reflect.DeepEqual(byID[expected.ID], expected) {
			t.Fatalf("field %s changed its value, identity, parent or position", expected.FieldID)
		}
	}
}
