package app

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Seed two editions so the restore contract detects both a lost approval and
// an approval accidentally inherited by a newer, still-pending revision.
func prepareReviewBackup(t *testing.T, source *storage.Store, site, host, kind, author uuid.UUID) func(*storage.Store) {
	t.Helper()
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	reviewer, err := access.New(source).CreateUser(ctx, site, "restore-reviewer", uuid.NewString(), access.Publisher, "en", false)
	check(err)
	first, err := source.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: author, EditorID: author,
		Locale: "en", Title: "Reviewed edition", Slug: "review-restore", Body: []byte("[]")})
	check(err)
	submit := func(draft storage.Snapshot) storage.EditorialReview {
		review, err := source.SubmitEditorialReview(ctx, storage.EditorialReviewRequest{SiteID: site, ContentID: first.ContentID,
			Revision: draft.Revision, ExpectedVersion: draft.Version, ActorID: author, ReviewerID: reviewer, Note: "Please verify this edition."})
		check(err)
		return review
	}
	original := submit(first)
	commentIn := storage.EditorialReviewCommentInput{SiteID: site, ContentID: first.ContentID, Revision: first.Revision,
		ActorID: author, RequestID: uuid.New(), Body: "Names verified against the source."}
	comment, err := source.AppendEditorialReviewComment(ctx, commentIn)
	check(err)
	approved, err := source.DecideEditorialReview(ctx, storage.EditorialReviewDecision{SiteID: site, ContentID: first.ContentID,
		Revision: first.Revision, ActorID: reviewer, ExpectedVersion: original.Version, Decision: "approved", Note: "Ready to publish."})
	check(err)
	const path = "/en/review-restore"
	published, err := source.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: first.ContentID,
		ActorID: reviewer, ExpectedVersion: first.Version}, HostID: host, Path: path, Visibility: "public", Revision: first.Revision})
	check(err)
	status, err := source.ContentStatus(ctx, site, first.ContentID)
	check(err)
	second, err := source.SaveDraft(ctx, storage.SaveDraftInput{ContentID: first.ContentID, TypeID: kind, EditorID: author,
		ExpectedVersion: status.Version, Title: "Awaiting fresh approval", Slug: "review-restore", Body: []byte("[]")})
	check(err)
	pending := submit(second)
	work, err := source.ContentQualityWorkStatus(ctx, site, author, first.ContentID)
	check(err)
	if work == nil || work.Revision != second.Revision || work.State != "queued" {
		t.Fatalf("source quality work for revision %d = %+v, want queued", second.Revision, work)
	}
	return func(restored *storage.Store) {
		t.Helper()
		reviews, err := restored.EditorialReviews(ctx, storage.EditorialReviewQuery{SiteID: site, ContentID: first.ContentID, ActorID: reviewer, Limit: 3})
		check(err)
		if len(reviews) != 2 {
			t.Fatalf("restored %d reviews, want 2", len(reviews))
		}
		for _, review := range reviews {
			if review.ReviewerID == nil || *review.ReviewerID != reviewer || review.RequesterID != author {
				t.Fatal("restore lost review authorship")
			}
			switch review.ID {
			case approved.ID:
				if review.State != "approved" || review.DecisionNote != approved.DecisionNote || review.Version != approved.Version || review.CanDecide {
					t.Fatal("restore lost the historical decision")
				}
			case pending.ID:
				if review.State != "pending" || !review.CanDecide || review.Revision != second.Revision {
					t.Fatal("restore changed the pending decision")
				}
			default:
				t.Fatal("restore returned an unexpected review identity")
			}
		}
		comments, err := restored.EditorialReviewComments(ctx, storage.EditorialReviewCommentQuery{SiteID: site, ContentID: first.ContentID,
			ActorID: reviewer, Revision: first.Revision, Limit: 2})
		check(err)
		if len(comments) != 1 || comments[0].ID != comment.ID || comments[0].Body != comment.Body || comments[0].AuthorID != author {
			t.Fatal("restore lost a revision comment")
		}
		repeated, err := restored.AppendEditorialReviewComment(ctx, commentIn)
		check(err)
		if repeated.ID != comment.ID {
			t.Fatal("a retried comment after restore created another identity")
		}
		_, err = restored.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: first.ContentID,
			ActorID: reviewer, ExpectedVersion: second.Version}, HostID: host, Path: path, Visibility: "public", Revision: second.Revision})
		if !errors.Is(err, storage.ErrReviewRequired) {
			t.Fatalf("restored pending publication returned %v", err)
		}
		live, redirected, err := restored.ResolvePublic(ctx, site, host, path)
		check(err)
		if redirected || live.ContentID != first.ContentID || live.Revision != published.Revision || live.Generation != published.Generation || live.Title != first.Title {
			t.Fatal("the restored route lost its approved public edition")
		}
		work, err := restored.ContentQualityWorkStatus(ctx, site, author, first.ContentID)
		check(err)
		if work == nil || work.Revision != second.Revision || work.State != "queued" {
			t.Fatalf("restored quality work for revision %d = %+v, want queued", second.Revision, work)
		}
	}
}

