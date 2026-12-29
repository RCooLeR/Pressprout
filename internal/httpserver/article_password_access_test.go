package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type readerAttemptStore struct {
	current storage.ArticlePasswordGate
	wait    time.Duration
	buckets []storage.SignInBucket
}

func (s *readerAttemptStore) ArticlePasswordPolicy(context.Context, uuid.UUID, uuid.UUID, string) (storage.ArticlePasswordGate, error) {
	return s.current, nil
}

func (s *readerAttemptStore) ReserveSignIn(_ context.Context, _ uuid.UUID, _ time.Time, _ time.Duration, buckets ...storage.SignInBucket) (time.Duration, error) {
	s.buckets = buckets
	return s.wait, nil
}

func TestArticleReaderUnlock(t *testing.T) {
	origin := url.URL{Scheme: "https", Host: "reader.example.test"}
	gate := storage.ArticlePasswordGate{SiteID: uuid.New(), HostID: uuid.New(), ContentID: uuid.New(), Path: "/article"}
	canonical := origin.JoinPath(gate.Path)
	store := &readerAttemptStore{current: gate, wait: 1500 * time.Millisecond}
	handler := NewArticlePasswordAccess(gate.SiteID, gate.HostID, origin, store, nil)
	post := func(originHeader, form string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, canonical.String(), strings.NewReader(form))
		req.Header.Set("Origin", originHeader)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := httptest.NewRecorder()
		handler.unlock(response, req, gate, *canonical)
		if len(response.Result().Cookies()) > 0 {
			t.Fatal("unexpected reader cookie")
		}
		return response
	}
	if post("null", "password=fixture").Code != http.StatusForbidden ||
		post(origin.String(), "password=a&password=b").Code != http.StatusBadRequest ||
		post(origin.String(), "password="+strings.Repeat("x", 4096)).Code != http.StatusBadRequest || len(store.buckets) != 0 {
		t.Fatal("invalid forms must fail before reserving an attempt")
	}
	limited := post(origin.String(), "password=fixture")
	if limited.Code != http.StatusTooManyRequests || limited.Header().Get("Retry-After") != "2" ||
		len(store.buckets) != 2 || store.buckets[0].Digest == store.buckets[1].Digest {
		t.Fatal("reader attempts must honor both source and edition limits")
	}
	// Model a policy change between checking the password and issuing a cookie.
	secret := uuid.NewString()
	verifier, err := access.NewPasswordVerifier(secret)
	if err != nil {
		t.Fatal(err)
	}
	gate.Verifier, store.wait = verifier, 0
	store.current = gate
	store.current.Generation++
	if post(origin.String(), url.Values{"password": {secret}}.Encode()).Code != http.StatusConflict {
		t.Fatal("unlock should require the edition whose password was checked")
	}
}

func TestArticleReaderCookieScope(t *testing.T) {
	now := time.Unix(10_000, 0)
	gate := storage.ArticlePasswordGate{SiteID: uuid.New(), HostID: uuid.New(), ContentID: uuid.New(), Epoch: uuid.New(),
		Revision: 3, Generation: 5, Key: [32]byte{1, 2, 3}}
	expires := now.Add(time.Hour)
	value := issueArticleReaderCookie(gate, expires)
	if !validArticleReaderCookie(gate, value, now) || validArticleReaderCookie(gate, value, expires) ||
		value == issueArticleReaderCookie(gate, expires) {
		t.Fatal("expected an individually issued, expiring reader cookie")
	}
	for _, invalid := range []string{"", value + "=", strings.Repeat("a", len(value)), value[1:]} {
		if validArticleReaderCookie(gate, invalid, now) {
			t.Fatal("invalid reader cookie accepted")
		}
	}
	for _, change := range []func(*storage.ArticlePasswordGate){
		func(g *storage.ArticlePasswordGate) { g.SiteID = uuid.New() }, func(g *storage.ArticlePasswordGate) { g.HostID = uuid.New() },
		func(g *storage.ArticlePasswordGate) { g.ContentID = uuid.New() }, func(g *storage.ArticlePasswordGate) { g.Epoch = uuid.New() },
		func(g *storage.ArticlePasswordGate) { g.Revision++ }, func(g *storage.ArticlePasswordGate) { g.Generation++ },
		func(g *storage.ArticlePasswordGate) { g.Key[0]++ },
	} {
		other := gate
		change(&other)
		if validArticleReaderCookie(other, value, now) {
			t.Fatal("reader cookie escaped its site, host, article, policy, edition or installation")
		}
	}
}

