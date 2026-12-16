package preview

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

type previewFixture struct {
	target    storage.PreviewTarget
	published []storage.PublishedItem
	state     storage.ThemeState
	grant     storage.PreviewGrant
	profile   storage.SiteProfile
	menu      func(uuid.UUID, uuid.UUID, string, string) ([]content.NavigationLink, error)
	featured  *storage.PreviewFeaturedImage
	pageReads int
	// agentEnds is when the agent connection ends; agent is its authority.
	agentEnds time.Time
	agent     storage.RemoteMCPAuthority
}

func (f *previewFixture) PreviewGalleryRendition(context.Context, uuid.UUID, [32]byte, uuid.UUID, time.Time) (storage.PreviewFeaturedAsset, error) {
	return storage.PreviewFeaturedAsset{}, storage.ErrNotFound
}

func (f *previewFixture) PreviewInlineRendition(_ context.Context, _ uuid.UUID, _ [32]byte, _ uuid.UUID, _ time.Time) (storage.PreviewFeaturedAsset, error) {
	return storage.PreviewFeaturedAsset{}, storage.ErrNotFound
}

func (f *previewFixture) PreviewTarget(_ context.Context, siteID uuid.UUID, _ [32]byte, _ uuid.UUID, _ int64, _ time.Time) (storage.PreviewTarget, error) {
	if f.target.User.SiteID != siteID {
		return storage.PreviewTarget{}, storage.ErrNotFound
	}
	return f.target, nil
}

func (f *previewFixture) CreatePreview(_ context.Context, grant storage.PreviewGrant, _ time.Time) error {
	f.grant = grant
	return nil
}

func (f *previewFixture) CreateAgentPreview(_ context.Context, a storage.RemoteMCPAuthority, grant storage.PreviewGrant, _ time.Time) (time.Time, error) {
	if a.SiteID != grant.SiteID || a.TokenDigest != f.agent.TokenDigest {
		return time.Time{}, storage.ErrNotFound
	}
	if f.agentEnds.Before(grant.ExpiresAt) {
		grant.ExpiresAt = f.agentEnds
	}
	f.grant = grant
	return grant.ExpiresAt, nil
}

func (f *previewFixture) PreviewPage(_ context.Context, siteID, _ uuid.UUID, digest [32]byte, now time.Time) (storage.PreviewPage, error) {
	f.pageReads++
	if f.grant.SiteID != siteID || f.grant.TokenDigest != digest || !f.grant.ExpiresAt.After(now) {
		return storage.PreviewPage{}, storage.ErrNotFound
	}
	return storage.PreviewPage{
		SiteProfile: f.profile,
		ContentID:   f.grant.ContentID, User: f.target.User, Locale: f.target.Locale, Title: "<Draft>",
		TypeKey: "resource", Revision: f.grant.Revision, Theme: f.grant.Theme, FeaturedImage: f.featured,
		Body: []byte(`[{"type":"paragraph","text":"Private text"}]`),
	}, nil
}

func (f *previewFixture) PreviewFeaturedRendition(_ context.Context, siteID uuid.UUID, digest [32]byte, version uuid.UUID, now time.Time) (storage.PreviewFeaturedAsset, error) {
	if f.grant.SiteID != siteID || f.grant.TokenDigest != digest || !f.grant.ExpiresAt.After(now) ||
		f.featured == nil || f.featured.VersionID != version {
		return storage.PreviewFeaturedAsset{}, storage.ErrNotFound
	}
	return storage.PreviewFeaturedAsset{
		ContentID: f.grant.ContentID, User: f.target.User, Locale: f.target.Locale, Rendition: f.featured.Rendition,
	}, nil
}

func (f *previewFixture) ListPreviews(_ context.Context, siteID uuid.UUID, session [32]byte, contentID uuid.UUID, now time.Time) ([]storage.PreviewSummary, error) {
	g := f.grant
	if g.SiteID == siteID && g.SessionDigest == session && g.ContentID == contentID && g.ExpiresAt.After(now) {
		return []storage.PreviewSummary{{ID: g.ID, Revision: g.Revision, ExpiresAt: g.ExpiresAt}}, nil
	}
	return nil, nil
}

