package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// TestGardenMediaFormsImportStorageContract verifies Step 8a & 8b storage invariants
// across PostgreSQL, MySQL, and MariaDB:
// 1. Owner Q8 default: existing/unscoped media files belong only to the main garden
//    (all_gardens = false) until explicitly shared.
// 2. Garden-scoped media: upload to a garden, library & picker isolation, draft attachment
//    blocked across gardens until shared, retained images survive article garden moves,
//    replacement versions inherit owning garden and sharing flag, moving files between
//    gardens, and DeleteGarden refusing gardens that still own files.
// 3. Garden-scoped forms: creation in a garden, ListSiteForms & PublicFormForGarden
//    isolation, all_gardens share toggle, and DeleteGarden refusing gardens with forms.
// 4. Garden-scoped reusable sections: approval records garden_id and all_gardens,
//    EditorialSections & new pins respect garden boundaries until shared with all_gardens,
//    and moving a section keeps section_public_approvals.garden_id aligned.
// 5. Step 8a storage WordPress import per garden: Polylang GroupKey bound to one garden,
//    historical dates preserved, repeatable replay, garden change flagged as ErrImportEdited,
//    and Polylang group spanning two gardens refused.
// 6. Schema 480 -> 470 -> 480 downgrade guards refuse shared or non-main media, forms,
//    and reusable sections, and clean downgrade + re-upgrade backfills existing main-garden
//    files with all_gardens = false (Owner Q8).
func TestGardenMediaFormsImportStorageContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	now := time.Date(2026, 12, 26, 14, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	installed, err := store.InstallSite(ctx, "s8-admin", "fixture-verifier", builtinmodules.Defaults().With(builtinmodules.Forms, true))
	must(err)
	site := installed.SiteID
	mainGarden := installed.HostID
	postType := installed.PostTypeID
	adminCred, err := store.SiteUserCredential(ctx, site, "s8-admin")
	must(err)
	adminID := adminCred.UserID

	patents, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ActorID: adminID, Key: "patents", Name: "Patents", Address: "patents",
		SegmentsBeforeLanguage: 1, AllTypes: true,
		DefaultLocale: "en", Locales: []string{"en", "de", "fr", "es", "ja", "ko", "zh-Hant-TW"},
	})
	must(err)
	grants, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ActorID: adminID, Key: "grants", Name: "Grants", Address: "grants",
		SegmentsBeforeLanguage: 1, AllTypes: true,
		DefaultLocale: "en", Locales: []string{"en", "de"},
	})
	must(err)

	digest := func(seed string) string {
		sum := sha256.Sum256([]byte(seed))
		return hex.EncodeToString(sum[:])
	}

	// 1. Owner Q8: default file registration belongs strictly to main garden with all_gardens = false.
	mainFile, err := store.RegisterPrivateFileVersion(ctx, site, PrivateFileVersion{
		Checksum: digest("main-hero"), Size: 1024, ContentType: "image/png", Name: "main-hero.png",
	})
	must(err)
	if mainFile.GardenID != mainGarden || mainFile.AllGardens {
		t.Fatalf("[%s] default file got garden=%s all_gardens=%v, want main=%s false", engine, mainFile.GardenID, mainFile.AllGardens, mainGarden)
	}
	must(store.SetMediaEditorial(ctx, site, mainFile.ID, true))

	// Register a Patents-owned image (unshared by default).
	patentsFile, err := store.RegisterPrivateFileVersion(ctx, site, PrivateFileVersion{
		Checksum: digest("patents-chart"), Size: 2048, ContentType: "image/png", Name: "patents-chart.png",
		GardenID: patents.GardenID,
	})
	must(err)
	if patentsFile.GardenID != patents.GardenID || patentsFile.AllGardens {
		t.Fatalf("[%s] patents file got garden=%s all_gardens=%v, want patents=%s false", engine, patentsFile.GardenID, patentsFile.AllGardens, patents.GardenID)
	}
	must(store.SetMediaEditorial(ctx, site, patentsFile.ID, true))

	// 2. MediaLibrary and EditorialMediaVersionsForGarden isolation.
	libPatents, err := store.MediaLibrary(ctx, MediaLibraryQuery{SiteID: site, GardenID: patents.GardenID, Limit: 20, Files: true})
	must(err)
	if len(libPatents) != 1 || libPatents[0].FileID != patentsFile.FileID {
		t.Fatalf("[%s] MediaLibrary(patents) = %+v, want only patentsFile", engine, libPatents)
	}
	libGrants, err := store.MediaLibrary(ctx, MediaLibraryQuery{SiteID: site, GardenID: grants.GardenID, Limit: 20, Files: true})
	must(err)
	if len(libGrants) != 0 {
		t.Fatalf("[%s] MediaLibrary(grants) = %d items, want 0 before sharing", engine, len(libGrants))
	}
	pickGrants, err := store.EditorialMediaVersionsForGarden(ctx, site, grants.GardenID, uuid.Nil, 20, "", "image", false)
	must(err)
	if len(pickGrants) != 0 {
		t.Fatalf("[%s] EditorialMediaVersionsForGarden(grants) = %d items, want 0 before sharing", engine, len(pickGrants))
	}

	// Attaching unshared patents image to a Grants article MUST fail; to a Patents article MUST succeed.
	emptyBody := json.RawMessage(`{"schema":"pressprout.blocks","version":1,"blocks":[]}`)
	if _, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: grants.GardenID, TypeID: postType, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Grant Denied", Slug: "grant-denied", Body: emptyBody,
		FeaturedImageVersionID: &patentsFile.ID,
	}); !errors.Is(err, ErrMediaReferenceUnavailable) {
		t.Fatalf("[%s] attaching unshared patents image in grants got %v, want ErrMediaReferenceUnavailable", engine, err)
	}
	patentsArticle, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: patents.GardenID, TypeID: postType, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Patent Chart", Slug: "patent-chart", Body: emptyBody,
		FeaturedImageVersionID: &patentsFile.ID,
	})
	must(err)

	// Moving that article to Grants retains its already-attached image on subsequent edits!
	_, err = store.MoveContentToGarden(ctx, GardenMoveInput{
		SiteID: site, ActorID: adminID, TargetGardenID: grants.GardenID,
		GroupIDs: []uuid.UUID{patentsArticle.TranslationGroupID},
	})
	must(err)
	stMoved, err := store.ContentStatus(ctx, site, patentsArticle.ContentID)
	must(err)
	movedSaved, err := store.SaveDraft(ctx, SaveDraftInput{
		ContentID: patentsArticle.ContentID, TypeID: postType, EditorID: adminID,
		ExpectedVersion: stMoved.Version, Title: "Patent Chart Moved", Slug: "patent-chart",
		Body: emptyBody, FeaturedImageVersionID: &patentsFile.ID,
	})
	must(err)
	if movedSaved.FeaturedImageVersionID == nil || *movedSaved.FeaturedImageVersionID != patentsFile.ID {
		t.Fatalf("[%s] moved article lost retained featured image", engine)
	}

	// Sharing patentsFile across all gardens makes it visible and selectable in Grants.
	gotGarden, gotShared, err := store.SetMediaFileGardenSharing(ctx, site, patentsFile.FileID, true)
	must(err)
	if gotGarden != patents.GardenID || !gotShared {
		t.Fatalf("[%s] SetMediaFileGardenSharing got (%s, %v), want (%s, true)", engine, gotGarden, gotShared, patents.GardenID)
	}
	pickGrants, err = store.EditorialMediaVersionsForGarden(ctx, site, grants.GardenID, uuid.Nil, 20, "", "image", false)
	must(err)
	if len(pickGrants) != 1 || pickGrants[0].VersionID != patentsFile.ID || !pickGrants[0].AllGardens {
		t.Fatalf("[%s] shared patentsFile not visible in grants picker: %+v", engine, pickGrants)
	}
	_, err = store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: grants.GardenID, TypeID: postType, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Grant Allowed", Slug: "grant-allowed", Body: emptyBody,
		FeaturedImageVersionID: &patentsFile.ID,
	})
	must(err)

	// Replacement version inherits owning garden and all_gardens flag!
	replacement, err := store.RegisterReplacementVersion(ctx, site, adminID, PrivateFileVersion{
		FileID: patentsFile.FileID, Checksum: digest("patents-chart-v2"), Size: 3072, ContentType: "image/png", Name: "patents-chart-v2.png",
	})
	must(err)
	if replacement.GardenID != patents.GardenID || !replacement.AllGardens {
		t.Fatalf("[%s] replacement got garden=%s all_gardens=%v, want (%s, true)", engine, replacement.GardenID, replacement.AllGardens, patents.GardenID)
	}

	// DeleteGarden MUST refuse Patents while it still owns media files (even though articles moved out).
	patentsCur, err := store.Garden(ctx, site, patents.GardenID)
	must(err)
	if err := store.DeleteGarden(ctx, site, patents.GardenID, patentsCur.Version); !errors.Is(err, ErrConflict) {
		t.Fatalf("[%s] DeleteGarden with owned media got %v, want ErrConflict", engine, err)
	}

	// 3. Forms per garden + sharing.
	formFieldID := uuid.New()
	formTypeID := uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{
		SiteID: site, TypeID: formTypeID, Namespace: "contract", Key: "lead", Label: "Lead",
		Fields: []FieldDefinition{{ID: formFieldID, Key: "email", Kind: "text", Label: "Email"}},
	}))
	_, err = store.SaveForm(ctx, site, 0, FormDefinition{
		Key: "main-contact", Title: "Main Contact", Locale: "en", TypeID: formTypeID, FieldIDs: []uuid.UUID{formFieldID}, Enabled: true,
	})
	must(err)
	mainFormStatus, _, err := store.FormStatus(ctx, site, "main-contact")
	must(err)
	if mainFormStatus.GardenID != mainGarden || mainFormStatus.AllGardens {
		t.Fatalf("[%s] default form got garden=%s all_gardens=%v, want (%s, false)", engine, mainFormStatus.GardenID, mainFormStatus.AllGardens, mainGarden)
	}
	patFormVer, err := store.SaveForm(ctx, site, 0, FormDefinition{
		Key: "patents-inquiry", Title: "Patents Inquiry", Locale: "en", TypeID: formTypeID, FieldIDs: []uuid.UUID{formFieldID},
		Enabled: true, GardenID: patents.GardenID,
	})
	must(err)

	formsPatents, err := store.ListSiteForms(ctx, EditorialScope{SiteID: site, GardenID: patents.GardenID, Reach: EverythingReach()}, "")
	must(err)
	if len(formsPatents.Items) != 1 || formsPatents.Items[0].Key != "patents-inquiry" {
		t.Fatalf("[%s] ListSiteForms(patents) = %+v, want only patents-inquiry", engine, formsPatents.Items)
	}
	formsGrants, err := store.ListSiteForms(ctx, EditorialScope{SiteID: site, GardenID: grants.GardenID, Reach: EverythingReach()}, "")
	must(err)
	if len(formsGrants.Items) != 0 {
		t.Fatalf("[%s] ListSiteForms(grants) = %d, want 0 before sharing", engine, len(formsGrants.Items))
	}
	if _, err := store.PublicFormForGarden(ctx, site, grants.GardenID, "patents-inquiry"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("[%s] PublicFormForGarden(grants, unshared patents form) got %v, want ErrNotFound", engine, err)
	}
	if _, err := store.PublicFormForGarden(ctx, site, patents.GardenID, "patents-inquiry"); err != nil {
		t.Fatalf("[%s] PublicFormForGarden(patents) failed: %v", engine, err)
	}
	// Share patents-inquiry across all gardens.
	patFormVer, err = store.SaveForm(ctx, site, patFormVer, FormDefinition{
		Key: "patents-inquiry", Title: "Patents Inquiry", Locale: "en", TypeID: formTypeID, FieldIDs: []uuid.UUID{formFieldID},
		Enabled: true, GardenID: patents.GardenID, AllGardens: true,
	})
	must(err)
	if pf, err := store.PublicFormForGarden(ctx, site, grants.GardenID, "patents-inquiry"); err != nil || !pf.AllGardens {
		t.Fatalf("[%s] shared PublicFormForGarden(grants) got (%+v, %v)", engine, pf, err)
	}

	// Move patents media file to main so only the form blocks DeleteGarden(patents).
	must(store.MoveMediaFileToGarden(ctx, site, patentsFile.FileID, mainGarden))
	if err := store.DeleteGarden(ctx, site, patents.GardenID, patentsCur.Version); !errors.Is(err, ErrConflict) {
		t.Fatalf("[%s] DeleteGarden with owned form got %v, want ErrConflict", engine, err)
	}

	// 4. Reusable sections per garden + sharing.
	must(store.EnableReusableSections(ctx, site))
	secBody := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"` + uuid.NewString() + `","type":"core.paragraph","version":1,"attrs":{"text":"Patent notice"}}]}`)
	secDraft, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: patents.GardenID, TypeID: SectionTypeID(site), OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Patent Notice", Slug: "patent-notice", Body: secBody,
	})
	must(err)
	must(store.ApproveReusableSection(ctx, PublicationChange{
		SiteID: site, ContentID: secDraft.ContentID, ActorID: adminID, ExpectedVersion: secDraft.Version,
	}, secDraft.Revision))

	secChoicesGrants, err := store.EditorialSections(ctx, EditorialScope{SiteID: site, GardenID: grants.GardenID, Reach: EverythingReach()}, "en", uuid.Nil, 20)
	must(err)
	if len(secChoicesGrants) != 0 {
		t.Fatalf("[%s] EditorialSections(grants) = %d, want 0 before sharing", engine, len(secChoicesGrants))
	}
	pinBody := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"` + uuid.NewString() + `","type":"core.section","version":1,"attrs":{"section_id":"` + secDraft.ContentID.String() + `","revision":1}}]}`)
	if _, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: grants.GardenID, TypeID: postType, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Grant Pin Blocked", Slug: "grant-pin-blocked", Body: pinBody,
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("[%s] pinning unshared patents section in grants got %v, want ErrInvalid", engine, err)
	}
	// Approve with all_gardens = true; now Grants sees and pins it!
	must(store.ApproveReusableSectionWithScope(ctx, PublicationChange{
		SiteID: site, ContentID: secDraft.ContentID, ActorID: adminID, ExpectedVersion: secDraft.Version,
	}, secDraft.Revision, true))
	secChoicesGrants, err = store.EditorialSections(ctx, EditorialScope{SiteID: site, GardenID: grants.GardenID, Reach: EverythingReach()}, "en", uuid.Nil, 20)
	must(err)
	if len(secChoicesGrants) != 1 || secChoicesGrants[0].ContentID != secDraft.ContentID || !secChoicesGrants[0].AllGardens {
		t.Fatalf("[%s] EditorialSections(grants) after sharing = %+v", engine, secChoicesGrants)
	}
	_, err = store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: grants.GardenID, TypeID: postType, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Grant Pin Allowed", Slug: "grant-pin-allowed", Body: pinBody,
	})
	must(err)

	// 5. Step 8a storage WordPress import per garden + Polylang GroupKey + replay + mixed-garden refusal.
	histDate := time.Date(2024, 3, 15, 10, 30, 0, 0, time.UTC)
	fpEN := sha256.Sum256([]byte("wp-en-1"))
	fpDE := sha256.Sum256([]byte("wp-de-2"))
	wpEN, err := store.ImportWordPressItem(ctx, WordPressImportInput{
		SourceKey: "legacy-wp", ExternalID: 101, GroupKey: "poly-1", Fingerprint: fpEN,
		Draft: CreateDraftInput{
			SiteID: site, GardenID: patents.GardenID, TypeID: postType, OwnerID: adminID, EditorID: adminID,
			Locale: "en", Title: "Patent Guide EN", Slug: "guide", Body: emptyBody,
		},
		Attribution: WordPressAttribution{PublishedAt: histDate},
		PublishPath: "/guide", HostID: patents.GardenID,
	})
	must(err)
	if !wpEN.Published || wpEN.Action != "created" {
		t.Fatalf("[%s] wpEN = %+v, want created+published", engine, wpEN)
	}
	// Second language in same Polylang group in Patents succeeds and shares TranslationGroupID.
	wpDE, err := store.ImportWordPressItem(ctx, WordPressImportInput{
		SourceKey: "legacy-wp", ExternalID: 102, GroupKey: "poly-1", Fingerprint: fpDE,
		Draft: CreateDraftInput{
			SiteID: site, GardenID: patents.GardenID, TypeID: postType, OwnerID: adminID, EditorID: adminID,
			Locale: "de", Title: "Patent Guide DE", Slug: "guide", Body: emptyBody,
		},
		Attribution: WordPressAttribution{PublishedAt: histDate},
		PublishPath: "/de/guide", HostID: patents.GardenID,
	})
	must(err)
	stEN, err := store.ContentStatus(ctx, site, wpEN.ContentID)
	must(err)
	stDE, err := store.ContentStatus(ctx, site, wpDE.ContentID)
	must(err)
	snapEN, err := store.GetRevision(ctx, wpEN.ContentID, postType, wpEN.Revision)
	must(err)
	snapDE, err := store.GetRevision(ctx, wpDE.ContentID, postType, wpDE.Revision)
	must(err)
	if stEN.GardenID != patents.GardenID || stDE.GardenID != patents.GardenID || snapEN.TranslationGroupID != snapDE.TranslationGroupID {
		t.Fatalf("[%s] Polylang items mismatch: EN=%+v DE=%+v groups=(%s,%s)", engine, stEN, stDE, snapEN.TranslationGroupID, snapDE.TranslationGroupID)
	}
	// Mixing Grants into the same Polylang group poly-1 MUST be rejected!
	fpFR := sha256.Sum256([]byte("wp-fr-3"))
	if _, err := store.ImportWordPressItem(ctx, WordPressImportInput{
		SourceKey: "legacy-wp", ExternalID: 103, GroupKey: "poly-1", Fingerprint: fpFR,
		Draft: CreateDraftInput{
			SiteID: site, GardenID: grants.GardenID, TypeID: postType, OwnerID: adminID, EditorID: adminID,
			Locale: "fr", Title: "Cross Garden Fail", Slug: "guide", Body: emptyBody,
		},
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("[%s] Polylang cross-garden import got %v, want ErrInvalid", engine, err)
	}
	// Replay of wpEN into a different garden MUST fail with ErrImportEdited!
	if _, err := store.ImportWordPressItem(ctx, WordPressImportInput{
		SourceKey: "legacy-wp", ExternalID: 101, GroupKey: "poly-1", Fingerprint: fpEN,
		Draft: CreateDraftInput{
			SiteID: site, GardenID: grants.GardenID, TypeID: postType, OwnerID: adminID, EditorID: adminID,
			Locale: "en", Title: "Patent Guide EN", Slug: "guide", Body: emptyBody,
		},
	}); !errors.Is(err, ErrImportEdited) {
		t.Fatalf("[%s] replay into different garden got %v, want ErrImportEdited", engine, err)
	}
	// Idempotent replay in the same garden returns unchanged!
	wpReplay, err := store.ImportWordPressItem(ctx, WordPressImportInput{
		SourceKey: "legacy-wp", ExternalID: 101, GroupKey: "poly-1", Fingerprint: fpEN,
		Draft: CreateDraftInput{
			SiteID: site, GardenID: patents.GardenID, TypeID: postType, OwnerID: adminID, EditorID: adminID,
			Locale: "en", Title: "Patent Guide EN", Slug: "guide", Body: emptyBody,
		},
		Attribution: WordPressAttribution{PublishedAt: histDate},
		PublishPath: "/guide", HostID: patents.GardenID,
	})
	must(err)
	if wpReplay.Action != "unchanged" || wpReplay.Published {
		t.Fatalf("[%s] idempotent replay = %+v, want unchanged+!published", engine, wpReplay)
	}

	// 6. Downgrade guards (480 -> 470) & clean down/up round-trip with Owner Q8 verification.
	// Currently: secDraft approval is in patents & shared (480 blocks); patents-inquiry is in patents & shared (477 blocks);
	// patentsFile is in main & shared (474 blocks).
	if err := runDownRange(ctx, engine, dsn, coreSchemaVersion, 470); err == nil {
		t.Fatalf("[%s] downgrade 480->470 succeeded while section approval is shared / non-main", engine)
	}
	// Clean up section approvals, verify 477 (forms) still refuses!
	_, err = store.db.ExecContext(ctx, store.bind(`DELETE FROM section_public_approvals WHERE site_id=?`), store.id(site))
	must(err)
	must(Migrate(ctx, engine, dsn))
	if err := runDownRange(ctx, engine, dsn, coreSchemaVersion, 470); err == nil {
		t.Fatalf("[%s] downgrade 480->470 succeeded while form is shared / non-main", engine)
	}
	// Move/unshare patents-inquiry form -> now 474 (media) still refuses because patentsFile has all_gardens=TRUE!
	_, err = store.SaveForm(ctx, site, patFormVer, FormDefinition{
		Key: "patents-inquiry", Title: "Patents Inquiry", Locale: "en", TypeID: formTypeID, FieldIDs: []uuid.UUID{formFieldID},
		Enabled: true, GardenID: mainGarden, AllGardens: false,
	})
	must(err)
	must(Migrate(ctx, engine, dsn))
	if err := runDownRange(ctx, engine, dsn, coreSchemaVersion, 470); err == nil {
		t.Fatalf("[%s] downgrade 480->470 succeeded while media file has all_gardens=TRUE", engine)
	}
	// Unshare patentsFile (already in mainGarden) -> clean 480 -> 470 -> 480 round trip!
	_, _, err = store.SetMediaFileGardenSharing(ctx, site, patentsFile.FileID, false)
	must(err)
	must(Migrate(ctx, engine, dsn))
	must(runDownRange(ctx, engine, dsn, coreSchemaVersion, 470))
	must(Migrate(ctx, engine, dsn))

	// Owner Q8 re-upgrade check: existing main-garden files MUST be backfilled to mainGarden with all_gardens=FALSE!
	gAfter, sharedAfter, err := store.MediaFileGarden(ctx, site, mainFile.FileID)
	must(err)
	if gAfter != mainGarden || sharedAfter {
		t.Fatalf("[%s] after 470->480 upgrade mainFile got (%s, %v), want (%s, false)", engine, gAfter, sharedAfter, mainGarden)
	}
}