// Freeze the live media occurrence while moving the working draft forward.
// Earlier rights in another locale must stay outside the publisher's report.
func prepareEditorialMediaBackup(t *testing.T, source *storage.Store, site, host uuid.UUID, privateDir string) func(*storage.Store) {
	t.Helper()
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	actor, err := access.New(source).CreateUser(ctx, site, "restore-media-publisher", uuid.NewString(), access.Admin, "", false)
	check(err)
	kind := uuid.New()
	check(source.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "restore",
		Key: "media_story", Label: "Media Story"}))
	original := importTestCover(t, ctx, source, privateDir, site, uuid.Nil, 44, 22)
	replacement := importTestCover(t, ctx, source, privateDir, site, original.FileID, 66, 33)
	hidden := importTestCover(t, ctx, source, privateDir, site, uuid.Nil, 28, 14)
	for _, version := range []storage.PrivateFileVersion{original, replacement, hidden} {
		check(source.SetMediaEditorial(ctx, site, version.ID, true))
		check(downloads.PrepareInlineImage(ctx, privateDir, source, site, version.ID))
	}
	body := func(version uuid.UUID, alt, caption string) []byte {
		return fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[{"id":%q,"type":"core.image","version":1,"attrs":{"version_id":%q,"alt":%q,"caption":%q}}]}`, uuid.New(), version, alt, caption)
	}
	create := func(locale, title, slug string, raw []byte) storage.Snapshot {
		t.Helper()
		draft, err := source.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
			Locale: locale, Title: title, Slug: slug, Body: raw})
		check(err)
		_, err = source.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID,
			ActorID: actor, ExpectedVersion: draft.Version}, HostID: host, Revision: draft.Revision, Path: "/" + locale + "/" + slug, Visibility: "public"})
		check(err)
		return draft
	}
	live := create("en", "Published media edition", "restore-media", body(original.ID, "Frozen alt", "Frozen caption"))
	hiddenStory := create("uk", "Other locale", "restore-media-uk", body(hidden.ID, "Hidden alt", "Hidden caption"))
	status, err := source.ContentStatus(ctx, site, live.ContentID)
	check(err)
	draft, err := source.SaveDraft(ctx, storage.SaveDraftInput{ContentID: live.ContentID, TypeID: kind, EditorID: actor,
		ExpectedVersion: status.Version, Title: "New working edition", Slug: live.Slug, Body: body(replacement.ID, "Different draft alt", "")})
	check(err)
	end := time.Date(2030, time.June, 1, 0, 0, 0, 0, time.UTC)
	earlier := end.Add(-time.Minute)
	save := func(version uuid.UUID, expiry time.Time) {
		t.Helper()
		_, err := source.SaveMediaVersionRights(ctx, storage.SaveMediaRightsInput{SiteID: site, VersionID: version, ActorID: actor, Territory: "GB",
			MediaRightsTerms: storage.MediaRightsTerms{ExpiresAt: &expiry}})
		check(err)
	}
	save(original.ID, end)
	save(hidden.ID, earlier)
	scope := storage.EditorialScope{SiteID: site, Reach: storage.LocaleReach("en")}
	report := storage.MediaRightsRange{SiteID: site, Territory: "GB", From: end.Add(-time.Hour), To: end.Add(time.Hour), Limit: 1}
	verify := func(store *storage.Store) {
		t.Helper()
		rows, err := store.ExpiringEditorialMediaRights(ctx, report, scope, "public")
		check(err)
		want := storage.EditorialMediaExpiry{VersionID: original.ID, Name: original.Name, Territory: "GB", ExpiresAt: end}
		if len(rows) != 1 || rows[0] != want {
			t.Fatalf("scoped live expiry changed or exposed the earlier locale: %+v", rows)
		}
		unscoped, err := store.ExpiringEditorialMediaRights(ctx, report, storage.EditorialScope{SiteID: site, Reach: storage.EverythingReach()}, "public")
		check(err)
		if len(unscoped) != 1 || unscoped[0].VersionID != hidden.ID {
			t.Fatalf("earlier rights fixture missing from the unscoped report: %+v", unscoped)
		}
		working, err := store.ExpiringEditorialMediaRights(ctx, report, scope, "draft")
		check(err)
		if len(working) != 0 {
			t.Fatalf("draft inherited historical rights: %+v", working)
		}
		uses, err := store.ReferenceUsage(ctx, storage.ReferenceUsageQuery{Scope: scope, Kind: "media", Stage: "public", TargetID: original.ID, Limit: 2})
		check(err)
		if len(uses) != 1 || uses[0].ContentID != live.ContentID || uses[0].Revision != live.Revision || uses[0].Route != "/en/restore-media" {
			t.Fatalf("live media usage did not retain the published edition: %+v", uses)
		}
		in := storage.SelectedMediaReplacement{Stage: "public", TargetID: original.ID, Revision: uses[0].Revision, Ordinal: uses[0].Ordinal, ReplacementID: replacement.ID}
		impact, err := store.PreviewSelectedMedia(ctx, scope, live.ContentID, in)
		check(err)
		if impact.Alt != "Frozen alt" || impact.Caption != "Frozen caption" || impact.ReplacementName != replacement.Name ||
			impact.RenditionKind != "inline" || impact.OriginalWidth != 44 || impact.OriginalHeight != 22 ||
			impact.RenditionWidth != 66 || impact.RenditionHeight != 33 {
			t.Fatalf("preview did not retain the immutable occurrence and both renditions: %+v", impact)
		}
		in.TargetID, in.Revision = hidden.ID, hiddenStory.Revision
		if _, err := store.PreviewSelectedMedia(ctx, scope, hiddenStory.ContentID, in); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("out-of-locale preview returned %v", err)
		}
		status, err := store.ContentStatus(ctx, site, live.ContentID)
		check(err)
		if status.DraftRevision != draft.Revision || status.Version != draft.Version || status.PublishedRevision == nil || *status.PublishedRevision != live.Revision {
			t.Fatalf("preview changed the working or published edition: %+v", status)
		}
	}
	verify(source)
	return verify
}

// Store two terms for one territory so recovery must preserve history as well
// as the current expiry index. The caller also verifies the actual public bytes.
func prepareMediaRightsBackup(t *testing.T, source *storage.Store, site, version uuid.UUID) func(*storage.Store) {
	t.Helper()
	ctx := t.Context()
	actor, err := access.New(source).CreateUser(ctx, site, "restore-rights", uuid.NewString(), access.Admin, "", false)
	if err != nil {
		t.Fatal(err)
	}
	end := time.Date(2030, time.June, 1, 0, 0, 0, 0, time.UTC)
	input := storage.SaveMediaRightsInput{SiteID: site, VersionID: version, ActorID: actor, Territory: "UA",
		MediaRightsTerms: storage.MediaRightsTerms{Creator: "Staff photographer", Credit: "Archive", License: "Editorial", ExpiresAt: &end}}
	first, err := source.SaveMediaVersionRights(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	input.ExpectedRevision, input.Credit = first.Revision, "Photo desk"
	second, err := source.SaveMediaVersionRights(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	return func(restored *storage.Store) {
		t.Helper()
		terms, err := restored.MediaRightsHistory(ctx, site, version, input.Territory, 0, 3)
		if err != nil || !reflect.DeepEqual(terms, []storage.MediaRights{second, first}) {
			t.Fatalf("restored media rights history differs from the source: %v", err)
		}
		expiring, err := restored.ExpiringMediaRights(ctx, storage.MediaRightsRange{SiteID: site, Territory: input.Territory,
			From: end.Add(-time.Hour), To: end.Add(time.Hour), Limit: 3})
		if err != nil || !reflect.DeepEqual(expiring, []storage.MediaRights{second}) {
			t.Fatalf("restored expiry report did not select the active terms: %v", err)
		}
	}
}
