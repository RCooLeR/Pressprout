package httpapi

import (
	"slices"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/operationcatalog"
)

func TestConsentOperationCatalogContracts(t *testing.T) {
	catalog, err := OperationCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		id, method, path string
		write            bool
	}{
		{"getConsentSettings", "GET", "/consent/settings", false},
		{"setConsentSettings", "PUT", "/consent/settings", true},
		{"getConsentPolicies", "GET", "/consent/policies", false},
		{"getConsentReceipts", "GET", "/consent/receipts", false},
	} {
		t.Run(test.id, func(t *testing.T) {
			op, ok := catalog.ByID(test.id)
			if !ok {
				t.Fatal("consent operation missing")
			}
			m := op.Metadata
			if op.Method != test.method || op.Path != test.path || m.Version != 1 || m.Domain != "consent" || m.Credential != operationcatalog.CookieOrPersonalKey || m.Scope != "site" || m.Registration != operationcatalog.BaseRegistration || m.MachineHTTP != operationcatalog.PersonalKey || m.AdminMCP != operationcatalog.RemoteOAuth {
				t.Fatalf("incorrect consent authority declaration: %+v", op)
			}
			if test.write {
				if m.Replay != "conditional_version" || !slices.Contains(m.Preconditions, "if_match") || !slices.Contains(m.Preconditions, "admin_origin") {
					t.Fatalf("missing version/origin precondition: %+v", m)
				}
			} else if m.Replay != "read_again" {
				t.Fatalf("incorrect read replay: %+v", m)
			}
		})
	}
}
