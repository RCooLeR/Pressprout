package storage

import (
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// TestAgentSiteApprovalAndDCRContract verifies migrations 348 and 349 end-to-end:
// site-wide approval requests (purgeCache, saveSiteDesign, createContentType,
// updateContentTypeSchema) and opt-in loopback-only DCR registration, lookup,
// and revocation when allow_loopback_dcr is turned off.
func TestAgentSiteApprovalAndDCRContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	admin := agentContractSession(t, s, "dcr-admin", UserGrant{Role: "admin"}, true)
	_, err := s.SetModule(ctx, builtinmodules.APIKeys, true)
	must(err)
	_, err = s.SetModule(ctx, builtinmodules.Agents, true)
	must(err)
	config, err := s.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("dcr contract config")))
	must(err)

	// 1. DCR is refused while allow_loopback_dcr is off (default).
	if _, err := s.RegisterAgentDCRClient(ctx, contractSite, "Local CLI", []string{"http://127.0.0.1:4321/cb"}); !errors.Is(err, ErrAgentClient) {
		t.Fatalf("DCR succeeded while disabled: %v", err)
	}

	// 2. Enable allow_loopback_dcr and register a loopback client.
	st, err := s.SetAgentSettings(ctx, admin, 0, AgentSettings{
		AllowLoopbackDCR:        true,
		ConnectionLifetimeHours: DefaultAgentConnectionHours,
	})
	must(err)
	if !st.AllowLoopbackDCR {
		t.Fatal("expected AllowLoopbackDCR to persist as true")
	}
	client, err := s.RegisterAgentDCRClient(ctx, contractSite, "Local CLI", []string{"http://127.0.0.1:4321/cb"})
	must(err)
	if !IsDCRClientID(client.ClientID) {
		t.Fatalf("unexpected DCR client_id %q", client.ClientID)
	}
	if client.ExpiresAt.Sub(client.CreatedAt) > 15*time.Minute {
		t.Error("an unapproved registration reserved long-lived capacity")
	}
	lookedUp, err := s.LookupAgentDCRClient(ctx, contractSite, client.ClientID)
	must(err)
	if lookedUp.ClientName != "Local CLI" || len(lookedUp.RedirectURIs) != 1 {
		t.Fatalf("unexpected DCR lookup: %+v", lookedUp)
	}

	// 3. Connect as the DCR client and submit a site-wide approval request (purgeCache).
	f := agentFixture{config: config, client: client.ClientID}
	p, browser := f.pending(t, ctx, s, "settings themes")
	code, err := f.approve(ctx, s, admin, p, browser, "settings", "themes")
	must(err)
	approved, err := s.LookupAgentDCRClient(ctx, contractSite, client.ClientID)
	must(err)
	if approved.ExpiresAt.Before(client.CreatedAt.Add(DCRClientLifetime)) {
		t.Fatal("approval did not retain the client")
	}
	// A full registration table should still admit another provisional client
	// while retaining any registration approved by an operator.
	for range MaxSiteDCRClients {
		_, err = s.RegisterAgentDCRClient(ctx, contractSite, "Local CLI", client.RedirectURIs)
		must(err)
	}
	_, err = s.LookupAgentDCRClient(ctx, contractSite, client.ClientID)
	must(err)
	token, _, err := f.exchange(ctx, s, p, code)
	must(err)

	req, err := s.CreateAgentRequest(ctx, token, "purgeCache", uuid.Nil, []byte(`{}`))
	must(err)
	if req.Operation != "purgeCache" || req.ContentID != uuid.Nil || req.Locale != "" {
		t.Fatalf("unexpected site approval request: %+v", req)
	}
	items, _, err := s.ListAgentRequests(ctx, admin, "pending", uuid.Nil, 50)
	must(err)
	if len(items) != 1 || !items[0].CanDecide || items[0].ID != req.ID {
		t.Fatalf("expected admin to see and decide site approval request, got: %+v", items)
	}
	decided, err := s.ReadAgentRequestDecision(ctx, admin, req.ID)
	must(err)
	if decided.Operation != "purgeCache" {
		t.Fatalf("unexpected decided op: %+v", decided)
	}
	must(s.DecideAgentRequest(ctx, admin, req.ID, "approved", ""))
	must(s.FinishAgentRequest(ctx, admin, req.ID, true, `{"purged":true}`))

	must(s.SetAgentDirectPublication(ctx, admin, req.ConnectionID, true))
	must(s.SetAgentDirectPublication(ctx, admin, req.ConnectionID, false))
	for _, op := range []string{"updateContentTypeSchema", "purgeCache"} {
		queued, err := s.CreateAgentRequest(ctx, token, op, uuid.Nil, []byte(`{}`))
		must(err)
		if queued.Status != "pending" {
			t.Fatalf("%s status = %s", op, queued.Status)
		}
	}

	// 4. Turning allow_loopback_dcr OFF revokes existing DCR connections.
	_, err = s.SetAgentSettings(ctx, admin, st.Version, AgentSettings{
		AllowLoopbackDCR:        false,
		ConnectionLifetimeHours: DefaultAgentConnectionHours,
	})
	must(err)
	if _, err := s.ReadAgentSession(ctx, token); err == nil {
		t.Fatal("expected DCR agent connection to be revoked after disabling allow_loopback_dcr")
	}
}
