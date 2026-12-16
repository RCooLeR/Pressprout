package storage

import (
	"errors"
	"slices"
	"strconv"
	"testing"

	"github.com/google/uuid"
)

func TestContentQualityContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site, typ := uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "fixture", Key: "quality", Label: "Quality"}))
	user := func(name, role, locale string) uuid.UUID {
		t.Helper()
		id, err := store.CreateSiteUser(ctx, site, name, "fixture-verifier", UserGrant{Role: role, Locale: locale}, role == "admin")
		must(err)
		return id
	}
	admin, editor := user("quality-admin", "admin", ""), user("quality-editor", "translator", "en")
	publisher, otherLocale := user("quality-publisher", "publisher", ""), user("quality-uk", "translator", "uk")
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: editor, EditorID: editor,
		Locale: "en", Title: "Quality fixture", Slug: "quality", Body: []byte(`[{"type":"paragraph","text":"Stored draft"}]`)})
	must(err)
	alt := QualityCandidate{Rule: "missing_alt", Occurrence: "image-1"}
	link := QualityCandidate{Rule: "broken_local_link", Occurrence: "link-1", Path: "/en/missing"}
	check := QualityCheck{SiteID: site, ActorID: editor, ContentID: draft.ContentID, Revision: draft.Revision,
		ExpectedVersion: draft.Version, CompleteRules: []string{alt.Rule, link.Rule}, Findings: []QualityCandidate{alt, link}}
	result, err := store.ReconcileContentQuality(ctx, check)
	must(err)
	if result.Created != 2 || result.Resolved != 0 {
		t.Fatalf("initial reconciliation: %+v", result)
	}
	result, err = store.ReconcileContentQuality(ctx, check)
	must(err)
	if result.Created != 0 || result.Retained != 2 {
		t.Fatalf("repeated check failed to preserve findings: %+v", result)
	}
	query := QualityQuery{SiteID: site, ActorID: admin, Limit: 1, State: "open"}
	first, err := store.ContentQualityFindings(ctx, query)
	must(err)
	if len(first) != 1 {
		t.Fatal("first page does not contain one scoped finding")
	}
	query.After = first[0].ID
	second, err := store.ContentQualityFindings(ctx, query)
	must(err)
	if len(second) != 1 || first[0].ID == second[0].ID {
		t.Fatal("keyset cursor did not advance to the other finding")
	}
	query.ActorID, query.After = otherLocale, uuid.Nil
	foreign, err := store.ContentQualityFindings(ctx, query)
	must(err)
	if len(foreign) != 0 {
		t.Fatal("translator found a finding outside their locale")
	}
	assignees, err := store.ContentQualityAssignees(ctx, site, editor, draft.ContentID, uuid.Nil, 10)
	must(err)
	for _, candidate := range assignees {
		if candidate.ID == otherLocale || candidate.ID == publisher {
			t.Fatalf("ineligible assignee was listed: %+v", candidate)
		}
	}
	query.ActorID, query.Rule = editor, link.Rule
	links, err := store.ContentQualityFindings(ctx, query)
	must(err)
	if len(links) != 1 {
		t.Fatal("expected the visible broken-link finding")
	}
	linkFinding := links[0]
	assignment := QualityAssignment{SiteID: site, ContentID: draft.ContentID, ActorID: editor,
		FindingID: linkFinding.ID, ExpectedVersion: linkFinding.Version, AssigneeID: otherLocale}
	if _, err = store.SetContentQualityAssignee(ctx, assignment); !errors.Is(err, ErrQualityForbidden) {
		t.Fatalf("out-of-scope assignment returned %v", err)
	}
	assignment.AssigneeID = editor
	assigned, err := store.SetContentQualityAssignee(ctx, assignment)
	must(err)
	if assigned.AssigneeID == nil || *assigned.AssigneeID != editor || assigned.Version != linkFinding.Version+1 {
		t.Fatalf("assignment was not retained: %+v", assigned)
	}
	if latest, err := store.SetContentQualityAssignee(ctx, assignment); !errors.Is(err, ErrQualityStale) || latest.Version != assigned.Version {
		t.Fatalf("stale assignment did not report latest version: %+v, %v", latest, err)
	}

	next, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: draft.ContentID, TypeID: typ, EditorID: editor,
		ExpectedVersion: draft.Version, Title: draft.Title, Slug: draft.Slug, Body: draft.Body})
	must(err)
	if _, err = store.ReconcileContentQuality(ctx, check); !errors.Is(err, ErrConflict) {
		t.Fatalf("historical quality result could mutate current findings: %v", err)
	}
	check.Revision, check.ExpectedVersion = next.Revision, next.Version
	check.CompleteRules, check.Findings = []string{alt.Rule}, nil
	result, err = store.ReconcileContentQuality(ctx, check)
	must(err)
	if result.Resolved != 1 {
		t.Fatalf("completed rule did not resolve its own finding: %+v", result)
	}
	query.AssignedToMe = true
	links, err = store.ContentQualityFindings(ctx, query)
	must(err)
	if len(links) != 1 || links[0].ID != assigned.ID || links[0].Version != assigned.Version || links[0].CheckedRevision != draft.Revision ||
		links[0].CurrentRevision != next.Revision {
		t.Fatalf("incomplete link check resolved or refreshed earlier findings: %+v", links)
	}
	// A second link returned a definite 404 while the first timed out.
	// Show the new failure immediately and retain the old assignment.
	definite := QualityCandidate{Rule: link.Rule, Occurrence: "link-2", Path: "/en/removed"}
	check.Findings = []QualityCandidate{definite}
	result, err = store.ReconcileContentQuality(ctx, check)
	must(err)
	if result.Created != 1 || result.Resolved != 0 || slices.Contains(result.CompleteRules, link.Rule) {
		t.Fatalf("partial link check lost its confirmed finding: %+v", result)
	}
	links, err = store.ContentQualityFindings(ctx, query)
	must(err)
	if len(links) != 1 || links[0].ID != assigned.ID || links[0].Version != assigned.Version {
		t.Fatal("partial link check changed the unobserved assignment")
	}
	check.Findings = nil
	check.ClearedLinks = []string{definite.Occurrence}
	result, err = store.ReconcileContentQuality(ctx, check)
	must(err)
	remaining, err := store.ContentQualityFindings(ctx, QualityQuery{SiteID: site, ActorID: editor, Rule: link.Rule, State: "open", Limit: 2})
	must(err)
	if result.Resolved != 1 || len(remaining) != 1 || remaining[0].ID != assigned.ID || remaining[0].AssigneeID == nil || *remaining[0].AssigneeID != editor {
		t.Fatalf("partial repair changed an unchecked link: %+v, %+v", result, remaining)
	}
	check.ClearedLinks = nil
	check.Findings = []QualityCandidate{definite}
	_, err = store.ReconcileContentQuality(ctx, check)
	must(err)
	check.Findings = nil
	check.UncheckedOccurrences = map[string]bool{link.Occurrence: true}
	for _, want := range []int{1, 0} {
		result, err = store.ReconcileContentQuality(ctx, check)
		must(err)
		remaining, err = store.ContentQualityFindings(ctx, QualityQuery{SiteID: site, ActorID: editor, Rule: link.Rule, State: "open", Limit: 2})
		must(err)
		if result.Resolved != want || len(remaining) != 1 || remaining[0].ID != assigned.ID || remaining[0].Version != assigned.Version {
			t.Fatalf("removed link or retained assignment: %+v, %+v", result, remaining)
		}
	}
	check.UncheckedOccurrences = nil
	check.CompleteRules = []string{link.Rule}
	result, err = store.ReconcileContentQuality(ctx, check)
	must(err)
	if result.Resolved != 1 {
		t.Fatalf("completed link check did not resolve the finding: %+v", result)
	}
	query.State = "resolved"
	links, err = store.ContentQualityFindings(ctx, query)
	must(err)
	if len(links) != 1 || links[0].ID != linkFinding.ID || links[0].ResolvedAt == nil {
		t.Fatalf("resolved row lost its identity or assignment: %+v", links)
	}
	check.Findings = []QualityCandidate{link}
	result, err = store.ReconcileContentQuality(ctx, check)
	must(err)
	if result.Created != 0 || result.Reopened != 1 {
		t.Fatalf("recurring problem failed to reopen existing identity: %+v", result)
	}
	query.State = "open"
	links, err = store.ContentQualityFindings(ctx, query)
	must(err)
	if len(links) != 1 || links[0].ID != linkFinding.ID || links[0].ResolvedAt != nil || links[0].FirstRevision != draft.Revision {
		t.Fatalf("reopened row did not retain history and assignment: %+v", links)
	}
	// Native rich-text blocks can each contain several distinct links. The
	// last SQL batch must participate in the same check as the first one.
	const extra = 2050
	for i := range extra {
		key := "many-" + strconv.Itoa(i)
		check.Findings = append(check.Findings, QualityCandidate{Rule: link.Rule, Occurrence: key, Path: "/en/" + key})
	}
	result, err = store.ReconcileContentQuality(ctx, check)
	must(err)
	if result.Created != extra || result.Retained != 1 {
		t.Fatalf("large check lost results: %+v", result)
	}
	check.Findings = check.Findings[len(check.Findings)-1:]
	result, err = store.ReconcileContentQuality(ctx, check)
	must(err)
	if result.Resolved != extra || result.Retained != 1 {
		t.Fatalf("large recheck lost its final occurrence: %+v", result)
	}
	must(store.ChangeSiteUserGrant(ctx, site, "quality-editor", UserGrant{Role: "translator", Locale: "uk"}))
	if _, err = store.ReconcileContentQuality(ctx, check); !errors.Is(err, ErrQualityForbidden) {
		t.Fatalf("revoked locale grant could still reconcile old findings: %v", err)
	}
}
