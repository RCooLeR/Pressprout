package storage

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

func TestBulkReplaceValidation(t *testing.T) {
	for _, tc := range []struct {
		name, find, replace string
	}{
		{"empty find", "", "new"},
		{"identical", "same", "same"},
		{"find too long", strings.Repeat("a", 501), "b"},
		{"replace too long", "a", strings.Repeat("b", 501)},
		{"invalid utf8 find", string([]byte{0xff}), "b"},
		{"invalid utf8 replace", "a", string([]byte{0xff})},
		{"control char find", "a\nb", "c"},
		{"control char replace", "a", "b\x00c"},
	} {
		if err := validateBulkReplaceTerms(tc.find, tc.replace); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: got %v, want ErrInvalid", tc.name, err)
		}
	}
	if err := validateBulkReplaceTerms("old", ""); err != nil {
		t.Fatalf("empty replace should be allowed for deletion: %v", err)
	}

	s := &Store{}
	if _, err := s.PreviewBulkReplace(t.Context(), BulkReplaceFilter{
		Scope: EditorialScope{SiteID: uuid.New(), Reach: Reach{all: true}},
		Find:  "old", Replace: "new", Limit: 201,
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("limit > 200: got %v, want ErrInvalid", err)
	}
	if _, err := s.PreviewBulkReplace(t.Context(), BulkReplaceFilter{
		Scope: EditorialScope{SiteID: uuid.Nil, Reach: Reach{all: true}},
		Find:  "old", Replace: "new",
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nil site: got %v, want ErrInvalid", err)
	}

	noopRead := func(context.Context, uuid.UUID) (EditorialDraftResult, error) {
		return EditorialDraftResult{}, nil
	}
	noopSave := func(context.Context, EditorialDraftChange) (EditorialDraftResult, error) {
		return EditorialDraftResult{}, nil
	}
	if _, err := applyBulkReplace(t.Context(), BulkReplaceApplyInput{Find: "old", Replace: "new"}, noopRead, noopSave); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty targets: got %v, want ErrInvalid", err)
	}
	dupID := uuid.New()
	if _, err := applyBulkReplace(t.Context(), BulkReplaceApplyInput{
		Find: "old", Replace: "new",
		Targets: []BulkReplaceTarget{{ContentID: dupID, ExpectedVersion: 1}, {ContentID: dupID, ExpectedVersion: 1}},
	}, noopRead, noopSave); !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate targets: got %v, want ErrInvalid", err)
	}
	tooMany := make([]BulkReplaceTarget, 201)
	for i := range tooMany {
		tooMany[i] = BulkReplaceTarget{ContentID: uuid.New(), ExpectedVersion: 1}
	}
	if _, err := applyBulkReplace(t.Context(), BulkReplaceApplyInput{Find: "old", Replace: "new", Targets: tooMany}, noopRead, noopSave); !errors.Is(err, ErrInvalid) {
		t.Fatalf(">200 targets: got %v, want ErrInvalid", err)
	}
}

