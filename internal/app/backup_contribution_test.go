package app

import (
	"crypto/sha256"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// A restored site must keep the visitor's original answer, the editor's later
// revision and the link between them. Replaying approval must preserve all three.
func prepareContributionBackup(t *testing.T, source *storage.Store, site, host, editor uuid.UUID) func(*storage.Store) {
	t.Helper()
	ctx := t.Context()
	check := func(operation string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", operation, err)
		}
	}
	field := storage.FieldDefinition{ID: uuid.New(), Key: "observation", Kind: "text", Required: true}
	layoutFields, layoutValues := flexibleFixtureFields()
	for i := range layoutValues {
		if layoutValues[i].ParentID == nil {
			layoutValues[i].Ordinal++ // The original form answer stays at position zero.
		}
	}
	typ := storage.TypeDefinition{SiteID: site, TypeID: uuid.New(), Namespace: "restore", Key: "observation", Label: "Observation",
		Fields: append([]storage.FieldDefinition{field}, layoutFields...)}
	check("provision contribution type", source.ProvisionType(ctx, typ))
	form := storage.FormDefinition{Key: "field-observations", Title: "Field observations", Locale: "it", TypeID: typ.TypeID,
		Enabled: true, FieldIDs: []uuid.UUID{field.ID}}
	version, err := source.SaveForm(ctx, site, 0, form)
	check("configure contribution form", err)
	const answer = "A robin at the old feeders"
	receipt, err := source.SubmitForm(ctx, site, form.Key, version, uuid.New(), map[uuid.UUID]string{field.ID: answer})
	check("submit contribution form", err)
	// Bind the existing form after its first receipt. A later action revision
	// must not move this form to a different mailbox during either restore.
	action, err := source.DefineFormNotification(ctx, site, 0, storage.FormNotification{
		FormNotificationRef: storage.FormNotificationRef{Key: "field-reports"},
		From:                "forms@example.test", To: "field-team@example.test", Subject: "New observation",
	})
	check("define shared notification", err)
	form.Notification = &action.FormNotificationRef
	formVersion, err := source.SaveForm(ctx, site, version, form)
	check("bind the older notification", err)
	revisedAction := action
	revisedAction.To = "next-team@example.test"
	revisedAction, err = source.DefineFormNotification(ctx, site, action.Version, revisedAction)
	check("retain a newer notification", err)
	input := storage.PromoteFormSubmissionInput{Title: "First observation", Slug: "prima-osservazione"}
	id, created, err := source.PromoteFormSubmission(ctx, site, editor, form.Key, receipt.ID, input)
	check("promote contribution receipt", err)
	if !created {
		t.Fatal("fresh receipt already has a draft")
	}
	const translator = "restore-observation-translator"
	password := uuid.NewString()
	translatedBy, err := access.New(source).CreateUser(ctx, site, translator, password, access.Translator, form.Locale, false)
	check("create translator for the contribution language", err)
	originalSession, err := access.New(source).SignIn(ctx, site, translator, password)
	check("sign in prior to the backup", err)
	first, err := source.GetRevision(ctx, id, typ.TypeID, 1)
	check("read first contribution revision", err)
	status, err := source.ContentStatus(ctx, site, id)
	check("read contribution draft status", err)
	const path = "/it/prima-osservazione"
	live, err := source.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: id,
		ActorID: editor, ExpectedVersion: status.Version}, HostID: host, Path: path, Visibility: "public", Revision: first.Revision})
	check("publish contribution", err)
	status, err = source.ContentStatus(ctx, site, id)
	check("read published contribution status", err)
	revised := "A robin beside the north feeder"
	if len(first.Values) != 1 {
		t.Fatal("promotion did not preserve the observation field")
	}
	originalRow := first.Values[0].ID
	first.Values[0].Text = &revised
	second, err := source.SaveDraft(ctx, storage.SaveDraftInput{ContentID: id, TypeID: typ.TypeID, EditorID: editor,
		ExpectedVersion: status.Version, Title: "Edited observation", Slug: first.Slug, Body: first.Body, Values: append(first.Values, layoutValues...)})
	check("save edited contribution draft", err)
	issue := func(db *storage.Store) storage.PreviewGrant {
		t.Helper()
		now := time.Now().UTC()
		session := sha256.Sum256([]byte(uuid.NewString()))
		check("create preview session", db.CreateUserSession(ctx, site, editor, 1, session, now.Add(time.Hour)))
		grant := storage.PreviewGrant{ID: uuid.New(), SiteID: site, SessionDigest: session, ContentID: id,
			Revision: second.Revision, FlexibleRowID: layoutValues[0].RowID, TokenDigest: sha256.Sum256([]byte(uuid.NewString())), ExpiresAt: now.Add(time.Minute)}
		check("issue scoped row preview", db.CreatePreview(ctx, grant, now))
		return grant
	}
	originalGrant := issue(source)
	return func(restored *storage.Store) {
		t.Helper()
		savedForm, gotVersion, err := restored.FormStatus(ctx, site, form.Key)
		check("read restored notification binding", err)
		if gotVersion != formVersion || savedForm.Notification == nil || *savedForm.Notification != action.FormNotificationRef {
			t.Fatal("restored form lost its pinned notification action")
		}
		for _, want := range []storage.FormNotification{action, revisedAction} {
			got, err := restored.FormNotification(ctx, site, want.Key, want.Version)
			check("read retained notification configuration", err)
			if got != want {
				t.Fatal("restored notification configuration changed")
			}
		}
		repeat, created, err := restored.PromoteFormSubmission(ctx, site, editor, form.Key, receipt.ID, input)
		check("replay promotion after restore", err)
		if repeat != id || created {
			t.Fatal("restored receipt created a second article")
		}
		detail, err := restored.ReviewFormSubmission(ctx, site, editor, form.Key, receipt.ID)
		check("review receipt after restore", err)
		matches := func(values []storage.FieldValue, text string) bool {
			return len(values) == 1 && values[0].ID == originalRow && values[0].FieldID == field.ID &&
				values[0].Text != nil && *values[0].Text == text
		}
		if detail.Locale != form.Locale || detail.ContentID == nil || *detail.ContentID != id || !matches(detail.Values, answer) {
			t.Fatal("restore changed the submission locale, answer or linked article")
		}
		latest, err := restored.ContentStatus(ctx, site, id)
		check("read contribution status after restore", err)
		saved, err := restored.GetRevision(ctx, id, typ.TypeID, latest.DraftRevision)
		check("read edited contribution draft after restore", err)
		public, redirect, err := restored.ResolvePublic(ctx, site, host, path)
		check("read published contribution after restore", err)
		if saved.Revision != second.Revision || saved.Title != second.Title || len(saved.Values) != 1+len(layoutValues) || !matches(saved.Values[:1], revised) ||
			redirect || public.ContentID != id || public.Revision != live.Revision || public.Title != first.Title {
			t.Fatal("restore or replay replaced the editor's working revision or the published observation")
		}
		// Restore invalidates sessions and their preview credentials. A new
		// grant can address the same row in the restored immutable revision.
		if _, err := restored.PreviewPage(ctx, site, host, originalGrant.TokenDigest, time.Now().UTC()); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("snapshot preview credential survived restore: %v", err)
		}
		newGrant := issue(restored)
		page, err := restored.PreviewPage(ctx, site, host, newGrant.TokenDigest, time.Now().UTC())
		check("render restored row", err)
		if page.FlexibleRow == nil || page.FlexibleRow.Key != "field_note" || len(page.FlexibleRow.Fields) != 1 ||
			page.FlexibleRow.Fields["note"] == nil || page.FlexibleRow.Fields["note"].Value != "Heather beside the path" || len(page.Body) != 0 {
			t.Fatal("restore changed the scoped layout preview")
		}

		schema, err := restored.TypeSchemaStatus(ctx, site, typ.TypeID)
		check("read the restored type", err)
		if schema.Version != 1 || !slices.Equal(schema.Definition.Fields, typ.Fields) {
			t.Fatal("restore changed the editorial field policy")
		}
		accounts := access.New(restored)
		if _, err := accounts.Authenticate(ctx, site, originalSession.Token); !errors.Is(err, access.ErrCredentials) {
			t.Fatal("the translator's original session survived restore")
		}
		fresh, err := accounts.SignIn(ctx, site, translator, password)
		check("sign in after restore", err)
		principal, err := accounts.Authenticate(ctx, site, fresh.Token)
		check("read the restored translator grant", err)
		if principal.UserID != translatedBy || principal.Role != access.Translator || principal.Locale != form.Locale ||
			!principal.Access.Item(access.Content, storage.TargetOf(latest)) || principal.Access.Item(access.Content, storage.TargetFor(latest.GardenID, "en", latest.TypeID, latest.OwnerID)) {
			t.Fatal("restore changed the translator's locale scope")
		}
		before := append(slices.Clone(first.Values), layoutValues...)
		assertFieldPolicyValues(t, before, saved.Values)
		visible := slices.Clone(saved.Values)
		translated := "Erica lungo il sentiero"
		for i := range visible {
			if visible[i].ID == layoutValues[2].ID {
				visible[i].Text = &translated
			}
		}
		updated, err := restored.SaveDraft(ctx, storage.SaveDraftInput{ContentID: id, TypeID: typ.TypeID,
			EditorID: principal.UserID, ExpectedVersion: latest.Version, Title: saved.Title, Slug: saved.Slug,
			Body: saved.Body, Values: visible})
		check("save the translator's visible nested note after restore", err)
		after := slices.Clone(before)
		after[1+2].Text = &translated
		assertFieldPolicyValues(t, after, updated.Values)
	}
}

