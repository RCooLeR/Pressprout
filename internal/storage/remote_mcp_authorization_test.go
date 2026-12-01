package storage

import (
	"crypto/sha256"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestRemoteMCPAuthorityContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	now := time.Date(2027, 3, 1, 9, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	site, kind := uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	actor, err := s.CreateSiteUser(ctx, site, "remote-editor", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "remote", Key: "article", Label: "Article"}))
	draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, ContentID: uuid.New(), OwnerID: actor, EditorID: actor, Locale: "en", Title: "Test", Body: []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"description":"Saved description"}}`)})
	must(err)
	session := sha256.Sum256([]byte("approval session"))
	must(s.CreateUserSession(ctx, site, actor, 1, session, now.Add(time.Hour)))
	config := sha256.Sum256([]byte("config A"))
	c, err := s.ConfigureRemoteMCP(ctx, site, 0, true, config)
	must(err)
	browser := sha256.Sum256([]byte("browser"))
	p, err := s.CreateRemoteMCPPending(ctx, RemoteMCPPending{SiteID: site, ID: uuid.New(), Generation: c.Generation, Configuration: config, BrowserDigest: browser, ClientID: "desktop", RedirectURI: "https://client.example/cb", Resource: "https://desk.example/mcp", Challenge: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", RequestedScopes: "article:seo"})
	must(err)
	if !p.ExpiresAt.Equal(now.Add(5 * time.Minute)) {
		t.Fatal("pending lifetime changed")
	}
	code := sha256.Sum256([]byte("code"))
	a := RemoteMCPApproval{SiteID: site, PendingID: p.ID, ActorID: actor, ContentID: draft.ContentID, SessionDigest: session, BrowserDigest: browser, Configuration: config, Generation: c.Generation, CodeDigest: code, ContentVersion: draft.Version, DraftRevision: draft.Revision, Scope: EditorialMCPScope{ShareSEO: true}}
	id, err := s.ApproveRemoteMCP(ctx, a)
	must(err)
	if _, err = s.ApproveRemoteMCP(ctx, a); !errors.Is(err, ErrNotFound) {
		t.Fatalf("pending replay: %v", err)
	}
	token := sha256.Sum256([]byte("token"))
	exchange := RemoteMCPExchange{SiteID: site, Configuration: config, Generation: c.Generation, CodeDigest: code, TokenDigest: token, ClientID: p.ClientID, RedirectURI: p.RedirectURI, Resource: p.Resource, Challenge: p.Challenge}
	invalid := exchange
	invalid.Challenge = "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
	if _, err := s.ExchangeRemoteMCP(ctx, invalid); err == nil {
		t.Fatal("wrong PKCE challenge accepted")
	}
	var wg sync.WaitGroup
	results := make([]error, 2)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			copy := exchange
			copy.TokenDigest = sha256.Sum256([]byte{byte(i + 1)})
			_, results[i] = s.ExchangeRemoteMCP(ctx, copy)
		}(i)
	}
	wg.Wait()
	success := 0
	for _, result := range results {
		if result == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("code race successes=%d", success)
	}
	var stored []byte
	must(s.db.QueryRowContext(ctx, s.bind("SELECT token_digest FROM remote_mcp_grants WHERE site_id=? AND grant_id=?"), s.id(site), s.id(id)).Scan(&stored))
	copy(token[:], stored)
	auth := RemoteMCPAuthority{SiteID: site, TokenDigest: token, Configuration: config, Generation: c.Generation, Resource: p.Resource}
	read, err := s.ReadRemoteMCP(ctx, auth)
	must(err)
	if read.Title != "" || read.Body != nil || read.SEODescription != "Saved description" {
		t.Fatal("scope boundary failed")
	}
	other := auth
	other.Resource = "https://other.example/mcp"
	if _, err = s.ReadRemoteMCP(ctx, other); err == nil {
		t.Fatal("wrong resource accepted")
	}
	outsider, err := s.CreateSiteUser(ctx, site, "remote-outsider", "fixture-verifier", UserGrant{Role: "editor"}, false)
	must(err)
	outsiderSession := sha256.Sum256([]byte("outsider session"))
	must(s.CreateUserSession(ctx, site, outsider, 1, outsiderSession, now.Add(time.Hour)))
	if err := s.RevokeRemoteMCP(ctx, site, outsider, id, outsiderSession); err == nil {
		t.Fatal("another actor revoked grant")
	}
	list, _, err := s.ListRemoteMCPConnections(ctx, site, outsider, outsiderSession, uuid.Nil, 10)
	must(err)
	if len(list) != 0 {
		t.Fatal("another actor listed grant")
	}
	secondPending, err := s.CreateRemoteMCPPending(ctx, RemoteMCPPending{SiteID: site, ID: uuid.New(), Generation: c.Generation, Configuration: config, BrowserDigest: browser, ClientID: "desktop", RedirectURI: p.RedirectURI, Resource: p.Resource, Challenge: p.Challenge, RequestedScopes: "article:text article:media"})
	must(err)
	secondCode := sha256.Sum256([]byte("second code"))
	secondGrant, err := s.ApproveRemoteMCP(ctx, RemoteMCPApproval{SiteID: site, PendingID: secondPending.ID, ActorID: actor, ContentID: draft.ContentID, SessionDigest: session, BrowserDigest: browser, Configuration: config, Generation: c.Generation, CodeDigest: secondCode, ContentVersion: draft.Version, DraftRevision: draft.Revision, Scope: EditorialMCPScope{ShareText: true, ShareMedia: true}})
	must(err)
	secondToken := sha256.Sum256([]byte("second token"))
	_, err = s.ExchangeRemoteMCP(ctx, RemoteMCPExchange{SiteID: site, Generation: c.Generation, Configuration: config, CodeDigest: secondCode, TokenDigest: secondToken, ClientID: p.ClientID, RedirectURI: p.RedirectURI, Resource: p.Resource, Challenge: p.Challenge})
	must(err)
	secondAuth := RemoteMCPAuthority{SiteID: site, Generation: c.Generation, Configuration: config, TokenDigest: secondToken, Resource: p.Resource}
	secondRead, err := s.ReadRemoteMCP(ctx, secondAuth)
	must(err)
	if secondRead.Title != "Test" || secondRead.Body == nil || secondRead.SEODescription != "" {
		t.Fatal("text scope exposed the wrong fields")
	}
	if _, err = s.ListRemoteMCPImages(ctx, secondAuth, "", 1); err != nil {
		t.Fatal(err)
	}
	must(s.RevokeRemoteMCP(ctx, site, actor, secondGrant, session))
	if _, err = s.ReadRemoteMCP(ctx, secondAuth); err == nil {
		t.Fatal("revoked token remained usable")
	}
	b := sha256.Sum256([]byte("config B"))
	c, err = s.ConfigureRemoteMCP(ctx, site, c.Generation, true, b)
	must(err)
	c, err = s.ConfigureRemoteMCP(ctx, site, c.Generation, true, config)
	must(err)
	auth.Generation = c.Generation
	if _, err = s.ReadRemoteMCP(ctx, auth); err == nil {
		t.Fatal("config A-B-A revived old token")
	}
	if err := s.VerifyRemoteMCPState(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE remote_mcp_grants SET session_digest=? WHERE site_id=? AND grant_id=?"), make([]byte, 32), s.id(site), s.id(id))
	must(err)
	if err := s.VerifyRemoteMCPState(ctx); err == nil {
		t.Fatal("zero session digest accepted on restore")
	}
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE remote_mcp_grants SET session_digest=? WHERE site_id=? AND grant_id=?"), session[:], s.id(site), s.id(id))
	must(err)
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE remote_mcp_grants SET expires_at=? WHERE site_id=? AND grant_id=?"), now.Add(16*time.Minute), s.id(site), s.id(id))
	must(err)
	if err := s.VerifyRemoteMCPState(ctx); err == nil {
		t.Fatal("extended grant expiry accepted on restore")
	}
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE remote_mcp_grants SET expires_at=? WHERE site_id=? AND grant_id=?"), now.Add(15*time.Minute), s.id(site), s.id(id))
	must(err)
	_, err = s.db.ExecContext(ctx, s.bind(`INSERT INTO `+s.restoreTable()+` (singleton,site_id,cache_epoch,runtime_digest,phase) VALUES (1,?,?,?,'restoring')`), site.String(), uuid.NewString(), strings.Repeat("0", 64))
	must(err)
	must(s.ClearRestoredAccountAccess(ctx))
	must(s.ClearRestoredAccountAccess(ctx))
	restored, err := s.ReadRemoteMCPConfig(ctx, site)
	must(err)
	if restored.Enabled || restored.Generation != c.Generation+1 {
		t.Fatal("restore did not disarm exactly once")
	}
	if err := s.VerifyRemoteMCPState(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestRemoteMCPRestoreSource(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	site := contractSite
	kind := uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	actor, err := s.CreateSiteUser(ctx, site, "remote-restore", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "restore", Key: "article", Label: "Article"}))
	draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, ContentID: uuid.New(), OwnerID: actor, EditorID: actor, Locale: "en", Title: "Saved", Body: []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"description":"Saved description"}}`)})
	must(err)
	session := sha256.Sum256([]byte("restore session"))
	must(s.CreateUserSession(ctx, site, actor, 1, session, time.Now().Add(time.Hour)))
	config := sha256.Sum256([]byte("restore config"))
	state, err := s.ConfigureRemoteMCP(ctx, site, 0, true, config)
	must(err)
	browser := sha256.Sum256([]byte("restore browser"))
	pending, err := s.CreateRemoteMCPPending(ctx, RemoteMCPPending{SiteID: site, ID: uuid.New(), Generation: state.Generation, Configuration: config, BrowserDigest: browser, ClientID: "restore-client", RedirectURI: "https://client.example/callback", Resource: "https://desk.example/mcp", Challenge: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", RequestedScopes: "article:seo"})
	must(err)
	code := sha256.Sum256([]byte("restore code"))
	_, err = s.ApproveRemoteMCP(ctx, RemoteMCPApproval{SiteID: site, PendingID: pending.ID, ActorID: actor, ContentID: draft.ContentID, SessionDigest: session, BrowserDigest: browser, Configuration: config, Generation: state.Generation, CodeDigest: code, ContentVersion: draft.Version, DraftRevision: draft.Revision, Scope: EditorialMCPScope{ShareSEO: true}})
	must(err)
	token := sha256.Sum256([]byte("restore token"))
	_, err = s.ExchangeRemoteMCP(ctx, RemoteMCPExchange{SiteID: site, Generation: state.Generation, Configuration: config, CodeDigest: code, TokenDigest: token, ClientID: pending.ClientID, RedirectURI: pending.RedirectURI, Resource: pending.Resource, Challenge: pending.Challenge})
	must(err)
	must(s.VerifyRemoteMCPState(ctx))
}
func TestRemoteMCPRestored(t *testing.T) {
	ctx, s, _, _ := contractStore(t, true)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.VerifyRemoteMCPState(ctx))
	var before, after time.Time
	must(s.db.QueryRowContext(ctx, s.bind("SELECT expires_at FROM remote_mcp_grants WHERE site_id=?"), s.id(contractSite)).Scan(&before))
	_, err := s.db.ExecContext(ctx, s.bind(`INSERT INTO `+s.restoreTable()+` (singleton,site_id,cache_epoch,runtime_digest,phase) VALUES (1,?,?,?,'restoring')`), contractSite.String(), uuid.NewString(), strings.Repeat("0", 64))
	must(err)
	must(s.ClearRestoredAccountAccess(ctx))
	must(s.ClearRestoredAccountAccess(ctx))
	state, err := s.ReadRemoteMCPConfig(ctx, contractSite)
	must(err)
	if state.Enabled || state.Generation != 2 {
		t.Fatal("native restore did not disarm exactly once")
	}
	must(s.db.QueryRowContext(ctx, s.bind("SELECT expires_at FROM remote_mcp_grants WHERE site_id=?"), s.id(contractSite)).Scan(&after))
	if !before.Equal(after) {
		t.Fatal("restore extended grant retention")
	}
	must(s.VerifyRemoteMCPState(ctx))
}
