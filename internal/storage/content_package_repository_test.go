package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

var repositoryPackageSite = uuid.MustParse("50000000-0000-4000-8000-000000000101")
var repositoryPackageSource = uuid.MustParse("50000000-0000-4000-8000-000000000102")
var repositoryPackageEntry = uuid.MustParse("50000000-0000-4000-8000-000000000103")

type repositoryPromotionFixture struct {
	t                                  *testing.T
	ctx                                context.Context
	store                              *Store
	site, typ, actor, operator, source uuid.UUID
	digest                             string
}

func newRepositoryPromotionFixture(t *testing.T, ctx context.Context, store *Store, site uuid.UUID) *repositoryPromotionFixture {
	t.Helper()
	f := &repositoryPromotionFixture{t: t, ctx: ctx, store: store, site: site, typ: uuid.New(), source: repositoryPackageSource}
	var err error
	f.actor, err = store.CreateSiteUser(ctx, site, "repository-importer", "fixture-verifier", UserGrant{Role: "admin"}, true)
	f.must(err)
	f.operator, err = store.CreateSiteUser(ctx, site, "repository-operator", "fixture-verifier", UserGrant{Role: "admin"}, false)
	f.must(err)
	f.must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: f.typ, Namespace: "contract", Key: "article", Label: "Articles"}))
	f.must(store.runWrite(ctx, func(tx *sql.Tx) error {
		_, fields, _, err := store.draftSchema(ctx, tx, f.typ, uuid.Nil, 0)
		if err != nil {
			return err
		}
		f.digest, err = promotionDigest(fields)
		return err
	}))
	return f
}
func (f *repositoryPromotionFixture) must(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}
func (f *repositoryPromotionFixture) input(entry uuid.UUID, title string) ContentPromotionInput {
	return ContentPromotionInput{SiteID: f.site, ActorID: f.actor, Package: ContentPackage{Format: contentPackageFormat, Version: 3, Source: &ContentPackageSource{Kind: "repository", ID: f.source}, Entries: []ContentPackageEntry{{ContentPackageSelection: ContentPackageSelection{ContentID: entry, Revision: 1}, Namespace: "contract", TypeKey: "article", Locale: "en", SchemaDigest: f.digest, Document: ContentPromotionDocument{Title: title, Body: json.RawMessage("[]"), Assignments: &ContentPromotionAssignments{}}}}}, Targets: []ContentPromotionTarget{{SourceContentID: entry, TypeID: f.typ, Locale: "en"}}}
}
func (f *repositoryPromotionFixture) plan(in ContentPromotionInput) ContentPromotionPlan {
	f.t.Helper()
	plan, err := f.store.PlanContentPromotion(f.ctx, in)
	f.must(err)
	return plan
}
func (f *repositoryPromotionFixture) apply(in ContentPromotionInput) ContentPromotionReceipt {
	f.t.Helper()
	plan := f.plan(in)
	for _, item := range plan.Entries {
		if len(item.Conflicts) > 0 {
			f.t.Fatalf("unexpected import conflict: %v", item.Conflicts)
		}
	}
	receipt, err := f.store.ApplyContentPromotion(f.ctx, in, uuid.New(), plan.Fingerprint)
	f.must(err)
	return receipt
}
func (f *repositoryPromotionFixture) draft(title string) Snapshot {
	f.t.Helper()
	draft, err := f.store.CreateDraft(f.ctx, CreateDraftInput{SiteID: f.site, TypeID: f.typ, OwnerID: f.actor, EditorID: f.actor, Locale: "en", Title: title, Body: json.RawMessage("[]")})
	f.must(err)
	return draft
}
func (f *repositoryPromotionFixture) purge(store *Store, id uuid.UUID, version int64) ContentPurge {
	f.t.Helper()
	trash, err := store.Trash(f.ctx, PublicationChange{SiteID: f.site, ContentID: id, ActorID: f.operator, ExpectedVersion: version})
	f.must(err)
	record, err := store.PurgeTrashedContent(f.ctx, PurgeContentInput{SiteID: f.site, ContentID: id, ActorID: f.operator, ExpectedVersion: trash.Version})
	f.must(err)
	return record
}

func TestRepositoryContentPackageContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	f := newRepositoryPromotionFixture(t, ctx, store, repositoryPackageSite)
	in := f.input(repositoryPackageEntry, "Independent authored article")
	plan := f.plan(in)
	request := uuid.New()
	receipt, err := store.ApplyContentPromotion(ctx, in, request, plan.Fingerprint)
	f.must(err)
	id := receipt.Entries[0].ContentID
	if id != in.Package.destinationID(f.site, repositoryPackageEntry) {
		t.Fatal("repository target identity changed")
	}
	replay, err := store.ApplyContentPromotion(ctx, in, request, plan.Fingerprint)
	f.must(err)
	if string(rawPromotionValue(receipt)) != string(rawPromotionValue(replay)) {
		t.Fatal("request replay changed")
	}
	link, err := store.ContentPromotionLink(ctx, f.site, f.actor, id)
	f.must(err)
	if link.Source == nil || link.Source.Kind != "repository" || link.Source.ID != f.source || link.SourceSiteID != uuid.Nil {
		t.Fatal("typed repository source lost")
	}
	// A separate unchanged apply exercises MySQL changed-row=0 handling.
	unchanged := f.apply(in)
	if unchanged.Entries[0] != receipt.Entries[0] {
		t.Fatal("unchanged apply wrote a native revision")
	}
	local, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: id, TypeID: f.typ, EditorID: f.actor, ExpectedVersion: receipt.Entries[0].Version, Title: "Native editorial correction", Body: json.RawMessage("[]")})
	f.must(err)
	correction := in
	correction.Package.Entries = slices.Clone(in.Package.Entries)
	correction.Package.Entries[0].Revision = 2
	correction.Package.Entries[0].Document.Slug = "authored-correction"
	corrected := f.apply(correction)
	snap, err := store.GetRevision(ctx, id, f.typ, corrected.Entries[0].Revision)
	f.must(err)
	if snap.Title != local.Title || snap.Slug != "authored-correction" {
		t.Fatal("three-way correction lost local edits or source update")
	}
	stale := f.plan(in)
	if !slices.Contains(stale.Entries[0].Conflicts, "stale_or_changed_source_revision") {
		t.Fatal("older repository correction accepted")
	}
	changed := correction
	changed.Package.Entries = slices.Clone(correction.Package.Entries)
	changed.Package.Entries[0].Document.Title = "Changed same revision"
	if !slices.Contains(f.plan(changed).Entries[0].Conflicts, "stale_or_changed_source_revision") {
		t.Fatal("same revision changed document accepted")
	}
	// Same namespace+entry UUID in another kind neither aliases the link nor
	// silently adopts the repository target.
	legacy := in
	legacy.Package.Version = 2
	legacy.Package.Source = nil
	legacy.Package.SourceSiteID = f.source
	legacyReceipt := f.apply(legacy)
	if legacyReceipt.Entries[0].ContentID == id {
		t.Fatal("site/repository identity collision")
	}
	adoption := legacy
	adoption.Targets = slices.Clone(legacy.Targets)
	adoption.Targets[0].ContentID = id
	if !slices.Contains(f.plan(adoption).Entries[0].Conflicts, "different_linked_destination") {
		t.Fatal("cross-kind target link confused")
	}
	foreign := f.input(uuid.New(), "Independent authored article")
	foreign.Targets[0].ContentID = legacyReceipt.Entries[0].ContentID
	// Use the same entry UUID in a distinct repository namespace against site.
	foreign.Package.Entries[0].ContentID = repositoryPackageEntry
	foreign.Targets[0].SourceContentID = repositoryPackageEntry
	foreign.Package.Source = &ContentPackageSource{Kind: "repository", ID: uuid.New()}
	if !slices.Contains(f.plan(foreign).Entries[0].Conflicts, "destination_already_linked") {
		t.Fatal("cross-kind same-entry explicit adoption accepted")
	}
	adoptedDraft := f.draft("Adopted repository article")
	adopted := f.input(uuid.New(), adoptedDraft.Title)
	adopted.Targets[0].ContentID = adoptedDraft.ContentID
	adoptedReceipt := f.apply(adopted)
	_, err = store.DetachContentPromotion(ctx, ContentPromotionDetach{SiteID: f.site, ContentID: adoptedDraft.ContentID, ActorID: f.actor, ExpectedVersion: adoptedReceipt.Entries[0].Version, ExpectedSourceRevision: 1})
	f.must(err)
	retired := f.purge(store, adoptedDraft.ContentID, adoptedReceipt.Entries[0].Version)
	if retired.Source == nil || retired.Source.ID != f.source || retired.SourceContentID != adopted.Package.Entries[0].ContentID || retired.SourceRevision != 1 {
		t.Fatal("detached adoption source lost on purge")
	}
	reimport := adopted
	reimport.Targets = slices.Clone(adopted.Targets)
	reimport.Targets[0].ContentID = uuid.Nil
	if !slices.Contains(f.plan(reimport).Entries[0].Conflicts, "repository_source_or_target_purged") {
		t.Fatal("retired adopted source recreated")
	}
	// A native purge without source provenance still retires a v3 deterministic ID.
	deterministic := f.input(uuid.New(), "Native retired identity")
	retiredID := deterministic.Package.destinationID(f.site, deterministic.Package.Entries[0].ContentID)
	ordinary, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: f.site, TypeID: f.typ, ContentID: retiredID, OwnerID: f.actor, EditorID: f.actor, Locale: "en", Title: "Native retired identity", Body: json.RawMessage("[]")})
	f.must(err)
	f.purge(store, ordinary.ContentID, ordinary.Version)
	if !slices.Contains(f.plan(deterministic).Entries[0].Conflicts, "repository_source_or_target_purged") {
		t.Fatal("retired deterministic target recreated")
	}
	// Aborted precommit work leaves no article/link/receipt.
	rollback := f.input(uuid.New(), "Rollback source")
	before := f.plan(rollback)
	request = uuid.New()
	stop := errors.New("fixture stop before commit")
	store.provisionHook = func(point string) error {
		if point == "content-promotion:repository-linked" {
			return stop
		}
		return nil
	}
	_, err = store.ApplyContentPromotion(ctx, rollback, request, before.Fingerprint)
	store.provisionHook = nil
	if !errors.Is(err, stop) {
		t.Fatal("expected transactional abort", err)
	}
	var count int
	f.must(store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM content_items WHERE site_id=? AND content_id=?"), store.id(f.site), store.id(before.Entries[0].ContentID)).Scan(&count))
	if count != 0 {
		t.Fatal("rollback retained draft")
	}
	f.must(store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM content_promotion_receipts WHERE site_id=? AND request_id=?"), store.id(f.site), store.id(request)).Scan(&count))
	if count != 0 {
		t.Fatal("rollback retained receipt")
	}
	f.must(store.VerifyContentPromotionSources(ctx))
	// The verifier rejects malformed baseline metadata without rewriting it.
	var saved string
	f.must(store.db.QueryRowContext(ctx, store.bind("SELECT source_document FROM content_promotion_links WHERE site_id=? AND target_content_id=?"), store.id(f.site), store.id(id)).Scan(&saved))
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE content_promotion_links SET source_document='[]' WHERE site_id=? AND target_content_id=?"), store.id(f.site), store.id(id))
	f.must(err)
	if !errors.Is(store.VerifyContentPromotionSources(ctx), ErrInvalid) {
		t.Fatal("malformed repository baseline verified")
	}
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE content_promotion_links SET source_document=? WHERE site_id=? AND target_content_id=?"), saved, store.id(f.site), store.id(id))
	f.must(err)
	f.must(store.VerifyContentPromotionSources(ctx))
}

func TestRepositoryContentPackageRestored(t *testing.T) {
	ctx, store, _, _ := contractStore(t, true)
	if err := store.VerifyContentPromotionSources(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM content_purges WHERE site_id=? AND source_kind='repository'"), store.id(repositoryPackageSite)).Scan(&count); err != nil || count != 1 {
		t.Fatal("repository tombstone not restored", err)
	}
	var sourceKind string
	id := (ContentPackage{Source: &ContentPackageSource{Kind: "repository", ID: repositoryPackageSource}}).destinationID(repositoryPackageSite, repositoryPackageEntry)
	if err := store.db.QueryRowContext(ctx, store.bind("SELECT source_kind FROM content_promotion_links WHERE site_id=? AND target_content_id=?"), store.id(repositoryPackageSite), store.id(id)).Scan(&sourceKind); err != nil || sourceKind != "repository" {
		t.Fatal("repository source link not restored", err)
	}
}

func TestRepositoryContentPackagePurgeRaceContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	peer, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	t.Run("purge deletion wins before competing unique insert", func(t *testing.T) {
		f := newRepositoryPromotionFixture(t, ctx, store, uuid.New())
		first, second := f.draft("Same authored snapshot"), f.draft("Same authored snapshot")
		input := f.input(uuid.New(), first.Title)
		input.Targets[0].ContentID = first.ContentID
		plan := f.plan(input)
		paused, resume := make(chan struct{}), make(chan struct{})
		var preOnce sync.Once
		store.provisionHook = func(point string) error {
			if point == "content-promotion:repository-before-link-write" {
				preOnce.Do(func() {
					close(paused)
					select {
					case <-resume:
					case <-ctx.Done():
					}
				})
			}
			return nil
		}
		defer func() { store.provisionHook = nil }()
		request := uuid.New()
		saved := make(chan error, 1)
		go func() { _, err := store.ApplyContentPromotion(ctx, input, request, plan.Fingerprint); saved <- err }()
		select {
		case <-paused:
		case <-ctx.Done():
			t.Fatal("candidate checkpoint timed out")
		}
		other := input
		other.ActorID = f.operator
		other.Targets = slices.Clone(input.Targets)
		other.Targets[0].ContentID = second.ContentID
		pf := *f
		pf.store = peer
		pf.t = t
		previous := pf.apply(other)
		trash, err := peer.Trash(ctx, PublicationChange{SiteID: f.site, ContentID: second.ContentID, ActorID: f.operator, ExpectedVersion: previous.Entries[0].Version})
		f.must(err)
		unlinked, commitPurge := make(chan struct{}), make(chan struct{})
		var purgeOnce sync.Once
		peer.provisionHook = func(point string) error {
			if point == "content-purge:promotion-unlinked" {
				purgeOnce.Do(func() {
					close(unlinked)
					select {
					case <-commitPurge:
					case <-ctx.Done():
					}
				})
			}
			return nil
		}
		defer func() { peer.provisionHook = nil }()
		purged := make(chan error, 1)
		go func() {
			_, err := peer.PurgeTrashedContent(ctx, PurgeContentInput{SiteID: f.site, ContentID: second.ContentID, ActorID: f.operator, ExpectedVersion: trash.Version})
			purged <- err
		}()
		select {
		case <-unlinked:
		case <-ctx.Done():
			t.Fatal("purge checkpoint timed out")
		}
		close(resume)
		select {
		case err := <-saved:
			t.Fatalf("unique insert crossed uncommitted deletion: %v", err)
		case <-time.After(75 * time.Millisecond):
		}
		close(commitPurge)
		f.must(<-purged)
		if err := <-saved; !errors.Is(err, ErrPromotionConflict) {
			t.Fatal("post-link retirement did not roll back", err)
		}
		store.provisionHook = nil
		peer.provisionHook = nil
		var count int
		f.must(store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM content_promotion_links WHERE site_id=?"), store.id(f.site)).Scan(&count))
		if count != 0 {
			t.Fatal("racing import retained source link")
		}
		f.must(store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM content_promotion_receipts WHERE site_id=? AND request_id=?"), store.id(f.site), store.id(request)).Scan(&count))
		if count != 0 {
			t.Fatal("racing import retained receipt")
		}
		current, err := store.ContentStatus(ctx, f.site, first.ContentID)
		f.must(err)
		if current.Version != first.Version {
			t.Fatal("racing import retained draft mutation")
		}
	})
	t.Run("unique link wins before waiting native purge", func(t *testing.T) {
		f := newRepositoryPromotionFixture(t, ctx, store, uuid.New())
		target := f.draft("Retained source identity")
		input := f.input(uuid.New(), target.Title)
		input.Targets[0].ContentID = target.ContentID
		plan := f.plan(input)
		linked, commit := make(chan struct{}), make(chan struct{})
		var once sync.Once
		store.provisionHook = func(point string) error {
			if point == "content-promotion:repository-linked" {
				once.Do(func() {
					close(linked)
					select {
					case <-commit:
					case <-ctx.Done():
					}
				})
			}
			return nil
		}
		defer func() { store.provisionHook = nil }()
		applied := make(chan error, 1)
		go func() {
			_, err := store.ApplyContentPromotion(ctx, input, uuid.New(), plan.Fingerprint)
			applied <- err
		}()
		select {
		case <-linked:
		case <-ctx.Done():
			t.Fatal("link checkpoint timed out")
		}
		trashed := make(chan error, 1)
		var trash ContentStatus
		go func() {
			var err error
			trash, err = peer.Trash(ctx, PublicationChange{SiteID: f.site, ContentID: target.ContentID, ActorID: f.operator, ExpectedVersion: target.Version})
			trashed <- err
		}()
		select {
		case err := <-trashed:
			t.Fatalf("purge predecessor crossed held target/link: %v", err)
		case <-time.After(75 * time.Millisecond):
		}
		close(commit)
		f.must(<-applied)
		f.must(<-trashed)
		store.provisionHook = nil
		record, err := peer.PurgeTrashedContent(ctx, PurgeContentInput{SiteID: f.site, ContentID: target.ContentID, ActorID: f.operator, ExpectedVersion: trash.Version})
		f.must(err)
		if record.Source == nil || record.Source.ID != f.source || record.SourceContentID != input.Package.Entries[0].ContentID || record.SourceRevision != 1 {
			t.Fatal("waiting purge lost winning source identity")
		}
	})
	if err := store.VerifyContentPromotionSources(ctx); err != nil {
		t.Fatal(err)
	}
}

var repositoryLargeSite = uuid.MustParse("50000000-0000-4000-8000-000000000201")

func TestRepositoryContentPackageLargeBaselineContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	f := newRepositoryPromotionFixture(t, ctx, store, repositoryLargeSite)
	fields := make([]FieldDefinition, MaxSchemaFields)
	values := make([]FieldValue, len(fields))
	for i := range fields {
		fields[i] = FieldDefinition{ID: uuid.New(), Key: fmt.Sprintf("field_%d", i), Kind: "text"}
		values[i] = FieldValue{ID: uuid.New(), FieldID: fields[i].ID, Kind: "text", State: "scalar", Ordinal: int64(i), Text: new(strings.Repeat("s", 3072))}
	}
	_, err := store.UpdateTypeSchema(ctx, TypeDefinition{SiteID: f.site, TypeID: f.typ, Namespace: "contract", Key: "article", Label: "Articles", Fields: fields}, 1)
	f.must(err)
	f.must(store.runWrite(ctx, func(tx *sql.Tx) error {
		_, active, _, err := store.draftSchema(ctx, tx, f.typ, uuid.Nil, 0)
		if err != nil {
			return err
		}
		f.digest, err = promotionDigest(active)
		return err
	}))
	input := f.input(uuid.New(), "Original authored title")
	input.Package.Entries[0].Document.Values = values
	if len(rawPromotionValue(input.Package.Entries[0].Document)) <= MaxJSONBytes {
		t.Fatal("fixture baseline is not larger than body limit")
	}
	receipt := f.apply(input)
	localValues := slices.Clone(values)
	for i := range localValues {
		localValues[i].Text = new(strings.Repeat("l", 3072))
	}
	_, err = store.SaveDraft(ctx, SaveDraftInput{ContentID: receipt.Entries[0].ContentID, TypeID: f.typ, EditorID: f.actor, ExpectedVersion: receipt.Entries[0].Version, Title: "Local editorial title", Slug: "local-editorial-slug", Body: json.RawMessage("[]"), Values: localValues})
	f.must(err)
	correction := input
	correction.Package.Entries = slices.Clone(input.Package.Entries)
	correction.Package.Entries[0].Revision = 2
	correction.Package.Entries[0].Document.Title = "Updated source title"
	correction.Package.Entries[0].Document.Values = slices.Clone(values)
	correction.Targets = slices.Clone(input.Targets)
	choices := map[string]string{"title": "local"}
	for i, field := range fields {
		correction.Package.Entries[0].Document.Values[i].Text = new(strings.Repeat("u", 3072))
		choices["field."+field.ID.String()] = "local"
	}
	if got := len(f.plan(correction).Entries[0].Conflicts); got != MaxSchemaFields+1 {
		t.Fatalf("expected one conflict per root and the title, got %d", got)
	}
	correction.Targets[0].Choices = choices
	f.apply(correction)
	link, err := store.ContentPromotionLink(ctx, f.site, f.actor, receipt.Entries[0].ContentID)
	f.must(err)
	if len(link.LocalOverridePaths) <= 1024 {
		t.Fatal("fixture did not preserve more than1024 native overrides")
	}
	f.must(store.VerifyContentPromotionSources(ctx))
}
func TestRepositoryContentPackageLargeBaselineRestored(t *testing.T) {
	ctx, store, _, _ := contractStore(t, true)
	if err := store.VerifyContentPromotionSources(ctx); err != nil {
		t.Fatal(err)
	}
	var length int64
	var raw []byte
	if err := store.db.QueryRowContext(ctx, store.bind("SELECT OCTET_LENGTH(source_document),override_paths FROM content_promotion_links WHERE site_id=?"), store.id(repositoryLargeSite)).Scan(&length, &raw); err != nil {
		t.Fatal(err)
	}
	var paths []string
	if err := json.Unmarshal(raw, &paths); err != nil {
		t.Fatal(err)
	}
	if length <= MaxJSONBytes || len(paths) <= 1024 {
		t.Fatal("large native baseline/override metadata lost on restore")
	}
}