func (f *previewFixture) RevokePreview(_ context.Context, siteID uuid.UUID, session [32]byte, contentID, id uuid.UUID) error {
	if f.grant.SiteID == siteID && f.grant.SessionDigest == session && f.grant.ContentID == contentID && f.grant.ID == id {
		f.grant = storage.PreviewGrant{}
	}
	return nil
}

func (f *previewFixture) ThemeStatus(context.Context, uuid.UUID) (storage.ThemeState, error) {
	return f.state, nil
}

func (f *previewFixture) PublicNavigation(_ context.Context, site, host uuid.UUID, locale, key string) ([]content.NavigationLink, error) {
	if f.menu == nil {
		return nil, nil
	}
	return f.menu(site, host, locale, key)
}

func (f *previewFixture) ListPublished(context.Context, storage.ArchiveQuery) ([]storage.PublishedItem, error) {
	return nil, nil
}
func (f *previewFixture) PageTreeContext(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (storage.SiteSectionPlacement, *content.PageTreeView, *content.SiteSectionView, error) {
	return storage.SiteSectionPlacement{}, &content.PageTreeView{Ancestors: []content.PageTreeLink{{Title: "Guides", URL: "/guides"}}}, nil, nil
}

func TestPreviewLinkAndPrivateResponse(t *testing.T) {
	service, fixture := fixtureService(t)
	fixture.profile = storage.SiteProfile{SiteTitle: "Preview & <edition>", Tagline: "Pinned tagline"}
	ctx := context.Background()
	contentID := uuid.New()
	sessionBytes := [32]byte{1, 2, 3}
	session := tokenCodec.EncodeToString(sessionBytes[:])
	link, err := service.Issue(ctx, session, Request{ContentID: contentID, Revision: 3})
	if err != nil {
		t.Fatal(err)
	}
	address, err := url.Parse(link.URL)
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimPrefix(address.Path, PathPrefix)
	digest, ok := tokenDigest(token)
	if !ok || address.Host != service.origin.Host || address.RawQuery != "" || address.Fragment != "" ||
		digest != fixture.grant.TokenDigest || fixture.grant.SessionDigest != sha256.Sum256(sessionBytes[:]) || fixture.grant.HostID != service.hostID ||
		fixture.grant.Revision != 3 || !link.ExpiresAt.Equal(fixture.target.SessionExpiry) {
		t.Fatalf("unexpected grant and link metadata")
	}
	handler := service.Handler()
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, link.URL, nil))
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "<h1>&lt;Draft&gt;</h1>") ||
		!strings.Contains(res.Body.String(), "Preview &amp; &lt;edition&gt;") || !strings.Contains(res.Body.String(), "Pinned tagline") ||
		!strings.Contains(res.Body.String(), `href="https://public.example.test:8443/guides">Guides</a>`) ||
		!strings.Contains(res.Body.String(), `aria-current="page">&lt;Draft&gt;</span>`) ||
		!strings.Contains(res.Body.String(), "Private text") || strings.Contains(res.Body.String(), token) ||
		res.Header().Get("Cache-Control") != "private, no-store" || res.Header().Get("Referrer-Policy") != "no-referrer" ||
		!strings.Contains(res.Header().Get("Content-Security-Policy"), "script-src 'none'") ||
		!strings.Contains(res.Header().Get("X-Robots-Tag"), "noindex") || res.Header().Get("ETag") != "" {
		t.Fatalf("unexpected private preview response: %d %v", res.Code, res.Header())
	}
	for _, field := range []string{`"datePublished"`, `"dateModified"`, `application/ld+json`, `og:site_name`} {
		if strings.Contains(res.Body.String(), field) {
			t.Fatalf("private preview exposed public metadata %q", field)
		}
	}
	for _, invalid := range []string{
		"https://admin.example.test" + address.Path, link.URL + "?any=1",
		service.origin.String() + PathPrefix + strings.Replace(token, token[:1], "%41", 1),
	} {
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, invalid, nil))
		if res.Code != http.StatusNotFound {
			t.Errorf("expected invalid route to return 404, got %d", res.Code)
		}
	}
	if items, err := service.List(ctx, session, contentID); err != nil || len(items) != 1 || items[0].ID != link.ID {
		t.Fatalf("list issued preview: %v", err)
	}
	if err := service.Revoke(ctx, session, contentID, link.ID); err != nil {
		t.Fatal(err)
	}
	res = httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, link.URL, nil))
	if res.Code != http.StatusNotFound {
		t.Fatalf("revoked link returned %d", res.Code)
	}
}

