package storage

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestScheduleAuthorityReviewAndExpiry(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	now := time.Now().UTC().Truncate(time.Second)
	s.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	admin := analyticsOperationSession(t, s, contractSite, "schedule-admin", UserGrant{Role: "admin"}, true)
	publisher := analyticsOperationSession(t, s, contractSite, "schedule-owner", UserGrant{Role: "publisher"}, false)
	reviewer := analyticsOperationSession(t, s, contractSite, "schedule-reviewer", UserGrant{Role: "publisher"}, false)
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "schedule", Key: "article", Label: "Article"}))
	draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, ContentID: uuid.New(), OwnerID: admin.ActorID, EditorID: admin.ActorID, Locale: "en", Title: "Review", Body: []byte(`[]`)})
	must(err)
	issued, err := s.CreatePersonalKey(ctx, publisher, "Schedule", PersonalKeyPolicy{Operations: []string{"schedule"}, Scope: PersonalKeyScope{ContentID: &draft.ContentID}, ExpiresAt: now.Add(10 * time.Minute)})
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: publisher.ActorID, ExpectedEpoch: publisher.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: "schedule"}
	input := ScheduleInput{PublishInput: PublishInput{PublicationChange: PublicationChange{ExpectedVersion: draft.Version}, HostID: contractHost, Revision: draft.Revision, Path: "/en/scheduled-key", Visibility: "private"}, DueAt: now.Add(5 * time.Minute), Timezone: "UTC"}
	_, err = s.SubmitEditorialReview(ctx, EditorialReviewRequest{SiteID: contractSite, ContentID: draft.ContentID, ActorID: admin.ActorID, ReviewerID: reviewer.ActorID, Revision: draft.Revision, ExpectedVersion: draft.Version})
	must(err)
	if _, err = s.WriteScheduleOperation(ctx, key, "schedule", draft.ContentID, input, 0); !errors.Is(err, ErrReviewRequired) {
		t.Fatalf("unapproved revision accepted: %v", err)
	}
	_, err = s.DecideEditorialReview(ctx, EditorialReviewDecision{SiteID: contractSite, ContentID: draft.ContentID, ActorID: reviewer.ActorID, Revision: draft.Revision, ExpectedVersion: 1, Decision: "approved"})
	must(err)
	original := now
	s.provisionHook = func(point string) error {
		if point == "schedule-operation:before-commit" {
			now = original.Add(11 * time.Minute)
		}
		return nil
	}
	_, err = s.WriteScheduleOperation(ctx, key, "schedule", draft.ContentID, input, 0)
	s.provisionHook = nil
	now = original
	if !errors.Is(err, ErrEditorialCredentials) {
		t.Fatalf("expired key committed: %v", err)
	}
	if _, err = s.PublicationSchedule(ctx, contractSite, draft.ContentID); !errors.Is(err, ErrNotFound) {
		t.Fatal("expired operation left schedule", err)
	}
	scheduled, err := s.WriteScheduleOperation(ctx, key, "schedule", draft.ContentID, input, 0)
	must(err)
	if scheduled.Schedule.ActorID != publisher.ActorID || scheduled.Schedule.Generation != 1 {
		t.Fatal("wrong scheduled actor or generation")
	}
	_, err = s.RevokePersonalKey(ctx, publisher, issued.Key.ID, 1)
	must(err)
	now = original.Add(6 * time.Minute)
	done, err := s.RunSchedule(ctx, contractSite)
	must(err)
	if done.State != "completed" || done.ActorID != publisher.ActorID {
		t.Fatal("revoked credential canceled native schedule")
	}
}
