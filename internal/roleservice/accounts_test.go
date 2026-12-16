package roleservice

import (
	"errors"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"testing"
)

func TestAccountCountBound(t *testing.T) {
	counts := make([]storage.ManagedRoleCount, MaxAccountCountRoles)
	for i := range counts {
		counts[i] = storage.ManagedRoleCount{Role: "editor", Count: 1}
	}
	result, err := accountCounts(counts)
	if err != nil || result.Total != MaxAccountCountRoles || len(result.Roles) != MaxAccountCountRoles {
		t.Fatal("valid boundary", err)
	}
	if _, err = accountCounts(append(counts, storage.ManagedRoleCount{Role: "other", Count: 1})); !errors.Is(err, ErrAccountCountTooLarge) {
		t.Fatal("overflow not refused", err)
	}
}

func TestStaffDirectorySearch(t *testing.T) {
	query, err := ParseAccountQuery("listManagedUsers", "q=Петренко", false)
	if err != nil || query.Search != "Петренко" {
		t.Fatalf("query: %+v, %v", query, err)
	}
	if _, err := ParseAccountQuery("listManagedUsers", "q=%00", false); err == nil {
		t.Fatal("accepted control character")
	}
	if _, err := ParseAccountQuery("listManagedUsers", "q=petrenko", true); err == nil {
		t.Fatal("unexpected delegated parameter")
	}
}
