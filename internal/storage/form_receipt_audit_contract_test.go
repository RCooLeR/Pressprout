package storage

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestFormReceiptAuditContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, typ, field, id := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	owner := analyticsOperationSession(t, s, site, "form-audit", UserGrant{Role: "admin"}, true)
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "forms", Key: "audit", Label: "Audit",
		Fields: []FieldDefinition{{ID: field, Key: "count", Kind: "integer", Required: true}}}))
	version, err := s.SaveForm(ctx, site, 0, FormDefinition{Key: "audit", Title: "Audit", Locale: "en", TypeID: typ, Enabled: true, FieldIDs: []uuid.UUID{field}})
	must(err)
	_, err = s.SubmitForm(ctx, site, "audit", version, id, map[uuid.UUID]string{field: "7"})
	must(err)
	issued, err := s.CreatePersonalKey(ctx, owner, "Form review", PersonalKeyPolicy{Capabilities: keyCapabilities([]string{"listFormSubmissions", "getFormSubmission", "createDraftFromFormSubmission"}), ExpiresAt: s.now().Add(time.Hour)})
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: site, ActorID: owner.ActorID, ExpectedEpoch: owner.ExpectedEpoch,
		KeyID: issued.Key.ID, KeyVersion: issued.Key.Version, KeyDigest: digest, Operation: "getFormSubmission"}

	// Both errors occur after the authority check, but neither transaction prepared a response.
	if _, _, err = s.ReadOperationFormSubmission(ctx, key, "audit", uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing receipt: %v", err)
	}
	key.Operation = "createDraftFromFormSubmission"
	if _, err = s.PromoteOperationFormSubmission(ctx, key, "audit", id, PromoteFormSubmissionInput{Title: " ", Slug: "invalid"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid promotion: %v", err)
	}
	var count int
	must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM site_api_key_events WHERE site_id=? AND key_id=? AND pool='request'"), s.id(site), s.id(key.KeyID)).Scan(&count))
	if count != 0 {
		t.Fatalf("rolled-back form operations recorded %d request events", count)
	}

	checkPair := func(release FormReviewRelease, action string) {
		t.Helper()
		must(s.FenceFormReviewRelease(ctx, release))
		var prepared, authorized int
		must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*), COUNT(CASE WHEN action=? THEN 1 END), COUNT(CASE WHEN action='release_authorized' THEN 1 END) FROM site_api_key_events WHERE site_id=? AND key_id=? AND operation_id=? AND correlation_id=?"),
			action, s.id(site), s.id(key.KeyID), key.Operation, s.id(release.correlation)).Scan(&count, &prepared, &authorized))
		if count != 2 || prepared != 1 || authorized != 1 {
			t.Fatalf("%s: events=%d %s=%d authorized=%d", key.Operation, count, action, prepared, authorized)
		}
	}
	key.Operation = "listFormSubmissions"
	_, list, err := s.ReadOperationFormReceipts(ctx, key, FormReceiptFilter{}, nil, 1)
	must(err)
	checkPair(list, "operation_prepared")
	key.Operation = "getFormSubmission"
	_, detail, err := s.ReadOperationFormSubmission(ctx, key, "audit", id)
	must(err)
	checkPair(detail, "operation_prepared")
	key.Operation = "createDraftFromFormSubmission"
	promoted, err := s.PromoteOperationFormSubmission(ctx, key, "audit", id, PromoteFormSubmissionInput{Title: "Saved draft", Slug: "saved-draft"})
	must(err)
	checkPair(promoted.Release, "operation_committed")

	_, err = s.RevokePersonalKey(ctx, owner, key.KeyID, key.KeyVersion)
	must(err)
	if err = s.fenceFormReviewRelease(ctx, detail, false); !errors.Is(err, ErrEditorialCredentials) {
		t.Fatalf("error fence accepted a revoked key: %v", err)
	}
}
