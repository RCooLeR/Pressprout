package storage

import "testing"

func TestPersonalKeyUpgrade(t *testing.T) {
	ctx, store, engine, dsn := openUpgradeFixture(t)
	migrateUpgradeFixture(t, ctx, engine, dsn, 285)
	for _, version := range []uint{286, 287, 288, 289, 288, 287, 286, 285, 286, 287, 288, 289} {
		migrateUpgradeFixture(t, ctx, engine, dsn, version)
	}
	if err := Migrate(ctx, engine, dsn); err != nil {
		t.Fatal(err)
	}
	if err := store.VerifyPersonalKeys(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckSchema(ctx); err != nil {
		t.Fatal(err)
	}
}
