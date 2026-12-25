package app

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func prepareCampaignBackup(t *testing.T, source *storage.Store, engine storage.Engine, site, host, kind, editor uuid.UUID) func(*storage.Store, string) {
	t.Helper()
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	publisher, err := access.New(source).CreateUser(ctx, site, "restored-campaign-publisher", uuid.NewString(), access.Publisher, "", false)
	check(err)
	scope := storage.EditorialScope{SiteID: site, Reach: storage.EverythingReach()}
	create := func(locale, title, slug string) storage.Snapshot {
		t.Helper()
		draft, err := source.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: editor, EditorID: editor,
			Locale: locale, Title: title, Slug: slug, Body: []byte("[]")})
		check(err)
		return draft
	}
	edit := func(draft storage.Snapshot, title string) storage.Snapshot {
		t.Helper()
		updated, err := source.SaveDraft(ctx, storage.SaveDraftInput{ContentID: draft.ContentID, TypeID: kind, EditorID: editor,
			ExpectedVersion: draft.Version, Title: title, Slug: draft.Slug, Body: []byte("[]")})
		check(err)
		return updated
	}
	due := time.Now().UTC().Truncate(time.Second).Add(24 * time.Hour)
	action := func(draft storage.Snapshot, path string) storage.CampaignAction {
		return storage.CampaignAction{ContentID: draft.ContentID, ExpectedVersion: draft.Version, Revision: draft.Revision,
			Path: path, Visibility: "public", DueAt: due, Timezone: "Europe/Kyiv", Action: "publish"}
	}
	propose := func(title string, actions ...storage.CampaignAction) (storage.CampaignProposal, storage.EditorialCampaign) {
		t.Helper()
		proposal := storage.CampaignProposal{ID: uuid.New(), Title: title, Actions: actions}
		result, err := source.ProposeCampaign(ctx, site, host, editor, proposal)
		check(err)
		return proposal, result
	}
	const pinnedPath, guardedPath, manualPath, changedPath = "/en/campaign-pinned", "/uk/campaign-guarded", "/uk/campaign-manual", "/en/campaign-new-schedule"
	pinned := create("en", "Pinned launch", "campaign-pinned")
	guarded := create("uk", "Guarded launch", "campaign-guarded")
	changed := create("en", "Changed schedule", "campaign-changed")
	_, authorized := propose("Authorized publication campaign",
		action(pinned, pinnedPath), action(guarded, guardedPath), action(changed, "/en/campaign-original-schedule"))
	authorized, err = source.AuthorizeCampaign(ctx, scope, host, publisher, authorized.ID)
	check(err)
	draftEN := create("en", "Proposed English launch", "campaign-proposed-en")
	draftUK := create("uk", "Proposed Ukrainian launch", "campaign-proposed-uk")
	request, proposed := propose("Proposed publication campaign",
		action(draftEN, "/en/campaign-proposed"), action(draftUK, "/uk/campaign-proposed"))

	later := edit(pinned, "Draft saved after scheduling")
	manual := edit(guarded, "Edition launched after scheduling")
	toPublish := func(draft storage.Snapshot, path string) storage.PublishInput {
		return storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID,
			ActorID: publisher, ExpectedVersion: draft.Version}, HostID: host, Revision: draft.Revision, Path: path, Visibility: "public"}
	}
	manualLive, err := source.Publish(ctx, toPublish(manual, manualPath))
	check(err)
	updated := edit(changed, "Revision chosen by a later schedule")
	oldSchedule, err := source.PublicationSchedule(ctx, site, changed.ContentID)
	check(err)
	newSchedule, err := source.SchedulePublication(ctx, storage.ScheduleInput{PublishInput: toPublish(updated, changedPath),
		DueAt: due.Add(2 * time.Hour), Timezone: "UTC", ExpectedGeneration: oldSchedule.Generation})
	check(err)
	pinnedSchedule, err := source.PublicationSchedule(ctx, site, pinned.ContentID)
	check(err)
	guardedSchedule, err := source.PublicationSchedule(ctx, site, guarded.ContentID)
	check(err)

	// Detail reads include live schedule outcomes. The original receipts
	// stay unchanged even when a later schedule supersedes a member.
	proposedDetail, err := source.EditorialCampaign(ctx, scope, proposed.ID)
	check(err)
	authorizedDetail, err := source.EditorialCampaign(ctx, scope, authorized.ID)
	check(err)

	return func(restored *storage.Store, dsn string) {
		t.Helper()
		listed, err := restored.EditorialCampaigns(ctx, scope, uuid.Nil, 10)
		check(err)
		if len(listed) != 2 {
			t.Fatalf("recovery returned %d campaigns, want 2", len(listed))
		}
		replayedProposal, err := restored.ProposeCampaign(ctx, site, host, editor, request)
		check(err)
		receipt, err := restored.AuthorizeCampaign(ctx, scope, host, publisher, authorized.ID)
		check(err)
		if !reflect.DeepEqual(replayedProposal, proposed) || !reflect.DeepEqual(receipt, authorized) {
			t.Fatal("campaign proposal or authorization receipt changed after recovery")
		}
		for _, candidate := range []storage.EditorialCampaign{proposedDetail, authorizedDetail} {
			recovered, err := restored.EditorialCampaign(ctx, scope, candidate.ID)
			check(err)
			if !reflect.DeepEqual(recovered, candidate) {
				t.Fatal("recovery lost campaign members, author or authorization")
			}
		}
		for _, item := range []storage.Snapshot{draftEN, draftUK} {
			if _, err := restored.PublicationSchedule(ctx, site, item.ContentID); !errors.Is(err, storage.ErrNotFound) {
				t.Fatalf("a proposed campaign member acquired a schedule after recovery: %v", err)
			}
		}
		for _, wanted := range []storage.PublicationSchedule{pinnedSchedule, guardedSchedule, newSchedule} {
			got, err := restored.PublicationSchedule(ctx, site, wanted.ContentID)
			check(err)
			if !reflect.DeepEqual(got, wanted) {
				t.Fatal("recovery changed a queued campaign action or its superseding schedule")
			}
		}
		status, err := restored.ContentStatus(ctx, site, pinned.ContentID)
		check(err)
		if status.DraftRevision != later.Revision || status.PublishedRevision != nil {
			t.Fatal("recovery changed a newer draft or launched the pending schedule")
		}

		workerTime := due.Add(time.Second)
		worker, err := storage.Open(ctx, engine, dsn, storage.WithClock(func() time.Time { return workerTime }))
		check(err)
		defer worker.Close()
		outcomes := make(map[uuid.UUID]storage.PublicationSchedule, 2)
		for range 2 {
			outcome, err := worker.RunSchedule(ctx, site)
			check(err)
			outcomes[outcome.ContentID] = outcome
		}
		if outcomes[pinned.ContentID].State != "completed" || outcomes[pinned.ContentID].Revision != pinned.Revision ||
			outcomes[guarded.ContentID].State != "failed" || outcomes[guarded.ContentID].FailureReason != "edition_changed" {
			t.Fatal("recovered worker lost the pinned revision or launch guard")
		}
		if _, err := worker.RunSchedule(ctx, site); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("recovered worker selected a superseded or not-yet-due action: %v", err)
		}
		for _, expected := range []struct {
			path     string
			revision int64
		}{{pinnedPath, pinned.Revision}, {manualPath, manualLive.Revision}} {
			live, redirected, err := restored.ResolvePublic(ctx, site, host, expected.path)
			check(err)
			if redirected || live.Revision != expected.revision {
				t.Fatal("recovered worker selected a later draft or replaced the manual edition")
			}
		}
		if _, _, err := restored.ResolvePublic(ctx, site, host, guardedPath); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("recovered stale launch created its planned route: %v", err)
		}
		workerTime = newSchedule.DueAt.Add(time.Second)
		rescheduled, err := worker.RunSchedule(ctx, site)
		check(err)
		if rescheduled.ID != newSchedule.ID || rescheduled.Generation != newSchedule.Generation ||
			rescheduled.Revision != updated.Revision || rescheduled.State != "completed" {
			t.Fatal("recovered worker did not execute the superseding schedule")
		}
		live, _, err := restored.ResolvePublic(ctx, site, host, changedPath)
		check(err)
		if live.ContentID != changed.ContentID || live.Revision != updated.Revision {
			t.Fatal("the recovered superseding schedule published a different revision")
		}
		detail, err := restored.EditorialCampaign(ctx, scope, authorized.ID)
		check(err)
		wantOutcomes := map[uuid.UUID]string{pinned.ContentID: "completed", guarded.ContentID: "failed", changed.ContentID: "superseded"}
		for _, member := range detail.Members {
			if member.Outcome != wantOutcomes[member.ContentID] {
				t.Fatalf("restored campaign member %s has outcome %q, want %q", member.ContentID, member.Outcome, wantOutcomes[member.ContentID])
			}
		}
		replayed, err := restored.AuthorizeCampaign(ctx, scope, host, publisher, authorized.ID)
		check(err)
		if !reflect.DeepEqual(replayed, authorized) {
			t.Fatal("worker outcomes changed the restored authorization receipt")
		}
	}
}
