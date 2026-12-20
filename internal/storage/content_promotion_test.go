package storage

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

func TestPackageExportBudget(t *testing.T) {
	entry := ContentPackageEntry{ContentPackageSelection: ContentPackageSelection{ContentID: uuid.New(), Revision: 2, BaseRevision: 1},
		Document: ContentPromotionDocument{Title: "<article>", Body: json.RawMessage("[]")},
		Base:     &ContentPromotionDocument{Title: "a & b", Body: json.RawMessage("{}")}}
	full, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	base := entry.Base
	entry.Base = nil
	exact := packageExportBudget(len(full))
	if exact.chargeEntry(entry) != nil || exact.charge(base) != nil || exact != 0 {
		t.Fatalf("incremental charge differs from JSON by %d bytes", exact)
	}
	tight := packageExportBudget(len(full) - 1)
	if tight.chargeEntry(entry) != nil || !errors.Is(tight.charge(base), ErrInvalid) {
		t.Fatal("oversized base accepted")
	}
	if !errors.Is(tight.chargeEntry(entry), ErrInvalid) {
		t.Fatal("did not stop before fetching another base")
	}
}

func TestPromotionChoiceBudget(t *testing.T) {
	id := uuid.New()
	choices := map[string]string{"title": "source", "slug": "local", "term_ids": "source", "featured_image_version_id": "local", "body.order": "source", "body.meta": "local"}
	for range MaxSchemaFields {
		choices["field."+uuid.NewString()] = "source"
	}
	for range 3 * content.MaxBlocks {
		choices["body.blocks."+uuid.NewString()] = "source"
	}
	in := ContentPromotionInput{SiteID: uuid.New(), ActorID: uuid.New(),
		Package: ContentPackage{Format: contentPackageFormat, Version: 2, SourceSiteID: uuid.New(),
			Entries: []ContentPackageEntry{{ContentPackageSelection: ContentPackageSelection{ContentID: id, Revision: 1}, Namespace: "test", TypeKey: "post", Locale: "en", SchemaDigest: strings.Repeat("0", 64), Document: ContentPromotionDocument{Body: json.RawMessage("[]"), Assignments: &ContentPromotionAssignments{}}}}},
		Targets: []ContentPromotionTarget{{SourceContentID: id, TypeID: uuid.New(), Locale: "en", Choices: choices}}}
	if err := validateContentPromotion(in); err != nil {
		t.Fatal(err)
	}
	choices["extra"] = "local"
	if !errors.Is(validateContentPromotion(in), ErrInvalid) {
		t.Fatal("oversized resolution accepted")
	}
}

func TestPromotionRootOrdinals(t *testing.T) {
	a, b, nested := uuid.New(), uuid.New(), uuid.New()
	fields := []FieldDefinition{
		{ID: a, Key: "a", Kind: "container", Layout: "row"},
		{ID: nested, ParentID: a, Key: "nested", Kind: "text"},
		{ID: b, Key: "b", Kind: "text"},
	}
	row := func(index int64) FieldValue {
		return FieldValue{ID: uuid.New(), FieldID: a, Kind: "container", State: "container", Layout: new("row"), RowID: new(uuid.New()), Ordinal: index}
	}
	first, second, third := row(1), row(0), row(2)
	child := FieldValue{ID: uuid.New(), FieldID: nested, ParentID: &first.ID, Kind: "text", State: "scalar", Text: new("child"), Ordinal: 17}
	left := ContentPromotionDocument{Values: []FieldValue{first, child, second, third}}
	right := ContentPromotionDocument{Values: []FieldValue{{ID: uuid.New(), FieldID: b, Kind: "text", State: "scalar", Text: new("other")}}}
	for _, pair := range [][2]ContentPromotionDocument{{left, right}, {right, left}} {
		var merge contentPromotionMerge
		doc, err := merge.documents(ContentPromotionDocument{}, pair[0], pair[1], fields)
		if err != nil || len(merge.conflicts) != 0 || len(doc.Values) != 5 {
			t.Fatalf("merge failed: %v %v", err, merge.conflicts)
		}
		if _, err := validateValues(fields, doc.Values); err != nil {
			t.Fatal(err)
		}
		if doc.Values[0].Ordinal <= doc.Values[2].Ordinal || !reflect.DeepEqual(doc.Values[1], child) {
			t.Fatal("merge changed repeat order or nested data")
		}
		var replay contentPromotionMerge
		again, err := replay.documents(pair[0], pair[0], doc, fields)
		if err != nil || len(replay.conflicts) != 0 || !reflect.DeepEqual(again, doc) || !slices.Equal(merge.overrides, replay.overrides) {
			t.Fatal("replay changed the merged draft or invented an override")
		}
	}
	source, local := left, left
	source.Values, local.Values = slices.Clone(left.Values), slices.Clone(left.Values)
	source.Values[0].Ordinal, source.Values[2].Ordinal = 0, 1
	local.Values[0].Ordinal, local.Values[3].Ordinal = 2, 1
	var merge contentPromotionMerge
	if _, err := merge.documents(left, source, local, fields); err != nil || !slices.Contains(merge.conflicts, "concurrent_change:field."+a.String()) {
		t.Fatal("conflicting repeat reorders should require a choice")
	}
}

