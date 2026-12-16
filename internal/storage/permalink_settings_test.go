package storage

import "testing"

func TestValidatePermalinkBases(t *testing.T) {
	if err := ValidatePermalinkBases(PermalinkBases{CategoryBase: "category", TagBase: "tag", SearchBase: "search", FeedBase: "feed"}); err != nil {
		t.Fatalf("valid bases rejected: %v", err)
	}
	if err := ValidatePermalinkBases(PermalinkBases{}); err != nil {
		t.Fatalf("empty bases rejected: %v", err)
	}
	for _, bad := range []PermalinkBases{
		{CategoryBase: "_pressprout"},
		{TagBase: "/tag"},
		{SearchBase: "admin"},
		{CategoryBase: "download"},
		{CategoryBase: "download/topics"},
		{TagBase: "theme-assets/tags"},
		{FeedBase: "api/feed"},
		{CategoryBase: "topics", TagBase: "topics"},
	} {
		if err := ValidatePermalinkBases(bad); err == nil {
			t.Fatalf("expected invalid bases %+v to fail", bad)
		}
	}
}
