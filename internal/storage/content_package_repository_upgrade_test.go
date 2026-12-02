package storage

import (
	"bytes"
	"testing"

	"github.com/google/uuid"
)

func TestRepositoryContentPackageUpgrade(t *testing.T) {
	ctx, store, engine, dsn := openUpgradeFixture(t)
	for _, version := range []uint{290, 291, 292, 291, 290, 291, 292} {
		migrateUpgradeFixture(t, ctx, engine, dsn, version)
	}
	if err := Migrate(ctx, engine, dsn); err != nil {
		t.Fatal(err)
	}
	f := newRepositoryPromotionFixture(t, ctx, store, uuid.New())
	legacy := f.input(uuid.New(), "Retained legacy export")
	legacy.Package.Version = 2
	legacy.Package.SourceSiteID = f.source
	legacy.Package.Source = nil
	receipt := f.apply(legacy)
	id := receipt.Entries[0].ContentID
	var baseline []byte
	f.must(store.db.QueryRowContext(ctx, store.bind("SELECT source_document FROM content_promotion_links WHERE site_id=? AND target_content_id=?"), store.id(f.site), store.id(id)).Scan(&baseline))
	migrateUpgradeFixture(t, ctx, engine, dsn, 290)
	f.must(Migrate(ctx, engine, dsn))
	var kind string
	var retained []byte
	f.must(store.db.QueryRowContext(ctx, store.bind("SELECT source_kind,source_document FROM content_promotion_links WHERE site_id=? AND target_content_id=?"), store.id(f.site), store.id(id)).Scan(&kind, &retained))
	if kind != "site" || !bytes.Equal(baseline, retained) {
		t.Fatal("migration changed legacy namespace/baseline")
	}
	replay := f.apply(legacy)
	if replay.Entries[0] != receipt.Entries[0] {
		t.Fatal("legacy receipt/native identity changed")
	}
	// Existing site rows remain downgradeable; repository source state does not.
	migrateUpgradeFixture(t, ctx, engine, dsn, 290)
	f.must(Migrate(ctx, engine, dsn))
	repository := f.input(uuid.New(), "Repository retained upgrade")
	repositoryReceipt := f.apply(repository)
	checkGuardedDowngrade(t, store, "000291_content_package_sources", "verified pre-update backup")
	f.purge(store, repositoryReceipt.Entries[0].ContentID, repositoryReceipt.Entries[0].Version)
	checkGuardedDowngrade(t, store, "000292_content_package_purge_sources", "verified pre-update backup")
	f.must(store.VerifyContentPromotionSources(ctx))
}
