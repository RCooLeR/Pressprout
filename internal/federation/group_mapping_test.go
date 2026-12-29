package federation

import (
	"slices"
	"testing"
)

func TestGroupMappingValidationAndResolution(t *testing.T) {
	cfg := GroupMappingConfig{
		GroupsClaim:          "groups",
		GroupRoles:           map[string]string{"cms-editors": "editor", "cms-reviewers": "reviewer"},
		AutoProvisionDomains: []string{"example.org", "sub.example.net"},
		DefaultRole:          "viewer",
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected valid config, got %v", err)
	}
	if got := cfg.ResolveRoles([]string{"cms-reviewers", "unknown", "cms-editors"}); !slices.Equal(got, []string{"editor", "reviewer"}) {
		t.Fatalf("unexpected resolved roles: %v", got)
	}
	if got := cfg.ResolveRoles([]string{"unrelated"}); !slices.Equal(got, []string{"viewer"}) {
		t.Fatalf("expected fallback default role, got %v", got)
	}
	if got := cfg.ResolveGroupRoles([]string{"unrelated"}); len(got) != 0 {
		t.Fatalf("expected empty group roles without default fallback, got %v", got)
	}
	if !cfg.DomainAllowed("Alice@Example.ORG", true) {
		t.Fatal("expected verified allowed domain to pass")
	}
	if cfg.DomainAllowed("alice@example.org", false) {
		t.Fatal("unverified email must never pass DomainAllowed")
	}
	if cfg.DomainAllowed("alice@evil.org", true) {
		t.Fatal("unlisted domain must never pass DomainAllowed")
	}

	// Claim extraction formats: []any, []string, comma-delimited, and single space-containing group name.
	for _, tc := range []struct {
		raw  any
		want []string
	}{
		{[]any{"cms-editors", 123, "cms-reviewers"}, []string{"cms-editors", "cms-reviewers"}},
		{[]string{"a", "b"}, []string{"a", "b"}},
		{"a, b, c", []string{"a", "b", "c"}},
		{"ReadOnly Admins", []string{"ReadOnly Admins"}},
	} {
		got := ExtractClaimStrings(map[string]any{"groups": tc.raw}, "groups")
		if !slices.Equal(got, tc.want) {
			t.Fatalf("ExtractClaimStrings(%#v) = %v, want %v", tc.raw, got, tc.want)
		}
	}

	// Custom roles are valid; locale- or garden-scoped built-ins are rejected.
	if err := (GroupMappingConfig{GroupsClaim: "groups", GroupRoles: map[string]string{"g": "custom:editorial-lead"}}).Validate(); err != nil {
		t.Fatalf("expected custom role to pass validation, got %v", err)
	}

	// Invalid configs must fail validation.
	for _, bad := range []GroupMappingConfig{
		{GroupRoles: map[string]string{"g": "editor"}}, // missing groups_claim
		{GroupsClaim: "groups", GroupRoles: map[string]string{"g": "BAD ROLE!"}},
		{GroupsClaim: "groups", GroupRoles: map[string]string{"g": "translator"}},
		{GroupsClaim: "groups", GroupRoles: map[string]string{"g": "garden_admin"}},
		{AutoProvisionDomains: []string{"not a domain"}, DefaultRole: "viewer"},
		{AutoProvisionDomains: []string{"example.org"}}, // no roles or default_role
	} {
		if err := bad.Validate(); err == nil {
			t.Fatalf("expected invalid config error for %+v", bad)
		}
	}
}
