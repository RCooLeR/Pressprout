package storage

import (
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestEditorialMCPArtworkContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	check := func(err error) {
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
	now := time.Now().UTC().Truncate(time.Microsecond)
	store.now = func() time.Time { return now }
	site, typ := uuid.New(), uuid.New()
	user := func(name, role string) uuid.UUID {
		t.Helper()
		id, err := store.CreateSiteUser(ctx, site, name, "fixture-verifier", UserGrant{Role: role}, role == "admin")
		check(err)
		return id
	}
	operator := user("artwork-operator", "admin")
	// A translator edits the English draft but holds no media capability.
	editor, err := store.CreateSiteUser(ctx, site, "artwork-editor", "fixture-verifier", UserGrant{Role: "translator", Locale: "en"}, false)
	check(err)
	check(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "fixture", Key: "story", Label: "Story"}))
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: operator, EditorID: operator,
		Locale: "en", Title: "Artwork fixture", Body: []byte(`[]`)})
	check(err)
	binding := func(actor uuid.UUID, session string) EditorialMCPBinding {
		t.Helper()
		digest := sha256.Sum256([]byte(session))
		check(store.CreateUserSession(ctx, site, actor, 1, digest, now.Add(time.Hour)))
		return EditorialMCPBinding{SiteID: site, ActorID: actor, ContentID: draft.ContentID,
			SessionDigest: digest, Version: draft.Version, DraftRevision: draft.Revision}
	}
	owner := binding(operator, "artwork issuing session")
	otherTab := binding(operator, "artwork second reviewer session")
	editorBinding := binding(editor, "artwork editor session")
	// Create sessions through the current sign-in path before seeding the
	// legacy connection on its v153 table shape.
	migrateUpgradeFixture(t, ctx, engine, dsn, 153)
	oldID, oldToken := uuid.New(), sha256.Sum256([]byte("historical token"))
	_, err = store.db.ExecContext(ctx, store.bind(`INSERT INTO editorial_mcp_connections
		(site_id,actor_id,content_id,connection_id,token_digest,session_digest,content_version,draft_revision,share_text,share_seo,share_media,expires_at,proposal)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`), store.id(site), store.id(operator), store.id(draft.ContentID),
		store.id(oldID), oldToken[:], owner.SessionDigest[:], draft.Version, draft.Revision, false, true, false, now.Add(EditorialMCPLifetime), `{"seo_description":"Retained proposal"}`)
	check(err)
	migrateUpgradeFixture(t, ctx, engine, dsn, coreSchemaVersion)
	legacy, err := store.InspectEditorialMCP(ctx, owner)
	check(err)
	if legacy.ID != oldID || !legacy.Active || legacy.Scope != (EditorialMCPScope{ShareSEO: true}) ||
		legacy.Proposal == nil || legacy.Proposal.SEODescription == nil || *legacy.Proposal.SEODescription != "Retained proposal" {
		t.Fatalf("upgraded connection lost its old scope or proposal: %+v", legacy)
	}
	const briefText = "Illustrate an empty park with a winding trail.\n\tUse the colors of autumn."
	proposal := EditorialMCPProposal{ArtworkBrief: &EditorialArtworkBrief{
		Brief: "  Illustrate an empty park with a winding trail.\r\n\tUse the colors of autumn.  ", Placement: "inline",
	}}
	scope := EditorialMCPScope{ShareArtwork: true}
	_, _, err = store.IssueEditorialMCP(ctx, editorBinding, scope)
	want(err, ErrForbidden)
	issue := func() (EditorialMCPConnection, string) {
		t.Helper()
		connection, token, err := store.IssueEditorialMCP(ctx, owner, scope)
		check(err)
		return connection, token
	}
	submit := func(token string) {
		t.Helper()
		_, err := store.SubmitEditorialMCP(ctx, site, token, proposal)
		check(err)
	}
	jobInput := func(id uuid.UUID) ImageJobInput {
		return ImageJobInput{SiteID: site, ActorID: operator, RequestID: id,
			Model: "fixture-model", ProviderFingerprint: strings.Repeat("a", 64), DailyLimit: 20}
	}
	counts := func(jobs, debits int) {
		t.Helper()
		var actualJobs, actualDebits int
		check(store.db.QueryRowContext(ctx, store.bind("SELECT count(*) FROM image_jobs WHERE site_id=?"), store.id(site)).Scan(&actualJobs))
		check(store.db.QueryRowContext(ctx, store.bind("SELECT COALESCE(MAX(jobs_created),0) FROM image_job_daily_limits WHERE site_id=?"), store.id(site)).Scan(&actualDebits))
		if actualJobs != jobs || actualDebits != debits {
			t.Fatalf("jobs/debits %d/%d, want %d/%d", actualJobs, actualDebits, jobs, debits)
		}
	}
	connection, token := issue()
	_, err = store.ListEditorialMCPImages(ctx, site, token, "", 1)
	want(err, ErrEditorialMCPScope)
	readScoped, err := store.ReadEditorialMCP(ctx, site, token)
	check(err)
	if readScoped.Title != "" || len(readScoped.Body) != 0 || readScoped.SEODescription != "" {
		t.Fatal("artwork-only connection exposed draft content")
	}
	_, err = store.SubmitEditorialMCP(ctx, site, token, EditorialMCPProposal{Paragraph: new("Outside scope")})
	want(err, ErrEditorialMCPScope)
	for _, brief := range []string{" \n\t ", "Contains\x00NUL", "Contains\x1bESC", "\vTrailing control", strings.Repeat(" ", MaxEditorialMCPArtworkBriefBytes) + "x"} {
		_, err = store.SubmitEditorialMCP(ctx, site, token, EditorialMCPProposal{ArtworkBrief: &EditorialArtworkBrief{Brief: brief, Placement: "inline"}})
		want(err, ErrInvalid)
	}
	submit(token)
	counts(0, 0)
	want(store.DismissEditorialMCPArtwork(ctx, editorBinding, connection.ID), ErrForbidden)
	bad := jobInput(connection.ID)
	bad.Prompt = "Replacement prompt"
	_, _, err = store.ApproveEditorialMCPArtwork(ctx, owner, connection.ID, bad)
	want(err, ErrInvalid)
	type approval struct {
		job     ImageJob
		created bool
		err     error
	}
	approvals := make(chan approval, 2)
	start := make(chan struct{})
	for _, reviewer := range []EditorialMCPBinding{owner, otherTab} {
		go func() {
			<-start
			job, created, err := store.ApproveEditorialMCPArtwork(ctx, reviewer, connection.ID, jobInput(connection.ID))
			approvals <- approval{job, created, err}
		}()
	}
	close(start)
	first, second := <-approvals, <-approvals
	check(first.err)
	check(second.err)
	if first.created == second.created || first.job.ID != connection.ID || second.job.ID != connection.ID {
		t.Fatal("simultaneous approval did not converge on one job")
	}
	counts(1, 1)
	approved, err := store.InspectEditorialMCP(ctx, otherTab)
	check(err)
	if approved.ArtworkDecision != "approved" || approved.Proposal.ArtworkBrief == nil ||
		approved.Proposal.ArtworkBrief.Brief != briefText || approved.Proposal.ArtworkBrief.Placement != proposal.ArtworkBrief.Placement {
		t.Fatalf("review lost the approved decision or immutable proposal: %+v", approved)
	}
	submit(token)
	altered := proposal
	altered.ArtworkBrief = &EditorialArtworkBrief{Brief: "Changed", Placement: "inline"}
	_, err = store.SubmitEditorialMCP(ctx, site, token, altered)
	want(err, ErrConflict)
	want(store.DismissEditorialMCPArtwork(ctx, owner, connection.ID), ErrConflict)
	claim, err := store.ClaimImageJob(ctx, site, uuid.New(), jobInput(connection.ID).ProviderFingerprint)
	check(err)
	if claim.ID != connection.ID || claim.Prompt != briefText {
		t.Fatal("job did not receive the held brief")
	}
	generic := jobInput(connection.ID)
	generic.Prompt = briefText
	_, _, err = store.CreateImageJob(ctx, generic)
	want(err, ErrConflict)

	prior := connection
	connection, token = issue()
	_, _, err = store.ApproveEditorialMCPArtwork(ctx, owner, prior.ID, jobInput(prior.ID))
	want(err, ErrNotFound)
	submit(token)
	quota := jobInput(connection.ID)
	quota.DailyLimit = 1
	_, _, err = store.ApproveEditorialMCPArtwork(ctx, owner, connection.ID, quota)
	want(err, ErrImageJobQuota)
	check(store.DismissEditorialMCPArtwork(ctx, otherTab, connection.ID))
	check(store.DismissEditorialMCPArtwork(ctx, owner, connection.ID))
	_, _, err = store.ApproveEditorialMCPArtwork(ctx, owner, connection.ID, jobInput(connection.ID))
	want(err, ErrConflict)
	submit(token)
	counts(1, 1)

	connection, token = issue()
	submit(token)
	generic = jobInput(connection.ID)
	generic.Prompt = briefText
	_, created, err := store.CreateImageJob(ctx, generic)
	check(err)
	if !created {
		t.Fatal("independent generic job not created")
	}
	_, _, err = store.ApproveEditorialMCPArtwork(ctx, owner, connection.ID, jobInput(connection.ID))
	want(err, ErrConflict)
	collision, err := store.InspectEditorialMCP(ctx, owner)
	check(err)
	if collision.ArtworkDecision != "" {
		t.Fatal("independent image job masqueraded as approval")
	}
	counts(2, 2)

	connection, token = issue()
	submit(token)
	start = make(chan struct{})
	dismissals := make(chan error, 1)
	go func() {
		<-start
		dismissals <- store.DismissEditorialMCPArtwork(ctx, otherTab, connection.ID)
	}()
	go func() {
		<-start
		job, created, err := store.ApproveEditorialMCPArtwork(ctx, owner, connection.ID, jobInput(connection.ID))
		approvals <- approval{job, created, err}
	}()
	close(start)
	dismissed, accepted := <-dismissals, <-approvals
	if dismissed == nil {
		want(accepted.err, ErrConflict)
		counts(2, 2)
	} else {
		want(dismissed, ErrConflict)
		check(accepted.err)
		if !accepted.created {
			t.Fatal("winning approval did not reserve a job")
		}
		counts(3, 3)
	}

	connection, token = issue()
	submit(token)
	status, err := store.ContentStatus(ctx, site, draft.ContentID)
	check(err)
	if status.DraftRevision != draft.Revision || status.Version != draft.Version || status.PublishedRevision != nil {
		t.Fatal("artwork decisions changed the draft or publication")
	}
	_, err = store.SaveDraft(ctx, SaveDraftInput{ContentID: draft.ContentID, TypeID: typ, EditorID: operator,
		ExpectedVersion: draft.Version, Title: draft.Title, Body: draft.Body})
	check(err)
	_, _, err = store.ApproveEditorialMCPArtwork(ctx, owner, connection.ID, jobInput(connection.ID))
	want(err, ErrConflict)
	check(store.RevokeEditorialMCP(ctx, owner, connection.ID))
	_, _, err = store.ApproveEditorialMCPArtwork(ctx, owner, connection.ID, jobInput(connection.ID))
	want(err, ErrNotFound)
}
