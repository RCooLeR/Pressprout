package storage

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSiteManagedCapabilitiesNoCrossGrantEscalation(t *testing.T) {
	gardenA := uuid.New()
	userID := uuid.New()
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	// Site-wide CapUsers-only custom role + single-garden garden_admin grant.
	grants := []Grant{
		{
			Role:         "custom:user-mgr",
			Capabilities: capUsers,
			AllGardens:   true,
			AllLocales:   true,
			AllTypes:     true,
		},
		{
			Role:             "garden_admin",
			Gardens:          []uuid.UUID{gardenA},
			effectiveGardens: []uuid.UUID{gardenA},
			AllLocales:       true,
			AllTypes:         true,
		},
	}
	ug := buildUserGrant(userID, grants, nil)
	acc := ug.Access()

	// Scoped garden_admin must not expand site-wide manageable capabilities.
	if manages(acc, "custom:escalated", capPublish|capSettings) {
		t.Fatal("scoped garden_admin escalated site-wide manages() beyond CapUsers")
	}
	if !manages(acc, "custom:users-only", capUsers) {
		t.Fatal("site-wide CapUsers holder should still manage CapUsers-only role")
	}

	// Assigning a site-wide publisher grant must fail per-grant domination.
	siteWidePublisher := Grant{
		Role:       "publisher",
		AllGardens: true,
		AllLocales: true,
		AllTypes:   true,
	}
	if actorCoversGrant(grants, siteWidePublisher, now) {
		t.Fatal("actor with site-wide CapUsers + garden_admin must not dominate site-wide publisher grant")
	}

	// Temporary site-wide CapUsers grant must not dominate a permanent grant.
	ends := now.Add(24 * time.Hour)
	tempGrants := []Grant{
		{
			Role:         "custom:temp-mgr",
			Capabilities: capUsers | capContent,
			AllGardens:   true,
			AllLocales:   true,
			AllTypes:     true,
			EndsAt:       &ends,
		},
	}
	permanentEditor := Grant{
		Role:         "custom:temp-mgr",
		Capabilities: capUsers | capContent,
		AllGardens:   true,
		AllLocales:   true,
		AllTypes:     true,
	}
	if actorCoversGrant(tempGrants, permanentEditor, now) {
		t.Fatal("temporary CapUsers grant must not dominate a permanent grant")
	}
	shorter := now.Add(12 * time.Hour)
	shorterEditor := permanentEditor
	shorterEditor.EndsAt = &shorter
	if !actorCoversGrant(tempGrants, shorterEditor, now) {
		t.Fatal("temporary CapUsers grant should dominate a grant expiring earlier")
	}
}

func TestAgentGrantsOfIsolatesNonAgentGrants(t *testing.T) {
	sandbox := uuid.New()
	prod := uuid.New()
	userID := uuid.New()

	grants := []Grant{
		{
			Role:             "custom:sandbox-ai",
			Capabilities:     capAgents | capContent,
			Gardens:          []uuid.UUID{sandbox},
			effectiveGardens: []uuid.UUID{sandbox},
			AllLocales:       true,
			AllTypes:         true,
		},
		{
			Role:             "custom:prod-ops",
			Capabilities:     capSettings | capPublish | capContent,
			Gardens:          []uuid.UUID{prod},
			effectiveGardens: []uuid.UUID{prod},
			AllLocales:       true,
			AllTypes:         true,
		},
	}
	ug := buildUserGrant(userID, grants, nil)

	eligible := agentEligible(ug)
	if eligible&(capSettings|capPublish) != 0 {
		t.Fatalf("non-agent grant leaked settings/publish into agentEligible: %b", eligible)
	}
	if eligible&capContent == 0 {
		t.Fatal("agent-bearing sandbox grant should retain content scope")
	}

	narrowed := agentGrantsOf(ug).Access().narrowCapabilities(capContent | capSettings | capPublish)
	if narrowed.Site(CapSettings) || narrowed.Place(CapPublish, PlaceIn(prod)) || narrowed.Place(CapContent, PlaceIn(prod)) {
		t.Fatal("non-agent production grant leaked into narrowed agent Access")
	}
	if !narrowed.Place(CapContent, PlaceIn(sandbox)) {
		t.Fatal("agent-bearing sandbox grant should remain usable in sandbox")
	}
}

