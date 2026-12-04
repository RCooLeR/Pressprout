package storage

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestRevisionRestorationAuthorityParityAndConcurrency(t *testing.T) {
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
	owner := analyticsOperationSession(t, s, contractSite, "restore-owner", UserGrant{Role: "admin"}, true)
	editable, hidden, shared, picker, image := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	fields := []FieldDefinition{
		{ID: editable, Key: "summary", Kind: "text"},
		{ID: hidden, Key: "secret", Kind: "text", EditRoles: `["admin"]`, HideWhenRestricted: true},
		{ID: shared, Key: "license", Kind: "text", EditRoles: `["admin"]`, TranslationPolicy: TranslationShared},
		{ID: picker, Key: "related", Kind: "reference", ReferenceEditor: "article"},
		{ID: image, Key: "photo", Kind: "reference", ReferenceEditor: "image"},
	}
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "restore", Key: "article", Label: "Article", Fields: fields}))
	otherType := uuid.New()
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: otherType, Namespace: "restore", Key: "other", Label: "Other"}))
	text := func(field uuid.UUID, value string) FieldValue {
		return FieldValue{ID: uuid.New(), FieldID: field, Kind: "text", State: "scalar", Text: &value}
	}
	create := func(typ uuid.UUID, locale string, values []FieldValue, cover *uuid.UUID) Snapshot {
		t.Helper()
		snap, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: typ, OwnerID: owner.ActorID, EditorID: owner.ActorID, Locale: locale, Title: "Retained title", Slug: "retained", LayoutKey: "feature", Body: []byte(`[]`), Values: rebaseOrdinals(values), FeaturedImageVersionID: cover})
		must(err)
		return snap
	}
	target := create(otherType, "uk", nil, nil)
	media, err := s.RegisterPrivateFileVersion(ctx, contractSite, PrivateFileVersion{Checksum: strings.Repeat("a", 64), Size: 1, ContentType: "image/png", Name: "retained-private.png"})
	must(err)
	initial := create(contractType, "en", []FieldValue{text(editable, "Original"), text(hidden, "Old secret"), text(shared, "Old license"), {ID: uuid.New(), FieldID: picker, Kind: "reference", State: "scalar", Reference: &target.ContentID}, {ID: uuid.New(), FieldID: image, Kind: "reference", State: "scalar", Reference: &media.ID}}, &media.ID)
	_, err = s.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: initial.ContentID, ActorID: owner.ActorID, ExpectedVersion: initial.Version}, HostID: contractHost, Revision: initial.Revision, Path: "/en/retained", Visibility: "public"})
	must(err)
	status, err := s.ContentStatus(ctx, contractSite, initial.ContentID)
	must(err)
	latestValues := slices.Clone(initial.Values[:3])
	for i := range latestValues {
		value := "Current protected"
		if latestValues[i].FieldID == editable {
			value = "Later editable"
		}
		latestValues[i].Text = &value
	}
	latest, err := s.SaveDraft(ctx, SaveDraftInput{ContentID: initial.ContentID, TypeID: contractType, EditorID: owner.ActorID, ExpectedVersion: status.Version, Title: "Later title", Body: []byte(`[]`), Values: latestValues, FeaturedImageVersionID: &uuid.Nil, FieldEditRole: "admin"})
	must(err)
	schedule, err := s.SchedulePublication(ctx, ScheduleInput{PublishInput: PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: initial.ContentID, ActorID: owner.ActorID, ExpectedVersion: latest.Version}, HostID: contractHost, Revision: latest.Revision, Path: "/en/retained", Visibility: "public"}, DueAt: time.Now().Add(time.Hour), Timezone: "UTC"})
	must(err)
	writer := analyticsOperationSession(t, s, contractSite, "restore-scoped", UserGrant{Role: "editor", Locale: "en", ObjectID: initial.ContentID}, false)
	policy := PersonalKeyPolicy{Operations: []string{"restoreRevision"}, Scope: PersonalKeyScope{Locale: "en", TypeID: &contractType, ContentID: &initial.ContentID}, ExpiresAt: time.Now().Add(time.Hour)}
	issued, err := s.CreatePersonalKey(ctx, writer, "Restore one item", policy)
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: writer.ActorID, ExpectedEpoch: writer.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: "restoreRevision"}
	native, err := s.RestoreRevision(ctx, RestoreRevisionInput{Scope: EditorialScope{SiteID: contractSite, ContentID: initial.ContentID, Locale: "en", FieldRole: "editor"}, ContentID: initial.ContentID, EditorID: writer.ActorID, Revision: initial.Revision, ExpectedVersion: latest.Version, FieldEditRole: "editor"})
	must(err)
	result, err := s.RestoreEditorialRevision(ctx, key, initial.ContentID, initial.Revision, native.Version)
	must(err)
	must(s.FenceRevisionRestoration(ctx, result.Release))
	if result.Snapshot.EditorID != writer.ActorID || result.Snapshot.Title != native.Title || result.Snapshot.LayoutKey != native.LayoutKey || !reflect.DeepEqual(result.Snapshot.Body, native.Body) || result.Snapshot.SharedEditionID != latest.SharedEditionID || result.Status.PublishedRevision == nil || *result.Status.PublishedRevision != initial.Revision || result.Status.Generation != status.Generation || result.Snapshot.FeaturedImageVersionID == nil || *result.Snapshot.FeaturedImageVersionID != media.ID {
		t.Fatal("restoration changed native replay/publication semantics")
	}
	visible := []FieldValue{}
	for _, value := range native.Values {
		if value.FieldID != hidden {
			visible = append(visible, value)
		}
	}
	if !reflect.DeepEqual(result.Snapshot.Values, visible) {
		t.Fatal("role projection differs from native retained replay")
	}
	full, err := s.GetRevision(ctx, initial.ContentID, contractType, result.Snapshot.Revision)
	must(err)
	for _, value := range full.Values {
		if value.FieldID == hidden && (value.Text == nil || *value.Text != "Current protected") {
			t.Fatal("historical hidden field replaced current protected value")
		}
	}
	afterSchedule, err := s.PublicationSchedule(ctx, contractSite, initial.ContentID)
	must(err)
	if !reflect.DeepEqual(schedule, afterSchedule) {
		t.Fatal("restoration changed a publication schedule")
	}
	// Returned immutable reference/media IDs do not broaden target metadata or
	// delivery. The exact restore-only credential also acquires no draft read.
	summaries, err := s.EditorialArticleSummaries(ctx, EditorialScope{SiteID: contractSite, ContentID: initial.ContentID, Locale: "en"}, []uuid.UUID{target.ContentID})
	must(err)
	images, err := s.EditorialMediaSummaries(ctx, contractSite, []uuid.UUID{media.ID}, false)
	must(err)
	if len(summaries) != 0 || len(images) != 0 {
		t.Fatal("restored IDs granted inaccessible target/media metadata")
	}
	_, err = s.ReadEditorialDraft(ctx, EditorialAuthority(key), initial.ContentID)
	want(err, ErrEditorialCredentials)
	_, err = s.RestoreEditorialRevision(ctx, key, target.ContentID, target.Revision, result.Status.Version)
	want(err, ErrNotFound)
	_, err = s.RestoreEditorialRevision(ctx, key, initial.ContentID, initial.Revision, native.Version)
	want(err, ErrConflict)
	_, err = s.RestoreEditorialRevision(ctx, key, initial.ContentID, 999999, result.Status.Version)
	want(err, ErrNotFound)
	// Two concurrent requests with the same current CAS append exactly once.
	start := make(chan struct{})
	outcomes := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			_, e := s.RestoreEditorialRevision(ctx, key, initial.ContentID, initial.Revision, result.Status.Version)
			outcomes <- e
		}()
	}
	close(start)
	one, two := <-outcomes, <-outcomes
	if !(one == nil && errors.Is(two, ErrConflict) || two == nil && errors.Is(one, ErrConflict)) {
		t.Fatalf("concurrent CAS outcomes: %v / %v", one, two)
	}
	current, err := s.ContentStatus(ctx, contractSite, initial.ContentID)
	must(err)
	if current.Version != result.Status.Version+1 || current.DraftRevision != result.Status.DraftRevision+1 {
		t.Fatal("concurrent restore appended more than one revision")
	}
	// Current schema/projection changes and revocation fence older receipts.
	definition, err := s.TypeSchemaStatus(ctx, contractSite, contractType)
	must(err)
	definition.Definition.Fields[0].EditRoles = `["admin"]`
	definition.Definition.Fields[0].HideWhenRestricted = true
	_, err = s.UpdateTypeSchema(ctx, definition.Definition, definition.Version)
	must(err)
	want(s.FenceRevisionRestoration(ctx, result.Release), ErrConflict)
	prepared, err := s.PrepareRevisionRestoration(ctx, key, initial.ContentID)
	must(err)
	_, err = s.RevokePersonalKey(ctx, writer, issued.Key.ID, 1)
	must(err)
	want(s.FenceRevisionRestoration(ctx, prepared.Release), ErrEditorialCredentials)
	wrong := OperationAuthority(owner)
	wrong.ExpectedEpoch = uuid.New()
	_, err = s.PrepareRevisionRestoration(ctx, wrong, initial.ContentID)
	want(err, ErrRestoreMaintenance)
	// A real COMMIT with a lost ACK produces one durable append and no receipt.
	connector, err := s.db.Driver().(driver.DriverContext).OpenConnector(dsn)
	must(err)
	var commits atomic.Int32
	db := sql.OpenDB(navigationAckConnector{connector, &commits})
	wrapped, err := Open(ctx, engine, dsn)
	must(err)
	must(wrapped.db.Close())
	wrapped.db = db
	defer wrapped.Close()
	unknown, err := wrapped.RestoreEditorialRevision(ctx, OperationAuthority(owner), initial.ContentID, initial.Revision, current.Version)
	want(err, ErrWriteOutcomeUnknown)
	want(err, navigationCommitAckLost)
	if commits.Load() != 1 || unknown.Status.ContentID != uuid.Nil || unknown.Release.operation.store != nil {
		t.Fatal("uncertain restore replayed or released a snapshot")
	}
	durable, err := s.ContentStatus(ctx, contractSite, initial.ContentID)
	must(err)
	if durable.Version != current.Version+1 || durable.DraftRevision != current.DraftRevision+1 {
		t.Fatal("lost ACK duplicated or lost restoration")
	}
}
