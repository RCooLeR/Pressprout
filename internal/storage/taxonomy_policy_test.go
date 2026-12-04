package storage

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestTaxonomyPersonalKeyScopePolicy(t *testing.T) {
	now := time.Now()
	id := uuid.New()
	base := PersonalKeyPolicy{Operations: []string{"listTaxonomyTerms"}, ExpiresAt: now.Add(time.Hour)}
	for _, scope := range []PersonalKeyScope{{}, {Locale: "en"}} {
		p := base
		p.Scope = scope
		if _, err := normalizePersonalKeyPolicy(p, now); err != nil {
			t.Fatalf("valid scope rejected: %v", err)
		}
	}
	for _, scope := range []PersonalKeyScope{{TypeID: &id}, {ContentID: &id}, {Locale: "en", TypeID: &id}} {
		p := base
		p.Scope = scope
		if _, err := normalizePersonalKeyPolicy(p, now); err == nil {
			t.Fatal("type/article-restricted taxonomy grant accepted")
		}
	}
}
func TestTaxonomyOperationEligibility(t *testing.T) {
	if !AllowsPerCallOperation(UserGrant{Role: "editor", Locale: "en"}, "listTaxonomyTerms") {
		t.Fatal("locale editor denied")
	}
	if AllowsPerCallOperation(UserGrant{Role: "editor", Locale: "en", ObjectID: uuid.New()}, "listTaxonomyTerms") {
		t.Fatal("article-restricted editor allowed")
	}
}
