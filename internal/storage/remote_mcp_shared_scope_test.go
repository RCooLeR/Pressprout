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
	reader := UserGrant{Role: "publisher"}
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
	for _, name := range []string{"remote_mcp_grants_chk_4", "CONSTRAINT_4", "remote_mcp_legacy_scopes"} {
		if !portableRemoteMCPConstraintName(name) {
			t.Fatal("portable owned constraint name denied")
		}
	}
	for _, name := range []string{"", "1check", "check.name", "check name", "check;name"} {
		if portableRemoteMCPConstraintName(name) {
			t.Fatal("nonportable migration identifier accepted")
		}
	}
}

func TestLegacyRemoteMCPScopeMetadataForms(t *testing.T) {
	for _, clause := range []string{"(share_text OR share_seo OR share_media)", "((0 <> " + string(rune(96)) + "share_text" + string(rune(96)) + ") or (0 <> share_seo) or (0 <> share_media))", "share_text <> 0 OR share_seo <> 0 OR share_media <> 0"} {
		if !legacyRemoteMCPScopeClause(clause) {
			t.Fatal("owned engine expression refused")
		}
	}
	for _, clause := range []string{"share_text OR share_seo", "share_text AND share_seo OR share_media", "share_text OR share_seo OR share_media OR TRUE", "NOT (share_text OR share_seo OR share_media)", "0=share_text OR 0=share_seo OR 0=share_media"} {
		if legacyRemoteMCPScopeClause(clause) {
			t.Fatal("different CHECK expression accepted")
		}
	}
}