func (f *previewFixture) ListPublishedType(_ context.Context, q storage.ArchiveQuery, namespace, key string) (string, []storage.PublishedItem, error) {
	if namespace != "core" || key != "post" || q.Locale != "en" || q.Limit != 3 {
		return "", nil, storage.ErrInvalid
	}
	return "Post", f.published, nil
}

func TestPreviewCandidateCollectionsAndExcerpt(t *testing.T) {
	s, f := fixtureService(t)
	repo, err := themes.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.themes = repo
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "templates"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"theme.json":            `{"id":"example.latest","version":"1.0.0","theme_api":"^1.0.0","entrypoints":["single"],"collections":{"latest":{"entry":"single.html","namespace":"core","type":"post","limit":2}}}`,
		"templates/single.html": `<p>{{.Content.Excerpt}}</p>{{range index .Collections "latest"}}<a href="{{.URL}}">{{.Title}}</a>{{end}}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	release, err := repo.Install(dir)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := extension.NewBuilder().Build()
	if err != nil {
		t.Fatal(err)
	}
	s.moduleBlocks = modules.NewBlockPresenter(registry, nil, s.siteID, s.hostID)
	id := uuid.New()
	f.published = []storage.PublishedItem{{ContentID: id, Title: "Current", Path: "/current"}, {ContentID: uuid.New(), Title: "New", Path: "/new"}, {ContentID: uuid.New(), Title: "Old", Path: "/old"}}
	page := storage.PreviewPage{Theme: &release.Reference, ContentID: id, Locale: "en", Title: "Draft", TypeKey: "post", Body: []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"excerpt":"Saved introduction"}`)}
	res := httptest.NewRecorder()
	s.servePage(t.Context(), res, httptest.NewRequest("GET", "/", nil), page, "/")
	if res.Code != 200 || res.Body.String() != `<p>Saved introduction</p><a href="https://public.example.test:8443/new">New</a><a href="https://public.example.test:8443/old">Old</a>` {
		t.Fatalf("preview %d: %s", res.Code, res.Body.String())
	}
}

func TestPreviewPinsManagedThemeAndRechecksGrant(t *testing.T) {
	service, fixture := fixtureService(t)
	var err error
	service.themes, err = themes.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.themes.Install(filepath.Join("..", "..", "themes", "starter")); err != nil {
		t.Fatal(err)
	}
	active, err := service.themes.Install(filepath.Join("..", "..", "themes", "starter-child"))
	if err != nil {
		t.Fatal(err)
	}
	fixture.state = storage.ThemeState{Generation: 1, Active: &active.Reference}
	contentID := uuid.New()
	session := tokenCodec.EncodeToString(make([]byte, 32))
	ctx := context.Background()
	link, err := service.Issue(ctx, session, Request{ContentID: contentID, Revision: 7})
	if err != nil {
		t.Fatal(err)
	}
	if fixture.grant.Theme == nil || *fixture.grant.Theme != active.Reference || fixture.grant.ThemeGeneration != 1 {
		t.Fatalf("did not pin active release: %+v", fixture.grant)
	}
	fixture.state = storage.ThemeState{Generation: 2}
	res := httptest.NewRecorder()
	service.Handler().ServeHTTP(res, httptest.NewRequest(http.MethodGet, link.URL, nil))
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `<main class="resource">`) {
		t.Fatalf("theme activation changed an existing preview: %d", res.Code)
	}
	fixture.target.User.Locale = "uk"
	res = httptest.NewRecorder()
	service.Handler().ServeHTTP(res, httptest.NewRequest(http.MethodGet, link.URL, nil))
	if res.Code != http.StatusNotFound {
		t.Fatalf("preview ignored changed locale grant: %d", res.Code)
	}
	if _, err := service.Issue(ctx, session, Request{ContentID: contentID, Revision: 8}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("issued link outside the grant: %v", err)
	}
}