func TestPromotionSnapshotBudget(t *testing.T) {
	local := Snapshot{LayoutKey: "article", ModuleOverrides: map[string]int64{"test": 1}}
	doc := ContentPromotionDocument{Title: "title", Slug: "slug", Body: json.RawMessage("[]")}
	raw, err := json.Marshal(local.ModuleOverrides)
	if err != nil {
		t.Fatal(err)
	}
	room := MaxSnapshotBytes - len(raw) - len(local.LayoutKey) - len(doc.Body) - len(doc.Title) - len(doc.Slug)
	values := []FieldValue{{Text: new(strings.Repeat("x", room))}}
	var item ContentPromotionItem
	item.checkPromotionPayload(doc, values, local)
	if len(item.Conflicts) != 0 {
		t.Fatalf("exact fit rejected: %v", item.Conflicts)
	}
	doc.Title += "!"
	item.checkPromotionPayload(doc, values, local)
	if !slices.Equal(item.Conflicts, []string{"snapshot_payload_limit"}) {
		t.Fatalf("one extra byte missed: %v", item.Conflicts)
	}
}

func TestDraftPromotionConflictExcerpts(t *testing.T) {
	var merge contentPromotionMerge
	merge.choose("body", rawPromotionValue("old"), rawPromotionValue("source"), rawPromotionValue("local"))
	merge.choose("title", rawPromotionValue("old"), rawPromotionValue("new"), rawPromotionValue("old"))
	if merge.changes[0].LocalExcerpt != "local" || merge.changes[0].IncomingExcerpt != "source" ||
		merge.changes[1].IncomingExcerpt != "" {
		t.Fatalf("unexpected excerpts: %+v", merge.changes)
	}
}

func TestSignedPromotionExcerpts(t *testing.T) {
	merge := contentPromotionMerge{includeExcerpts: true}
	text := strings.Repeat("\u0430", 400)
	merge.choose("title", rawPromotionValue("original"), rawPromotionValue(text+"more"), rawPromotionValue("Local"))
	change := merge.changes[0]
	if change.IncomingExcerpt != text+"\u2026" || change.LocalExcerpt != "Local" || change.Resolution != "conflict" {
		t.Fatalf("unexpected conflict: %+v", change)
	}
	merge.choose("title", rawPromotionValue("Old"), rawPromotionValue("New"), rawPromotionValue("Old"))
	if change := merge.changes[1]; change.IncomingExcerpt != "New" || change.LocalExcerpt != "Old" || change.Resolution != "source" {
		t.Fatalf("missing automatic change: %+v", change)
	}
	common := strings.Repeat("я", 450)
	merge.choose("body", rawPromotionValue("base"), rawPromotionValue(common+"Monday"), rawPromotionValue(common+"Friday"))
	if change := merge.changes[2]; !strings.Contains(change.IncomingExcerpt, "Monday") || !strings.Contains(change.LocalExcerpt, "Friday") {
		t.Fatalf("missing difference: %+v", change)
	}
}

