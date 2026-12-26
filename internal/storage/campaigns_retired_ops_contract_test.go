package storage

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/content"
)

// TestCampaignsRetiredFieldsOpsContract exercises F19 (large transactional
// campaigns >20 members + atomic launch/rollback + withdraw), F22 (retired
// fields), F31 (OIDC group sync & verified-domain JIT provisioning), F32 (menu
// history & restore from navigation_menu_audit), and F33 (WordPress modified_at
// preservation + seo.image_version_id rendition access) across all 3 engines.
func TestCampaignsRetiredFieldsOpsContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	now := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }

	installed, err := store.InstallSite(ctx, "ops-admin", "fixture-verifier", builtinmodules.Defaults())
	if err != nil {
		t.Fatalf("InstallSite: %v", err)
	}
	site, host := installed.SiteID, installed.HostID
	adminCred, err := store.SiteUserCredential(ctx, site, "ops-admin")
	if err != nil {
		t.Fatalf("SiteUserCredential: %v", err)
	}
	admin := adminCred.UserID
	scope := EditorialScope{SiteID: site, Reach: EverythingReach()}
	typeID := uuid.New()
	reqFieldID := uuid.New()
	if err := store.ProvisionType(ctx, TypeDefinition{
		SiteID: site, TypeID: typeID, Namespace: "ops", Key: "article", Label: "Article",
		Fields: []FieldDefinition{
			{ID: reqFieldID, Key: "legacy_code", Label: "Legacy Code", Kind: "text", Required: true},
		},
	}); err != nil {
		t.Fatalf("ProvisionType: %v", err)
	}

	// 1. F22: Retired fields waive required checks, preserve old revisions, and drop from AI summaries.
	v1Text := "OLD-1"
	draft1, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, TypeID: typeID, OwnerID: admin, EditorID: admin,
		Locale: "en", Title: "With legacy field", Body: []byte("[]"),
		Values: []FieldValue{{ID: uuid.New(), FieldID: reqFieldID, Kind: "text", State: "scalar", Text: &v1Text}},
	})
	if err != nil {
		t.Fatalf("CreateDraft with required field: %v", err)
	}
	statusBefore, err := store.TypeSchemaStatus(ctx, site, typeID)
	if err != nil {
		t.Fatalf("TypeSchemaStatus: %v", err)
	}
	retiredDef := statusBefore.Definition
	retiredDef.Fields[0].Retired = true
	plan, err := store.ApplySchemaImport(ctx, retiredDef, statusBefore.Version)
	if err != nil || plan.Schema == nil {
		t.Fatalf("ApplySchemaImport retire field: plan=%+v err=%v", plan, err)
	}
	if _, err := store.SaveDraft(ctx, SaveDraftInput{
		ContentID: draft1.ContentID, TypeID: typeID, EditorID: admin,
		ExpectedVersion: draft1.Version, Title: "Without retired field", Body: []byte("[]"),
	}); err != nil {
		t.Fatalf("SaveDraft omitting retired required field failed: %v", err)
	}
	rev1, err := store.GetRevision(ctx, draft1.ContentID, typeID, 1)
	if err != nil || len(rev1.Values) != 1 || rev1.Values[0].Text == nil || *rev1.Values[0].Text != "OLD-1" {
		t.Fatalf("old revision did not preserve retired field value: %+v err=%v", rev1.Values, err)
	}
	if !plan.Schema.Definition.Fields[0].Retired {
		t.Fatalf("expected retired flag persisted on active schema: %+v", plan.Schema.Definition.Fields[0])
	}

	// 2. F19: >20 campaign members + atomic LaunchCampaignNow rollback + launch + WithdrawCampaign.
	bigActions := make([]CampaignAction, 25)
	for i := range 25 {
		item, err := store.CreateDraft(ctx, CreateDraftInput{
			SiteID: site, TypeID: typeID, OwnerID: admin, EditorID: admin,
			Locale: "en", Title: fmt.Sprintf("Bulk %d", i+1), Body: []byte("[]"),
		})
		if err != nil {
			t.Fatalf("CreateDraft bulk %d: %v", i, err)
		}
		bigActions[i] = CampaignAction{
			ContentID: item.ContentID, ExpectedVersion: item.Version, Revision: item.Revision,
			Action: "publish", Path: fmt.Sprintf("/bulk-%d", i+1), Visibility: "public",
			DueAt: now.Add(time.Hour), Timezone: "UTC",
		}
	}
	bigCampaign, err := store.ProposeCampaign(ctx, site, host, admin, CampaignProposal{
		ID: uuid.New(), Title: "25-item launch", Actions: bigActions,
	})
	if err != nil || len(bigCampaign.Members) != 25 {
		t.Fatalf("ProposeCampaign 25 members: len=%d err=%v", len(bigCampaign.Members), err)
	}

	// Atomic rollback test: member B has pending editorial review -> LaunchCampaignNow rolls back member A too!
	reviewerID, err := store.CreateSiteUser(ctx, site, "ops-reviewer", "fixture-verifier", UserGrant{Role: "publisher"}, false)
	if err != nil {
		t.Fatalf("CreateSiteUser reviewer: %v", err)
	}
	artA, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typeID, OwnerID: admin, EditorID: admin, Locale: "en", Title: "Atomic A", Body: []byte("[]")})
	if err != nil {
		t.Fatalf("CreateDraft A: %v", err)
	}
	artB, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typeID, OwnerID: admin, EditorID: admin, Locale: "en", Title: "Atomic B", Body: []byte("[]")})
	if err != nil {
		t.Fatalf("CreateDraft B: %v", err)
	}
	revReq, err := store.SubmitEditorialReview(ctx, EditorialReviewRequest{
		SiteID: site, ContentID: artB.ContentID, ActorID: admin, ReviewerID: reviewerID,
		Revision: artB.Revision, ExpectedVersion: artB.Version,
	})
	if err != nil {
		t.Fatalf("SubmitEditorialReview: %v", err)
	}
	atomicProp := CampaignProposal{
		ID: uuid.New(), Title: "Atomic launch",
		Actions: []CampaignAction{
			{ContentID: artA.ContentID, ExpectedVersion: artA.Version, Revision: artA.Revision, Action: "publish", Path: "/atomic-a", Visibility: "public", DueAt: now.Add(time.Hour), Timezone: "UTC"},
			{ContentID: artB.ContentID, ExpectedVersion: revReq.Version, Revision: artB.Revision, Action: "publish", Path: "/atomic-b", Visibility: "public", DueAt: now.Add(time.Hour), Timezone: "UTC"},
		},
	}
	if _, err := store.ProposeCampaign(ctx, site, host, admin, atomicProp); err != nil {
		t.Fatalf("ProposeCampaign atomic: %v", err)
	}
	if _, err := store.LaunchCampaignNow(ctx, scope, host, admin, atomicProp.ID); !errors.Is(err, ErrReviewRequired) {
		t.Fatalf("expected ErrReviewRequired on unapproved member, got %v", err)
	}
	if _, _, err := store.ResolvePublic(ctx, site, host, "/atomic-a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("atomic rollback failed: /atomic-a was published despite member B failure (err=%v)", err)
	}
	// Approve review and propose fresh campaign with current content version.
	if _, err := store.DecideEditorialReview(ctx, EditorialReviewDecision{
		SiteID: site, ContentID: artB.ContentID, ActorID: reviewerID,
		Revision: artB.Revision, ExpectedVersion: revReq.Version, Decision: "approved",
	}); err != nil {
		t.Fatalf("DecideEditorialReview: %v", err)
	}
	statusB, err := store.ContentStatus(ctx, site, artB.ContentID)
	if err != nil {
		t.Fatalf("ContentStatus B: %v", err)
	}
	atomicProp.ID = uuid.New()
	atomicProp.Actions[1].ExpectedVersion = statusB.Version
	if _, err := store.ProposeCampaign(ctx, site, host, admin, atomicProp); err != nil {
		t.Fatalf("ProposeCampaign approved: %v", err)
	}
	launched, err := store.LaunchCampaignNow(ctx, scope, host, admin, atomicProp.ID)
	if err != nil || launched.AuthorizedAt == nil || len(launched.Receipt) != 2 {
		t.Fatalf("LaunchCampaignNow: %+v err=%v", launched, err)
	}
	if _, _, err := store.ResolvePublic(ctx, site, host, "/atomic-a"); err != nil {
		t.Fatalf("/atomic-a not live after launch: %v", err)
	}
	if _, _, err := store.ResolvePublic(ctx, site, host, "/atomic-b"); err != nil {
		t.Fatalf("/atomic-b not live after launch: %v", err)
	}
	if _, err := store.WithdrawCampaign(ctx, scope, host, admin, atomicProp.ID); err != nil {
		t.Fatalf("WithdrawCampaign: %v", err)
	}
	for _, p := range []string{"/atomic-a", "/atomic-b"} {
		if _, _, err := store.ResolvePublic(ctx, site, host, p); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s still live after WithdrawCampaign (err=%v)", p, err)
		}
	}

	// 3. F31: OIDC group mapping & verified-domain JIT provisioning.
	issuer := "https://idp.ops.example"
	if _, _, err := store.SyncFederatedAccount(ctx, FederatedProvisionInput{
		SiteID: site, Issuer: issuer, Subject: "sub-1", Email: "alice@example.org", Roles: []string{"editor"}, AllowCreate: false,
	}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound when AllowCreate=false, got %v", err)
	}
	jitUserID, created, err := store.SyncFederatedAccount(ctx, FederatedProvisionInput{
		SiteID: site, Issuer: issuer, Subject: "sub-1", Email: "alice@example.org", Roles: []string{"editor"}, AllowCreate: true,
	})
	if err != nil || !created || jitUserID == uuid.Nil {
		t.Fatalf("SyncFederatedAccount JIT create: id=%s created=%v err=%v", jitUserID, created, err)
	}
	syncedID, createdAgain, err := store.SyncFederatedAccount(ctx, FederatedProvisionInput{
		SiteID: site, Issuer: issuer, Subject: "sub-1", Email: "alice@example.org", Roles: []string{"publisher"}, AllowCreate: false,
	})
	if err != nil || createdAgain || syncedID != jitUserID {
		t.Fatalf("SyncFederatedAccount role sync: id=%s created=%v err=%v", syncedID, createdAgain, err)
	}
	tokDigest := sha256.Sum256([]byte("jit-session-token"))
	if err := store.CreateFederatedSession(ctx, site, issuer, "sub-1", tokDigest, now.Add(time.Hour)); err != nil {
		t.Fatalf("CreateFederatedSession for JIT user: %v", err)
	}

	// 4. F32: Menu history list and restore from navigation_menu_audit.
	if _, err := store.SaveNavigationMenu(ctx, site, admin, "en", "primary", 0, []NavigationEntry{
		{Label: "Home", URL: "/"},
	}); err != nil {
		t.Fatalf("SaveNavigationMenu v1: %v", err)
	}
	if _, err := store.SaveNavigationMenu(ctx, site, admin, "en", "primary", 1, []NavigationEntry{
		{Label: "Home", URL: "/"},
		{Label: "About", URL: "/about"},
	}); err != nil {
		t.Fatalf("SaveNavigationMenu v2: %v", err)
	}
	history, err := store.ListNavigationMenuHistoryInGarden(ctx, site, uuid.Nil, "en", "primary", 10)
	if err != nil || len(history) != 2 || history[0].Version != 2 || history[1].Version != 1 || len(history[1].Entries) != 1 {
		t.Fatalf("ListNavigationMenuHistoryInGarden: %+v err=%v", history, err)
	}
	restoredMenu, err := store.RestoreNavigationMenuVersionInGarden(ctx, site, uuid.Nil, admin, "en", "primary", 2, 1)
	if err != nil || restoredMenu.Version != 3 || len(restoredMenu.Entries) != 1 || restoredMenu.Entries[0].Label != "Home" {
		t.Fatalf("RestoreNavigationMenuVersionInGarden: %+v err=%v", restoredMenu, err)
	}

	// 5. F33: WordPress modified_at preservation + seo.image_version_id rendition access.
	pubTime := time.Date(2024, 1, 10, 9, 0, 0, 0, time.UTC)
	modTime := time.Date(2025, 6, 15, 14, 30, 0, 0, time.UTC)
	seoImgVer, err := store.RegisterPrivateFileVersion(ctx, site, PrivateFileVersion{
		Name: "og.jpg", ContentType: "image/jpeg",
		Size: 1024, Checksum: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	})
	if err != nil {
		t.Fatalf("RegisterPrivateFileVersion: %v", err)
	}
	if err := store.SetFeaturedRendition(ctx, site, seoImgVer.ID, &FeaturedRendition{
		Checksum: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Size: 1024, Width: 1200, Height: 630, MediaType: content.JPEGRendition,
	}); err != nil {
		t.Fatalf("SetFeaturedRendition: %v", err)
	}
	seoBody, err := json.Marshal(map[string]any{
		"format":  "pressprout.blocks",
		"version": 1,
		"blocks":  []any{},
		"seo":     map[string]any{"image_version_id": seoImgVer.ID.String()},
	})
	if err != nil {
		t.Fatalf("marshal seo body: %v", err)
	}
	wpRes, err := store.ImportWordPressItem(ctx, WordPressImportInput{
		SourceKey:   "wp-ops",
		ExternalID:  99,
		Fingerprint: sha256.Sum256(seoBody),
		Draft: CreateDraftInput{
			SiteID: site, TypeID: typeID, OwnerID: admin, EditorID: admin,
			Locale: "en", Title: "Imported Mod", Slug: "imported-mod", Body: seoBody,
		},
		Attribution: WordPressAttribution{PublishedAt: pubTime},
		ModifiedAt:  modTime,
		PublishPath: "/imported-mod",
		HostID:      host,
	})
	if err != nil || !wpRes.Published {
		t.Fatalf("ImportWordPressItem: %+v err=%v", wpRes, err)
	}
	pub, _, err := store.ResolvePublic(ctx, site, host, "/imported-mod")
	if err != nil {
		t.Fatalf("ResolvePublic imported-mod: %v", err)
	}
	if !pub.PublishedAt.Equal(pubTime) || !pub.UpdatedAt.Equal(modTime) {
		t.Fatalf("WordPress dates mismatch: PublishedAt=%v (want %v), UpdatedAt=%v (want %v)", pub.PublishedAt, pubTime, pub.UpdatedAt, modTime)
	}
	rend, err := store.PublishedFeaturedRendition(ctx, site, host, wpRes.ContentID, seoImgVer.ID)
	if err != nil || rend.Width != 1200 {
		t.Fatalf("PublishedFeaturedRendition for seo.image_version_id failed: %+v err=%v", rend, err)
	}
}
