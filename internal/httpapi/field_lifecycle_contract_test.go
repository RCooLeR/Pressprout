package httpapi

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// fieldSite is a site with one content type of its own.
type fieldSite struct {
	*agentSite
	admin agentAccount
	def   storage.TypeDefinition
}

func newFieldSite(t *testing.T, fields ...storage.FieldDefinition) *fieldSite {
	t.Helper()
	site := newAgentSite(t)
	s := &fieldSite{agentSite: site, admin: site.administrator("fields-admin")}
	site.languages(site.installed.HostID, nil, "en", "ja")
	s.def = storage.TypeDefinition{SiteID: site.installed.SiteID, TypeID: uuid.New(), Namespace: "contract", Key: "story", Label: "Story", Fields: fields}
	site.must(site.store.CreateType(site.ctx, s.def))
	return s
}

func (s *fieldSite) version() int64 {
	s.t.Helper()
	state, err := s.store.TypeSchemaStatus(s.ctx, s.installed.SiteID, s.def.TypeID)
	s.must(err)
	return state.Version
}

// change sends a definition as Desk does and returns the refusal, if any.
func (s *fieldSite) change(status int, fields []storage.FieldDefinition, deleted ...uuid.UUID) string {
	s.t.Helper()
	def := s.def
	def.Fields, def.DeletedFieldIDs = fields, deleted
	answer := s.desk(http.MethodPut, "/api/v1/types/"+def.TypeID.String(), s.admin.token, versionTag(s.version()), def, status).Body.String()
	if status == 200 {
		if strings.Contains(answer, "deleted_field_ids") {
			s.t.Fatal("the answer repeats the deleted fields")
		}
		s.def.Fields = fields
	}
	return answer
}

func textValue(field uuid.UUID, text string) storage.FieldValue {
	return storage.FieldValue{ID: uuid.New(), FieldID: field, State: "scalar", Kind: "text", Text: &text}
}

type fieldArticle struct {
	ContentID     uuid.UUID            `json:"content_id"`
	Version       int64                `json:"version"`
	DraftRevision int64                `json:"draft_revision"`
	Values        []storage.FieldValue `json:"values"`
	Dropped       []uuid.UUID          `json:"dropped_field_ids"`
}

func (s *fieldSite) article(method, path, token, version string, body map[string]any, status int) (fieldArticle, string) {
	s.t.Helper()
	answer := s.desk(method, path, token, version, body, status).Body
	var article fieldArticle
	if status < 300 {
		s.must(json.Unmarshal(answer.Bytes(), &article))
	}
	return article, answer.String()
}

// numbered gives the values of each parent an order, as Desk does.
func numbered(values []storage.FieldValue) []storage.FieldValue {
	out, next := make([]storage.FieldValue, 0, len(values)), make(map[uuid.UUID]int64)
	for _, value := range values {
		var parent uuid.UUID
		if value.ParentID != nil {
			parent = *value.ParentID
		}
		value.Ordinal = next[parent]
		next[parent]++
		out = append(out, value)
	}
	return out
}

func (s *fieldSite) create(slug string, values ...storage.FieldValue) fieldArticle {
	s.t.Helper()
	created, _ := s.article(http.MethodPost, "/api/v1/content", s.admin.token, "", map[string]any{"type_id": s.def.TypeID, "locale": "en", "title": slug, "slug": slug, "body": []any{}, "values": numbered(values)}, 201)
	return created
}

func (s *fieldSite) save(token string, article fieldArticle, title string, status int, values ...storage.FieldValue) (fieldArticle, string) {
	s.t.Helper()
	return s.article(http.MethodPut, "/api/v1/content/"+article.ContentID.String(), token, versionTag(article.Version), map[string]any{"title": title, "slug": strings.ToLower(title), "body": []any{}, "values": numbered(values)}, status)
}

func (s *fieldSite) publish(article fieldArticle, revision int64, path string, status int) (fieldArticle, string) {
	s.t.Helper()
	return s.article(http.MethodPost, "/api/v1/content/"+article.ContentID.String()+"/publication", s.admin.token, versionTag(article.Version), map[string]any{"revision": revision, "path": path, "visibility": "public"}, status)
}

