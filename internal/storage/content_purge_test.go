package storage

import (
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestContentPurgeContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	now := time.Now().UTC().Truncate(time.Microsecond)
	store.now = func() time.Time { return now }
	actor, err := store.CreateSiteUser(ctx, contractSite, "purge-operator", "purge-fixture", UserGrant{Role: "admin"}, true)
	if err != nil {
		t.Fatal(err)
	}
	field := uuid.New()
	if err = store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "purge",
		Label: "Purge fixture", Fields: []FieldDefinition{{ID: field, Key: "tagline", Kind: "text", Filterable: true}}}); err != nil {
		t.Fatal(err)
	}
	term, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: contractSite, Kind: "category", Locale: "en", Label: "Purged topic", Slug: "purged-topic"})
	if err != nil {
		t.Fatal(err)
	}
	text := "purged value"
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, Locale: "en", OwnerID: actor, EditorID: actor,
		Title: "Secret purged title", Slug: "purged", Body: []byte(`[]`), TermIDs: []uuid.UUID{term.ID},
		Values: []FieldValue{{ID: uuid.New(), FieldID: field, Kind: "text", State: "scalar", Text: &text}}})
	if err != nil {
		t.Fatal(err)
	}
	change := func(version int64) PublicationChange {
		return PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: version}
	}
	publication := PublishInput{PublicationChange: change(1), HostID: contractHost, Revision: draft.Revision, Path: "/en/purged-before", Visibility: "public"}
	if _, err = store.Publish(ctx, publication); err != nil {
		t.Fatal(err)
	}
	publication.Path, publication.ExpectedVersion = "/en/purged", 2
	if _, err = store.Publish(ctx, publication); err != nil {
		t.Fatal(err)
	}
	// A translation shares the group; it must survive the purge.
	translation, err := store.CreateTranslationDraft(ctx, TranslationDraftInput{SiteID: contractSite, SourceContentID: draft.ContentID,
		OwnerID: actor, EditorID: actor, SourceRevision: draft.Revision, ExpectedSourceVersion: 3, Locale: "uk", Title: "Переклад",
		Slug: "pereklad", Body: []byte(`[]`), Values: []FieldValue{{ID: uuid.New(), FieldID: field, Kind: "text", State: "scalar", Text: &text}}})
	if err != nil {
		t.Fatal(err)
	}
	// A menu links to the article; its child moves up when the link goes.
	other, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, Locale: "en", OwnerID: actor, EditorID: actor,
		Title: "Kept article", Slug: "kept", Body: []byte(`[]`)})
	if err != nil {
		t.Fatal(err)
	}
	purgedID, keptID := draft.ContentID, other.ContentID
	menu, err := store.SaveNavigationMenu(ctx, contractSite, actor, "en", "main", 0, []NavigationEntry{
		{Label: "Purged", ContentID: &purgedID, Children: []NavigationEntry{{Label: "Kept child", ContentID: &keptID}}},
		{Label: "Elsewhere", URL: "https://example.com/"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// A download package pinned to the article is revoked and unpinned.
	file, err := store.RegisterPrivateFileVersion(ctx, contractSite, PrivateFileVersion{Checksum: strings.Repeat("a", 64), Size: 3,
		ContentType: "text/plain", Name: "purge.txt"})
	if err != nil {
		t.Fatal(err)
	}
	pack, err := store.CreateDownloadPackage(ctx, DownloadPackageInput{SiteID: contractSite, ContentID: purgedID, Versions: []uuid.UUID{file.ID},
		Label: "Pinned"})
	if err != nil {
		t.Fatal(err)
	}

	if err := store.SetPublicDownload(ctx, contractSite, pack, file.ID, 1); err != nil {
		t.Fatal(err)
	}
	purge := PurgeContentInput{SiteID: contractSite, ContentID: purgedID, ActorID: actor, ExpectedVersion: 3}
	if _, err := store.PurgeTrashedContent(ctx, purge); !errors.Is(err, ErrContentNotTrashed) {
		t.Fatalf("purging a live article returned %v", err)
	}
	if _, err := store.Trash(ctx, change(3)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PurgeTrashedContent(ctx, purge); !errors.Is(err, ErrConflict) {
		t.Fatalf("purging with a stale version returned %v", err)
	}
	// A worker holding a lease on the withdrawal event blocks the purge.
	claim, err := store.ClaimPublicationOutboxDelivery(ctx, contractSite, uuid.New(), PublicationJournalConsumer)
	if err != nil {
		t.Fatal(err)
	}
	purge.ExpectedVersion = 4
	var blocked *ContentPurgeBlocked
	if _, err := store.PurgeTrashedContent(ctx, purge); !errors.As(err, &blocked) || blocked.LeasedDeliveries != 1 {
		t.Fatalf("purging under a live lease returned %v (%+v)", err, blocked)
	}
	if _, err := store.FailOutboxDelivery(ctx, claim, "fixture"); err != nil {
		t.Fatal(err)
	}
	record, err := store.PurgeTrashedContent(ctx, purge)
	if err != nil {
		t.Fatal(err)
	}
	if record.Revisions != 1 || record.MenuItems != 1 || record.RevokedPackages != 1 || record.AuditEntries < 3 ||
		record.Locale != "en" || record.OwnerID != actor || record.ActorID != actor || record.PublicationGeneration < 3 ||
		record.FirstRevisionAt == nil || !record.PurgedAt.Equal(now) {
		t.Fatalf("purge record %+v", record)
	}
	if _, err := store.ContentStatus(ctx, contractSite, purgedID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("purged article status returned %v", err)
	}
	if _, err := store.PurgeTrashedContent(ctx, purge); !errors.Is(err, ErrNotFound) {
		t.Fatalf("purging twice returned %v", err)
	}
	// No table names the article any more, under any content column.
	rows, err := store.db.QueryContext(ctx, store.bind(`SELECT table_name,column_name FROM information_schema.columns
		WHERE table_schema=`+map[bool]string{true: "current_schema()", false: "DATABASE()"}[store.engine == PostgreSQL]+`
		AND (column_name='content_id' OR column_name LIKE '%!_content!_id' ESCAPE '!' OR column_name='target_id')`))
	if err != nil {
		t.Fatal(err)
	}
	type column struct{ table, name string }
	var columns []column
	for rows.Next() {
		var c column
		if err := rows.Scan(&c.table, &c.name); err != nil {
			t.Fatal(err)
		}
		columns = append(columns, c)
	}
	rows.Close()
	if len(columns) < 40 {
		t.Fatalf("found only %d content columns", len(columns))
	}
	for _, c := range columns {
		if c.table == "content_purges" {
			continue
		}
		var n int
		if err := store.db.QueryRowContext(ctx, store.bind(`SELECT COUNT(*) FROM `+c.table+` WHERE `+c.name+`=?`), store.id(purgedID)).Scan(&n); err != nil {
			t.Fatalf("%s.%s: %v", c.table, c.name, err)
		}
		if n != 0 {
			t.Errorf("%s.%s still names the purged article in %d rows", c.table, c.name, n)
		}
	}
	// The record keeps identity, never content.
	var purgedType uuid.UUID
	var purgedLocale string
	if err := store.db.QueryRowContext(ctx, store.bind(`SELECT type_id,locale FROM content_purges WHERE site_id=? AND content_id=?`),
		store.id(contractSite), store.id(purgedID)).Scan(&purgedType, &purgedLocale); err != nil || purgedType != contractType || purgedLocale != "en" {
		t.Fatalf("purge row: %v %q %v", purgedType, purgedLocale, err)
	}
	// The menu has a new audited version; the child took the link's place.
	saved, err := store.NavigationMenu(ctx, contractSite, "en", "main")
	if err != nil || saved.Version != menu.Version+1 || len(saved.Entries) != 2 || saved.Entries[0].Label != "Kept child" ||
		saved.Entries[0].ContentID == nil || *saved.Entries[0].ContentID != keptID || saved.Entries[1].URL != "https://example.com/" {
		t.Fatalf("menu after purge: %+v, %v", saved, err)
	}
	var audited uuid.UUID
	if err := store.db.QueryRowContext(ctx, store.bind(`SELECT actor_id FROM navigation_menu_audit WHERE site_id=? AND locale='en' AND menu_key='main' AND version=?`),
		store.id(contractSite), saved.Version).Scan(&audited); err != nil || audited != actor {
		t.Fatalf("menu audit: %v %v", audited, err)
	}
	var revoked bool
	var pinned, publicVersion uuid.NullUUID
	if err := store.db.QueryRowContext(ctx, store.bind(`SELECT revoked,content_id,public_version_id FROM download_packages WHERE site_id=? AND package_id=?`),
		store.id(contractSite), store.id(pack)).Scan(&revoked, &pinned, &publicVersion); err != nil || !revoked || pinned.Valid || publicVersion.Valid {
		t.Fatalf("pinned package after purge: revoked=%v pinned=%v public=%v %v", revoked, pinned, publicVersion, err)
	}
	// The translation keeps its group; its source link is cleared.
	kept, err := store.ContentStatus(ctx, contractSite, translation.ContentID)
	if err != nil || kept.Locale != "uk" {
		t.Fatalf("translation after purge: %+v, %v", kept, err)
	}
	var groups int
	if err := store.db.QueryRowContext(ctx, store.bind(`SELECT COUNT(*) FROM translation_groups WHERE site_id=? AND translation_group_id=?`),
		store.id(contractSite), store.id(draft.TranslationGroupID)).Scan(&groups); err != nil || groups != 1 {
		t.Fatalf("translation group count %d, %v", groups, err)
	}
	// A purged term assignment no longer counts.
	terms, err := store.ListTaxonomyTermsWithCounts(ctx, contractSite, "en", "category", uuid.Nil, 10)
	if err != nil || len(terms) != 1 || *terms[0].Count != 0 {
		t.Fatalf("term counts after purge: %+v, %v", terms, err)
	}
	// The last language of a group takes the group along.
	if _, err := store.Trash(ctx, PublicationChange{SiteID: contractSite, ContentID: translation.ContentID, ActorID: actor, ExpectedVersion: kept.Version}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PurgeTrashedContent(ctx, PurgeContentInput{SiteID: contractSite, ContentID: translation.ContentID, ActorID: actor,
		ExpectedVersion: kept.Version + 1}); err != nil {
		t.Fatal(err)
	}
	if err := store.db.QueryRowContext(ctx, store.bind(`SELECT COUNT(*) FROM translation_groups WHERE site_id=? AND translation_group_id=?`),
		store.id(contractSite), store.id(draft.TranslationGroupID)).Scan(&groups); err != nil || groups != 0 {
		t.Fatalf("emptied translation group count %d, %v", groups, err)
	}
	if _, err := store.PurgeTrashedContent(ctx, PurgeContentInput{SiteID: contractSite, ContentID: purgedID, ActorID: uuid.Nil, ExpectedVersion: 1}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("purge without an actor returned %v", err)
	}

	// Bug 14: a worker discovering deliveries concurrently between deleting
	// outbox_deliveries and deleting outbox must skip the locked outbox rows
	// instead of inserting a new delivery and triggering a foreign-key error.
	raceDraft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, Locale: "en", OwnerID: actor, EditorID: actor,
		Title: "Outbox race", Slug: "outbox-race", Body: []byte(`[]`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: raceDraft.ContentID, ActorID: actor, ExpectedVersion: raceDraft.Version},
		HostID: contractHost, Revision: raceDraft.Revision, Path: "/en/outbox-race", Visibility: "public",
	}); err != nil {
		t.Fatal(err)
	}
	trashed, err := store.Trash(ctx, PublicationChange{SiteID: contractSite, ContentID: raceDraft.ContentID, ActorID: actor, ExpectedVersion: raceDraft.Version + 1})
	if err != nil {
		t.Fatal(err)
	}
	const raceConsumer = "purge-race-consumer"
	hookCalled := false
	var claimErr error
	store.provisionHook = func(point string) error {
		if point == "content-purge:outbox-deliveries-deleted" {
			hookCalled = true
			_, claimErr = store.ClaimPublicationOutboxDelivery(ctx, contractSite, uuid.New(), raceConsumer)
		}
		return nil
	}
	defer func() { store.provisionHook = nil }()
	if _, err := store.PurgeTrashedContent(ctx, PurgeContentInput{
		SiteID: contractSite, ContentID: raceDraft.ContentID, ActorID: actor, ExpectedVersion: trashed.Version,
	}); err != nil {
		t.Fatalf("purge raced with outbox discovery failed: %v", err)
	}
	if !hookCalled {
		t.Fatal("outbox purge test hook was not triggered")
	}
	if !errors.Is(claimErr, ErrNotFound) {
		t.Fatalf("concurrent outbox discovery during purge returned %v, want ErrNotFound", claimErr)
	}

	// Bug 22: importing a WordPress item, purging it, re-importing the same
	// source/external ID (which reuses the deterministic content_id), and
	// purging it again must replace the tombstone instead of failing on PK.
	wpInput := WordPressImportInput{
		SourceKey:   "repeat-purge",
		ExternalID:  777,
		Fingerprint: sha256.Sum256([]byte("repeat-purge-v1")),
		Draft: CreateDraftInput{
			SiteID: contractSite, TypeID: contractType, OwnerID: actor, EditorID: actor,
			Locale: "en", Title: "Imported once", Slug: "imported-once", Body: []byte(`[]`),
		},
	}
	firstImport, err := store.ImportWordPressItem(ctx, wpInput)
	if err != nil {
		t.Fatalf("first WordPress import: %v", err)
	}
	firstTrash, err := store.Trash(ctx, PublicationChange{SiteID: contractSite, ContentID: firstImport.ContentID, ActorID: actor, ExpectedVersion: firstImport.Version})
	if err != nil {
		t.Fatalf("first WordPress trash: %v", err)
	}
	firstPurge, err := store.PurgeTrashedContent(ctx, PurgeContentInput{SiteID: contractSite, ContentID: firstImport.ContentID, ActorID: actor, ExpectedVersion: firstTrash.Version})
	if err != nil {
		t.Fatalf("first WordPress purge: %v", err)
	}

	now = now.Add(time.Minute)
	wpInput.Fingerprint = sha256.Sum256([]byte("repeat-purge-v2"))
	wpInput.Draft.Title = "Imported twice"
	secondImport, err := store.ImportWordPressItem(ctx, wpInput)
	if err != nil {
		t.Fatalf("second WordPress import: %v", err)
	}
	if secondImport.ContentID != firstImport.ContentID {
		t.Fatalf("re-import derived %v, want deterministic %v", secondImport.ContentID, firstImport.ContentID)
	}
	secondTrash, err := store.Trash(ctx, PublicationChange{SiteID: contractSite, ContentID: secondImport.ContentID, ActorID: actor, ExpectedVersion: secondImport.Version})
	if err != nil {
		t.Fatalf("second WordPress trash: %v", err)
	}
	secondPurge, err := store.PurgeTrashedContent(ctx, PurgeContentInput{SiteID: contractSite, ContentID: secondImport.ContentID, ActorID: actor, ExpectedVersion: secondTrash.Version})
	if err != nil {
		t.Fatalf("second WordPress purge failed: %v", err)
	}
	if secondPurge.WordPressSourceKey != "repeat-purge" || secondPurge.WordPressExternalID != 777 || !secondPurge.PurgedAt.After(firstPurge.PurgedAt) {
		t.Fatalf("unexpected second purge record: %+v (first: %+v)", secondPurge, firstPurge)
	}
}
