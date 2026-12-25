package storage

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestTransferOwnerContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site, kind, id := uuid.New(), uuid.New(), uuid.New()
	check := func(err, want error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Fatalf("got %v, want %v", err, want)
		}
	}
	user := func(name, role, locale string) uuid.UUID {
		t.Helper()
		uid, err := store.CreateSiteUser(ctx, site, name, "fixture-verifier", UserGrant{Role: role, Locale: locale}, name == "operator")
		check(err, nil)
		return uid
	}
	operator := user("operator", "admin", "")
	writer := user("writer", "editor", "en")
	reviewer := user("reviewer", "publisher", "")
	check(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "contract", Key: "handover", Label: "Handover"}), nil)
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, ContentID: id, OwnerID: operator, EditorID: operator,
		Locale: "en", Title: "Story", Body: []byte("[]")})
	check(err, nil)
	transfer := TransferOwnerInput{PublicationChange: PublicationChange{SiteID: site, ContentID: id, ActorID: operator, ExpectedVersion: draft.Version}, OwnerID: uuid.New()}
	check(store.TransferOwner(ctx, transfer), ErrNotFound)
	transfer.OwnerID = user("localized", "editor", "uk")
	check(store.TransferOwner(ctx, transfer), ErrForbidden)
	transfer.OwnerID = writer
	transfer.ActorID = writer
	check(store.TransferOwner(ctx, transfer), ErrForbidden)
	transfer.ActorID = operator
	check(store.TransferOwner(ctx, transfer), nil)
	check(store.TransferOwner(ctx, transfer), ErrConflict)
	mine := func(actor uuid.UUID, count int) {
		t.Helper()
		page, err := store.ContentLibrary(ctx, ContentLibraryQuery{Scope: EditorialScope{SiteID: site, Reach: EverythingReach()}, Status: LibraryMine, ActorID: actor, Limit: 10})
		check(err, nil)
		if len(page.Items) != count {
			t.Fatalf("Mine: got %d, want %d", len(page.Items), count)
		}
	}
	mine(operator, 0)
	mine(writer, 1)
	original, err := store.GetRevision(ctx, id, kind, draft.Revision)
	check(err, nil)
	if original.EditorID != operator {
		t.Fatal("revision credit changed")
	}
	audit, err := store.AccountAudit(ctx, site, operator, AccountAuditQuery{UserID: writer}, 10)
	check(err, nil)
	if len(audit) != 1 || audit[0].Action != "account.content_transferred" || audit[0].ActorID != operator || !strings.Contains(string(audit[0].Details), id.String()) {
		t.Fatalf("unexpected audit: %+v", audit)
	}
	transfer.ExpectedVersion++
	transfer.OwnerID = operator
	_, err = store.SubmitEditorialReview(ctx, EditorialReviewRequest{SiteID: site, ContentID: id, ActorID: writer, ReviewerID: reviewer,
		Revision: draft.Revision, ExpectedVersion: transfer.ExpectedVersion})
	check(err, nil)
	check(store.TransferOwner(ctx, transfer), ErrConflict)
	mine(writer, 1)

	planned, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: operator, EditorID: operator, Locale: "en", Title: "Launch", Body: []byte("[]")})
	check(err, nil)
	change := PublicationChange{SiteID: site, ContentID: planned.ContentID, ActorID: operator, ExpectedVersion: planned.Version}
	scheduled, err := store.SchedulePublication(ctx, ScheduleInput{PublishInput: PublishInput{PublicationChange: change, HostID: contractHost, Revision: planned.Revision, Path: "/en/launch", Visibility: "public"}, DueAt: store.now().Add(time.Hour), Timezone: "UTC"})
	check(err, nil)
	status, err := store.ContentStatus(ctx, site, planned.ContentID)
	check(err, nil)
	change.ExpectedVersion = status.Version
	check(store.TransferOwner(ctx, TransferOwnerInput{PublicationChange: change, OwnerID: writer}), nil)
	retained, err := store.PublicationSchedule(ctx, site, planned.ContentID)
	check(err, nil)
	if retained.ID != scheduled.ID || retained.State != "pending" || retained.Generation != scheduled.Generation || !retained.DueAt.Equal(scheduled.DueAt) {
		t.Fatalf("schedule changed after transfer: %+v", retained)
	}
}
