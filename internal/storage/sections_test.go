package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

func TestPinnedSectionsContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	site, other, ordinary, host := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	actor, err := s.CreateSiteUser(ctx, site, "fragment-publisher", "fixture-verifier", UserGrant{Role: "admin"}, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{site, other} {
		if err := s.EnableReusableSections(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: ordinary, Namespace: "test", Key: "article", Label: "Article"}); err != nil {
		t.Fatal(err)
	}
	paragraph := func(text string) []byte {
		return fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[{"id":%q,"type":"core.paragraph","version":1,"attrs":{"text":%q}}]}`, uuid.New(), text)
	}
	pinBody := func(target uuid.UUID, revision int64) []byte {
		return fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[{"id":%q,"type":"core.section","version":1,"attrs":{"section_id":%q,"revision":%d}}]}`, uuid.New(), target, revision)
	}
	create := func(siteID, typeID uuid.UUID, locale, title string, body []byte) (Snapshot, error) {
		t.Helper()
		return s.CreateDraft(ctx, CreateDraftInput{SiteID: siteID, TypeID: typeID, OwnerID: actor, EditorID: actor,
			Locale: locale, Title: title, Body: body})
	}
	mustCreate := func(siteID, typeID uuid.UUID, locale, title string, body []byte) Snapshot {
		t.Helper()
		result, err := create(siteID, typeID, locale, title, body)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	fragment := mustCreate(site, SectionTypeID(site), "en", "Reusable title", paragraph("Previously approved fragment"))
	uk := mustCreate(site, SectionTypeID(site), "uk", "Ukrainian fragment", paragraph("Private Ukrainian text"))
	foreign := mustCreate(other, SectionTypeID(other), "en", "Unrelated site", paragraph("Private foreign site text"))
	for _, wrong := range []Snapshot{uk, foreign} {
		if _, err := create(site, ordinary, "en", "Unauthorized draft", pinBody(wrong.ContentID, 1)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("cross-site or locale pin was not rejected: %v", err)
		}
	}
	first := mustCreate(site, ordinary, "en", "Parent article", pinBody(fragment.ContentID, 1))
	change := func(snap Snapshot) PublicationChange {
		return PublicationChange{SiteID: site, ContentID: snap.ContentID, ActorID: actor, ExpectedVersion: snap.Version}
	}
	publish := PublishInput{PublicationChange: change(first), HostID: host, Revision: 1, Path: "/en/parent", Visibility: "public"}
	if _, err := s.Publish(ctx, publish); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unapproved fragment was accepted for public delivery: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	limited, err := s.CreateSiteUser(ctx, site, "fragment-translator", "fixture-verifier",
		UserGrant{Role: "translator", Locale: "en"}, false)
	if err != nil {
		t.Fatal(err)
	}
	for index, user := range []uuid.UUID{limited, actor} {
		session, token := [32]byte{byte(index + 1)}, [32]byte{byte(index + 11)}
		if err := s.CreateUserSession(ctx, site, user, 1, session, now.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		grant := PreviewGrant{ID: uuid.New(), SiteID: site, ContentID: first.ContentID, SessionDigest: session,
			TokenDigest: token, Revision: first.Revision, ExpiresAt: now.Add(time.Minute)}
		if err := s.CreatePreview(ctx, grant, now); err != nil {
			t.Fatal(err)
		}
		// The translator's language covers the pinned fragment, so both previews expand it.
		page, err := s.PreviewPage(ctx, site, host, token, now)
		if err != nil || !bytes.Contains(page.Body, []byte("Previously approved fragment")) {
			t.Fatalf("authorized preview did not expand exact private fragment: %v", err)
		}
	}
	if err := s.ApproveReusableSection(ctx, change(fragment), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Publish(ctx, publish); err != nil {
		t.Fatal(err)
	}
	query := ReferenceUsageQuery{Scope: EditorialScope{SiteID: site, Reach: LocaleReach("en")}, Kind: "article", Stage: "public", TargetID: fragment.ContentID, Limit: 10}
	uses, err := s.ReferenceUsage(ctx, query)
	if err != nil || len(uses) != 1 || uses[0].TargetRevision != 1 || uses[0].ContentID != first.ContentID {
		t.Fatalf("usage did not identify a frozen section revision: %+v %v", uses, err)
	}
	copy, err := s.CopyReusableSection(ctx, EditorialScope{SiteID: site, Reach: EverythingReach()}, "en", content.SectionPin{SectionID: fragment.ContentID, Revision: 1})
	if err != nil || bytes.Equal(copy, fragment.Body) || !bytes.Contains(copy, []byte("Previously approved fragment")) {
		t.Fatalf("copied section did not rekey its editable blocks: %v", err)
	}
	if _, err := s.SaveDraft(ctx, SaveDraftInput{ContentID: fragment.ContentID, TypeID: fragment.TypeID, EditorID: actor,
		ExpectedVersion: fragment.Version, Title: fragment.Title, Body: pinBody(fragment.ContentID, 1)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("self cycle did not fail: %v", err)
	}
	nested := mustCreate(site, SectionTypeID(site), "en", "Nested section", pinBody(fragment.ContentID, 1))
	if _, err := s.SaveDraft(ctx, SaveDraftInput{ContentID: fragment.ContentID, TypeID: fragment.TypeID, EditorID: actor,
		ExpectedVersion: fragment.Version, Title: fragment.Title, Body: pinBody(nested.ContentID, 1)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("indirect cycle did not fail: %v", err)
	}
	next, err := s.SaveDraft(ctx, SaveDraftInput{ContentID: fragment.ContentID, TypeID: fragment.TypeID, EditorID: actor,
		ExpectedVersion: fragment.Version, Title: "New title", Body: paragraph("Unapproved future change")})
	if err != nil {
		t.Fatal(err)
	}
	choices, err := s.EditorialSections(ctx, EditorialScope{SiteID: site, Reach: EverythingReach(), ContentID: fragment.ContentID}, "en", uuid.Nil, 1)
	if err != nil || len(choices) != 1 || choices[0].Approved || choices[0].Revision != 2 || choices[0].LatestApproved == nil ||
		choices[0].LatestApproved.Revision != 1 || choices[0].LatestApproved.Title != fragment.Title {
		t.Fatalf("section choices after draft edit: %+v %v", choices, err)
	}
	selected := pinBody(fragment.ContentID, choices[0].LatestApproved.Revision)
	linked := mustCreate(site, ordinary, "en", "Approved choice", selected)
	if _, err := s.Publish(ctx, PublishInput{PublicationChange: change(linked), HostID: host, Revision: 1, Path: "/en/linked", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	second := mustCreate(site, ordinary, "en", "Selected second article", pinBody(fragment.ContentID, 1))
	query.Stage = "draft"
	uses, err = s.ReferenceUsage(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	var occurrence ReferenceUse
	for _, use := range uses {
		if use.ContentID == second.ContentID {
			occurrence = use
		}
	}
	if occurrence.Revision != second.Revision {
		t.Fatalf("selected edition did not appear in draft usage: %+v", uses)
	}
	status, err := s.ContentStatus(ctx, site, second.ContentID)
	if err != nil {
		t.Fatal(err)
	}
	update := ReferenceChange{Kind: "article", TargetID: fragment.ContentID, SourceRevision: occurrence.Revision,
		Ordinal: occurrence.Ordinal, SectionRevision: next.Revision}
	if _, _, err := s.PlanReferenceChange(ctx, status, query.Scope, actor, false, update); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unapproved advancement appeared eligible: %v", err)
	}
	if err := s.ApproveReusableSection(ctx, change(next), next.Revision); err != nil {
		t.Fatal(err)
	}
	input, impact, err := s.PlanReferenceChange(ctx, status, query.Scope, actor, false, update)
	if err != nil || impact.SectionRevision != 1 || impact.Version != status.Version {
		t.Fatalf("selected advancement preview is incorrect: %+v %v", impact, err)
	}
	advanced, err := s.SaveDraft(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveDraft(ctx, input); !errors.Is(err, ErrConflict) {
		t.Fatalf("replayed advancement overwrote the newer draft: %v", err)
	}
	if _, err := s.Publish(ctx, PublishInput{PublicationChange: change(advanced), HostID: host, Revision: advanced.Revision,
		Path: "/en/selected", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	advancedPage, err := s.LookupPublicPage(ctx, site, host, "/en/selected")
	if err != nil || !bytes.Contains(advancedPage.Body, []byte("Unapproved future change")) {
		t.Fatalf("selected public page did not advance: %v", err)
	}
	if _, err := s.Trash(ctx, change(next)); err != nil {
		t.Fatal(err)
	}
	public, err := s.LookupPublicPage(ctx, site, host, publish.Path)
	if err != nil || !bytes.Contains(public.Body, []byte("Previously approved fragment")) || bytes.Contains(public.Body, []byte("Unapproved future change")) {
		t.Fatalf("existing page lost its approved pin after edit and retirement: %v", err)
	}
	if _, err := create(site, ordinary, "en", "After retirement", pinBody(fragment.ContentID, 1)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("new selection accepted a retired reusable section: %v", err)
	}
	status, err = s.ContentStatus(ctx, site, linked.ContentID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveDraft(ctx, SaveDraftInput{ContentID: linked.ContentID, TypeID: ordinary, EditorID: actor,
		ExpectedVersion: status.Version, Title: "Updated title", Body: selected}); err != nil {
		t.Fatalf("unrelated edit lost its retained pin: %v", err)
	}
	for _, stage := range []string{"draft", "published", "scheduled"} {
		t.Run("protect_nested_"+stage, func(t *testing.T) {
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			leaf := mustCreate(site, SectionTypeID(site), "en", "Leaf", paragraph("Keep this"))
			check(s.ApproveReusableSection(ctx, change(leaf), 1))
			wrapper := mustCreate(site, SectionTypeID(site), "en", "Wrapper", pinBody(leaf.ContentID, 1))
			check(s.ApproveReusableSection(ctx, change(wrapper), 1))
			page := mustCreate(site, ordinary, "en", "Page", pinBody(wrapper.ContentID, 1))
			publish := PublishInput{PublicationChange: change(page), HostID: host, Revision: 1, Path: "/en/keep-" + stage, Visibility: "public"}
			switch stage {
			case "published":
				_, err := s.Publish(ctx, publish)
				check(err)
			case "scheduled":
				_, err := s.SchedulePublication(ctx, ScheduleInput{PublishInput: publish, DueAt: time.Now().Add(time.Hour), Timezone: "UTC"})
				check(err)
			}
			replace := func(snap Snapshot) {
				status, err := s.ContentStatus(ctx, site, snap.ContentID)
				check(err)
				_, err = s.SaveDraft(ctx, SaveDraftInput{ContentID: snap.ContentID, TypeID: snap.TypeID, EditorID: actor,
					ExpectedVersion: status.Version, Title: snap.Title, Body: paragraph("New draft without pins")})
				check(err)
			}
			replace(wrapper)
			if stage != "draft" {
				replace(page)
			}
			trashed, err := s.Trash(ctx, change(leaf))
			check(err)
			input := PurgeContentInput{SiteID: site, ContentID: leaf.ContentID, ActorID: actor, ExpectedVersion: trashed.Version}
			_, err = s.PurgeTrashedContent(ctx, input)
			var blocked *ContentPurgeBlocked
			if !errors.As(err, &blocked) || blocked.Sections != 2 {
				t.Fatalf("nested %s pin should block deletion: %v, %+v", stage, err, blocked)
			}
			if stage == "draft" {
				replace(page)
				_, err = s.PurgeTrashedContent(ctx, input)
				if !errors.As(err, &blocked) || blocked.Sections != 2 {
					t.Fatalf("historical pins did not block deletion: %v, %+v", err, blocked)
				}
				untrash := change(leaf)
				untrash.ExpectedVersion = trashed.Version
				_, err = s.RestoreTrash(ctx, untrash)
				check(err)
				for _, snap := range []Snapshot{page, wrapper} {
					status, err := s.ContentStatus(ctx, site, snap.ContentID)
					check(err)
					_, err = s.RestoreRevision(ctx, RestoreRevisionInput{Scope: EditorialScope{SiteID: site, Reach: EverythingReach()}, ContentID: snap.ContentID, EditorID: actor, Revision: 1, ExpectedVersion: status.Version})
					check(err)
				}
			}
		})
	}
	t.Run("inherited_inline_images", func(t *testing.T) { testPinnedSectionImages(t, ctx, s, engine, dsn) })
}

func testPinnedSectionImages(t *testing.T, ctx context.Context, s *Store, engine Engine, dsn string) {
	site, articleType, host := uuid.New(), uuid.New(), uuid.New()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	actor, err := s.CreateSiteUser(ctx, site, "image-publisher", "fixture-verifier", UserGrant{Role: "admin"}, true)
	check(err)
	check(s.EnableReusableSections(ctx, site))
	sectionType := SectionTypeID(site)
	check(s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: articleType, Namespace: "test", Key: "article", Label: "Article"}))
	old := registerEditorialTestMedia(t, ctx, s, site, uuid.New(), "original.png", "image/png")
	inherited := registerEditorialTestMedia(t, ctx, s, site, uuid.New(), "inherited.png", "image/png")
	replacement := registerEditorialTestMedia(t, ctx, s, site, old.FileID, "replacement.png", "image/png")
	rendition := FeaturedRendition{Checksum: strings.Repeat("b", 64), Size: 212, Width: 18, Height: 9, MediaType: "image/jpeg"}
	for _, image := range []PrivateFileVersion{old, inherited, replacement} {
		check(s.SetMediaEditorial(ctx, site, image.ID, true))
		check(s.SetInlineRendition(ctx, site, image.ID, &rendition))
	}
	pinBlock := func(target Snapshot) map[string]any {
		return map[string]any{"id": uuid.New(), "type": "core.section", "version": 1,
			"attrs": map[string]any{"section_id": target.ContentID, "revision": target.Revision}}
	}
	imageBlock := func(id, image uuid.UUID) map[string]any {
		return map[string]any{"id": id, "type": "core.image", "version": 1,
			"attrs": map[string]any{"version_id": image, "alt": "River bank", "caption": "From the bridge"}}
	}
	create := func(typeID uuid.UUID, title string, blocks ...map[string]any) Snapshot {
		t.Helper()
		body, err := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": blocks})
		check(err)
		snap, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typeID, OwnerID: actor, EditorID: actor,
			Locale: "en", Title: title, Body: body})
		check(err)
		return snap
	}
	leafBlock := uuid.New()
	leaf := create(sectionType, "Image section", imageBlock(leafBlock, old.ID), imageBlock(uuid.New(), inherited.ID))
	nested := create(sectionType, "Nested section", pinBlock(leaf))
	unchangedPin, selectedPin := pinBlock(nested), pinBlock(nested)
	unchangedID, selectedID := unchangedPin["id"].(uuid.UUID), selectedPin["id"].(uuid.UUID)
	article := create(articleType, "Article", imageBlock(uuid.New(), old.ID), unchangedPin, selectedPin)
	change := func(snap Snapshot) PublicationChange {
		return PublicationChange{SiteID: site, ContentID: snap.ContentID, ActorID: actor, ExpectedVersion: snap.Version}
	}
	approve := func(snap Snapshot) { check(s.ApproveReusableSection(ctx, change(snap), snap.Revision)) }
	publish := func(snap Snapshot) {
		t.Helper()
		_, err := s.Publish(ctx, PublishInput{PublicationChange: change(snap), HostID: host, Revision: snap.Revision,
			Path: "/en/images", Visibility: "public"})
		check(err)
	}
	approve(leaf)
	approve(nested)
	publish(article)

	now := time.Now().UTC().Truncate(time.Microsecond)
	preview := func(item Snapshot, user uuid.UUID, key byte) (PreviewGrant, [32]byte) {
		t.Helper()
		session, token := [32]byte{key}, [32]byte{key + 10}
		check(s.CreateUserSession(ctx, site, user, 1, session, now.Add(time.Hour)))
		grant := PreviewGrant{ID: uuid.New(), SiteID: site, ContentID: item.ContentID, SessionDigest: session,
			TokenDigest: token, Revision: item.Revision, ExpiresAt: now.Add(time.Minute)}
		check(s.CreatePreview(ctx, grant, now))
		return grant, token
	}
	for key, item := range []Snapshot{article, nested} {
		grant, token := preview(item, actor, byte(key+3))
		_, err := s.PreviewInlineRendition(ctx, site, token, inherited.ID, now)
		check(err)
		page, err := s.PreviewPage(ctx, site, host, token, now)
		check(err)
		if page.InlineImages[inherited.ID] != rendition {
			t.Fatal("preview omitted the pinned rendition")
		}
		check(s.SetInlineRendition(ctx, site, inherited.ID, nil))
		if _, err := s.PreviewInlineRendition(ctx, site, token, inherited.ID, now); !errors.Is(err, ErrNotFound) {
			t.Fatalf("live preview served a revoked rendition: %v", err)
		}
		check(s.SetInlineRendition(ctx, site, inherited.ID, &rendition))
		check(s.RevokePreview(ctx, site, grant.SessionDigest, item.ContentID, grant.ID))
		if _, err := s.PreviewInlineRendition(ctx, site, token, inherited.ID, now); !errors.Is(err, ErrNotFound) {
			t.Fatalf("revoked preview served a rendition: %v", err)
		}
	}

	publicRendition := func(version uuid.UUID, available bool) {
		t.Helper()
		got, err := s.PublishedInlineRendition(ctx, site, host, article.ContentID, version)
		if available && (err != nil || got != rendition) || !available && !errors.Is(err, ErrNotFound) {
			t.Fatalf("wrong public rendition availability for %s: %+v %v", version, got, err)
		}
	}
	publicRendition(inherited.ID, true)
	if _, err := s.PublishedInlineRendition(ctx, site, uuid.New(), article.ContentID, inherited.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong host could fetch inherited media: %v", err)
	}
	if _, err := s.PublishedInlineRendition(ctx, site, host, leaf.ContentID, inherited.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("section itself exposed a public image route: %v", err)
	}
	check(s.SetInlineRendition(ctx, site, inherited.ID, nil))
	publicRendition(inherited.ID, false)
	check(s.SetInlineRendition(ctx, site, inherited.ID, &rendition))

	for range referenceUsageBatch {
		create(articleType, "Rebuild filler", imageBlock(uuid.New(), old.ID))
	}
	check(s.RestartReferenceUsageRebuild(ctx, site))
	scope := EditorialScope{SiteID: site, Reach: LocaleReach("en")}
	query := ReferenceUsageQuery{Scope: scope, Kind: "media", Stage: "public", TargetID: old.ID, Limit: 10}
	if _, err := s.ReferenceUsage(ctx, query); !errors.Is(err, ErrReferenceUsageRebuilding) {
		t.Fatalf("restart did not queue an inherited image rebuild: %v", err)
	}
	count, ready, err := s.ReindexReferenceUsageBatch(ctx, site)
	if err != nil || ready || count != referenceUsageBatch {
		t.Fatalf("first rebuild batch did not checkpoint: %d %t %v", count, ready, err)
	}
	reopened, err := Open(ctx, engine, dsn)
	check(err)
	defer reopened.Close()
	finishRebuild := func() {
		t.Helper()
		for {
			_, ready, err := reopened.ReindexReferenceUsageBatch(ctx, site)
			check(err)
			if ready {
				break
			}
		}
		publicRendition(inherited.ID, true)
		if count, ready, err := reopened.ReindexReferenceUsageBatch(ctx, site); err != nil || !ready || count != 0 {
			t.Fatalf("completed rebuild did not stay complete: %d %t %v", count, ready, err)
		}
	}
	finishRebuild()
	check(s.RestartReferenceUsageRebuild(ctx, site))
	finishRebuild()
	uses, err := s.ReferenceUsage(ctx, query)
	check(err)
	if len(uses) != 3 || uses[0].Section != nil || uses[1].Section == nil || uses[2].Section == nil ||
		*uses[1].Section != (ReferenceSectionOrigin{ContentID: leaf.ContentID, Revision: leaf.Revision, BlockID: leafBlock}) ||
		*uses[1].Section != *uses[2].Section || uses[1].Location == uses[2].Location {
		t.Fatalf("repeated nested paths or direct occurrence were lost: %+v", uses)
	}
	scoped := query
	scoped.Scope.ContentID = article.ContentID
	scopedUses, err := s.ReferenceUsage(ctx, scoped)
	check(err)
	if len(scopedUses) != 1 || scopedUses[0].Section != nil {
		t.Fatalf("article-only scope exposed inherited usage: %+v", scopedUses)
	}
	status, err := s.ContentStatus(ctx, site, article.ContentID)
	check(err)
	_, frozenToken := preview(article, actor, 5)
	if !strings.HasPrefix(uses[2].Location, "sections/"+selectedID.String()+"/") {
		t.Fatalf("second nested occurrence did not identify the intended root pin: %s", uses[2].Location)
	}
	in, impact, err := s.PlanReferenceChange(ctx, status, scope, actor, false, ReferenceChange{
		Kind: "media", TargetID: old.ID, SourceRevision: article.Revision, Ordinal: uses[2].Ordinal, ReplacementID: replacement.ID})
	check(err)
	if in.ContentID != leaf.ContentID || impact.Alt != "River bank" || impact.Caption != "From the bridge" {
		t.Fatalf("replacement did not target the exact original section image: %+v", impact)
	}
	updatedLeaf, err := s.SaveDraft(ctx, in)
	check(err)
	approve(updatedLeaf)
	advance := func(source, target Snapshot, pinID uuid.UUID) Snapshot {
		t.Helper()
		uses, err := s.ReferenceUsage(ctx, ReferenceUsageQuery{Scope: scope, Kind: "article", Stage: "draft", TargetID: target.ContentID, Limit: 10})
		check(err)
		status, err := s.ContentStatus(ctx, site, source.ContentID)
		check(err)
		for _, use := range uses {
			if use.ContentID == source.ContentID && (pinID == uuid.Nil || use.Location == "blocks/"+pinID.String()) {
				in, _, err := s.PlanReferenceChange(ctx, status, scope, actor, false, ReferenceChange{
					Kind: "article", TargetID: target.ContentID, SourceRevision: source.Revision, Ordinal: use.Ordinal, SectionRevision: target.Revision})
				check(err)
				updated, err := s.SaveDraft(ctx, in)
				check(err)
				return updated
			}
		}
		t.Fatal("could not find the selected pin")
		return Snapshot{}
	}
	updatedNested := advance(nested, updatedLeaf, uuid.Nil)
	approve(updatedNested)
	updatedArticle := advance(article, updatedNested, selectedID)
	pins, err := content.SectionPinBlocks(updatedArticle.Body)
	check(err)
	if pins[unchangedID].Revision != nested.Revision || pins[selectedID].Revision != updatedNested.Revision {
		t.Fatalf("advancement changed the wrong pin: %+v", pins)
	}
	publicRendition(replacement.ID, false)
	publish(updatedArticle)
	publicRendition(replacement.ID, true)
	publicRendition(old.ID, true)
	if _, err := s.PreviewInlineRendition(ctx, site, frozenToken, replacement.ID, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("frozen preview accepted a replacement from a later pin: %v", err)
	}
	page, err := s.LookupPublicPage(ctx, site, host, "/en/images")
	check(err)
	if bytes.Count(page.Body, []byte(old.ID.String())) != 2 || bytes.Count(page.Body, []byte(replacement.ID.String())) != 1 ||
		page.InlineImages[old.ID] != rendition || page.InlineImages[replacement.ID] != rendition {
		t.Fatal("advancement affected a sibling pin or direct image")
	}
	frozen, err := s.GetRevision(ctx, leaf.ContentID, sectionType, leaf.Revision)
	check(err)
	if !bytes.Equal(frozen.Body, leaf.Body) {
		t.Fatal("replacement rewrote a frozen section revision")
	}
	t.Run("legacy_purge", func(t *testing.T) {
		image := registerEditorialTestMedia(t, ctx, s, site, uuid.New(), "legacy.png", "image/png")
		check(s.SetMediaEditorial(ctx, site, image.ID, true))
		check(s.SetInlineRendition(ctx, site, image.ID, &rendition))
		section := create(sectionType, "Legacy", imageBlock(uuid.New(), image.ID))
		parent := create(articleType, "Historical parent", pinBlock(section))
		_, err := s.SaveDraft(ctx, SaveDraftInput{ContentID: parent.ContentID, TypeID: articleType, EditorID: actor, ExpectedVersion: parent.Version, Title: "Without pins", Body: []byte("[]")})
		check(err)
		trashed, err := s.Trash(ctx, change(section))
		check(err)
		// Simulate the former guard while retaining the historical media path.
		_, err = s.db.ExecContext(ctx, s.bind("DELETE FROM revision_reference_uses WHERE site_id=? AND target_id=? AND target_kind='article'"), s.id(site), s.id(section.ContentID))
		check(err)
		_, err = s.PurgeTrashedContent(ctx, PurgeContentInput{SiteID: site, ContentID: section.ContentID, ExpectedVersion: trashed.Version, ActorID: actor})
		check(err)
		check(s.RestartReferenceUsageRebuild(ctx, site))
		finishRebuild()
		history, err := s.ReferenceUsage(ctx, ReferenceUsageQuery{Scope: scope, Kind: "media", Stage: "history", TargetID: image.ID, Limit: 10})
		check(err)
		if len(history) != 1 || history[0].ContentID != parent.ContentID || history[0].Section == nil {
			t.Fatalf("historical claim lost: %+v", history)
		}
		digest := [32]byte{99}
		check(s.CreateUserSession(ctx, site, actor, 1, digest, now.Add(time.Hour)))
		detail, err := s.ReadEditorialRevision(ctx, EditorialAuthority{Kind: EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest}, parent.ContentID, 1)
		check(err)
		if !detail.PurgedSection {
			t.Fatal("history did not flag the purged pin")
		}
		if err := s.DeleteMediaFile(ctx, site, image.FileID); !errors.Is(err, ErrMediaInUse) {
			t.Fatalf("historical media no longer protected: %v", err)
		}
		unrelated := registerEditorialTestMedia(t, ctx, s, site, uuid.New(), "unrelated.png", "image/png")
		check(s.DeleteMediaFile(ctx, site, unrelated.FileID))
	})
}
