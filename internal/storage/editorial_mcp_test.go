package storage

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestEditorialMCPContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	now := time.Date(2027, 3, 1, 9, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }
	site, kind := uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v, want %v", err, expected)
		}
	}
	// The MCP service runs on the fully upgraded site, and account creation
	// itself needs the current schema (it notifies through site mail settings).
	must(Migrate(ctx, engine, dsn))
	user := func(name, role, locale string, first bool) uuid.UUID {
		t.Helper()
		id, err := store.CreateSiteUser(ctx, site, name, "fixture-verifier", UserGrant{Role: role, Locale: locale}, first)
		must(err)
		return id
	}
	admin := user("mcp-admin", "admin", "", true)
	editor := user("mcp-editor", "editor", "en", false)
	reviewer := user("mcp-reviewer", "editor", "", false)
	outOfScope := user("mcp-translator", "translator", "uk", false)
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "mcp", Key: "article", Label: "Article"}))
	create := CreateDraftInput{SiteID: site, TypeID: kind, ContentID: uuid.New(),
		OwnerID: editor, EditorID: editor, Locale: "en", Title: "Test article",
		Body: []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"description":"Saved description"}}`)}
	draft, err := store.CreateDraft(ctx, create)
	must(err)
	session := func(actor uuid.UUID, label string, ttl time.Duration) EditorialMCPBinding {
		t.Helper()
		digest := sha256.Sum256([]byte(label))
		must(store.CreateUserSession(ctx, site, actor, 1, digest, now.Add(ttl)))
		return EditorialMCPBinding{SiteID: site, ActorID: actor, ContentID: draft.ContentID,
			SessionDigest: digest, Version: draft.Version, DraftRevision: draft.Revision}
	}
	owner := session(editor, "editor issuer", time.Hour)
	otherSession := session(editor, "editor replacement", 5*time.Minute)
	otherActor := session(reviewer, "reviewer", time.Hour)
	scopedActor := session(outOfScope, "translator", time.Hour)
	adminSession := session(admin, "admin", time.Hour)
	text := EditorialMCPScope{ShareText: true}
	full := EditorialMCPScope{ShareText: true, ShareSEO: true, ShareMedia: true}

	_, _, err = store.IssueEditorialMCP(ctx, scopedActor, full)
	want(err, ErrNotFound)
	bad := owner
	bad.DraftRevision++
	_, _, err = store.IssueEditorialMCP(ctx, bad, full)
	want(err, ErrConflict)
	first, oldToken, err := store.IssueEditorialMCP(ctx, owner, EditorialMCPScope{ShareSEO: true})
	must(err)
	if !first.Active || !first.ExpiresAt.Equal(now.Add(EditorialMCPLifetime)) {
		t.Fatalf("unexpected connection: %+v", first)
	}
	secret, err := base64.RawURLEncoding.Strict().DecodeString(oldToken)
	must(err)
	if len(secret) != 32 {
		t.Fatal("unexpected bearer entropy")
	}
	digest := sha256.Sum256(secret)
	var stored []byte
	must(store.db.QueryRowContext(ctx, store.bind("SELECT token_digest FROM editorial_mcp_connections WHERE connection_id=?"), store.id(first.ID)).Scan(&stored))
	if string(stored) != string(digest[:]) {
		t.Fatal("connection must persist only the digest")
	}
	read, err := store.ReadEditorialMCP(ctx, site, oldToken)
	must(err)
	if read.Title != "" || read.Body != nil || read.SEODescription != "Saved description" {
		t.Fatal("SEO-only connection did not enforce its field boundary")
	}
	_, err = store.ReadEditorialMCP(ctx, uuid.New(), oldToken)
	want(err, ErrNotFound)
	_, err = store.ListEditorialMCPImages(ctx, site, oldToken, "", 1)
	want(err, ErrEditorialMCPScope)
	_, err = store.SubmitEditorialMCP(ctx, site, oldToken, EditorialMCPProposal{Paragraph: new("out of scope")})
	want(err, ErrEditorialMCPScope)
	_, err = store.InspectEditorialMCP(ctx, otherActor)
	want(err, ErrNotFound)
	must(store.RevokeEditorialMCP(ctx, otherActor, first.ID))
	_, err = store.ReadEditorialMCP(ctx, site, oldToken)
	must(err)
	second, token, err := store.ReplaceEditorialMCP(ctx, otherSession, full, first.ID, false)
	must(err)
	if second.ID == first.ID || !second.ExpiresAt.Equal(now.Add(5*time.Minute)) {
		t.Fatal("replacement must mint a new ID and honor the session expiry")
	}
	_, err = store.ReadEditorialMCP(ctx, site, oldToken)
	want(err, ErrNotFound)
	must(store.RevokeEditorialMCP(ctx, owner, first.ID))
	_, err = store.ReadEditorialMCP(ctx, site, token)
	must(err)

	image := registerEditorialTestMedia(t, ctx, store, site, uuid.Nil, "MCP candidate.png", "image/png")
	rendition := &FeaturedRendition{Checksum: strings.Repeat("b", 64), Size: 80, Width: 64, Height: 48, MediaType: "image/jpeg"}
	must(store.SetFeaturedRendition(ctx, site, image.ID, rendition))
	imageOnly := EditorialMCPProposal{FeaturedImageVersionID: &image.ID}
	_, err = store.SubmitEditorialMCP(ctx, site, token, imageOnly)
	want(err, ErrInvalid)
	must(store.SetMediaEditorial(ctx, site, image.ID, true))
	images, err := store.ListEditorialMCPImages(ctx, site, token, "MCP", 1)
	must(err)
	if len(images) != 1 || images[0].VersionID != image.ID {
		t.Fatalf("unexpected image candidates: %+v", images)
	}
	for range 12 {
		extra := registerEditorialTestMedia(t, ctx, store, site, uuid.Nil, "MCP "+uuid.NewString()+".png", "image/png")
		must(store.SetFeaturedRendition(ctx, site, extra.ID, rendition))
		must(store.SetMediaEditorial(ctx, site, extra.ID, true))
	}
	page, err := store.EditorialMCPImagePage(ctx, site, token, "MCP", "", 12)
	must(err)
	last, err := store.EditorialMCPImagePage(ctx, site, token, "MCP", page.NextCursor, 12)
	must(err)
	seen := map[uuid.UUID]bool{}
	for _, candidate := range append(page.Items, last.Items...) {
		seen[candidate.VersionID] = true
	}
	if len(page.Items) != 12 || page.NextCursor == "" || len(last.Items) != 1 || last.NextCursor != "" || len(seen) != 13 {
		t.Fatal("expected 13 unique covers across two pages")
	}
	_, err = store.EditorialMCPImagePage(ctx, site, token, "", page.NextCursor, 12)
	want(err, ErrInvalid)
	_, err = store.SubmitEditorialMCP(ctx, site, token, EditorialMCPProposal{Paragraph: new(strings.Repeat("x", MaxEditorialMCPParagraphBytes+1))})
	want(err, ErrInvalid)
	_, err = store.SubmitEditorialMCP(ctx, site, token, EditorialMCPProposal{})
	want(err, ErrInvalid)

	type attempt struct {
		proposal EditorialMCPProposal
		err      error
	}
	attempts := make(chan attempt, 2)
	start := make(chan struct{})
	for _, paragraph := range []string{"First suggestion", "Second suggestion"} {
		go func() {
			<-start
			proposal := EditorialMCPProposal{Paragraph: &paragraph, FeaturedImageVersionID: &image.ID}
			_, err := store.SubmitEditorialMCP(ctx, site, token, proposal)
			attempts <- attempt{proposal, err}
		}()
	}
	close(start)
	winner, loser := <-attempts, <-attempts
	if winner.err != nil {
		winner, loser = loser, winner
	}
	must(winner.err)
	want(loser.err, ErrConflict)
	retry, err := store.SubmitEditorialMCP(ctx, site, token, winner.proposal)
	must(err)
	if retry.ID != second.ID || retry.Proposal == nil || *retry.Proposal.Paragraph != *winner.proposal.Paragraph {
		t.Fatal("exact proposal retry returned a different receipt")
	}
	_, err = store.InspectEditorialMCP(ctx, otherActor)
	want(err, ErrNotFound)
	retained, err := store.InspectEditorialMCP(ctx, owner)
	must(err)
	if !retained.Active || retained.CoverUnavailable || retained.Proposal == nil ||
		retained.Proposal.FeaturedImageVersionID == nil || *retained.Proposal.FeaturedImageVersionID != image.ID {
		t.Fatal("same actor must be able to review the winning proposal")
	}
	// The review surface and its JPEG use the same owner's current access.
	// The image identity alone must never be enough to fetch the rendition.
	cover, err := store.EditorialMCPProposedCover(ctx, owner, second.ID, image.ID)
	must(err)
	if cover != *rendition {
		t.Fatalf("cover preview did not resolve the approved rendition: %+v", cover)
	}
	_, err = store.EditorialMCPProposedCover(ctx, otherActor, second.ID, image.ID)
	want(err, ErrNotFound)
	_, err = store.EditorialMCPProposedCover(ctx, owner, first.ID, image.ID)
	want(err, ErrNotFound)
	staleReview := owner
	staleReview.Version++
	_, err = store.EditorialMCPProposedCover(ctx, staleReview, second.ID, image.ID)
	want(err, ErrNotFound)
	must(store.SetMediaEditorial(ctx, site, image.ID, false))
	_, err = store.EditorialMCPProposedCover(ctx, owner, second.ID, image.ID)
	want(err, ErrNotFound)
	retained, err = store.InspectEditorialMCP(ctx, owner)
	must(err)
	if !retained.Active || !retained.CoverUnavailable || retained.Proposal == nil ||
		retained.Proposal.FeaturedImageVersionID != nil || retained.Proposal.Paragraph == nil ||
		*retained.Proposal.Paragraph != *winner.proposal.Paragraph {
		t.Fatal("a withdrawn image must be hidden without making other fields unavailable")
	}
	retry, err = store.SubmitEditorialMCP(ctx, site, token, winner.proposal)
	must(err)
	if retry.ID != second.ID {
		t.Fatal("image withdrawal changed the existing submission receipt")
	}
	_, err = store.SubmitEditorialMCP(ctx, site, token, loser.proposal)
	want(err, ErrConflict)
	view, err := store.ReadEditorialMCP(ctx, site, token)
	must(err)
	if view.Title != create.Title || view.SEODescription != "Saved description" || view.Proposal != nil {
		t.Fatal("proposal changed the saved tool view")
	}
	status, err := store.ContentStatus(ctx, site, draft.ContentID)
	must(err)
	if status.Version != draft.Version || status.DraftRevision != draft.Revision || status.PublishedRevision != nil {
		t.Fatal("proposal changed the saved draft or publication pointers")
	}

	must(store.RevokeUserSession(ctx, site, otherSession.SessionDigest))
	_, err = store.EditorialMCPImagePage(ctx, site, token, "MCP", page.NextCursor, 12)
	want(err, ErrNotFound)
	_, err = store.ReadEditorialMCP(ctx, site, token)
	want(err, ErrNotFound)
	_, err = store.SubmitEditorialMCP(ctx, site, token, winner.proposal)
	want(err, ErrNotFound)
	retained, err = store.InspectEditorialMCP(ctx, owner)
	must(err)
	if retained.Active || !retained.CoverUnavailable || retained.Proposal == nil || retained.Proposal.FeaturedImageVersionID != nil {
		t.Fatal("signed-out issuer must leave an inactive proposal that omits the withdrawn image")
	}
	_, _, err = store.ReplaceEditorialMCP(ctx, owner, text, second.ID, false)
	want(err, ErrConflict)
	_, _, err = store.ReplaceEditorialMCP(ctx, owner, text, first.ID, true)
	want(err, ErrConflict)
	third, token, err := store.ReplaceEditorialMCP(ctx, owner, text, second.ID, true)
	must(err)
	updated, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: draft.ContentID, TypeID: kind, ExpectedVersion: draft.Version,
		EditorID: editor, Title: "New draft", Body: create.Body})
	must(err)
	_, err = store.ReadEditorialMCP(ctx, site, token)
	want(err, ErrNotFound)
	retained, err = store.InspectEditorialMCP(ctx, owner)
	must(err)
	if retained.Active || retained.ID != third.ID {
		t.Fatal("stale draft connection is not available for revocation")
	}
	must(store.RevokeEditorialMCP(ctx, owner, retained.ID))
	_, err = store.InspectEditorialMCP(ctx, owner)
	want(err, ErrNotFound)
	owner.Version, owner.DraftRevision = updated.Version, updated.Revision
	retired, retiredToken, err := store.IssueEditorialMCP(ctx, owner, text)
	must(err)
	_, err = store.SubmitEditorialMCP(ctx, site, retiredToken, EditorialMCPProposal{Paragraph: new("Retained owner proposal")})
	must(err)
	must(store.ChangeSiteUserGrant(ctx, site, "mcp-editor", UserGrant{Role: "publisher"}))
	_, err = store.ReadEditorialMCP(ctx, site, retiredToken)
	want(err, ErrNotFound)
	owner.SessionDigest = sha256.Sum256([]byte("publisher session"))
	must(store.CreateUserSession(ctx, site, editor, 2, owner.SessionDigest, now.Add(time.Hour)))
	retained, err = store.InspectEditorialMCP(ctx, owner)
	must(err)
	if retained.Active || retained.ID != retired.ID || retained.Proposal != nil {
		t.Fatal("a downgraded actor should see only inactive connection metadata")
	}
	must(store.RevokeEditorialMCP(ctx, owner, retired.ID))

	adminSession.Version, adminSession.DraftRevision = updated.Version, updated.Revision
	_, expiring, err := store.IssueEditorialMCP(ctx, adminSession, EditorialMCPScope{ShareMedia: true})
	must(err)
	mediaView, err := store.ReadEditorialMCP(ctx, site, expiring)
	must(err)
	if mediaView.ContentID != draft.ContentID || mediaView.DraftRevision != updated.Revision || mediaView.Locale != "en" ||
		mediaView.Title != "" || mediaView.Body != nil || mediaView.SEODescription != "" {
		t.Fatal("media-only draft view must contain only connection and article metadata")
	}
	must(store.SetMediaEditorial(ctx, site, image.ID, true))
	_, err = store.SubmitEditorialMCP(ctx, site, expiring, imageOnly)
	must(err)
	must(store.SetMediaEditorial(ctx, site, image.ID, false))
	retained, err = store.InspectEditorialMCP(ctx, adminSession)
	must(err)
	if !retained.Active || !retained.CoverUnavailable || retained.Proposal == nil || *retained.Proposal != (EditorialMCPProposal{}) {
		t.Fatal("a withdrawn cover-only proposal must still show that a submission was received")
	}
	now = now.Add(EditorialMCPLifetime)
	_, err = store.ReadEditorialMCP(ctx, site, expiring)
	want(err, ErrNotFound)
	retained, err = store.InspectEditorialMCP(ctx, adminSession)
	must(err)
	if retained.Active || !retained.CoverUnavailable || retained.Proposal == nil || retained.Proposal.FeaturedImageVersionID != nil {
		t.Fatal("expired proposal must omit withdrawn image identity")
	}
	deleted, err := store.CleanupEditorialMCP(ctx, uuid.New(), 1)
	must(err)
	if deleted != 0 {
		t.Fatalf("foreign site cleanup removed %d rows", deleted)
	}
	deleted, err = store.CleanupEditorialMCP(ctx, site, 1)
	must(err)
	if deleted != 1 {
		t.Fatalf("bounded expiry cleanup removed %d rows", deleted)
	}
	must(store.PurgeEditorialMCP(ctx))
	_, err = store.InspectEditorialMCP(ctx, adminSession)
	want(err, ErrNotFound)
}

func TestEditorialMCPProposalBounds(t *testing.T) {
	for _, invalid := range []EditorialMCPProposal{
		{}, {Paragraph: new(" ")}, {Paragraph: new("control\u0000")},
		{Paragraph: new(strings.Repeat("я", MaxEditorialMCPParagraphBytes/2+1))},
		{SEODescription: new(strings.Repeat("я", MaxEditorialMCPSEOBytes/2+1))},
		{FeaturedImageVersionID: new(uuid.Nil)},
	} {
		if err := invalid.validate(); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid proposal passed validation: %v", err)
		}
	}
	if err := (EditorialMCPProposal{Paragraph: new(strings.Repeat("я", MaxEditorialMCPParagraphBytes/2)), SEODescription: new("")}).validate(); err != nil {
		t.Fatalf("valid proposal rejected: %v", err)
	}
}
