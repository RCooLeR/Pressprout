package storage

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/content"
	"pressprout/internal/machineops"
)

func TestTranslationCreationAuthorityContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v want %v", err, expected)
		}
	}
	owner := analyticsOperationSession(t, s, contractSite, "translation-admin", UserGrant{Role: "admin"}, true)
	writer := analyticsOperationSession(t, s, contractSite, "translation-editor", UserGrant{Role: "editor"}, false)
	initial := time.Now().UTC().Truncate(time.Second)
	var clock atomic.Int64
	clock.Store(initial.Unix())
	s.now = func() time.Time { return time.Unix(clock.Load(), 0).UTC() }
	local, copied, shared, excluded, picker, image := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	fields := []FieldDefinition{{ID: local, Key: "local", Kind: "text"}, {ID: copied, Key: "copied", Kind: "text", TranslationPolicy: TranslationCopyOnce}, {ID: shared, Key: "shared", Kind: "text", TranslationPolicy: TranslationShared}, {ID: excluded, Key: "excluded", Kind: "text", TranslationPolicy: TranslationExcluded}, {ID: picker, Key: "picker", Kind: "reference", ReferenceEditor: "article", TranslationPolicy: TranslationCopyOnce}, {ID: image, Key: "image", Kind: "reference", ReferenceEditor: "image", TranslationPolicy: TranslationCopyOnce}}
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "translation", Key: "article", Label: "Translations", Fields: fields}))
	other := uuid.New()
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: other, Namespace: "translation", Key: "other", Label: "Other"}))
	text := func(field uuid.UUID, value string) FieldValue {
		return FieldValue{ID: uuid.New(), FieldID: field, Kind: "text", State: "scalar", Text: &value}
	}
	reference := func(field, id uuid.UUID) FieldValue {
		return FieldValue{ID: uuid.New(), FieldID: field, Kind: "reference", State: "scalar", Reference: &id}
	}
	create := func(typ uuid.UUID, values []FieldValue) Snapshot {
		t.Helper()
		snap, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: typ, OwnerID: owner.ActorID, EditorID: owner.ActorID, Locale: "en", Title: "Private source title", Body: []byte(`[]`), LayoutKey: "feature", Values: rebaseOrdinals(values)})
		must(err)
		return snap
	}
	source := create(contractType, []FieldValue{text(local, "Source localized"), text(copied, "Copy"), text(shared, "Shared"), text(excluded, "Source only")})
	policy := PersonalKeyPolicy{Operations: []string{"createTranslation"}, Scope: PersonalKeyScope{TypeID: &contractType}, ExpiresAt: initial.Add(30 * time.Minute)}
	issued, err := s.CreatePersonalKey(ctx, writer, "Translate", policy)
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: writer.ActorID, ExpectedEpoch: writer.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: "createTranslation"}
	input := func(item Snapshot, locale string) TranslationDraftInput {
		return TranslationDraftInput{SourceContentID: item.ContentID, SourceRevision: item.Revision, ExpectedSourceVersion: item.Version, Locale: locale, Title: "Supplied translation", Body: []byte(`[]`), Values: []FieldValue{text(local, "Localized")}}
	}
	result, err := s.CreateEditorialTranslation(ctx, key, input(source, "uk"))
	must(err)
	must(s.FenceTranslationCreation(ctx, result.Release))
	if result.Status.ContentID == source.ContentID || result.Status.Version != 1 || result.Status.DraftRevision != 1 || result.Status.PublishedRevision != nil || result.Snapshot.LayoutKey != "feature" || result.Snapshot.EditorID != writer.ActorID || result.Snapshot.SharedEditionID != source.SharedEditionID || len(result.Snapshot.Values) != 3 {
		t.Fatal("native translation materialization changed")
	}
	var actualOwner, actualSource uuid.UUID
	var revision int64
	must(s.db.QueryRowContext(ctx, s.bind("SELECT owner_id FROM content_items WHERE content_id=?"), s.id(result.Status.ContentID)).Scan(&actualOwner))
	must(s.db.QueryRowContext(ctx, s.bind("SELECT source_content_id,source_revision FROM article_quality_policies WHERE site_id=? AND content_id=?"), s.id(contractSite), s.id(result.Status.ContentID)).Scan(&actualSource, &revision))
	if actualOwner != writer.ActorID || actualSource != source.ContentID || revision != source.Revision {
		t.Fatal("wrong actor or source provenance")
	}
	_, err = s.CreateEditorialTranslation(ctx, key, input(source, "uk"))
	want(err, ErrConflict)
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE content_items SET trashed=TRUE WHERE content_id=?"), s.id(result.Status.ContentID))
	must(err)
	_, err = s.CreateEditorialTranslation(ctx, key, input(source, "uk"))
	want(err, ErrConflict)
	// Independent source CAS and current revision checks; history never widens this path.
	saved, err := s.SaveDraft(ctx, SaveDraftInput{ContentID: source.ContentID, TypeID: contractType, EditorID: owner.ActorID, ExpectedVersion: source.Version, Title: source.Title, Body: source.Body, Values: source.Values})
	must(err)
	_, err = s.CreateEditorialTranslation(ctx, key, input(source, "fr"))
	want(err, ErrConflict)
	historical := input(saved, "fr")
	historical.SourceRevision = source.Revision
	_, err = s.CreateEditorialTranslation(ctx, key, historical)
	want(err, ErrInvalid)
	// Native retained-source inheritance still uses the selected old revision.
	native := historical
	native.SiteID = contractSite
	native.OwnerID = writer.ActorID
	native.EditorID = writer.ActorID
	native.FieldEditRole = "editor"
	_, err = s.CreateTranslationDraft(ctx, native)
	must(err)
	wrongType := create(other, nil)
	_, err = s.CreateEditorialTranslation(ctx, key, input(wrongType, "uk"))
	want(err, ErrNotFound)
	for _, scope := range []PersonalKeyScope{{Locale: "en"}, {ContentID: &source.ContentID}} {
		bad := policy
		bad.Scope = scope
		_, err = s.CreatePersonalKey(ctx, writer, "Invalid selectors", bad)
		want(err, ErrInvalid)
	}
	for _, grant := range []UserGrant{{Role: "publisher"}, {Role: "editor", Locale: "en"}, {Role: "editor", ObjectID: source.ContentID}} {
		actor := analyticsOperationSession(t, s, contractSite, "denied-"+uuid.NewString()[:8], grant, false)
		_, err = s.PrepareTranslationCreation(ctx, OperationAuthority(actor), source.ContentID)
		want(err, ErrForbidden)
	}
	wrong := key
	wrong.Operation = "createDraft"
	_, err = s.PrepareTranslationCreation(ctx, wrong, source.ContentID)
	want(err, ErrEditorialCredentials)
	wrong = key
	wrong.ExpectedEpoch = uuid.New()
	_, err = s.PrepareTranslationCreation(ctx, wrong, source.ContentID)
	want(err, ErrEditorialCredentials)
	// Copied references are new selections for a new identity.
	target := create(other, nil)
	seed := create(contractType, []FieldValue{reference(picker, target.ContentID)})
	_, err = s.CreateEditorialTranslation(ctx, key, input(seed, "uk"))
	want(err, ErrArticleReferenceUnavailable)
	media, err := s.RegisterPrivateFileVersion(ctx, contractSite, PrivateFileVersion{Checksum: strings.Repeat("a", 64), Size: 1, ContentType: "image/png", Name: "private.png"})
	must(err)
	seed = create(contractType, []FieldValue{reference(image, media.ID)})
	_, err = s.CreateEditorialTranslation(ctx, key, input(seed, "uk"))
	want(err, ErrMediaReferenceUnavailable)
	cover := input(saved, "de")
	cover.FeaturedImageVersionID = &media.ID
	_, err = s.CreateEditorialTranslation(ctx, key, cover)
	want(err, ErrMediaReferenceUnavailable)
	must(s.SetMediaEditorial(ctx, contractSite, media.ID, true))
	_, err = s.CreateEditorialTranslation(ctx, key, input(seed, "uk"))
	must(err)
	// Both hidden and visible-but-restricted copied fields block delegated seeding.
	prepared, err := s.PrepareTranslationCreation(ctx, key, saved.ContentID)
	must(err)
	status, err := s.TypeSchemaStatus(ctx, contractSite, contractType)
	must(err)
	definition := status.Definition
	definition.Fields[1].EditRoles = `["admin"]`
	definition.Fields[2].EditRoles = `["admin"]`
	definition.Fields[2].HideWhenRestricted = true
	_, err = s.UpdateTypeSchema(ctx, definition, status.Version)
	must(err)
	want(s.FenceTranslationCreation(ctx, prepared), ErrConflict)
	_, err = s.CreateEditorialTranslation(ctx, key, input(saved, "de"))
	want(err, ErrForbidden)
	native = input(saved, "de")
	native.SiteID = contractSite
	native.OwnerID = writer.ActorID
	native.EditorID = writer.ActorID
	native.FieldEditRole = "editor"
	_, err = s.CreateTranslationDraft(ctx, native)
	must(err)
	// An expiry inside the transaction rolls all identity/provenance work back.
	clean := create(contractType, nil)
	count := func() int {
		var n int
		must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM content_items WHERE site_id=?"), s.id(contractSite)).Scan(&n))
		return n
	}
	before := count()
	s.provisionHook = func(point string) error {
		if point == "translation-creation:before-commit" {
			clock.Store(policy.ExpiresAt.Unix())
		}
		return nil
	}
	_, err = s.CreateEditorialTranslation(ctx, key, input(clean, "uk"))
	s.provisionHook = nil
	want(err, ErrEditorialCredentials)
	if count() != before {
		t.Fatal("expiry committed translation")
	}
	clock.Store(initial.Unix())
	receipt, err := s.CreateEditorialTranslation(ctx, key, input(clean, "uk"))
	must(err)
	_, err = s.RevokePersonalKey(ctx, writer, issued.Key.ID, 1)
	must(err)
	want(s.FenceTranslationCreation(ctx, receipt.Release), ErrEditorialCredentials)
	// Live demotion and restore epoch changes invalidate prepared authority.
	sessionReceipt, err := s.CreateEditorialTranslation(ctx, OperationAuthority(writer), input(clean, "nl"))
	must(err)
	must(s.ChangeSiteUserGrant(ctx, contractSite, "translation-editor", UserGrant{Role: "publisher"}))
	if err = s.FenceTranslationCreation(ctx, sessionReceipt.Release); err == nil {
		t.Fatal("demoted writer released receipt")
	}
	wrongSession := OperationAuthority(owner)
	wrongSession.ExpectedEpoch = uuid.New()
	_, err = s.PrepareTranslationCreation(ctx, wrongSession, clean.ContentID)
	want(err, ErrRestoreMaintenance)
	// Real database COMMIT succeeds, then the ACK is lost: exactly one durable creation.
	connector, err := s.db.Driver().(driver.DriverContext).OpenConnector(dsn)
	must(err)
	var commits atomic.Int32
	db := sql.OpenDB(navigationAckConnector{connector, &commits})
	wrapped, err := Open(ctx, engine, dsn)
	must(err)
	must(wrapped.db.Close())
	wrapped.db = db
	wrapped.now = s.now
	defer wrapped.Close()
	uncertain, err := wrapped.CreateEditorialTranslation(ctx, OperationAuthority(owner), input(clean, "fr"))
	want(err, ErrWriteOutcomeUnknown)
	want(err, navigationCommitAckLost)
	if commits.Load() != 1 || uncertain.Status.ContentID != uuid.Nil || uncertain.Release.operation.store != nil {
		t.Fatal("unknown commit replayed or released identity")
	}
	var durable int
	must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM content_items WHERE site_id=? AND translation_group_id=? AND locale='fr'"), s.id(contractSite), s.id(clean.TranslationGroupID)).Scan(&durable))
	if durable != 1 {
		t.Fatal("lost ACK duplicated translation")
	}
	_, err = s.CreateEditorialTranslation(ctx, OperationAuthority(owner), input(clean, "fr"))
	want(err, ErrConflict)
}

