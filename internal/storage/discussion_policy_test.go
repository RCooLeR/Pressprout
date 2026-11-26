package storage

import (
	"crypto/sha256"
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestDiscussionPolicyContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site, typ, actor := uuid.New(), uuid.New(), uuid.New()
	if err := store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "contract", Key: "policy", Label: "Discussion policy"}); err != nil {
		t.Fatal(err)
	}
	draft := CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en",
		Title: "Discussion policy", Body: []byte("[]")}
	native, err := store.CreateDraft(ctx, draft)
	if err != nil {
		t.Fatal(err)
	}
	expect := func(id uuid.UUID, want DiscussionPolicy) {
		t.Helper()
		if got, err := store.GetDiscussionPolicy(ctx, site, id); err != nil || got != want {
			t.Fatalf("policy = %+v, %v, want %+v", got, err, want)
		}
	}
	expect(native.ContentID, DiscussionPolicy{})
	change := DiscussionPolicyChange{SiteID: site, ContentID: native.ContentID, ActorID: actor, CommentsOpen: true}
	if got, err := store.SetDiscussionPolicy(ctx, change); err != nil || got != (DiscussionPolicy{CommentsOpen: true, Version: 1}) {
		t.Fatalf("opening native edition: %+v, %v", got, err)
	}
	if _, err := store.SetDiscussionPolicy(ctx, change); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale first-write version: %v", err)
	}
	change.ExpectedVersion, change.CommentsOpen = 1, false
	if got, err := store.SetDiscussionPolicy(ctx, change); err != nil || got != (DiscussionPolicy{Version: 2}) {
		t.Fatalf("closing native edition: %+v, %v", got, err)
	}
	after, err := store.ContentStatus(ctx, site, native.ContentID)
	if err != nil || after.Version != native.Version || after.DraftRevision != native.Revision {
		t.Fatalf("policy changed native article editorial state: %+v, %v", after, err)
	}
	var auditedActor uuid.UUID
	var previous, open bool
	err = store.db.QueryRowContext(ctx, store.bind(`SELECT actor_id,previous_comments_open,comments_open FROM discussion_policy_audit
		WHERE site_id=? AND content_id=? AND version=2`), store.id(site), store.id(native.ContentID)).Scan(&auditedActor, &previous, &open)
	if err != nil || auditedActor != actor || !previous || open {
		t.Fatalf("policy audit: actor=%v previous=%v open=%v err=%v", auditedActor, previous, open, err)
	}

	item := WordPressImportInput{SourceKey: "policy-contract", ExternalID: 10, GroupKey: "editions",
		Fingerprint: sha256.Sum256([]byte("en")), Draft: draft}
	imported, err := store.ImportWordPressItem(ctx, item)
	if err != nil {
		t.Fatal(err)
	}
	translation := item
	translation.ExternalID, translation.Draft.Locale = 11, "fr"
	translation.Fingerprint = sha256.Sum256([]byte("fr"))
	otherEdition, err := store.ImportWordPressItem(ctx, translation)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := DiscussionSnapshot{SiteID: site, SourceKey: item.SourceKey, ExternalID: item.ExternalID}
	apply := func(status string, want DiscussionPolicy) {
		t.Helper()
		snapshot.CommentStatus = status
		if _, err := store.ImportDiscussion(ctx, snapshot); err != nil {
			t.Fatal(err)
		}
		expect(imported.ContentID, want)
	}
	apply("closed", DiscussionPolicy{Version: 1})
	apply("open", DiscussionPolicy{CommentsOpen: true, Version: 2})
	apply("open", DiscussionPolicy{CommentsOpen: true, Version: 2})
	change.ContentID, change.ExpectedVersion, change.CommentsOpen = imported.ContentID, 2, true
	if got, err := store.SetDiscussionPolicy(ctx, change); err != nil || got != (DiscussionPolicy{CommentsOpen: true, Version: 3}) {
		t.Fatalf("saving inherited policy as an editor decision: %+v, %v", got, err)
	}
	apply("closed", DiscussionPolicy{CommentsOpen: true, Version: 3})
	expect(otherEdition.ContentID, DiscussionPolicy{})
	change.SiteID = uuid.New()
	if _, err := store.SetDiscussionPolicy(ctx, change); !errors.Is(err, ErrNotFound) {
		t.Fatalf("policy crossed sites: %v", err)
	}
}