func TestPromotionBodyBlockLimit(t *testing.T) {
	body := rawPromotionValue(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": make([]struct{}, 1001)})
	if _, err := prepareCanonicalRevisionBody(body, nil); !errors.Is(err, ErrInvalid) || !errors.Is(err, content.ErrBlockLimit) {
		t.Fatalf("expected invalid body with block limit cause, got %v", err)
	}
}

func TestContentPromotionContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v, want %v", err, expected)
		}
	}
	field := uuid.New()
	fields := []FieldDefinition{{ID: field, Key: "summary", Kind: "text"}}
	site := func() (uuid.UUID, uuid.UUID, uuid.UUID) {
		t.Helper()
		site, kind := uuid.New(), uuid.New()
		actor, err := store.CreateSiteUser(ctx, site, "promotion-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
		must(err)
		must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "contract", Key: "product", Label: "Product", Fields: fields}))
		return site, kind, actor
	}
	sourceSite, sourceType, sourceActor := site()
	targetSite, targetType, targetActor := site()
	intro, legal, occurrence := uuid.New(), uuid.New(), uuid.New()
	block := func(id uuid.UUID, text string) map[string]any {
		return map[string]any{"id": id, "type": "core.paragraph", "version": 1, "attrs": map[string]string{"text": text}}
	}
	body := func(lead, terms string) json.RawMessage {
		return rawPromotionValue(map[string]any{"format": "pressprout.blocks", "version": 1,
			"blocks": []map[string]any{block(intro, lead), block(legal, terms)}})
	}
	values := func(text string) []FieldValue {
		return []FieldValue{{ID: occurrence, FieldID: field, Kind: "text", State: "scalar", Text: &text}}
	}
	newDraft := func(title string, document json.RawMessage) Snapshot {
		t.Helper()
		draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: sourceSite, TypeID: sourceType, EditorID: sourceActor,
			OwnerID: sourceActor, Locale: "en", Title: title, Body: document, Values: values("Shared summary")})
		must(err)
		return draft
	}
	source := newDraft("Shared product", body("Shared introduction", "Legal v1"))
	export := func(snapshots ...Snapshot) ContentPackage {
		t.Helper()
		selections := make([]ContentPackageSelection, len(snapshots))
		for i, snapshot := range snapshots {
			selections[i] = ContentPackageSelection{ContentID: snapshot.ContentID, Revision: snapshot.Revision}
		}
		artifact, err := store.ExportContentPackage(ctx, sourceSite, sourceActor, selections)
		must(err)
		return artifact
	}
	in := ContentPromotionInput{SiteID: targetSite, ActorID: targetActor, HostID: contractHost, Package: export(source),
		Targets: []ContentPromotionTarget{{SourceContentID: source.ContentID, TypeID: targetType, Locale: "en", Path: "/en/product"}}}
	preview := func(in ContentPromotionInput) ContentPromotionPlan {
		t.Helper()
		p, err := store.PlanContentPromotion(ctx, in)
		must(err)
		return p
	}
	apply := func(in ContentPromotionInput, request uuid.UUID, plan ContentPromotionPlan) ContentPromotionReceipt {
		t.Helper()
		receipt, err := store.ApplyContentPromotion(ctx, in, request, plan.Fingerprint)
		must(err)
		return receipt
	}
	createdPlan := preview(in)
	if createdPlan.Entries[0].Action != "create" || len(createdPlan.Entries[0].Conflicts) != 0 {
		t.Fatalf("wrong create plan: %+v", createdPlan)
	}
	created := apply(in, uuid.New(), createdPlan).Entries[0]
	publish := PublishInput{PublicationChange: PublicationChange{SiteID: targetSite, ActorID: targetActor, ContentID: created.ContentID,
		ExpectedVersion: created.Version}, HostID: contractHost, Revision: created.Revision, Path: in.Targets[0].Path, Visibility: "public"}
	_, err := store.Publish(ctx, publish)
	must(err)
	save := func(site, kind, editor, id uuid.UUID, title string, document json.RawMessage, fields []FieldValue) Snapshot {
		t.Helper()
		status, err := store.ContentStatus(ctx, site, id)
		must(err)
		snap, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: id, TypeID: kind, EditorID: editor, ExpectedVersion: status.Version,
			Title: title, Body: document, Values: fields})
		must(err)
		return snap
	}
	t.Run("merged block limit", func(t *testing.T) {
		blocks := make([]map[string]any, 999)
		for i := range blocks {
			blocks[i] = block(uuid.New(), "Base")
		}
		document := func(extra ...map[string]any) json.RawMessage {
			return rawPromotionValue(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": append(blocks, extra...)})
		}
		base := newDraft("Large", document())
		batch := ContentPromotionInput{SiteID: targetSite, ActorID: targetActor, HostID: contractHost, Package: export(base),
			Targets: []ContentPromotionTarget{{SourceContentID: base.ContentID, TypeID: targetType, Locale: "en"}}}
		dest := apply(batch, uuid.New(), preview(batch)).Entries[0]
		addition := uuid.New()
		next := save(sourceSite, sourceType, sourceActor, base.ContentID, "Updated", document(block(addition, "Source")), base.Values)
		save(targetSite, targetType, targetActor, dest.ContentID, base.Title, document(block(uuid.New(), "Local")), base.Values)
		batch.Package = export(next)
		choices := map[string]string{"body.order": "source"}
		batch.Targets[0].Choices = choices
		if conflicts := preview(batch).Entries[0].Conflicts; !slices.Equal(conflicts, []string{"merged_block_limit"}) {
			t.Fatalf("unexpected conflicts: %v", conflicts)
		}
		choices["body.blocks."+addition.String()] = "local"
		plan := preview(batch)
		if item := plan.Entries[0]; len(item.Conflicts) != 0 || item.Action != "update" {
			t.Fatalf("expected a savable update: %+v", item)
		}
		saved := apply(batch, uuid.New(), plan).Entries[0]
		result, err := store.GetRevision(ctx, dest.ContentID, targetType, saved.Revision)
		must(err)
		if view, ok := splitPromotionBlocks(result.Body); !ok || len(view.blocks) != 1000 || view.blocks[addition.String()] != nil || result.Title != "Updated" {
			t.Fatal("expected updated title and 1,000 local blocks")
		}
	})
	incoming := save(sourceSite, sourceType, sourceActor, source.ContentID, source.Title, body("Shared introduction", "Legal v2"), values("Shared summary"))
	local := save(targetSite, targetType, targetActor, created.ContentID, source.Title, body("Local introduction", "Legal v1"), values("Local summary"))
	in.Package = export(incoming)
	plan := preview(in)
	if p := plan.Entries[0]; p.BaseRevision != 1 || p.Action != "update" || len(p.Conflicts) != 0 ||
		!slices.ContainsFunc(p.Changes, func(c ContentPromotionChange) bool {
			return c.Path == "body.blocks."+legal.String() && c.SourceChanged && c.Resolution == "source"
		}) ||
		!slices.ContainsFunc(p.Changes, func(c ContentPromotionChange) bool {
			return c.Path == "body.blocks."+intro.String() && c.LocalChanged && c.Resolution == "local"
		}) {
		t.Fatalf("three-way plan missed the disjoint edits: %+v", p)
	}
	local = save(targetSite, targetType, targetActor, created.ContentID, "Locally retitled", local.Body, local.Values)
	request := uuid.New()
	_, err = store.ApplyContentPromotion(ctx, in, request, plan.Fingerprint)
	want(err, ErrPromotionPrecondition)
	plan = preview(in)
	merged := apply(in, request, plan)
	if !reflect.DeepEqual(merged, apply(in, request, plan)) {
		t.Fatal("idempotent retry changed the committed receipt")
	}
	final, err := store.GetRevision(ctx, created.ContentID, targetType, merged.Entries[0].Revision)
	must(err)
	if final.Title != local.Title || !strings.Contains(string(final.Body), "Local introduction") ||
		!strings.Contains(string(final.Body), "Legal v2") || final.Values[0].Text == nil || *final.Values[0].Text != "Local summary" {
		t.Fatal("promotion did not preserve receiver overrides and apply the shared legal change")
	}
	live, _, err := store.ResolvePublic(ctx, targetSite, contractHost, in.Targets[0].Path)
	must(err)
	if live.Revision != created.Revision {
		t.Fatal("promoting a draft changed the live edition")
	}
	changed := in
	changed.Targets = slices.Clone(in.Targets)
	changed.Targets[0].Locale = "uk"
	_, err = store.ApplyContentPromotion(ctx, changed, request, plan.Fingerprint)
	want(err, ErrConflict)

	incoming = save(sourceSite, sourceType, sourceActor, source.ContentID, source.Title, body("Shared introduction", "Legal v3"), values("Shared summary"))
	local = save(targetSite, targetType, targetActor, created.ContentID, final.Title, body("Local introduction", "Locally negotiated legal"), final.Values)
	other := newDraft("Second package item", []byte("[]"))
	in.Package = export(incoming, other)
	in.Targets = append(in.Targets, ContentPromotionTarget{SourceContentID: other.ContentID, TypeID: targetType, Locale: "en"})
	plan = preview(in)
	if !slices.ContainsFunc(plan.Entries, func(p ContentPromotionItem) bool {
		return slices.Contains(p.Conflicts, "concurrent_change:body.blocks."+legal.String())
	}) {
		t.Fatalf("overlapping block edits lacked a conflict: %+v", plan)
	}
	_, err = store.ApplyContentPromotion(ctx, in, uuid.New(), plan.Fingerprint)
	want(err, ErrPromotionConflict)
	for _, item := range plan.Entries {
		if item.SourceContentID == other.ContentID {
			_, err = store.ContentStatus(ctx, targetSite, item.ContentID)
			want(err, ErrNotFound)
		}
	}
	in.Targets[0].Choices = map[string]string{"body.blocks." + legal.String(): "local"}
	plan = preview(in)
	receipt := apply(in, uuid.New(), plan)
	if len(receipt.Entries) != 2 {
		t.Fatalf("reviewed group did not apply together: %+v", receipt)
	}
	status, err := store.ContentStatus(ctx, targetSite, created.ContentID)
	must(err)
	if status.DraftRevision != local.Revision {
		t.Fatal("keeping all local changes created an unnecessary revision")
	}
	link, err := store.ContentPromotionLink(ctx, targetSite, targetActor, created.ContentID)
	must(err)
	if link.SourceRevision != incoming.Revision || !slices.Contains(link.LocalOverridePaths, "body.blocks."+legal.String()) {
		t.Fatalf("accepted baseline lost local override provenance: %+v", link)
	}
	fourth := save(sourceSite, sourceType, sourceActor, source.ContentID, source.Title, body("Shared introduction", "Legal v4"), values("Shared summary"))
	in.Package, in.Targets = export(fourth), in.Targets[:1]
	in.Targets[0].Choices = nil
	plan = preview(in)
	if item := plan.Entries[0]; len(item.Conflicts) != 0 || item.Action != "unchanged" ||
		!slices.Contains(item.LocalOverridePaths, "body.blocks."+legal.String()) {
		t.Fatalf("next package did not remember the reviewed local override: %+v", item)
	}
	apply(in, uuid.New(), plan)
	detach := ContentPromotionDetach{SiteID: targetSite, ActorID: targetActor, ContentID: created.ContentID,
		ExpectedVersion: status.Version, ExpectedSourceRevision: incoming.Revision}
	_, err = store.DetachContentPromotion(ctx, detach)
	want(err, ErrPromotionPrecondition)
	detach.ExpectedSourceRevision = fourth.Revision
	detached, err := store.DetachContentPromotion(ctx, detach)
	must(err)
	if !detached.Detached || !slices.Contains(preview(in).Entries[0].Conflicts, "destination_link_detached") {
		t.Fatal("detached edition remained eligible for source updates")
	}
	live, _, err = store.ResolvePublic(ctx, targetSite, contractHost, in.Targets[0].Path)
	must(err)
	if live.Revision != created.Revision {
		t.Fatal("detaching the source changed the live edition")
	}
	conflictingDependency := newDraft("Unknown source component", rawPromotionValue(map[string]any{
		"format": "pressprout.blocks", "version": 1, "blocks": []map[string]any{{
			"id": uuid.New(), "type": "source.widget", "version": 1, "attrs": map[string]string{},
		}},
	}))
	in.Package = export(conflictingDependency)
	in.Targets = []ContentPromotionTarget{{SourceContentID: conflictingDependency.ContentID, TypeID: targetType, Locale: "en", Path: "/en/product"}}
	conflicts := preview(in).Entries[0].Conflicts
	if !slices.Contains(conflicts, "destination_dependency:block:source.widget") || !slices.Contains(conflicts, "destination_route_claimed") {
		t.Fatalf("preview did not identify missing dependencies and route ownership: %+v", conflicts)
	}
	_, err = store.ExportContentPackage(ctx, targetSite, sourceActor, []ContentPackageSelection{{ContentID: created.ContentID, Revision: 1}})
	want(err, ErrPromotionForbidden)
}
