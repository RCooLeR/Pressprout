package storage

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"net/netip"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
)

func TestPublicDiscussionLostCommitACKContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, kind, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "visitor", Key: "ack", Label: "ACK"}))
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "ACK", Slug: "ack", Body: []byte("[]")})
	must(err)
	_, err = store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}, HostID: host, Revision: draft.Revision, Path: "/ack", Visibility: "public"})
	must(err)
	_, err = store.SetDiscussionPolicy(ctx, DiscussionPolicyChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, CommentsOpen: true})
	must(err)
	connector, err := store.db.Driver().(driver.DriverContext).OpenConnector(dsn)
	must(err)
	var commits atomic.Int32
	wrapped, err := Open(ctx, engine, dsn)
	must(err)
	must(wrapped.db.Close())
	wrapped.db = sql.OpenDB(navigationAckConnector{Connector: connector, commits: &commits})
	defer wrapped.Close()
	input := DiscussionSubmission{SiteID: site, HostID: host, ContentID: draft.ContentID, RequestID: uuid.New(), AuthorName: "Visitor", Body: "One durable pending comment", ClientIP: netip.MustParseAddr("192.0.2.30")}
	if err := wrapped.SubmitDiscussion(ctx, input); !errors.Is(err, navigationCommitAckLost) || commits.Load() != 1 {
		t.Fatalf("lost ACK was swallowed or internally replayed: commits=%d err=%v", commits.Load(), err)
	}
	page, err := store.ListDiscussion(ctx, DiscussionQuery{SiteID: site, ContentID: draft.ContentID, Status: DiscussionPending})
	must(err)
	if len(page.Comments) != 1 {
		t.Fatal("actual COMMIT did not retain exactly one pending comment")
	}
	must(store.SubmitDiscussion(ctx, input))
	var receipts, total int
	must(store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM discussion_submission_receipts WHERE site_id=?"), store.id(site)).Scan(&receipts))
	must(store.db.QueryRowContext(ctx, store.bind("SELECT total FROM discussion_submission_limits WHERE site_id=?"), store.id(site)).Scan(&total))
	if receipts != 1 || total != 1 {
		t.Fatalf("replay duplicated receipt or quota: receipts=%d total=%d", receipts, total)
	}
	public, err := store.ReadPublicDiscussion(ctx, site, host, draft.ContentID, nil, 20)
	must(err)
	if len(public.Comments) != 0 {
		t.Fatal("pending lost-ACK comment became public")
	}
}