func fixtureService(t *testing.T) (*Service, *previewFixture) {
	t.Helper()
	builtIn, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	site := uuid.New()
	now := time.Now().UTC().Truncate(time.Microsecond)
	fixture := &previewFixture{target: storage.PreviewTarget{
		User:   storage.SiteUser{SiteID: site, UserID: uuid.New(), UserGrant: storage.UserGrant{Role: "editor"}},
		Locale: "en", SessionExpiry: now.Add(time.Minute),
	}}
	service := &Service{
		siteID: site, hostID: uuid.New(), origin: url.URL{Scheme: "https", Host: "preview.example.test"}, builtIn: builtIn, store: fixture,
		publicOrigin: url.URL{Scheme: "https", Host: "public.example.test:8443"},
		now:          func() time.Time { return now },
	}
	return service, fixture
}

func TestPreviewUsesSelectedMenuOnPublicOrigin(t *testing.T) {
	service, fixture := fixtureService(t)
	var err error
	service.themes, err = themes.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join("..", "..")
	selected, err := service.themes.Install(filepath.Join(root, "testdata", "theme-navigation"))
	if err != nil {
		t.Fatal(err)
	}
	noMenu, err := service.themes.Install(filepath.Join(root, "themes", "starter"))
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	key := "trail-menu"
	fixture.menu = func(site, host uuid.UUID, locale, receivedKey string) ([]content.NavigationLink, error) {
		calls++
		if site != service.siteID || host != service.hostID || locale != "en" || receivedKey != key {
			t.Errorf("preview queried an incorrect navigation scope")
		}
		return []content.NavigationLink{{
			Label: "Guide", URL: "/en/guide", Children: []content.NavigationLink{
				{Label: "Nested", URL: "/en/%D0%A2%D0%B5%D1%81%D1%82?q=1#map"}, {Label: "Within this page", URL: "#details"}},
		}, {Label: "Sections", Group: true, Children: []content.NavigationLink{{Label: "Top", URL: "#", NewTab: true, Rel: "friend", Title: "Top link"}}},
			{Label: "Empty group", Group: true, Children: []content.NavigationLink{{Label: "Bad child", URL: "//unsafe.example"}}},
			{Label: "External", URL: "https://elsewhere.example/guide"}, {Label: "Bad", URL: "//unsafe.example"}}, nil
	}
	ctx := t.Context()
	var secret [32]byte
	session := tokenCodec.EncodeToString(secret[:])
	req := Request{ContentID: uuid.New(), Revision: 1}
	issue := func(theme *storage.ThemeReference) Link {
		t.Helper()
		fixture.state = storage.ThemeState{Generation: 1, Active: theme}
		link, err := service.Issue(ctx, session, req)
		if err != nil {
			t.Fatal(err)
		}
		return link
	}
	get := func(link Link) *httptest.ResponseRecorder {
		res := httptest.NewRecorder()
		service.Handler().ServeHTTP(res, httptest.NewRequest(http.MethodGet, link.URL, nil))
		return res
	}
	link := issue(&selected.Reference)
	fixture.state.Active = &noMenu.Reference
	res := get(link)
	if res.Code != http.StatusOK || calls != 1 || !strings.Contains(res.Body.String(), `href="https://public.example.test:8443/en/guide"`) ||
		strings.Contains(res.Body.String(), service.origin.Host) || strings.Contains(res.Body.String(), "unsafe.example") ||
		!strings.Contains(res.Body.String(), `<span>Sections</span>`) || !strings.Contains(res.Body.String(), `href="#" target="_blank" rel="friend noopener" title="Top link"`) ||
		strings.Contains(res.Body.String(), "Empty group") ||
		res.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("pinned menu response differed from expected public scope: %d (calls %d)", res.Code, calls)
	}
	if res := get(issue(&noMenu.Reference)); res.Code != http.StatusOK || calls != 1 {
		t.Fatalf("unconfigured template queried navigation: %d (calls %d)", res.Code, calls)
	}
	key = "primary"
	res = get(issue(nil))
	if res.Code != http.StatusOK || calls != 2 ||
		!strings.Contains(res.Body.String(), `href="https://public.example.test:8443/en/%D0%A2%D0%B5%D1%81%D1%82?q=1#map"`) ||
		!strings.Contains(res.Body.String(), `href="#details"`) ||
		!strings.Contains(res.Body.String(), `href="https://elsewhere.example/guide"`) {
		t.Fatalf("built-in nested navigation was unavailable: %d (calls %d)", res.Code, calls)
	}
}