func TestTranslationCreationStoredSelectors(t *testing.T) {
	now := time.Now().UTC()
	typ, item := uuid.New(), uuid.New()
	policy, err := normalizePersonalKeyPolicy(PersonalKeyPolicy{Operations: []string{"createTranslation"}, Scope: PersonalKeyScope{TypeID: &typ}, ExpiresAt: now.Add(time.Hour)}, now)
	if err != nil {
		t.Fatal(err)
	}
	policy.operations, err = machineops.New([]string{"createTranslation"})
	if err != nil {
		t.Fatal(err)
	}
	record := personalKeyRecord{metadata: PersonalKeyMetadata{ID: uuid.New(), OwnerID: uuid.New(), Name: "Translation", Version: 1, CreatedAt: now, UpdatedAt: now}, policy: policy, digest: make([]byte, 32), credentialVersion: 1, policyVersion: PersonalKeyPolicyVersion}
	if err = record.validStored(); err != nil {
		t.Fatal("exact type selector was rejected", err)
	}
	for _, altered := range []personalKeyPolicy{{operations: policy.operations, locale: "en", expires: policy.expires}, {operations: policy.operations, content: item, expires: policy.expires}} {
		record.policy = altered
		if !errors.Is(record.validStored(), ErrInvalid) {
			t.Fatal("stored locale/article translation selector accepted")
		}
	}
}

