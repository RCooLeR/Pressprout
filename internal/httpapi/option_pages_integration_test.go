package httpapi

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestSiteOptionPagesHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host := uuid.New(), uuid.New()
	identity := access.New(store)
	login := func(name string, role access.Role, locale string) string {
		password := uuid.NewString()
		_, err := identity.CreateUser(ctx, site, name, password, role, locale, role == access.Admin && locale == "")
		check(err)
		session, err := identity.SignIn(ctx, site, name, password)
		check(err)
		return session.Token
	}
	operator := login("option-owner", access.Admin, "")
	editor := login("option-editor", access.Editor, "uk")
	field := storage.FieldDefinition{ID: uuid.New(), Kind: "text", Key: "notice", Label: "Notice", MaxLength: 100}
	define := func(siteID uuid.UUID, key, title string, version int64) {
		_, err := store.DefineOptionPage(ctx, siteID, version, storage.OptionPageDefinition{
			OptionPageSummary: storage.OptionPageSummary{Key: key, Title: title}, Fields: []storage.FieldDefinition{field},
		})
		check(err)
	}
	define(site, "desk-announcement", "Desk announcement", 0)
	define(site, "news", "News", 0)
	define(uuid.New(), "other", "Private to another site", 0)
	origin, err := url.Parse("https://desk.example")
	check(err)
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin})
	check(err)
	request := editorialAIRequest(t, &api, origin)
	const list = "/api/v1/options"
	const path = list + "/desk-announcement/uk"
	request("GET", list, "", "", nil, 401)
	request("GET", path, editor, "", nil, 403)
	request("GET", list+"?limit=1&limit=2", operator, "", nil, 400)
	request("GET", list+"/other/en", operator, "", nil, 404)
	page := request("GET", list+"?limit=1", operator, "", nil, 200)
	var result struct {
		Items []storage.OptionPageSummary
		Next  string
	}
	check(json.Unmarshal(page.Body.Bytes(), &result))
	if len(result.Items) != 1 || result.Items[0].Key != "desk-announcement" || result.Next != "desk-announcement" {
		t.Fatalf("unexpected first page: %+v", result)
	}
	page = request("GET", list+"?after="+result.Next, operator, "", nil, 200)
	result.Next = ""
	check(json.Unmarshal(page.Body.Bytes(), &result))
	if len(result.Items) != 1 || result.Items[0].Key != "news" || result.Next != "" {
		t.Fatalf("unexpected second page: %+v", result)
	}
	initial := request("GET", path, operator, "", nil, 200)
	tag := initial.Header().Get("ETag")
	if tag != `"1.0"` {
		t.Fatalf("unexpected empty edition tag %q", tag)
	}
	value := "Зверніться до редакції"
	fieldValue := storage.FieldValue{ID: uuid.New(), FieldID: field.ID, State: "scalar", Kind: "text", Text: &value}
	body := map[string]any{"values": []storage.FieldValue{fieldValue}}
	request("PUT", path, editor, tag, body, 403)
	request("PUT", path, operator, "", body, 428)
	for _, bad := range []string{`"0"`, `W/"1.0"`, `"1.00"`, `"1.0","1.1"`} {
		request("PUT", path, operator, bad, body, 412)
	}
	request("PUT", path, operator, tag, json.RawMessage(`{"values":null}`), 400)
	saved := request("PUT", path, operator, tag, body, 200)
	tag = saved.Header().Get("ETag")
	if tag != `"1.1"` {
		t.Fatalf("unexpected saved tag %q", tag)
	}
	request("PUT", path, operator, `"1.0"`, body, 409)
	define(site, "desk-announcement", "Office information", 1)
	// A concurrent schema-only edit changes the response and invalidates
	// the old ETag even though this language's stored values are unchanged.
	request("PUT", path, operator, tag, body, 409)
	current := request("GET", path, operator, "", nil, 200)
	var edition storage.OptionPageEdition
	check(json.Unmarshal(current.Body.Bytes(), &edition))
	if current.Header().Get("ETag") != `"2.1"` || edition.Locale != "uk" || edition.Page.Title != "Office information" ||
		len(edition.Values) != 1 || edition.Values[0].ID != fieldValue.ID || edition.Values[0].Text == nil || *edition.Values[0].Text != value {
		t.Fatal("schema edit lost edition or failed to change validator")
	}
	other := request(http.MethodGet, list+"/desk-announcement/en", operator, "", nil, 200)
	check(json.Unmarshal(other.Body.Bytes(), &edition))
	if other.Header().Get("ETag") != `"2.0"` || len(edition.Values) != 0 {
		t.Fatal("values leaked to another language")
	}
}
