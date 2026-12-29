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
