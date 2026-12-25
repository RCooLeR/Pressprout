package storage

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/quality"
)

// Readers get the exact pinned sections, so a check covers the same content
// and names each place it appears.
func TestPinnedSectionQualityContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	site, articleType := uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	actor, err := s.CreateSiteUser(ctx, site, "section-quality", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	must(s.EnableReusableSections(ctx, site))
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: articleType, Namespace: "test", Key: "article", Label: "Article"}))
	image := registerEditorialTestMedia(t, ctx, s, site, uuid.New(), "river.png", "image/png")
	must(s.SetMediaEditorial(ctx, site, image.ID, true))

	body := func(blocks ...map[string]any) []byte {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": blocks})
		must(err)
		return raw
	}
	link := func(id uuid.UUID, href string) map[string]any {
		run := map[string]any{"type": "text", "text": "Opening hours", "marks": []any{map[string]any{"type": "link", "attrs": map[string]string{"href": href}}}}
		return map[string]any{"id": id, "type": "core.rich-text", "version": 1, "attrs": map[string]any{"document": map[string]any{
			"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": []any{run}}}}}}
	}
	picture := func(id uuid.UUID, alt string) map[string]any {
		return map[string]any{"id": id, "type": "core.image", "version": 1, "attrs": map[string]any{"version_id": image.ID, "alt": alt, "caption": ""}}
	}
	pin := func(id uuid.UUID, target Snapshot) map[string]any {
		return map[string]any{"id": id, "type": "core.section", "version": 1,
			"attrs": map[string]any{"section_id": target.ContentID, "revision": target.Revision}}
	}
	create := func(typeID uuid.UUID, title string, body []byte) Snapshot {
		t.Helper()
		snap, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typeID, OwnerID: actor, EditorID: actor, Locale: "en", Title: title, Body: body})
		must(err)
		return snap
	}
	save := func(prior Snapshot, body []byte) Snapshot {
		t.Helper()
		next, err := s.SaveDraft(ctx, SaveDraftInput{ContentID: prior.ContentID, TypeID: prior.TypeID, EditorID: actor,
			ExpectedVersion: prior.Version, Title: prior.Title, Body: body})
		must(err)
		return next
	}

	linkID, pictureID := uuid.New(), uuid.New()
	leaf := create(SectionTypeID(site), "Hours", body(link(linkID, "hours"), picture(pictureID, " ")))
	nestedPin := uuid.New()
	nested := create(SectionTypeID(site), "Visit", body(pin(nestedPin, leaf)))
	direct, first, second := uuid.New(), uuid.New(), uuid.New()
	article := create(articleType, "Museum", body(link(direct, "/museum/hours"), pin(first, nested), pin(second, nested)))

	page, err := url.Parse("https://public.example/museum/visit")
	must(err)
	broken := map[string]bool{"/museum/hours": true}
	scope := EditorialScope{SiteID: site, Reach: LocaleReach("en"), Locale: "en"}
	run := func(snap Snapshot) (quality.Report, QualityCheckResult) {
		t.Helper()
		draft, err := s.QualityDraft(ctx, scope, snap.ContentID, snap.Revision)
		must(err)
		probed := make(map[string]int)
		report, err := quality.Analyze(ctx, quality.Document(draft), page, func(_ context.Context, target *url.URL) (int, error) {
			if probed[target.Path]++; probed[target.Path] > 1 {
				t.Fatalf("%s was probed twice", target.Path)
			}
			if broken[target.Path] {
				return http.StatusNotFound, nil
			}
			return http.StatusOK, nil
		})
		must(err)
		findings := make([]QualityCandidate, 0, len(report.Findings))
		for _, finding := range report.Findings {
			findings = append(findings, QualityCandidate(finding))
		}
		result, err := s.ReconcileContentQuality(ctx, QualityCheck{SiteID: site, ActorID: actor, ContentID: snap.ContentID, Revision: snap.Revision,
			CompleteRules: report.CompleteRules, Findings: findings, ClearedLinks: report.ClearedLinks, UncheckedOccurrences: report.UncheckedOccurrences})
		must(err)
		return report, result
	}

	report, result := run(article)
	if report.UncheckedSections != 0 || len(report.CompleteRules) != 2 || result.Created != 5 {
		t.Fatalf("pinned content was not checked: %+v, %+v", report, result)
	}
	want := make(map[string]bool)
	for _, root := range []uuid.UUID{first, second} {
		section := uuid.NewSHA1(root, nestedPin[:])
		want[quality.MissingAlt+" "+uuid.NewSHA1(section, pictureID[:]).String()] = true
		want[quality.BrokenLocalLink+" "+uuid.NewSHA1(section, linkID[:]).String()] = true
	}
	want[quality.BrokenLocalLink+" "+direct.String()] = true
	for _, finding := range report.Findings {
		id := finding.Occurrence
		if finding.Rule == quality.BrokenLocalLink {
			id = id[:36]
		}
		if !want[finding.Rule+" "+id] {
			t.Fatalf("a finding names an unknown place: %+v", finding)
		}
		delete(want, finding.Rule+" "+id)
	}

	// The article keeps its pin, so neither a newer section revision nor the
	// section's retirement changes what readers get.
	fixed := save(leaf, body(link(linkID, "/museum/open"), picture(pictureID, "River bank")))
	status, err := s.ContentStatus(ctx, site, nested.ContentID)
	must(err)
	_, err = s.Trash(ctx, PublicationChange{SiteID: site, ContentID: nested.ContentID, ActorID: actor, ExpectedVersion: status.Version})
	must(err)
	if retired, result := run(article); !slices.Equal(retired.Findings, report.Findings) || result.Retained != 5 || result.Resolved != 0 {
		t.Fatalf("a retained pin was checked against other content: %+v, %+v", retired, result)
	}

	// Moving a pin keeps its places, so the repaired ones close by identity.
	replacement := create(SectionTypeID(site), "Visit again", body(pin(nestedPin, fixed)))
	moved := save(article, body(link(direct, "/museum/hours"), pin(first, replacement), pin(second, nested)))
	if _, result := run(moved); result.Created != 0 || result.Resolved != 2 || result.Retained != 3 {
		t.Fatalf("a moved pin lost its findings: %+v", result)
	}

	// Content that cannot be read is reported and closes nothing.
	broken["/museum/hours"] = false
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE content_items SET locale='fr' WHERE site_id=? AND content_id=?"), s.id(site), s.id(nested.ContentID))
	must(err)
	report, result = run(moved)
	if report.UncheckedSections != 1 || len(report.CompleteRules) != 0 || result.Resolved != 1 {
		t.Fatalf("an unread section closed findings: %+v, %+v", report, result)
	}
	open, err := s.ContentQualityFindings(ctx, QualityQuery{SiteID: site, ActorID: actor, ContentID: article.ContentID, State: "open", Limit: 10})
	must(err)
	if len(open) != 2 {
		t.Fatalf("expected the unread section's two findings to stay open, got %+v", open)
	}
	if _, err := s.QualityDraft(ctx, EditorialScope{SiteID: site, Reach: LocaleReach("fr"), Locale: "fr"}, article.ContentID, moved.Revision); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another language's scope read the draft: %v", err)
	}
}
