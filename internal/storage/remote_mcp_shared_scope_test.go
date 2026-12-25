package storage

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestRemoteMCPSharedScopeContract(t *testing.T) {
	full := EditorialMCPScope{ShareFullRead: true}
	save := EditorialMCPScope{ShareFullRead: true, ShareSave: true}
	if !remoteScopeAllowed(full, "article:full-read") || !remoteScopeAllowed(save, "article:full-read article:save") {
		t.Fatal("explicit native consent denied")
	}
	for _, scope := range []EditorialMCPScope{{ShareSave: true}, {ShareArtwork: true}, save} {
		if remoteScopeAllowed(scope, "article:full-read") {
			t.Fatal("unrequested privilege accepted")
		}
	}
	if !validRemoteGrantScope(1, EditorialMCPScope{ShareSEO: true}) || validRemoteGrantScope(1, full) || !validRemoteGrantScope(2, save) || validRemoteGrantScope(2, EditorialMCPScope{ShareText: true}) {
		t.Fatal("grant format does not preserve legacy separation")
	}
	id := uuid.New()
	item := editorialMCPArticle{locale: "en", version: 1, revision: 1}
	reader := (UserGrant{Role: "publisher"}).Access()
	if !remoteScopeAllowsArticle(full, reader, item, id) || remoteScopeAllowsArticle(save, reader, item, id) || remoteScopeAllowsArticle(EditorialMCPScope{ShareText: true}, reader, item, id) {
		t.Fatal("native read and legacy edit policies conflated")
	}
	raw, err := json.Marshal(EditorialMCPScope{ShareText: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "share_full_read") || strings.Contains(string(raw), "share_save") {
		t.Fatal("legacy scope wire shape changed")
	}
	binding := EditorialMCPBinding{SiteID: uuid.New(), ActorID: uuid.New(), ContentID: uuid.New(), SessionDigest: [32]byte{1}, Version: 1, DraftRevision: 1}
	if _, _, err := (&Store{}).IssueEditorialMCP(t.Context(), binding, full); !errors.Is(err, ErrInvalid) {
		t.Fatal("local legacy issuer accepted native remote scope")
	}
}

func TestEditorialOAuthAuthorityIsExplicit(t *testing.T) {
	site := uuid.New()
	remote := RemoteMCPAuthority{SiteID: site, TokenDigest: [32]byte{1}, Configuration: [32]byte{2}, Generation: 1, Resource: "https://desk.example/mcp"}
	good := EditorialAuthority{Kind: EditorialOAuth, SiteID: site, OAuth: remote, Operation: PersonalKeyArticle}
	if !good.valid() {
		t.Fatal("explicit delegated authority rejected")
	}
	for _, change := range []func(*EditorialAuthority){func(a *EditorialAuthority) { a.ActorID = uuid.New() }, func(a *EditorialAuthority) { a.SessionDigest = [32]byte{1} }, func(a *EditorialAuthority) { a.KeyID = uuid.New() }, func(a *EditorialAuthority) { a.OAuth.TokenDigest = [32]byte{} }, func(a *EditorialAuthority) { a.SiteID = uuid.New() }, func(a *EditorialAuthority) { a.Operation = "publish" }} {
		bad := good
		change(&bad)
		if bad.valid() {
			t.Fatal("mixed or unsupported OAuth authority accepted")
		}
	}
}
