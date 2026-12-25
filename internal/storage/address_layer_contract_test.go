package storage

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

// TestUnifiedAddressLayerContract verifies migration 000393 (up + down guard),
// Q9 default trailing-slash persistence, language address codes + former codes,
// W2 reserved first segments, W4 non-Latin page tree/navigation/reference links,
// and W7 archive path collision scoping to configured host locales on all 3 engines.
func TestUnifiedAddressLayerContract(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	// 1. Default ReadPermalinkBases returns TrailingSlash=true (Q9).
	bases, err := store.ReadPermalinkBases(ctx, contractSite)
	must(err)
	if !bases.UseTrailingSlash() || bases.TrailingSlash == nil || !*bases.TrailingSlash {
		t.Fatalf("default ReadPermalinkBases TrailingSlash = %v, want true", bases.TrailingSlash)
	}
	beforeGen := bases.Version

	// 2. Language address codes + former codes round-trip in reading_settings.
	rs := ReadingSettings{
		DefaultLocale: "en",
		PostsPerPage:  20,
		FeedItems:     20,
		FeedContent:   FeedContentLinks,
		Locales: []HomepageLocale{
			{Locale: "en"},
			{Locale: "zh-Hant-TW", AddressCode: "zh"},
			{Locale: "uk"},
		},
	}
	rs, err = store.SetReadingSettings(ctx, contractSite, contractHost, 0, rs)
	must(err)
	// Change zh -> tw (records zh as former), then back to zh (records tw as former).
	rs.Locales[1].AddressCode = "tw"
	rs, err = store.SetReadingSettings(ctx, contractSite, contractHost, rs.Version, rs)
	must(err)
	if !slices.Equal(rs.Locales[1].FormerAddressCodes, []string{"zh"}) {
		t.Fatalf("FormerAddressCodes after change = %v, want [zh]", rs.Locales[1].FormerAddressCodes)
	}
	rs.Locales[1].AddressCode = "zh"
	rs, err = store.SetReadingSettings(ctx, contractSite, contractHost, rs.Version, rs)
	must(err)
	if !slices.Equal(rs.Locales[1].FormerAddressCodes, []string{"tw"}) {
		t.Fatalf("FormerAddressCodes after revert = %v, want [tw]", rs.Locales[1].FormerAddressCodes)
	}

	policy, err := store.AddressPolicy(ctx, contractSite, contractHost)
	must(err)
	if !policy.TrailingSlash {
		t.Fatal("AddressPolicy.TrailingSlash = false, want true")
	}
	if got, ok := policy.PublicPath("/zh-Hant-TW/guide"); !ok || got != "/zh/guide/" {
		t.Fatalf("AddressPolicy.PublicPath = (%q, %v), want (/zh/guide/, true)", got, ok)
	}

	// 3. Provision a type with an article-reference field and archive slug "blog".
	refFieldID := uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{
		SiteID: contractSite, TypeID: contractType, Namespace: "core", Key: "post", Label: "Post",
		Fields: []FieldDefinition{{
			ID: refFieldID, Key: "related", Kind: "reference",
			ReferenceEditor: "article", ReferenceList: true, Public: true,
		}},
	}))
	_, err = store.SaveTypeSettings(ctx, contractSite, contractType, 0, TypeSettings{ArchiveSlug: "blog"})
	must(err)

	// 4. W2: Reserved platform first segments cannot be published.
	actor, err := store.CreateSiteUser(ctx, contractSite, "addr-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	probeDraft, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: contractSite, TypeID: contractType, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Probe", Body: []byte("[]"),
	})
	must(err)
	for _, badPath := range []string{"/mcp/tool", "/oauth/callback", "/hooks/inbound", "/comments/list", "/feed/latest"} {
		_, err := store.Publish(ctx, PublishInput{
			PublicationChange: PublicationChange{SiteID: contractSite, ContentID: probeDraft.ContentID, ActorID: actor, ExpectedVersion: probeDraft.Version},
			HostID: contractHost, Revision: probeDraft.Revision, Visibility: "public", Path: badPath,
		})
		if !errors.Is(err, ErrReservedPath) {
			t.Fatalf("W2 Publish(%q) err = %v, want ErrReservedPath", badPath, err)
		}
	}

	// 5. W7: /products/blog does NOT collide with archive slug "blog" (only configured non-default
	// locales like /uk/blog and default /blog collide).
	productsBlog, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: contractSite, TypeID: contractType, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Products Blog", Body: []byte("[]"),
	})
	must(err)
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: productsBlog.ContentID, ActorID: actor, ExpectedVersion: productsBlog.Version},
		HostID: contractHost, Revision: productsBlog.Revision, Visibility: "public", Path: "/products/blog",
	})
	must(err)
	// Confirm real archive paths /blog and /uk/blog ARE still claimed.
	ukCollide, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: contractSite, TypeID: contractType, OwnerID: actor, EditorID: actor,
		Locale: "uk", Title: "UK Blog Collide", Body: []byte("[]"),
	})
	must(err)
	if _, err := store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: ukCollide.ContentID, ActorID: actor, ExpectedVersion: ukCollide.Version},
		HostID: contractHost, Revision: ukCollide.Revision, Visibility: "public", Path: "/uk/blog",
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("W7 Publish(/uk/blog) err = %v, want ErrConflict", err)
	}

	// 6. W4: Non-Latin page tree, navigation, and article-reference links survive with trailing slash.
	parent, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: contractSite, TypeID: contractType, OwnerID: actor, EditorID: actor,
		Locale: "uk", Title: "Батьківська", Body: []byte("[]"),
	})
	must(err)
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: parent.ContentID, ActorID: actor, ExpectedVersion: parent.Version},
		HostID: contractHost, Revision: parent.Revision, Visibility: "public", Path: "/uk/батьківська",
	})
	must(err)
	child, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: contractSite, TypeID: contractType, OwnerID: actor, EditorID: actor,
		Locale: "uk", Title: "Дочірня", Body: []byte("[]"),
		Values: []FieldValue{{
			ID: uuid.New(), FieldID: refFieldID, State: "scalar", Kind: "reference",
			Ordinal: 0, Reference: &parent.ContentID,
		}},
	})
	must(err)
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: child.ContentID, ActorID: actor, ExpectedVersion: child.Version},
		HostID: contractHost, Revision: child.Revision, Visibility: "public", Path: "/uk/батьківська/дочірня",
	})
	must(err)
	treeStart, err := store.PageTreeVersion(ctx, contractSite)
	must(err)
	treeVer, err := store.PlacePageTreeNode(ctx, contractSite, parent.TranslationGroupID, uuid.Nil, 0, treeStart)
	must(err)
	_, err = store.PlacePageTreeNode(ctx, contractSite, child.TranslationGroupID, parent.TranslationGroupID, 0, treeVer)
	must(err)

	_, page, err := store.ReadPublicRender(ctx, contractSite, contractHost, "/uk/батьківська/дочірня")
	must(err)
	if page.PageTree == nil || len(page.PageTree.Ancestors) != 1 || page.PageTree.Ancestors[0].URL != "/uk/батьківська/" {
		t.Fatalf("W4 page tree ancestor = %+v, want decoded /uk/батьківська/", page.PageTree)
	}
	related, ok := page.Fields["related"].Value.([]content.ArticleLink)
	if !ok || len(related) != 1 || !strings.HasSuffix(related[0].URL, "/") || !strings.Contains(related[0].URL, "%D0%B1%D0%B0") {
		t.Fatalf("W4 article-reference link = %+v, want escaped non-Latin link with trailing slash", related)
	}

	// 7. SavePermalinkBases toggles trailing_slash=false and advances version.
	off := false
	savedOff, err := store.SavePermalinkBases(ctx, contractSite, beforeGen, PermalinkBases{TrailingSlash: &off})
	must(err)
	if savedOff.UseTrailingSlash() || savedOff.Version <= beforeGen {
		t.Fatalf("savedOff = %+v", savedOff)
	}
	on := true
	savedOn, err := store.SavePermalinkBases(ctx, contractSite, savedOff.Version, PermalinkBases{TrailingSlash: &on})
	must(err)
	if !savedOn.UseTrailingSlash() {
		t.Fatalf("savedOn = %+v", savedOn)
	}

	// 8. Migration 000393 down guard: refuses when trailing_slash=TRUE or when address_code is set,
	// succeeds once both are cleared, and re-applies cleanly.
	source, err := newCoreMigrationSource(engine)
	must(err)
	run393 := func(read func(uint) (io.ReadCloser, string, error)) error {
		r, _, err := read(393)
		if err != nil {
			return err
		}
		body, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			return err
		}
		if engine != PostgreSQL && strings.HasPrefix(string(body), "-- require") {
			return (mysqlMigrationDriver{db: store.db, ctx: ctx}).Run(strings.NewReader(string(body)))
		}
		_, err = store.db.ExecContext(ctx, string(body))
		return err
	}
	// Blocked by BOTH trailing_slash=TRUE and address_code="zh".
	if err := run393(source.ReadDown); err == nil {
		t.Fatal("000393 down succeeded while trailing_slash=TRUE and address_code set")
	}
	// Turn trailing_slash OFF, still blocked by address_code="zh".
	savedOff2, err := store.SavePermalinkBases(ctx, contractSite, savedOn.Version, PermalinkBases{TrailingSlash: &off})
	must(err)
	if err := run393(source.ReadDown); err == nil {
		t.Fatal("000393 down succeeded while reading_settings still has address_code")
	}
	// Clear address_code and former_address_codes -> downgrade succeeds!
	rs.Locales[1].AddressCode = ""
	rs.Locales[1].FormerAddressCodes = nil
	_, err = store.SetReadingSettings(ctx, contractSite, contractHost, rs.Version, rs)
	must(err)
	// Also clear trailing_slash row check if SavePermalinkBases left trailing_slash=false.
	_ = savedOff2
	if err := run393(source.ReadDown); err != nil {
		t.Fatalf("000393 down after clearing trailing_slash and address_code: %v", err)
	}
	if err := run393(source.ReadUp); err != nil {
		t.Fatalf("000393 re-apply after down: %v", err)
	}
}
