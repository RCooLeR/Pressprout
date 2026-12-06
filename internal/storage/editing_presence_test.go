package storage

import (
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestValidEditingPath(t *testing.T) {
	for path, valid := range map[string]bool{
		"title": true, "slug": true, "article": true, "block:intro-1_a": true,
		"value:0193c1aa-0000-7000-8000-000000000001": true,
		"": false, "body": false, "block:": false, "block:a b": false, "value:intro": false,
		"value:0193C1AA-0000-7000-8000-000000000001": false, "block:" + strings.Repeat("a", 65): false,
	} {
		if ValidEditingPath(path) != valid {
			t.Errorf("ValidEditingPath(%q) = %t", path, !valid)
		}
	}
}

// TestEditingPresenceContract covers presence, soft locks, take-over, exclusive editing, the
// actor of key saves and the downgrade guard on every engine.
func TestEditingPresenceContract(t *testing.T) {
	ctx, s, engine, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	clock := time.Now().UTC().Truncate(time.Second)
	var clockMu sync.Mutex
	s.now = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return clock
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		clock = clock.Add(d)
		clockMu.Unlock()
	}
	site, typ := uuid.New(), uuid.New()
	olena := analyticsOperationSession(t, s, site, "olena", UserGrant{Role: "admin"}, true)
	andrii := analyticsOperationSession(t, s, site, "andrii", UserGrant{Role: "editor"}, false)
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "contract", Key: "article", Label: "Article"}))
	draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: olena.ActorID, EditorID: olena.ActorID, Locale: "en", Title: "Hours", Slug: "hours", Body: []byte(`[]`)})
	must(err)
	session := func(a EditorialAuthority) EditingSession {
		return EditingSession{SiteID: site, ContentID: draft.ContentID, ActorID: a.ActorID, Digest: a.SessionDigest}
	}
	state := func() EditingState {
		t.Helper()
		states, err := s.EditingStates(ctx, site, []uuid.UUID{draft.ContentID, uuid.New()})
		must(err)
		if len(states) != 1 {
			t.Fatalf("states for one article = %d", len(states))
		}
		return states[draft.ContentID]
	}

	first, err := s.JoinEditing(ctx, session(olena))
	must(err)
	second, err := s.JoinEditing(ctx, session(andrii))
	must(err)
	if first.Name != "olena" || first.Kind != EditingDesk || first.ExpiresAt.Sub(clock) != EditingPresenceLease {
		t.Fatalf("joined presence = %+v", first)
	}
	if _, err := s.JoinEditing(ctx, EditingSession{SiteID: uuid.New(), ContentID: draft.ContentID, ActorID: olena.ActorID, Digest: olena.SessionDigest}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("join from another site: %v", err)
	}
	current := state()
	if current.Version != 1 || current.DraftRevision != 1 || current.EditorName != "olena" || current.Locale != "en" || len(current.Presence) != 2 {
		t.Fatalf("state after join = %+v", current)
	}

	// Focus is a place, never a value; a foreign session cannot move another tab.
	_, err = s.TouchEditing(ctx, session(olena), first.PresenceID, "block:intro")
	must(err)
	if _, err := s.TouchEditing(ctx, session(andrii), first.PresenceID, "title"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign heartbeat: %v", err)
	}
	if _, err := s.TouchEditing(ctx, session(olena), first.PresenceID, "body"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid focus: %v", err)
	}
	for _, p := range state().Presence {
		if p.PresenceID == first.PresenceID && p.Focus != "block:intro" {
			t.Fatalf("focus = %q", p.Focus)
		}
	}

	// Soft locks: held, refused, taken over, one place per tab besides the article.
	lock, err := s.TakeEditingLock(ctx, session(olena), first.PresenceID, "block:intro", false)
	must(err)
	if lock.TakenFrom != nil || lock.ExpiresAt.Sub(clock) != EditingLockLease {
		t.Fatalf("first lock = %+v", lock)
	}
	var held *EditingLockHeld
	_, err = s.TakeEditingLock(ctx, session(andrii), second.PresenceID, "block:intro", false)
	if !errors.As(err, &held) || held.Holder.Name != "olena" || held.Lock.PresenceID != first.PresenceID {
		t.Fatalf("held lock: %v %+v", err, held)
	}
	taken, err := s.TakeEditingLock(ctx, session(andrii), second.PresenceID, "block:intro", true)
	must(err)
	if taken.TakenFrom == nil || *taken.TakenFrom != first.PresenceID {
		t.Fatalf("take-over = %+v", taken)
	}
	locks := state().Locks
	if len(locks) != 1 || locks[0].PresenceID != second.PresenceID || locks[0].TakenFrom == nil || *locks[0].TakenFrom != first.PresenceID {
		t.Fatalf("locks after take-over = %+v", locks)
	}
	// Renewing keeps the take-over record so the previous holder can still be told.
	renewed, err := s.TakeEditingLock(ctx, session(andrii), second.PresenceID, "block:intro", false)
	must(err)
	if renewed.TakenFrom == nil {
		t.Fatal("renewal dropped the take-over record")
	}
	_, err = s.TakeEditingLock(ctx, session(andrii), second.PresenceID, "slug", false)
	must(err)
	_, err = s.TakeEditingLock(ctx, session(andrii), second.PresenceID, EditingArticlePath, false)
	must(err)
	locks = state().Locks
	if len(locks) != 2 || locks[0].Path != EditingArticlePath || locks[1].Path != "slug" {
		t.Fatalf("one soft place per tab: %+v", locks)
	}
	must(s.ReleaseEditingLock(ctx, session(olena), second.PresenceID, "slug"))
	if len(state().Locks) != 2 {
		t.Fatal("another session released a place")
	}
	must(s.ReleaseEditingLock(ctx, session(andrii), second.PresenceID, "slug"))
	must(s.ReleaseEditingLock(ctx, session(andrii), second.PresenceID, EditingArticlePath))
	if len(state().Locks) != 0 {
		t.Fatalf("released locks remain: %+v", state().Locks)
	}

	// An expired lock is free without a take-over; an expired presence must join again.
	_, err = s.TakeEditingLock(ctx, session(olena), first.PresenceID, "title", false)
	must(err)
	advance(EditingLockLease + time.Second)
	_, err = s.TouchEditing(ctx, session(andrii), second.PresenceID, "")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("heartbeat after the presence lease: %v", err)
	}
	second, err = s.JoinEditing(ctx, session(andrii))
	must(err)
	free, err := s.TakeEditingLock(ctx, session(andrii), second.PresenceID, "title", false)
	must(err)
	if free.TakenFrom != nil {
		t.Fatalf("an expired place counted as a take-over: %+v", free)
	}
	if current = state(); len(current.Presence) != 1 || current.Presence[0].PresenceID != second.PresenceID {
		t.Fatalf("expired presence still listed: %+v", current.Presence)
	}
	first, err = s.JoinEditing(ctx, session(olena))
	must(err)

	// A hold whose tab vanished without leaving is free before the hold's own lease ends.
	_, err = s.TakeEditingLock(ctx, session(olena), first.PresenceID, "slug", false)
	must(err)
	advance(EditingPresenceLease - 15*time.Second)
	_, err = s.TouchEditing(ctx, session(andrii), second.PresenceID, "")
	must(err)
	advance(16 * time.Second)
	vanished, err := s.TakeEditingLock(ctx, session(andrii), second.PresenceID, "slug", false)
	must(err)
	if vanished.TakenFrom != nil {
		t.Fatalf("a vanished holder counted as a take-over: %+v", vanished)
	}
	first, err = s.JoinEditing(ctx, session(olena))
	must(err)

	// A session keeps at most eight tabs per article.
	for range maxEditingTabsPerSession + 2 {
		_, err = s.JoinEditing(ctx, session(olena))
		must(err)
	}
	tabs := 0
	for _, p := range state().Presence {
		if p.ActorID == olena.ActorID {
			tabs++
		}
	}
	if tabs != maxEditingTabsPerSession {
		t.Fatalf("tabs of one session = %d", tabs)
	}
	first, err = s.JoinEditing(ctx, session(olena))
	must(err)

	// Exclusive editing: the server refuses other accounts while the article is held.
	settings, err := s.EditingSettings(ctx, site)
	if err != nil || settings != (EditingSettings{}) {
		t.Fatalf("default settings = %+v %v", settings, err)
	}
	settings, err = s.SetEditingSettings(ctx, site, 0, true)
	must(err)
	if settings != (EditingSettings{Version: 1, Exclusive: true}) {
		t.Fatalf("saved settings = %+v", settings)
	}
	if stale, err := s.SetEditingSettings(ctx, site, 0, false); !errors.Is(err, ErrConflict) || stale.Version != 1 {
		t.Fatalf("stale settings: %+v %v", stale, err)
	}
	_, err = s.TakeEditingLock(ctx, session(olena), first.PresenceID, EditingArticlePath, false)
	must(err)
	save := func(editor uuid.UUID) error {
		status, err := s.ContentStatus(ctx, site, draft.ContentID)
		must(err)
		_, err = s.SaveDraft(ctx, SaveDraftInput{ContentID: draft.ContentID, TypeID: typ, EditorID: editor, ExpectedVersion: status.Version, Title: "Hours", Slug: "hours", Body: []byte(`[]`)})
		return err
	}
	if err := save(andrii.ActorID); !errors.Is(err, ErrEditingLocked) {
		t.Fatalf("save by another account while held: %v", err)
	}
	must(save(olena.ActorID))
	if current = state(); current.DraftRevision != 2 || current.EditorID != olena.ActorID {
		t.Fatalf("holder save = %+v", current)
	}
	must(s.LeaveEditing(ctx, session(olena), first.PresenceID))
	must(save(andrii.ActorID))
	if current = state(); current.DraftRevision != 3 || current.EditorName != "andrii" {
		t.Fatalf("save after the holder left = %+v", current)
	}

	// An integration key save lists the key as the actor of its revision.
	policy := PersonalKeyPolicy{Capabilities: []string{"content"}, ExpiresAt: clock.Add(30 * time.Minute)}
	issued, err := s.CreatePersonalKey(ctx, olena, "Newsroom bot", policy)
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := EditorialAuthority{Kind: EditorialPersonalKey, SiteID: site, ActorID: olena.ActorID, ExpectedEpoch: olena.ExpectedEpoch,
		KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: PersonalKeySave}
	if _, err := s.SetEditingSettings(ctx, site, 1, false); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		status, err := s.ContentStatus(ctx, site, draft.ContentID)
		must(err)
		_, err = s.SaveEditorialDraft(ctx, key, EditorialDraftChange{ContentID: draft.ContentID, ExpectedVersion: status.Version, Title: "Hours", Slug: "hours", Body: []byte(`[]`)})
		must(err)
	}
	current = state()
	var bot []EditingPresence
	for _, p := range current.Presence {
		if p.Kind == EditingKey {
			bot = append(bot, p)
		}
	}
	if len(bot) != 1 || bot[0].Client != "Newsroom bot" || bot[0].SavedRevision != current.DraftRevision || bot[0].Name != "olena" || bot[0].Focus != "" {
		t.Fatalf("key actor = %+v (revision %d)", bot, current.DraftRevision)
	}
	advance(EditingSaveLease + time.Second)
	for _, p := range state().Presence {
		if p.Kind == EditingKey {
			t.Fatal("a key stays listed after its save lease")
		}
	}

	// Trashed articles take no presence.
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE content_items SET trashed=TRUE WHERE content_id=?"), s.id(draft.ContentID))
	must(err)
	if _, err := s.JoinEditing(ctx, session(olena)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("join a trashed article: %v", err)
	}
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE content_items SET trashed=FALSE WHERE content_id=?"), s.id(draft.ContentID))
	must(err)

	// A retained exclusive setting blocks the downgrade; once off, the tables go and return.
	_, err = s.SetEditingSettings(ctx, site, 2, true)
	must(err)
	source, err := newCoreMigrationSource(engine)
	must(err)
	defer source.Close()
	run := func(version uint, read func(uint) (io.ReadCloser, string, error)) error {
		t.Helper()
		body, _, err := read(version)
		must(err)
		defer body.Close()
		statement, err := io.ReadAll(body)
		must(err)
		if engine != PostgreSQL && strings.HasPrefix(string(statement), "-- require") {
			return (mysqlMigrationDriver{db: s.db, ctx: ctx}).Run(strings.NewReader(string(statement)))
		}
		_, err = s.db.ExecContext(ctx, string(statement))
		return err
	}
	must(run(333, source.ReadDown))
	must(run(332, source.ReadDown))
	var exists bool
	err = s.db.QueryRowContext(ctx, s.bind("SELECT EXISTS (SELECT 1 FROM editing_presence)")).Scan(&exists)
	if err == nil || !missingTable(err) {
		t.Fatalf("presence table after its downgrade: %v", err)
	}
	if err := run(331, source.ReadDown); err == nil || !strings.Contains(err.Error(), "retained exclusive editing settings require a verified pre-update backup") {
		t.Fatalf("downgrade with exclusive editing on: %v", err)
	}
	_, err = s.SetEditingSettings(ctx, site, 3, false)
	must(err)
	must(run(331, source.ReadDown))
	if _, err := s.EditingSettings(ctx, site); err == nil || !missingTable(err) {
		t.Fatalf("settings table after its downgrade: %v", err)
	}
	for _, version := range []uint{331, 332, 333} {
		must(run(version, source.ReadUp))
	}
	if settings, err := s.EditingSettings(ctx, site); err != nil || settings != (EditingSettings{}) {
		t.Fatalf("settings after upgrade = %+v %v", settings, err)
	}
	if _, err := s.JoinEditing(ctx, session(olena)); err != nil {
		t.Fatalf("join after upgrade: %v", err)
	}
	if err := s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*)>0 FROM editing_presence WHERE content_id=?"), s.id(draft.ContentID)).Scan(&exists); err != nil || !exists {
		t.Fatalf("presence after upgrade: %t %v", exists, err)
	}
}
