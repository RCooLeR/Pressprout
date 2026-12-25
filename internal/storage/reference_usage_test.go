package storage

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSelectiveMediaReplacementContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	site, typeID := uuid.New(), uuid.New()
	actor, err := s.CreateSiteUser(ctx, site, "replacement-editor", "fixture-verifier", UserGrant{Role: "admin"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typeID, Namespace: "test", Key: "story", Label: "Story"}); err != nil {
		t.Fatal(err)
	}
	fileID := uuid.New()
	old := registerEditorialTestMedia(t, ctx, s, site, fileID, "original.png", "image/png")
	newVersion := registerEditorialTestMedia(t, ctx, s, site, fileID, "replacement.png", "image/png")
	if err := s.SetMediaEditorial(ctx, site, old.ID, true); err != nil {
		t.Fatal(err)
	}
	body := fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[{"id":%q,"type":"core.image","version":1,"attrs":{"version_id":%q,"alt":"Trail entrance","caption":"North path"}}]}`, uuid.New(), old.ID)
	draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typeID, EditorID: actor, OwnerID: actor,
		Locale: "en", Title: "Trail guide", Body: body, FeaturedImageVersionID: &old.ID})
	if err != nil {
		t.Fatal(err)
	}
	scope := EditorialScope{SiteID: site, Reach: EverythingReach()}
	uses, err := s.ReferenceUsage(ctx, ReferenceUsageQuery{Scope: scope, Kind: "media", Stage: "draft", TargetID: old.ID, Limit: 10})
	if err != nil || len(uses) != 2 || uses[0].Location != "featured" {
		t.Fatalf("expected independent cover and inline references: %+v %v", uses, err)
	}
	status, err := s.ContentStatus(ctx, site, draft.ContentID)
	if err != nil {
		t.Fatal(err)
	}
	change := ReferenceChange{Kind: "media", TargetID: old.ID, SourceRevision: draft.Revision, Ordinal: uses[1].Ordinal, ReplacementID: newVersion.ID}
	if _, _, err := s.PlanReferenceChange(ctx, status, scope, actor, false, change); !errors.Is(err, ErrMediaReferenceUnavailable) {
		t.Fatalf("editor could select an unshared version: %v", err)
	}
	if err := s.SetMediaEditorial(ctx, site, newVersion.ID, true); err != nil {
		t.Fatal(err)
	}
	input, impact, err := s.PlanReferenceChange(ctx, status, scope, actor, false, change)
	if err != nil || impact.Alt != "Trail entrance" || impact.Caption != "North path" {
		t.Fatalf("incorrect media replacement preview: %+v %v", impact, err)
	}
	updated, err := s.SaveDraft(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if updated.FeaturedImageVersionID == nil || *updated.FeaturedImageVersionID != old.ID ||
		!bytes.Contains(updated.Body, []byte(newVersion.ID.String())) || bytes.Contains(updated.Body, []byte(old.ID.String())) ||
		!bytes.Contains(updated.Body, []byte(impact.Alt)) || !bytes.Contains(updated.Body, []byte(impact.Caption)) {
		t.Fatalf("replacement rewrote another occurrence or lost metadata: %+v", updated)
	}
	if _, err := s.SaveDraft(ctx, input); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale replacement overwrote the newer draft: %v", err)
	}
	frozen, err := s.GetRevision(ctx, draft.ContentID, typeID, draft.Revision)
	if err != nil || !bytes.Equal(frozen.Body, draft.Body) {
		t.Fatalf("historical media version was rewritten: %v", err)
	}
}

func TestReferenceUsageContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	s.now = func() time.Time { return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) }
	site, typeID, host := uuid.New(), uuid.New(), uuid.New()
	actor, err := s.CreateSiteUser(ctx, site, "usage-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	if err != nil {
		t.Fatal(err)
	}
	repeater, related := uuid.New(), uuid.New()
	fields := []FieldDefinition{
		{ID: repeater, Key: "rows", Kind: "container", Layout: "repeater"},
		{ID: related, ParentID: repeater, Key: "related", Kind: "reference", ReferenceEditor: "article"},
	}
	if err := s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typeID, Namespace: "fixture", Key: "story", Label: "Story", Fields: fields}); err != nil {
		t.Fatal(err)
	}
	image := registerEditorialTestMedia(t, ctx, s, site, uuid.New(), "usage-fixture.png", "image/png")
	if err := s.SetMediaEditorial(ctx, site, image.ID, true); err != nil {
		t.Fatal(err)
	}
	create := func(title, locale string, body []byte, values []FieldValue, featured *uuid.UUID) Snapshot {
		t.Helper()
		snap, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typeID, OwnerID: actor, EditorID: actor,
			Title: title, Locale: locale, Body: body, Values: values, FeaturedImageVersionID: featured})
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	target := create("Target", "en", []byte(`[]`), nil, nil)
	parent, row, leaf, block := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	layout := "repeater"
	values := []FieldValue{
		{ID: parent, FieldID: repeater, RowID: &row, State: "container", Kind: "container", Layout: &layout},
		{ID: leaf, FieldID: related, ParentID: &parent, State: "scalar", Kind: "reference", Reference: &target.ContentID},
	}
	body := fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[{"id":%q,"type":"core.image","version":1,"attrs":{"version_id":%q,"alt":"Alternate text","caption":""}}]}`, block, image.ID)
	used := create("Frozen source", "en", body, values, &image.ID)
	decoy := create("Ukrainian draft", "uk", body, nil, nil)
	q := ReferenceUsageQuery{Scope: EditorialScope{SiteID: site, Reach: LocaleReach("en")}, Kind: "media", Stage: "draft", TargetID: image.ID, Limit: 1}
	read := func(query ReferenceUsageQuery, n int) []ReferenceUse {
		t.Helper()
		rows, err := s.ReferenceUsage(ctx, query)
		if err != nil || len(rows) != n {
			t.Fatalf("usage %+v returned %d matches, want %d: %v", query, len(rows), n, err)
		}
		return rows
	}
	cover := read(q, 1)[0]
	if cover.ContentID != used.ContentID || cover.Location != "featured" {
		t.Fatalf("first media use was not the featured version: %+v", cover)
	}
	q.After = &ReferenceUsageCursor{cover.ContentID, cover.Revision, cover.Ordinal}
	if use := read(q, 1)[0]; use.Location != "blocks/"+block.String() {
		t.Fatalf("inline block path did not identify its occurrence: %+v", use)
	}
	q.After, q.Limit = nil, 10
	q.Scope.ContentID = decoy.ContentID
	read(q, 0)
	q.Scope.ContentID, q.Scope.Reach = uuid.Nil, LocaleReach("uk")
	if use := read(q, 1)[0]; use.ContentID != decoy.ContentID {
		t.Fatal("source locale did not scope media usage")
	}
	q.Scope.Reach, q.Kind, q.TargetID = LocaleReach("en"), "article", target.ContentID
	if use := read(q, 1)[0]; use.FieldKey != "related" || use.Location != "fields/"+parent.String()+"/"+leaf.String() {
		t.Fatalf("nested field occurrence is not stable: %+v", use)
	}
	publish := PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: used.ContentID,
		ActorID: actor, ExpectedVersion: used.Version}, HostID: host, Revision: used.Revision, Path: "/en/frozen", Visibility: "public"}
	if _, err := s.Publish(ctx, publish); err != nil {
		t.Fatal(err)
	}
	publish.ExpectedVersion++
	scheduled, err := s.SchedulePublication(ctx, ScheduleInput{PublishInput: publish, DueAt: s.now().Add(time.Hour), Timezone: "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	empty := uuid.Nil
	latest, err := s.SaveDraft(ctx, SaveDraftInput{ContentID: used.ContentID, TypeID: typeID, EditorID: actor,
		ExpectedVersion: publish.ExpectedVersion, Title: "New draft", Body: []byte(`[]`), FeaturedImageVersionID: &empty})
	if err != nil {
		t.Fatal(err)
	}
	read(q, 0)
	history := q
	history.Stage, history.Kind, history.TargetID = "history", "media", image.ID
	if use := read(history, 2)[0]; use.Title != used.Title || use.Revision != 1 {
		t.Fatalf("lost historical image blocker: %+v", use)
	}
	history.Scope.Reach = LocaleReach("uk")
	read(history, 0)
	history.Scope.Reach, history.Scope.ContentID = LocaleReach("en"), decoy.ContentID
	read(history, 0)
	q.Stage = "public"
	if use := read(q, 1)[0]; use.Revision != 1 || use.Title != "Frozen source" || use.Route != "/en/frozen" {
		t.Fatalf("public selection drifted to the current draft: %+v", use)
	}
	q.Stage = "scheduled"
	if use := read(q, 1)[0]; use.Revision != 1 || use.Title != "Frozen source" || use.DueAt == nil || !use.DueAt.Equal(scheduled.DueAt) || use.Action != "replace" || use.Action != scheduled.Action {
		t.Fatalf("schedule selection drifted to the current draft: %+v", use)
	}
	restored, err := s.RestoreRevision(ctx, RestoreRevisionInput{Scope: EditorialScope{SiteID: site, Reach: EverythingReach()}, ContentID: used.ContentID,
		Revision: used.Revision, ExpectedVersion: latest.Version, EditorID: actor})
	if err != nil {
		t.Fatal(err)
	}
	q.Stage = "draft"
	if use := read(q, 1)[0]; use.Revision != restored.Revision {
		t.Fatalf("restored draft did not reindex its new revision: %+v", use)
	}
	for range referenceUsageBatch {
		create("Rebuild filler", "en", []byte(`[]`), nil, nil)
	}
	if err := s.RestartReferenceUsageRebuild(ctx, site); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReferenceUsage(ctx, q); !errors.Is(err, ErrReferenceUsageRebuilding) {
		t.Fatalf("unready index returned a misleading answer: %v", err)
	}
	if processed, ready, err := s.ReindexReferenceUsageBatch(ctx, site); processed != referenceUsageBatch || ready || err != nil {
		t.Fatalf("first page did not checkpoint: %d %t %v", processed, ready, err)
	}
	for {
		_, ready, err := s.ReindexReferenceUsageBatch(ctx, site)
		if err != nil {
			t.Fatal(err)
		}
		if ready {
			break
		}
	}
	read(q, 1)
	if processed, ready, err := s.ReindexReferenceUsageBatch(ctx, site); processed != 0 || !ready || err != nil {
		t.Fatalf("repeated rebuild was not idempotent: %d %t %v", processed, ready, err)
	}
	if err := s.VerifyContentSelections(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, s.bind(`DELETE FROM revision_reference_uses WHERE site_id=? AND content_id=? AND revision=?`),
		s.id(site), s.id(used.ContentID), restored.Revision); err != nil {
		t.Fatal(err)
	}
	if err := s.VerifyContentSelections(ctx); err == nil || err.Error() != "invalid revision reference usage count" {
		t.Fatalf("restore verifier missed a corrupt usage set: %v", err)
	}
}
