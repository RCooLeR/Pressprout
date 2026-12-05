package storage

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"github.com/google/uuid"
	"sync/atomic"
	"testing"
)

func TestMediaTextsUnknownCommitContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	site := uuid.New()
	owner := analyticsOperationSession(t, s, site, "media-text-ack", UserGrant{Role: "admin"}, true)
	image := registerEditorialTestMedia(t, ctx, s, site, uuid.Nil, "Image", "image/png")
	connector, err := s.db.Driver().(driver.DriverContext).OpenConnector(dsn)
	if err != nil {
		t.Fatal(err)
	}
	var commits atomic.Int32
	db := sql.OpenDB(navigationAckConnector{Connector: connector, commits: &commits})
	wrapped, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err = wrapped.db.Close(); err != nil {
		t.Fatal(err)
	}
	wrapped.db = db
	defer wrapped.Close()
	result, err := wrapped.WriteOperationMediaTexts(ctx, OperationAuthority(owner), image.ID, "uk", 0, "Київ", "Зала")
	if !errors.Is(err, ErrWriteOutcomeUnknown) || !errors.Is(err, navigationCommitAckLost) || commits.Load() != 1 || result.Release.Committed() {
		t.Fatalf("unknown commit count=%d err=%v", commits.Load(), err)
	}
	got, err := s.GetMediaTexts(ctx, site, image.ID, "uk")
	if err != nil || got.Revision != 1 || got.Alt != "Київ" {
		t.Fatalf("durable texts: %+v %v", got, err)
	}
	stale, err := s.WriteOperationMediaTexts(ctx, OperationAuthority(owner), image.ID, "uk", 0, "stale", "")
	if err != nil || !stale.Conflict || stale.Revision != 1 || stale.Release.Committed() {
		t.Fatalf("stale CAS: %+v %v", stale, err)
	}
	unchanged, err := s.WriteOperationMediaTexts(ctx, OperationAuthority(owner), image.ID, "uk", 1, "Київ", "Зала")
	if err != nil || unchanged.Revision != 1 {
		t.Fatalf("no-op: %+v %v", unchanged, err)
	}
	english, err := s.WriteOperationMediaTexts(ctx, OperationAuthority(owner), image.ID, "en", 0, "Kyiv", "")
	if err != nil || english.Revision != 1 || english.Texts.Locale != "en" {
		t.Fatalf("locale isolation: %+v %v", english, err)
	}
	editor := analyticsOperationSession(t, s, site, "media-text-editor", UserGrant{Role: contentWriterRole(t, ctx, s, site)}, false)
	if _, err = s.WriteOperationMediaTexts(ctx, OperationAuthority(editor), image.ID, "uk", 1, "denied", ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("editor write: %v", err)
	}
	staleEpoch := OperationAuthority(owner)
	staleEpoch.ExpectedEpoch = uuid.New()
	if _, err = s.WriteOperationMediaTexts(ctx, staleEpoch, image.ID, "uk", 1, "denied", ""); !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatalf("stale recovery: %v", err)
	}
}
