package storage

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestEditorialMediaImpactContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site, storyType, host := uuid.New(), uuid.New(), uuid.New()
	now := time.Date(2031, 8, 2, 12, 0, 0, 123456000, time.UTC)
	store.now = func() time.Time { return now }
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	actor, err := store.CreateSiteUser(ctx, site, "impact-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	check(err)
	check(store.EnableReusableSections(ctx, site))
	group := FieldDefinition{ID: uuid.New(), Key: "media", Kind: "container", Layout: "repeater", Public: true}
	gallery := FieldDefinition{ID: uuid.New(), ParentID: group.ID, Key: "gallery", Kind: "reference", ReferenceEditor: "image", ReferenceList: true, Public: true, MaxRows: 2}
	file := FieldDefinition{ID: uuid.New(), ParentID: group.ID, Key: "file", Kind: "reference", ReferenceEditor: "file"}
	definition := TypeDefinition{SiteID: site, TypeID: storyType, Namespace: "test", Key: "story", Label: "Story",
		Fields: []FieldDefinition{group, gallery, file}}
	check(store.ProvisionType(ctx, definition))
	old := registerEditorialTestMedia(t, ctx, store, site, uuid.Nil, "Pinned original", "image/png")
	replacement := registerEditorialTestMedia(t, ctx, store, site, old.FileID, "Replacement", "image/png")
	document := registerEditorialTestMedia(t, ctx, store, site, uuid.Nil, "Document replacement", "application/pdf")
	foreign := registerEditorialTestMedia(t, ctx, store, uuid.New(), uuid.Nil, "Foreign image", "image/png")
	for _, v := range []PrivateFileVersion{old, replacement, document} {
		check(store.SetMediaEditorial(ctx, site, v.ID, true))
	}
	oldRendition := FeaturedRendition{Checksum: strings.Repeat("a", 64), Size: 200, Width: 30, Height: 15}
	newRendition := FeaturedRendition{Checksum: strings.Repeat("b", 64), Size: 250, Width: 60, Height: 30}
	check(store.SetInlineRendition(ctx, site, old.ID, &oldRendition))
	check(store.SetInlineRendition(ctx, site, replacement.ID, &newRendition))
	create := func(typ uuid.UUID, title string, body []byte, values []FieldValue) Snapshot {
		t.Helper()
		draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor,
			Locale: "en", Title: title, Body: body, Values: values})
		check(err)
		return draft
	}
	editionBody := func(block, version uuid.UUID, alt, caption string) []byte {
		return fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[{"id":%q,"type":"core.image","version":1,"attrs":{"version_id":%q,"alt":%q,"caption":%q}}]}`, block, version, alt, caption)
	}
	sectionType, sectionBlock := SectionTypeID(site), uuid.New()
	section := create(sectionType, "Section", editionBody(sectionBlock, old.ID, "Edition alt", "Edition caption"), nil)
	change := func(draft Snapshot) PublicationChange {
		return PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}
	}
	check(store.ApproveReusableSection(ctx, change(section), section.Revision))
	sectionStatus, err := store.ContentStatus(ctx, site, section.ContentID)
	check(err)
	newSection, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: section.ContentID, TypeID: sectionType, EditorID: actor,
		ExpectedVersion: sectionStatus.Version, Title: "Different section draft", Body: editionBody(sectionBlock, old.ID, "Draft alt", "Draft caption")})
	check(err)
	if newSection.Revision == section.Revision {
		t.Fatal("fixture section failed to advance")
	}
	parent, row, galleryValue, fileValue := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	values := []FieldValue{
		{ID: parent, FieldID: group.ID, RowID: &row, State: "container", Kind: "container", Layout: &group.Layout},
		{ID: galleryValue, FieldID: gallery.ID, ParentID: &parent, State: "scalar", Kind: "reference", Reference: &old.ID},
		{ID: fileValue, FieldID: file.ID, ParentID: &parent, State: "scalar", Kind: "reference", Reference: &old.ID, Ordinal: 1},
	}
	pin := fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[{"id":%q,"type":"core.section","version":1,"attrs":{"section_id":%q,"revision":%d}}]}`, uuid.New(), section.ContentID, section.Revision)
	story := create(storyType, "Published story", pin, values)
	publish := PublishInput{PublicationChange: change(story), HostID: host, Revision: story.Revision, Path: "/en/impact", Visibility: "public"}
	_, err = store.Publish(ctx, publish)
	check(err)
	publish.ExpectedVersion++
	due := now.Add(time.Hour)
	_, err = store.SchedulePublication(ctx, ScheduleInput{PublishInput: publish, DueAt: due, Timezone: "UTC"})
	check(err)
	current := editionBody(uuid.New(), replacement.ID, "Different article draft", "")
	latest, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: story.ContentID, TypeID: storyType, EditorID: actor,
		ExpectedVersion: publish.ExpectedVersion, Title: "Different article draft", Body: current})
	check(err)

	scope := EditorialScope{SiteID: site, Locale: "en", TypeKey: "story"}
	read := func(stage string) []ReferenceUse {
		t.Helper()
		uses, err := store.ReferenceUsage(ctx, ReferenceUsageQuery{Scope: scope, Kind: "media", TargetID: old.ID, Stage: stage, Limit: 10})
		check(err)
		return uses
	}
	visible, scheduled := read("public"), read("scheduled")
	if len(visible) != 3 || len(scheduled) != 3 {
		t.Fatalf("expected three occurrences for each selected edition, got %+v and %+v", visible, scheduled)
	}
	for _, use := range scheduled {
		if use.DueAt == nil || !use.DueAt.Equal(due) || use.Revision != story.Revision {
			t.Fatalf("schedule did not retain its queued edition and time: %+v", use)
		}
	}
	var sectionUse, galleryUse, fileUse ReferenceUse
	for _, use := range visible {
		switch {
		case use.Section != nil:
			sectionUse = use
		case strings.HasSuffix(use.Location, "/"+galleryValue.String()):
			galleryUse = use
		case strings.HasSuffix(use.Location, "/"+fileValue.String()):
			fileUse = use
		}
	}
	input := func(use ReferenceUse, stage string, version uuid.UUID) SelectedMediaReplacement {
		return SelectedMediaReplacement{Stage: stage, TargetID: old.ID, Revision: use.Revision, Ordinal: use.Ordinal, ReplacementID: version}
	}
	preview := func(grant EditorialScope, in SelectedMediaReplacement, want error) ReferenceImpact {
		t.Helper()
		impact, err := store.PreviewSelectedMedia(ctx, grant, story.ContentID, in)
		if !errors.Is(err, want) {
			t.Fatalf("preview %+v with scope %+v returned %+v, %v; want %v", in, grant, impact, err, want)
		}
		return impact
	}
	pinned := input(sectionUse, "public", replacement.ID)
	impact := preview(scope, pinned, nil)
	if impact.Section == nil || impact.Section.ContentID != section.ContentID || impact.Section.Revision != section.Revision ||
		impact.Section.BlockID != sectionBlock || impact.Alt != "Edition alt" || impact.Caption != "Edition caption" ||
		impact.RenditionKind != "inline" || impact.OriginalWidth != 30 || impact.RenditionWidth != 60 {
		t.Fatalf("preview did not describe the immutable section edition: %+v", impact)
	}
	pinned.Stage = "scheduled"
	preview(scope, pinned, nil)
	pinned.Stage = "draft"
	preview(scope, pinned, ErrNotFound)
	pinned.Stage = "public"
	preview(EditorialScope{SiteID: site, ContentID: story.ContentID}, pinned, ErrNotFound)
	preview(EditorialScope{SiteID: site, Locale: "uk"}, pinned, ErrNotFound)
	preview(EditorialScope{SiteID: uuid.New()}, pinned, ErrNotFound)
	preview(scope, input(galleryUse, "public", foreign.ID), ErrNotFound)
	check(store.SetMediaEditorial(ctx, site, replacement.ID, false))
	preview(scope, pinned, ErrNotFound)
	check(store.SetMediaEditorial(ctx, site, replacement.ID, true))

	impact = preview(scope, input(galleryUse, "public", replacement.ID), nil)
	if impact.RenditionKind != "gallery" || impact.ReplacementName != replacement.Name || impact.OriginalHeight != 15 || impact.RenditionHeight != 30 {
		t.Fatalf("gallery preview lost its nested field or rendition: %+v", impact)
	}
	preview(scope, input(galleryUse, "public", document.ID), ErrMediaReferenceUnavailable)
	impact = preview(scope, input(fileUse, "public", document.ID), nil)
	if impact.RenditionKind != "" || impact.ReplacementName != document.Name || impact.RenditionWidth != 0 {
		t.Fatalf("file preview treated the document as a public image: %+v", impact)
	}
	status, err := store.ContentStatus(ctx, site, story.ContentID)
	check(err)
	if status.Version != latest.Version || status.DraftRevision != latest.Revision || status.PublishedRevision == nil || *status.PublishedRevision != story.Revision {
		t.Fatalf("preview changed the selected revisions: %+v", status)
	}
	isolated := create(storyType, "Restricted placement", []byte(`{"format":"pressprout.blocks","version":1,"blocks":[]}`), values[:2])
	isolatedStatus, err := store.ContentStatus(ctx, site, isolated.ContentID)
	check(err)
	definition.Fields[1].Key = "renamed_gallery"
	definition.Fields[1].EditRoles = `["editor"]`
	definition.Fields[1].HideWhenRestricted = true
	definition.Fields[2].EditRoles = `["editor"]`
	_, err = store.UpdateTypeSchema(ctx, definition, 1)
	check(err)
	restricted := scope
	restricted.FieldRole = "publisher"
	for _, stage := range []string{"public", "scheduled"} {
		page := ReferenceUsageQuery{Scope: restricted, Kind: "media", TargetID: old.ID, Stage: stage, Limit: 1}
		uses, err := store.ReferenceUsage(ctx, page)
		check(err)
		if len(uses) != 1 || uses[0].Ordinal != fileUse.Ordinal {
			t.Fatalf("%s first page did not skip the hidden occurrence: %+v", stage, uses)
		}
		page.After = &ReferenceUsageCursor{ContentID: uses[0].ContentID, Revision: uses[0].Revision, Ordinal: uses[0].Ordinal}
		uses, err = store.ReferenceUsage(ctx, page)
		check(err)
		if len(uses) != 1 || uses[0].Section == nil {
			t.Fatalf("%s second page lost a visible occurrence: %+v", stage, uses)
		}
		preview(restricted, input(galleryUse, stage, replacement.ID), ErrNotFound)
		preview(restricted, input(fileUse, stage, replacement.ID), nil)
	}
	allowed := restricted
	allowed.FieldRole = "editor"
	preview(allowed, input(galleryUse, "public", replacement.ID), nil)
	draftChange := ReferenceChange{Kind: "media", TargetID: old.ID, SourceRevision: isolated.Revision, Ordinal: 0, ReplacementID: replacement.ID}
	_, hiddenPreview, err := store.PlanReferenceChange(ctx, isolatedStatus, restricted, actor, true, draftChange)
	if !errors.Is(err, ErrNotFound) || hiddenPreview.Location != "" {
		t.Fatalf("draft planning exposed the hidden reference: %+v, %v", hiddenPreview, err)
	}
	_, _, err = store.PlanReferenceChange(ctx, isolatedStatus, allowed, actor, true, draftChange)
	check(err)

	_, err = store.SaveMediaVersionRights(ctx, SaveMediaRightsInput{SiteID: site, VersionID: old.ID, ActorID: actor,
		Territory: "UA", MediaRightsTerms: MediaRightsTerms{ExpiresAt: &due}})
	check(err)
	report := MediaRightsRange{SiteID: site, From: now, To: due.Add(time.Minute), Limit: 1}
	for _, contentID := range []uuid.UUID{uuid.Nil, isolated.ContentID} {
		restricted.ContentID = contentID
		rows, err := store.ExpiringEditorialMediaRights(ctx, report, restricted, "draft")
		check(err)
		if len(rows) != 0 {
			t.Fatalf("rights report included a version referenced only in a hidden field: %+v", rows)
		}
		allowed.ContentID = contentID
		rows, err = store.ExpiringEditorialMediaRights(ctx, report, allowed, "draft")
		check(err)
		if len(rows) != 1 || rows[0].VersionID != old.ID {
			t.Fatalf("rights report lost a version referenced in an allowed field: %+v", rows)
		}
	}
	_, err = store.Trash(ctx, change(latest))
	check(err)
	preview(scope, pinned, ErrNotFound)
}
