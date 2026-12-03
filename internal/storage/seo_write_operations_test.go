package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/content"
)

func TestSEOWriteAuthorityContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	now := sharedMCPClock
	s.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	denied := func(err error) {
		t.Helper()
		if err == nil {
			t.Fatal("SEO write released without current exact authority")
		}
	}
	admin := analyticsOperationSession(t, s, contractSite, "seo-write-admin", UserGrant{Role: "admin"}, true)
	editor := analyticsOperationSession(t, s, contractSite, "seo-writer", UserGrant{Role: "editor"}, false)
	a, b, hidden := uuid.New(), uuid.New(), uuid.New()
	roles, err := NewFieldEditRoles([]string{"admin"})
	must(err)
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: a, Namespace: "alpha", Key: "post", Label: "A", Fields: []FieldDefinition{{ID: hidden, Key: "private", Kind: "text", EditRoles: roles, HideWhenRestricted: true}}}))
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: b, Namespace: "beta", Key: "post", Label: "B"}))
	body := []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"noarchive":true}}`)
	create := func(typ uuid.UUID, locale string) Snapshot {
		t.Helper()
		in := CreateDraftInput{SiteID: contractSite, TypeID: typ, OwnerID: admin.ActorID, EditorID: admin.ActorID, FieldEditRole: "admin", Locale: locale, Title: "SEO", Body: body}
		if typ == a {
			in.Values = []FieldValue{{ID: uuid.New(), FieldID: hidden, Kind: "text", State: "scalar", Text: new("hidden native value")}}
		}
		item, err := s.CreateDraft(ctx, in)
		must(err)
		return item
	}
	first, second, uk, other := create(a, "en"), create(a, "en"), create(a, "uk"), create(b, "en")
	articleOps := []string{"saveEditorialSEO", "setArticleSEOFocus"}
	issue := func(scope PersonalKeyScope, operations []string) OperationAuthority {
		t.Helper()
		issued, err := s.CreatePersonalKey(ctx, editor, "SEO scoped", PersonalKeyPolicy{Operations: operations, Scope: scope, ExpiresAt: now.Add(time.Hour)})
		must(err)
		_, digest, err := ParsePersonalKeyCredential(issued.Credential)
		must(err)
		return OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: editor.ActorID, ExpectedEpoch: editor.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: operations[0]}
	}
	for _, tc := range []struct {
		scope   PersonalKeyScope
		allowed map[uuid.UUID]bool
	}{{PersonalKeyScope{TypeID: &a}, map[uuid.UUID]bool{first.ContentID: true, second.ContentID: true, uk.ContentID: true}}, {PersonalKeyScope{Locale: "en"}, map[uuid.UUID]bool{first.ContentID: true, second.ContentID: true, other.ContentID: true}}, {PersonalKeyScope{ContentID: &first.ContentID}, map[uuid.UUID]bool{first.ContentID: true}}, {PersonalKeyScope{Locale: "en", TypeID: &a, ContentID: &first.ContentID}, map[uuid.UUID]bool{first.ContentID: true}}} {
		key := issue(tc.scope, articleOps)
		for _, op := range articleOps {
			key.Operation = op
			for _, item := range []Snapshot{first, second, uk, other} {
				_, err = s.PrepareSEOWrite(ctx, key, op, item.ContentID)
				if tc.allowed[item.ContentID] {
					must(err)
				} else {
					denied(err)
				}
			}
		}
	}
	key := issue(PersonalKeyScope{Locale: "en", TypeID: &a, ContentID: &first.ContentID}, articleOps)
	patch := SEOWriteInput{Patch: content.EditorialSEOPatch{Title: new("SEO mutation")}}
	result, err := s.WriteSEOOperation(ctx, key, "saveEditorialSEO", first.ContentID, 1, patch)
	must(err)
	if !result.Changed || result.Version != 2 {
		t.Fatal("SEO patch did not create exactly one revision")
	}
	must(s.FenceOperationRelease(ctx, result.Release))
	old, err := s.GetRevision(ctx, first.ContentID, a, 1)
	must(err)
	saved, err := s.GetRevision(ctx, first.ContentID, a, 2)
	must(err)
	if !reflect.DeepEqual(old.Values, saved.Values) || saved.EditorID != editor.ActorID || saved.SchemaVersion != old.SchemaVersion {
		t.Fatal("scoped SEO write lost hidden fields, schema or actual editor")
	}
	var pendingRevision int64
	must(s.db.QueryRowContext(ctx, s.bind("SELECT saved_revision FROM content_quality_pending WHERE site_id=? AND content_id=?"), s.id(contractSite), s.id(first.ContentID)).Scan(&pendingRevision))
	if pendingRevision != 2 {
		t.Fatal("SEO patch quality queue not atomic")
	}
	noOp, err := s.WriteSEOOperation(ctx, key, "saveEditorialSEO", first.ContentID, 2, patch)
	must(err)
	if noOp.Changed || noOp.Version != 2 {
		t.Fatal("SEO patch no-op mutated native state")
	}
	stale, err := s.WriteSEOOperation(ctx, key, "saveEditorialSEO", first.ContentID, 1, patch)
	must(err)
	if !stale.Conflict || stale.Changed || stale.Version != 2 {
		t.Fatal("SEO patch stale receipt lost")
	}
	wrong := key
	wrong.Operation = "setArticleSEOFocus"
	_, err = s.WriteSEOOperation(ctx, wrong, "saveEditorialSEO", first.ContentID, 2, patch)
	denied(err)
	// The final commit-time expiry check must roll back revision, queue and event.
	s.provisionHook = func(point string) error {
		if point == "seo-write-operation:before-commit" {
			now = sharedMCPClock.Add(2 * time.Hour)
		}
		return nil
	}
	_, err = s.WriteSEOOperation(ctx, key, "saveEditorialSEO", first.ContentID, 2, SEOWriteInput{Patch: content.EditorialSEOPatch{Description: new("must roll back")}})
	s.provisionHook = nil
	now = sharedMCPClock
	if !errors.Is(err, ErrEditorialCredentials) {
		t.Fatal("expiry did not abort SEO write", err)
	}
	status, err := s.ContentStatus(ctx, contractSite, first.ContentID)
	must(err)
	if status.Version != 2 || status.DraftRevision != 2 || status.Generation != 0 || status.PublishedRevision != nil {
		t.Fatal("expired SEO write committed or publication changed")
	}
	config, err := s.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("seo-write-config")))
	must(err)
	delegated := issueAnalyticsOAuth(t, ctx, s, editor, config, "admin:write", articleOps...)
	oauth, err := s.LookupRemoteMCPOperation(ctx, delegated.authority, "setArticleSEOFocus")
	must(err)
	focusResult, err := s.WriteSEOOperation(ctx, oauth, "setArticleSEOFocus", first.ContentID, 0, SEOWriteInput{Focus: SEOFocusGroups{Phrases: []string{"Actual actor"}}})
	must(err)
	var auditActor uuid.UUID
	must(s.db.QueryRowContext(ctx, s.bind("SELECT actor_id FROM audit_entries WHERE site_id=? AND content_id=? AND action='article.seo_focus.updated'"), s.id(contractSite), s.id(first.ContentID)).Scan(&auditActor))
	if auditActor != editor.ActorID {
		t.Fatal("OAuth focus audit invented an actor")
	}
	oauth, err = s.LookupRemoteMCPOperation(ctx, delegated.authority, "saveEditorialSEO")
	must(err)
	oauthPatch, err := s.WriteSEOOperation(ctx, oauth, "saveEditorialSEO", first.ContentID, 2, SEOWriteInput{Patch: content.EditorialSEOPatch{Description: new("OAuth draft")}})
	must(err)
	saved, err = s.GetRevision(ctx, first.ContentID, a, 3)
	must(err)
	if saved.EditorID != editor.ActorID {
		t.Fatal("OAuth SEO revision lost actual actor")
	}
	must(s.RevokeRemoteMCP(ctx, contractSite, editor.ActorID, delegated.id, editor.SessionDigest))
	denied(s.FenceOperationRelease(ctx, focusResult.Release))
	denied(s.FenceOperationRelease(ctx, oauthPatch.Release))
	// Revocation, live demotion, schema changes and restore invalidate prepared output.
	_, err = s.RevokePersonalKey(ctx, editor, key.KeyID, 1)
	must(err)
	denied(s.FenceOperationRelease(ctx, result.Release))
	release, err := s.PrepareSEOWrite(ctx, OperationAuthority(editor), "setArticleSEOFocus", first.ContentID)
	must(err)
	_, err = s.SetManagedSiteUserGrant(ctx, contractSite, admin.ActorID, editor.ActorID, 1, UserGrant{Role: "publisher"})
	must(err)
	denied(s.FenceOperationRelease(ctx, release))
	release, err = s.PrepareSEOWrite(ctx, OperationAuthority(admin), "saveEditorialSEO", first.ContentID)
	must(err)
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE content_types SET provisioning_state='failed' WHERE site_id=? AND type_id=?"), s.id(contractSite), s.id(a))
	must(err)
	denied(s.FenceOperationRelease(ctx, release))
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE content_types SET provisioning_state='active' WHERE site_id=? AND type_id=?"), s.id(contractSite), s.id(a))
	must(err)
	staleAuthority := OperationAuthority(admin)
	staleAuthority.ExpectedEpoch = uuid.New()
	_, err = s.PrepareSEOWrite(ctx, staleAuthority, "saveEditorialSEO", first.ContentID)
	if !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatal("SEO restore epoch fence lost", err)
	}
	// A recovered owner's previously committed result cannot be released.
	recoverOwner := analyticsOperationSession(t, s, contractSite, "seo-recovery", UserGrant{Role: "editor"}, false)
	issued, err := s.CreatePersonalKey(ctx, recoverOwner, "SEO recovery", PersonalKeyPolicy{Operations: articleOps, ExpiresAt: now.Add(time.Hour)})
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	recoveryKey := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: recoverOwner.ActorID, ExpectedEpoch: recoverOwner.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: "setArticleSEOFocus"}
	recovered, err := s.WriteSEOOperation(ctx, recoveryKey, "setArticleSEOFocus", second.ContentID, 0, SEOWriteInput{Focus: SEOFocusGroups{Phrases: []string{"Recover"}}})
	must(err)
	must(s.SetRecoveryEmail(ctx, contractSite, "seo-recovery", "seo-recovery@example.test"))
	reset := sha256.Sum256([]byte("seo-reset"))
	must(s.RequestPasswordReset(ctx, contractSite, "seo-recovery", reset, recoveryTestMail(contractSite, "seo-reset")))
	must(s.ConsumePasswordReset(ctx, contractSite, reset, "new-verifier", recoveryTestMail(contractSite, "seo-notice")))
	denied(s.FenceOperationRelease(ctx, recovered.Release))
	// A site-wide write cannot lend or accept article selectors.
	_, err = s.CreatePersonalKey(ctx, admin, "Invalid site SEO", PersonalKeyPolicy{Operations: []string{"setSiteSEOSettings"}, Scope: PersonalKeyScope{Locale: "en"}, ExpiresAt: now.Add(time.Hour)})
	denied(err)
	siteInput := SEOWriteInput{Settings: content.SiteSEO{Types: map[string]content.TypeSEO{"post": {Robots: content.TypeRobots{NoIndex: true}}}}}
	siteResult, err := s.WriteSEOOperation(ctx, OperationAuthority(admin), "setSiteSEOSettings", uuid.Nil, 0, siteInput)
	must(err)
	var count int
	must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM site_seo_noindex_types WHERE site_id=?"), s.id(contractSite)).Scan(&count))
	if count != 1 {
		t.Fatal("site SEO public noindex mirror missing")
	}
	var generation int64
	must(s.db.QueryRowContext(ctx, s.bind("SELECT generation FROM dependency_generations WHERE site_id=? AND scope='settings' AND scope_key=''"), s.id(contractSite)).Scan(&generation))
	unchanged, err := s.WriteSEOOperation(ctx, OperationAuthority(admin), "setSiteSEOSettings", uuid.Nil, 1, siteInput)
	must(err)
	if unchanged.Changed || unchanged.Version != 1 {
		t.Fatal("site SEO no-op advanced version")
	}
	var afterGeneration int64
	must(s.db.QueryRowContext(ctx, s.bind("SELECT generation FROM dependency_generations WHERE site_id=? AND scope='settings' AND scope_key=''"), s.id(contractSite)).Scan(&afterGeneration))
	if afterGeneration != generation || !siteResult.Changed {
		t.Fatal("site SEO no-op invalidated public pages")
	}
}

func TestSEOWriteUnknownCommitContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	owner := analyticsOperationSession(t, s, contractSite, "seo-ack-admin", UserGrant{Role: "admin"}, true)
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "seo", Key: "post", Label: "SEO"}))
	connector, err := s.db.Driver().(driver.DriverContext).OpenConnector(dsn)
	must(err)
	var commits atomic.Int32
	db := sql.OpenDB(navigationAckConnector{connector, &commits})
	wrapped, err := Open(ctx, engine, dsn)
	must(err)
	must(wrapped.db.Close())
	wrapped.db = db
	defer wrapped.Close()
	for _, op := range []string{"saveEditorialSEO", "setArticleSEOFocus", "setSiteSEOSettings"} {
		item, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: owner.ActorID, EditorID: owner.ActorID, Locale: "en", Title: "Ack", Body: []byte(`{"format":"pressprout.blocks","version":1,"blocks":[]}`)})
		must(err)
		target := item.ContentID
		expected := int64(0)
		input := SEOWriteInput{}
		switch op {
		case "saveEditorialSEO":
			expected = 1
			input.Patch = content.EditorialSEOPatch{Title: new("Durable")}
		case "setArticleSEOFocus":
			input.Focus = SEOFocusGroups{Phrases: []string{"Durable"}}
		case "setSiteSEOSettings":
			target = uuid.Nil
			input.Settings = content.SiteSEO{Description: "Durable"}
		}
		before := commits.Load()
		result, err := wrapped.WriteSEOOperation(ctx, OperationAuthority(owner), op, target, expected, input)
		if !errors.Is(err, ErrWriteOutcomeUnknown) || !errors.Is(err, navigationCommitAckLost) || result.Data != nil || result.Release.Committed() || commits.Load() != before+1 {
			t.Fatal("SEO unknown COMMIT exposed or replayed a result", op, err, commits.Load())
		}
		switch op {
		case "saveEditorialSEO":
			status, e := s.ContentStatus(ctx, contractSite, item.ContentID)
			must(e)
			if status.Version != 2 || status.DraftRevision != 2 {
				t.Fatal("lost ack duplicated SEO revision")
			}
		case "setArticleSEOFocus":
			focus, e := s.ArticleSEOFocus(ctx, contractSite, item.ContentID, owner.ActorID)
			must(e)
			if focus.Version != 1 {
				t.Fatal("lost ack duplicated focus save")
			}
			var count int
			must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM audit_entries WHERE site_id=? AND content_id=? AND action='article.seo_focus.updated'"), s.id(contractSite), s.id(item.ContentID)).Scan(&count))
			if count != 1 {
				t.Fatal("lost ack duplicated native focus audit")
			}
		case "setSiteSEOSettings":
			settings, e := s.SiteSEOSettings(ctx, contractSite)
			must(e)
			if settings.Version != 1 {
				t.Fatal("lost ack duplicated site settings")
			}
			var generation int64
			must(s.db.QueryRowContext(ctx, s.bind("SELECT generation FROM dependency_generations WHERE site_id=? AND scope='settings' AND scope_key=''"), s.id(contractSite)).Scan(&generation))
			if generation != 1 {
				t.Fatal("lost ack duplicated settings invalidation")
			}
		}
		retry, e := s.WriteSEOOperation(ctx, OperationAuthority(owner), op, target, expected, input)
		must(e)
		if !retry.Conflict || retry.Changed {
			t.Fatal("stale retry replayed unknown SEO write", op)
		}
	}
}

func TestSiteSEOConcurrentFirstSaveContract(t *testing.T) {
	parent, s, _, _ := contractStore(t, false)
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	owner := analyticsOperationSession(t, s, contractSite, "seo-first-admin", UserGrant{Role: "admin"}, true)
	nativeReady, delegatedReady := make(chan struct{}), make(chan struct{})
	nativeGo, delegatedGo := make(chan struct{}), make(chan struct{})
	var arrivals atomic.Int32
	s.provisionHook = func(point string) error {
		if point != "site-seo:before-first-insert" {
			return nil
		}
		ready, resume := nativeReady, nativeGo
		if arrivals.Add(1) == 2 {
			ready, resume = delegatedReady, delegatedGo
		}
		close(ready)
		select {
		case <-resume:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	wait := func(ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-ctx.Done():
			t.Fatal("SEO first-save barrier did not finish")
		}
	}
	nativeResult := make(chan error, 1)
	go func() {
		_, err := s.SetSiteSEOSettings(ctx, contractSite, 0, content.SiteSEO{Description: "Native winner"})
		nativeResult <- err
	}()
	wait(nativeReady)
	type response struct {
		result SEOWriteResult
		err    error
	}
	delegatedResult := make(chan response, 1)
	go func() {
		result, err := s.WriteSEOOperation(ctx, OperationAuthority(owner), "setSiteSEOSettings", uuid.Nil, 0, SEOWriteInput{Settings: content.SiteSEO{Description: "Delegated loser"}})
		delegatedResult <- response{result, err}
	}()
	wait(delegatedReady)
	close(nativeGo)
	select {
	case err := <-nativeResult:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("native first save did not finish")
	}
	close(delegatedGo)
	var reply response
	select {
	case reply = <-delegatedResult:
	case <-ctx.Done():
		t.Fatal("delegated first save did not finish")
	}
	s.provisionHook = nil
	if reply.err != nil || !reply.result.Conflict || reply.result.Version != 1 || reply.result.Changed {
		t.Fatal("concurrent site SEO first save lost fenced native CAS", reply.err)
	}
	if err := s.FenceOperationRelease(ctx, reply.result.Release); err != nil {
		t.Fatal(err)
	}
	current, err := s.SiteSEOSettings(ctx, contractSite)
	if err != nil || current.Version != 1 || current.Settings.Description != "Native winner" {
		t.Fatal("conflicting first save replaced native settings", err)
	}
}