// assertFieldPolicyValues compares values by occurrence ID, including identity, parent and position.
func assertFieldPolicyValues(t *testing.T, want, actual []storage.FieldValue) {
	t.Helper()
	if len(actual) != len(want) {
		t.Fatalf("got %d field values, want %d", len(actual), len(want))
	}
	byID := make(map[uuid.UUID]storage.FieldValue, len(actual))
	for _, value := range actual {
		byID[value.ID] = value
	}
	for _, expected := range want {
		if !reflect.DeepEqual(byID[expected.ID], expected) {
			t.Fatalf("field %s changed its value, identity, parent or position", expected.FieldID)
		}
	}
}

// Two occurrences use the same layout and leaf definitions. Their stable row
// identities are the only way to distinguish them across a migration or edit.
func flexibleFixtureFields() ([]storage.FieldDefinition, []storage.FieldValue) {
	outer := storage.FieldDefinition{ID: uuid.New(), Key: "sections", Kind: "container", Layout: "flexible", OneLayout: true, Public: true}
	layout := storage.FieldDefinition{ID: uuid.New(), ParentID: outer.ID, Key: "field_note", Label: "Field note", Kind: "container", Layout: "layout", Public: true}
	note := storage.FieldDefinition{ID: uuid.New(), ParentID: layout.ID, Key: "note", Kind: "text", Public: true}
	private := storage.FieldDefinition{ID: uuid.New(), ParentID: layout.ID, Key: "contact", Kind: "text"}
	var values []storage.FieldValue
	container := func(def storage.FieldDefinition, parent *uuid.UUID, ordinal int64) storage.FieldValue {
		row := uuid.New()
		return storage.FieldValue{ID: uuid.New(), FieldID: def.ID, RowID: &row, ParentID: parent, Layout: &def.Layout,
			Ordinal: ordinal, State: "container", Kind: "container"}
	}
	for i, text := range []string{"Heather beside the path", "Rosemary in a pot"} {
		row := container(outer, nil, int64(i))
		chosen := container(layout, &row.ID, 0)
		contact := "Staff contact only"
		values = append(values, row, chosen,
			storage.FieldValue{ID: uuid.New(), FieldID: note.ID, ParentID: &chosen.ID, Kind: "text", State: "scalar", Text: &text},
			storage.FieldValue{ID: uuid.New(), FieldID: private.ID, ParentID: &chosen.ID, Ordinal: 1, Kind: "text", State: "scalar", Text: &contact})
	}
	return []storage.FieldDefinition{outer, layout, note, private}, values
}