// An agent connection gets the same private link as the desk, held by the
// connection and ending with it.
func TestAgentPreviewLink(t *testing.T) {
	service, fixture := fixtureService(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return now }
	fixture.agent = storage.RemoteMCPAuthority{SiteID: service.siteID, TokenDigest: [32]byte{7}}
	fixture.agentEnds = now.Add(time.Hour)
	contentID := uuid.New()
	link, err := service.IssueForAgent(ctx, fixture.agent, Request{ContentID: contentID, Revision: 4})
	if err != nil {
		t.Fatal(err)
	}
	address, err := url.Parse(link.URL)
	if err != nil {
		t.Fatal(err)
	}
	digest, ok := tokenDigest(strings.TrimPrefix(address.Path, PathPrefix))
	if !ok || address.Host != service.origin.Host || digest != fixture.grant.TokenDigest || fixture.grant.SessionDigest != [32]byte{} ||
		fixture.grant.Revision != 4 || fixture.grant.HostID != service.hostID || !link.ExpiresAt.Equal(now.Add(linkLifetime)) {
		t.Fatalf("unexpected agent grant and link: %+v %+v", link, fixture.grant)
	}
	res := httptest.NewRecorder()
	service.Handler().ServeHTTP(res, httptest.NewRequest(http.MethodGet, link.URL, nil))
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `href="https://public.example.test:8443/guides">Guides</a>`) ||
		!strings.Contains(res.Body.String(), `aria-current="page">&lt;Draft&gt;</span>`) ||
		!strings.Contains(res.Body.String(), "Private text") {
		t.Fatalf("agent preview returned %d", res.Code)
	}
	// A connection that ends sooner shortens the link.
	fixture.agentEnds = now.Add(3 * time.Minute)
	link, err = service.IssueForAgent(ctx, fixture.agent, Request{ContentID: contentID, Revision: 4})
	if err != nil || !link.ExpiresAt.Equal(fixture.agentEnds) {
		t.Fatalf("link outlived its connection: %v %v", link.ExpiresAt, err)
	}
	if _, err := service.IssueForAgent(ctx, storage.RemoteMCPAuthority{SiteID: service.siteID}, Request{ContentID: contentID, Revision: 4}); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("another credential got a link: %v", err)
	}
	if _, err := service.IssueForAgent(ctx, fixture.agent, Request{ContentID: contentID}); !errors.Is(err, storage.ErrInvalid) {
		t.Fatalf("a link without a revision: %v", err)
	}
}
