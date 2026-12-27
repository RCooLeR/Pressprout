package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/mail"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/modules/resourcetools"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

const backupTestSource = "pressprout_bundle_source"
const backupTestTarget = "pressprout_bundle_restore"
const backupTestFailure = "pressprout_bundle_failure"
const backupTestRepeat = "pressprout_bundle_repeat"

// Require the exact reserved database names on loopback before running any
// migration or restore command, even if a developer sets the fixture flags.
func checkBackupTestDSN(t *testing.T, engine storage.Engine, dsn, database string) {
	t.Helper()
	switch engine {
	case storage.PostgreSQL:
		cfg, err := pgx.ParseConfig(dsn)
		if err != nil || cfg.Host != "127.0.0.1" || cfg.Database != database || len(cfg.Fallbacks) != 0 {
			t.Fatal("expected the disposable loopback PostgreSQL database")
		}
	case storage.MySQL, storage.MariaDB:
		cfg, err := mysql.ParseDSN(dsn)
		if err != nil {
			t.Fatal("invalid disposable MySQL-family database settings")
		}
		host, _, err := net.SplitHostPort(cfg.Addr)
		if err != nil || cfg.Net != "tcp" || host != "127.0.0.1" || cfg.DBName != database {
			t.Fatal("expected the disposable loopback MySQL-family database")
		}
	default:
		t.Fatal("expected a supported backup fixture engine")
	}
}

