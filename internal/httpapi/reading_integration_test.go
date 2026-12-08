package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestReadingSettingsHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, otherHost, kind := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "desk", Key: "post", Label: "Posts"}))
	pageKind, otherPageKind := uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: pageKind, Namespace: "core", Key: "page", Label: "Pages"}))
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: otherPageKind, Namespace: "desk", Key: "page", Label: "Desk pages"}))
	identity := access.New(store)
	login := func(name string, role access.Role, locale string) (uuid.UUID, string) {
		t.Helper()
		password := uuid.NewString()
		id, err := identity.CreateUser(ctx, site, name, password, role, locale, role == access.Admin)
		must(err)
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return id, session.Token
	}
	actor, operator := login("reading-admin", access.Admin, "")
	_, editor := login("reading-editor", access.Editor, "en")
	makeArticle := func(locale, slug, title string, onHost, contentType uuid.UUID, visibility string) uuid.UUID {
		t.Helper()
		draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: contentType, OwnerID: actor, EditorID: actor,
			Locale: locale, Slug: slug, Title: title, Body: json.RawMessage(`[]`)})
		must(err)
		if visibility != "" {
			_, err = store.Publish(ctx, storage.PublishInput{
				PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version},
				HostID:            onHost, Revision: draft.Revision, Path: "/" + locale + "/" + slug, Visibility: visibility,
			})
			must(err)
		}
		return draft.ContentID
	}
	en := makeArticle("en", "home", "Published Garden", host, kind, "public")
	secondEN := makeArticle("en", "other", "Published Library", host, kind, "public")
	uk := makeArticle("uk", "home", "Головна сторінка", host, kind, "public")
	other := makeArticle("en", "elsewhere", "Other Host", otherHost, kind, "public")
	hidden := makeArticle("en", "private", "Private Article", host, kind, "private")
	draft := makeArticle("en", "draft", "Unpublished Draft", host, kind, "")
	origin, _ := url.Parse("https://desk.example")
	newAPI := func(id uuid.UUID) *API {
		t.Helper()
		api, err := New(Config{SiteID: site, HostID: id, Store: store, AdminOrigin: origin, PublicOrigin: origin})
		must(err)
		return api
	}
	api := newAPI(host)
	otherAPI := newAPI(otherHost)
	request := editorialAIRequest(t, &api, origin)
	requestOther := editorialAIRequest(t, &otherAPI, origin)
	const path = "/api/v1/site/reading"
	const targets = path + "/targets"
	var current storage.ReadingSettings
	initial := request("GET", path, operator, "", nil, 200)
	must(json.Unmarshal(initial.Body.Bytes(), &current))
	if initial.Header().Get("ETag") != versionTag(0) || current.Version != 0 || current.DefaultLocale != "en" || current.PostsPerPage != 20 ||
		current.FeedItems != 20 || current.FeedContent != "links" ||
		len(current.Locales) != 1 || current.Locales[0].Locale != "en" || current.Locales[0].ContentID != nil {
		t.Fatal("unconfigured host must start at the English archive")
	}
	for _, route := range []string{path, targets + "?locale=en"} {
		request("GET", route, "", "", nil, 401)
		request("GET", route, editor, "", nil, 403)
	}
	request("PUT", path, editor, versionTag(0), json.RawMessage(`{}`), 403)
	request("PUT", path, operator, "", json.RawMessage(`{}`), 428)
	request("PUT", path, operator, `W/"0"`, json.RawMessage(`{}`), 412)
	for _, body := range []string{
		`null`, `{}`, `{"default_locale":"en","locales":null}`, `{"default_locale":"en","locales":[null]}`,
		`{"default_locale":"en","locales":[{"locale":"en","url":"https://external.example/"}]}`,
		`{"default_locale":"en","locales":[{"locale":"en","content_id":null}]}`,
		`{"default_locale":"en","locales":[{"locale":"en","content_id":"00000000-0000-0000-0000-000000000000"}]}`,
		`{"default_locale":"en","locales":[{"locale":"en","locale":"uk"}]}`,
		`{"default_locale":"en","locales":[{"locale":"en"}],"version":0}`,
	} {
		request("PUT", path, operator, versionTag(0), json.RawMessage(body), 400)
	}
	request("PUT", path, operator, versionTag(0), map[string]string{"default_locale": strings.Repeat("a", readingSettingsBodyLimit)}, 413)
	request("PUT", path, operator, versionTag(0), json.RawMessage(`{"default_locale":"uk","locales":[{"locale":"en"}]}`), 422)
	request("PUT", path, operator, versionTag(0), json.RawMessage(`{"default_locale":"en","locales":[{"locale":"en"},{"locale":"en"}]}`), 422)
	payload := func(id uuid.UUID) json.RawMessage {
		return json.RawMessage(`{"default_locale":"en","locales":[{"locale":"en","content_id":"` + id.String() + `"},{"locale":"uk"}]}`)
	}
	for _, id := range []uuid.UUID{uk, other, hidden, draft, uuid.New()} {
		request("PUT", path, operator, versionTag(0), payload(id), 422)
	}

	put := func(id uuid.UUID, originHeader, media string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, origin.String()+path, bytes.NewReader(payload(id)))
		req.AddCookie(&http.Cookie{Name: api.cookie, Value: operator})
		req.Header.Set("Origin", originHeader)
		req.Header.Set("Content-Type", media)
		req.Header.Set("If-Match", versionTag(0))
		reply := httptest.NewRecorder()
		api.ServeHTTP(reply, req)
		return reply
	}
	if blocked := put(en, "https://foreign.example", "application/json"); blocked.Code != 403 {
		t.Fatal("cross-origin write passed")
	}
	if blocked := put(en, origin.String(), "text/plain"); blocked.Code != 415 {
		t.Fatal("non-JSON write passed")
	}
	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, 2)
	for _, id := range []uuid.UUID{en, secondEN} {
		go func() {
			<-start
			results <- put(id, origin.String(), "application/json")
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first.Code != 200 {
		first, second = second, first
	}
	if first.Code != 200 || second.Code != 409 || first.Header().Get("ETag") != versionTag(1) ||
		second.Header().Get("ETag") != versionTag(1) || !strings.Contains(second.Body.String(), "problem:stale") {
		t.Fatalf("concurrent PUT response codes = %d, %d; bodies = %s / %s", first.Code, second.Code, first.Body, second.Body)
	}
	reply := request("GET", path, operator, "", nil, 200)
	if reply.Body.String() != first.Body.String() {
		t.Fatal("GET did not retain the winning selection")
	}
	if before := requestOther("GET", path, operator, "", nil, 200); before.Body.String() != initial.Body.String() {
		t.Fatal("first host settings affected another host")
	}
	requestOther("PUT", path, operator, versionTag(0), payload(other), 200)

	list := func(client func(string, string, string, string, any, int) *httptest.ResponseRecorder, query string) uuidPage[readingTarget] {
		t.Helper()
		var page uuidPage[readingTarget]
		must(json.Unmarshal(client("GET", targets+"?"+query, operator, "", nil, 200).Body.Bytes(), &page))
		return page
	}
	page := list(request, "locale=en&limit=1")
	if len(page.Items) != 1 || page.Next != page.Items[0].ContentID {
		t.Fatal("expected first page and next cursor")
	}
	next := list(request, "locale=en&limit=1&after="+page.Next.String())
	if len(next.Items) != 1 || next.Next != uuid.Nil || next.Items[0].ContentID == page.Items[0].ContentID {
		t.Fatal("second page repeated or skipped an eligible article")
	}
	filtered := list(request, "locale=en&q=garden")
	if filtered.Next != uuid.Nil || len(filtered.Items) != 1 || filtered.Items[0] != (readingTarget{ContentID: en, Title: "Published Garden", Path: "/en/home"}) {
		t.Fatal("picker did not search the named public article")
	}
	if exact := list(request, "locale=uk&content_id="+uk.String()); len(exact.Items) != 1 || exact.Items[0].Title != "Головна сторінка" {
		t.Fatal("exact lookup did not hydrate the saved locale selection")
	}
	for _, id := range []uuid.UUID{hidden, draft, uk, other} {
		if got := list(request, "locale=en&content_id="+id.String()); got.Items == nil || len(got.Items) != 0 {
			t.Fatal("picker exposed a wrong-host, wrong-locale or nonpublic article")
		}
	}
	if remote := list(requestOther, "locale=en"); len(remote.Items) != 1 || remote.Items[0].ContentID != other {
		t.Fatal("picker did not honor configured host")
	}
	for _, query := range []string{"", "locale=EN", "locale=en&locale=uk", "locale=en&after=invalid",
		"locale=en&unknown=en", "locale=en&kind=unknown", "locale=en&content_id=bad", "locale=en&content_id=" + en.String() + "&q=garden"} {
		request("GET", targets+"?"+query, operator, "", nil, 400)
	}

	posts := makeArticle("en", "posts", "Reading list", host, pageKind, "public")
	more := makeArticle("en", "more-posts", "More reading", host, pageKind, "public")
	wrongNamespace := makeArticle("en", "desk-page", "Desk reading", host, otherPageKind, "public")
	wrongHost := makeArticle("en", "other-page", "Other reading", otherHost, pageKind, "public")
	wrongLanguage := makeArticle("uk", "pages", "Сторінка дописів", host, pageKind, "public")
	privatePage := makeArticle("en", "secret-page", "Secret reading", host, pageKind, "private")
	pageQuery := "locale=en&kind=posts-page"
	picker := list(request, pageQuery+"&limit=1")
	if len(picker.Items) != 1 || picker.Next == uuid.Nil {
		t.Fatal("expected paginated core/page results")
	}
	pickerNext := list(request, pageQuery+"&limit=1&after="+picker.Next.String())
	if len(pickerNext.Items) != 1 || pickerNext.Next != uuid.Nil || pickerNext.Items[0].ContentID == picker.Items[0].ContentID ||
		(picker.Items[0].ContentID != posts && picker.Items[0].ContentID != more) ||
		(pickerNext.Items[0].ContentID != posts && pickerNext.Items[0].ContentID != more) {
		t.Fatal("posts-page picker returned wrong type or host")
	}
	for _, query := range []string{"&q=list", "&content_id=" + posts.String()} {
		if match := list(request, pageQuery+query); len(match.Items) != 1 || match.Items[0].ContentID != posts {
			t.Fatal("posts-page picker could not find the published page")
		}
	}
	postsInput := func(id uuid.UUID) json.RawMessage {
		return json.RawMessage(`{"default_locale":"en","posts_per_page":7,"locales":[{"locale":"en","posts_page_id":"` + id.String() + `"},{"locale":"uk"}]}`)
	}
	for _, id := range []uuid.UUID{en, wrongNamespace, wrongHost, wrongLanguage, privatePage} {
		request("PUT", path, operator, versionTag(1), postsInput(id), 422)
		if got := list(request, pageQuery+"&content_id="+id.String()); len(got.Items) != 0 {
			t.Fatal("posts-page lookup exposed an ineligible page")
		}
	}
	for _, body := range []string{
		`{"default_locale":"en","posts_per_page":null,"locales":[{"locale":"en"}]}`,
		`{"default_locale":"en","posts_per_page":2.5,"locales":[{"locale":"en"}]}`,
		`{"default_locale":"en","locales":[{"locale":"en","posts_page_id":""}]}`,
	} {
		request("PUT", path, operator, versionTag(1), json.RawMessage(body), 400)
	}
	for _, body := range []string{
		`{"default_locale":"en","posts_per_page":0,"locales":[{"locale":"en"}]}`,
		`{"default_locale":"en","posts_per_page":101,"locales":[{"locale":"en"}]}`,
		`{"default_locale":"en","locales":[{"locale":"en","content_id":"` + posts.String() + `","posts_page_id":"` + posts.String() + `"}]}`,
	} {
		request("PUT", path, operator, versionTag(1), json.RawMessage(body), 422)
	}
	checkPosts := func(reply *httptest.ResponseRecorder, version int64, want *uuid.UUID) {
		t.Helper()
		var settings storage.ReadingSettings
		must(json.Unmarshal(reply.Body.Bytes(), &settings))
		if settings.Version != version || settings.PostsPerPage != 7 || reply.Header().Get("ETag") != versionTag(version) ||
			len(settings.Locales) < 2 || (settings.Locales[0].PostsPageID == nil) != (want == nil) ||
			want != nil && *settings.Locales[0].PostsPageID != *want {
			t.Fatal("reading response did not preserve the selected posts page or page size")
		}
	}
	checkPosts(request("PUT", path, operator, versionTag(1), postsInput(posts), 200), 2, &posts)
	request("PUT", path, operator, versionTag(1), payload(en), 409)
	legacy := json.RawMessage(`{"default_locale":"uk","locales":[{"locale":"en"},{"locale":"uk"},{"locale":"fr"}]}`)
	merged := request("PUT", path, operator, versionTag(2), legacy, 200)
	checkPosts(merged, 3, &posts)
	must(json.Unmarshal(merged.Body.Bytes(), &current))
	if current.DefaultLocale != "uk" || len(current.Locales) != 3 || current.Locales[2].PostsPageID != nil {
		t.Fatal("old wire client did not retain settings or added an unexpected posts page")
	}
	checkPosts(request("PUT", path, operator, versionTag(3), legacy, 200), 3, &posts)
	clear := json.RawMessage(`{"default_locale":"uk","locales":[{"locale":"en","posts_page_id":null},{"locale":"uk"}]}`)
	checkPosts(request("PUT", path, operator, versionTag(3), clear, 200), 4, nil)

	feedPayload := func(fields string) json.RawMessage {
		return json.RawMessage(`{"default_locale":"uk","locales":[{"locale":"en"},{"locale":"uk"}]` + fields + `}`)
	}
	for _, fields := range []string{`,"feed_items":null`, `,"feed_items":"1"`, `,"feed_items":1.5`, `,"feed_content":null`, `,"feed_content":1`, `,"feed_content":"links","feed_content":"full"`} {
		request("PUT", path, operator, versionTag(4), feedPayload(fields), 400)
	}
	for _, fields := range []string{`,"feed_items":0`, `,"feed_items":101`, `,"feed_content":""`, `,"feed_content":"Full"`, `,"feed_content":"body"`} {
		request("PUT", path, operator, versionTag(4), feedPayload(fields), 422)
	}
	checkFeed := func(reply *httptest.ResponseRecorder, version int64, limit int, mode string) {
		t.Helper()
		var settings storage.ReadingSettings
		must(json.Unmarshal(reply.Body.Bytes(), &settings))
		if settings.Version != version || reply.Header().Get("ETag") != versionTag(version) ||
			settings.FeedItems != limit || settings.FeedContent != mode || settings.PostsPerPage != 7 {
			t.Fatal("feed edit did not update its own fields or retain archive settings")
		}
	}
	checkFeed(request("PUT", path, operator, versionTag(4), feedPayload(`,"feed_content":"full"`), 200), 5, 20, "full")
	checkFeed(request("PUT", path, operator, versionTag(5), feedPayload(`,"feed_items":1`), 200), 6, 1, "full")
	request("PUT", path, operator, versionTag(5), feedPayload(""), 409)
	checkFeed(request("PUT", path, operator, versionTag(6), feedPayload(""), 200), 6, 1, "full")
	checkFeed(request("PUT", path, operator, versionTag(6), feedPayload(`,"feed_items":100,"feed_content":"excerpt"`), 200), 7, 100, "excerpt")
	checkFeed(request("GET", path, operator, "", nil, 200), 7, 100, "excerpt")
}

func TestReadingSiteProfileHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	site, host := uuid.New(), uuid.New()
	identity := access.New(store)
	password := uuid.NewString()
	if _, err := identity.CreateUser(ctx, site, "profile-admin", password, access.Admin, "", true); err != nil {
		t.Fatal(err)
	}
	session, err := identity.SignIn(ctx, site, "profile-admin", password)
	if err != nil {
		t.Fatal(err)
	}
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin})
	if err != nil {
		t.Fatal(err)
	}
	request := editorialAIRequest(t, &api, origin)
	const path = "/api/v1/site/reading"
	put := func(version int64, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		return request("PUT", path, session.Token, versionTag(version), json.RawMessage(body), status)
	}
	localeEntries := `{"default_locale":"en","locales":[{"locale":"en","site_title":"Garden","tagline":"Grow together"},{"locale":"uk","site_title":"Сад","tagline":"Ростемо разом"}]}`
	first := put(0, localeEntries, 200)
	for _, fragment := range []string{`"site_title":"Garden"`, `"site_title":"Сад"`, `"tagline":"Grow together"`, `"tagline":"Ростемо разом"`} {
		if !strings.Contains(first.Body.String(), fragment) {
			t.Fatalf("reading settings did not include %s: %s", fragment, first.Body)
		}
	}
	for _, invalid := range []struct {
		field, value string
		status       int
	}{
		{"site_title", "null", 400},
		{"tagline", "null", 400},
		{"site_title", "7", 400},
		{"tagline", "[]", 400},
		{"site_title", `"\ud800"`, 400},
		{"tagline", `"line\nbreak"`, 422},
		{"tagline", `"   "`, 422},
		{"site_title", `"` + strings.Repeat("🌿", 121) + `"`, 422},
		{"tagline", `"` + strings.Repeat("🌿", 281) + `"`, 422},
	} {
		put(1, `{"default_locale":"en","locales":[{"locale":"en","tagline":"an otherwise valid change"},{"locale":"uk","`+
			invalid.field+`":`+invalid.value+`}]}`, invalid.status)
	}
	body := `{"default_locale":"en","locales":[{"locale":"en","site_title":"` + "\xff" + `"}]}`
	req := httptest.NewRequest(http.MethodPut, origin.String()+path, strings.NewReader(body))
	req.AddCookie(&http.Cookie{Name: api.cookie, Value: session.Token})
	req.Header.Set("Origin", origin.String())
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("If-Match", versionTag(1))
	invalidUTF8 := httptest.NewRecorder()
	api.ServeHTTP(invalidUTF8, req)
	if invalidUTF8.Code != http.StatusBadRequest {
		t.Fatalf("invalid UTF-8 returned %d: %s", invalidUTF8.Code, invalidUTF8.Body)
	}
	get := request("GET", path, session.Token, "", nil, 200)
	if get.Body.String() != first.Body.String() || get.Header().Get("ETag") != versionTag(1) {
		t.Fatal("an invalid profile request changed the saved settings")
	}
	updated := put(1, `{"default_locale":"uk","locales":[{"locale":"uk","site_title":"","tagline":"Пора цвітіння"},{"locale":"en"}]}`, 200)
	var settings storage.ReadingSettings
	if err := json.Unmarshal(updated.Body.Bytes(), &settings); err != nil {
		t.Fatal(err)
	}
	for _, locale := range settings.Locales {
		switch locale.Locale {
		case "en":
			if locale.SiteTitle != "Garden" || locale.Tagline != "Grow together" {
				t.Fatalf("older client lost English profile: %+v", locale)
			}
		case "uk":
			if locale.SiteTitle != "" || locale.Tagline != "Пора цвітіння" {
				t.Fatalf("Ukrainian profile did not update: %+v", locale)
			}
		}
	}
	if strings.Count(updated.Body.String(), `"site_title"`) != 1 {
		t.Fatalf("cleared title should be omitted: %s", updated.Body)
	}
	var largest strings.Builder
	largest.WriteString(`{"default_locale":"en-x-00","locales":[`)
	title := strings.Repeat(`\ud83c\udf3f`, 120)
	tagline := strings.Repeat(`\ud83c\udf3f`, 280)
	for i := range 32 {
		if i > 0 {
			largest.WriteByte(',')
		}
		fmt.Fprintf(&largest, `{"locale":"en-x-%02d","site_title":"%s","tagline":"%s"}`, i, title, tagline)
	}
	largest.WriteString(`]}`)
	full := put(2, largest.String(), 200)
	if err := json.Unmarshal(full.Body.Bytes(), &settings); err != nil {
		t.Fatal(err)
	}
	if len(settings.Locales) != 32 || settings.Locales[31].SiteTitle != strings.Repeat("🌿", 120) ||
		settings.Locales[31].Tagline != strings.Repeat("🌿", 280) {
		t.Fatal("a full set of profiles could not round-trip")
	}
}
