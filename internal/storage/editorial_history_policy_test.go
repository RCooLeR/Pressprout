package storage

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestHistoryPermissionsDoNotBroadenExistingGrants(t *testing.T) {
	now := time.Date(2032, 1, 1, 0, 0, 0, 0, time.UTC)
	// Reading drafts and their history comes with content, SEO or publishing;
	// saving article content needs content.
	for capability, save := range map[string]bool{"content": true, "seo": false, "publish": false} {
		policy, err := normalizePersonalKeyPolicy(PersonalKeyPolicy{Capabilities: []string{capability}, ExpiresAt: now.Add(time.Hour)}, now)
		if err != nil {
			t.Fatal(err)
		}
		if !policy.allows(PersonalKeyArticle) || !policy.allows(PersonalKeyHistory) || policy.allows(PersonalKeySave) != save {
			t.Fatalf("%s key reads or saves the wrong things", capability)
		}
	}
	policy, err := normalizePersonalKeyPolicy(PersonalKeyPolicy{Capabilities: []string{"forms"}, ExpiresAt: now.Add(time.Hour)}, now)
	if err != nil || policy.allows(PersonalKeyArticle) || policy.allows(PersonalKeyHistory) {
		t.Fatal("a forms key read drafts", err)
	}
	old, err := json.Marshal(EditorialMCPScope{ShareFullRead: true, ShareSave: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(old), "share_history") {
		t.Fatal("absent history changed old scope wire")
	}
	if validRemoteGrantScope(1, EditorialMCPScope{ShareText: true, ShareHistory: true}) || validRemoteGrantScope(2, EditorialMCPScope{ShareFullRead: true, ShareHistory: true}) {
		t.Fatal("old format accepted history")
	}
	history := EditorialMCPScope{ShareFullRead: true, ShareHistory: true}
	if remoteGrantFormat(history) != 3 || !validRemoteGrantScope(3, history) || remoteScopeAllowed(history, "article:full-read") || !remoteScopeAllowed(history, "article:full-read article:history") {
		t.Fatal("history consent was not explicit")
	}
	if validRemoteGrantScope(3, EditorialMCPScope{ShareHistory: true}) || remoteScopeAllowed(EditorialMCPScope{ShareHistory: true}, "article:history") {
		t.Fatal("history omitted full-read")
	}
}