func TestBackupCLIContract(t *testing.T) {
	sourceDSN, targetDSN := os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_BACKUP_DSN")
	failureDSN := os.Getenv("PRESSPROUT_TEST_BACKUP_FAILURE_DSN")
	repeatDSN := os.Getenv("PRESSPROUT_TEST_BACKUP_REPEAT_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || sourceDSN == "" || targetDSN == "" || failureDSN == "" || repeatDSN == "" {
		t.Skip("backup CLI contract requires fresh disposable source and target databases")
	}
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	checkBackupTestDSN(t, engine, sourceDSN, backupTestSource)
	checkBackupTestDSN(t, engine, targetDSN, backupTestTarget)
	checkBackupTestDSN(t, engine, failureDSN, backupTestFailure)
	checkBackupTestDSN(t, engine, repeatDSN, backupTestRepeat)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	credentials := func(name, dsn string) string {
		t.Helper()
		file := filepath.Join(root, name)
		check(os.WriteFile(file, []byte(dsn), 0600))
		return file
	}
	sourceFile, targetFile := credentials("source.dsn", sourceDSN), credentials("target.dsn", targetDSN)
	failureFile := credentials("failure.dsn", failureDSN)
	repeatFile := credentials("repeat.dsn", repeatDSN)
	cli := func(dsn string, args ...string) error {
		return Run(ctx, append([]string{"pressprout", "--engine", string(engine), "--dsn-file", dsn}, args...), io.Discard)
	}
	if err := cli(sourceFile, "check"); err == nil || !strings.Contains(err.Error(), "run migrate first") {
		t.Fatalf("readiness on an empty database should direct the operator to migrate: %v", err)
	}
	check(cli(sourceFile, "migrate"))
	ownerPassword := uuid.NewString()
	ownerFile := credentials("owner.password", ownerPassword)
	// The default modules plus those whose commands and pages the bundle fixtures use. The analytics
	// fixture turns agents on itself, which needs api-keys.
	check(cli(sourceFile, "site", "init", "--username", "install-owner", "--password-file", ownerFile, "--modules", "analytics,collaboration,downloads,discussion,forms,api-keys,consent,network,image-generation"))
	const path, title, article, media = "/en/restore-guide", "Restored field guide", "The bundle retained this article.", "Synthetic private document"
	privateDir := filepath.Join(root, "source-private")
	check(os.Mkdir(privateDir, 0700))
	library := filepath.Join(root, "source-themes")
	store, err := storage.Open(ctx, engine, sourceDSN)
	check(err)
	t.Cleanup(func() { _ = store.Close() })
	installation, err := store.InstalledSite(ctx)
	check(err)
	site, kind, host, actor := installation.SiteID, uuid.New(), installation.HostID, uuid.New()
	withoutClosingSlash(t, store, site)
	registry, err := modules.Compile()
	check(err)
	check(store.UseModuleRegistry(registry))
	gallery := storage.FieldDefinition{ID: uuid.New(), Key: "images", Kind: "reference", ReferenceEditor: "image", ReferenceList: true, Public: true}
	privateGallery := storage.FieldDefinition{ID: uuid.New(), Key: "research_images", Kind: "reference", ReferenceEditor: "image", ReferenceList: true}
	check(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "restore", Key: "guide", Label: "Guide",
		Fields: []storage.FieldDefinition{gallery, privateGallery}}))
	cover := importTestCover(t, ctx, store, privateDir, site, uuid.Nil, 40, 20)
	check(downloads.PrepareFeaturedImage(ctx, privateDir, store, site, cover.ID))
	inline := importTestCover(t, ctx, store, privateDir, site, uuid.Nil, 24, 12)
	check(downloads.PrepareInlineImage(ctx, privateDir, store, site, inline.ID))
	classic := prepareClassicImageBackup(t, store, site, host, actor, inline.ID, privateDir)
	const publishedExcerpt = "An independently authored preview for the restored article."
	draftBody := fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"excerpt":%q,"blocks":[
		{"id":"%s","type":"core.paragraph","version":1,"attrs":{"text":"%s"}},
		{"id":"%s","type":"core.image","version":1,"attrs":{"version_id":"%s","alt":"Restored inline image","caption":"Field guide"}}]}`,
		publishedExcerpt, uuid.New(), article, uuid.New(), inline.ID)
	authorID, err := access.New(store).CreateUser(ctx, site, "restored-author", uuid.NewString(), access.Editor, "", false)
	check(err)
	// An erased profile must survive both the original backup and a backup
	// of the restored installation. Keep the issued token only in test memory.
	retiredPassword := uuid.NewString()
	retired, err := access.New(store).CreateUser(ctx, site, "retired-contributor", retiredPassword, access.Editor, "", false)
	check(err)
	retiredSession, err := access.New(store).SignIn(ctx, site, "retired-contributor", retiredPassword)
	check(err)
	erasure, err := store.EraseSiteAccount(ctx, site, retired)
	check(err)
	checkReviewBackup := prepareReviewBackup(t, store, site, host, kind, authorID)
	checkMediaRightsBackup := prepareMediaRightsBackup(t, store, site, cover.ID)
	checkEditorialMediaBackup := prepareEditorialMediaBackup(t, store, site, host, privateDir)
	checkImageJobsBackup := prepareImageJobsBackup(t, ctx, store, site, privateDir)
	grantOperator, err := store.CreateSiteUser(ctx, site, "restored-grant-operator", "fixture-verifier", storage.UserGrant{Role: "admin"}, false)
	check(err)
	checkManagedGrantBackup := prepareManagedGrantBackup(t, ctx, store, site, grantOperator)
	checkContributionBackup := prepareContributionBackup(t, store, site, host, grantOperator)
	checkWritingGuideBackup := prepareWritingGuideBackup(t, ctx, store, site, grantOperator)
	checkDraftSEOBackup := prepareDraftSEOBackup(t, store, site, kind, host, grantOperator)
	checkACFBodyBackup := prepareACFBodyBackup(t, store, site, kind, host, grantOperator)
	checkRepositoryPackageBackup := prepareRepositoryPackageBackup(t, ctx, store, site)
	attribution := storage.WordPressAttribution{AuthorID: authorID, PublishedAt: time.Date(2005, 5, 6, 7, 8, 9, 0, time.UTC)}
	draft, err := store.ImportWordPressItem(ctx, storage.WordPressImportInput{
		SourceKey: "backup-example", ExternalID: 1, Fingerprint: sha256.Sum256(draftBody), Attribution: attribution, FeaturedImages: true,
		Draft: storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
			Locale: "en", Title: title, Slug: "restore-guide", Body: draftBody, CanSelectPrivateMedia: true, FeaturedImageVersionID: &cover.ID,
			Values: []storage.FieldValue{
				{ID: uuid.New(), FieldID: gallery.ID, Kind: "reference", State: "scalar", Reference: &inline.ID},
				{ID: uuid.New(), FieldID: privateGallery.ID, Kind: "reference", State: "scalar", Reference: &cover.ID, Ordinal: 1},
			}},
	})
	check(err)
	const listPath = "/en/restored-list"
	const heldListSource = "<!-- wp:list --><ol><li value='7'>Held item</li></ol><!-- /wp:list -->"
	listBody := func(first, second, source string) []byte {
		blockID := uuid.New()
		return fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"list_blocks":[%q],"blocks":[
			{"id":%q,"type":"core.list","version":1,"attrs":{"ordered":true,"items":[
				{"id":%q,"content":[{"type":"text","text":%q}]},{"id":%q,"content":[{"type":"text","text":%q}]}]}},
			{"id":%q,"type":"wordpress.source","version":1,"attrs":{"source_html":%q}}]}`,
			blockID.String(), blockID.String(), uuid.NewString(), first, uuid.NewString(), second, uuid.NewString(), source)
	}
	listImport := storage.WordPressImportInput{SourceKey: "backup-list", ExternalID: 2, ConvertLists: true, HostID: host, PublishPath: listPath,
		SEOProvider: "rank-math", SEOFocus: &storage.SEOFocusGroups{Phrases: []string{"Private import target"}, Related: [][]string{{"Independent target"}}},
		Draft: storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en",
			Title: "Restored list", Slug: "restored-list", Body: listBody("First", "Second", "<ol><li>First</li><li>Second</li></ol>")}}
	listImport.Fingerprint = sha256.Sum256(listImport.Draft.Body)
	publicList, err := store.ImportWordPressItem(ctx, listImport)
	check(err)
	originalList := content.PublicBlocks(listImport.Draft.Body)[0].List
	listImport.Draft.Body = fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[
		{"id":%q,"type":"wordpress.source","version":1,"attrs":{"source_html":%q}}]}`, uuid.NewString(), heldListSource)
	listImport.Fingerprint = sha256.Sum256(listImport.Draft.Body)
	listImport.PublishPath, listImport.ListsIncomplete = "", true
	heldList, err := store.ImportWordPressItem(ctx, listImport)
	check(err)
	if !publicList.Published || heldList.Published || !heldList.PreviousPublic || heldList.Revision <= publicList.Revision {
		t.Fatalf("list fixture did not retain the public selection during the hold: %+v, %+v", publicList, heldList)
	}
	sourceHeldRevision, err := store.GetRevision(ctx, heldList.ContentID, kind, heldList.Revision)
	check(err)
	thread := storage.DiscussionSnapshot{
		SiteID: site, SourceKey: "backup-example", ExternalID: 1, CommentStatus: "open",
		Comments: []storage.DiscussionSourceComment{
			{ExternalID: 10, Kind: storage.DiscussionCommentKind, Status: storage.DiscussionApproved,
				AuthorName: "Reader", Body: "First observation", CreatedAt: attribution.PublishedAt},
			{ExternalID: 11, ParentExternalID: 10, Kind: storage.DiscussionCommentKind, Status: storage.DiscussionPending,
				AuthorName: "Contributor", Body: "Archived reply", CreatedAt: attribution.PublishedAt.Add(time.Minute)},
		},
	}
	_, err = store.ImportDiscussion(ctx, thread)
	check(err)
	discussionQuery := storage.DiscussionQuery{SiteID: site, ContentID: draft.ContentID}
	before, err := store.ListDiscussion(ctx, discussionQuery)
	check(err)
	if len(before.Comments) != 2 || before.Comments[0].ParentID != before.Comments[1].ID {
		t.Fatal("backup fixture is missing the source thread")
	}
	reviewedReply, err := store.ModerateDiscussion(ctx, storage.DiscussionModeration{
		SiteID: site, ContentID: draft.ContentID, ActorID: actor, ID: before.Comments[0].ID,
		ExpectedVersion: before.Comments[0].Version, Status: storage.DiscussionApproved,
	})
	check(err)
	_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{
		SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version,
	}, Revision: draft.Revision, HostID: host, Path: path, Visibility: "public"})
	check(err)
	// A local policy decision, consumed allowance and submission receipt must
	// survive successive restores, including a later replay of the WXR.
	localPolicy, err := store.SetDiscussionPolicy(ctx, storage.DiscussionPolicyChange{
		SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: 1, CommentsOpen: true,
	})
	check(err)
	ratePolicy, err := store.SetDiscussionRatePolicy(ctx, site, 0, 1, 10)
	check(err)
	visitorInput := storage.DiscussionSubmission{
		SiteID: site, HostID: host, ContentID: draft.ContentID, ParentID: reviewedReply.ID, RequestID: uuid.New(),
		ClientIP: netip.MustParseAddr("192.0.2.17"), AuthorName: "Visiting reader", Body: "Visitor reply pending review",
	}
	check(store.SubmitDiscussion(ctx, visitorInput))
	const origin = "bundle.example"
	const feedOrigin = "https://" + origin
	const legacyAtomFeed = "tag:old.example,2014:field-notes"
	const legacyAtomEntry = "tag:old.example,2014:article-1"
	const legacyRSSGUID = "https://original.example/?p=301"
	check(store.ImportWordPressFeed(ctx, storage.WordPressFeedImport{
		SiteID: site, HostID: host, TypeID: kind, SourceKey: "backup-example", AtomFeedID: legacyAtomFeed,
		Items: []storage.WordPressFeedIdentity{{ExternalID: 1, RSSGUID: legacyRSSGUID, RSSPermalink: true, AtomID: legacyAtomEntry}},
	}))
	feedSite := func(database *storage.Store, themesDir, privateFiles string) http.Handler {
		t.Helper()
		handler, err := siteHandler(ctx, site, host, database, siteConfig{public: feedOrigin, themesDir: themesDir, privateFiles: privateFiles,
			wordpressFeedSource: "backup-example", newsPublicationName: backupNewsPublicationName})
		check(err)
		return handler
	}
	readDiscussionFeeds := func(handler http.Handler) [2]string {
		t.Helper()
		var bodies [2]string
		for i, route := range []string{"feed.rss", "feeds/en.rss"} {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, feedOrigin+httpserver.DiscussionPrefix+route, nil).WithContext(ctx))
			if response.Code != http.StatusOK || !strings.HasPrefix(response.Header().Get("Content-Type"), "application/rss+xml") {
				t.Fatalf("discussion feed %s returned %d with content type %q", route, response.Code, response.Header().Get("Content-Type"))
			}
			bodies[i] = response.Body.String()
		}
		return bodies
	}
	const blockPagePath, targetPath = "/en/restored-link-page", "/en/restore-resource"
	const blockPageText, targetTitle = "This page refers to a restored resource.", "Archived resource guide"
	const derivedPath = "/en/restore-estimated-resource"
	const readingTimeField = "library.reading-time"
	const overrideMinutes = int64(17)
	resourceKind := uuid.New()
	check(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: resourceKind, Namespace: "restore", Key: "resource", Label: "Resource"}))
	publishFixture := func(typeID uuid.UUID, slug, title, path string, body []byte, overrides map[string]*int64) storage.Snapshot {
		t.Helper()
		item, err := store.CreateDraft(ctx, storage.CreateDraftInput{
			SiteID: site, TypeID: typeID, OwnerID: actor, EditorID: actor, Locale: "en", Title: title, Slug: slug, Body: body,
			ModuleOverrides: overrides,
		})
		check(err)
		_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{
			SiteID: site, ContentID: item.ContentID, ActorID: actor, ExpectedVersion: item.Version,
		}, Revision: item.Revision, HostID: host, Path: path, Visibility: "public"})
		check(err)
		return item
	}
	minutes := overrideMinutes
	target := publishFixture(resourceKind, "restore-resource", targetTitle, targetPath, []byte("[]"), map[string]*int64{readingTimeField: &minutes})
	publishFixture(resourceKind, "restore-estimated-resource", "Estimated resource guide", derivedPath, []byte("[]"), nil)
	sourceBlockID := uuid.New()
	moduleBody := fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[
		{"id":"%s","type":"core.paragraph","version":1,"attrs":{"text":"%s"}},
		{"id":"%s","type":"%s","version":1,"attrs":{"content_id":"%s"}}]}`,
		uuid.New(), blockPageText, sourceBlockID, resourcetools.Summary, target.ContentID)
	publishFixture(kind, "restored-link-page", "Restored resource link", blockPagePath, moduleBody, nil)
	check(cli(sourceFile, "worker", "--once"))
	const menuKey, menuLabel = "restore-topics", "Browse archived field notes"
	const firstCategorySlug = "original-field-notes"
	categoryInput := storage.TaxonomyTermInput{
		SiteID: site, Kind: "category", Locale: "en", Label: "Field notes", Slug: firstCategorySlug,
	}
	category, err := store.RegisterTaxonomyTerm(ctx, categoryInput)
	check(err)
	categoryInput.TermID, categoryInput.Slug = category.ID, "restore-field-notes"
	category, err = store.RegisterTaxonomyTerm(ctx, categoryInput)
	check(err)
	ukCategory, err := store.CreateTaxonomyTranslation(ctx, site, category.ID, "uk", "Польові нотатки", "polovi-notatky", "")
	check(err)
	_, err = store.SaveNavigationMenu(ctx, site, actor, "en", menuKey, 0, []storage.NavigationEntry{
		{Label: menuLabel, TermID: &category.ID},
	})
	check(err)
	// A restored site must serve the configured temporary redirect and keep a
	// publisher's removed redirect from being recreated by an old CSV.
	const liveAlias, removedAlias = "/legacy-restore-guide", "/retired-restore-guide"
	aliasChange := storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version + 1}
	aliasChange.ExpectedVersion, err = store.SetArticleRedirect(ctx, aliasChange, host, liveAlias, 307)
	check(err)
	aliasChange.ExpectedVersion, err = store.SetArticleRedirect(ctx, aliasChange, host, removedAlias, 301)
	check(err)
	_, err = store.SetArticleRedirect(ctx, aliasChange, host, removedAlias, 0)
	check(err)
	observed := storage.NotFoundHit{Path: "/old-resource", Hits: 7, LastSeen: time.Now().UTC().Truncate(time.Microsecond)}
	check(store.RecordNotFound(ctx, site, host, []storage.NotFoundHit{observed}))
	// Keep a distinct language for the posts page so the existing English
	// archive, feeds and homepage still exercise the same publications.
	publishFrench := func(typeID uuid.UUID, slug, title string, pin bool) uuid.UUID {
		t.Helper()
		body := fmt.Appendf(nil, `[{"type":"paragraph","text":%q}]`, "Texte publié pour "+slug)
		if pin {
			body = fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"sticky":true,"blocks":[{"id":"%s","type":"core.paragraph","version":1,"attrs":{"text":%q}}]}`,
				uuid.New(), "Texte publié pour "+slug)
		}
		item, err := store.CreateDraft(ctx, storage.CreateDraftInput{
			SiteID: site, TypeID: typeID, OwnerID: actor, EditorID: actor, Locale: "fr",
			Slug: slug, Title: title, Body: body,
		})
		check(err)
		_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{
			SiteID: site, ContentID: item.ContentID, ActorID: actor, ExpectedVersion: item.Version,
		}, Revision: item.Revision, HostID: host, Path: "/fr/" + slug, Visibility: "public"})
		check(err)
		return item.ContentID
	}
	postsPageID := publishFrench(installation.PageTypeID, "journal", "Journal", false)
	firstPost := publishFrench(installation.PostTypeID, "premier", "Premier", true)
	secondPost := publishFrench(installation.PostTypeID, "deuxieme", "Deuxième", false)
	firstStatus, err := store.ContentStatus(ctx, site, firstPost)
	check(err)
	// A newer draft unpins the Post. Both restores must retain the active
	// pin until that draft is actually selected for publication.
	unpinned, err := store.SaveDraft(ctx, storage.SaveDraftInput{ContentID: firstPost, TypeID: installation.PostTypeID, EditorID: actor,
		Title: "Premier", Slug: "premier", ExpectedVersion: firstStatus.Version,
		Body: json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[]}`)})
	check(err)
	englishProfile := storage.SiteProfile{SiteTitle: "Field notes & guides"}
	frenchProfile := storage.SiteProfile{SiteTitle: "Carnet de terrain", Tagline: "Observations & récits"}
	home, err := store.SetReadingSettings(ctx, site, host, 0, storage.ReadingSettings{
		DefaultLocale: "uk", PostsPerPage: 1, FeedItems: 7, FeedContent: storage.FeedContentFull, Locales: []storage.HomepageLocale{
			{Locale: "en", ContentID: &draft.ContentID, SiteProfile: englishProfile},
			{Locale: "uk"}, {Locale: "fr", PostsPageID: &postsPageID, SiteProfile: frenchProfile},
		},
	})
	check(err)
	rendition, err := store.PublishedFeaturedRendition(ctx, site, host, draft.ContentID, cover.ID)
	check(err)
	renditionBytes, err := os.ReadFile(filepath.Join(privateDir, rendition.Checksum))
	check(err)
	inlineRendition, err := store.PublishedInlineRendition(ctx, site, host, draft.ContentID, inline.ID)
	check(err)
	inlineBytes, err := os.ReadFile(filepath.Join(privateDir, inlineRendition.Checksum))
	check(err)
	private, err := downloads.Import(ctx, privateDir, store, site, uuid.Nil, "guide.txt", "", strings.NewReader(media))
	check(err)
	// Sharing this specific version makes losing the editorial flag during restore observable.
	check(store.SetMediaEditorial(ctx, site, private.ID, true))
	pkg, err := store.CreateDownloadPackage(ctx, storage.DownloadPackageInput{SiteID: site, ContentID: draft.ContentID,
		Label: "Restored guide", Versions: []uuid.UUID{private.ID}, Quota: 1})
	check(err)
	bearer, requestDigest, bearerDigest, err := restoreGrant(site, pkg)
	check(err)
	grant, err := store.IssueDownloadGrant(ctx, site, pkg, private.ID, requestDigest, bearerDigest, time.Hour)
	check(err)
	publicPackage, err := store.CreateDownloadPackage(ctx, storage.DownloadPackageInput{SiteID: site, Label: "Public guide", Versions: []uuid.UUID{private.ID}})
	check(err)
	check(store.SetPublicDownload(ctx, site, publicPackage, private.ID, 1))
	publicAsset, err := store.AuthorizePublicDownload(ctx, site, publicPackage, "GET", false)
	check(err)
	check(store.RecordDownloadResult(ctx, site, publicAsset.AuditID, http.StatusOK, private.Size))
	checkDownloadTermsBackup := prepareDownloadTermsBackup(t, store, site, private.ID, grantOperator)
	checkDownloadBundleBackup := prepareDownloadBundleBackup(t, ctx, store, engine, site, sourceFile, privateDir, private, media)
	repository, err := themes.Open(library)
	check(err)
	priorTheme, checkEditorialDiscovery := prepareEditorialDiscoveryBackup(t, ctx, store, repository, engine, sourceDSN, installation, actor, feedOrigin)
	themeSource := filepath.Join(root, "theme-source")
	check(os.MkdirAll(filepath.Join(themeSource, "templates"), 0700))
	check(os.WriteFile(filepath.Join(themeSource, "theme.json"), []byte(`{"id":"bundle.fixture","version":"1.0.0","theme_api":"1.0.0"}`), 0600))
	const themeMarker = "Bundle theme"
	const theme = `<!doctype html><html lang="{{.Locale}}"><head>{{.Head}}{{.Measurement}}</head><body><main><h1>{{.Content.Title}}</h1>
		<p>Bundle theme</p>{{range .Content.Blocks}}{{if eq .Type "library.resource-summary"}}<a id="{{.ID}}" href="{{.URL}}">{{.Text}}</a>{{else}}<p>{{.Text}}</p>{{end}}{{end}}</main></body></html>`
	check(os.WriteFile(filepath.Join(themeSource, "templates", "single-guide.html"), []byte(theme), 0600))
	const resourceTheme = `<!doctype html><html lang="{{.Locale}}"><head>{{.Head}}</head><body>
		<main><h1>{{.Content.Title}}</h1>{{with index .Content.ModuleFields "library.reading-time"}}<p data-reading-time="{{.}}">{{.}} minutes</p>{{end}}</main>
		</body></html>`
	check(os.WriteFile(filepath.Join(themeSource, "templates", "single-resource.html"), []byte(resourceTheme), 0600))
	// The restored theme consumes the public archive model just as an
	// installed designer-authored theme would, including the composed head.
	const archiveTheme = `<!doctype html><html lang="{{.Locale}}"><head>{{.Head}}</head><body>
		<main data-theme="bundle-taxonomy"><h1>{{.Archive.Title}}</h1>
		{{range .Archive.Translations}}<a href="{{.URL}}" lang="{{.Locale}}">{{.Label}}</a>{{end}}</main></body></html>`
	check(os.WriteFile(filepath.Join(themeSource, "templates", "taxonomy-category.html"), []byte(archiveTheme), 0600))
	release, err := repository.Install(themeSource)
	check(err)
	currentTheme, err := store.SetTheme(ctx, site, priorTheme.Generation, &release.Reference)
	check(err)
	readArticleFeeds := func(handler http.Handler) [2]string {
		t.Helper()
		var feeds [2]string
		for i, format := range []string{"rss", "atom"} {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequestWithContext(ctx, http.MethodGet, feedOrigin+"/_pressprout/fr/feed."+format, nil))
			body := response.Body.String()
			if response.Code != http.StatusOK || !strings.Contains(body, "Texte publié pour premier") ||
				!strings.Contains(body, "Texte publié pour deuxieme") || strings.Contains(body, "Texte publié pour journal") {
				t.Fatalf("French %s feed lost published text or included the replaced posts page body (HTTP %d)", format, response.Code)
			}
			feeds[i] = body
		}
		return feeds
	}
	sourceHandler := feedSite(store, library, privateDir)
	readWordPressFeeds := func(handler http.Handler) [2]string {
		t.Helper()
		var feeds [2]string
		for i, route := range []string{"/?feed=rss2", "/feed/atom/"} {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequestWithContext(ctx, http.MethodGet, feedOrigin+route, nil))
			feeds[i] = response.Body.String()
			if response.Code != http.StatusOK || !strings.Contains(feeds[i], feedOrigin+path) || strings.Contains(feeds[i], feedOrigin+listPath) {
				t.Fatalf("WordPress subscription %s lost its captured article or included another import source", route)
			}
			if !strings.Contains(feeds[i], publishedExcerpt) || !strings.Contains(feeds[i], article) {
				t.Fatalf("WordPress subscription %s lost the author's preview or full text", route)
			}
		}
		if !strings.Contains(feeds[0], `isPermaLink="true">`+legacyRSSGUID+"</guid>") ||
			!strings.Contains(feeds[1], "<id>"+legacyAtomFeed+"</id>") || !strings.Contains(feeds[1], "<id>"+legacyAtomEntry+"</id>") {
			t.Fatal("the original RSS or Atom identity changed")
		}
		return feeds
	}
	sourceArticles := readArticleFeeds(sourceHandler)
	sourceFeeds := readDiscussionFeeds(sourceHandler)
	for _, feed := range sourceFeeds {
		if !strings.Contains(feed, thread.Comments[0].Body) || !strings.Contains(feed, reviewedReply.Body) ||
			strings.Contains(feed, visitorInput.Body) || strings.Contains(feed, visitorInput.AuthorName) {
			t.Fatal("source discussion feed did not show only the approved comments")
		}
	}
	mailText := filepath.Join(root, "mail.txt")
	check(os.WriteFile(mailText, []byte("Synthetic pending mail fixture."), 0600))
	check(cli(sourceFile, "mail", "enqueue", "--site-id", site.String(), "--idempotency-key", "backup-cli-mail",
		"--from", "sender@example.test", "--to", "recipient@example.test", "--subject", "Restore test",
		"--body-file", mailText, "--template-version", "1"))
	queued, err := store.ListMail(ctx, site, "queued", uuid.Nil, 10)
	check(err)
	if len(queued.Items) != 1 {
		t.Fatal("expected one queued source intent")
	}
	queuedID := queued.Items[0].ID
	inFlight, err := store.EnqueueMail(ctx, storage.MailIntent{SiteID: site, Key: "in-flight-mail",
		From: "sender@example.test", To: "recipient@example.test", Subject: "Restore in-flight",
		Body: "Synthetic in-flight mail fixture.", Locale: "en", Template: "1", Action: "fixture"})
	check(err)
	// Both fixture messages must actually reach their submission boundary.
	// A VM clock adjustment can briefly put an enqueued timestamp in the
	// future. Poll for due work just as the production mail worker does.
	claimQueued := func(id uuid.UUID, route func(string, int) string) storage.MailClaim {
		t.Helper()
		wait, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for {
			claim, err := store.ClaimMailWithRoute(wait, site, id, route)
			if err == nil {
				return claim
			}
			if !errors.Is(err, storage.ErrNotFound) {
				t.Fatalf("claim queued fixture mail: %v", err)
			}
			select {
			case <-tick.C:
			case <-wait.Done():
				t.Fatal("fixture mail did not become due within ten seconds")
			}
		}
	}
	routed := claimQueued(inFlight.ID, func(string, int) string { return "transactional" })
	check(store.BeginMailSubmission(ctx, routed))
	recoveryKey, err := mail.LoadRecoveryKey(credentials("recovery.key", strings.Repeat("ab", 32)))
	check(err)
	checkSourceRecovery := preparePasswordRecoveryBackup(t, ctx, store, recoveryKey, site, "restored-author", "first@example.test")

	checkCampaignBackup := prepareCampaignBackup(t, store, engine, site, host, kind, authorID)
	checkPatternRedirectBackup := preparePatternRedirectBackup(t, ctx, store, site, host, kind, actor, feedOrigin, path)
	checkTaxonomyFieldsBackup := prepareTaxonomyFieldsBackup(t, ctx, store, site, grantOperator)
	checkUserFieldsBackup := prepareUserFieldsBackup(t, ctx, store, site, grantOperator)
	checkFieldRowBlockBackup := prepareFieldRowBlockBackup(t, ctx, store, site, host, grantOperator)
	const recoveryTask = "recovery.nightly"
	check(store.UpsertScheduledTask(ctx, storage.ScheduledTask{
		SiteID: site, TaskKey: recoveryTask, JobType: "recovery.sync", IntervalSeconds: 60, Enabled: true,
	}))
	readyJob, err := store.TriggerScheduledTaskNow(ctx, site, recoveryTask)
	check(err)
	if readyJob.State != "ready" {
		t.Fatalf("expected ready job, got %s", readyJob.State)
	}
	bundle := filepath.Join(root, "bundle")
	const dumpName = "database.dump"
	dump := filepath.Join(bundle, dumpName)
	inventory := filepath.Join(bundle, "files.ndjson")
	if err := cli(sourceFile, "backup", "--site-id", uuid.NewString(), "--output", bundle,
		"--private-files-dir", privateDir, "--themes-dir", library); err == nil {
		t.Fatal("created a backup under a different site's identity")
	}
	backup := func() error {
		return cli(sourceFile, "backup", "--output", bundle,
			"--private-files-dir", privateDir, "--themes-dir", library)
	}
	const sampleModule = "library.resource-tools"
	check(cli(sourceFile, "module", "disable", "--module", sampleModule))
	checkSourceMCP := prepareEditorialMCPBackup(t, ctx, store, site, grantOperator, draft.ContentID)
	checkSharedMCP, prepareRepeatSharedMCP := prepareSharedMCPBackup(t, ctx, store, site, grantOperator)
	checkAnalyticsOperations, prepareRepeatAnalyticsOperations := prepareAnalyticsOperationsBackup(t, ctx, store, site, grantOperator)
	checkArticlePasswordBackup := prepareArticlePasswordBackup(t, ctx, store, site, host, kind, grantOperator, library)
	checkMeasurementBackup := prepareMeasurementBackup(t, ctx, store, site, host, kind, grantOperator, library)
	checkSecondaryEpoch := prepareSecondaryEpochBackup(t, ctx, store, privateDir)
	checkSourceKeys, prepareRepeatKeys := preparePersonalKeyBackup(t, ctx, store, engine, site, kind, grantOperator, draft.ContentID)
	checkNetworkBackup, prepareRepeatNetworkBackup := prepareNetworkBackup(t, ctx, store, installation, ownerPassword)
	checkOptionsBackup, prepareRepeatOptionsBackup := prepareOptionsBackup(t, ctx, store, engine, sourceFile, site)
	// Campaign and password fixtures can publish additional articles of the
	// bound type. Compare the exact public feed at the instant of backup.
	sourceWordPressFeeds := readWordPressFeeds(sourceHandler)
	check(backup())
	driver := "mysql"
	if engine == storage.PostgreSQL {
		driver = "pgx"
	}
	// The source delivers a message that the snapshot still describes as queued.
	// The destination must never infer from that snapshot that a retry is safe.
	sent := claimQueued(queuedID, nil)
	check(store.BeginMailSubmission(ctx, sent))
	_, err = store.FinishMail(ctx, sent, "accepted", "smtp_250")
	check(err)
	check(store.Close())
	// Change the live source after the snapshot. A recovered installation
	// must keep the module state recorded in the bundle.
	check(cli(sourceFile, "module", "enable", "--module", sampleModule))
	manifest := filepath.Join(bundle, "manifest.json")
	originalManifest, err := os.ReadFile(manifest)
	check(err)
	if err := backup(); err == nil {
		t.Fatal("backup overwrote an existing bundle")
	}
	still, err := os.ReadFile(manifest)
	check(err)
	if !bytes.Equal(still, originalManifest) {
		t.Fatal("backup changed the existing manifest")
	}

	// A bad bundle must leave the target empty enough for the next valid
	// restore to succeed, including on engines with nontransactional DDL.
	tables := "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE()"
	if engine == storage.PostgreSQL {
		tables = "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = 'public'"
	}
	database, err := sql.Open(driver, targetDSN)
	check(err)
	t.Cleanup(func() { _ = database.Close() })
	countTables := func(t *testing.T) int {
		t.Helper()
		var count int
		if err := database.QueryRowContext(ctx, tables).Scan(&count); err != nil {
			t.Fatal("could not inspect disposable target tables")
		}
		return count
	}
	if countTables(t) != 0 {
		t.Fatal("backup fixture target must start without tables")
	}
	assets := filepath.Join(root, "restored-assets")
	restore := func(destination string) error {
		return cli(targetFile, "restore", "--input", bundle, "--assets-dir", destination)
	}
	for _, checkFile := range []struct{ name, path string }{
		{"manifest", manifest}, {"inventory", inventory}, {"blob", filepath.Join(bundle, "private", private.Checksum)},
		{"featured rendition", filepath.Join(bundle, "private", rendition.Checksum)}, {"database dump", dump},
	} {
		t.Run("damaged "+checkFile.name, func(t *testing.T) {
			original, err := os.ReadFile(checkFile.path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.WriteFile(checkFile.path, original, 0600); err != nil {
					t.Error(err)
				}
			})
			damaged := append(bytes.Clone(original), '\n')
			if err := os.WriteFile(checkFile.path, append(damaged, 'x'), 0600); err != nil {
				t.Fatal(err)
			}
			if err := restore(assets); err == nil {
				t.Fatal("restore accepted a damaged bundle")
			}
			if countTables(t) != 0 {
				t.Fatal("damaged bundle changed the target database")
			}
			if _, err := os.Lstat(assets); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("damaged bundle installed target assets")
			}
		})
	}
	occupied := filepath.Join(root, "existing-assets")
	check(os.Mkdir(occupied, 0700))
	keep := filepath.Join(occupied, "keep")
	check(os.WriteFile(keep, []byte("existing data"), 0600))
	if err := restore(occupied); err == nil || countTables(t) != 0 {
		t.Fatal("restore accepted an occupied asset target or changed the empty database")
	}
	sentinel, err := os.ReadFile(keep)
	check(err)
	if string(sentinel) != "existing data" {
		t.Fatal("restore changed existing assets")
	}
	var restoreOutput bytes.Buffer
	check(Run(ctx, []string{"pressprout", "--engine", string(engine), "--dsn-file", targetFile, "restore", "--input", bundle, "--assets-dir", assets}, &restoreOutput))
	if !strings.Contains(restoreOutput.String(), "run restore finish. Start the server and review held background jobs and paused schedules in Tools > Queue") {
		t.Fatal("restore must put Desk review after finish and server startup")
	}
	restoredStore, err := storage.Open(ctx, engine, targetDSN)
	check(err)
	t.Cleanup(func() { _ = restoredStore.Close() })
	checkHeldWork := func() {
		t.Helper()
		detail, err := restoredStore.GetBackgroundJobDetail(ctx, site, readyJob.JobID)
		check(err)
		if detail.Job.State != "held_restore" {
			t.Fatalf("restored job state = %s", detail.Job.State)
		}
		overview, err := restoredStore.QueueOverview(ctx, site)
		check(err)
		for _, task := range overview.Schedules {
			if task.TaskKey == recoveryTask && !task.Enabled {
				return
			}
		}
		t.Fatal("restored schedule missing or enabled before operator review")
	}
	checkHeldWork()
	checkSourceMCP(restoredStore)
	checkDumpRemoved := func(dir string) {
		t.Helper()
		if _, err := os.Lstat(filepath.Join(dir, dumpName)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("the completed restore retained the staged database dump")
		}
	}
	checkDumpRemoved(assets)
	if countTables(t) == 0 {
		t.Fatal("the valid restore installed no database schema")
	}

	t.Run("native failure remains in maintenance", func(t *testing.T) {
		check := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		// Recompute the manifest so the command enters native restore on a
		// separate target. The client sees an invalid archive or SQL statement.
		nativeInput := []byte("INVALID BACKUP TEST STATEMENT;\n")
		var receipt map[string]json.RawMessage
		check(json.Unmarshal(originalManifest, &receipt))
		type entry struct {
			Path   string `json:"path"`
			Size   int64  `json:"size"`
			SHA256 string `json:"sha256"`
		}
		originalInventory, err := os.ReadFile(inventory)
		check(err)
		lines := bytes.Split(originalInventory, []byte("\n"))
		found := false
		for i, line := range lines {
			if len(line) == 0 {
				continue
			}
			var file entry
			check(json.Unmarshal(line, &file))
			if file.Path == dumpName {
				found = true
				file.Size = int64(len(nativeInput))
				file.SHA256 = fmt.Sprintf("%x", sha256.Sum256(nativeInput))
				lines[i], err = json.Marshal(file)
				check(err)
			}
		}
		if !found {
			t.Fatal("bundle manifest does not identify the native dump")
		}
		invalidInventory := bytes.Join(lines, []byte("\n"))
		var inventorySummary entry
		check(json.Unmarshal(receipt["inventory"], &inventorySummary))
		inventorySummary.Size = int64(len(invalidInventory))
		inventorySummary.SHA256 = fmt.Sprintf("%x", sha256.Sum256(invalidInventory))
		receipt["inventory"], err = json.Marshal(inventorySummary)
		check(err)
		invalidManifest, err := json.Marshal(receipt)
		check(err)
		originalDump, err := os.ReadFile(dump)
		check(err)
		t.Cleanup(func() {
			if err := os.WriteFile(dump, originalDump, 0600); err != nil {
				t.Error(err)
			}
			if err := os.WriteFile(manifest, originalManifest, 0600); err != nil {
				t.Error(err)
			}
			if err := os.WriteFile(inventory, originalInventory, 0600); err != nil {
				t.Error(err)
			}
		})
		check(os.WriteFile(dump, nativeInput, 0600))
		check(os.WriteFile(inventory, invalidInventory, 0600))
		check(os.WriteFile(manifest, invalidManifest, 0600))
		failureAssets := filepath.Join(root, "failed-native-assets")
		if err := cli(failureFile, "restore", "--input", bundle, "--assets-dir", failureAssets); err == nil {
			t.Fatal("restore accepted invalid native input with a valid checksum")
		}
		if err := cli(failureFile, "restore", "finish", "--site-id", site.String(), "--assets-dir", failureAssets); err == nil {
			t.Fatal("finish accepted an unsuccessful native restore")
		}
		if err := cli(failureFile, "worker", "--site-id", site.String(), "--once"); !errors.Is(err, storage.ErrRestoreMaintenance) {
			t.Fatalf("unsuccessful restore did not retain maintenance: %v", err)
		}
		failureDatabase, err := sql.Open(driver, failureDSN)
		check(err)
		defer failureDatabase.Close()
		var tableCount int
		check(failureDatabase.QueryRowContext(ctx, tables).Scan(&tableCount))
		if tableCount != 1 {
			t.Fatalf("automatic startup wrote schema during failed restore: %d tables", tableCount)
		}
		// A damaged guard lookup must also fail closed before schema writes.
		_, err = failureDatabase.ExecContext(ctx, "ALTER TABLE pressprout_restore_state RENAME COLUMN cache_epoch TO unavailable_epoch")
		check(err)
		if err := cli(failureFile, "worker", "--site-id", site.String(), "--once"); err == nil {
			t.Fatal("automatic startup ignored an unreadable restore guard")
		}
		check(failureDatabase.QueryRowContext(ctx, tables).Scan(&tableCount))
		if tableCount != 1 {
			t.Fatalf("automatic startup wrote schema after a guard lookup error: %d tables", tableCount)
		}
		_, err = failureDatabase.ExecContext(ctx, "ALTER TABLE pressprout_restore_state RENAME COLUMN unavailable_epoch TO cache_epoch")
		check(err)
	})

	serve := func(dir string) []string {
		return []string{"serve", "--site-id", site.String(), "--host-id", host.String(),
			"--listen", "127.0.0.1:0", "--ops-listen", "127.0.0.1:0", "--public-origin", "https://" + origin,
			"--private-files-dir", filepath.Join(dir, "private"), "--themes-dir", filepath.Join(dir, "themes")}
	}
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.ParseIP("127.0.0.1")})
	check(err)
	t.Cleanup(func() { _ = listener.Close() })
	for _, command := range [][]string{
		serve(assets),
		{"worker", "--site-id", site.String(), "--once"},
		{"mail", "drain", "--site-id", site.String(), "--smtp-addr", listener.Addr().String(),
			"--smtp-mode", "plain", "--smtp-allow-local-plaintext"},
	} {
		deadline, stop := context.WithTimeout(ctx, 3*time.Second)
		err := Run(deadline, append([]string{"pressprout", "--engine", string(engine), "--dsn-file", targetFile}, command...), io.Discard)
		stop()
		if !errors.Is(err, storage.ErrRestoreMaintenance) {
			t.Fatalf("%s was not blocked by restore maintenance: %v", command[0], err)
		}
	}
	check(listener.SetDeadline(time.Now().Add(20 * time.Millisecond)))
	connection, err := listener.AcceptTCP()
	if connection != nil {
		_ = connection.Close()
		t.Fatal("mail drain connected to SMTP during restore maintenance")
	}
	var networkErr net.Error
	if !errors.As(err, &networkErr) || !networkErr.Timeout() {
		t.Fatal("could not confirm the SMTP listener received no connection")
	}
	// Each fault passes the physical import but breaks a public route or a
	// retained revision. The restored site must stay offline until repaired.
	for _, fault := range []struct{ name, change, repair, problem string }{
		{"receipt linked across languages", "UPDATE form_submissions SET submission_locale='es' WHERE form_key='field-observations'",
			"UPDATE form_submissions SET submission_locale='it' WHERE form_key='field-observations'", "invalid form submission draft link"},
		{"homepage default language absent from configuration", "UPDATE reading_settings SET default_locale='de'",
			"UPDATE reading_settings SET default_locale='uk'", "stored reading settings are invalid"},
		{"posts page outside configured languages", "UPDATE reading_posts_pages SET locale='es' WHERE locale='fr'",
			"UPDATE reading_posts_pages SET locale='fr' WHERE locale='es'", "stored posts page assignment is invalid"},
		{"site profile outside configured languages", "UPDATE reading_site_profiles SET locale='es' WHERE locale='fr'",
			"UPDATE reading_site_profiles SET locale='fr' WHERE locale='es'", "stored site profile locale is invalid"},
		{"network origin stored with a default port", "UPDATE network_site_origins SET origin='https://first.example:443' WHERE origin='https://first.example'",
			"UPDATE network_site_origins SET origin='https://first.example' WHERE origin='https://first.example:443'", "stored network site is invalid"},
		{"sticky projection differs from publication", "UPDATE published_items SET sticky=FALSE WHERE canonical_path='/fr/premier'",
			"UPDATE published_items SET sticky=TRUE WHERE canonical_path='/fr/premier'", "published sticky setting differs"},
		{"post assigned as posts page", "UPDATE reading_posts_pages SET content_id=(SELECT content_id FROM published_items WHERE canonical_path='/fr/premier') WHERE locale='fr'",
			"UPDATE reading_posts_pages SET content_id=(SELECT content_id FROM published_items WHERE canonical_path='/fr/journal') WHERE locale='fr'",
			"stored posts page identity does not match"},
		{"disabled list checkpoint with a retained baseline", "UPDATE wordpress_import_items SET convert_lists=FALSE WHERE source_key='backup-list'",
			"UPDATE wordpress_import_items SET convert_lists=TRUE WHERE source_key='backup-list'", "invalid WordPress list checkpoint"},
		{"unfinished held mail attempt", "UPDATE mail_attempts SET outcome='started' WHERE connection_key='transactional'",
			"UPDATE mail_attempts SET outcome='unknown' WHERE connection_key='transactional'", "mail delivery history contains inconsistent"},
		{"unexpected gallery schema grant", `INSERT INTO schema_gallery_fields(type_id,schema_version,field_id)
			SELECT t.type_id,t.active_schema_version,f.field_id FROM content_types t CROSS JOIN schema_gallery_fields f
			WHERE t.namespace='restore' AND t.api_key='resource'`,
			"DELETE FROM schema_gallery_fields WHERE type_id IN (SELECT type_id FROM content_types WHERE namespace='restore' AND api_key='resource')", "invalid gallery schema projection"},
		{"missing gallery selection", "DELETE FROM revision_gallery_images",
			`INSERT INTO revision_gallery_images(content_id,revision,site_id,version_id,field_id)
			SELECT a.content_id,a.revision,im.site_id,im.version_id,f.field_id FROM article_revisions a
			JOIN revision_inline_images im ON im.content_id=a.content_id AND im.revision=a.revision
			JOIN schema_gallery_fields f ON f.type_id=a.type_id AND f.schema_version=a.schema_version`, "missing gallery revision membership"},
		{"extra gallery selection", `INSERT INTO revision_gallery_images(content_id,revision,site_id,version_id,field_id)
			SELECT g.content_id,g.revision,g.site_id,a.featured_image_version_id,g.field_id FROM revision_gallery_images g
			JOIN article_revisions a ON a.content_id=g.content_id AND a.revision=g.revision`,
			"DELETE FROM revision_gallery_images WHERE version_id IN (SELECT featured_image_version_id FROM article_revisions WHERE featured_image_version_id IS NOT NULL)", "invalid gallery revision membership"},
		{"superseded media rights active", "UPDATE media_rights SET is_current=TRUE WHERE territory='UA' AND rights_revision=1",
			"UPDATE media_rights SET is_current=FALSE WHERE territory='UA' AND rights_revision=1", "invalid media rights history"},
		{"quality queue selected wrong revision", "UPDATE content_quality_pending SET saved_revision=saved_revision+1",
			"UPDATE content_quality_pending SET saved_revision=saved_revision-1", "invalid queued quality revision"},
		{"lost moderation state", "UPDATE discussion_comments SET status='pending' WHERE source_comment_id=11", "UPDATE discussion_comments SET status='approved' WHERE source_comment_id=11", "invalid discussion moderation audit"},
		{"visitor receipt mismatch", "UPDATE discussion_comments SET body='Different' WHERE source_key IS NULL", "UPDATE discussion_comments SET body='Visitor reply pending review' WHERE source_key IS NULL", "invalid visitor discussion receipt"},
		{"visitor policy mismatch", "UPDATE discussion_policy_audit SET comments_open=false WHERE version=2", "UPDATE discussion_policy_audit SET comments_open=true WHERE version=2", "invalid discussion policy audit"},
		{"visitor counter mismatch", "UPDATE discussion_submission_limits SET total=0", "UPDATE discussion_submission_limits SET total=1", "invalid visitor discussion rate counters"},
		{"missing draft",
			"UPDATE content_items SET draft_revision=0 WHERE content_id IN (SELECT content_id FROM article_revisions WHERE slug='restore-guide')",
			"UPDATE content_items SET draft_revision=1 WHERE content_id IN (SELECT content_id FROM article_revisions WHERE slug='restore-guide')",
			"missing selected draft revision"},
		{"missing published revision",
			"UPDATE published_items SET revision=2 WHERE canonical_path='/en/restore-guide'",
			"UPDATE published_items SET revision=1 WHERE canonical_path='/en/restore-guide'",
			"invalid publication selection"},
		{"stale publication", "UPDATE published_items SET publication_generation=publication_generation+1", "UPDATE published_items SET publication_generation=publication_generation-1", "invalid publication selection"},
		{"lost original publication time", "UPDATE published_items SET published_at=updated_at WHERE canonical_path='/en/restore-guide'", "UPDATE published_items SET published_at=(SELECT source_published_at FROM wordpress_revision_attribution w WHERE w.content_id=published_items.content_id AND w.revision=published_items.revision) WHERE canonical_path='/en/restore-guide'", "invalid original publication date"},
		{"missing canonical route", "UPDATE routes SET kind='redirect' WHERE normalized_path='/en/restore-guide'", "UPDATE routes SET kind='canonical' WHERE normalized_path='/en/restore-guide'", "invalid publication selection"},
		{"extra canonical route", "INSERT INTO routes (site_id,host_id,normalized_path,content_id,kind) SELECT site_id,host_id,'/orphan',content_id,kind FROM routes WHERE kind='canonical' AND normalized_path='/en/restore-guide'", "DELETE FROM routes WHERE normalized_path='/orphan'", "orphaned canonical route"},
		{"missing canonical taxonomy claim", "DELETE FROM taxonomy_slug_claims WHERE normalized_slug='restore-field-notes'", "INSERT INTO taxonomy_slug_claims(site_id,garden_id,locale,kind,normalized_slug,term_id) SELECT site_id,garden_id,locale,kind,normalized_slug,term_id FROM taxonomy_localizations WHERE normalized_slug='restore-field-notes'", "missing canonical taxonomy claim"},
		{"orphaned taxonomy alias", "UPDATE taxonomy_slug_claims SET locale='fr' WHERE normalized_slug='original-field-notes'", "UPDATE taxonomy_slug_claims SET locale='en' WHERE normalized_slug='original-field-notes'", "orphaned taxonomy claim"},
		{"invalid module override", `UPDATE article_revisions SET module_overrides='{"library.reading-time":1.5}' WHERE module_overrides IS NOT NULL`, fmt.Sprintf(`UPDATE article_revisions SET module_overrides='{"library.reading-time":%d}' WHERE module_overrides IS NOT NULL`, overrideMinutes), "invalid revision module overrides"},
	} {
		t.Run(fault.name, func(t *testing.T) {
			if _, err := database.ExecContext(ctx, fault.change); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if _, err := database.ExecContext(ctx, fault.repair); err != nil {
					t.Error(err)
				}
			}()
			err := cli(targetFile, "restore", "finish", "--site-id", site.String(), "--assets-dir", assets)
			if err == nil || !strings.Contains(err.Error(), fault.problem) {
				t.Fatalf("finish did not diagnose the restored content: %v", err)
			}
			if err := cli(targetFile, "check"); !errors.Is(err, storage.ErrRestoreMaintenance) {
				t.Fatalf("failed verification released maintenance: %v", err)
			}
		})
	}
	for _, asset := range []struct {
		name     string
		checksum string
		data     []byte
	}{
		{"featured", rendition.Checksum, renditionBytes},
		{"inline", inlineRendition.Checksum, inlineBytes},
	} {
		for _, fault := range []string{"missing", "corrupt"} {
			t.Run(fault+" restored "+asset.name+" rendition", func(t *testing.T) {
				restoredPath := filepath.Join(assets, "private", asset.checksum)
				t.Cleanup(func() {
					if err := os.WriteFile(restoredPath, asset.data, 0600); err != nil {
						t.Error(err)
					}
				})
				var err error
				if fault == "missing" {
					err = os.Remove(restoredPath)
				} else {
					damaged := bytes.Clone(asset.data)
					damaged[len(damaged)-1] ^= 1
					err = os.WriteFile(restoredPath, damaged, 0600)
				}
				if err != nil {
					t.Fatal(err)
				}
				report, err := verifySiteAssets(ctx, restoredStore, site, filepath.Join(assets, "private"), filepath.Join(assets, "themes"))
				want := verificationCounts{Missing: 1}
				if fault == "corrupt" {
					want = verificationCounts{Corrupt: 1}
				}
				wantFeatured, wantInline := want, verificationCounts{Verified: 4}
				if asset.name == "inline" {
					wantFeatured, wantInline = verificationCounts{Verified: 1}, want
					wantInline.Verified = 3
				}
				if err != nil || report.Featured != wantFeatured || report.Inline != wantInline || report.Files != (verificationCounts{Verified: 9}) {
					t.Fatalf("image verification counts = %+v, %v", report, err)
				}
				if err := cli(targetFile, "restore", "finish", "--site-id", site.String(), "--assets-dir", assets); err == nil {
					t.Fatal("finish accepted an unavailable or corrupt rendition")
				}
				if err := cli(targetFile, "check"); !errors.Is(err, storage.ErrRestoreMaintenance) {
					t.Fatalf("failed image verification released maintenance: %v", err)
				}
			})
		}
	}
	held, err := restoredStore.ListMail(ctx, site, "unknown", uuid.Nil, 10)
	check(err)
	if len(held.Items) != 3 {
		t.Fatal("restoring did not hold queued, in-flight and recovery mail")
	}
	check(cli(targetFile, "mail", "reconcile", "--site-id", site.String(), "--mail-id", queuedID.String(), "--expected-attempt", "0", "--outcome", "accepted"))
	if err := cli(targetFile, "restore", "finish", "--site-id", uuid.NewString(), "--assets-dir", assets); err == nil {
		t.Fatal("finished a restore under a different site's identity")
	}
	check(cli(targetFile, "restore", "finish", "--assets-dir", assets))
	check(cli(targetFile, "check"))
	check(cli(targetFile, "worker", "--site-id", site.String(), "--once"))
	checkHeldWork()
	checkSourceRecovery(restoredStore)
	checkSourceKeys(restoredStore, targetDSN)
	checkSharedMCP(restoredStore)
	checkAnalyticsOperations(restoredStore)

	// Use a fresh asset path and a stopped target so the command must
	// distinguish a populated database from a truly empty destination.
	restoredRevision, err := restoredStore.GetRevision(ctx, draft.ContentID, kind, draft.Revision)
	check(err)
	delivered, _, err := restoredStore.ResolvePublic(ctx, site, host, path)
	check(err)
	if restoredRevision.Attribution != attribution || restoredRevision.EditorID != actor ||
		!delivered.PublishedAt.Equal(attribution.PublishedAt) || !delivered.UpdatedAt.After(delivered.PublishedAt) {
		t.Fatal("native restore lost editorial authorship, operation actor or publication chronology")
	}
	restoredRendition, err := restoredStore.PublishedFeaturedRendition(ctx, site, host, draft.ContentID, cover.ID)
	check(err)
	restoredInline, err := restoredStore.PublishedInlineRendition(ctx, site, host, draft.ContentID, inline.ID)
	check(err)
	if restoredInline != inlineRendition {
		t.Fatal("recovery lost the inline revision reference or rendition")
	}
	if restoredRevision.FeaturedImageVersionID == nil || *restoredRevision.FeaturedImageVersionID != cover.ID || restoredRendition != rendition {
		t.Fatal("recovery lost the featured image selection or approval")
	}
	check(restoredStore.CheckPublicDownload(ctx, site, publicPackage, private.ID))
	publicDetail, err := restoredStore.DownloadPackage(ctx, site, publicPackage)
	check(err)
	if publicDetail.GrantsIssued != 0 || publicDetail.Transfers != 1 || len(publicDetail.Versions) != 1 || publicDetail.Versions[0].Transfers != 1 {
		t.Fatalf("recovery lost public download history: %+v", publicDetail)
	}
	shared, err := restoredStore.EditorialMediaSummaries(ctx, site, []uuid.UUID{private.ID}, false)
	check(err)
	if len(shared) != 1 || shared[0].VersionID != private.ID || !shared[0].Editorial {
		t.Fatalf("recovery lost the editorial selection for version %s: %+v", private.ID, shared)
	}
	if enabled, err := restoredStore.ModuleEnabled(ctx, sampleModule); err != nil || enabled {
		t.Fatalf("recovery lost the disabled module state: enabled=%v err=%v", enabled, err)
	}
	// Simulate a stopped operator backfill for the retained, disabled
	// package. Core serving stays ready. Enabling must wait for an actual
	// migrate retry, including on engines that implicitly commit DDL.
	journal := extension.ModuleStoragePrefix(sampleModule) + "schema_migrations"
	_, err = database.ExecContext(ctx, "UPDATE "+journal+" SET phase='pending' WHERE step_number=2")
	check(err)
	check(cli(targetFile, "check"))
	if err := cli(targetFile, "module", "enable", "--module", sampleModule); err == nil {
		t.Fatal("an incomplete retained module was enabled")
	}
	check(cli(targetFile, "migrate"))
	check(cli(targetFile, "module", "enable", "--module", sampleModule))
	// The executable still has the correct release digest. An independent
	// mismatch in the recovered dependency graph must also be observable.
	const sampleRow = " WHERE module_id='library.resource-tools'"
	_, err = database.ExecContext(ctx, "UPDATE module_states SET dependencies='[]'"+sampleRow)
	check(err)
	if err := cli(targetFile, "check"); err == nil {
		t.Fatal("readiness accepted an enabled module with the wrong dependency list")
	}
	check(cli(targetFile, "module", "disable", "--module", sampleModule))
	if err := cli(targetFile, "module", "enable", "--module", sampleModule); err == nil {
		t.Fatal("activation accepted a retained module with the wrong dependency list")
	}
	_, err = database.ExecContext(ctx, `UPDATE module_states SET dependencies='["core.content"]'`+sampleRow)
	check(err)
	targetOnly, err := restoredStore.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Created after restore", Slug: "created-after-restore", Body: []byte("[]")})
	check(err)
	secondAssets := filepath.Join(root, "must-remain-absent")
	restoredTables := countTables(t)
	if err := restore(secondAssets); err == nil || countTables(t) != restoredTables {
		t.Fatal("restore accepted or changed a populated target database")
	}
	if _, err := os.Lstat(secondAssets); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("refusal against a populated target installed assets")
	}
	if _, err := restoredStore.ContentStatus(ctx, site, targetOnly.ContentID); err != nil {
		t.Fatal("refusal against a populated target lost the draft created after restore")
	}

	firstEpoch, err := restoredStore.RuntimeEpoch(ctx)
	check(err)
	if firstEpoch == uuid.Nil {
		t.Fatal("the first restored installation has no cache epoch")
	}
	checkArticlePasswordBackup(restoredStore, filepath.Join(assets, "themes"))
	checkMeasurementBackup(restoredStore, filepath.Join(assets, "themes"))
	checkSecondaryEpoch(restoredStore)
	checkNetworkBackup(restoredStore, database)
	checkOptionsBackup(targetFile)
	nextBundle, nextAssets := filepath.Join(root, "repeat-bundle"), filepath.Join(root, "repeat-assets")
	checkRepeatMCP := prepareEditorialMCPBackup(t, ctx, restoredStore, site, grantOperator, draft.ContentID)
	checkRepeatRecovery := preparePasswordRecoveryBackup(t, ctx, restoredStore, recoveryKey, site, "restored-author", "second@example.test")
	checkRepeatNetworkBackup := prepareRepeatNetworkBackup(restoredStore)
	checkRepeatOptionsBackup := prepareRepeatOptionsBackup(restoredStore)
	checkRepeatKeys := prepareRepeatKeys(restoredStore)
	checkRepeatSharedMCP := prepareRepeatSharedMCP(restoredStore)
	checkRepeatAnalyticsOperations := prepareRepeatAnalyticsOperations(restoredStore)
	check(cli(targetFile, "backup", "--site-id", site.String(), "--output", nextBundle,
		"--private-files-dir", filepath.Join(assets, "private"), "--themes-dir", filepath.Join(assets, "themes")))
	check(cli(repeatFile, "restore", "--input", nextBundle, "--assets-dir", nextAssets))
	checkDumpRemoved(nextAssets)
	repeatStore, err := storage.Open(ctx, engine, repeatDSN)
	check(err)
	t.Cleanup(func() { _ = repeatStore.Close() })
	checkSourceMCP(repeatStore)
	checkRepeatMCP(repeatStore)
	// The new restore must still be gated even though the backup's source
	// was already ready. A copied guard would conflict with that transition.
	if _, err := repeatStore.RuntimeEpoch(ctx); !errors.Is(err, storage.ErrRestoreMaintenance) {
		t.Fatalf("the second restore did not create its own maintenance state: %v", err)
	}
	check(cli(repeatFile, "restore", "finish", "--assets-dir", nextAssets))
	checkSourceRecovery(repeatStore)
	checkRepeatRecovery(repeatStore)
	checkSourceKeys(repeatStore, repeatDSN)
	checkRepeatKeys(repeatStore, repeatDSN)
	checkSharedMCP(repeatStore)
	checkRepeatSharedMCP(repeatStore)
	checkAnalyticsOperations(repeatStore)
	checkRepeatAnalyticsOperations(repeatStore)
	repeatDatabase, err := sql.Open(driver, repeatDSN)
	check(err)
	t.Cleanup(func() { _ = repeatDatabase.Close() })
	checkRepeatNetworkBackup(repeatStore, repeatDatabase)
	checkRepeatOptionsBackup(repeatFile)
	t.Log("both native restores discarded snapshot recovery contacts and challenges and quarantined their queued mail")
	feedSource, err := storage.Open(ctx, engine, sourceDSN)
	check(err)
	t.Cleanup(func() { _ = feedSource.Close() })
	sourceSite := feedSite(feedSource, library, privateDir)
	for _, recovery := range []struct {
		store  *storage.Store
		assets string
		dsn    string
	}{{restoredStore, assets, targetDSN}, {repeatStore, nextAssets, repeatDSN}} {
		restored := recovery.store
		restoredSite := feedSite(restored, filepath.Join(recovery.assets, "themes"), filepath.Join(recovery.assets, "private"))
		checkEditorialDiscovery(restored, filepath.Join(recovery.assets, "themes"), currentTheme, restoredSite)
		checkPatternRedirectBackup(restored, filepath.Join(recovery.assets, "themes"))
		checkDownloadBundleBackup(restored, filepath.Join(recovery.assets, "private"))
		checkTaxonomyFieldsBackup(restored)
		checkUserFieldsBackup(restored)
		checkFieldRowBlockBackup(restored)
		const excerptWord = "independently"
		search := httptest.NewRecorder()
		restoredSite.ServeHTTP(search, httptest.NewRequestWithContext(ctx, http.MethodGet,
			feedOrigin+"/_pressprout/en/search?q="+url.QueryEscape(excerptWord), nil))
		if search.Code != http.StatusOK {
			t.Fatalf("restored authored excerpt search returned HTTP %d", search.Code)
		}
		assertPublicExcerptSearch(t, search.Body.String(), feedOrigin+path, "en", excerptWord, true)
		matches, err := restored.SearchPublished(ctx, storage.ArchiveQuery{SiteID: site, HostID: host, Locale: "en", Limit: 2}, excerptWord)
		check(err)
		if len(matches) != 1 || matches[0].ContentID != draft.ContentID || matches[0].Path != path || matches[0].Revision != draft.Revision {
			t.Fatal("restore changed the publication selected by its authored excerpt")
		}
		if readWordPressFeeds(restoredSite) != sourceWordPressFeeds {
			t.Fatal("recovery changed the original WordPress subscriptions")
		}
		receipt, err := restored.InstalledSite(ctx)
		check(err)
		settings, err := restored.ReadingSettings(ctx, site, host)
		check(err)
		homeLocale, homePaths, err := restored.PublicHomepages(ctx, site, host)
		check(err)
		if settings.Version != home.Version || settings.PostsPerPage != 1 || settings.FeedItems != 7 ||
			settings.FeedContent != storage.FeedContentFull || homeLocale != "uk" || len(homePaths) != 3 ||
			homePaths["en"] != path || homePaths["uk"] != "" {
			t.Fatal("restore changed the homepage selection or a localized archive")
		}
		if len(settings.Locales) != 3 || settings.Locales[0].SiteProfile != englishProfile ||
			settings.Locales[1].SiteProfile != (storage.SiteProfile{}) || settings.Locales[2].SiteProfile != frenchProfile {
			t.Fatal("restore changed a localized site profile")
		}
		_, published, err := restored.ReadPublicRender(ctx, site, host, path)
		check(err)
		if published.SiteProfile != englishProfile {
			t.Fatal("restored public article lost its localized site title")
		}
		blog, err := restored.ReadPostsPage(ctx, site, host, "/fr/journal", nil)
		check(err)
		if blog.SiteProfile != frenchProfile || blog.Page.ContentID != postsPageID || blog.PostsPerPage != 1 || len(blog.Items) != 2 ||
			blog.Items[0].ContentID != firstPost || !blog.Items[0].Sticky || blog.Items[1].ContentID != secondPost || blog.Items[1].Sticky {
			t.Fatal("restored posts page lost its profile, assignment, page size or publication order")
		}
		tail, err := restored.ReadPostsPage(ctx, site, host, "/fr/journal", &storage.ArchiveCursor{
			PublishedAt: blog.Items[0].PublishedAt, ContentID: firstPost, Sticky: true,
		})
		check(err)
		if len(tail.Items) != 1 || tail.Items[0].ContentID != secondPost {
			t.Fatal("restored posts page cursor skipped or repeated a publication")
		}
		latest, err := restored.ContentStatus(ctx, site, firstPost)
		check(err)
		if latest.DraftRevision != unpinned.Revision || latest.PublishedRevision == nil || *latest.PublishedRevision == latest.DraftRevision {
			t.Fatal("restore lost the unpublished change to the sticky setting")
		}
		unpinnedRevision, err := restored.GetRevision(ctx, firstPost, installation.PostTypeID, latest.DraftRevision)
		check(err)
		draftPin, err := content.ArticleSticky(unpinnedRevision.Body)
		check(err)
		if draftPin {
			t.Fatal("restore pinned a draft that had cleared the setting")
		}
		if receipt != installation {
			t.Fatal("restored site, publication host or built-in content type identity changed")
		}
		_, err = access.New(restored).SignIn(ctx, site, "install-owner", ownerPassword)
		check(err)
		classic.checkRestored(restored, filepath.Join(recovery.assets, "private"))
		unlabelled, err := restored.GetImageDescription(ctx, site, cover.ID)
		check(err)
		if unlabelled != (storage.ImageDescription{}) {
			t.Fatal("restore changed the unlabelled cover image")
		}
		if _, err := restored.SiteAccountID(ctx, site, "retired-contributor"); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("restored an erased login: %v", err)
		}
		if _, err := access.New(restored).Authenticate(ctx, site, retiredSession.Token); !errors.Is(err, access.ErrCredentials) {
			t.Fatalf("restored a revoked session: %v", err)
		}
		repeated, err := restored.EraseSiteAccount(ctx, site, retired)
		check(err)
		if repeated != erasure {
			t.Fatal("restore lost the immutable erasure receipt")
		}
		checkReviewBackup(restored)
		checkMediaRightsBackup(restored)
		checkImageJobsBackup(restored, recovery.assets)
		checkManagedGrantBackup(restored)
		checkContributionBackup(restored)
		checkWritingGuideBackup(restored)
		checkDraftSEOBackup(restored)
		checkACFBodyBackup(restored)
		checkRepositoryPackageBackup(restored)
		checkDownloadTermsBackup(restored)
		// Reconciliation needs the last importer-owned private version as well
		// as the phrases themselves. Both copies were backed up before this edit.
		updateFocus := listImport
		updateFocus.SEOFocus = &storage.SEOFocusGroups{Phrases: []string{"Revised private target"}}
		updated, err := restored.ImportWordPressItem(ctx, updateFocus)
		check(err)
		if !updated.SEOFocusUpdated || updated.Action != "unchanged" || updated.Revision != heldList.Revision || updated.Published {
			t.Fatal("restored import lost private focus ownership or changed the article on replay")
		}
		checkCampaignBackup(restored, recovery.dsn)
		heldRevision, err := restored.GetRevision(ctx, heldList.ContentID, kind, heldList.Revision)
		check(err)
		visibleList, _, err := restored.ResolvePublic(ctx, site, host, listPath)
		check(err)
		if visibleList.Revision != publicList.Revision || !bytes.Equal(heldRevision.Body, sourceHeldRevision.Body) ||
			len(content.PublicBlocks(heldRevision.Body)) != 0 {
			t.Fatalf("restore changed the held source or previous list publication: %+v", visibleList)
		}
		withoutLists := listImport
		withoutLists.ConvertLists, withoutLists.ListsIncomplete = false, false
		if _, err := restored.ImportWordPressItem(ctx, withoutLists); !errors.Is(err, storage.ErrImportListsRequired) {
			t.Fatalf("restored checkpoint accepted replay without list opt-in: %v", err)
		}
		corrected := listImport
		corrected.ListsIncomplete, corrected.PublishPath = false, listPath
		const correctedSource = "<ol><li>Second</li><li>First</li></ol>"
		corrected.Draft.Body = listBody("Second", "First", correctedSource)
		corrected.Fingerprint = sha256.Sum256(corrected.Draft.Body)
		correctedList, err := restored.ImportWordPressItem(ctx, corrected)
		check(err)
		selected, err := restored.GetRevision(ctx, correctedList.ContentID, kind, correctedList.Revision)
		check(err)
		sourceJSON, err := json.Marshal(correctedSource)
		check(err)
		blocks := content.PublicBlocks(selected.Body)
		if len(blocks) != 1 || blocks[0].List == nil || blocks[0].List.ID != originalList.ID || len(blocks[0].List.Items) != 2 ||
			blocks[0].List.Items[0].ID != originalList.Items[1].ID || blocks[0].List.Items[1].ID != originalList.Items[0].ID ||
			blocks[0].Text != "Second\nFirst" || !bytes.Contains(selected.Body, sourceJSON) ||
			!correctedList.Published || correctedList.ContentID != heldList.ContentID {
			t.Fatalf("corrected import lost list identities after restoring a held source: %+v, %+v", blocks, correctedList)
		}
		detail, err := restored.MailDetail(ctx, site, queuedID)
		check(err)
		if detail.State != "accepted" || detail.Attempts != 0 || len(detail.Decisions) != 1 || detail.Decisions[0].Resolution != "accepted" {
			t.Fatal("restoring lost the operator's decision about a delivery made after the snapshot")
		}
		uncertain, err := restored.MailDetail(ctx, site, inFlight.ID)
		check(err)
		if uncertain.State != "unknown" || len(uncertain.History) != 1 || uncertain.History[0].ConnectionKey != "transactional" ||
			uncertain.History[0].Outcome != "unknown" || uncertain.History[0].FinishedAt == nil {
			t.Fatal("restoring lost the in-flight connection alias or released an uncertain delivery")
		}
		if _, err := restored.ClaimMail(ctx, site, inFlight.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("a worker could claim the unresolved delivery: %v", err)
		}
		asset, err := restored.PublishedGalleryRendition(ctx, site, host, draft.ContentID, inline.ID)
		check(err)
		if asset.Width != 24 || asset.Height != 12 {
			t.Fatalf("restored gallery lost rendition dimensions: %+v", asset)
		}
		if _, err := restored.PublishedGalleryRendition(ctx, site, host, draft.ContentID, cover.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("private gallery granted a public rendition after recovery: %v", err)
		}
		page, err := restored.ListDiscussion(ctx, discussionQuery)
		check(err)
		policy, err := restored.GetDiscussionPolicy(ctx, site, draft.ContentID)
		check(err)
		if policy != localPolicy || len(page.Comments) != 3 || page.Comments[1] != reviewedReply || page.Comments[1].ParentID != page.Comments[2].ID {
			t.Fatal("native recovery changed the discussion policy, moderation decision or reply chain")
		}
		visitor := page.Comments[0]
		if visitor.Status != storage.DiscussionPending || visitor.ParentID != reviewedReply.ID || visitor.Body != visitorInput.Body {
			t.Fatal("native recovery changed the pending visitor reply")
		}
		if readArticleFeeds(restoredSite) != sourceArticles {
			t.Fatal("recovery changed the French RSS or Atom representation")
		}
		restoredFeeds := readDiscussionFeeds(restoredSite)
		if restoredFeeds != sourceFeeds || strings.Contains(restoredFeeds[0], visitor.ID.String()) || strings.Contains(restoredFeeds[1], visitor.ID.String()) {
			t.Fatal("native recovery changed the public discussion feeds or exposed the pending comment UUID")
		}
		limits, err := restored.GetDiscussionRatePolicy(ctx, site)
		check(err)
		if limits != ratePolicy {
			t.Fatal("native recovery changed the discussion submission limits")
		}
		check(restored.SubmitDiscussion(ctx, visitorInput))
		// This two-minute fixture completes inside the ten-minute window
		// started by the source site's only accepted submission.
		another := visitorInput
		another.RequestID, another.Body = uuid.New(), "Another reply"
		if err := restored.SubmitDiscussion(ctx, another); !errors.Is(err, storage.ErrDiscussionRateLimited) {
			t.Fatalf("restored visitor allowance: %v", err)
		}
		thread.CommentStatus = "closed"
		thread.Comments[1].Body = "Later source edit"
		reimport, err := restored.ImportDiscussion(ctx, thread)
		check(err)
		if reimport.Unchanged != 1 || reimport.Preserved != 1 {
			t.Fatal("restored WordPress discussion checkpoints failed to protect the reviewed reply")
		}
		policy, err = restored.GetDiscussionPolicy(ctx, site, draft.ContentID)
		check(err)
		if policy != localPolicy {
			t.Fatal("WordPress replay replaced a restored editor policy")
		}
		_, err = restored.ModerateDiscussion(ctx, storage.DiscussionModeration{SiteID: site, ContentID: draft.ContentID,
			ActorID: actor, ID: visitor.ID, ExpectedVersion: visitor.Version, Status: storage.DiscussionApproved})
		check(err)
		for _, feed := range readDiscussionFeeds(restoredSite) {
			if !strings.Contains(feed, visitor.Body) || !strings.Contains(feed, visitor.ID.String()) {
				t.Fatal("the restored feed did not reflect a local moderation decision")
			}
		}
		if readDiscussionFeeds(sourceSite) != sourceFeeds {
			t.Fatal("moderating a comment after restore changed the source discussion feeds")
		}
		revision, err := restored.GetRevision(ctx, target.ContentID, resourceKind, target.Revision)
		check(err)
		if revision.ModuleOverrides[readingTimeField] != overrideMinutes {
			t.Fatalf("native recovery changed the retained module override: %v", revision.ModuleOverrides)
		}
		hits, err := restored.NotFoundReport(ctx, site, host, 100)
		check(err)
		if len(hits) != 1 || hits[0].Path != observed.Path || hits[0].Hits != observed.Hits || !hits[0].LastSeen.Equal(observed.LastSeen) {
			t.Fatal("native recovery changed the site's 404 history")
		}
		current, err := restored.ContentStatus(ctx, site, draft.ContentID)
		check(err)
		aliasChange.ExpectedVersion = current.Version
		if _, err := restored.ImportArticleRedirect(ctx, aliasChange, host, removedAlias, 301, path); !errors.Is(err, storage.ErrConflict) {
			t.Fatalf("a stale CSV could restore a removed redirect after native recovery: %v", err)
		}
	}
	nextEpoch, err := repeatStore.RuntimeEpoch(ctx)
	check(err)
	if nextEpoch == uuid.Nil || nextEpoch == firstEpoch {
		t.Fatal("the second restore reused the first installation's cache epoch")
	}
	checkArticlePasswordBackup(repeatStore, filepath.Join(nextAssets, "themes"))
	checkMeasurementBackup(repeatStore, filepath.Join(nextAssets, "themes"))
	checkSecondaryEpoch(repeatStore)
	status, err := repeatStore.ContentStatus(ctx, site, targetOnly.ContentID)
	check(err)
	if status.Version != targetOnly.Version || status.DraftRevision != targetOnly.Revision || status.PublishedRevision != nil {
		t.Fatal("the second restore did not retain the draft created after the first restore")
	}
	repeatedDraft, err := repeatStore.GetRevision(ctx, targetOnly.ContentID, kind, status.DraftRevision)
	check(err)
	if repeatedDraft.Title != targetOnly.Title || repeatedDraft.Slug != targetOnly.Slug {
		t.Fatal("the second restore changed the draft snapshot")
	}

	startServer := func(dsnFile, dir string) (public, ops string) {
		t.Helper()
		stopped := make(chan error, 1)
		notice := make(listenNotice, 1)
		serveCtx, stop := context.WithCancel(ctx)
		t.Cleanup(func() {
			stop()
			select {
			case err := <-stopped:
				if err != nil {
					t.Errorf("restored server shutdown: %v", err)
				}
			case <-time.After(10 * time.Second):
				t.Error("restored server did not stop")
			}
		})
		go func() {
			args := append([]string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile}, serve(dir)...)
			stopped <- Run(serveCtx, args, notice)
		}()
		select {
		case ready := <-notice:
			if _, err := fmt.Sscanf(ready, "Public HTTP listening on %s\nOperations HTTP listening on %s", &public, &ops); err != nil {
				t.Fatal("could not parse restored server listeners")
			}
		case err := <-stopped:
			stopped <- err
			t.Fatalf("restored server startup: %v", err)
		case <-ctx.Done():
			t.Fatal("restored server did not start")
		}
		return public, ops
	}
	public, ops := startServer(targetFile, assets)
	nextPublic, nextOps := startServer(repeatFile, nextAssets)
	for _, recoveredDSN := range []string{targetDSN, repeatDSN} {
		reopened, err := storage.Open(ctx, engine, recoveredDSN)
		check(err)
		t.Cleanup(func() { _ = reopened.Close() })
		checkEditorialMediaBackup(reopened)
	}
	t.Log("both restarted installations retained the scoped expiry report and immutable media replacement preview")
	client := &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	request := func(address, route string, headers http.Header, want int) (http.Header, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, "GET", "http://"+address+route, nil)
		check(err)
		req.Host, req.Header = origin, headers
		response, err := client.Do(req)
		if err != nil {
			t.Fatal("could not reach restored server")
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		check(err)
		if response.StatusCode != want {
			t.Fatalf("restored server returned %d, want %d", response.StatusCode, want)
		}
		return response.Header, string(body)
	}
	request(ops, "/readyz", nil, 200)
	firstHeaders, body := request(public, path, nil, 200)
	for _, marker := range []string{title, article, themeMarker, `rel="canonical" href="https://` + origin + path + `"`} {
		if !strings.Contains(body, marker) {
			t.Fatalf("restored article missing %q", marker)
		}
	}
	firstTag := firstHeaders.Get("ETag")
	if firstTag == "" {
		t.Fatal("the first restored article has no validator")
	}
	request(nextOps, "/readyz", nil, 200)
	nextHeaders, nextBody := request(nextPublic, path, http.Header{"If-None-Match": {firstTag}}, 200)
	if nextBody != body || nextHeaders.Get("ETag") == "" || nextHeaders.Get("ETag") == firstTag {
		t.Fatal("the second installation did not serve identical bytes with its own validator")
	}
	for _, installation := range []struct{ address, dsnFile string }{{public, targetFile}, {nextPublic, repeatFile}} {
		address := installation.address
		_, disabled := request(address, blockPagePath, nil, http.StatusOK)
		if !strings.Contains(disabled, blockPageText) || strings.Contains(disabled, sourceBlockID.String()) ||
			strings.Contains(disabled, targetPath) || strings.Contains(disabled, targetTitle) {
			t.Fatal("the recovered article did not omit the disabled resource link")
		}
		disabledTag := map[string]string{}
		for _, path := range []string{targetPath, derivedPath} {
			headers, disabled := request(address, path, nil, http.StatusOK)
			if strings.Contains(disabled, "data-reading-time=") || headers.Get("ETag") == "" {
				t.Fatal("the recovered resource exposed a disabled module field or lacked a validator")
			}
			disabledTag[path] = headers.Get("ETag")
		}
		check(cli(installation.dsnFile, "module", "enable", "--module", sampleModule))
		for _, resource := range []struct {
			path    string
			minutes int64
		}{{targetPath, overrideMinutes}, {derivedPath, 1}} {
			headers, enabled := request(address, resource.path, http.Header{"If-None-Match": {disabledTag[resource.path]}}, http.StatusOK)
			if !strings.Contains(enabled, fmt.Sprintf(`data-reading-time="%d"`, resource.minutes)) || headers.Get("ETag") == disabledTag[resource.path] {
				t.Fatalf("reactivated resource at %s did not render its backed-up reading time of %d", resource.path, resource.minutes)
			}
		}
	}
	_, enabled := request(public, blockPagePath, nil, http.StatusOK)
	expectedLink := fmt.Sprintf(`<a id="%s" href="%s">%s</a>`, sourceBlockID, targetPath, targetTitle)
	if !strings.Contains(enabled, expectedLink) {
		t.Fatal("the reactivated module did not render the original block ID, target path and label")
	}
	coverPath := content.FeaturedImagePath(draft.ContentID, cover.ID, content.JPEGRendition)
	for _, address := range []string{public, nextPublic} {
		classic.checkPublic(func(path string) (http.Header, string) {
			return request(address, path, nil, http.StatusOK)
		})
		location, _ := request(address, liveAlias, http.Header{"If-None-Match": {"*"}}, http.StatusTemporaryRedirect)
		if location.Get("Location") != "https://"+origin+path {
			t.Fatal("restored redirect lost the destination canonical")
		}
		request(address, removedAlias, nil, http.StatusNotFound)
		headers, body := request(address, coverPath, nil, http.StatusOK)
		if body != string(renditionBytes) || headers.Get("Content-Type") != "image/jpeg" {
			t.Fatal("restored installation did not serve the backed-up rendition")
		}
		headers, body = request(address, content.InlineImagePath(draft.ContentID, inline.ID, content.JPEGRendition), nil, http.StatusOK)
		if body != string(inlineBytes) || headers.Get("Content-Type") != "image/jpeg" {
			t.Fatal("restored installation did not serve the inline rendition")
		}
	}
	t.Log("both native restores retained the Classic source, superscript and subscript, attachment and xfn.friend link relationships, immutable publication and image description revision 2")
	downloadPath := downloads.PathPrefix + grant.ID.String()
	request(public, downloadPath, nil, 404)
	headers, body := request(public, downloadPath, http.Header{"Authorization": {"Bearer " + bearer}, "Range": {"bytes=0-8"}}, 206)
	if body != media[:9] || !strings.Contains(headers.Get("Cache-Control"), "no-store") {
		t.Fatal("restored protected bytes did not pass normal authorization")
	}

	editable, err := restoredStore.NavigationMenu(ctx, site, "en", menuKey)
	check(err)
	if editable.Version != 1 || len(editable.Entries) != 1 || editable.Entries[0].Label != menuLabel ||
		editable.Entries[0].TermID == nil || *editable.Entries[0].TermID != category.ID || editable.Entries[0].URL != "" {
		t.Fatal("native recovery changed the editable term selection or its label")
	}
	checkNavigation := func(db *storage.Store, want string) {
		t.Helper()
		links, err := db.PublicNavigation(ctx, site, host, "en", menuKey)
		check(err)
		if len(links) != 1 || links[0].Label != menuLabel || links[0].URL != want {
			t.Fatalf("term-linked navigation lost its fixed label or current URL: %+v", links)
		}
	}
	oldURL := content.TaxonomyArchivePath("en", category.Kind, category.Slug)
	firstURL := content.TaxonomyArchivePath("en", category.Kind, firstCategorySlug)
	ukURL := content.TaxonomyArchivePath("uk", ukCategory.Kind, ukCategory.Slug)
	// A recovered term has one identity across two language editions. Each
	// public archive must link back to the other's live canonical address.
	checkEditions := func(enURL string) {
		t.Helper()
		for _, path := range []string{enURL, ukURL} {
			_, html := request(public, path, nil, 200)
			if !strings.Contains(html, `data-theme="bundle-taxonomy"`) || !strings.Contains(html, ukCategory.Label) {
				t.Fatalf("restored custom theme omitted the translated archive on %s", path)
			}
			for locale, want := range map[string]string{"en": enURL, "uk": ukURL} {
				if !strings.Contains(html, `hreflang="`+locale+`" href="https://`+origin+want+`"`) {
					t.Fatalf("recovered %s archive %s missing on %s", locale, want, path)
				}
			}
		}
	}
	recovered, err := restoredStore.ListTaxonomyTranslations(ctx, site, category.ID, "", 10)
	check(err)
	if len(recovered) != 2 || recovered[0] != category || recovered[1] != ukCategory {
		t.Fatalf("native backup changed translated term identity or localization: %+v", recovered)
	}
	checkEditions(oldURL)
	checkArchiveRedirect := func(from, to string) {
		t.Helper()
		headers, _ := request(public, from, nil, 308)
		if got := headers.Get("Location"); got != "https://"+origin+to {
			t.Fatalf("restored alias %s resolved to %q, want %s", from, got, to)
		}
	}
	checkArchiveRedirect(firstURL, oldURL)
	checkNavigation(restoredStore, oldURL)
	selectedMenu := func(context.Context, storage.PublicRenderGate) (string, error) { return menuKey, nil }
	beforeRename, _, err := restoredStore.ReadArticleRender(ctx, site, host, path, false, selectedMenu)
	check(err)
	categoryInput.TermID, categoryInput.Label, categoryInput.Slug = category.ID, "Renamed field notes", "restored-field-notes-renamed"
	renamed, err := restoredStore.RegisterTaxonomyTerm(ctx, categoryInput)
	check(err)
	afterRename, _, err := restoredStore.ReadArticleRender(ctx, site, host, path, false, selectedMenu)
	check(err)
	if afterRename.NavigationGeneration != beforeRename.NavigationGeneration+1 {
		t.Fatal("renaming the restored term did not invalidate the restored menu")
	}
	newURL := content.TaxonomyArchivePath("en", renamed.Kind, renamed.Slug)
	checkEditions(newURL)
	checkNavigation(restoredStore, newURL)
	checkArchiveRedirect(firstURL, newURL)
	checkArchiveRedirect(oldURL, newURL)
	check(restoredStore.ReleaseTaxonomyAlias(ctx, site, renamed.ID, "en", firstCategorySlug))
	request(public, firstURL, nil, 404)
	sourceStore, err := storage.Open(ctx, engine, sourceDSN)
	check(err)
	t.Cleanup(func() { _ = sourceStore.Close() })
	checkNavigation(sourceStore, oldURL)
	sourceTerm, _, err := sourceStore.PublicTaxonomy(ctx, storage.ArchiveQuery{
		SiteID: site, HostID: host, Locale: "en", Limit: 1,
	}, category.Kind, firstCategorySlug)
	check(err)
	if sourceTerm.ID != category.ID || sourceTerm.Slug != category.Slug {
		t.Fatal("restored edits affected the source archive alias")
	}
	// Verify the operator-facing baseline command against the restored handlers
	// and real file grant, including the anonymous view of the same download.
	expectations := []urlExpectation{
		{ID: "legacy-guide", Path: liveAlias, Status: 307, RedirectTo: path, Locale: "en", FinalStatus: 200},
		{ID: "removed-guide", Path: removedAlias, Status: 404},
		{ID: "private-anonymous", Path: downloadPath, Status: 404},
		{ID: "private-authorized", Path: downloadPath, WithGrant: true, Status: 200},
	}
	rawExpectations, err := json.Marshal(expectations)
	check(err)
	check(cli(targetFile, "verify-urls", "--site-id", site.String(), "--host-id", host.String(), "--public-origin", feedOrigin,
		"--themes-dir", filepath.Join(assets, "themes"), "--private-files-dir", filepath.Join(assets, "private"),
		"--baseline", credentials("url-baseline.json", string(rawExpectations)), "--download-token-file", credentials("test-grant.token", bearer)))
}

