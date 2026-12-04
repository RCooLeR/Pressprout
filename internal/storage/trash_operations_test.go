package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestLifecycleScheduleRetryClassification(t *testing.T) {
	ctx := t.Context()
	if !retryLifecycleSchedule(ctx, 0, errScheduleAppeared) {
		t.Fatal("confirmed first-schedule rollback not retryable")
	}
	for _, err := range []error{ErrConflict, errors.Join(ErrWriteOutcomeUnknown, errScheduleAppeared), errors.Join(ErrWriteOutcomeUnknown, ErrForbidden, errScheduleAppeared)} {
		if retryLifecycleSchedule(ctx, 0, err) {
			t.Fatal("unconfirmed outcome retried")
		}
	}
	if retryLifecycleSchedule(ctx, 1, errScheduleAppeared) {
		t.Fatal("schedule appearance retried twice")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if retryLifecycleSchedule(cancelled, 0, errScheduleAppeared) {
		t.Fatal("cancelled command retried")
	}
}
func TestLifecycleOperationsAuthorityContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	now := sharedMCPClock
	s.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, target error) {
		t.Helper()
		if !errors.Is(err, target) {
			t.Fatalf("got%v want%v", err, target)
		}
	}
	owner := analyticsOperationSession(t, s, contractSite, "lifecycle-owner", UserGrant{Role: "admin"}, true)
	actor := analyticsOperationSession(t, s, contractSite, "lifecycle-publisher", UserGrant{Role: "publisher", Locale: "en"}, false)
	hidden, visible := uuid.New(), uuid.New()
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "lifecycle", Key: "article", Label: "Article", Fields: []FieldDefinition{{ID: hidden, Key: "hidden", Kind: "text", HideWhenRestricted: true, EditRoles: `["editor"]`}, {ID: visible, Key: "visible", Kind: "text"}}}))
	draft := func(locale string) Snapshot {
		t.Helper()
		private, public := "restricted native field", "retained visible field"
		v, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: owner.ActorID, EditorID: owner.ActorID, Locale: locale, Title: "Retained lifecycle draft", Body: []byte("[]"), Values: []FieldValue{{ID: uuid.New(), FieldID: hidden, Kind: "text", State: "scalar", Text: &private}, {ID: uuid.New(), FieldID: visible, Kind: "text", State: "scalar", Ordinal: 1, Text: &public}}})
		must(err)
		return v
	}
	first, foreign := draft("en"), draft("uk")
	deadline := now.Add(45 * time.Minute)
	issued, err := s.CreatePersonalKey(ctx, actor, "Lifecycle exact", PersonalKeyPolicy{Operations: []string{"trashArticle", "restoreTrashedArticle"}, Scope: PersonalKeyScope{Locale: "en", TypeID: &contractType}, ExpiresAt: deadline})
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: actor.ActorID, ExpectedEpoch: actor.ExpectedEpoch, KeyID: issued.Key.ID, KeyDigest: digest, KeyVersion: 1, Operation: "trashArticle"}
	_, err = s.PrepareLifecycleOperation(ctx, key, "trashArticle", foreign.ContentID)
	want(err, ErrNotFound)
	moved, err := s.WriteLifecycleOperation(ctx, key, "trashArticle", first.ContentID, 1)
	must(err)
	must(s.FenceLifecycleRelease(ctx, moved.Access))
	if !moved.Access.Status.Trashed || moved.Access.Status.Version != 2 || moved.Access.Status.DraftRevision != 1 || len(moved.Snapshot.Values) != 1 || moved.Snapshot.Values[0].FieldID != visible {
		t.Fatal("Trash receipt lost native field projection or draft")
	}
	_, err = s.WriteLifecycleOperation(ctx, key, "trashArticle", first.ContentID, 2)
	want(err, ErrConflict)
	_, err = s.WriteLifecycleOperation(ctx, key, "restoreTrashedArticle", first.ContentID, 2)
	want(err, ErrEditorialCredentials)
	key.Operation = "restoreTrashedArticle"
	restored, err := s.WriteLifecycleOperation(ctx, key, "restoreTrashedArticle", first.ContentID, 2)
	must(err)
	must(s.FenceLifecycleRelease(ctx, restored.Access))
	if restored.Access.Status.Trashed || restored.Access.Status.Version != 3 || restored.Access.Status.PublishedRevision != nil {
		t.Fatal("restore republished or changed retained pointer")
	}
	want(s.FenceLifecycleRelease(ctx, moved.Access), ErrConflict)
	must(s.FenceLifecycleAuthority(ctx, moved.Access))
	// Known commit-time expiry must roll back withdrawal, schedule and preview changes.
	publication := PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: first.ContentID, ActorID: owner.ActorID, ExpectedVersion: 3}, HostID: contractHost, Revision: 1, Path: "/en/expiry", Visibility: "public"}
	_, err = s.Publish(ctx, publication)
	must(err)
	schedule, err := s.SchedulePublication(ctx, ScheduleInput{PublishInput: PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: first.ContentID, ActorID: owner.ActorID, ExpectedVersion: 4}, HostID: contractHost, Revision: 1, Path: "/en/expiry", Visibility: "public"}, DueAt: now.Add(time.Hour)})
	must(err)
	preview := PreviewGrant{ID: uuid.New(), SiteID: contractSite, ContentID: first.ContentID, Revision: 1, SessionDigest: owner.SessionDigest, TokenDigest: [32]byte{7}, ExpiresAt: now.Add(time.Minute)}
	must(s.CreatePreview(ctx, preview, now))
	key.Operation = "trashArticle"
	s.provisionHook = func(point string) error {
		if point == "trash-operation:before-commit" {
			now = deadline
		}
		return nil
	}
	expired, err := s.WriteLifecycleOperation(ctx, key, "trashArticle", first.ContentID, 4)
	s.provisionHook = nil
	now = sharedMCPClock
	want(err, ErrEditorialCredentials)
	if expired.Access.Release.Committed() {
		t.Fatal("known rollback marked committed")
	}
	current, err := s.ContentStatus(ctx, contractSite, first.ContentID)
	must(err)
	if current.Trashed || current.Version != 4 || current.PublishedRevision == nil {
		t.Fatal("expiry withdrawal escaped rollback")
	}
	kept, err := s.PublicationSchedule(ctx, contractSite, first.ContentID)
	must(err)
	if kept.State != "pending" || kept.Generation != schedule.Generation {
		t.Fatal("expiry canceled schedule")
	}
	var previews int
	must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM preview_grants WHERE site_id=? AND content_id=?"), s.id(contractSite), s.id(first.ContentID)).Scan(&previews))
	if previews != 1 {
		t.Fatal("expiry revoked preview")
	}
	// The exact restore epoch is part of the credential, even for trashed targets.
	wrong := key
	wrong.ExpectedEpoch = uuid.New()
	_, err = s.PrepareLifecycleOperation(ctx, wrong, "trashArticle", first.ContentID)
	want(err, ErrEditorialCredentials)
	// A real durable COMMIT whose ACK is lost must never replay either transition.
	connector, err := s.db.Driver().(driver.DriverContext).OpenConnector(dsn)
	must(err)
	var commits atomic.Int32
	wrapped, err := Open(ctx, engine, dsn)
	must(err)
	must(wrapped.db.Close())
	wrapped.db = sql.OpenDB(navigationAckConnector{Connector: connector, commits: &commits})
	wrapped.now = s.now
	defer wrapped.Close()
	unknown, err := wrapped.WriteLifecycleOperation(ctx, key, "trashArticle", first.ContentID, 4)
	want(err, ErrWriteOutcomeUnknown)
	want(err, navigationCommitAckLost)
	if commits.Load() != 1 || unknown.Access.Release.Committed() {
		t.Fatal("uncertain trash replayed")
	}
	current, err = s.ContentStatus(ctx, contractSite, first.ContentID)
	must(err)
	if !current.Trashed || current.Version != 5 {
		t.Fatal("lost ACK did not retain one Trash transition")
	}
	kept, err = s.PublicationSchedule(ctx, contractSite, first.ContentID)
	must(err)
	if kept.State != "canceled" || kept.Generation != schedule.Generation+1 {
		t.Fatal("durable Trash did not cancel schedule exactly once")
	}
	commits.Store(0)
	key.Operation = "restoreTrashedArticle"
	_, err = wrapped.WriteLifecycleOperation(ctx, key, "restoreTrashedArticle", first.ContentID, 5)
	want(err, ErrWriteOutcomeUnknown)
	if commits.Load() != 1 {
		t.Fatal("uncertain restore replayed")
	}
	current, err = s.ContentStatus(ctx, contractSite, first.ContentID)
	must(err)
	if current.Trashed || current.Version != 6 || current.PublishedRevision != nil {
		t.Fatal("lost ACK restore republished or repeated")
	}
	for _, action := range []string{"content.trashed", "content.restored"} {
		var count int
		must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM audit_entries WHERE site_id=? AND content_id=? AND action=?"), s.id(contractSite), s.id(first.ContentID), action).Scan(&count))
		if count != 2 {
			t.Fatal("lifecycle audit duplicated or lost", action, count)
		}
	}
	var events int
	must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM outbox WHERE site_id=? AND content_id=? AND event_name='content.unpublished'"), s.id(contractSite), s.id(first.ContentID)).Scan(&events))
	if events != 1 {
		t.Fatal("withdrawal event replayed")
	}

	// OAuth uses the actual consenting publisher, never the retained article owner.
	config, err := s.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("lifecycle-config")))
	must(err)
	delegated := issueAnalyticsOAuth(t, ctx, s, actor, config, "admin:write", "trashArticle", "restoreTrashedArticle")
	oauth, err := s.LookupRemoteMCPOperation(ctx, delegated.authority, "trashArticle")
	must(err)
	oauthDraft := draft("en")
	oauthMoved, err := s.WriteLifecycleOperation(ctx, oauth, "trashArticle", oauthDraft.ContentID, 1)
	must(err)
	must(s.FenceLifecycleRelease(ctx, oauthMoved.Access))
	var auditActor string
	must(s.db.QueryRowContext(ctx, s.bind("SELECT actor_id FROM audit_entries WHERE site_id=? AND content_id=? AND action='content.trashed'"), s.id(contractSite), s.id(oauthDraft.ContentID)).Scan(&auditActor))
	if auditActor != actor.ActorID.String() || auditActor == owner.ActorID.String() {
		t.Fatal("OAuth lifecycle audit used article owner")
	}
	now = sharedMCPClock.Add(16 * time.Minute)
	want(s.FenceLifecycleRelease(ctx, oauthMoved.Access), ErrEditorialCredentials)
	now = sharedMCPClock
	must(s.RevokeRemoteMCP(ctx, contractSite, actor.ActorID, delegated.id, actor.SessionDigest))
	want(s.FenceLifecycleRelease(ctx, oauthMoved.Access), ErrEditorialCredentials)
	prepared, err := s.PrepareLifecycleOperation(ctx, key, "restoreTrashedArticle", first.ContentID)
	must(err)
	_, err = s.RevokePersonalKey(ctx, actor, issued.Key.ID, 1)
	must(err)
	want(s.FenceLifecycleAuthority(ctx, prepared), ErrEditorialCredentials)
}
func TestLifecycleFirstScheduleRaceContract(t *testing.T) {
	parent, s, engine, dsn := contractStore(t, false)
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	actor := analyticsOperationSession(t, s, contractSite, "trash-race-publisher", UserGrant{Role: "admin"}, true)
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "lifecycle", Key: "race", Label: "Race"}))
	draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: actor.ActorID, EditorID: actor.ActorID, Locale: "en", Title: "Race", Body: []byte("[]")})
	must(err)
	other, err := Open(ctx, engine, dsn, WithClock(s.now))
	must(err)
	defer other.Close()
	ready, resume := make(chan struct{}), make(chan struct{})
	var attempts atomic.Int32
	s.provisionHook = func(point string) error {
		if point == "trash-operation:absent-schedule" {
			attempts.Add(1)
			close(ready)
			select {
			case <-resume:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}
	type reply struct {
		Result LifecycleOperationResult
		Err    error
	}
	done := make(chan reply, 1)
	go func() {
		result, err := s.WriteLifecycleOperation(ctx, OperationAuthority(actor), "trashArticle", draft.ContentID, 1)
		done <- reply{result, err}
	}()
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal("absent schedule barrier stalled")
	}
	scheduled, err := other.SchedulePublication(ctx, ScheduleInput{PublishInput: PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: actor.ActorID, ExpectedVersion: 1}, HostID: contractHost, Revision: 1, Path: "/en/first-schedule", Visibility: "public"}, DueAt: s.now().Add(time.Hour)})
	must(err)
	close(resume)
	var outcome reply
	select {
	case outcome = <-done:
	case <-ctx.Done():
		t.Fatal("schedule-before-item retry stalled")
	}
	s.provisionHook = nil
	must(outcome.Err)
	if attempts.Load() != 1 || !outcome.Result.Access.Status.Trashed || outcome.Result.Access.Status.Version != 2 {
		t.Fatal("first schedule race lost native transition")
	}
	current, err := s.PublicationSchedule(ctx, contractSite, draft.ContentID)
	must(err)
	if current.State != "canceled" || current.Generation != scheduled.Generation+1 {
		t.Fatal("new schedule escaped Trash")
	}
	var audits int
	must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM audit_entries WHERE site_id=? AND content_id=? AND action='content.trashed'"), s.id(contractSite), s.id(draft.ContentID)).Scan(&audits))
	if audits != 1 {
		t.Fatal("known rollback retry duplicated audit")
	}
}