// TestRequiredToPublishContract adds a field that publishing needs to a type
// with articles. Drafts and live pages go on as before.
func TestRequiredToPublishContract(t *testing.T) {
	lead := storage.FieldDefinition{ID: uuid.New(), Key: "lead", Kind: "text", Public: true}
	site := newFieldSite(t, lead)
	live, waiting := site.create("live", textValue(lead.ID, "Lead")), site.create("waiting")
	live, _ = site.publish(live, 1, "/live", 200)

	summary := storage.FieldDefinition{ID: uuid.New(), Key: "summary", Label: "Summary", Kind: "text", Public: true}
	always, toPublish, both := summary, summary, summary
	always.Required, toPublish.RequiredToPublish, both.Required, both.RequiredToPublish = true, true, true, true
	if refused := site.change(422, []storage.FieldDefinition{lead, always}); !strings.Contains(refused, "it can be needed to publish") {
		t.Fatalf("a field required at every save: %s", refused)
	}
	site.change(422, []storage.FieldDefinition{lead, both})
	site.change(200, []storage.FieldDefinition{lead, toPublish})

	// The live revision was saved before the field existed, so it can be published again.
	live, _ = site.publish(live, 1, "/live", 200)
	draft, _ := site.save(site.admin.token, live, "Changed", 200, textValue(lead.ID, "New lead"))
	wants := func(answer string) {
		t.Helper()
		var problem struct {
			FieldKey string `json:"field_key"`
			Title    string
			Reason   string
		}
		site.must(json.Unmarshal([]byte(answer), &problem))
		if problem.FieldKey != "summary" || !strings.Contains(answer, "needs a value before the article can be published") {
			t.Fatalf("refusal: %s", answer)
		}
	}
	_, refused := site.publish(draft, draft.DraftRevision, "/live", 422)
	wants(refused)
	wants(site.desk(http.MethodPut, "/api/v1/content/"+draft.ContentID.String()+"/schedule", site.admin.token, versionTag(draft.Version), map[string]any{
		"action": "replace", "revision": draft.DraftRevision, "path": "/live", "visibility": "public", "due_at": "2099-01-01T00:00:00Z", "timezone": "UTC", "expected_generation": 0,
		"expected_public_revision": 1, "expected_publication_generation": 2}, 422).Body.String())
	agent := site.admin.connect("content", "publish")
	agent.refused("publish", map[string]any{"content_id": draft.ContentID, "if_match": versionTag(draft.Version), "revision": draft.DraftRevision, "path": "/live", "visibility": "public"}, "summary")
	if text, _ := agent.try("typeSchema", map[string]any{"type_id": site.def.TypeID}); !strings.Contains(text, "summary") || !strings.Contains(text, " **") {
		t.Fatalf("the outline does not mark the field: %s", text)
	}
	draft, _ = site.save(site.admin.token, draft, "Changed", 200, textValue(lead.ID, "New lead"), textValue(summary.ID, "  "))
	_, refused = site.publish(draft, draft.DraftRevision, "/live", 422)
	wants(refused)
	draft, _ = site.save(site.admin.token, draft, "Changed", 200, textValue(lead.ID, "New lead"), textValue(summary.ID, "In short"))
	site.publish(draft, draft.DraftRevision, "/live", 200)

	// The list names the articles without a value.
	list := func(field uuid.UUID) []string {
		t.Helper()
		var page struct {
			Items []struct{ Title string }
			Total int
		}
		site.must(json.Unmarshal(site.desk(http.MethodGet, "/api/v1/content?page=1&orderby=title&order=asc&type_id="+site.def.TypeID.String()+"&without_field="+field.String(), site.admin.token, "", nil, 200).Body.Bytes(), &page))
		var titles []string
		for _, item := range page.Items {
			titles = append(titles, item.Title)
		}
		if page.Total != len(titles) {
			t.Fatalf("total %d of %v", page.Total, titles)
		}
		return titles
	}
	if got := list(summary.ID); !slices.Equal(got, []string{"waiting"}) {
		t.Fatalf("without a summary: %v", got)
	}
	site.desk(http.MethodGet, "/api/v1/content?without_field="+summary.ID.String(), site.admin.token, "", nil, 400)
	site.desk(http.MethodGet, "/api/v1/content?page=1&without_field=x", site.admin.token, "", nil, 422)

	// An optional field can become one that publishing needs, and back.
	lead.RequiredToPublish = true
	site.change(200, []storage.FieldDefinition{lead, toPublish})
	waiting, _ = site.save(site.admin.token, waiting, "Waiting", 200, textValue(summary.ID, "In short"))
	if _, refused = site.publish(waiting, waiting.DraftRevision, "/waiting", 422); !strings.Contains(refused, `"lead"`) {
		t.Fatal(refused)
	}
	lead.RequiredToPublish = false
	site.change(200, []storage.FieldDefinition{lead, toPublish})
	waiting, _ = site.save(site.admin.token, waiting, "Waiting", 200, textValue(summary.ID, "In short"))
	site.publish(waiting, waiting.DraftRevision, "/waiting", 200)
}

