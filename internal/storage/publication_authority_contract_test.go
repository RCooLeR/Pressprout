package storage

import (
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPublicationDelegatedAuthorityContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	now := time.Now().UTC().Truncate(time.Second)
	s.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	admin := analyticsOperationSession(t, s, contractSite, "publication-admin", UserGrant{Role: "admin"}, true)
	publisher := analyticsOperationSession(t, s, contractSite, "publication-owner", UserGrant{Role: "publisher"}, false)
	reviewer := analyticsOperationSession(t, s, contractSite, "publication-reviewer", UserGrant{Role: "publisher"}, false)
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "publication", Key: "article", Label: "Article"}))
	makeDraft := func(title string) Snapshot {
		t.Helper()
		item, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, ContentID: uuid.New(), OwnerID: admin.ActorID, EditorID: admin.ActorID, Locale: "en", Title: title, Body: []byte(`[]`)})
		must(err)
		return item
	}
	reviewed, other, expiryTarget := makeDraft("Review"), makeDraft("Other"), makeDraft("Expiry")
	policy := PersonalKeyPolicy{Operations: []string{"publish"}, Scope: PersonalKeyScope{ContentID: &reviewed.ContentID}, ExpiresAt: now.Add(30 * time.Minute)}
	issued, err := s.CreatePersonalKey(ctx, publisher, "One target", policy)
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: publisher.ActorID, ExpectedEpoch: publisher.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: "publish"}
	input := PublicationOperationInput{ContentID: reviewed.ContentID, ExpectedVersion: reviewed.Version, HostID: contractHost, Revision: reviewed.Revision, Path: "/en/reviewed-public", Visibility: "public"}
	wrong := input
	wrong.ContentID = other.ContentID
	if _, err = s.WritePublicationOperation(ctx, key, "publish", wrong); !errors.Is(err, ErrNotFound) {
		t.Fatalf("object bound key accessed other target: %v", err)
	}
	_, err = s.SubmitEditorialReview(ctx, EditorialReviewRequest{SiteID: contractSite, ContentID: reviewed.ContentID, ActorID: admin.ActorID, ReviewerID: reviewer.ActorID, Revision: reviewed.Revision, ExpectedVersion: reviewed.Version})
	must(err)
	if _, err = s.WritePublicationOperation(ctx, key, "publish", input); !errors.Is(err, ErrReviewRequired) {
		t.Fatalf("unapproved revision published: %v", err)
	}
	_, err = s.DecideEditorialReview(ctx, EditorialReviewDecision{SiteID: contractSite, ContentID: reviewed.ContentID, ActorID: reviewer.ActorID, Revision: reviewed.Revision, ExpectedVersion: 1, Decision: "approved"})
	must(err)
	result, err := s.WritePublicationOperation(ctx, key, "publish", input)
	must(err)
	if result.Revision != reviewed.Revision {
		t.Fatal("approved revision changed")
	}
	public, _, err := s.ResolvePublic(ctx, contractSite, contractHost, input.Path)
	must(err)
	if public.Revision != reviewed.Revision {
		t.Fatal("delegated public publication missing")
	}
	config, err := s.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("publication-audit")))
	must(err)
	oauth := issueAnalyticsOAuth(t, ctx, s, publisher, config, "admin:write", "publish")
	delegated, err := s.LookupRemoteMCPOperation(ctx, oauth.authority, "publish")
	must(err)
	otherInput := PublicationOperationInput{ContentID: other.ContentID, ExpectedVersion: other.Version, HostID: contractHost, Revision: other.Revision, Path: "/en/oauth-public", Visibility: "public"}
	_, err = s.WritePublicationOperation(ctx, delegated, "publish", otherInput)
	must(err)
	var actor uuid.UUID
	err = s.db.QueryRowContext(ctx, s.bind("SELECT actor_id FROM audit_entries WHERE site_id=? AND content_id=? AND action='content.published'"), s.id(contractSite), s.id(other.ContentID)).Scan(&actor)
	must(err)
	if actor != publisher.ActorID {
		t.Fatal("OAuth publication audit actor changed")
	}
	expireInput := PublicationOperationInput{ContentID: expiryTarget.ContentID, ExpectedVersion: expiryTarget.Version, HostID: contractHost, Revision: expiryTarget.Revision, Path: "/en/expiry", Visibility: "public"}
	s.provisionHook = func(point string) error {
		if point == "publication-operation:before-commit" {
			now = now.Add(16 * time.Minute)
		}
		return nil
	}
	_, err = s.WritePublicationOperation(ctx, delegated, "publish", expireInput)
	s.provisionHook = nil
	now = now.Add(-16 * time.Minute)
	if !errors.Is(err, ErrEditorialCredentials) {
		t.Fatalf("expired grant committed: %v", err)
	}
	state, err := s.ContentStatus(ctx, contractSite, expiryTarget.ContentID)
	must(err)
	if state.Version != expiryTarget.Version || state.PublishedRevision != nil {
		t.Fatal("expired publication mutated article")
	}
	_, err = s.SetManagedSiteUserGrant(ctx, contractSite, admin.ActorID, publisher.ActorID, 1, UserGrant{Role: "editor"})
	must(err)
	input.ExpectedVersion = result.Access.Status.Version
	if _, err = s.WritePublicationOperation(ctx, key, "publish", input); !errors.Is(err, ErrForbidden) && !errors.Is(err, ErrEditorialCredentials) {
		t.Fatalf("demoted owner retained publish: %v", err)
	}
	state, err = s.ContentStatus(ctx, contractSite, reviewed.ContentID)
	must(err)
	if state.Version != result.Access.Status.Version {
		t.Fatal("demoted owner changed article")
	}
}
