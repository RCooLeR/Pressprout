package storage

import (
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSEOReadSelectorsContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	now := sharedMCPClock
	s.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	denied := func(err error) {
		t.Helper()
		if err == nil {
			t.Fatal("SEO released without current exact authority")
		}
	}
	admin := analyticsOperationSession(t, s, contractSite, "seo-admin", UserGrant{Role: "admin"}, true)
	a, b := uuid.New(), uuid.New()
	for _, def := range []TypeDefinition{{SiteID: contractSite, TypeID: a, Namespace: "alpha", Key: "post", Label: "A"}, {SiteID: contractSite, TypeID: b, Namespace: "beta", Key: "post", Label: "B"}} {
		must(s.ProvisionType(ctx, def))
	}
	create := func(typ uuid.UUID, locale string) Snapshot {
		t.Helper()
		item, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: typ, OwnerID: admin.ActorID, EditorID: admin.ActorID, Locale: locale, Title: "SEO", Body: []byte(`[]`)})
		must(err)
		_, err = s.ReconcileContentQuality(ctx, QualityCheck{SiteID: contractSite, ActorID: admin.ActorID, ContentID: item.ContentID, Revision: item.Revision, ExpectedVersion: item.Version, CompleteRules: []string{"missing_alt"}, Findings: []QualityCandidate{{Rule: "missing_alt", Occurrence: "image-1"}}})
		must(err)
		return item
	}
	first := create(a, "en")
	_ = create(a, "en")
	_ = create(a, "uk")
	_ = create(b, "en")

	for _, tc := range []struct {
		name   string
		locale string
		want   int
	}{
		{"locale only", "en", 3},
	} {
		issued, err := s.CreatePersonalKey(ctx, admin, tc.name, PersonalKeyPolicy{Capabilities: keyCapabilities([]string{"listEditorialSEODrafts", "getSEOOverview"}), Locale: tc.locale, ExpiresAt: now.Add(time.Hour)})
		must(err)
		_, digest, err := ParsePersonalKeyCredential(issued.Credential)
		must(err)
		authority := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: admin.ActorID, ExpectedEpoch: admin.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: "getSEOOverview"}
		access, err := s.PrepareSEORead(ctx, authority, authority.Operation, uuid.Nil)
		must(err)
		report, err := s.SEOOverview(ctx, access.Scope, access.ActorID)
		must(err)
		if report.Drafts != tc.want || report.Quality["missing_alt"] != tc.want {
			t.Fatalf("independent %s selector omitted before totals: %+v", tc.name, report)
		}
		authority.Operation = "listEditorialSEODrafts"
		access, err = s.PrepareSEORead(ctx, authority, authority.Operation, uuid.Nil)
		must(err)
		rows, err := s.EditorialSEODrafts(ctx, access.Scope, uuid.Nil, 101)
		must(err)
		if len(rows) != tc.want {
			t.Fatalf("independent %s selector omitted before page: %d", tc.name, len(rows))
		}
		for _, row := range rows {
			if tc.locale != "" && row.Locale != tc.locale {
				t.Fatal("locale selector leaked a draft")
			}
		}
	}
	ops := []string{"listEditorialSEODrafts", "getSEOOverview", "getArticleSEOFocus"}
	policy := PersonalKeyPolicy{Capabilities: keyCapabilities(ops), Locale: "en", ExpiresAt: now.Add(time.Hour)}
	issued, err := s.CreatePersonalKey(ctx, admin, "SEO selected", policy)
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: admin.ActorID, ExpectedEpoch: admin.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: "getSEOOverview"}
	proof, err := s.PrepareSEORead(ctx, key, key.Operation, uuid.Nil)
	must(err)
	overview, err := s.SEOOverview(ctx, proof.Scope, proof.ActorID)
	must(err)
	if overview.Drafts != 3 || overview.Quality["missing_alt"] != 3 {
		t.Fatalf("excluded language reached overview: %+v", overview)
	}
	native, err := s.SEOOverview(ctx, EditorialScope{SiteID: contractSite, Reach: EverythingReach()}, admin.ActorID)
	must(err)
	if native.Drafts != 4 || native.Quality["missing_alt"] != 4 {
		t.Fatalf("native owner counts changed: %+v", native)
	}
	key.Operation = "listEditorialSEODrafts"
	pageProof, err := s.PrepareSEORead(ctx, key, key.Operation, uuid.Nil)
	must(err)
	page, err := s.EditorialSEODrafts(ctx, pageProof.Scope, uuid.Nil, 101)
	must(err)
	if len(page) != 3 {
		t.Fatal("scope applied after page limit", len(page))
	}
	for _, row := range page {
		if row.Locale != "en" {
			t.Fatal("key language not applied")
		}
	}
	sealed, err := s.SealSEOReadItems(ctx, pageProof.Release, page)
	must(err)
	must(s.FenceOperationRelease(ctx, sealed))
	key.Operation = "getArticleSEOFocus"
	focusProof, err := s.PrepareSEORead(ctx, key, key.Operation, first.ContentID)
	must(err)
	_, err = s.ReadSEOFocus(ctx, focusProof)
	must(err)
	wrong := key
	wrong.Operation = "article"
	_, err = s.PrepareSEORead(ctx, wrong, "getArticleSEOFocus", first.ContentID)
	denied(err)
	now = now.Add(2 * time.Hour)
	denied(s.FenceOperationRelease(ctx, focusProof.Release))
	now = sharedMCPClock
	_, err = s.RevokePersonalKey(ctx, admin, key.KeyID, 1)
	must(err)
	denied(s.FenceOperationRelease(ctx, proof.Release))
	denied(s.FenceOperationRelease(ctx, sealed))
	reader := analyticsOperationSession(t, s, contractSite, "seo-editor", UserGrant{Role: agentRole(t, s, contractSite, "translator"), Locale: "en"}, false)
	config, err := s.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("seo-config")))
	must(err)
	delegated := issueAnalyticsOAuth(t, ctx, s, reader, config, ops...)
	oauth, err := s.LookupRemoteMCPOperation(ctx, delegated.authority, "getSEOOverview")
	must(err)
	oauth.ActorID = uuid.Nil // The consenting actor must come from the locked OAuth grant.
	oauthProof, err := s.PrepareSEORead(ctx, oauth, "getSEOOverview", uuid.Nil)
	must(err)
	if oauthProof.ActorID != reader.ActorID || oauthProof.Scope.ContentID != uuid.Nil || !oauthProof.Scope.Reach.Equal(LocaleReach("en")) {
		t.Fatal("OAuth lost actual actor or owner scope")
	}
	must(s.FenceOperationRelease(ctx, oauthProof.Release))
	must(s.RevokeAgentConnection(ctx, reader, delegated.id))
	denied(s.FenceOperationRelease(ctx, oauthProof.Release))
	sessionProof, err := s.PrepareSEORead(ctx, OperationAuthority(reader), "getSEOOverview", uuid.Nil)
	must(err)
	_, err = s.SetManagedSiteUserGrant(ctx, contractSite, admin.ActorID, reader.ActorID, 1, UserGrant{Role: "publisher", Locale: "en"})
	must(err)
	denied(s.FenceOperationRelease(ctx, sessionProof.Release))
	stale := OperationAuthority(admin)
	stale.ExpectedEpoch = uuid.New()
	_, err = s.PrepareSEORead(ctx, stale, "getSEOOverview", uuid.Nil)
	if !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatal("restore fence lost", err)
	}

	// Data-derived missing-target errors recheck expiry after lookup failure.
	s.provisionHook = func(point string) error {
		if point == "site-operation:authority-locked" {
			now = sharedMCPClock.Add(48 * time.Hour)
		}
		return nil
	}
	_, err = s.PrepareSEORead(ctx, OperationAuthority(admin), "getArticleSEOFocus", uuid.New())
	if !errors.Is(err, ErrEditorialCredentials) {
		t.Fatal("expired session learned a target error", err)
	}
	s.provisionHook = nil
	now = sharedMCPClock
	schemaProof, err := s.PrepareSEORead(ctx, OperationAuthority(admin), "getArticleSEOFocus", first.ContentID)
	must(err)
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE content_types SET provisioning_state='failed' WHERE site_id=? AND type_id=?"), s.id(contractSite), s.id(a))
	must(err)
	denied(s.FenceOperationRelease(ctx, schemaProof.Release))
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE content_types SET provisioning_state='active' WHERE site_id=? AND type_id=?"), s.id(contractSite), s.id(a))
	must(err)
	emptySite := uuid.New()
	emptyAdmin := analyticsOperationSession(t, s, emptySite, "seo-empty", UserGrant{Role: "admin"}, true)
	empty, err := s.PrepareSEORead(ctx, OperationAuthority(emptyAdmin), "getSEOOverview", uuid.Nil)
	must(err)
	must(s.FenceOperationRelease(ctx, empty.Release))
	sessionFocus, err := s.PrepareSEORead(ctx, OperationAuthority(admin), "getArticleSEOFocus", first.ContentID)
	must(err)
	_, err = s.Trash(ctx, PublicationChange{SiteID: contractSite, ContentID: first.ContentID, ActorID: admin.ActorID, ExpectedVersion: first.Version})
	must(err)
	denied(s.FenceOperationRelease(ctx, sessionFocus.Release))
}
