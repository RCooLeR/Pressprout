package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/host/pages"
)

// A custom host prints a list on each page and answers one address of its own.
func TestSitePrintedPagesContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || os.Getenv("PRESSPROUT_TEST_DATABASE") == "" || engine == "" || dsn == "" {
		t.Skip("printed pages contract requires a disposable database")
	}
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	site, kind := uuid.New(), uuid.New()
	withoutClosingSlash(t, store, site)
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "print", Key: "story", Label: "Story"}))
	identity, password := access.New(store), uuid.NewString()
	actor, err := identity.CreateUser(ctx, site, "print-admin", password, access.Admin, "", true)
	must(err)
	session, err := identity.SignIn(ctx, site, "print-admin", password)
	must(err)

	const desk, public = "https://print-desk.example", "https://print-public.example"
	var titles []string // what the site's own index holds
	var version string  // and the content version it was read at
	var prints []pages.Page
	var own pages.Site
	var client *http.Client
	read := func(ctx context.Context) error {
		current, err := own.ContentVersion(ctx)
		if err != nil || current == version {
			return err
		}
		request, err := http.NewRequestWithContext(pages.Raw(ctx), http.MethodGet, public+"/_pressprout/api/v1/content?locale=en", nil)
		if err != nil {
			return err
		}
		response, err := client.Do(request)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		var list struct{ Items []struct{ Title string } }
		if response.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(response.Body)
			return fmt.Errorf("content list: %d %s", response.StatusCode, body)
		}
		if err := json.NewDecoder(response.Body).Decode(&list); err != nil {
			return err
		}
		titles, version = nil, current
		for _, item := range list.Items {
			titles = append(titles, item.Title)
		}
		slices.Sort(titles)
		return nil
	}
	hooks := pages.Hooks{
		Print: func(_ context.Context, page pages.Page) (pages.Printed, error) {
			prints = append(prints, page)
			return pages.Printed{HTML: fmt.Appendf(nil, "own|%s|%s|%s|%s", page.Kind, page.Title, page.CanonicalURL, strings.Join(titles, ",")), ContentVersion: version}, nil
		},
		Handler: func(_ context.Context, site pages.Site, next http.Handler) (http.Handler, error) {
			own, client = site, &http.Client{Transport: pages.Transport(next)}
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := read(r.Context()); err != nil {
					t.Error(err)
				}
				if r.URL.Path == "/search" {
					_, _ = io.WriteString(w, "own search "+r.FormValue("q"))
					return
				}
				next.ServeHTTP(w, r)
			}), nil
		},
	}
	handler, err := siteHandler(ctx, site, site, store, siteConfig{admin: desk, public: public, preview: public, themesDir: t.TempDir(), pages: hooks})
	must(err)
	request := func(method, address string, body any, tag string, expected int) *httptest.ResponseRecorder {
		t.Helper()
		raw, err := json.Marshal(body)
		must(err)
		req := httptest.NewRequest(method, address, bytes.NewReader(raw))
		if strings.HasPrefix(address, desk) {
			req.Header.Set("Cookie", (&http.Cookie{Name: "__Host-pressprout", Value: session.Token}).String())
			req.Header.Set("Origin", desk)
			req.Header.Set("Content-Type", "application/json")
		}
		if tag != "" {
			req.Header.Set("If-None-Match", tag)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != expected {
			t.Fatalf("%s %s returned %d, want %d: %s", method, address, res.Code, expected, res.Body)
		}
		return res
	}
	shows := func(address, want string) *httptest.ResponseRecorder {
		t.Helper()
		res := request(http.MethodGet, address, nil, "", 200)
		if res.Body.String() != want {
			t.Fatalf("%s shows %q, want %q", address, res.Body, want)
		}
		return res
	}
	draft := func(title string) storage.Snapshot {
		t.Helper()
		item, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: title, Body: []byte("[]")})
		must(err)
		return item
	}
	publish := func(item storage.Snapshot, path string) {
		t.Helper()
		_, err := store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: item.ContentID, ActorID: actor, ExpectedVersion: item.Version},
			HostID: site, Path: path, Revision: item.Revision, Visibility: "public"})
		must(err)
	}

	first, second := draft("First"), draft("Second")
	publish(first, "/en/first")
	const firstPage = "own|public|First|" + public + "/en/first|"
	tag := shows(public+"/en/first", firstPage+"First").Header().Get("ETag")
	count := len(prints)
	if request(http.MethodGet, public+"/en/first", nil, tag, 304); tag == "" || len(prints) != count {
		t.Fatalf("the page was printed again without a change: tag %q, %d prints", tag, len(prints)-count)
	}

	// A preview is printed too, before the page has a public address.
	res := request(http.MethodPost, desk+"/api/v1/content/"+second.ContentID.String()+"/previews", map[string]any{"revision": second.Revision}, "", 201)
	var link struct{ URL string }
	must(json.Unmarshal(res.Body.Bytes(), &link))
	address, err := url.Parse(link.URL)
	must(err)
	preview := request(http.MethodGet, public+address.Path, nil, "", 200)
	if !strings.HasPrefix(preview.Body.String(), "own|preview|Second|") || !strings.HasSuffix(preview.Body.String(), "|First") ||
		!strings.Contains(preview.Header().Get("Cache-Control"), "no-store") || !strings.Contains(preview.Header().Get("Content-Security-Policy"), "img-src 'self' data:;") {
		t.Fatalf("preview = %v %s", preview.Header(), preview.Body)
	}

	// A publication shows in the lists of all other pages with the next request.
	publish(second, "/en/second")
	if res := request(http.MethodGet, public+"/en/first", nil, tag, 200); res.Body.String() != firstPage+"First,Second" {
		t.Fatalf("after a publication the first page shows %q", res.Body)
	}
	before, err := own.ContentVersion(ctx)
	must(err)
	err = store.Unpublish(ctx, storage.PublicationChange{SiteID: site, ContentID: second.ContentID, ActorID: actor, ExpectedVersion: second.Version + 1})
	must(err)
	after, err := own.ContentVersion(ctx)
	must(err)
	if a, _ := strconv.Atoi(before); after == before || a == 0 {
		t.Fatalf("content version stayed %s after a withdrawal", after)
	}
	shows(public+"/en/first", firstPage+"First")
	count = len(prints)
	request(http.MethodGet, public+"/en/second", nil, "", 404)

	// Its own address, and the page of the theme for its own code only.
	shows(public+"/search?q=ink", "own search ink")
	raw, err := http.NewRequestWithContext(pages.Raw(ctx), http.MethodGet, public+"/en/first", nil)
	must(err)
	response, err := client.Do(raw)
	must(err)
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	must(err)
	if response.StatusCode != 200 || !bytes.Contains(body, []byte("<title>First")) || len(prints) != count {
		t.Fatalf("raw page: %d %s", response.StatusCode, body)
	}
	request(http.MethodGet, public+"/_pressprout/api/v1/content?locale=en", nil, "", 404) // the module is off
	// The desk and its interface never pass the site's own code.
	if res := request(http.MethodGet, desk+"/api/v1/session", nil, "", 200); strings.Contains(res.Body.String(), "own|") {
		t.Fatal("the site's own code answered for the desk")
	}
}