// protectedPageStore holds one page with a password and, like the database,
// knows it only by its path inside the garden.
type protectedPageStore struct {
	passwordArticleFixture
	gate     storage.ArticlePasswordGate
	policy   address.Policy
	attempts int
}

func (s *protectedPageStore) AddressPolicy(context.Context, uuid.UUID, uuid.UUID) (address.Policy, error) {
	return s.policy, nil
}

func (s *protectedPageStore) LookupPublicPage(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicPage, error) {
	return storage.PublicPage{}, storage.ErrNotFound
}

func (s *protectedPageStore) ArticlePasswordPolicy(_ context.Context, _, _ uuid.UUID, path string) (storage.ArticlePasswordGate, error) {
	if inside, _, err := address.DecodePath(path); err != nil || inside != s.gate.Path {
		return storage.ArticlePasswordGate{}, storage.ErrNotFound
	}
	return s.gate, nil
}

func (s *protectedPageStore) ReserveSignIn(context.Context, uuid.UUID, time.Time, time.Duration, ...storage.SignInBucket) (time.Duration, error) {
	s.attempts++
	return 0, nil
}

func TestArticlePasswordOpensThePageAtItsPublicAddress(t *testing.T) {
	origin := url.URL{Scheme: "https", Host: "reader.example.test"}
	secret := uuid.NewString()
	verifier, err := access.NewPasswordVerifier(secret)
	if err != nil {
		t.Fatal(err)
	}
	theme, err := rendering.LoadEntries(map[string]string{
		"single.html": `<!doctype html><title>{{.Content.Title}}</title><img src="{{.Content.FeaturedImageURL}}">`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	locales := []address.Locale{{Tag: "en"}, {Tag: "uk"}, {Tag: "zh-Hant-TW", Code: "zh"}}
	garden := address.Garden{Segments: []string{"library"}, SegmentsBeforeLanguage: 1}
	for _, tc := range []struct {
		name           string
		policy         address.Policy
		inside, public string
		elsewhere      string
	}{
		{"garden", address.Policy{Garden: garden, DefaultLocale: "en", Locales: locales},
			"/report", "/library/report", "/library/report/"},
		{"garden with trailing slash", address.Policy{Garden: garden, DefaultLocale: "en", Locales: locales, TrailingSlash: true},
			"/report", "/library/report/", "/library/report"},
		{"language of a garden", address.Policy{Garden: garden, DefaultLocale: "en", Locales: locales, TrailingSlash: true},
			"/uk/звіт", "/library/uk/%D0%B7%D0%B2%D1%96%D1%82/", "/uk/library/%D0%B7%D0%B2%D1%96%D1%82/"},
		{"main garden", address.Policy{DefaultLocale: "en", Locales: locales},
			"/report", "/report", "/report/"},
		{"main garden with trailing slash", address.Policy{DefaultLocale: "en", Locales: locales, TrailingSlash: true},
			"/report", "/report/", "/report"},
		{"address code of a language", address.Policy{DefaultLocale: "en", Locales: locales},
			"/zh-Hant-TW/report", "/zh/report", "/zh-Hant-TW/report"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cover := uuid.New()
			gate := storage.ArticlePasswordGate{SiteID: uuid.New(), HostID: uuid.New(), ContentID: uuid.New(),
				Path: tc.inside, Locale: "en", Verifier: verifier, Key: [32]byte{1, 2, 3}}
			store := &protectedPageStore{gate: gate, policy: tc.policy, passwordArticleFixture: passwordArticleFixture{asset: cover,
				page: storage.PublicPage{FeaturedImageVersionID: &cover, PublishedArticle: storage.PublishedArticle{
					PublishedItem: storage.PublishedItem{ContentID: gate.ContentID, Locale: "en", Path: tc.inside, Title: "Yearly report"}}}}}
			render := NewPasswordArticleRenderer(store, func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) { return theme, nil },
				nil, func(w http.ResponseWriter, _ *http.Request, _ storage.FeaturedRendition) {
					w.WriteHeader(http.StatusNoContent)
				}, nil)
			handler, err := NewPublicWithThemes(gate.SiteID, gate.HostID, origin.String(), store,
				func(context.Context) (*rendering.Renderer, error) { return theme, nil },
				PublicPageOptions{PasswordAccess: NewArticlePasswordAccess(gate.SiteID, gate.HostID, origin, store, render)})
			if err != nil {
				t.Fatal(err)
			}
			send := func(method, target, password string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
				t.Helper()
				req := httptest.NewRequest(method, origin.String()+target, strings.NewReader(url.Values{"password": {password}}.Encode()))
				req.Header.Set("Origin", origin.String())
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				for _, cookie := range cookies {
					req.AddCookie(cookie)
				}
				res := httptest.NewRecorder()
				handler.ServeHTTP(res, req)
				return res
			}

			canonical := origin.String() + tc.public
			form := send(http.MethodGet, tc.public, "")
			if form.Code != http.StatusOK || !strings.Contains(form.Body.String(), `action="`+canonical+`"`) {
				t.Fatalf("password form: %d %s", form.Code, form.Body)
			}
			wrong := send(http.MethodPost, tc.public, "wrong")
			if wrong.Code != http.StatusForbidden || len(wrong.Result().Cookies()) != 0 || !strings.Contains(wrong.Body.String(), `role="alert"`) {
				t.Fatalf("wrong password: %d %v %s", wrong.Code, wrong.Header(), wrong.Body)
			}
			right := send(http.MethodPost, tc.public, secret)
			cookies := right.Result().Cookies()
			if right.Code != http.StatusSeeOther || right.Header().Get("Location") != canonical || len(cookies) != 1 || cookies[0].Path != tc.public {
				t.Fatalf("right password: %d %v %s", right.Code, right.Header(), right.Body)
			}
			if res := send(http.MethodPost, tc.elsewhere, secret); res.Code != http.StatusNotFound {
				t.Fatalf("password sent to another spelling of the address: %d", res.Code)
			}
			if store.attempts != 2 {
				t.Fatalf("%d attempts counted, want 2", store.attempts)
			}

			page := send(http.MethodGet, tc.public, "", cookies...)
			if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Yearly report") {
				t.Fatalf("opened page: %d %s", page.Code, page.Body)
			}
			picture := regexp.MustCompile(`<img src="([^"]+)">`).FindStringSubmatch(page.Body.String())
			if picture == nil || picture[1] != tc.public+"?"+passwordArticleAssetParam+"=featured."+cover.String() {
				t.Fatalf("address of the picture: %q", picture)
			}
			if res := send(http.MethodGet, picture[1], "", cookies...); res.Code != http.StatusNoContent {
				t.Fatalf("picture: %d %s", res.Code, res.Body)
			}
			if res := send(http.MethodGet, picture[1], ""); res.Code != http.StatusNotFound {
				t.Fatalf("picture without the password: %d", res.Code)
			}
			if res := send(http.MethodGet, strings.Replace(picture[1], tc.public, tc.elsewhere, 1), "", cookies...); res.Code != http.StatusNotFound {
				t.Fatalf("picture at another spelling of the address: %d", res.Code)
			}
		})
	}
}
