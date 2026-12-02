package storage

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestHistoryPermissionsDoNotBroadenExistingGrants(t *testing.T) {
	now := time.Date(2032, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, operations := range [][]string{{PersonalKeyArticle}, {PersonalKeyArticle, PersonalKeySave}, {PersonalKeyHistory}, {PersonalKeyArticle, PersonalKeySave, PersonalKeyHistory}} {
		policy, err := normalizePersonalKeyPolicy(PersonalKeyPolicy{Operations: operations, ExpiresAt: now.Add(time.Hour)}, now)
		if err != nil {
			t.Fatal(err)
		}
		hasHistory := false
		for _, operation := range operations {
			hasHistory = hasHistory || operation == PersonalKeyHistory
		}
		if policy.allows(PersonalKeyHistory) != hasHistory {
			t.Fatal("operation implicit")
		}
		if len(operations) == 1 && hasHistory && (policy.allows(PersonalKeyArticle) || policy.allows(PersonalKeySave)) {
			t.Fatal("history-only broadened")
		}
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
