package httpserver

import "testing"

func TestAdminBarRunsOnlyWhereThePolicyAllowsScripts(t *testing.T) {
	for policy, want := range map[string]bool{
		"": true,
		"default-src 'self'; frame-ancestors 'none'":                         true,
		"default-src 'none'; frame-ancestors 'none'; form-action 'self'":     false,
		"default-src 'none'; script-src 'self'":                              true,
		"default-src 'self'; script-src 'none'":                              false,
		"default-src 'none'; style-src 'sha256-abc'; frame-ancestors 'none'": false,
		"Script-Src 'NONE'": false,
	} {
		if got := adminBarCanRun(policy); got != want {
			t.Errorf("adminBarCanRun(%q) = %v, want %v", policy, got, want)
		}
	}
}