func TestTranslationCreationSourceCASRace(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	owner := analyticsOperationSession(t, s, contractSite, "translation-cas", UserGrant{Role: "admin"}, true)
	picker := uuid.New()
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "translation", Key: "article", Label: "Article", Fields: []FieldDefinition{{ID: picker, Key: "related", Kind: "reference", ReferenceEditor: "article", TranslationPolicy: TranslationCopyOnce}}}))
	create := func(values []FieldValue) Snapshot {
		t.Helper()
		item, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: owner.ActorID, EditorID: owner.ActorID, Locale: "en", Body: []byte(`[]`), Values: values})
		must(err)
		return item
	}
	target := create(nil)
	source := create([]FieldValue{{ID: uuid.New(), FieldID: picker, Kind: "reference", State: "scalar", Reference: &target.ContentID}})
	discovered, resume := make(chan struct{}), make(chan struct{})
	s.provisionHook = func(point string) error {
		if point == "translation-creation:seed-discovered" {
			close(discovered)
			<-resume
		}
		return nil
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.CreateEditorialTranslation(ctx, OperationAuthority(owner), TranslationDraftInput{SourceContentID: source.ContentID, SourceRevision: source.Revision, ExpectedSourceVersion: source.Version, Locale: "uk", Body: []byte(`[]`)})
		done <- err
	}()
	select {
	case <-discovered:
	case err := <-done:
		t.Fatal("creation returned before seed discovery", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	_, err := s.SaveDraft(ctx, SaveDraftInput{ContentID: source.ContentID, TypeID: contractType, EditorID: owner.ActorID, ExpectedVersion: source.Version, Body: []byte(`[]`)})
	close(resume)
	creationErr := <-done
	s.provisionHook = nil
	must(err)
	if !errors.Is(creationErr, ErrConflict) {
		t.Fatal("source changed during unlocked seed discovery", creationErr)
	}
	var count int
	must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM content_items WHERE translation_group_id=? AND locale='uk'"), s.id(source.TranslationGroupID)).Scan(&count))
	if count != 0 {
		t.Fatal("racing source CAS committed a destination")
	}
}

func TestTranslationCreationSectionSelectionContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v want %v", err, expected)
		}
	}
	owner := analyticsOperationSession(t, s, contractSite, "translation-sections", UserGrant{Role: "admin"}, true)
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "translation", Key: "article", Label: "Article"}))
	must(s.EnableReusableSections(ctx, contractSite))
	create := func(typ uuid.UUID, locale string, body []byte) Snapshot {
		t.Helper()
		snap, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: typ, OwnerID: owner.ActorID, EditorID: owner.ActorID, Locale: locale, Body: body})
		must(err)
		return snap
	}
	pin := func(item Snapshot) []byte {
		return fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[{"id":%q,"type":"core.section","version":1,"attrs":{"section_id":%q,"revision":%d}}]}`, uuid.New(), item.ContentID, item.Revision)
	}
	media, err := s.RegisterPrivateFileVersion(ctx, contractSite, PrivateFileVersion{Checksum: strings.Repeat("a", 64), Size: 1, ContentType: "image/png", Name: "private.png"})
	must(err)
	must(s.SetInlineRendition(ctx, contractSite, media.ID, &FeaturedRendition{Checksum: strings.Repeat("b", 64), Size: 1, Width: 1, Height: 1}))
	leaf := create(SectionTypeID(contractSite), "uk", inlineImageBody(media.ID))
	nested := create(SectionTypeID(contractSite), "uk", pin(leaf))
	wrongLocale := create(SectionTypeID(contractSite), "en", []byte(`[]`))
	source := create(contractType, "en", []byte(`[]`))
	input := TranslationDraftInput{SourceContentID: source.ContentID, SourceRevision: source.Revision, ExpectedSourceVersion: source.Version, Locale: "uk", Body: pin(nested)}
	// Even an operator's delegated call cannot introduce a private image through
	// an otherwise readable nested reusable section.
	_, err = s.CreateEditorialTranslation(ctx, OperationAuthority(owner), input)
	want(err, ErrMediaReferenceUnavailable)
	must(s.SetMediaEditorial(ctx, contractSite, media.ID, true))
	policy := PersonalKeyPolicy{Operations: []string{"createTranslation"}, Scope: PersonalKeyScope{TypeID: &contractType}, ExpiresAt: time.Now().Add(time.Hour)}
	issued, err := s.CreatePersonalKey(ctx, owner, "Typed translation", policy)
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: owner.ActorID, ExpectedEpoch: owner.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: "createTranslation"}
	_, err = s.CreateEditorialTranslation(ctx, key, input)
	want(err, ErrInvalid)
	input.Body = pin(wrongLocale)
	_, err = s.CreateEditorialTranslation(ctx, OperationAuthority(owner), input)
	want(err, ErrInvalid)
	input.Body = pin(nested)
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE content_items SET trashed=TRUE WHERE content_id=?"), s.id(leaf.ContentID))
	must(err)
	_, err = s.CreateEditorialTranslation(ctx, OperationAuthority(owner), input)
	want(err, ErrInvalid)
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE content_items SET trashed=FALSE WHERE content_id=?"), s.id(leaf.ContentID))
	must(err)
	result, err := s.CreateEditorialTranslation(ctx, OperationAuthority(owner), input)
	must(err)
	must(s.FenceTranslationCreation(ctx, result.Release))
	pins, err := content.SectionPinBlocks(result.Snapshot.Body)
	must(err)
	if len(pins) != 1 {
		t.Fatal("supplied destination section pin changed")
	}
	for _, selected := range pins {
		if selected.SectionID != nested.ContentID || selected.Revision != nested.Revision {
			t.Fatal("supplied destination section target changed")
		}
	}
}
