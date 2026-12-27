package storage

import (
	"errors"
	"github.com/google/uuid"
	"strings"
	"testing"
	"time"
)

func TestMediaSelectionReleaseContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	site := uuid.New()
	admin := analyticsOperationSession(t, s, site, "selection-admin", UserGrant{Role: "admin"}, true)
	reader := analyticsOperationSession(t, s, site, "selection-reader", UserGrant{Role: "translator", Locale: "en"}, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	first := registerEditorialTestMedia(t, ctx, s, site, uuid.Nil, "First selection", "application/pdf")
	second := registerEditorialTestMedia(t, ctx, s, site, uuid.Nil, "Second selection", "application/pdf")
	private := registerEditorialTestMedia(t, ctx, s, site, uuid.Nil, "Private selection", "application/pdf")
	must(s.SetMediaEditorial(ctx, site, first.ID, true))
	must(s.SetMediaEditorial(ctx, site, second.ID, true))
	result, err := s.ReadOperationMediaSelections(ctx, OperationAuthority(reader), "mediaSelectionSummaries", uuid.Nil, 0, "", "", []uuid.UUID{first.ID, second.ID, private.ID})
	must(err)
	if len(result.Items) != 2 {
		t.Fatal("private selection visible to reader")
	}
	must(s.FenceMediaSelections(ctx, result.Release))
	result, err = s.ReadOperationMediaSelections(ctx, OperationAuthority(reader), "mediaSelectionSummaries", uuid.Nil, 0, "", "", []uuid.UUID{first.ID, second.ID})
	must(err)
	must(s.SetMediaEditorial(ctx, site, second.ID, false))
	if err = s.FenceMediaSelections(ctx, result.Release); !errors.Is(err, ErrNotFound) {
		t.Fatal("batch sharing loss released other items", err)
	}
	result, err = s.ReadOperationMediaSelections(ctx, OperationAuthority(admin), "mediaSelectionSummaries", uuid.Nil, 0, "", "", []uuid.UUID{private.ID})
	must(err)
	must(s.FenceMediaSelections(ctx, result.Release))
	issued, err := s.CreatePersonalKey(ctx, admin, "Selection read", PersonalKeyPolicy{Capabilities: keyCapabilities([]string{"listMediaSelections"}), ExpiresAt: s.now().Add(time.Hour)})
	must(err)
	id, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: site, ActorID: admin.ActorID, ExpectedEpoch: admin.ExpectedEpoch, KeyID: id, KeyDigest: digest, KeyVersion: 1, Operation: "listMediaSelections"}
	result, err = s.ReadOperationMediaSelections(ctx, key, "listMediaSelections", uuid.Nil, 10, "", "", nil)
	must(err)
	_, err = s.RevokePersonalKey(ctx, admin, issued.Key.ID, 1)
	must(err)
	if err = s.FenceMediaSelections(ctx, result.Release); !errors.Is(err, ErrEditorialCredentials) {
		t.Fatal("revoked key released selections", err)
	}
	result, err = s.ReadOperationMediaSelections(ctx, OperationAuthority(admin), "listMediaSelections", uuid.Nil, 10, "", "", nil)
	must(err)
	_, err = s.db.ExecContext(ctx, s.bind("INSERT INTO "+s.restoreTable()+"(singleton,site_id,cache_epoch,runtime_digest,phase) VALUES(1,?,?,?,'ready')"), site.String(), uuid.NewString(), strings.Repeat("0", 64))
	must(err)
	if err = s.FenceMediaSelections(ctx, result.Release); !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatal("recovery epoch released selections", err)
	}
}