func TestAgentGrantsOfIncludesSameGardenViewerOnly(t *testing.T) {
	gardenG := uuid.New()
	prod := uuid.New()
	typeID := uuid.New()
	ownerID := uuid.New()
	userID := uuid.New()

	// 1. Same-garden (ja Editor+Agents) + (en Viewer) -> agent reads en, cannot edit en, edits ja.
	sameGardenGrants := []Grant{
		{
			Role:             "custom:ja-editor-ai",
			Capabilities:     capAgents | capContent,
			Gardens:          []uuid.UUID{gardenG},
			effectiveGardens: []uuid.UUID{gardenG},
			Locales:          []string{"ja"},
			AllTypes:         true,
		},
		{
			Role:             "viewer",
			Gardens:          []uuid.UUID{gardenG},
			effectiveGardens: []uuid.UUID{gardenG},
			Locales:          []string{"en"},
			AllTypes:         true,
		},
	}
	sameUG := buildUserGrant(userID, sameGardenGrants, nil)
	narrowed := agentGrantsOf(sameUG).Access().narrowCapabilities(capContent)
	enTarget := TargetFor(gardenG, "en", typeID, ownerID)
	jaTarget := TargetFor(gardenG, "ja", typeID, ownerID)
	if !narrowed.Item(CapReadDraft, enTarget) {
		t.Fatal("same-garden en Viewer grant should allow agent to read en drafts in Garden G")
	}
	if narrowed.Item(CapContent, enTarget) {
		t.Fatal("same-garden en Viewer grant must not allow agent to edit en drafts")
	}
	if narrowed.Item(CapComment, enTarget) {
		t.Fatal("same-garden en Viewer grant must not allow agent to comment on en drafts")
	}
	if !narrowed.Item(CapContent, jaTarget) {
		t.Fatal("agent-bearing ja grant should still allow editing ja drafts in Garden G")
	}

	// 2. Different-garden (sandbox Editor+Agents) + (prod Viewer) -> agent CANNOT read prod.
	diffGardenGrants := []Grant{
		{
			Role:             "custom:sandbox-ai",
			Capabilities:     capAgents | capContent,
			Gardens:          []uuid.UUID{gardenG},
			effectiveGardens: []uuid.UUID{gardenG},
			AllLocales:       true,
			AllTypes:         true,
		},
		{
			Role:             "viewer",
			Gardens:          []uuid.UUID{prod},
			effectiveGardens: []uuid.UUID{prod},
			AllLocales:       true,
			AllTypes:         true,
		},
	}
	diffUG := buildUserGrant(userID, diffGardenGrants, nil)
	diffAcc := agentGrantsOf(diffUG).Access().narrowCapabilities(capContent)
	if diffAcc.Item(CapReadDraft, TargetFor(prod, "en", typeID, ownerID)) {
		t.Fatal("different-garden prod Viewer grant leaked into sandbox agent Access")
	}
	if !diffAcc.Item(CapContent, TargetFor(gardenG, "en", typeID, ownerID)) {
		t.Fatal("sandbox agent-bearing grant should still work in sandbox")
	}

	// 3. Single-garden (sandbox Editor+Agents) + AllGardens (en Viewer) -> narrowed to sandbox only.
	allGardensViewer := []Grant{
		{
			Role:             "custom:sandbox-ai",
			Capabilities:     capAgents | capContent,
			Gardens:          []uuid.UUID{gardenG},
			effectiveGardens: []uuid.UUID{gardenG},
			Locales:          []string{"ja"},
			AllTypes:         true,
		},
		{
			Role:       "viewer",
			AllGardens: true,
			Locales:    []string{"en"},
			AllTypes:   true,
		},
	}
	narrowedViewerAcc := agentGrantsOf(buildUserGrant(userID, allGardensViewer, nil)).Access().narrowCapabilities(capContent)
	if !narrowedViewerAcc.Item(CapReadDraft, TargetFor(gardenG, "en", typeID, ownerID)) {
		t.Fatal("AllGardens en Viewer should remain readable in sandbox")
	}
	if narrowedViewerAcc.Item(CapReadDraft, TargetFor(prod, "en", typeID, ownerID)) {
		t.Fatal("AllGardens en Viewer must be narrowed to agent gardens and not expose prod")
	}

	// 4. Viewer-only user with no agent-bearing grants gets nothing.
	viewerOnly := buildUserGrant(userID, []Grant{{Role: "viewer", AllGardens: true, AllLocales: true, AllTypes: true}}, nil)
	if len(agentGrantsOf(viewerOnly).Grants) != 0 {
		t.Fatal("viewer without any agent-bearing grant must not receive agent grants")
	}
}
