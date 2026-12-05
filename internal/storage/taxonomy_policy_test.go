package storage

import (
	"testing"
	"time"
)

func TestTaxonomyPersonalKeyScopePolicy(t *testing.T) {
	now := time.Now()
	base := PersonalKeyPolicy{Capabilities: keyCapabilities([]string{"listTaxonomyTerms"}), ExpiresAt: now.Add(time.Hour)}
	for _, locale := range []string{"", "en"} {
		p := base
		p.Locale = locale
		if _, err := normalizePersonalKeyPolicy(p, now); err != nil {
			t.Fatalf("valid language %q rejected: %v", locale, err)
		}
	}
}
func TestTaxonomyOperationEligibility(t *testing.T) {
	if !AllowsOperation(UserGrant{Role: "editor", Locale: "en"}, "listTaxonomyTerms") {
		t.Fatal("locale editor denied")
	}
}
