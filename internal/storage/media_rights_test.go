package storage

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestMediaRightsContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site, otherSite := uuid.New(), uuid.New()
	admin, err := store.CreateSiteUser(ctx, site, "rights-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(err)
	editor, err := store.CreateSiteUser(ctx, site, "rights-editor", "fixture-verifier", UserGrant{Role: contentWriterRole(t, ctx, store, site)}, false)
	check(err)
	original := registerEditorialTestMedia(t, ctx, store, site, uuid.Nil, "Original file", "image/png")
	replacement := registerEditorialTestMedia(t, ctx, store, site, original.FileID, "Replacement file", "image/png")
	foreign := registerEditorialTestMedia(t, ctx, store, otherSite, uuid.Nil, "Foreign file", "image/png")
	pkg, err := store.CreateDownloadPackage(ctx, DownloadPackageInput{
		SiteID: site, Versions: []uuid.UUID{original.ID}, Label: "Private receipt",
	})
	check(err)
	tokenDigest := strings.Repeat("b", 64)
	grant, err := store.IssueDownloadGrant(ctx, site, pkg, original.ID, strings.Repeat("a", 64), tokenDigest, time.Hour)
	check(err)

	expiry := time.Date(2031, 8, 2, 12, 0, 0, 123456000, time.UTC)
	before := expiry.Add(-time.Hour)
	after := expiry.Add(time.Hour)
	terms := MediaRightsTerms{Creator: "Creator", Credit: "Original credit", License: "Editorial license", Source: "https://fixture.invalid/license",
		UseScope: "Article photography", ValidFrom: &before, ExpiresAt: &expiry}
	input := SaveMediaRightsInput{SiteID: site, VersionID: original.ID, ActorID: admin, Territory: "UA", MediaRightsTerms: terms}
	empty, err := store.MediaVersionRights(ctx, site, original.ID, "UA")
	check(err)
	if empty.Revision != 0 || empty.Name != original.Name || empty.FileID != original.FileID {
		t.Fatalf("unexpected new rights profile: %+v", empty)
	}
	unauthorized := input
	unauthorized.ActorID = editor
	if _, err := store.SaveMediaVersionRights(ctx, unauthorized); !errors.Is(err, ErrMediaRightsForbidden) {
		t.Fatalf("ordinary editor modified private media rights: %v", err)
	}
	foreignInput := input
	foreignInput.VersionID = foreign.ID
	if _, err := store.SaveMediaVersionRights(ctx, foreignInput); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign site version was accessible: %v", err)
	}
	badTimes := input
	badTimes.ExpiresAt = &before
	if _, err := store.SaveMediaVersionRights(ctx, badTimes); !errors.Is(err, ErrMediaRightsInterval) {
		t.Fatalf("empty validity interval accepted: %v", err)
	}
	initial, err := store.SaveMediaVersionRights(ctx, input)
	check(err)
	if initial.Revision != 1 || initial.ChangedBy != admin || initial.ExpiresAt == nil || !initial.ExpiresAt.Equal(expiry) {
		t.Fatalf("unexpected initial rights: %+v", initial)
	}
	global := input
	global.Territory = "GLOBAL"
	_, err = store.SaveMediaVersionRights(ctx, global)
	check(err)
	another := input
	another.VersionID, another.ExpiresAt = replacement.ID, &after
	_, err = store.SaveMediaVersionRights(ctx, another)
	check(err)

	report := MediaRightsRange{SiteID: site, From: expiry, To: after, Limit: 1}
	first, err := store.ExpiringMediaRights(ctx, report)
	check(err)
	if len(first) != 1 || first[0].Territory != "GLOBAL" || first[0].VersionID != original.ID {
		t.Fatalf("incorrect lower boundary or territory order: %+v", first)
	}
	report.After = &MediaRightsCursor{ExpiresAt: *first[0].ExpiresAt, VersionID: first[0].VersionID, Territory: first[0].Territory}
	next, err := store.ExpiringMediaRights(ctx, report)
	check(err)
	if len(next) != 1 || next[0].Territory != "UA" {
		t.Fatalf("cursor skipped a term with the same expiry: %+v", next)
	}
	report.After.Territory = "UA"
	emptyPage, err := store.ExpiringMediaRights(ctx, report)
	check(err)
	if len(emptyPage) != 0 {
		t.Fatalf("end of exclusive interval returned rights: %+v", emptyPage)
	}

	input.ExpectedRevision = 1
	input.ExpiresAt = &after
	var writes sync.WaitGroup
	results := make(chan error, 2)
	for _, credit := range []string{"First edit", "Second edit"} {
		writes.Go(func() {
			attempt := input
			attempt.Credit = credit
			_, err := store.SaveMediaVersionRights(ctx, attempt)
			results <- err
		})
	}
	writes.Wait()
	close(results)
	var saved, stale int
	for err := range results {
		switch {
		case err == nil:
			saved++
		case errors.Is(err, ErrConflict):
			stale++
		default:
			t.Fatal(err)
		}
	}
	if saved != 1 || stale != 1 {
		t.Fatalf("rights edit race committed %d writes and returned %d stale results", saved, stale)
	}
	history, err := store.MediaRightsHistory(ctx, site, original.ID, "UA", 0, 10)
	check(err)
	if len(history) != 2 || history[0].Revision != 2 || history[1].Credit != terms.Credit || !history[1].ExpiresAt.Equal(expiry) {
		t.Fatalf("rights revisions did not preserve the original: %+v", history)
	}
	report.After, report.Territory = nil, "UA"
	expiring, err := store.ExpiringMediaRights(ctx, report)
	check(err)
	if len(expiring) != 0 {
		t.Fatalf("expiration report included historical terms: %+v", expiring)
	}
	versions, err := store.MediaVersions(ctx, site, original.FileID, uuid.Nil, 10)
	check(err)
	if len(versions) != 2 || versions[1].PrivateFileVersion != original {
		t.Fatalf("rights changed the immutable original asset: %+v", versions)
	}
	asset, err := store.AuthorizeDownload(ctx, site, grant.ID, tokenDigest, "HEAD", false)
	check(err)
	if asset.PrivateFileVersion != original {
		t.Fatalf("rights changed the authorized private download: %+v", asset)
	}
}

func TestEditorialMediaExpiryContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site, foreignSite, typeID, host := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	actor, err := store.CreateSiteUser(ctx, site, "editorial-rights-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	check(err)
	check(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typeID, Namespace: "test", Key: "story", Label: "Story"}))
	check(store.EnableReusableSections(ctx, site))
	now := time.Date(2031, 8, 2, 12, 0, 0, 123456000, time.UTC)
	store.now = func() time.Time { return now }
	save := func(version uuid.UUID, territory string, expiryOffset time.Duration) {
		t.Helper()
		expires := now.Add(expiryOffset)
		_, err := store.SaveMediaVersionRights(ctx, SaveMediaRightsInput{
			SiteID: site, VersionID: version, ActorID: actor, Territory: territory,
			MediaRightsTerms: MediaRightsTerms{Creator: "Private creator", License: "Private license", ExpiresAt: &expires},
		})
		check(err)
	}
	image := func(name string, expiryOffset time.Duration) uuid.UUID {
		t.Helper()
		version := registerEditorialTestMedia(t, ctx, store, site, uuid.Nil, name, "image/png")
		check(store.SetMediaEditorial(ctx, site, version.ID, true))
		save(version.ID, "GLOBAL", expiryOffset)
		return version.ID
	}
	imageBody := func(version uuid.UUID) []byte {
		return fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[{"id":%q,"type":"core.image","version":1,"attrs":{"version_id":%q,"alt":"Trail","caption":""}}]}`, uuid.New(), version)
	}
	create := func(draftType uuid.UUID, locale, title string, body []byte, featured *uuid.UUID) Snapshot {
		t.Helper()
		snap, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: draftType, OwnerID: actor, EditorID: actor,
			Locale: locale, Title: title, Body: body, FeaturedImageVersionID: featured})
		check(err)
		return snap
	}
	retracted := image("Retracted", time.Minute)
	create(typeID, "en", "Retracted article", imageBody(retracted), nil)
	check(store.SetMediaEditorial(ctx, site, retracted, false))
	unused := image("Unused", 2*time.Minute)
	uk := create(typeID, "uk", "Ukrainian article", imageBody(unused), nil)
	trashed := image("Trashed", 3*time.Minute)
	trash := create(typeID, "en", "Trashed article", imageBody(trashed), nil)
	_, err = store.Trash(ctx, PublicationChange{SiteID: site, ContentID: trash.ContentID, ActorID: actor, ExpectedVersion: trash.Version})
	check(err)
	visible := image("Visible", 4*time.Minute)
	save(visible, "UA", 4*time.Minute)
	source := create(typeID, "en", "Visible article", imageBody(visible), &visible)
	transitive := image("Pinned section", 5*time.Minute)
	section := create(SectionTypeID(site), "en", "Section with image", imageBody(transitive), nil)
	pin := fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[{"id":%q,"type":"core.section","version":1,"attrs":{"section_id":%q,"revision":%d}}]}`, uuid.New(), section.ContentID, section.Revision)
	parent := create(typeID, "en", "Article with section", pin, nil)
	image("Unreferenced", 6*time.Minute)

	report := MediaRightsRange{SiteID: site, From: now, To: now.Add(time.Hour), Limit: 1}
	read := func(scope EditorialScope, stage string, count int) []EditorialMediaExpiry {
		t.Helper()
		rows, err := store.ExpiringEditorialMediaRights(ctx, report, scope, stage)
		if err != nil || len(rows) != count {
			t.Fatalf("expiry for %+v at %s returned %+v, want %d rows: %v", scope, stage, rows, count, err)
		}
		return rows
	}
	expect := func(row EditorialMediaExpiry, id uuid.UUID, territory, name string, expiry time.Time) {
		t.Helper()
		if row.VersionID != id || row.Territory != territory || row.Name != name || row.ExpiresAt != expiry {
			t.Fatalf("unexpected expiry row: %+v", row)
		}
	}
	scope := EditorialScope{SiteID: site, TypeKey: "story", Reach: LocaleReach("en")}
	first := read(scope, "draft", 1)[0]
	expect(first, visible, "GLOBAL", "Visible", now.Add(4*time.Minute))
	report.After = &MediaRightsCursor{ExpiresAt: first.ExpiresAt, VersionID: first.VersionID, Territory: first.Territory}
	next := read(scope, "draft", 1)[0]
	expect(next, visible, "UA", "Visible", first.ExpiresAt)
	report.After.Territory = next.Territory
	last := read(scope, "draft", 1)[0]
	expect(last, transitive, "GLOBAL", "Pinned section", now.Add(5*time.Minute))
	report.After = &MediaRightsCursor{ExpiresAt: last.ExpiresAt, VersionID: last.VersionID, Territory: last.Territory}
	read(scope, "draft", 0)
	report.After = nil
	objectScope := EditorialScope{SiteID: site, ContentID: source.ContentID, Reach: LocaleReach("en"), TypeKey: "story"}
	expect(read(objectScope, "draft", 1)[0], visible, "GLOBAL", "Visible", first.ExpiresAt)
	report.After = &MediaRightsCursor{ExpiresAt: first.ExpiresAt, VersionID: first.VersionID, Territory: first.Territory}
	expect(read(objectScope, "draft", 1)[0], visible, "UA", "Visible", first.ExpiresAt)
	report.After.Territory = "UA"
	read(objectScope, "draft", 0)
	report.After, report.Limit = nil, 10
	read(EditorialScope{SiteID: site, Reach: EverythingReach(), ContentID: parent.ContentID}, "draft", 0)
	read(EditorialScope{SiteID: site, Reach: EverythingReach(), ContentID: source.ContentID}, "draft", 2)
	read(EditorialScope{SiteID: site, ContentID: source.ContentID, Reach: LocaleReach("uk")}, "draft", 0)
	expect(read(EditorialScope{SiteID: site, Reach: EverythingReach(), ContentID: uk.ContentID}, "draft", 1)[0], unused, "GLOBAL", "Unused", now.Add(2*time.Minute))
	if _, err := store.ExpiringEditorialMediaRights(ctx, report, EditorialScope{SiteID: foreignSite, Reach: EverythingReach()}, "draft"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("mismatched site scope returned %v", err)
	}

	scope.ContentID = source.ContentID
	publish := PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: source.ContentID,
		ActorID: actor, ExpectedVersion: source.Version}, HostID: host, Revision: source.Revision, Path: "/en/rights", Visibility: "public"}
	_, err = store.Publish(ctx, publish)
	check(err)
	publish.ExpectedVersion++
	scheduled, err := store.SchedulePublication(ctx, ScheduleInput{PublishInput: publish, DueAt: now.Add(time.Hour), Timezone: "UTC"})
	check(err)
	emptyID := uuid.Nil
	_, err = store.SaveDraft(ctx, SaveDraftInput{ContentID: source.ContentID, TypeID: typeID, EditorID: actor,
		ExpectedVersion: publish.ExpectedVersion, Title: "Current revision", Body: []byte(`[]`), FeaturedImageVersionID: &emptyID})
	check(err)
	read(scope, "draft", 0)
	read(scope, "public", 2)
	read(scope, "scheduled", 2)
	_, err = store.CancelSchedule(ctx, site, source.ContentID, actor, scheduled.Generation)
	check(err)
	read(scope, "scheduled", 0)
	// A publication without its canonical route is outside the public stage.
	_, err = store.db.ExecContext(ctx, store.bind(`DELETE FROM routes WHERE site_id=? AND host_id=? AND content_id=? AND kind='canonical'`),
		store.id(site), store.id(host), store.id(source.ContentID))
	check(err)
	read(scope, "public", 0)

	check(store.RestartReferenceUsageRebuild(ctx, site))
	if rows, err := store.ExpiringEditorialMediaRights(ctx, report, scope, "public"); rows != nil || !errors.Is(err, ErrReferenceUsageRebuilding) {
		t.Fatalf("pending rebuild returned %+v, %v", rows, err)
	}
	operator, err := store.ExpiringMediaRights(ctx, report)
	check(err)
	if len(operator) != 7 {
		t.Fatalf("operator expiry was affected by editorial scope or the rebuild: %+v", operator)
	}
	report.SiteID = foreignSite
	read(EditorialScope{SiteID: foreignSite, Reach: EverythingReach()}, "draft", 0)
}
