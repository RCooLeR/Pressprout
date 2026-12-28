package storage

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestMediaTextsReadReleaseContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	site := uuid.New()
	owner := analyticsOperationSession(t, s, site, "read-text-admin", UserGrant{Role: "admin"}, true)
	reader := analyticsOperationSession(t, s, site, "read-text-editor", UserGrant{Role: "translator", Locale: "en"}, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	shared := registerEditorialTestMedia(t, ctx, s, site, uuid.Nil, "Shared", "application/pdf")
	private := registerEditorialTestMedia(t, ctx, s, site, uuid.Nil, "Private", "application/pdf")
	must(s.SetMediaEditorial(ctx, site, shared.ID, true))
	_, err := s.SetMediaTexts(ctx, site, shared.ID, "fr", 0, "Visible text", "")
	must(err)
	_, release, err := s.ReadOperationMediaTexts(ctx, OperationAuthority(reader), shared.ID, "fr")
	must(err)
	must(s.FenceMediaTextsRead(ctx, release))
	if _, _, err = s.ReadOperationMediaTexts(ctx, OperationAuthority(reader), private.ID, "fr"); !errors.Is(err, ErrNotFound) {
		t.Fatal("reader read private version", err)
	}
	_, _, err = s.ReadOperationMediaTexts(ctx, OperationAuthority(owner), private.ID, "fr")
	must(err)
	_, release, err = s.ReadOperationMediaTexts(ctx, OperationAuthority(reader), shared.ID, "fr")
	must(err)
	must(s.SetMediaEditorial(ctx, site, shared.ID, false))
	if err = s.FenceMediaTextsRead(ctx, release); !errors.Is(err, ErrNotFound) {
		t.Fatal("sharing loss released prepared metadata", err)
	}
	must(s.SetMediaEditorial(ctx, site, shared.ID, true))
	_, release, err = s.ReadOperationMediaTexts(ctx, OperationAuthority(reader), shared.ID, "fr")
	must(err)
	must(s.ChangeSiteUserGrant(ctx, site, "read-text-editor", UserGrant{Role: "translator", Locale: "uk"}))
	if err = s.FenceMediaTextsRead(ctx, release); err == nil {
		t.Fatal("changed account grant released metadata")
	}
	issue := func(name string) (OperationAuthority, IssuedPersonalKey) {
		t.Helper()
		issued, e := s.CreatePersonalKey(ctx, owner, name, PersonalKeyPolicy{Capabilities: keyCapabilities([]string{"getMediaTexts"}), ExpiresAt: s.now().Add(time.Hour)})
		must(e)
		id, digest, e := ParsePersonalKeyCredential(issued.Credential)
		must(e)
		return OperationAuthority{Kind: EditorialPersonalKey, SiteID: site, ActorID: owner.ActorID, ExpectedEpoch: owner.ExpectedEpoch, KeyID: id, KeyDigest: digest, KeyVersion: issued.Key.Version, Operation: "getMediaTexts"}, issued
	}
	bad, invalidKey := issue("Invalid locale audit")
	if _, _, err = s.ReadOperationMediaTexts(ctx, bad, shared.ID, "??"); !errors.Is(err, ErrInvalid) {
		t.Fatal("invalid locale error", err)
	}
	var count int
	must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM site_api_key_events WHERE site_id=? AND key_id=? AND operation_id='getMediaTexts' AND action IN ('operation_prepared','release_authorized')"), s.id(site), s.id(invalidKey.Key.ID)).Scan(&count))
	if count != 0 {
		t.Fatal("invalid locale wrote orphan prepared/released audit")
	}
	key, issued := issue("Revoked prepared read")
	_, release, err = s.ReadOperationMediaTexts(ctx, key, shared.ID, "fr")
	must(err)
	_, err = s.RevokePersonalKey(ctx, owner, issued.Key.ID, issued.Key.Version)
	must(err)
	if err = s.FenceMediaTextsRead(ctx, release); !errors.Is(err, ErrEditorialCredentials) {
		t.Fatal("revoked key released prepared text", err)
	}
	_, release, err = s.ReadOperationMediaTexts(ctx, OperationAuthority(owner), shared.ID, "fr")
	must(err)
	_, err = s.db.ExecContext(ctx, s.bind("INSERT INTO "+s.restoreTable()+"(singleton,site_id,cache_epoch,runtime_digest,phase) VALUES(1,?,?,?,'ready')"), site.String(), uuid.NewString(), strings.Repeat("0", 64))
	must(err)
	if err = s.FenceMediaTextsRead(ctx, release); !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatal("new recovery epoch released prepared texts", err)
	}
}