// TestDeletedFieldsContract deletes fields from a type with articles. Live pages
// and earlier revisions stay as they are, and saving goes on without an error.
func TestDeletedFieldsContract(t *testing.T) {
	field := func(key, kind string, parent uuid.UUID) storage.FieldDefinition {
		return storage.FieldDefinition{ID: uuid.New(), ParentID: parent, Key: key, Kind: kind}
	}
	lead, note, motto := field("lead", "text", uuid.Nil), field("note", "text", uuid.Nil), field("motto", "text", uuid.Nil)
	lead.Public = true
	motto.TranslationPolicy = storage.TranslationShared
	brand := field("brand", "text", uuid.Nil)
	brand.TranslationPolicy = storage.TranslationShared
	sections := field("sections", "container", uuid.Nil)
	sections.Layout, sections.OneLayout = "flexible", true
	hero, quote := field("hero", "container", sections.ID), field("quote", "container", sections.ID)
	hero.Layout, quote.Layout = "hero", "quote"
	heading, words := field("heading", "text", hero.ID), field("words", "text", quote.ID)
	all := []storage.FieldDefinition{lead, note, motto, brand, sections, hero, quote, heading, words}
	site := newFieldSite(t, all...)

	container := func(field storage.FieldDefinition, parent *storage.FieldValue) storage.FieldValue {
		value := storage.FieldValue{ID: uuid.New(), FieldID: field.ID, State: "container", Kind: "container", RowID: new(uuid.New())}
		if parent != nil {
			value.ParentID = &parent.ID
		}
		if field.Layout != "" {
			value.Layout = &field.Layout
		}
		return value
	}
	under := func(parent storage.FieldValue, field uuid.UUID, text string) storage.FieldValue {
		value := textValue(field, text)
		value.ParentID = &parent.ID
		return value
	}
	first, second := container(sections, nil), container(sections, nil)
	heroRow, quoteRow := container(hero, &first), container(quote, &second)
	values := []storage.FieldValue{textValue(lead.ID, "Lead"), textValue(note.ID, "Internal"), textValue(motto.ID, "Shared motto"), textValue(brand.ID, "Shared brand"),
		first, second, heroRow, quoteRow, under(heroRow, heading.ID, "Welcome"), under(quoteRow, words.ID, "Quoted")}
	article := site.create("story", values...)
	article, _ = site.publish(article, 1, "/story", 200)
	japanese, _ := site.article(http.MethodPost, "/api/v1/content/"+article.ContentID.String()+"/translations", site.admin.token, versionTag(article.Version),
		map[string]any{"locale": "ja", "title": "物語", "slug": "story", "source_revision": 1, "body": []any{}, "values": []storage.FieldValue{textValue(note.ID, "内部")}, "term_ids": []any{}}, 201)
	visit := site.visitorWith(`{{range $key, $field := .Content.Fields}}{{$key}}={{$field.Value}};{{end}}`)
	public := func() string {
		t.Helper()
		code, _, text := visit("/story/")
		if code != 200 {
			t.Fatalf("the live page gives %d", code)
		}
		return text
	}
	before := public()
	if before != "lead=Lead;" {
		t.Fatalf("the live page shows %q", before)
	}

	keep := func(gone ...uuid.UUID) []storage.FieldDefinition {
		return slices.DeleteFunc(slices.Clone(all), func(f storage.FieldDefinition) bool { return slices.Contains(gone, f.ID) })
	}
	refuse := func(fields []storage.FieldDefinition, reason string, deleted ...uuid.UUID) {
		t.Helper()
		if answer := site.change(422, fields, deleted...); !strings.Contains(answer, reason) {
			t.Fatalf("refusal %s, want %q", answer, reason)
		}
	}
	refuse(keep(note.ID), "cannot be left out")
	refuse(keep(note.ID), "retire field", note.ID)
	refuse(all, "both kept and deleted", note.ID)
	refuse(all, "not part of this type", uuid.New())
	_, err := site.store.SetModule(site.ctx, builtinmodules.Forms, true)
	site.must(err)
	form, err := site.store.SaveForm(site.ctx, site.installed.SiteID, 0, storage.FormDefinition{Key: "ask", Title: "Ask", Locale: "en", TypeID: site.def.TypeID, FieldIDs: []uuid.UUID{note.ID}, Enabled: true, GardenID: site.installed.HostID})
	site.must(err)
	retire := func(ids ...uuid.UUID) {
		for i := range all {
			if slices.Contains(ids, all[i].ID) {
				all[i].Retired = true
			}
		}
		site.change(200, slices.Clone(all))
	}
	retire(lead.ID, note.ID, motto.ID, quote.ID)
	refuse(keep(lead.ID), "private before deleting it", lead.ID)
	refuse(keep(quote.ID), "", quote.ID) // Its own field would be left without a parent.

	refuse(keep(note.ID), "still asks for field", note.ID)
	site.must(site.store.DeletePublicForm(site.ctx, site.installed.SiteID, "ask", form))

	site.change(200, keep(note.ID, motto.ID, quote.ID, words.ID), note.ID, motto.ID, quote.ID)
	all = slices.Clone(site.def.Fields)
	if after := public(); after != before {
		t.Fatalf("the live page changed:\n%s\n%s", before, after)
	}

	// A program that still sends the old values gets no error, but is told.
	changed, _ := site.save(site.admin.token, article, "Story", 200, values...)
	gone := []uuid.UUID{note.ID, motto.ID, quote.ID, words.ID}
	slices.SortFunc(gone, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	if !slices.Equal(changed.Dropped, gone) {
		t.Fatalf("dropped %v, want %v", changed.Dropped, gone)
	}
	var left []uuid.UUID
	for _, value := range changed.Values {
		left = append(left, value.FieldID)
	}
	if want := []uuid.UUID{lead.ID, brand.ID, sections.ID, hero.ID, heading.ID}; len(left) != len(want) || slices.ContainsFunc(want, func(id uuid.UUID) bool { return !slices.Contains(left, id) }) {
		t.Fatalf("values %v, want %v", left, want)
	}
	again, _ := site.save(site.admin.token, changed, "Story", 200, changed.Values...)
	if len(again.Dropped) != 0 {
		t.Fatalf("dropped again: %v", again.Dropped)
	}
	if _, answer := site.save(site.admin.token, again, "Story", 422, append(slices.Clone(again.Values), textValue(uuid.New(), "?"))...); !strings.Contains(answer, "unknown field_id") {
		t.Fatalf("an invented field: %s", answer)
	}

	// The first revision keeps every value, and restoring it leaves the deleted ones out.
	history := site.desk(http.MethodGet, "/api/v1/content/"+article.ContentID.String()+"/revisions/1", site.admin.token, "", nil, 200).Body.String()
	for _, text := range []string{"Internal", "Shared motto", "Quoted"} {
		if !strings.Contains(history, text) {
			t.Errorf("revision 1 lost %q", text)
		}
	}
	restored, answer := site.article(http.MethodPost, "/api/v1/content/"+article.ContentID.String()+"/revisions/1/restore", site.admin.token, versionTag(again.Version), nil, 200)
	if strings.Contains(answer, "Internal") || strings.Contains(answer, "Quoted") || !strings.Contains(answer, "Welcome") || !strings.Contains(answer, "Shared brand") {
		t.Fatalf("restored: %s", answer)
	}
	site.publish(restored, restored.DraftRevision, "/story", 200)

	// The deletion of a shared field is not a change by the editor of one language.
	site.role("writer", "content")
	translator := site.person("fields-ja", grantIn("custom:writer", nil, "ja"))
	current, _ := site.article(http.MethodGet, "/api/v1/content/"+japanese.ContentID.String(), translator.token, "", nil, 200)
	saved, answer := site.save(translator.token, current, "新しい物語", 200, current.Values...)
	if strings.Contains(answer, "Shared motto") || !strings.Contains(answer, "Shared brand") || len(saved.Dropped) != 2 {
		t.Fatalf("the translation: %s", answer)
	}
	agent := site.admin.connect("content")
	agent.call("save_article", map[string]any{"content_id": japanese.ContentID, "if_match": versionTag(saved.Version), "changes": map[string]any{"title": "物語"}}, nil)

	// A deleted identifier never comes back with another meaning, a name may.
	reused := field("price", "integer", uuid.Nil)
	reused.ID = note.ID
	refuse(append(slices.Clone(all), reused), "identifier of a deleted field")
	site.change(200, append(slices.Clone(all), field("note", "text", uuid.Nil)))
}
