package storage

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
)

func TestArticleSummariesContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site, otherSite, kind, otherKind, editor := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, def := range []TypeDefinition{
		{SiteID: site, TypeID: kind, Namespace: "summary", Key: "article", Label: "Article"},
		{SiteID: otherSite, TypeID: otherKind, Namespace: "summary", Key: "article", Label: "Article"},
	} {
		if err := store.ProvisionType(ctx, def); err != nil {
			t.Fatal(err)
		}
	}
	draft := func(site, kind uuid.UUID, locale, title string) Snapshot {
		t.Helper()
		item, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: editor,
			EditorID: editor, Locale: locale, Title: title, Body: []byte(`[]`)})
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	en := draft(site, kind, "en", "Old title")
	uk := draft(site, kind, "uk", "Українська назва")
	foreign := draft(otherSite, otherKind, "en", "Other site")
	trashed := draft(site, kind, "en", "Trash")
	if _, err := store.Trash(ctx, PublicationChange{SiteID: site, ContentID: trashed.ContentID, ActorID: editor, ExpectedVersion: trashed.Version}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: en.ContentID, TypeID: kind, EditorID: editor, ExpectedVersion: en.Version,
		Title: "Current title", Body: []byte(`[]`)}); err != nil {
		t.Fatal(err)
	}
	ids := []uuid.UUID{uk.ContentID, en.ContentID, foreign.ContentID, trashed.ContentID, uuid.New(), en.ContentID}
	wantEn := ArticleSummary{ContentID: en.ContentID, Title: "Current title", Locale: "en", TypeID: kind}
	wantUK := ArticleSummary{ContentID: uk.ContentID, Title: uk.Title, Locale: "uk", TypeID: kind}
	for _, tc := range []struct {
		name  string
		scope EditorialScope
		want  []ArticleSummary
	}{
		{"site-wide", EditorialScope{SiteID: site, Reach: EverythingReach()}, []ArticleSummary{wantEn, wantUK}},
		{"locale", EditorialScope{SiteID: site, Reach: LocaleReach("en")}, []ArticleSummary{wantEn}},
		{"item", EditorialScope{SiteID: site, Reach: EverythingReach(), ContentID: uk.ContentID}, []ArticleSummary{wantUK}},
		{"mismatched item and locale", EditorialScope{SiteID: site, ContentID: uk.ContentID, Reach: LocaleReach("en")}, []ArticleSummary{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := store.EditorialArticleSummaries(ctx, tc.scope, ids)
			if err != nil || got == nil || len(got) != len(tc.want) {
				t.Fatalf("unexpected summaries: %v, %v", got, err)
			}
			for _, item := range tc.want {
				if !slices.Contains(got, item) {
					t.Fatalf("missing authorized current draft summary: %v", item)
				}
			}
		})
	}
	t.Run("100 requested IDs", func(t *testing.T) {
		request := slices.Clone(ids)
		want := []ArticleSummary{wantEn, wantUK}
		for len(request) < MaxEditorialSummaryIDs {
			item := draft(site, kind, "en", "Bulk label")
			request = append(request, item.ContentID)
			want = append(want, ArticleSummary{ContentID: item.ContentID, Title: item.Title, Locale: "en", TypeID: kind})
		}
		slices.SortFunc(request, func(a, b uuid.UUID) int { return bytes.Compare(b[:], a[:]) })
		slices.SortFunc(want, func(a, b ArticleSummary) int { return bytes.Compare(a.ContentID[:], b.ContentID[:]) })
		scope := EditorialScope{SiteID: site, Reach: EverythingReach()}
		got, err := store.EditorialArticleSummaries(ctx, scope, request)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("bulk lookup returned %d labels in unexpected order, want %d: %v", len(got), len(want), err)
		}
		if _, err := store.EditorialArticleSummaries(ctx, scope, append(request, en.ContentID)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("lookup above the request limit returned %v", err)
		}
	})
}
