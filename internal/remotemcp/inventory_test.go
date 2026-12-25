package remotemcp

import (
	"testing"

	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

func TestSettingsCallerBudget(t *testing.T) {
	operations, err := machineops.New([]string{"getReadingSettings", "setConsentSettings"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		grant callerGrant
		write bool
	}{
		{callerGrant{Scopes: []string{"settings"}, Access: storage.AccessFromCapabilities("", []string{"settings"})}, true},
		{callerGrant{Scopes: []string{"settings"}, Access: storage.AccessFromCapabilities("", []string{"settings"}), PersonalKey: true}, false},
		{callerGrant{Scopes: []string{"settings"}, Locale: "uk", Access: storage.AccessFromCapabilities("uk", []string{"settings"})}, false},
		{callerGrant{}, false},
	} {
		limit, slot := callerRequestBudget(operations, tc.grant, false)
		if slot != tc.write || tc.write && (limit < storage.MaxSchemaTransferBytes+smallRequest || limit < optionEditionInputBytes+smallRequest) || !tc.write && limit != maxSiteRequest(operations) {
			t.Fatalf("write=%v got limit %d, slot=%v", tc.write, limit, slot)
		}
	}
}

func TestInventoryContinuations(t *testing.T) {
	for _, count := range []int{0, 1, storage.InventoryPageSize - 1, storage.InventoryPageSize, storage.InventoryPageSize + 1} {
		types := make([]storage.TypeSummary, count)
		for index := range types {
			types[index].TypeID = uuid.New()
		}
		items, next := typeResourcePage(types)
		if len(items) != min(count, storage.InventoryPageSize) || (next != "") != (count > len(items)) {
			t.Fatalf("count=%d returned %d and %q", count, len(items), next)
		}
		if next != "" && next != typePagePrefix+items[len(items)-1].TypeID.String() {
			t.Fatal("cursor must use the last returned type")
		}
	}
	for _, raw := range []string{"", "{}", `{"after":"page"}`} {
		after, ok := inventoryAfter([]byte(raw))
		if !ok || (raw != "" && raw != "{}") != (after == "page") {
			t.Errorf("arguments %q", raw)
		}
	}
	for _, raw := range []string{`{"after":1}`, `{"unknown":true}`, `null`} {
		if _, ok := inventoryAfter([]byte(raw)); ok {
			t.Errorf("accepted %q", raw)
		}
	}
}
