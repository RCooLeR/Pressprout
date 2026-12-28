package storage

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// TestGardenRolesAndSharedFieldsStorageContract verifies Step 7a & 7b storage invariants
// across PostgreSQL, MySQL, and MariaDB:
// 1. Viewer (read/preview drafts only), Author (own drafts only across Go Access, SQL Reach,
//    and SQL User-Finder / PreviewTarget), Reviewer (approve/request changes/comment without
//    publish), and Trash capability (drafts + restore vs published articles requiring Publish).
// 2. Owner Q3 shared-field EveryLanguage rule: single-language editor can save localized changes
//    when shared values stay unchanged, is refused with ErrSharedFieldsForbidden when changing
//    shared values, and succeeds once holding Content on every active language in the group.
// 3. All 7 Garden admin anti-escalation rules (existing accounts, garden subtree bound,
//    capability/locale/type/expiry cover, cannot edit self, hides/preserves outside & higher
//    grants behind HasOtherAccess, cannot create/delete users/roles/gardens).
// 4. CheckUserArticleAccess diagnostic ("Check access") for both site admin and garden admin.
// 5. Schema 470 -> 467 -> 470 downgrade guards refuse extended role capabilities and new
//    built-in roles, SQL CHECK refuses garden_admin with all_gardens=TRUE, and clean
//    downgrade + re-upgrade succeeds.
func TestGardenRolesAndSharedFieldsStorageContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	installed, err := store.InstallSite(ctx, "s7-admin", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site := installed.SiteID
	adminCred, err := store.SiteUserCredential(ctx, site, "s7-admin")
	must(err)
	adminID := adminCred.UserID

	products, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ActorID: adminID, Key: "products", Name: "Products", Address: "products",
		SegmentsBeforeLanguage: 1, AllTypes: true,
		DefaultLocale: "en", Locales: []string{"en", "fr"},
	})
	must(err)
	spring, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ActorID: adminID, ParentGardenID: products.GardenID,
		Key: "spring", Name: "Spring Launch", Address: "spring",
		SegmentsBeforeLanguage: 2, AllTypes: true,
		DefaultLocale: "en", Locales: []string{"en", "fr"},
	})
	must(err)
	support, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ActorID: adminID, Key: "support", Name: "Support", Address: "support",
		SegmentsBeforeLanguage: 1, AllTypes: true,
		DefaultLocale: "en", Locales: []string{"en", "fr"},
	})
	must(err)

	// Provision a type with a shared field ("sku") and a localized field ("summary").
	skuField := uuid.New()
	summaryField := uuid.New()
	articleType := uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{
		SiteID: site, TypeID: articleType, Namespace: "contract", Key: "product", Label: "Product",
		Fields: []FieldDefinition{
			{ID: skuField, Key: "sku", Kind: "text", Label: "SKU", TranslationPolicy: TranslationShared},
			{ID: summaryField, Key: "summary", Kind: "text", Label: "Summary", TranslationPolicy: TranslationTranslated},
		},
	}))
	otherType := uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{
		SiteID: site, TypeID: otherType, Namespace: "contract", Key: "faq", Label: "FAQ",
	}))

	// Custom roles: trash-only (without publish) and super-agent (with agents, which garden_admin lacks).
	_, err = store.SetSiteRole(ctx, site, "custom:trasher", "Trasher", []string{"trash", "admin_bar"}, 0)
	must(err)
	_, err = store.SetSiteRole(ctx, site, "custom:agent-editor", "Agent editor", []string{"content", "agents"}, 0)
	must(err)

	// Helper to create a user with explicit multi-grants + live Desk session.
	makeUser := func(name string, grants []Grant) (uuid.UUID, [32]byte, EditorialAuthority) {
		t.Helper()
		uid, err := store.CreateSiteUserWithGrants(ctx, site, name, "fixture-verifier", grants, false)
		must(err)
		digest := sha256.Sum256([]byte("sess-" + name))
		must(store.CreateUserSession(ctx, site, uid, 1, digest, now.Add(time.Hour)))
		epoch, err := store.RuntimeEpoch(ctx)
		must(err)
		auth := EditorialAuthority{
			Kind: EditorialSession, SiteID: site, ActorID: uid, SessionDigest: digest, ExpectedEpoch: epoch,
		}
		return uid, digest, auth
	}

	viewerID, viewerSess, viewerAuth := makeUser("s7-viewer", []Grant{
		{Role: "viewer", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: true, AllTypes: true},
	})
	authorAID, authorASess, authorAAuth := makeUser("s7-author-a", []Grant{
		{Role: "author", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: true, AllTypes: true},
	})
	authorBID, authorBSess, authorBAuth := makeUser("s7-author-b", []Grant{
		{Role: "author", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: true, AllTypes: true},
	})
	reviewerID, reviewerSess, reviewerAuth := makeUser("s7-reviewer", []Grant{
		{Role: "reviewer", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: true, AllTypes: true},
	})
	trasherID, _, trasherAuth := makeUser("s7-trasher", []Grant{
		{Role: "custom:trasher", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: true, AllTypes: true},
	})
	frTranslatorID, _, frTranslatorAuth := makeUser("s7-translator-fr", []Grant{
		{Role: "translator", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: false, Locales: []string{"fr"}, AllTypes: true},
	})
	bilingualEditorID, _, bilingualEditorAuth := makeUser("s7-editor-both", []Grant{
		{Role: "editor", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: false, Locales: []string{"en", "fr"}, AllTypes: true},
	})

	// === 1. Author creates own draft; Viewer/Reviewer/Author-A/Author-B 3-form parity ===
	createdA, err := store.CreateEditorialDraft(ctx, OperationAuthority(authorAAuth), EditorialDraftCreation{
		GardenID: products.GardenID, TypeID: articleType, Locale: "en",
		EditorialDraftChange: EditorialDraftChange{Title: "Author A Draft", Slug: "author-a", Body: []byte(`[]`)},
	})
	must(err)
	createdB, err := store.CreateEditorialDraft(ctx, OperationAuthority(authorBAuth), EditorialDraftCreation{
		GardenID: products.GardenID, TypeID: articleType, Locale: "en",
		EditorialDraftChange: EditorialDraftChange{Title: "Author B Draft", Slug: "author-b", Body: []byte(`[]`)},
	})
	must(err)

	// Author A can read & edit own draft, CANNOT read or edit Author B's draft.
	if _, err := store.ReadEditorialDraft(ctx, authorAAuth, createdA.Status.ContentID); err != nil {
		t.Fatalf("author A cannot read own draft: %v", err)
	}
	if _, err := store.ReadEditorialDraft(ctx, authorAAuth, createdB.Status.ContentID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("author A read another author's draft: err=%v, want ErrNotFound", err)
	}
	if _, err := store.SaveEditorialDraft(ctx, authorAAuth, EditorialDraftChange{
		ContentID: createdB.Status.ContentID, ExpectedVersion: 1, Title: "Hijack", Slug: "author-b", Body: []byte(`[]`),
	}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("author A saved another author's draft: err=%v, want ErrNotFound", err)
	}
	savedA, err := store.SaveEditorialDraft(ctx, authorAAuth, EditorialDraftChange{
		ContentID: createdA.Status.ContentID, ExpectedVersion: 1, Title: "Author A Draft v2", Slug: "author-a", Body: []byte(`[]`),
	})
	must(err)

	// Viewer can read & preview both drafts, CANNOT edit.
	readV, err := store.ReadEditorialDraft(ctx, viewerAuth, createdA.Status.ContentID)
	must(err)
	if readV.CanEdit {
		t.Fatal("viewer must have CanEdit=false")
	}
	if _, err := store.SaveEditorialDraft(ctx, viewerAuth, EditorialDraftChange{
		ContentID: createdA.Status.ContentID, ExpectedVersion: savedA.Status.Version, Title: "Viewer Edit", Slug: "author-a", Body: []byte(`[]`),
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer saved draft: err=%v, want ErrForbidden", err)
	}
	if _, err := store.PreviewTarget(ctx, site, viewerSess, createdA.Status.ContentID, savedA.Snapshot.Revision, now); err != nil {
		t.Fatalf("viewer cannot preview draft: %v", err)
	}
	// Author A can preview own draft, CANNOT preview Author B's draft.
	if _, err := store.PreviewTarget(ctx, site, authorASess, createdA.Status.ContentID, savedA.Snapshot.Revision, now); err != nil {
		t.Fatalf("author A cannot preview own draft: %v", err)
	}
	if _, err := store.PreviewTarget(ctx, site, authorASess, createdB.Status.ContentID, 1, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("author A previewed author B's draft: err=%v, want ErrNotFound", err)
	}
	if _, err := store.PreviewTarget(ctx, site, authorBSess, createdA.Status.ContentID, savedA.Snapshot.Revision, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("author B previewed author A's draft: err=%v, want ErrNotFound", err)
	}

	// Form 2 (SQL Reach) parity: Author A's EditorialList & ContentLibrary show ONLY Author A's draft.
	authorAGrant, err := store.UserForSession(ctx, site, authorASess, now)
	must(err)
	authorAList, err := store.EditorialList(ctx, EditorialScope{SiteID: site, Reach: authorAGrant.Access().Reach(CapReadDraft)}, uuid.Nil, 50)
	must(err)
	if len(authorAList) != 1 || authorAList[0].ContentID != createdA.Status.ContentID {
		t.Fatalf("Author A EditorialList = %+v, want only own draft %s", authorAList, createdA.Status.ContentID)
	}
	authorALib, err := store.ContentLibrary(ctx, ContentLibraryQuery{
		Scope: EditorialScope{SiteID: site, Reach: authorAGrant.Access().Reach(CapReadDraft)}, ActorID: authorAID, Limit: 50,
	})
	must(err)
	if authorALib.Total != 1 || len(authorALib.Items) != 1 || authorALib.Items[0].ContentID != createdA.Status.ContentID {
		t.Fatalf("Author A ContentLibrary = total %d items %d, want only own draft", authorALib.Total, len(authorALib.Items))
	}

	// Form 3 (SQL User-Finder) parity on createdA: read_draft includes Author A & Viewer & Reviewer, excludes Author B!
	readersA, err := store.ListSiteUsersForArticle(ctx, site, products.GardenID, "en", articleType, authorAID, 0, true)
	must(err)
	if !slices.Contains(readersA, authorAID) || !slices.Contains(readersA, viewerID) || !slices.Contains(readersA, reviewerID) {
		t.Fatalf("Form 3 readersA missing expected users: %v", readersA)
	}
	if slices.Contains(readersA, authorBID) {
		t.Fatalf("Form 3 readersA wrongly included Author B for Author A's article: %v", readersA)
	}
	writersA, err := store.ListSiteUsersForArticle(ctx, site, products.GardenID, "en", articleType, authorAID, capContent, false)
	must(err)
	if !slices.Contains(writersA, authorAID) || slices.Contains(writersA, authorBID) || slices.Contains(writersA, viewerID) || slices.Contains(writersA, reviewerID) {
		t.Fatalf("Form 3 writersA mismatch: %v", writersA)
	}

	// === 2. Reviewer can approve/request changes & comment without publish or content ===
	reviewers, err := store.EditorialReviewers(ctx, site, authorAID, createdA.Status.ContentID, uuid.Nil, 50)
	must(err)
	var revIDs []uuid.UUID
	for _, r := range reviewers {
		revIDs = append(revIDs, r.ID)
	}
	if !slices.Contains(revIDs, reviewerID) || slices.Contains(revIDs, viewerID) || slices.Contains(revIDs, authorBID) {
		t.Fatalf("EditorialReviewers = %v, want reviewerID (%s) included and viewer/authorB excluded", revIDs, reviewerID)
	}
	reviewReq, err := store.WriteReviewOperation(ctx, OperationAuthority(authorAAuth), "requestEditorialReview",
		createdA.Status.ContentID, savedA.Snapshot.Revision, savedA.Status.Version, reviewerID, "", "Please review")
	must(err)
	// A viewer reads the draft, so they may comment on its review, but not decide it.
	viewed, err := store.WriteReviewCommentOperation(ctx, OperationAuthority(viewerAuth), createdA.Status.ContentID,
		savedA.Snapshot.Revision, uuid.New(), "Viewer note")
	must(err)
	if viewed.Comment.AuthorID != viewerID {
		t.Fatalf("viewer comment names %s", viewed.Comment.AuthorID)
	}
	if _, err := store.WriteReviewOperation(ctx, OperationAuthority(viewerAuth), "decideEditorialReview",
		createdA.Status.ContentID, savedA.Snapshot.Revision, reviewReq.Review.Version, uuid.Nil, "approved", "Viewer"); err == nil {
		t.Fatal("viewer decided a review")
	}
	// An author reads only their own drafts, and a translator only their languages.
	for name, auth := range map[string]EditorialAuthority{"author": authorBAuth, "translator": frTranslatorAuth} {
		if _, err := store.WriteReviewCommentOperation(ctx, OperationAuthority(auth), createdA.Status.ContentID,
			savedA.Snapshot.Revision, uuid.New(), "Foreign note"); err == nil {
			t.Fatalf("%s commented on a draft that they cannot read", name)
		}
	}
	// Reviewer CAN comment & approve without publish!
	if _, err := store.WriteReviewCommentOperation(ctx, OperationAuthority(reviewerAuth), createdA.Status.ContentID,
		savedA.Snapshot.Revision, uuid.New(), "Looks good"); err != nil {
		t.Fatalf("reviewer could not comment: %v", err)
	}
	decided, err := store.WriteReviewOperation(ctx, OperationAuthority(reviewerAuth), "decideEditorialReview",
		createdA.Status.ContentID, savedA.Snapshot.Revision, reviewReq.Review.Version, uuid.Nil, "approved", "Approved")
	must(err)
	if decided.Review.State != "approved" {
		t.Fatalf("review state = %s, want approved", decided.Review.State)
	}
	// Reviewer still CANNOT publish or edit!
	if _, err := store.PreviewTarget(ctx, site, reviewerSess, createdA.Status.ContentID, savedA.Snapshot.Revision, now); err != nil {
		t.Fatalf("reviewer cannot preview: %v", err)
	}
	reviewerGrant, err := store.UserForSession(ctx, site, reviewerSess, now)
	must(err)
	if reviewerGrant.Access().Item(CapPublish, savedA.Status.Target()) || reviewerGrant.Access().Item(CapContent, savedA.Status.Target()) {
		t.Fatal("reviewer must not hold publish or content")
	}

	// === 3. Trash rule: custom:trasher trashes & restores draft, but CANNOT trash published article ===
	trashedDraft, err := store.WriteLifecycleOperation(ctx, OperationAuthority(trasherAuth), "trashArticle", createdB.Status.ContentID, 1)
	must(err)
	if !trashedDraft.Access.Status.Trashed {
		t.Fatal("trasher failed to trash unpublished draft")
	}
	restoredDraft, err := store.WriteLifecycleOperation(ctx, OperationAuthority(trasherAuth), "restoreTrashedArticle", createdB.Status.ContentID, trashedDraft.Access.Status.Version)
	must(err)
	if restoredDraft.Access.Status.Trashed {
		t.Fatal("trasher failed to restore trashed draft")
	}
	// Publish createdA, then verify trasher CANNOT trash published article (publish required!).
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: site, ContentID: createdA.Status.ContentID, ActorID: adminID, ExpectedVersion: savedA.Status.Version},
		HostID: products.GardenID, Revision: savedA.Snapshot.Revision, Path: "/en/author-a", Visibility: "public",
	})
	must(err)
	liveA, err := store.ContentStatus(ctx, site, createdA.Status.ContentID)
	must(err)
	if _, err := store.WriteLifecycleOperation(ctx, OperationAuthority(trasherAuth), "trashArticle", createdA.Status.ContentID, liveA.Version); !errors.Is(err, ErrForbidden) {
		t.Fatalf("trasher without publish trashed a live published article: err=%v, want ErrForbidden", err)
	}

	// === 4. Owner Q3: Shared-field EveryLanguage rule (enforced immediately on all sites) ===
	sku1, sku2, sumEN, sumFR1, sumFR2 := "SKU-100", "SKU-200", "English summary", "French summary", "French summary v2"
	sharedEN, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: products.GardenID, TypeID: articleType, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Widget EN", Slug: "widget-en", Body: []byte(`[]`),
		Values: []FieldValue{
			{ID: uuid.New(), FieldID: skuField, Kind: "text", State: "scalar", Text: &sku1},
			{ID: uuid.New(), FieldID: summaryField, Kind: "text", State: "scalar", Ordinal: 1, Text: &sumEN},
		},
	})
	must(err)
	sharedFR, err := store.CreateTranslationDraft(ctx, TranslationDraftInput{
		SiteID: site, SourceContentID: sharedEN.ContentID, SourceRevision: sharedEN.Revision, ExpectedSourceVersion: sharedEN.Version,
		OwnerID: adminID, EditorID: adminID, Locale: "fr", Title: "Widget FR", Slug: "widget-fr", Body: []byte(`[]`),
		Values: []FieldValue{
			{ID: uuid.New(), FieldID: summaryField, Kind: "text", State: "scalar", Text: &sumFR1},
		},
	})
	must(err)
	// Single-language French translator saves localized change WITHOUT modifying shared SKU -> ALLOWED!
	unchangedVals := slices.Clone(sharedFR.Values)
	for i := range unchangedVals {
		if unchangedVals[i].FieldID == summaryField {
			unchangedVals[i].Text = &sumFR2
		}
	}
	frSaved, err := store.SaveEditorialDraft(ctx, frTranslatorAuth, EditorialDraftChange{
		ContentID: sharedFR.ContentID, ExpectedVersion: sharedFR.Version, Title: "Widget FR v2", Slug: "widget-fr", Body: []byte(`[]`),
		Values: unchangedVals,
	})
	must(err)
	// Same French translator tries to change shared SKU -> REFUSED with ErrSharedFieldsForbidden!
	changedVals := slices.Clone(frSaved.Snapshot.Values)
	for i := range changedVals {
		if changedVals[i].FieldID == skuField {
			changedVals[i].Text = &sku2
		}
	}
	if _, err := store.SaveEditorialDraft(ctx, frTranslatorAuth, EditorialDraftChange{
		ContentID: sharedFR.ContentID, ExpectedVersion: frSaved.Status.Version, Title: "Widget FR v3", Slug: "widget-fr", Body: []byte(`[]`),
		Values: changedVals,
	}); !errors.Is(err, ErrSharedFieldsForbidden) || !errors.Is(err, ErrForbidden) {
		t.Fatalf("fr-only translator changed shared field: err=%v, want ErrSharedFieldsForbidden", err)
	}
	// Bilingual editor (en + fr) changes shared SKU -> ALLOWED!
	if _, err := store.SaveEditorialDraft(ctx, bilingualEditorAuth, EditorialDraftChange{
		ContentID: sharedFR.ContentID, ExpectedVersion: frSaved.Status.Version, Title: "Widget FR v3", Slug: "widget-fr", Body: []byte(`[]`),
		Values: changedVals,
	}); err != nil {
		t.Fatalf("bilingual editor could not update shared field: %v", err)
	}

	// === 5. Garden admin: ALL 7 anti-escalation rules ===
	gaExpiry := now.Add(30 * 24 * time.Hour)
	gaID, _, gaAuth := makeUser("s7-garden-admin", []Grant{
		{
			Role: "garden_admin", AllGardens: false, Gardens: []uuid.UUID{products.GardenID},
			AllLocales: false, Locales: []string{"en", "fr"},
			AllTypes: false, Types: []uuid.UUID{articleType},
			EndsAt: &gaExpiry,
		},
	})
	// Target user with mixed grants:
	//  - grant 0: viewer in Products (en, articleType, expires in 10d) -> MANAGED by gaID
	//  - grant 1: editor in Support -> OUTSIDE (hidden + preserved!)
	//  - grant 2: viewer spanning Products + Support -> SPANS OUTSIDE (hidden + preserved!)
	//  - grant 3: custom:agent-editor in Products -> EXCEEDS CAPABILITIES (agents) -> hidden + preserved!
	tenDays := now.Add(10 * 24 * time.Hour)
	targetID, targetSess, _ := makeUser("s7-target", []Grant{
		{Role: "viewer", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: false, Locales: []string{"en"}, AllTypes: false, Types: []uuid.UUID{articleType}, EndsAt: &tenDays},
		{Role: "editor", AllGardens: false, Gardens: []uuid.UUID{support.GardenID}, AllLocales: true, AllTypes: true},
		{Role: "viewer", AllGardens: false, Gardens: []uuid.UUID{products.GardenID, support.GardenID}, AllLocales: true, AllTypes: true},
		{Role: "custom:agent-editor", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: true, AllTypes: true},
	})

	// Rule 4: GetGardenUser exposes ONLY managed grant 0 and sets HasOtherAccess=true.
	gView, err := store.GetGardenUser(ctx, site, gaID, products.GardenID, targetID)
	must(err)
	if !gView.HasOtherAccess || len(gView.Grants) != 1 || gView.Grants[0].Role != "viewer" {
		t.Fatalf("GetGardenUser leaked or hid grants: %+v", gView)
	}
	// Rule 3: Garden admin CANNOT change own account.
	if _, err := store.SetDeskGardenUserGrants(ctx, gaAuth, products.GardenID, gaID, 1, []Grant{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("garden_admin modified own account: err=%v, want ErrForbidden", err)
	}
	// Rule 1: Cannot grant in Support (outside managed garden) or all_gardens=true.
	if _, err := store.SetDeskGardenUserGrants(ctx, gaAuth, support.GardenID, targetID, gView.Version, []Grant{
		{Role: "viewer", AllGardens: false, Gardens: []uuid.UUID{support.GardenID}, AllLocales: false, Locales: []string{"en"}, AllTypes: false, Types: []uuid.UUID{articleType}, EndsAt: &tenDays},
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("garden_admin managed foreign garden Support: err=%v, want ErrForbidden", err)
	}
	if _, err := store.SetDeskGardenUserGrants(ctx, gaAuth, products.GardenID, targetID, gView.Version, []Grant{
		{Role: "viewer", AllGardens: true, AllLocales: false, Locales: []string{"en"}, AllTypes: false, Types: []uuid.UUID{articleType}, EndsAt: &tenDays},
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("garden_admin granted all_gardens=true: err=%v, want ErrForbidden", err)
	}
	if _, err := store.SetDeskGardenUserGrants(ctx, gaAuth, products.GardenID, targetID, gView.Version, []Grant{
		{Role: "viewer", AllGardens: false, Gardens: []uuid.UUID{support.GardenID}, AllLocales: false, Locales: []string{"en"}, AllTypes: false, Types: []uuid.UUID{articleType}, EndsAt: &tenDays},
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("garden_admin smuggled Support inside Products endpoint: err=%v, want ErrForbidden", err)
	}
	// Rule 2: Cannot escalate role (admin, custom:agent-editor), languages (all/uk), types (all/otherType), or expiry (nil/longer).
	longerExp := gaExpiry.Add(time.Hour)
	escalations := []struct {
		label string
		grant Grant
	}{
		{"admin", Grant{Role: "admin", AllGardens: true, AllLocales: true, AllTypes: true}},
		{"agents cap", Grant{Role: "custom:agent-editor", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: false, Locales: []string{"en"}, AllTypes: false, Types: []uuid.UUID{articleType}, EndsAt: &tenDays}},
		{"wider locales (all)", Grant{Role: "viewer", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: true, AllTypes: false, Types: []uuid.UUID{articleType}, EndsAt: &tenDays}},
		{"wider locale (de)", Grant{Role: "viewer", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: false, Locales: []string{"de"}, AllTypes: false, Types: []uuid.UUID{articleType}, EndsAt: &tenDays}},
		{"wider types (all)", Grant{Role: "viewer", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: false, Locales: []string{"en"}, AllTypes: true, EndsAt: &tenDays}},
		{"wider type (otherType)", Grant{Role: "viewer", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: false, Locales: []string{"en"}, AllTypes: false, Types: []uuid.UUID{otherType}, EndsAt: &tenDays}},
		{"no end date", Grant{Role: "viewer", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: false, Locales: []string{"en"}, AllTypes: false, Types: []uuid.UUID{articleType}}},
		{"longer end date", Grant{Role: "viewer", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: false, Locales: []string{"en"}, AllTypes: false, Types: []uuid.UUID{articleType}, EndsAt: &longerExp}},
	}
	for _, tc := range escalations {
		if _, err := store.SetDeskGardenUserGrants(ctx, gaAuth, products.GardenID, targetID, gView.Version, []Grant{tc.grant}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("Rule 2 failed for %s: err=%v, want ErrForbidden", tc.label, err)
		}
	}
	// Rules 5, 6, 7: Garden admin CANNOT create users, manage roles, or create/delete gardens.
	if _, err := store.CreateManagedSiteUser(ctx, gaAuth, "ga-new-user", "fixture-verifier", UserGrant{Role: "viewer"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("Rule 5 failed (create user): err=%v", err)
	}
	if _, err := store.CreateManagedSiteRole(ctx, site, gaID, "custom:ga-role", "GA Role", []string{"view"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("Rule 6 failed (create role): err=%v", err)
	}
	if _, err := store.SetDeskSiteUserGrants(ctx, gaAuth, targetID, gView.Version, []Grant{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("Rule 5 failed (site-wide SetDeskSiteUserGrants): err=%v", err)
	}

	// Valid garden-admin write: grant Reviewer on child garden Spring Launch within bounds!
	// Must preserve the 3 unmanaged grants untouched AND revoke target's active session (Owner Q4)!
	updated, err := store.SetDeskGardenUserGrants(ctx, gaAuth, products.GardenID, targetID, gView.Version, []Grant{
		{Role: "reviewer", AllGardens: false, Gardens: []uuid.UUID{spring.GardenID}, AllLocales: false, Locales: []string{"en"}, AllTypes: false, Types: []uuid.UUID{articleType}, EndsAt: &tenDays},
	})
	must(err)
	if !updated.HasOtherAccess || len(updated.Grants) != 1 || updated.Grants[0].Role != "reviewer" || updated.Version != gView.Version+1 {
		t.Fatalf("unexpected updated GardenManagedUser: %+v", updated)
	}
	// Verify Q4 sign-out happened.
	if _, err := store.UserForSession(ctx, site, targetSess, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("target session survived garden-admin grant change: err=%v", err)
	}
	// Verify site admin sees all 4 grants (3 preserved + 1 new reviewer grant on Spring Launch).
	fullTarget, err := store.ReadManagedSiteUser(ctx, site, adminID, targetID)
	must(err)
	if len(fullTarget.Grants) != 4 {
		t.Fatalf("preserved grants lost! full grants = %+v", fullTarget.Grants)
	}
	hasSupport, hasSpanning, hasAgent, hasSpringRev := false, false, false, false
	for _, g := range fullTarget.Grants {
		switch {
		case g.Role == "editor" && slices.Equal(g.Gardens, []uuid.UUID{support.GardenID}):
			hasSupport = true
		case g.Role == "viewer" && len(g.Gardens) == 2:
			hasSpanning = true
		case g.Role == "custom:agent-editor":
			hasAgent = true
		case g.Role == "reviewer" && slices.Equal(g.Gardens, []uuid.UUID{spring.GardenID}):
			hasSpringRev = true
		}
	}
	if !hasSupport || !hasSpanning || !hasAgent || !hasSpringRev {
		t.Fatalf("unexpected preserved/new grant set: %+v", fullTarget.Grants)
	}

	// === 6. "Check access" diagnostic ===
	checkByAdmin, err := store.CheckUserArticleAccess(ctx, site, adminID, authorBID, createdA.Status.ContentID)
	must(err)
	actionMap := func(c ArticleAccessCheck) map[string]ArticleAccessAction {
		m := map[string]ArticleAccessAction{}
		for _, a := range c.Actions {
			m[a.Action] = a
		}
		return m
	}
	mAuthorB := actionMap(checkByAdmin)
	if mAuthorB["read_draft"].Allowed || mAuthorB["read_draft"].Reason != "not_owner" {
		t.Fatalf("CheckUserArticleAccess for Author B on Author A's draft = %+v", mAuthorB["read_draft"])
	}
	checkTrasher, err := store.CheckUserArticleAccess(ctx, site, adminID, trasherID, createdA.Status.ContentID)
	must(err)
	mTrasher := actionMap(checkTrasher)
	if mTrasher["trash"].Allowed || mTrasher["trash"].Reason != "published_requires_publish" {
		t.Fatalf("CheckUserArticleAccess for trasher on published article = %+v", mTrasher["trash"])
	}
	if !mTrasher["restore_trash"].Allowed || !slices.Equal(mTrasher["restore_trash"].GrantOrdinals, []int{0}) {
		t.Fatalf("CheckUserArticleAccess restore_trash for trasher = %+v", mTrasher["restore_trash"])
	}
	checkFrTrans, err := store.CheckUserArticleAccess(ctx, site, adminID, frTranslatorID, sharedFR.ContentID)
	must(err)
	mFrTrans := actionMap(checkFrTrans)
	if !mFrTrans["edit"].Allowed || mFrTrans["edit_shared_fields"].Allowed || mFrTrans["edit_shared_fields"].Reason != "missing_languages" {
		t.Fatalf("CheckUserArticleAccess shared fields for fr-only translator = edit:%+v shared:%+v", mFrTrans["edit"], mFrTrans["edit_shared_fields"])
	}
	checkBilingual, err := store.CheckUserArticleAccess(ctx, site, adminID, bilingualEditorID, sharedFR.ContentID)
	must(err)
	if !actionMap(checkBilingual)["edit_shared_fields"].Allowed {
		t.Fatalf("CheckUserArticleAccess shared fields for bilingual editor = %+v", actionMap(checkBilingual)["edit_shared_fields"])
	}
	// Garden admin calling CheckUserArticleAccess on Support article -> ErrForbidden!
	supportDraft, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: support.GardenID, TypeID: articleType, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Support Doc", Slug: "support-doc", Body: []byte(`[]`),
	})
	must(err)
	if _, err := store.CheckUserArticleAccess(ctx, site, gaID, targetID, supportDraft.ContentID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("garden_admin checked access on foreign garden article: err=%v, want ErrForbidden", err)
	}
	// Garden admin calling CheckUserArticleAccess on Products article hides outside grant ordinals!
	checkByGA, err := store.CheckUserArticleAccess(ctx, site, gaID, targetID, createdA.Status.ContentID)
	must(err)
	mTargetByGA := actionMap(checkByGA)
	if !mTargetByGA["edit"].Allowed || len(mTargetByGA["edit"].GrantOrdinals) != 0 || mTargetByGA["edit"].Reason != "allowed_by_other_grant" {
		t.Fatalf("CheckUserArticleAccess by garden_admin leaked outside grant ordinal: %+v", mTargetByGA["edit"])
	}

	// === 7. Schema 000470 CHECK + 470 -> 467 -> 470 downgrade guards & round trip ===
	// Direct SQL CHECK on 000470 must refuse garden_admin with all_gardens=TRUE.
	_, checkErr := store.db.ExecContext(ctx, store.bind(`INSERT INTO site_user_grants
		(site_id,user_id,ordinal,role,custom_role,all_gardens,all_locales,all_types,ends_at)
		VALUES (?,?,19,'garden_admin',NULL,TRUE,TRUE,TRUE,NULL)`), store.id(site), store.id(adminID))
	if checkErr == nil {
		t.Fatalf("[%s] SQL CHECK allowed garden_admin with all_gardens=TRUE", engine)
	}

	// Downgrade 470 -> 467 must refuse while new built-in roles exist!
	if err := runDownRange(ctx, engine, dsn, coreSchemaVersion, 467); err == nil {
		t.Fatalf("[%s] downgrade 470->467 succeeded while new built-in roles exist", engine)
	}
	// Remove all new built-in role grants; keep custom:trasher (capabilities > 65535).
	_, err = store.db.ExecContext(ctx, store.bind(`DELETE FROM site_user_grants WHERE role IN ('viewer','author','reviewer','garden_admin')`))
	must(err)
	// The refused downgrade stopped on its way, so the next one starts from the newest schema again.
	must(Migrate(ctx, engine, dsn))
	// Downgrade 468 must still refuse while custom:trasher holds capTrash (> 65535)!
	if err := runDownRange(ctx, engine, dsn, coreSchemaVersion, 467); err == nil {
		t.Fatalf("[%s] downgrade 470->467 succeeded while custom role holds extended capabilities", engine)
	}
	// Remove custom:trasher grants + role, then clean 470 -> 467 -> 470 round trip!
	_, err = store.db.ExecContext(ctx, store.bind(`DELETE FROM site_user_grants WHERE custom_role='custom:trasher'`))
	must(err)
	_, err = store.db.ExecContext(ctx, store.bind(`DELETE FROM site_roles WHERE role_id='custom:trasher'`))
	must(err)
	// Ensure journal is at 470 before running clean down+up round trip.
	must(Migrate(ctx, engine, dsn))
	must(runDownRange(ctx, engine, dsn, coreSchemaVersion, 467))
	must(Migrate(ctx, engine, dsn))
}

func runDownRange(ctx context.Context, engine Engine, dsn string, from, to int) error {
	db, err := openPool(engine, dsn, true)
	if err != nil {
		return err
	}
	defer db.Close()
	src, err := newCoreMigrationSource(engine)
	if err != nil {
		return err
	}
	defer src.Close()
	var myDriver interface {
		Run(r io.Reader) error
		SetVersion(version int, dirty bool) error
	}
	if engine != PostgreSQL {
		d, err := newCoreMigrationDriver(ctx, db, engine, DefaultMigrationStatementTimeout)
		if err != nil {
			return err
		}
		myDriver = d
	}
	for v := from; v > to; v-- {
		body, _, err := src.ReadDown(uint(v))
		if err != nil {
			return err
		}
		var b strings.Builder
		buf := make([]byte, 4096)
		for {
			n, rErr := body.Read(buf)
			if n > 0 {
				b.Write(buf[:n])
			}
			if rErr != nil {
				break
			}
		}
		body.Close()
		sqlText := b.String()
		if engine == PostgreSQL {
			if _, err := db.ExecContext(ctx, sqlText); err != nil {
				return err
			}
			if _, err := db.ExecContext(ctx, "UPDATE schema_migrations SET version=$1, dirty=FALSE", v-1); err != nil {
				return err
			}
		} else {
			if err := myDriver.Run(strings.NewReader(sqlText)); err != nil {
				return err
			}
			if err := myDriver.SetVersion(v-1, false); err != nil {
				return err
			}
		}
	}
	return nil
}