func TestBulkReplaceDraftContentTitleBlocksAndFields(t *testing.T) {
	pID := uuid.New()
	h1ID := uuid.New()
	h2ID := uuid.New()
	rtID := uuid.New()
	imgID := uuid.New()
	imgVer := uuid.New()
	unknownID := uuid.New()

	rawBody := json.RawMessage(`{
		"format": "pressprout.blocks",
		"version": 1,
		"seo": {"title": "Acme SEO untouched"},
		"blocks": [
			{"id":"` + pID.String() + `","type":"core.paragraph","version":1,"attrs":{"text":"Welcome to Acme Corp and ACME Labs."}},
			{"id":"` + h1ID.String() + `","type":"core.heading","version":1,"attrs":{"level":2,"text":"About Acme"}},
			{"id":"` + h2ID.String() + `","type":"core.heading","version":2,"attrs":{"level":3,"document":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Acme Heading"}]}]}}},
			{"id":"` + rtID.String() + `","type":"core.rich-text","version":1,"attrs":{"document":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Visit "},{"type":"text","text":"Acme","marks":[{"type":"bold"},{"type":"link","attrs":{"href":"https://acme.example"}}]},{"type":"hardBreak"},{"type":"text","text":"today at acme."}]}]}}},
			{"id":"` + imgID.String() + `","type":"core.image","version":1,"attrs":{"version_id":"` + imgVer.String() + `","alt":"Acme logo","caption":"Acme photo"}},
			{"id":"` + unknownID.String() + `","type":"vendor.widget","version":1,"attrs":{"label":"Acme widget"}}
		]
	}`)

	if _, native, err := content.ParseBlocks(rawBody); !native || err != nil {
		t.Fatalf("fixture body invalid: native=%v err=%v", native, err)
	}

	activeFieldID := uuid.New()
	retiredFieldID := uuid.New()
	intFieldID := uuid.New()
	fields := []FieldDefinition{
		{ID: activeFieldID, Key: "summary", Kind: "text"},
		{ID: retiredFieldID, Key: "legacy_summary", Kind: "text", Retired: true},
		{ID: intFieldID, Key: "count", Kind: "integer"},
	}
	activeText := "Acme summary field"
	retiredText := "Acme retired field"
	intVal := int64(42)
	values := []FieldValue{
		{ID: uuid.New(), FieldID: activeFieldID, State: "scalar", Kind: "text", Text: &activeText},
		{ID: uuid.New(), FieldID: retiredFieldID, State: "scalar", Kind: "text", Text: &retiredText},
		{ID: uuid.New(), FieldID: intFieldID, State: "scalar", Kind: "integer", Integer: &intVal},
	}

	// Case-insensitive replacement across title, native text blocks, and active text fields.
	res := replaceDraftContent("Acme Guide", rawBody, values, fields, "acme", "Nova", false, bulkReplaceMaxSnippets)
	if res.title != "Nova Guide" {
		t.Fatalf("title = %q, want %q", res.title, "Nova Guide")
	}
	// Matches: title(1) + paragraph(2) + heading v1(1) + heading v2(1) + rich-text(2) + active field(1) = 8
	if res.count != 8 {
		t.Fatalf("count = %d, want 8", res.count)
	}
	if len(res.snippets) != bulkReplaceMaxSnippets {
		t.Fatalf("snippets len = %d, want %d: %v", len(res.snippets), bulkReplaceMaxSnippets, res.snippets)
	}
	for _, sn := range res.snippets {
		if !strings.Contains(sn, " → ") {
			t.Errorf("snippet missing arrow: %q", sn)
		}
	}

	blocks, native, err := content.ParseBlocks(res.body)
	if !native || err != nil {
		t.Fatalf("mutated body failed ParseBlocks: native=%v err=%v body=%s", native, err, res.body)
	}
	if blocks[0].Text != "Welcome to Nova Corp and Nova Labs." {
		t.Fatalf("paragraph text = %q", blocks[0].Text)
	}
	if blocks[1].Text != "About Nova" {
		t.Fatalf("heading v1 text = %q", blocks[1].Text)
	}
	if blocks[2].Text != "Nova Heading" {
		t.Fatalf("heading v2 text = %q", blocks[2].Text)
	}
	if blocks[3].Text != "Visit Nova\ntoday at Nova." {
		t.Fatalf("rich-text text = %q", blocks[3].Text)
	}
	// Link href and bold mark must stay intact.
	run := blocks[3].Paragraphs[0].Runs[1]
	if !run.Bold || run.Href != "https://acme.example" || run.Text != "Nova" {
		t.Fatalf("rich-text run marks altered: %+v", run)
	}
	// Image block, unknown block, and SEO must stay untouched.
	if blocks[4].Alt != "Acme logo" || !strings.Contains(string(res.body), `"Acme SEO untouched"`) || !strings.Contains(string(res.body), `"Acme widget"`) {
		t.Fatalf("non-text blocks or SEO were unexpectedly modified: %s", res.body)
	}
	// Active text field updated; retired text field and original slice untouched.
	if *res.values[0].Text != "Nova summary field" {
		t.Fatalf("active field = %q", *res.values[0].Text)
	}
	if *res.values[1].Text != "Acme retired field" {
		t.Fatalf("retired field should not be replaced: %q", *res.values[1].Text)
	}
	if activeText != "Acme summary field" {
		t.Fatal("original field value pointer was mutated in place")
	}

	// Case-sensitive replacement should only match exact casing ("Acme", not "ACME" or "acme").
	sensitive := replaceDraftContent("Acme Guide", rawBody, values, fields, "Acme", "Nova", true, bulkReplaceMaxSnippets)
	// Title(1) + paragraph(1) + heading v1(1) + heading v2(1) + rich-text(1) + active field(1) = 6
	if sensitive.count != 6 {
		t.Fatalf("case-sensitive count = %d, want 6", sensitive.count)
	}

	// Deleting a term that empties a rich-text run must still yield a valid native block document.
	deleted := replaceDraftContent("Title", rawBody, nil, nil, "Acme", "", true, 0)
	if _, native, err := content.ParseBlocks(deleted.body); !native || err != nil {
		t.Fatalf("body after empty-run deletion failed ParseBlocks: native=%v err=%v body=%s", native, err, deleted.body)
	}
}

