package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Keep a promoted publication and a newer, separately promoted draft so
// restoring a backup cannot pass by merely recovering the retained WXR.
func prepareACFBodyBackup(t *testing.T, source *storage.Store, site, kind, host, actor uuid.UUID) func(*storage.Store) {
	t.Helper()
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const body = `{"format":"pressprout.blocks","version":1,"blocks":[{"id":"b33bdeb1-69f8-4729-89d4-92dfafabc55a","type":"wordpress.source","version":1,"attrs":{"meta":[
		{"key":"intro","value":"<h4><a href='/restored?phase=published&amp;mode=full'><em>H</em><sub>2</sub>O</a> publishedrestoreacf</h4>"},{"key":"_intro","value":"field_intro"},
		{"key":"extra","value":"<h5><a href='/restored?phase=draft&amp;mode=full'><strong>x</strong><sup>3</sup></a> draftrestoreacf</h5>"},{"key":"_extra","value":"field_extra"},
		{"key":"unselected","value":"privaterestoreacf"}]}}]}`
	first, err := source.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Review recovery", Slug: "acf-review-recovery", Body: json.RawMessage(body)})
	check(err)
	selection := func(name string) []importer.ACFBodySelection {
		return []importer.ACFBodySelection{{MetaKey: name, FieldKey: "field_" + name}}
	}
	save := func(expected int64, field string) storage.Snapshot {
		t.Helper()
		revision, err := source.ReviewOperatorDraftBody(ctx, site, actor, first.ContentID, expected, true, func(body json.RawMessage) json.RawMessage {
			proposal := importer.PreviewACFBody(body, selection(field))
			if proposal.Held != "" {
				t.Fatalf("source preparation held %s", proposal.Held)
			}
			return proposal.Body
		})
		check(err)
		return revision
	}
	public := save(first.Version, "intro")
	_, err = source.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: first.ContentID, ActorID: actor, ExpectedVersion: public.Version}, HostID: host, Revision: public.Revision, Path: "/en/acf-review-recovery", Visibility: "public"})
	check(err)
	status, err := source.ContentStatus(ctx, site, first.ContentID)
	check(err)
	draft := save(status.Version, "extra")
	renderer, err := rendering.Load("")
	check(err)
	render := func(body json.RawMessage) string {
		t.Helper()
		var html strings.Builder
		check(renderer.Render(&html, rendering.Page{Body: body}))
		return html.String()
	}
	headingMarkup := func(body json.RawMessage, text, start, inline string) string {
		t.Helper()
		for _, block := range content.PublicBlocks(body) {
			if block.Type == "heading" && block.Text == text {
				return start + ` id="` + block.ID + `">` + inline
			}
		}
		t.Fatalf("converted heading %q is missing", text)
		return ""
	}
	publicHeading := headingMarkup(public.Body, "H2O publishedrestoreacf", "<h4",
		`<a href="/restored?phase=published&amp;mode=full"><em>H</em><sub>2</sub>O</a> publishedrestoreacf</h4>`)
	draftHeading := headingMarkup(draft.Body, "x3 draftrestoreacf", "<h5",
		`<a href="/restored?phase=draft&amp;mode=full"><strong>x</strong><sup>3</sup></a> draftrestoreacf</h5>`)
	return func(restored *storage.Store) {
		t.Helper()
		current, err := restored.ContentStatus(ctx, site, first.ContentID)
		check(err)
		if current.PublishedRevision == nil || *current.PublishedRevision != public.Revision || current.DraftRevision != draft.Revision {
			t.Fatal("restored ACF review revision selections changed")
		}
		for _, test := range []struct {
			revision    int64
			field, held string
		}{
			{first.Revision, "intro", ""}, {public.Revision, "intro", "already_present"},
			{public.Revision, "extra", ""}, {draft.Revision, "extra", "already_present"},
		} {
			snap, err := restored.GetRevision(ctx, first.ContentID, kind, test.revision)
			check(err)
			proposal := importer.PreviewACFBody(snap.Body, selection(test.field))
			if proposal.Held != test.held || test.held == "" && len(proposal.Body) == 0 {
				t.Fatal("restored source or promoted blocks changed")
			}
		}
		for _, test := range []struct {
			revision          int64
			public, withDraft bool
		}{
			{first.Revision, false, false},
			{public.Revision, true, false},
			{draft.Revision, true, true},
		} {
			snap, err := restored.GetRevision(ctx, first.ContentID, kind, test.revision)
			check(err)
			html := render(snap.Body)
			if strings.Contains(html, publicHeading) != test.public || strings.Contains(html, draftHeading) != test.withDraft ||
				strings.Contains(html, "publishedrestoreacf") != test.public || strings.Contains(html, "draftrestoreacf") != test.withDraft ||
				strings.Contains(html, "privaterestoreacf") {
				t.Fatalf("restored revision %d changed formatted heading markup or visibility", test.revision)
			}
		}
		for _, word := range []string{"publishedrestoreacf", "draftrestoreacf", "privaterestoreacf"} {
			hits, err := restored.SearchPublished(ctx, storage.ArchiveQuery{SiteID: site, HostID: host, Locale: "en", Limit: 5}, word)
			check(err)
			if word == "publishedrestoreacf" {
				if len(hits) != 1 || hits[0].ContentID != first.ContentID {
					t.Fatal("restored public search lost the selected field")
				}
			} else if len(hits) != 0 {
				t.Fatal("private or draft-only ACF field entered restored public search")
			}
		}
	}
}
