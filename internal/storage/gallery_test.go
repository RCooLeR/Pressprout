package storage

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestImageGallerySchemaContract(t *testing.T) {
	section := FieldDefinition{ID: uuid.New(), Key: "section", Kind: "container", Layout: "repeater", Public: true}
	rows := FieldDefinition{ID: uuid.New(), ParentID: section.ID, Key: "rows", Kind: "container", Layout: "repeater", Public: true}
	gallery := FieldDefinition{ID: uuid.New(), ParentID: rows.ID, Key: "gallery", Kind: "reference", ReferenceEditor: "image", ReferenceList: true, Public: true, MinRows: 1, MaxRows: 3}
	fields := []FieldDefinition{section, rows, gallery}
	if err := validateFields(fields); err != nil {
		t.Fatal(err)
	}
	if got := publicGalleryFieldIDs(fields); !maps.Equal(got, map[uuid.UUID]bool{gallery.ID: true}) {
		t.Fatalf("public gallery set = %v", got)
	}
	fields[0].Public = false
	if got := publicGalleryFieldIDs(fields); len(got) != 0 {
		t.Fatalf("public gallery set under private ancestor = %v", got)
	}
	article := gallery
	article.ReferenceEditor = "article"
	for _, pair := range [][2]FieldDefinition{{gallery, article}, {article, gallery}} {
		if conflicts := fieldConflicts(pair[:1], pair[1:]); len(conflicts) != 1 || conflicts[0].Code != "field_contract_changed" {
			t.Fatalf("target type change did not conflict: %+v", conflicts)
		}
	}
}

func TestImageGalleryStorageContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	rows := FieldDefinition{ID: uuid.New(), Key: "rows", Kind: "container", Layout: "repeater", Public: true}
	gallery := FieldDefinition{ID: uuid.New(), ParentID: rows.ID, Key: "gallery", Kind: "reference", ReferenceEditor: "image", ReferenceList: true, Public: true, MinRows: 1, MaxRows: 2}
	private := gallery
	private.ID, private.Key, private.Public, private.MinRows = uuid.New(), "private", false, 0
	def := TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "gallery", Label: "Gallery", Fields: []FieldDefinition{rows, gallery, private}}
	if err := store.ProvisionType(ctx, def); err != nil {
		t.Fatal(err)
	}
	register := func(site, fileID uuid.UUID, mime string, share bool) PrivateFileVersion {
		t.Helper()
		version, err := store.RegisterPrivateFileVersion(ctx, site, PrivateFileVersion{FileID: fileID, Checksum: strings.Repeat("1", 64), Size: 1, ContentType: mime, Name: "fixture"})
		if err != nil {
			t.Fatal(err)
		}
		if share {
			if err := store.SetMediaEditorial(ctx, site, version.ID, true); err != nil {
				t.Fatal(err)
			}
		}
		return version
	}
	first := register(contractSite, uuid.Nil, "image/png", true)
	second := register(contractSite, uuid.Nil, "image/jpeg", true)
	newVersion := register(contractSite, first.FileID, "image/jpeg", false)
	document := register(contractSite, uuid.Nil, "application/pdf", true)
	foreign := register(uuid.New(), uuid.Nil, "image/png", true)
	row := func(ordinal int64) FieldValue {
		return FieldValue{ID: uuid.New(), FieldID: rows.ID, State: "container", Kind: "container", Layout: &rows.Layout, RowID: new(uuid.New()), Ordinal: ordinal}
	}
	selectImage := func(parent, field, version uuid.UUID, ordinal int64) FieldValue {
		return FieldValue{ID: uuid.New(), FieldID: field, ParentID: &parent, State: "scalar", Kind: "reference", Reference: &version, Ordinal: ordinal}
	}
	a, b := row(0), row(1)
	x := selectImage(a.ID, gallery.ID, first.ID, 0)
	y := selectImage(a.ID, gallery.ID, second.ID, 1)
	z := selectImage(b.ID, gallery.ID, first.ID, 0)
	privateImage := selectImage(b.ID, private.ID, second.ID, 1)
	scope := EditorialScope{SiteID: contractSite, Locale: "en"}
	input := CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: contractActor, EditorID: contractActor,
		Locale: "en", Title: "Gallery", Slug: "gallery", Body: []byte(`[]`), ReferenceScope: &scope}
	for _, target := range []uuid.UUID{first.FileID, foreign.ID, document.ID, newVersion.ID} {
		input.Values = []FieldValue{a, selectImage(a.ID, gallery.ID, target, 0)}
		if _, err := store.CreateDraft(ctx, input); !errors.Is(err, ErrMediaReferenceUnavailable) {
			t.Fatalf("unavailable gallery image accepted: %v", err)
		}
	}
	for _, invalid := range [][]FieldValue{
		{a, b, x},
		{a, x, selectImage(a.ID, gallery.ID, first.ID, 1)},
		{a, x, y, selectImage(a.ID, gallery.ID, newVersion.ID, 2)},
	} {
		input.CanSelectPrivateMedia, input.Values = true, invalid
		if _, err := store.CreateDraft(ctx, input); !errors.Is(err, ErrInvalid) {
			t.Fatalf("gallery exceeded its parent contract: %v", err)
		}
	}
	input.CanSelectPrivateMedia, input.Values = false, []FieldValue{a, b, x, y, z, privateImage}
	created, err := store.CreateDraft(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	checkMembership := func(snap Snapshot, want int) {
		t.Helper()
		var total, public int
		query := `SELECT COUNT(*),COUNT(CASE WHEN field_id=? THEN 1 END) FROM revision_gallery_images WHERE content_id=? AND revision=? AND site_id=?`
		if err := store.db.QueryRowContext(ctx, store.bind(query), store.id(gallery.ID), store.id(snap.ContentID), snap.Revision, store.id(contractSite)).Scan(&total, &public); err != nil || total != want || public != want {
			t.Fatalf("revision %d gallery membership = %d public of %d total, want %d each (%v)", snap.Revision, public, total, want, err)
		}
	}
	checkMembership(created, 2)
	if err := store.SetMediaEditorial(ctx, contractSite, first.ID, false); err != nil {
		t.Fatal(err)
	}
	save := SaveDraftInput{ContentID: created.ContentID, TypeID: created.TypeID, ExpectedVersion: created.Version, EditorID: contractActor,
		Title: created.Title, Slug: created.Slug, Body: created.Body, ReferenceScope: &scope, Values: slices.Clone(input.Values)}
	save.Values[2].Ordinal, save.Values[3].Ordinal = 1, 0
	save.Values[4].ID = uuid.New()
	if _, err := store.SaveDraft(ctx, save); !errors.Is(err, ErrMediaReferenceUnavailable) {
		t.Fatalf("re-created occurrence accepted a retracted gallery selection: %v", err)
	}
	save.Values[4].ID = z.ID
	saved, err := store.SaveDraft(ctx, save)
	if err != nil {
		t.Fatalf("gallery reorder lost a retained image: %v", err)
	}
	for _, occurrence := range save.Values[2:] {
		if !slices.ContainsFunc(saved.Values, func(v FieldValue) bool {
			return v.ID == occurrence.ID && v.Ordinal == occurrence.Ordinal && sameOccurrenceKey(v.Reference, occurrence.Reference)
		}) {
			t.Fatalf("gallery changed its identity or pinned version: %+v", occurrence)
		}
	}
	checkMembership(saved, 2)
	restored, err := store.RestoreRevision(ctx, RestoreRevisionInput{Scope: scope, ContentID: saved.ContentID, EditorID: contractActor,
		Revision: created.Revision, ExpectedVersion: saved.Version})
	if err != nil || !slices.EqualFunc(restored.Values, created.Values, func(a, b FieldValue) bool {
		return a.ID == b.ID && a.Ordinal == b.Ordinal && sameOccurrenceKey(a.Reference, b.Reference)
	}) {
		t.Fatalf("restore lost the immutable gallery order or selections: %v", err)
	}
	checkMembership(restored, 2)
	def.Fields[0].Public = false
	if _, err := store.UpdateTypeSchema(ctx, def, 1); err != nil {
		t.Fatal(err)
	}
	for version, want := range map[int64]int{1: 1, 2: 0} {
		var count int
		query := `SELECT COUNT(*) FROM schema_gallery_fields WHERE type_id=? AND schema_version=?`
		if err := store.db.QueryRowContext(ctx, store.bind(query), store.id(def.TypeID), version).Scan(&count); err != nil || count != want {
			t.Fatalf("retained schema %d gallery policy rows = %d, want %d (%v)", version, count, want, err)
		}
	}
	checkMembership(restored, 2)
	// Trusted imports may select private images from their own site.
	for _, target := range []uuid.UUID{document.ID, foreign.ID, newVersion.ID} {
		input.Values = []FieldValue{a, selectImage(a.ID, gallery.ID, target, 0)}
		imported, err := store.ImportWordPressItem(ctx, WordPressImportInput{SourceKey: "fixture", ExternalID: 1, Fingerprint: [32]byte{1}, Draft: input})
		if target == newVersion.ID {
			if err != nil || imported.Action != "created" {
				t.Fatalf("trusted gallery import failed to pin a same-site private image: %v", err)
			}
		} else if !errors.Is(err, ErrMediaReferenceUnavailable) {
			t.Fatalf("trusted gallery import accepted a foreign or non-image version: %v", err)
		}
	}
	// The compatibility barrier protects retained schemas even when the active
	// version hides every gallery. Run the down scripts without moving the journal.
	source, err := newCoreMigrationSource(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	pool, err := openPool(engine, dsn, true)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	driver, err := newCoreMigrationDriver(ctx, pool, engine, DefaultMigrationStatementTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	for _, version := range []uint{115, 114} {
		down, _, err := source.ReadDown(version)
		if err != nil {
			t.Fatal(err)
		}
		err = driver.Run(down)
		down.Close()
		if err == nil || !strings.Contains(err.Error(), "retained image gallery fields require a verified pre-update backup") {
			t.Fatalf("schema downgrade %d failed to guard retained galleries: %v", version, err)
		}
	}
}
