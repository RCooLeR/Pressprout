package storage

import (
	"crypto/sha256"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestAgentPreviewContract covers preview links held by agent connections:
// a connection with a scope that reads drafts gets one, the link reads like a
// desk link, ends with the connection, and schema 343 goes down and up again.
func TestAgentPreviewContract(t *testing.T) {
	ctx, s, engine, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	admin := agentContractSession(t, s, "preview-admin", UserGrant{Role: "admin"}, true)
	config, err := s.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("agent preview configuration")))
	must(err)
	_, err = s.SetAgentSettings(ctx, admin, 0, AgentSettings{ConnectionLifetimeHours: DefaultAgentConnectionHours})
	must(err)
	typ := uuid.New()
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: typ, Namespace: "agents", Key: "preview", Label: "Agent preview"}))
	cover := registerEditorialTestMedia(t, ctx, s, contractSite, uuid.Nil, "agent-cover.png", "image/png")
	rendition := FeaturedRendition{Checksum: strings.Repeat("d", 64), Size: 128, Width: 16, Height: 8, MediaType: "image/jpeg"}
	must(s.SetFeaturedRendition(ctx, contractSite, cover.ID, &rendition))
	draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: typ, FeaturedImageVersionID: &cover.ID, CanSelectPrivateMedia: true, OwnerID: admin.ActorID, EditorID: admin.ActorID, Locale: "en", Title: "Previewed article", Body: []byte("[]")})
	must(err)
	f := agentFixture{config: config, client: "preview-agent"}
	connect := func(scopes ...string) RemoteMCPAuthority {
		t.Helper()
		p, browser := f.pending(t, ctx, s, strings.Join(scopes, " "))
		code, err := f.approve(ctx, s, admin, p, browser, scopes...)
		must(err)
		token, _, err := f.exchange(ctx, s, p, code)
		must(err)
		return token
	}
	writer, analyst := connect("content"), connect("analytics")
	digest := byte(10)
	grant := func() PreviewGrant {
		digest++
		return PreviewGrant{ID: uuid.New(), SiteID: contractSite, HostID: contractHost, ContentID: draft.ContentID, Revision: draft.Revision,
			TokenDigest: [32]byte{digest}, ExpiresAt: now.Add(10 * time.Minute)}
	}

	first := grant()
	first.Theme = &ThemeReference{ID: "fixture.agent", Version: "1.0.0", Digest: strings.Repeat("b", 64)}
	expires, err := s.CreateAgentPreview(ctx, writer, first, now)
	if err != nil || !expires.Equal(first.ExpiresAt) {
		t.Fatalf("agent preview = %v, %v", expires, err)
	}
	page, err := s.PreviewPage(ctx, contractSite, contractHost, first.TokenDigest, now)
	if err != nil || page.Title != "Previewed article" || page.User.UserID != admin.ActorID || page.Revision != draft.Revision {
		t.Fatalf("agent preview page = %+v, %v", page, err)
	}
	asset, err := s.PreviewFeaturedRendition(ctx, contractSite, first.TokenDigest, cover.ID, now)
	if err != nil || asset.ContentID != draft.ContentID || asset.User.UserID != admin.ActorID || asset.Rendition != rendition {
		t.Fatalf("agent preview featured image = %+v, %v", asset, err)
	}
	if pinned, err := s.PinnedThemeVerificationPage(ctx, contractSite, now, ThemeReference{}); err != nil || len(pinned) != 1 || pinned[0] != *first.Theme {
		t.Fatalf("pinned themes = %v, %v", pinned, err)
	}
	if _, err := s.CreateAgentPreview(ctx, analyst, grant(), now); !errors.Is(err, ErrForbidden) {
		t.Fatalf("a connection without a draft scope got a preview: %v", err)
	}
	stranger := writer
	stranger.TokenDigest = sha256.Sum256([]byte("unknown agent token"))
	if _, err := s.CreateAgentPreview(ctx, stranger, grant(), now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown token got a preview: %v", err)
	}
	missing := grant()
	missing.Revision = draft.Revision + 1
	if _, err := s.CreateAgentPreview(ctx, writer, missing, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a missing revision got a preview: %v", err)
	}

	// A connection holds a bounded number of unexpired links; expired ones
	// make room again.
	for range DefaultLimitsSettings().AgentMaxPreviewLinks - 1 {
		_, err := s.CreateAgentPreview(ctx, writer, grant(), now)
		must(err)
	}
	if _, err := s.CreateAgentPreview(ctx, writer, grant(), now); !errors.Is(err, ErrConflict) {
		t.Fatalf("link %d: %v", DefaultLimitsSettings().AgentMaxPreviewLinks+1, err)
	}
	later := now.Add(11 * time.Minute)
	fresh := grant()
	fresh.ExpiresAt = later.Add(10 * time.Minute)
	_, err = s.CreateAgentPreview(ctx, writer, fresh, later)
	must(err)
	if _, err := s.PreviewPage(ctx, contractSite, contractHost, first.TokenDigest, later); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an expired agent link still reads: %v", err)
	}

	// Schema 339 down ends agent links and keeps desk links; up again restores agent links.
	desk := grant()
	desk.SessionDigest = admin.SessionDigest
	must(s.CreatePreview(ctx, desk, now))
	source, err := newCoreMigrationSource(engine)
	must(err)
	defer source.Close()
	run := func(read func(uint) (io.ReadCloser, string, error)) {
		t.Helper()
		body, _, err := read(343)
		must(err)
		script, err := io.ReadAll(body)
		body.Close()
		must(err)
		// Only the down script's cleanup needs the MySQL driver, which has no inner driver here.
		if engine != PostgreSQL && strings.HasPrefix(string(script), "-- forget") {
			err = (mysqlMigrationDriver{db: s.db, ctx: ctx}).Run(strings.NewReader(string(script)))
		} else {
			_, err = s.db.ExecContext(ctx, string(script))
		}
		must(err)
	}
	run(source.ReadDown)
	var total, deskRows int
	must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM preview_grants WHERE site_id=? AND session_digest=?"), s.id(contractSite), admin.SessionDigest[:]).Scan(&deskRows))
	must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM preview_grants WHERE site_id=?"), s.id(contractSite)).Scan(&total))
	if deskRows != 1 || total != 1 {
		t.Fatalf("after the downgrade: %d desk, %d grants in all", deskRows, total)
	}
	run(source.ReadUp)
	if _, err := s.PreviewPage(ctx, contractSite, contractHost, desk.TokenDigest, now); err != nil {
		t.Fatalf("the desk link did not survive the downgrade: %v", err)
	}
	again := grant()
	_, err = s.CreateAgentPreview(ctx, writer, again, now)
	must(err)

	// Revoking the connection ends its links at once.
	session, err := s.ReadAgentSession(ctx, writer)
	must(err)
	must(s.RevokeAgentConnection(ctx, admin, session.ConnectionID))
	if _, err := s.PreviewPage(ctx, contractSite, contractHost, again.TokenDigest, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a revoked connection's link still reads: %v", err)
	}
	if _, err := s.PreviewFeaturedRendition(ctx, contractSite, again.TokenDigest, cover.ID, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a revoked connection's featured image still reads: %v", err)
	}
	if _, err := s.CreateAgentPreview(ctx, writer, grant(), now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a revoked connection got a preview: %v", err)
	}
}
