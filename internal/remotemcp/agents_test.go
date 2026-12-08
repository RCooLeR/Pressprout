package remotemcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPersonalKeysReachOnlyReadsAndDrafts(t *testing.T) {
	for _, id := range []string{"publish", "unpublish", "schedule", "cancelSchedule", "trashArticle", "restoreTrashedArticle", "setGeneralSettings", "saveNavigationMenu", "deleteTaxonomyTerm", "moderateDiscussion", "createManagedUserRole", "exportAnalytics", "setMediaTexts"} {
		if keyMCPOperation(id) {
			t.Fatalf("a personal key may run %s over MCP", id)
		}
	}
	for _, id := range []string{"listArticles", "getAnalyticsSummary", "createDraft", "createTranslation", "restoreRevision", "saveEditorialSEO", "requestEditorialReview", "appendEditorialReviewComment"} {
		if !keyMCPOperation(id) {
			t.Fatalf("a personal key may not run %s over MCP", id)
		}
	}
	key := caller{Key: storage.EditorialAuthority{Kind: storage.EditorialPersonalKey}}
	if _, err := (&Server{}).operation(context.Background(), key, "publish"); err == nil {
		t.Fatal("a personal key prepared a publication")
	}
}

func TestApprovalRequestsValidateTheOperationArguments(t *testing.T) {
	id := uuid.New()
	valid := map[string]string{
		"publish":        `{"content_id":"` + id.String() + `","if_match":"\"3\"","revision":2,"path":"/a","visibility":"public"}`,
		"unpublish":      `{"content_id":"` + id.String() + `","if_match":"\"3\""}`,
		"cancelSchedule": `{"content_id":"` + id.String() + `","expected_generation":4}`,
		"trashArticle":   `{"content_id":"` + id.String() + `","if_match":"\"3\""}`,
	}
	for op, raw := range valid {
		got, err := approvalContent(op, []byte(raw))
		if err != nil || got != id {
			t.Fatalf("%s: %v %v", op, got, err)
		}
	}
	for op, raw := range map[string]string{
		"publish":      `{"content_id":"` + id.String() + `","if_match":"\"3\""}`,
		"unpublish":    `{"content_id":"` + id.String() + `","if_match":"\"3\"","extra":1}`,
		"trashArticle": `{"content_id":"not-a-uuid","if_match":"\"3\""}`,
		"createDraft":  `{}`,
	} {
		if _, err := approvalContent(op, []byte(raw)); err == nil {
			t.Fatalf("%s accepted %s", op, raw)
		}
	}
	if _, err := (&Server{}).requestApproval(context.Background(), caller{Key: storage.EditorialAuthority{Kind: storage.EditorialPersonalKey}}, "publish", []byte(valid["publish"])); err != nil {
		t.Fatal(err)
	}
}

func TestOutboundFetchesReachOnlyPublicAddresses(t *testing.T) {
	for _, address := range []string{"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", "0.0.0.0", "::1", "fc00::1", "fe80::1", "::ffff:127.0.0.1", "192.0.2.10", "224.0.0.1"} {
		if publicIP(netip.MustParseAddr(address)) {
			t.Fatalf("%s counted as public", address)
		}
	}
	for _, address := range []string{"8.8.8.8", "1.1.1.1", "2606:4700:4700::1111"} {
		if !publicIP(netip.MustParseAddr(address)) {
			t.Fatalf("%s counted as private", address)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{}")) }))
	defer server.Close()
	if _, _, err := fetchPublic(context.Background(), publicClient(5*time.Second), server.URL, 1024, "*/*"); err == nil {
		t.Fatal("a loopback address was fetched")
	}
}
