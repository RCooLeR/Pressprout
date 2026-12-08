package storage

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/password"
)

func TestPublicTermContentFilterContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, typ := uuid.New(), uuid.New(), uuid.New()
	actor, err := s.CreateSiteUser(ctx, site, "term-filter-owner", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	settings := defaultReadingSettings()
	settings.Locales = append(settings.Locales, HomepageLocale{Locale: "uk"})
	_, err = s.SetReadingSettings(ctx, site, host, 0, settings)
	must(err)
	release, position := uuid.New(), uuid.New()
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "site", Key: "docs", Label: "Docs", Fields: []FieldDefinition{{ID: release, Key: "release", Kind: "text", Public: true, Filterable: true}, {ID: position, Key: "position", Kind: "integer", Public: true, Filterable: true}}}))
	reg := func(label, locale string, id uuid.UUID) TaxonomyTerm {
		t.Helper()
		term, e := s.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: site, TermID: id, Kind: "category", Locale: locale, Label: label, Slug: label})
		must(e)
		return term
	}
	term := reg("Topic", "en", uuid.Nil)
	_ = reg("Tema", "uk", term.ID)
	other := reg("Other", "en", uuid.Nil)
	empty := reg("Empty", "en", uuid.Nil)
	makeItem := func(term uuid.UUID, locale, visibility string, h uuid.UUID, n int64, body string) Snapshot {
		t.Helper()
		value := "v1"
		v := []FieldValue{{ID: uuid.New(), FieldID: release, Kind: "text", State: "scalar", Text: &value}, {ID: uuid.New(), FieldID: position, Kind: "integer", State: "scalar", Integer: &n, Ordinal: 1}}
		item, e := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: locale, Title: "Fixture", Body: []byte(body), Values: v, TermIDs: []uuid.UUID{term}})
		must(e)
		if visibility != "draft" {
			path := "/" + item.ContentID.String()
			if locale == "uk" {
				path = "/uk/" + item.ContentID.String()
			}
			_, e = s.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: item.ContentID, ActorID: actor, ExpectedVersion: 1}, HostID: h, Revision: 1, Path: path, Visibility: visibility})
			must(e)
		}
		return item
	}
	first := makeItem(term.ID, "en", "public", host, 1, `{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"noindex":true}}`)
	second := makeItem(term.ID, "en", "public", host, 2, `[]`)
	_ = makeItem(other.ID, "en", "public", host, 0, `[]`)
	_ = makeItem(term.ID, "en", "draft", host, 0, `[]`)
	protected := makeItem(term.ID, "en", "private", host, 0, `[]`)
	verifier, err := password.NewVerifier("fixture private article")
	must(err)
	must(s.SetArticlePassword(ctx, PublicationChange{SiteID: site, ContentID: protected.ContentID, ActorID: actor, ExpectedVersion: 2}, verifier))
	_ = makeItem(term.ID, "en", "public", uuid.New(), 0, `[]`)
	_ = makeItem(term.ID, "uk", "public", host, 0, `[]`)
	q := PublicContentQuery{SiteID: site, HostID: host, Locale: "en", TermID: term.ID, Limit: 1}
	page, err := s.ListPublicContent(ctx, q)
	must(err)
	if len(page) != 1 {
		t.Fatal("missing first matching item")
	}
	q.After = &ArchiveCursor{ContentID: page[0].ContentID, PublishedAt: page[0].PublishedAt}
	next, err := s.ListPublicContent(ctx, q)
	must(err)
	if len(next) != 1 || next[0].ContentID == page[0].ContentID {
		t.Fatal("ordinary continuation skipped matching term")
	}
	q.After = nil
	q.Limit = 10
	q.TermID = empty.ID
	none, err := s.ListPublicContent(ctx, q)
	must(err)
	if len(none) != 0 {
		t.Fatal("empty term leaked content")
	}
	q.TermID = uuid.New()
	none, err = s.ListPublicContent(ctx, q)
	must(err)
	if len(none) != 0 {
		t.Fatal("unknown term leaked content")
	}
	q.TermID = term.ID
	q.Namespace = "site"
	q.TypeKey = "docs"
	q.Limit = 1
	fq := PublicFieldQuery{Base: q, Filters: []PublicFieldFilter{{Key: "release", Value: "v1"}}, Sort: "position"}
	fields, err := s.ListPublicFieldContent(ctx, fq)
	must(err)
	if len(fields.Items) != 1 || fields.Items[0].ContentID != first.ContentID {
		t.Fatal("term/field/order intersection failed")
	}
	last := fields.Items[0]
	fq.After = &PublicFieldCursor{ID: last.ContentID, PublishedAt: last.PublishedAt, SortValue: last.SortValue, Policy: fields.Policy}
	tail, err := s.ListPublicFieldContent(ctx, fq)
	must(err)
	if len(tail.Items) != 1 || tail.Items[0].ContentID != second.ContentID {
		t.Fatal("field continuation skipped matching term")
	}
	_, err = s.SaveDraft(ctx, SaveDraftInput{ContentID: first.ContentID, TypeID: typ, EditorID: actor, ExpectedVersion: 2, Title: "Draft change", Body: []byte(`[]`), TermIDs: []uuid.UUID{other.ID}})
	must(err)
	q.Limit = 10
	q.Namespace = ""
	q.TypeKey = ""
	rows, err := s.ListPublicContent(ctx, q)
	must(err)
	if len(rows) != 2 {
		t.Fatal("draft term edit changed public membership")
	}
	must(s.Unpublish(ctx, PublicationChange{SiteID: site, ContentID: first.ContentID, ActorID: actor, ExpectedVersion: 3}))
	rows, err = s.ListPublicContent(ctx, q)
	must(err)
	if len(rows) != 1 || rows[0].ContentID != second.ContentID {
		t.Fatal("withdrawn article retained")
	}
	_, err = s.DeleteTaxonomyLocalization(ctx, site, actor, term.ID, "en")
	must(err)
	rows, err = s.ListPublicContent(ctx, q)
	must(err)
	if len(rows) != 0 {
		t.Fatal("deleted localization retained membership")
	}
	q.Locale = "fr"
	_, err = s.ListPublicContent(ctx, q)
	if !errors.Is(err, ErrNotFound) {
		t.Fatal("unconfigured locale accepted", err)
	}
}