func TestBulkReplaceUnicodeCaseInsensitive(t *testing.T) {
	got, n, snips := replaceLiteralString("Новини КИЇВ та Київ", "київ", "Львів", false, 3)
	if n != 2 || got != "Новини Львів та Львів" || len(snips) != 2 {
		t.Fatalf("unicode replace: got=%q n=%d snips=%v", got, n, snips)
	}
}

func TestApplyBulkReplaceWorkflowAndSafety(t *testing.T) {
	updatedID := uuid.New()
	unchangedID := uuid.New()
	conflictID := uuid.New()
	raceConflictID := uuid.New()
	readOnlyID := uuid.New()
	missingID := uuid.New()

	pID := uuid.New()
	bodyWithMatch := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"` + pID.String() + `","type":"core.paragraph","version":1,"attrs":{"text":"Old brand text"}}]}`)
	bodyNoMatch := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"` + pID.String() + `","type":"core.paragraph","version":1,"attrs":{"text":"Other text"}}]}`)

	drafts := map[uuid.UUID]EditorialDraftResult{
		updatedID: {
			CanEdit: true,
			Status:  ContentStatus{ContentID: updatedID, Version: 3, DraftRevision: 3},
			Snapshot: Snapshot{
				ContentID: updatedID,
				Title:     "Old brand page",
				Slug:      "old-brand-page",
				Body:      bodyWithMatch,
			},
		},
		unchangedID: {
			CanEdit: true,
			Status:  ContentStatus{ContentID: unchangedID, Version: 2, DraftRevision: 2},
			Snapshot: Snapshot{
				ContentID: unchangedID,
				Title:     "Unrelated",
				Slug:      "unrelated",
				Body:      bodyNoMatch,
			},
		},
		conflictID: {
			CanEdit: true,
			Status:  ContentStatus{ContentID: conflictID, Version: 5, DraftRevision: 5},
			Snapshot: Snapshot{
				ContentID: conflictID,
				Title:     "Old brand stale",
				Body:      bodyWithMatch,
			},
		},
		raceConflictID: {
			CanEdit: true,
			Status:  ContentStatus{ContentID: raceConflictID, Version: 4, DraftRevision: 4},
			Snapshot: Snapshot{
				ContentID: raceConflictID,
				Title:     "Old brand race",
				Body:      bodyWithMatch,
			},
		},
		readOnlyID: {
			CanEdit: false,
			Status:  ContentStatus{ContentID: readOnlyID, Version: 1, DraftRevision: 1},
			Snapshot: Snapshot{
				ContentID: readOnlyID,
				Title:     "Old brand locked",
				Body:      bodyWithMatch,
			},
		},
	}

	var savedChanges []EditorialDraftChange
	readDraft := func(_ context.Context, id uuid.UUID) (EditorialDraftResult, error) {
		d, ok := drafts[id]
		if !ok {
			return EditorialDraftResult{}, ErrNotFound
		}
		return d, nil
	}
	saveDraft := func(_ context.Context, ch EditorialDraftChange) (EditorialDraftResult, error) {
		savedChanges = append(savedChanges, ch)
		if ch.ContentID == raceConflictID {
			return EditorialDraftResult{}, ErrConflict
		}
		d := drafts[ch.ContentID]
		d.Status.Version++
		d.Status.DraftRevision++
		return d, nil
	}

	res, err := applyBulkReplace(t.Context(), BulkReplaceApplyInput{
		Find:    "Old brand",
		Replace: "New brand",
		Targets: []BulkReplaceTarget{
			{ContentID: updatedID, ExpectedVersion: 3},
			{ContentID: unchangedID, ExpectedVersion: 2},
			{ContentID: conflictID, ExpectedVersion: 4},
			{ContentID: raceConflictID, ExpectedVersion: 4},
			{ContentID: readOnlyID, ExpectedVersion: 1},
			{ContentID: missingID, ExpectedVersion: 1},
		},
	}, readDraft, saveDraft)
	if err != nil {
		t.Fatalf("applyBulkReplace error: %v", err)
	}
	if res.Updated != 1 || res.Unchanged != 1 || res.Failed != 4 || len(res.Items) != 6 {
		t.Fatalf("unexpected totals: %+v", res)
	}

	byID := make(map[uuid.UUID]BulkReplaceApplyItem, len(res.Items))
	for _, item := range res.Items {
		byID[item.ContentID] = item
	}
	if it := byID[updatedID]; it.Status != "updated" || it.NewVersion != 4 || it.Replacements != 2 {
		t.Fatalf("updated item = %+v", it)
	}
	if it := byID[unchangedID]; it.Status != "unchanged" || it.NewVersion != 2 || it.Replacements != 0 {
		t.Fatalf("unchanged item = %+v", it)
	}
	if it := byID[conflictID]; it.Status != "conflict" {
		t.Fatalf("stale version item = %+v", it)
	}
	if it := byID[raceConflictID]; it.Status != "conflict" {
		t.Fatalf("save conflict item = %+v", it)
	}
	if it := byID[readOnlyID]; it.Status != "forbidden" {
		t.Fatalf("read-only item = %+v", it)
	}
	if it := byID[missingID]; it.Status != "error" {
		t.Fatalf("missing item = %+v", it)
	}

	// Only updatedID and raceConflictID should have attempted a draft save (never unchanged, forbidden, stale, or missing).
	if len(savedChanges) != 2 {
		t.Fatalf("expected 2 saveDraft calls, got %d", len(savedChanges))
	}
	ch := savedChanges[0]
	if ch.ContentID != updatedID || ch.ExpectedVersion != 3 || ch.Title != "New brand page" || ch.Slug != "old-brand-page" {
		t.Fatalf("unexpected saved draft change: %+v", ch)
	}
	if ch.LayoutKey != nil || ch.TermIDs != nil || ch.FeaturedImageVersionID != nil || ch.ModuleOverrides != nil {
		t.Fatal("bulk replace must preserve layout, terms, featured image, and module overrides")
	}

	// Revoked credentials must abort immediately.
	_, err = applyBulkReplace(t.Context(), BulkReplaceApplyInput{
		Find: "Old", Replace: "New",
		Targets: []BulkReplaceTarget{{ContentID: updatedID, ExpectedVersion: 3}},
	}, func(context.Context, uuid.UUID) (EditorialDraftResult, error) {
		return EditorialDraftResult{}, ErrEditorialCredentials
	}, saveDraft)
	if !errors.Is(err, ErrEditorialCredentials) {
		t.Fatalf("expected ErrEditorialCredentials, got %v", err)
	}
}

