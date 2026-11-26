package storage

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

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

func TestContentPromotionFieldRolesContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	forbidden := func(err error) {
		t.Helper()
		if !errors.Is(err, ErrPromotionForbidden) {
			t.Fatalf("got %v, want promotion forbidden", err)
		}
	}
	private, readonly := uuid.New(), uuid.New()
	fields := []FieldDefinition{
		{ID: private, Key: "private", Kind: "text", EditRoles: `["translator"]`, HideWhenRestricted: true},
		{ID: readonly, Key: "readonly", Kind: "text", EditRoles: `["translator"]`},
	}
	type fixture struct {
		site, typ, admin, editor uuid.UUID
	}
	provision := func() fixture {
		t.Helper()
		f := fixture{site: uuid.New(), typ: uuid.New()}
		var err error
		f.admin, err = store.CreateSiteUser(ctx, f.site, "transfer-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
		check(err)
		f.editor, err = store.CreateSiteUser(ctx, f.site, "transfer-editor", "fixture-verifier", UserGrant{Role: "editor"}, false)
		check(err)
		check(store.ProvisionType(ctx, TypeDefinition{SiteID: f.site, TypeID: f.typ, Namespace: "contract", Key: "story", Label: "Story", Fields: fields}))
		return f
	}
	source, target := provision(), provision()
	body := json.RawMessage("[]")
	privateValue, readonlyValue := "Private source", "Visible read-only source"
	privateOccurrence := FieldValue{ID: uuid.New(), FieldID: private, Kind: "text", State: "scalar", Text: &privateValue}
	readonlyOccurrence := FieldValue{ID: uuid.New(), FieldID: readonly, Kind: "text", State: "scalar", Text: &readonlyValue}
	create := func(f fixture, values ...FieldValue) Snapshot {
		t.Helper()
		snapshot, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: f.site, TypeID: f.typ, OwnerID: f.admin, EditorID: f.admin,
			Locale: "en", Title: "Story", Body: body, Values: values})
		check(err)
		return snapshot
	}
	save := func(f fixture, id uuid.UUID, title string, values ...FieldValue) Snapshot {
		t.Helper()
		status, err := store.ContentStatus(ctx, f.site, id)
		check(err)
		snapshot, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: id, TypeID: f.typ, EditorID: f.admin,
			ExpectedVersion: status.Version, Title: title, Body: body, Values: values})
		check(err)
		return snapshot
	}
	export := func(actor uuid.UUID, s Snapshot, base int64) (ContentPackage, error) {
		return store.ExportContentPackage(ctx, source.site, actor,
			[]ContentPackageSelection{{ContentID: s.ContentID, Revision: s.Revision, BaseRevision: base}})
	}
	filled := create(source, privateOccurrence)
	empty := save(source, filled.ContentID, "Revised story")
	_, err := export(source.editor, filled, 0)
	forbidden(err)
	_, err = export(source.editor, empty, filled.Revision)
	forbidden(err)
	emptyPackage, err := export(source.editor, empty, 0)
	check(err)
	filledPackage, err := export(source.admin, filled, 0)
	check(err)
	in := ContentPromotionInput{SiteID: target.site, ActorID: target.editor, Package: filledPackage,
		Targets: []ContentPromotionTarget{{SourceContentID: filled.ContentID, TypeID: target.typ, Locale: "en"}}}
	_, err = store.PlanContentPromotion(ctx, in)
	forbidden(err)
	in.ActorID = target.admin
	plan, err := store.PlanContentPromotion(ctx, in)
	check(err)
	receipt, err := store.ApplyContentPromotion(ctx, in, uuid.New(), plan.Fingerprint)
	check(err)
	destination := receipt.Entries[0].ContentID
	in.Package = emptyPackage
	plan, err = store.PlanContentPromotion(ctx, in)
	check(err)
	in.ActorID = target.editor
	_, err = store.PlanContentPromotion(ctx, in)
	forbidden(err)
	_, err = store.ApplyContentPromotion(ctx, in, uuid.New(), plan.Fingerprint)
	forbidden(err)
	save(target, destination, "Revised story")
	_, err = store.PlanContentPromotion(ctx, in)
	forbidden(err) // Only the stored baseline still contains the hidden occurrence.

	privateLocal := "Private destination override"
	privateOccurrence.Text = &privateLocal
	save(target, destination, "Revised story", privateOccurrence)
	path := "field." + private.String()
	in.ActorID = target.admin
	in.Targets[0].Choices = map[string]string{path: "local"}
	plan, err = store.PlanContentPromotion(ctx, in)
	check(err)
	_, err = store.ApplyContentPromotion(ctx, in, uuid.New(), plan.Fingerprint)
	check(err)
	full, err := store.ContentPromotionLink(ctx, target.site, target.admin, destination)
	check(err)
	limited, err := store.ContentPromotionLink(ctx, target.site, target.editor, destination)
	check(err)
	if !slices.Contains(full.LocalOverridePaths, path) || slices.Contains(limited.LocalOverridePaths, path) {
		t.Fatalf("promotion link exposed hidden field masks: admin=%+v editor=%+v", full, limited)
	}

	visible := create(source, readonlyOccurrence)
	visiblePackage, err := export(source.editor, visible, 0)
	check(err)
	in = ContentPromotionInput{SiteID: target.site, ActorID: target.admin, Package: visiblePackage,
		Targets: []ContentPromotionTarget{{SourceContentID: visible.ContentID, TypeID: target.typ, Locale: "en"}}}
	plan, err = store.PlanContentPromotion(ctx, in)
	check(err)
	receipt, err = store.ApplyContentPromotion(ctx, in, uuid.New(), plan.Fingerprint)
	check(err)
	others := save(source, visible.ContentID, "New title", readonlyOccurrence)
	in.ActorID = target.editor
	in.Package, err = export(source.editor, others, 0)
	check(err)
	plan, err = store.PlanContentPromotion(ctx, in)
	check(err)
	receipt, err = store.ApplyContentPromotion(ctx, in, uuid.New(), plan.Fingerprint)
	check(err)
	snapshot, err := store.GetRevision(ctx, receipt.Entries[0].ContentID, target.typ, receipt.Entries[0].Revision)
	check(err)
	if snapshot.Title != others.Title || len(snapshot.Values) != 1 || !sameRestrictedFieldValue(snapshot.Values[0], readonlyOccurrence) {
		t.Fatalf("promotion lost the unchanged read-only field: %+v", snapshot)
	}
	omitted := save(source, visible.ContentID, "New title")
	in.Package, err = export(source.editor, omitted, 0)
	check(err)
	_, err = store.PlanContentPromotion(ctx, in)
	forbidden(err)
}
