package storage

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPruneSiteRevisionsValidation(t *testing.T) {
	s := &Store{}
	if _, _, err := s.PruneSiteRevisions(context.Background(), uuid.Nil, true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for nil siteID, got %v", err)
	}
}

func TestPruneSiteRevisionsContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	sharedFieldID := uuid.New()
	must(s.ProvisionType(ctx, TypeDefinition{
		SiteID: contractSite, TypeID: contractType, Namespace: "prune_site", Key: "article", Label: "Article",
		Fields: []FieldDefinition{{ID: sharedFieldID, Key: "code", Kind: "text", TranslationPolicy: TranslationShared}},
	}))
	owner := analyticsOperationSession(t, s, contractSite, "prune-site-admin", UserGrant{Role: "admin"}, true)

	// Disabled by default (RevisionKeepLatest == 0 && RevisionKeepDays == 0).
	more, summary, err := s.PruneSiteRevisions(ctx, contractSite, false)
	must(err)
	if more || summary.ArticlesScanned != 0 || summary.RevisionsRemoved != 0 {
		t.Fatalf("expected disabled sweep to be a no-op, got more=%v summary=%+v", more, summary)
	}

	// Enable site-wide retention: keep latest 2 revisions and 7 days.
	limits := DefaultLimitsSettings()
	limits.RevisionKeepLatest = 2
	limits.RevisionKeepDays = 7
	_, err = s.SaveLimitsSettings(ctx, owner, 0, limits)
	must(err)

	baseTime := time.Now().UTC().Truncate(time.Second).AddDate(0, 0, -30)
	now := baseTime
	s.now = func() time.Time { return now }

	sharedVal := func(v string) []FieldValue {
		return []FieldValue{{ID: uuid.New(), FieldID: sharedFieldID, State: "scalar", Kind: "text", Text: &v}}
	}

	// Article 1: 4 old revisions with changing shared-field values.
	// Revisions 1 and 2 are older than 7 days and outside KeepLatest=2, and no other locale references them.
	a1, err := s.CreateDraft(ctx, CreateDraftInput{
		SiteID: contractSite, TypeID: contractType, OwnerID: owner.ActorID, EditorID: owner.ActorID,
		Locale: "en", Title: "Shared v1", Body: []byte("[]"), Values: sharedVal("v1"),
	})
	must(err)
	for i, val := range []string{"v2", "v3", "v4"} {
		now = baseTime.Add(time.Duration(i+1) * time.Hour)
		a1, err = s.SaveDraft(ctx, SaveDraftInput{
			ContentID: a1.ContentID, TypeID: contractType, EditorID: owner.ActorID, ExpectedVersion: a1.Version,
			Title: "Shared " + val, Body: []byte("[]"), Values: sharedVal(val),
		})
		must(err)
	}

	// Add a decided (approved) agent_request on a1 — must NOT block pruning.
	_, err = s.db.ExecContext(ctx, s.bind(`INSERT INTO agent_requests
		(site_id,request_id,connection_id,actor_id,client_name,operation,content_id,locale,arguments,status,created_at,expires_at,decided_at,decided_by)
		VALUES (?,?,?,?,?,'publish',?,'en','{}','approved',?,?,?,?)`),
		s.id(contractSite), s.id(uuid.New()), s.id(uuid.New()), s.id(owner.ActorID), "Bot", s.id(a1.ContentID),
		baseTime, baseTime.Add(time.Hour), baseTime.Add(time.Minute), s.id(owner.ActorID))
	must(err)

	// Add an authorized editorial campaign member on a1 — must NOT block pruning.
	campDone := uuid.New()
	_, err = s.db.ExecContext(ctx, s.bind(`INSERT INTO editorial_campaigns
		(site_id,campaign_id,host_id,proposer_id,title,fingerprint,proposed_at,publisher_id,authorized_at,receipt)
		VALUES (?,?,?,?,?,'fp1',?,?,?,'{}')`),
		s.id(contractSite), s.id(campDone), s.id(contractHost), s.id(owner.ActorID), "Done Campaign",
		baseTime, s.id(owner.ActorID), baseTime.Add(time.Minute))
	must(err)
	_, err = s.db.ExecContext(ctx, s.bind(`INSERT INTO editorial_campaign_members
		(site_id,campaign_id,content_id,locale,title,intent) VALUES (?,?,?,'en','Shared','{}')`),
		s.id(contractSite), s.id(campDone), s.id(a1.ContentID))
	must(err)

	// Article 2: has a PENDING agent_request — revisions MUST be protected.
	now = baseTime
	a2, err := s.CreateDraft(ctx, CreateDraftInput{
		SiteID: contractSite, TypeID: contractType, OwnerID: owner.ActorID, EditorID: owner.ActorID,
		Locale: "en", Title: "Pending Agent v1", Body: []byte("[]"), Values: sharedVal("p1"),
	})
	must(err)
	for i := 2; i <= 4; i++ {
		now = baseTime.Add(time.Duration(i) * time.Hour)
		a2, err = s.SaveDraft(ctx, SaveDraftInput{
			ContentID: a2.ContentID, TypeID: contractType, EditorID: owner.ActorID, ExpectedVersion: a2.Version,
			Title: "Pending Agent", Body: []byte("[]"), Values: sharedVal("p2"),
		})
		must(err)
	}
	_, err = s.db.ExecContext(ctx, s.bind(`INSERT INTO agent_requests
		(site_id,request_id,connection_id,actor_id,client_name,operation,content_id,locale,arguments,status,created_at,expires_at)
		VALUES (?,?,?,?,?,'publish',?,'en','{}','pending',?,?)`),
		s.id(contractSite), s.id(uuid.New()), s.id(uuid.New()), s.id(owner.ActorID), "Bot", s.id(a2.ContentID),
		baseTime, baseTime.Add(48*time.Hour))
	must(err)

	// Advance clock past the 7-day retention window.
	now = baseTime.AddDate(0, 0, 20)

	// Dry run reports a1's 2 old revisions eligible, a2's 2 old revisions protected as agent_request.
	_, dry, err := s.PruneSiteRevisions(ctx, contractSite, true)
	must(err)
	if dry.RevisionsEligible != 2 || dry.RevisionsRemoved != 0 || dry.Protected["agent_request"] != 2 {
		t.Fatalf("unexpected dry-run site prune summary: %+v", dry)
	}

	// Real sweep deletes a1's 2 old revisions (including their revision_shared_editions rows) without FK errors.
	_, applied, err := s.PruneSiteRevisions(ctx, contractSite, false)
	must(err)
	if applied.ArticlesPruned != 1 || applied.RevisionsRemoved != 2 {
		t.Fatalf("unexpected applied site prune summary: %+v", applied)
	}

	// Second sweep removes nothing and reports more=false.
	more, again, err := s.PruneSiteRevisions(ctx, contractSite, false)
	must(err)
	if more || again.RevisionsRemoved != 0 {
		t.Fatalf("expected clean second sweep, got more=%v summary=%+v", more, again)
	}
}