func TestBulkReplaceCandidatesSQLPortability(t *testing.T) {
	siteID := uuid.New()
	gardenID := uuid.New()
	typeID := uuid.New()
	scope := EditorialScope{
		SiteID:   siteID,
		GardenID: gardenID,
		TypeID:   typeID,
		Locale:   "uk",
		Reach:    Reach{all: true},
	}
	reach := scope.effectiveReach()

	for _, engine := range []Engine{PostgreSQL, MySQL, MariaDB} {
		s := &Store{engine: engine}
		words, err := querySearchTerms("Pressprout CMS")
		if err != nil || len(words) != 2 {
			t.Fatalf("querySearchTerms: %v, %v", words, err)
		}
		q, args := s.bulkReplaceCandidatesSQL(scope, reach, words, 1001)
		if !strings.Contains(q, "content_search_terms seed") || !strings.Contains(q, "i.trashed=FALSE") ||
			!strings.Contains(q, "i.garden_id=?") || !strings.Contains(q, "i.type_id=?") || !strings.Contains(q, "i.locale=?") {
			t.Fatalf("%s prefilter SQL missing expected clauses: %s", engine, q)
		}
		if len(args) == 0 {
			t.Fatalf("%s prefilter SQL missing args", engine)
		}

		// Punctuation-only fallback uses bounded scan without content_search_terms.
		fbQ, fbArgs := s.bulkReplaceCandidatesSQL(scope, reach, nil, 1001)
		if strings.Contains(fbQ, "content_search_terms") || !strings.Contains(fbQ, "i.trashed=FALSE") || !strings.Contains(fbQ, "LIMIT ?") {
			t.Fatalf("%s fallback SQL unexpected: %s", engine, fbQ)
		}
		if len(fbArgs) == 0 {
			t.Fatalf("%s fallback SQL missing args", engine)
		}
	}
}
