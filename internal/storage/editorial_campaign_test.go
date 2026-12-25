package storage

import (
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestEditorialCampaignContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	now := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }
	site, host, kind := uuid.New(), uuid.New(), uuid.New()
	scope := EditorialScope{SiteID: site, Reach: EverythingReach()}
	check := func(err error) {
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
	user := func(name, role, locale string, first bool) uuid.UUID {
		t.Helper()
		id, err := store.CreateSiteUser(ctx, site, name, "fixture-verifier", UserGrant{Role: role, Locale: locale}, first)
		check(err)
		return id
	}
	admin := user("campaign-admin", "admin", "", true)
	editor := user("campaign-editor", "editor", "", false)
	local := user("campaign-local", "publisher", "en", false)
	publisher := user("campaign-publisher", "publisher", "", false)
	check(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "campaign", Key: "article", Label: "Article"}))
	create := func(index byte, title, locale string) Snapshot {
		t.Helper()
		item, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, ContentID: uuid.UUID{index},
			OwnerID: editor, EditorID: editor, Locale: locale, Title: title, Body: []byte("[]")})
		check(err)
		return item
	}
	launch := create(1, "Launch article", "en")
	withdraw := create(2, "English promotion", "en")
	replace := create(3, "Ukrainian promotion", "uk")
	publish := func(item Snapshot, path string) {
		t.Helper()
		_, err := store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: item.ContentID,
			ActorID: admin, ExpectedVersion: item.Version}, Revision: item.Revision, HostID: host, Path: path, Visibility: "public"})
		check(err)
	}
	publish(withdraw, "/en/campaign")
	publish(replace, "/uk/campaign")
	state := func(item Snapshot) ContentStatus {
		t.Helper()
		status, err := store.ContentStatus(ctx, site, item.ContentID)
		check(err)
		return status
	}
	save := func(item Snapshot, title string) Snapshot {
		t.Helper()
		updated, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: item.ContentID, TypeID: kind, ExpectedVersion: state(item).Version,
			EditorID: editor, Title: title, Body: []byte("[]")})
		check(err)
		return updated
	}
	replace = save(replace, "Ukrainian replacement")
	due := now.Add(time.Hour)
	intent := func(item Snapshot, action, path string) CampaignAction {
		s := state(item)
		result := CampaignAction{ContentID: item.ContentID, ExpectedVersion: s.Version, Revision: item.Revision,
			Action: action, Path: path, Visibility: "public", DueAt: due, Timezone: "Europe/Kyiv"}
		if s.PublishedRevision != nil {
			result.ExpectedPublicRevision = *s.PublishedRevision
			result.ExpectedPublicationGeneration = s.Generation
		}
		if action == "withdraw" {
			result.Revision, result.Visibility = result.ExpectedPublicRevision, ""
		}
		return result
	}
	proposal := CampaignProposal{ID: uuid.New(), Title: "Winter campaign", Actions: []CampaignAction{
		intent(launch, "publish", "/en/launch"), intent(withdraw, "withdraw", ""), intent(replace, "replace", "/uk/campaign"),
	}}
	propose := func(input CampaignProposal) EditorialCampaign {
		t.Helper()
		group, err := store.ProposeCampaign(ctx, site, host, editor, input)
		check(err)
		return group
	}
	group := propose(proposal)
	if !reflect.DeepEqual(group, propose(proposal)) || group.ProposerID != editor || group.PublisherID != nil ||
		len(group.Members) != 3 || group.Members[2].Locale != "uk" || group.Members[2].Revision != replace.Revision {
		t.Fatalf("campaign did not retain the exact proposal: %+v", group)
	}
	changed := proposal
	changed.Title = "Overwrite attempt"
	_, err := store.ProposeCampaign(ctx, site, host, editor, changed)
	want(err, ErrConflict)
	noSchedules := func() {
		t.Helper()
		for _, item := range []Snapshot{launch, withdraw, replace} {
			_, err := store.PublicationSchedule(ctx, site, item.ContentID)
			want(err, ErrNotFound)
		}
	}
	noSchedules()
	for _, narrower := range []EditorialScope{{SiteID: site, Reach: LocaleReach("en")}, {SiteID: site, Reach: EverythingReach(), ContentID: launch.ContentID}, {SiteID: uuid.New(), Reach: EverythingReach()}} {
		items, err := store.EditorialCampaigns(ctx, narrower, uuid.Nil, 20)
		check(err)
		if len(items) != 0 {
			t.Fatal("restricted list exposed a partially hidden campaign")
		}
		_, err = store.EditorialCampaign(ctx, narrower, group.ID)
		want(err, ErrNotFound)
	}
	authorize := func(actor uuid.UUID, id uuid.UUID) (EditorialCampaign, error) {
		return store.AuthorizeCampaign(ctx, scope, host, actor, id)
	}
	_, err = authorize(local, group.ID)
	want(err, ErrScheduleForbidden)
	_, err = authorize(editor, group.ID)
	want(err, ErrScheduleForbidden)
	noSchedules()
	pending, err := store.SubmitEditorialReview(ctx, EditorialReviewRequest{SiteID: site, ContentID: replace.ContentID,
		ActorID: editor, ReviewerID: publisher, Revision: replace.Revision, ExpectedVersion: replace.Version})
	check(err)
	_, err = authorize(publisher, group.ID)
	want(err, ErrReviewRequired)
	noSchedules()
	_, err = store.DecideEditorialReview(ctx, EditorialReviewDecision{SiteID: site, ContentID: replace.ContentID,
		ActorID: publisher, Revision: replace.Revision, ExpectedVersion: pending.Version, Decision: "approved"})
	check(err)
	// The late member's new draft invalidates the exact candidate version.
	newer := save(replace, "Unselected later revision")
	_, err = authorize(publisher, group.ID)
	want(err, ErrConflict)
	noSchedules()
	stale, err := store.EditorialCampaign(ctx, scope, group.ID)
	check(err)
	if stale.AuthorizedAt != nil || len(stale.Receipt) != 0 {
		t.Fatal("failed authorization recorded a receipt")
	}
	fresh := proposal
	fresh.ID = uuid.New()
	fresh.Actions = slices.Clone(proposal.Actions)
	fresh.Actions[2] = intent(replace, "replace", "/uk/campaign")
	if fresh.Actions[2].ExpectedVersion != newer.Version {
		t.Fatal("new proposal did not capture new draft generation while retaining the reviewed revision")
	}
	propose(fresh)
	// Two connections can race on authorization and retrieve the same receipt.
	other, err := Open(ctx, engine, dsn)
	check(err)
	defer other.Close()
	other.now = store.now
	var wg sync.WaitGroup
	var done [2]EditorialCampaign
	var failures [2]error
	for i, store := range []*Store{store, other} {
		wg.Go(func() { done[i], failures[i] = store.AuthorizeCampaign(ctx, scope, host, publisher, fresh.ID) })
	}
	wg.Wait()
	check(failures[0])
	check(failures[1])
	if !reflect.DeepEqual(done[0], done[1]) || len(done[0].Receipt) != 3 || done[0].PublisherID == nil ||
		*done[0].PublisherID != publisher || done[0].AuthorizedAt == nil {
		t.Fatalf("authorization retries returned different receipts: %+v", done)
	}
	for _, member := range done[0].Receipt {
		scheduled, err := store.PublicationSchedule(ctx, site, member.ContentID)
		check(err)
		if scheduled.ID != member.ScheduleID || scheduled.Generation != 1 || scheduled.ActorID != publisher {
			t.Fatalf("unexpected schedule: %+v", scheduled)
		}
	}
	live, _, err := store.ResolvePublic(ctx, site, host, "/uk/campaign")
	check(err)
	if live.Revision == replace.Revision {
		t.Fatal("authorization replaced a live edition before the worker ran")
	}
	_, _, err = store.ResolvePublic(ctx, site, host, "/en/campaign")
	check(err)
	_, _, err = store.ResolvePublic(ctx, site, host, "/en/launch")
	want(err, ErrNotFound)
	now = due.Add(time.Second)
	for range 3 {
		outcome, err := store.RunSchedule(ctx, site)
		check(err)
		if outcome.State != "completed" {
			t.Fatalf("scheduled campaign member failed: %+v", outcome)
		}
	}
	_, _, err = store.ResolvePublic(ctx, site, host, "/en/campaign")
	want(err, ErrNotFound)
	uk, _, err := store.ResolvePublic(ctx, site, host, "/uk/campaign")
	check(err)
	if uk.Revision != replace.Revision {
		t.Fatal("worker selected a later revision than the proposal")
	}
	retained, err := authorize(publisher, fresh.ID)
	check(err)
	if !reflect.DeepEqual(retained, done[0]) {
		t.Fatal("executing the campaign overwrote its authorization history")
	}

	early, late := create(4, "Another launch", "en"), create(5, "Manually started launch", "en")
	due = now.Add(time.Hour)
	first := CampaignProposal{ID: uuid.New(), Title: "First competing proposal",
		Actions: []CampaignAction{intent(early, "publish", "/en/another"), intent(late, "publish", "/en/planned")}}
	second := CampaignProposal{ID: uuid.New(), Title: "Second competing proposal", Actions: slices.Clone(first.Actions)}
	slices.Reverse(second.Actions)
	collision := first
	collision.Actions = slices.Clone(first.Actions)
	collision.Actions[1].Path = collision.Actions[0].Path
	_, err = store.ProposeCampaign(ctx, site, host, editor, collision)
	var conflict *CampaignPathConflict
	if !errors.As(err, &conflict) || conflict.First != early.Title || conflict.Second != late.Title {
		t.Fatalf("missing campaign collision details: %v", err)
	}
	propose(first)
	propose(second)
	for i, id := range []uuid.UUID{first.ID, second.ID} {
		connection := []*Store{store, other}[i]
		actor := []uuid.UUID{publisher, admin}[i]
		wg.Go(func() { done[i], failures[i] = connection.AuthorizeCampaign(ctx, scope, host, actor, id) })
	}
	wg.Wait()
	if failures[0] != nil {
		failures[0], failures[1], done[0], done[1] = failures[1], failures[0], done[1], done[0]
	}
	check(failures[0])
	want(failures[1], ErrConflict)
	if len(done[0].Receipt) != 2 || done[0].Receipt[0].Generation != 1 || done[0].Receipt[1].Generation != 1 {
		t.Fatalf("competing proposals interleaved existing schedules: %+v", done[0].Receipt)
	}
	// A proposal must not silently displace a pending withdrawal.
	withdrawal := intent(replace, "withdraw", "").schedule(site, host, publisher)
	withdrawal.ExpectedGeneration = 1
	withdrawal.DueAt = due.Add(time.Hour)
	pinned, err := store.SchedulePublication(ctx, withdrawal)
	check(err)
	replacement := intent(replace, "replace", "/uk/campaign")
	replacement.ExpectedGeneration = pinned.Generation
	another := create(6, "Additional launch", "en")
	next := CampaignProposal{ID: uuid.New(), Title: "Change of plan", Actions: []CampaignAction{replacement, intent(another, "publish", "/en/additional")}}
	propose(next)
	details, err := store.EditorialCampaign(ctx, scope, next.ID)
	check(err)
	if displaced := details.Members[0].Pending; displaced == nil || displaced.Action != "withdraw" || displaced.Generation != pinned.Generation {
		t.Fatalf("missing pending withdrawal: %+v", details)
	}
	_, err = authorize(publisher, next.ID)
	want(err, ErrConflict)
	unchanged, err := store.PublicationSchedule(ctx, site, replace.ContentID)
	check(err)
	if unchanged.Action != "withdraw" || unchanged.Generation != pinned.Generation {
		t.Fatal("withdrawal lost without consent")
	}
	consent := map[uuid.UUID]int64{replace.ContentID: pinned.Generation}
	withdrawal.ExpectedGeneration = pinned.Generation
	withdrawal.DueAt = due.Add(2 * time.Hour)
	_, err = store.SchedulePublication(ctx, withdrawal)
	check(err)
	_, err = store.AuthorizeCampaignReplacing(ctx, scope, host, publisher, next.ID, consent)
	want(err, ErrConflict)
	details, err = store.EditorialCampaign(ctx, scope, next.ID)
	check(err)
	changedGeneration := details.Members[0].ChangedGeneration
	if changedGeneration == nil || *changedGeneration != pinned.Generation+1 {
		t.Fatal("stale proposal did not flag its changed schedule")
	}
	consent[replace.ContentID] = *changedGeneration
	_, err = store.AuthorizeCampaignReplacing(ctx, scope, host, publisher, next.ID, consent)
	want(err, ErrConflict)
	next.ID = uuid.New()
	next.Actions[0].ExpectedGeneration = *changedGeneration
	for i := range next.Actions {
		next.Actions[i].DueAt = due.Add(3 * time.Hour)
	}
	propose(next)
	_, err = store.AuthorizeCampaignReplacing(ctx, scope, host, publisher, next.ID, consent)
	check(err)
	publish(late, "/en/manual")
	now = due.Add(time.Second)
	failuresByItem := make(map[uuid.UUID]string)
	for range 2 {
		outcome, err := store.RunSchedule(ctx, site)
		check(err)
		failuresByItem[outcome.ContentID] = outcome.FailureReason
	}
	if len(failuresByItem) != 2 || failuresByItem[early.ContentID] != "" || failuresByItem[late.ContentID] != "edition_changed" {
		t.Fatalf("a scheduled campaign launch overwrote a newer publication: %+v", failuresByItem)
	}
	_, _, err = store.ResolvePublic(ctx, site, host, "/en/manual")
	check(err)
	_, _, err = store.ResolvePublic(ctx, site, host, "/en/planned")
	want(err, ErrNotFound)
	details, err = store.EditorialCampaign(ctx, scope, done[0].ID)
	check(err)
	if details.Members[0].Outcome != "completed" || details.Members[1].Outcome != "failed" || details.Members[1].FailureReason != "edition_changed" {
		t.Fatalf("missing execution outcomes: %+v", details.Members)
	}
	due = now.Add(time.Hour)
	manual := intent(early, "replace", "/en/another").schedule(site, host, publisher)
	manual.ExpectedGeneration = 1
	_, err = store.SchedulePublication(ctx, manual)
	check(err)
	details, err = store.EditorialCampaign(ctx, scope, done[0].ID)
	check(err)
	if details.Members[0].Outcome != "superseded" {
		t.Fatal("attributed a later replacement to the campaign")
	}
}
