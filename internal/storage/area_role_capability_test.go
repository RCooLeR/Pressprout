package storage

import "testing"

// TestAreaRoleCapabilityRange checks that the stored role capability bits
// accept every defined capability and refuse the next, unknown bit.
func TestAreaRoleCapabilityRange(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	const wide = "custom:wide"
	if _, err := store.SetSiteRole(ctx, contractSite, wide, "Wide", []string{"content", "seo", "publish", "discussion", "forms", "themes"}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, store.bind("UPDATE site_roles SET capabilities=? WHERE site_id=? AND role_id=?"), allCapabilities, store.id(contractSite), wide); err != nil {
		t.Fatalf("stored the highest known capability bits: %v", err)
	}
	if _, err := store.db.ExecContext(ctx, store.bind("UPDATE site_roles SET capabilities=? WHERE site_id=? AND role_id=?"), allCapabilities+1, store.id(contractSite), wide); err == nil {
		t.Fatal("stored an unknown capability bit")
	}
}
