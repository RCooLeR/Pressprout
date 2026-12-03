package storage

import (
	"crypto/sha256"
	"github.com/google/uuid"
	"testing"
	"time"
)

func TestAnalyticsOperationsAmbiguityContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	s.now = func() time.Time { return sharedMCPClock }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	a := analyticsOperationSession(t, s, contractSite, "analytics-ambiguity", UserGrant{Role: "admin"}, true)
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "analytics", Key: "ambiguity", Label: "Original article"}))
	draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: a.ActorID, EditorID: a.ActorID, Locale: "en", Title: "Distinct authority shapes", Body: []byte("[]")})
	must(err)
	config, err := s.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("ambiguity config")))
	must(err)
	old := issueSharedMCPFixture(t, ctx, s, a, draft.ContentID, config, EditorialMCPScope{ShareFullRead: true, ShareHistory: true}, [32]byte{})
	current := issueAnalyticsOAuth(t, ctx, s, a, config, "admin:read", "getAnalyticsSummary")
	var oldCode []byte
	must(s.db.QueryRowContext(ctx, s.bind("SELECT code_digest FROM remote_mcp_grants WHERE site_id=? AND grant_id=?"), s.id(contractSite), s.id(old.id)).Scan(&oldCode))
	for _, column := range []string{"grant_id", "code_digest", "token_digest"} {
		// Corruption across tables is not prevented by each table's unique index.
		// Simulate an imported ambiguous identity without disabling constraints.
		value, original := any(s.id(current.id)), any(s.id(old.id))
		if column == "code_digest" {
			value, original = current.code[:], oldCode
		}
		if column == "token_digest" {
			value, original = current.authority.TokenDigest[:], old.authority.TokenDigest[:]
		}
		_, err = s.db.ExecContext(ctx, s.bind("UPDATE remote_mcp_grants SET "+column+"=? WHERE site_id=? AND grant_id=?"), value, s.id(contractSite), s.id(old.id))
		must(err)
		if err := s.VerifyRemoteMCPState(ctx); err == nil {
			t.Fatalf("restore accepted cross-format %s ambiguity", column)
		}
		if column == "token_digest" {
			if _, err := s.RemoteMCPSitePermissions(ctx, current.authority); err == nil {
				t.Fatal("ambiguous bearer selected site row")
			}
			if _, err := s.RemoteMCPPermissions(ctx, current.authority); err == nil {
				t.Fatal("ambiguous bearer selected article row")
			}
		}
		if column == "code_digest" {
			_, err := s.ExchangeRemoteMCP(ctx, RemoteMCPExchange{SiteID: contractSite, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: current.code, TokenDigest: [32]byte{7}, ClientID: current.pending.ClientID, RedirectURI: current.pending.RedirectURI, Resource: current.pending.Resource, Challenge: current.pending.Challenge})
			if err == nil {
				t.Fatal("ambiguous code selected first matching shape")
			}
		}
		if column == "grant_id" {
			if err := s.RevokeRemoteMCP(ctx, contractSite, a.ActorID, current.id, a.SessionDigest); err == nil {
				t.Fatal("ambiguous grant ID revoked an arbitrary row")
			}
		}
		where := s.id(old.id)
		if column == "grant_id" {
			where = s.id(current.id)
		}
		_, err = s.db.ExecContext(ctx, s.bind("UPDATE remote_mcp_grants SET "+column+"=? WHERE site_id=? AND grant_id=?"), original, s.id(contractSite), where)
		must(err)
		must(s.VerifyRemoteMCPState(ctx))
	}
	// Aggregate admission counts both shapes. Each individual table remains
	// below its historical cap, while their combined quota is exactly full.
	articleColumns := "site_id,grant_id,config_digest,config_generation,actor_id,session_digest,content_id,content_version,draft_revision,share_text,share_seo,share_media,code_digest,code_expires_at,code_consumed,token_digest,approved_at,expires_at,revoked,client_id,redirect_uri,resource_uri,challenge,full_read,save_draft,read_history,grant_format"
	articleSelect := "site_id,?,config_digest,config_generation,actor_id,session_digest,content_id,content_version,draft_revision,share_text,share_seo,share_media,?,code_expires_at,code_consumed,?,approved_at,expires_at,revoked,client_id,redirect_uri,resource_uri,challenge,full_read,save_draft,read_history,grant_format"
	added := []uuid.UUID{}
	for i := 0; i < remoteMCPGrantLimit-2; i++ {
		id := uuid.New()
		code, token := sha256.Sum256([]byte(id.String()+"code")), sha256.Sum256([]byte(id.String()+"token"))
		_, err = s.db.ExecContext(ctx, s.bind("INSERT INTO remote_mcp_grants("+articleColumns+") SELECT "+articleSelect+" FROM remote_mcp_grants WHERE site_id=? AND grant_id=?"), s.id(id), code[:], token[:], s.id(contractSite), s.id(old.id))
		must(err)
		added = append(added, id)
	}
	must(s.VerifyRemoteMCPState(ctx))
	browser, code := sha256.Sum256([]byte("quota browser")), sha256.Sum256([]byte("quota code"))
	pending, err := s.CreateRemoteMCPPending(ctx, RemoteMCPPending{SiteID: contractSite, ID: uuid.New(), Generation: config.Generation, Configuration: config.Fingerprint, BrowserDigest: browser, ClientID: "quota-client", RedirectURI: current.pending.RedirectURI, Resource: current.pending.Resource, Challenge: current.pending.Challenge, RequestedScopes: "admin:read"})
	must(err)
	if _, err := s.ApproveRemoteMCP(ctx, RemoteMCPApproval{SiteID: contractSite, PendingID: pending.ID, ActorID: a.ActorID, SessionDigest: a.SessionDigest, ExpectedEpoch: a.ExpectedEpoch, Generation: config.Generation, Configuration: config.Fingerprint, BrowserDigest: browser, CodeDigest: code, Operations: []string{"getAnalyticsSummary"}}); err == nil {
		t.Fatal("site table doubled aggregate grant quota")
	}
	// Restore also rejects an imported combined over-quota population.
	extra := uuid.New()
	_, err = s.db.ExecContext(ctx, s.bind("INSERT INTO remote_mcp_grants("+articleColumns+") SELECT "+articleSelect+" FROM remote_mcp_grants WHERE site_id=? AND grant_id=?"), s.id(extra), sha256Bytes("extra-code"), sha256Bytes("extra-token"), s.id(contractSite), s.id(old.id))
	must(err)
	if err := s.VerifyRemoteMCPState(ctx); err == nil {
		t.Fatal("restore accepted split-table quota overflow")
	}
	added = append(added, extra)
	for _, id := range added {
		_, err = s.db.ExecContext(ctx, s.bind("DELETE FROM remote_mcp_grants WHERE site_id=? AND grant_id=?"), s.id(contractSite), s.id(id))
		must(err)
	}
	must(s.VerifyRemoteMCPState(ctx))
}
func sha256Bytes(value string) []byte { digest := sha256.Sum256([]byte(value)); return digest[:] }
