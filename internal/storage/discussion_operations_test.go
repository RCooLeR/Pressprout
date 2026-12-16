package storage

import (
	"crypto/sha256"
	"errors"
	"github.com/google/uuid"
	"testing"
	"time"
)

func TestDiscussionOperationsContract(t *testing.T) {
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
			t.Fatal("discussion authority unexpectedly accepted")
		}
	}
	admin := analyticsOperationSession(t, s, contractSite, "discussion-admin", UserGrant{Role: "admin"}, true)
	typ := uuid.New()
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: typ, Namespace: "contract", Key: "delegated-discussion", Label: "Discussion"}))
	input := WordPressImportInput{SourceKey: "delegated-discussion", ExternalID: 1, GroupKey: "thread", Fingerprint: sha256.Sum256([]byte("thread")), Draft: CreateDraftInput{SiteID: contractSite, TypeID: typ, OwnerID: admin.ActorID, EditorID: admin.ActorID, Locale: "en", Title: "Thread", Body: []byte("[]")}}
	article, err := s.ImportWordPressItem(ctx, input)
	must(err)
	input.ExternalID = 2
	input.Draft.Locale = "uk"
	other, err := s.ImportWordPressItem(ctx, input)
	must(err)
	parent := DiscussionSourceComment{ExternalID: 10, Status: DiscussionApproved, Kind: DiscussionCommentKind, AuthorName: "Parent", Body: "Parent body", CreatedAt: now.Add(-time.Hour)}
	child := DiscussionSourceComment{ExternalID: 11, ParentExternalID: 10, Status: DiscussionPending, Kind: DiscussionCommentKind, AuthorName: "Visitor", Body: "Private pending body", CreatedAt: now}
	_, err = s.ImportDiscussion(ctx, DiscussionSnapshot{SiteID: contractSite, SourceKey: input.SourceKey, ExternalID: 1, Comments: []DiscussionSourceComment{parent, child}})
	must(err)
	comment := discussionCommentID(article.ContentID, 11)
	moderator := analyticsOperationSession(t, s, contractSite, "discussion-moderator", UserGrant{Role: agentRole(t, s, contractSite, "editor"), Locale: "en"}, false)
	translator := analyticsOperationSession(t, s, contractSite, "discussion-reader", UserGrant{Role: "translator", Locale: "en"}, false)
	// WordPress comment IDs are unique across all articles from the same site.
	otherChild := child
	otherChild.ExternalID, otherChild.ParentExternalID = 12, 0
	_, err = s.ImportDiscussion(ctx, DiscussionSnapshot{SiteID: contractSite, SourceKey: input.SourceKey, ExternalID: 2, Comments: []DiscussionSourceComment{otherChild}})
	must(err)
	queue, proof, err := s.PendingDiscussion(ctx, OperationAuthority(moderator), DiscussionQuery{Limit: 1})
	must(err)
	must(s.FenceOperationRelease(ctx, proof))
	if len(queue.Comments) != 1 || queue.Comments[0].ID != comment || queue.Comments[0].ContentID != article.ContentID || queue.Next != nil {
		t.Fatal("pending queue did not filter by locale and status before paging")
	}
	all, _, err := s.PendingDiscussion(ctx, OperationAuthority(admin), DiscussionQuery{Limit: 1})
	must(err)
	if len(all.Comments) != 1 || all.Next == nil {
		t.Fatal("missing pending continuation")
	}
	last, _, err := s.PendingDiscussion(ctx, OperationAuthority(admin), DiscussionQuery{After: all.Next})
	must(err)
	if len(last.Comments) != 1 || last.Comments[0].ContentID == all.Comments[0].ContentID || last.Next != nil {
		t.Fatal("pending continuation skipped or repeated an article")
	}
	_, _, err = s.PendingDiscussion(ctx, OperationAuthority(translator), DiscussionQuery{})
	denied(err)
	for _, op := range []string{"listDiscussion", "getDiscussionPolicy", "setDiscussionPolicy", "moderateDiscussion"} {
		release, err := s.PrepareDiscussionOperation(ctx, OperationAuthority(moderator), op, article.ContentID)
		must(err)
		must(s.FenceOperationRelease(ctx, release))
		_, err = s.PrepareDiscussionOperation(ctx, OperationAuthority(moderator), op, other.ContentID)
		denied(err)
		_, err = s.PrepareDiscussionOperation(ctx, OperationAuthority(translator), op, article.ContentID)
		denied(err)
		_, err = s.PrepareDiscussionOperation(ctx, OperationAuthority{}, op, article.ContentID)
		denied(err)
	}
	for _, op := range []string{"getDiscussionSettings", "setDiscussionSettings"} {
		_, err = s.PrepareDiscussionOperation(ctx, OperationAuthority(moderator), op, uuid.Nil)
		denied(err)
	}
	policy := PersonalKeyPolicy{Capabilities: keyCapabilities([]string{"listDiscussion", "getDiscussionPolicy", "setDiscussionPolicy", "moderateDiscussion"}), Locale: "en", ExpiresAt: now.Add(time.Hour)}
	issued, err := s.CreatePersonalKey(ctx, moderator, "Scoped moderation", policy)
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: moderator.ActorID, ExpectedEpoch: moderator.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: "listDiscussion"}
	release, err := s.PrepareDiscussionOperation(ctx, key, key.Operation, article.ContentID)
	must(err)
	must(s.FenceOperationRelease(ctx, release))
	_, err = s.PrepareDiscussionOperation(ctx, key, key.Operation, other.ContentID)
	denied(err)
	wrong := key
	wrong.SiteID = uuid.New()
	_, err = s.PrepareDiscussionOperation(ctx, wrong, wrong.Operation, article.ContentID)
	denied(err)
	wrong = key
	wrong.ActorID = admin.ActorID
	_, err = s.PrepareDiscussionOperation(ctx, wrong, wrong.Operation, article.ContentID)
	denied(err)

	// An unrestricted owner's key narrowed to a language keeps to it.
	{
		issued, err := s.CreatePersonalKey(ctx, admin, "Language-isolated discussion", PersonalKeyPolicy{Capabilities: []string{"discussion"}, Locale: "en", ExpiresAt: now.Add(time.Hour)})
		must(err)
		_, digest, err := ParsePersonalKeyCredential(issued.Credential)
		must(err)
		isolated := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: admin.ActorID, ExpectedEpoch: admin.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: "listDiscussion"}
		allowed, err := s.PrepareDiscussionOperation(ctx, isolated, isolated.Operation, article.ContentID)
		must(err)
		must(s.FenceOperationRelease(ctx, allowed))
		_, err = s.PrepareDiscussionOperation(ctx, isolated, isolated.Operation, other.ContentID)
		denied(err)
	}
	key.Operation = "moderateDiscussion"
	change := OperationDiscussionChange{ContentID: article.ContentID, CommentID: comment, ExpectedVersion: 1, Status: DiscussionSpam}
	saved, err := s.WriteOperationDiscussion(ctx, key, key.Operation, change)
	must(err)
	if saved.Version != 2 || saved.Comment.Status != DiscussionSpam || !saved.Release.Committed() {
		t.Fatal("native moderation CAS was not retained")
	}
	must(s.FenceOperationRelease(ctx, saved.Release))
	stale, err := s.WriteOperationDiscussion(ctx, key, key.Operation, change)
	must(err)
	if !stale.Conflict || stale.Version != 2 || stale.Release.Committed() {
		t.Fatal("stale moderation committed")
	}
	for _, status := range []DiscussionStatus{DiscussionPostTrashed, "delete", ""} {
		change.Status = status
		_, err = s.WriteOperationDiscussion(ctx, key, key.Operation, change)
		if !errors.Is(err, ErrInvalid) {
			t.Fatal("unsupported transition accepted")
		}
	}
	change.Status = DiscussionApproved
	change.ExpectedVersion = 2
	s.provisionHook = func(point string) error {
		if point == "discussion-operation:before-commit" {
			now = now.Add(time.Hour)
		}
		return nil
	}
	_, err = s.WriteOperationDiscussion(ctx, key, key.Operation, change)
	denied(err)
	s.provisionHook = nil
	now = sharedMCPClock
	current, err := s.GetDiscussionComment(ctx, contractSite, article.ContentID, comment)
	must(err)
	if current.Version != 2 || current.Status != DiscussionSpam {
		t.Fatal("expired issuing credential committed moderation")
	}
	key.Operation = "setDiscussionPolicy"
	written, err := s.WriteOperationDiscussion(ctx, key, key.Operation, OperationDiscussionChange{ContentID: article.ContentID, ExpectedVersion: 0, CommentsOpen: true})
	must(err)
	if written.Policy.Version != 1 || !written.Policy.CommentsOpen {
		t.Fatal("policy result lost native value")
	}
	stale, err = s.WriteOperationDiscussion(ctx, key, key.Operation, OperationDiscussionChange{ContentID: article.ContentID, ExpectedVersion: 0})
	must(err)
	if !stale.Conflict || stale.Version != 1 {
		t.Fatal("policy CAS was not retained")
	}
	rate, err := s.WriteOperationDiscussion(ctx, OperationAuthority(admin), "setDiscussionSettings", OperationDiscussionChange{ExpectedVersion: 0, ClientLimit: 7, SiteLimit: 150})
	must(err)
	if rate.Settings.Version != 1 || rate.Settings.ClientLimit != 7 {
		t.Fatal("site limits CAS was not retained")
	}
	stale, err = s.WriteOperationDiscussion(ctx, OperationAuthority(admin), "setDiscussionSettings", OperationDiscussionChange{ExpectedVersion: 0, ClientLimit: 8, SiteLimit: 200})
	must(err)
	if !stale.Conflict || stale.Settings.Version != 1 {
		t.Fatal("settings CAS was not retained")
	}

	host := uuid.New()
	publicationStatus, err := s.ContentStatus(ctx, contractSite, article.ContentID)
	must(err)
	_, err = s.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: article.ContentID, ActorID: admin.ActorID, ExpectedVersion: publicationStatus.Version}, HostID: host, Revision: publicationStatus.DraftRevision, Path: "/en/delegated-thread", Visibility: "public"})
	must(err)
	_, err = s.ReadPublicDiscussionComment(ctx, contractSite, host, article.ContentID, comment)
	if !errors.Is(err, ErrNotFound) {
		t.Fatal("unapproved comment became public")
	}
	config, err := s.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("discussion-config")))
	must(err)
	oauth := issueAnalyticsOAuth(t, ctx, s, moderator, config, "listDiscussion", "moderateDiscussion")
	a, err := s.LookupRemoteMCPOperation(ctx, oauth.authority, "moderateDiscussion")
	must(err)
	_, err = s.PrepareDiscussionOperation(ctx, a, a.Operation, other.ContentID)
	denied(err)
	_, _, err = s.LookupRemoteMCPEditorial(ctx, oauth.authority, PersonalKeyArticle)
	denied(err)
	s.provisionHook = func(point string) error {
		if point == "discussion-operation:before-commit" {
			now = sharedMCPClock.Add(16 * time.Minute)
		}
		return nil
	}
	_, err = s.WriteOperationDiscussion(ctx, a, a.Operation, change)
	denied(err)
	s.provisionHook = nil
	now = sharedMCPClock
	current, err = s.GetDiscussionComment(ctx, contractSite, article.ContentID, comment)
	must(err)
	if current.Version != 2 {
		t.Fatal("expired OAuth grant committed moderation")
	}
	saved, err = s.WriteOperationDiscussion(ctx, a, a.Operation, change)
	must(err)
	must(s.FenceOperationRelease(ctx, saved.Release))
	public, err := s.ReadPublicDiscussionComment(ctx, contractSite, host, article.ContentID, comment)
	must(err)
	if public.Comment.Body != child.Body || public.Comment.ParentAuthor != parent.AuthorName {
		t.Fatal("approved comment public projection changed")
	}
	var audited uuid.UUID
	must(s.db.QueryRowContext(ctx, s.bind("SELECT actor_id FROM discussion_moderation_audit WHERE site_id=? AND content_id=? AND comment_id=? AND version=?"), s.id(contractSite), s.id(article.ContentID), s.id(comment), saved.Version).Scan(&audited))
	if audited != moderator.ActorID {
		t.Fatal("OAuth audit did not use real consenting actor")
	}
	must(s.VerifyRemoteMCPState(ctx))
	must(s.VerifyPersonalKeys(ctx))
	must(s.RevokeAgentConnection(ctx, moderator, oauth.id))
	denied(s.FenceOperationRelease(ctx, saved.Release))
	key.Operation = "listDiscussion"
	release, err = s.PrepareDiscussionOperation(ctx, key, key.Operation, article.ContentID)
	must(err)
	policy.ExpiresAt = now.Add(30 * time.Minute)
	_, err = s.ReducePersonalKey(ctx, moderator, key.KeyID, 1, policy)
	must(err)
	denied(s.FenceOperationRelease(ctx, release))
	key.Operation = "getDiscussionPolicy"
	key.KeyVersion = 2
	release, err = s.PrepareDiscussionOperation(ctx, key, key.Operation, article.ContentID)
	must(err)
	_, err = s.RevokePersonalKey(ctx, moderator, key.KeyID, 2)
	must(err)
	denied(s.FenceOperationRelease(ctx, release))
	release, err = s.PrepareDiscussionOperation(ctx, OperationAuthority(moderator), "listDiscussion", article.ContentID)
	must(err)
	_, err = s.SetManagedSiteUserGrant(ctx, contractSite, admin.ActorID, moderator.ActorID, 1, UserGrant{Role: "translator", Locale: "en"})
	must(err)
	denied(s.FenceOperationRelease(ctx, release))
	// A general operator token also loses access when its real parent is trashed.
	adminOAuth := issueAnalyticsOAuth(t, ctx, s, admin, config, "listDiscussion")
	a, err = s.LookupRemoteMCPOperation(ctx, adminOAuth.authority, "listDiscussion")
	must(err)
	release, err = s.PrepareDiscussionOperation(ctx, a, a.Operation, article.ContentID)
	must(err)
	status, err := s.ContentStatus(ctx, contractSite, article.ContentID)
	must(err)
	_, err = s.Trash(ctx, PublicationChange{SiteID: contractSite, ContentID: article.ContentID, ActorID: admin.ActorID, ExpectedVersion: status.Version})
	must(err)
	denied(s.FenceOperationRelease(ctx, release))
}