// The scale suite seeds and measures the data with its storage binary before
// invoking this CLI fixture. The existing restored-data checks run afterward.
func TestScaleBackupCLI(t *testing.T) {
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || os.Getenv("PRESSPROUT_SCALE_ITEMS") == "" {
		t.Skip("scale backup requires the disposable scale fixture")
	}
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	sourceDSN, targetDSN := os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_BACKUP_DSN")
	sourceName := os.Getenv("PRESSPROUT_TEST_DATABASE")
	if _, err := uuid.Parse(strings.TrimPrefix(sourceName, "ps_")); err != nil || !strings.HasPrefix(sourceName, "ps_") {
		t.Fatal("expected the scale suite's reserved source database")
	}
	checkBackupTestDSN(t, engine, sourceDSN, sourceName)
	checkBackupTestDSN(t, engine, targetDSN, "pressprout_restore")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Minute)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	driver := "mysql"
	if engine == storage.PostgreSQL {
		driver = "pgx"
	}
	db, err := sql.Open(driver, sourceDSN)
	check(err)
	defer db.Close()
	var site uuid.UUID
	check(db.QueryRowContext(ctx, "SELECT DISTINCT site_id FROM content_types WHERE namespace='scale'").Scan(&site))
	root := t.TempDir()
	sourceFile, targetFile := filepath.Join(root, "source.dsn"), filepath.Join(root, "target.dsn")
	check(os.WriteFile(sourceFile, []byte(sourceDSN), 0600))
	check(os.WriteFile(targetFile, []byte(targetDSN), 0600))
	bundle, assets := filepath.Join(root, "bundle"), filepath.Join(root, "restored")
	privateDir, themesDir := filepath.Join(root, "private"), filepath.Join(root, "themes")
	check(os.Mkdir(privateDir, 0700))
	store, err := storage.Open(ctx, engine, sourceDSN)
	check(err)
	defer store.Close()
	// Populate the old host table before running the public upgrade command.
	// This exercises the copy and subsequent backup at installation size.
	projectionRows := seedLegacyScaleProjections(t, ctx, db)
	startUpgrade := time.Now()
	check(Run(ctx, []string{"pressprout", "--engine", string(engine), "--dsn-file", sourceFile, "migrate"}, io.Discard))
	upgradeTime := time.Since(startUpgrade)
	verifyScaleModuleCopy(t, ctx, db, projectionRows)
	file, err := downloads.Import(ctx, privateDir, store, site, uuid.Nil, "scale.txt", "", strings.NewReader("Scale backup fixture"))
	check(err)
	repo, err := themes.Open(themesDir)
	check(err)
	themeSource := filepath.Join(root, "theme-source")
	check(os.MkdirAll(filepath.Join(themeSource, "templates"), 0700))
	check(os.WriteFile(filepath.Join(themeSource, "theme.json"), []byte(`{"id":"scale.fixture","version":"1.0.0","theme_api":"1.0.0"}`), 0600))
	check(os.WriteFile(filepath.Join(themeSource, "templates", "single.html"), []byte(`{{.Content.Title}}`), 0600))
	release, err := repo.Install(themeSource)
	check(err)
	_, err = store.SetTheme(ctx, site, 0, &release.Reference)
	check(err)

	run := func(dsnFile string, args ...string) time.Duration {
		t.Helper()
		start := time.Now()
		check(Run(ctx, append([]string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile}, args...), io.Discard))
		return time.Since(start)
	}
	backupTime := run(sourceFile, "backup", "--site-id", site.String(), "--output", bundle,
		"--private-files-dir", privateDir, "--themes-dir", themesDir)
	var bundleBytes int64
	check(filepath.Walk(bundle, func(_ string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			bundleBytes += info.Size()
		}
		return err
	}))
	restoreTime := run(targetFile, "restore", "--input", bundle, "--assets-dir", assets)
	finishTime := run(targetFile, "restore", "finish", "--site-id", site.String(), "--assets-dir", assets)
	run(targetFile, "check")
	restoredDB, err := sql.Open(driver, targetDSN)
	check(err)
	defer restoredDB.Close()
	verifyScaleModuleCopy(t, ctx, restoredDB, projectionRows)
	check(downloads.VerifyBlob(ctx, filepath.Join(assets, "private"), file))
	restoredRepo, err := themes.Open(filepath.Join(assets, "themes"))
	check(err)
	check(checkThemeRelease(restoredRepo, release.Reference))
	t.Logf("scale_cli_backup_including_dump=%s restore_including_verification=%s finish_verification=%s bundle_bytes=%d",
		backupTime, restoreTime, finishTime, bundleBytes)
	t.Logf("legacy_module_rows=%d operator_migrate=%s restored_owned_rows=%d", projectionRows, upgradeTime, projectionRows)
}

func assertPublicExcerptSearch(t *testing.T, html, canonical, locale, word string, found bool) {
	t.Helper()
	empty := "No articles match your search."
	if locale == "uk" {
		empty = "За вашим запитом статей не знайдено."
	}
	hasResult := strings.Contains(html, `href="`+canonical+`"`)
	if hasResult != found || strings.Contains(html, empty) == found {
		t.Fatalf("public %s search for %q did not return the expected result for %s", locale, word, canonical)
	}
}
