package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/storage"
)

// Exercise the predecessor's wire format before migration. A client holding an
// existing token must keep exactly the fields its translator chose to share.
func seedPreviousReleaseProposal(t *testing.T, previous string, engine storage.Engine, dsnFile, session string, article uuid.UUID) func(*storage.Store, storage.EditorialMCPBinding) {
	t.Helper()
	host := uuid.MustParse("019ac000-0000-7000-8000-000000000004")
	var issued struct {
		Token string
		Grant struct{ ID uuid.UUID }
	}
	const description = "Опис для перевірки оновлення"
	proposal := storage.EditorialMCPProposal{SEODescription: new(description)}
	if !t.Run("prior_binary_holds_editorial_proposal", func(t *testing.T) {
		call := releaseDesk(t, previous, engine, dsnFile, host, session, "--editorial-mcp")
		_, raw := call(http.MethodPost, "desk.example", "/api/v1/content/"+article.String()+"/external-editorial",
			`{"share_seo":true}`, `"2"`, "", http.StatusCreated)
		if json.Unmarshal(raw, &issued) != nil || issued.Token == "" || issued.Grant.ID == uuid.Nil {
			t.Fatal("prior executable did not issue the translator's article connection")
		}
		body, err := json.Marshal(proposal)
		if err != nil {
			t.Fatal(err)
		}
		call(http.MethodPost, "desk.example", "/api/v1/external-editorial/proposal", string(body), "", issued.Token, http.StatusAccepted)
	}) {
		t.FailNow()
	}
	return func(current *storage.Store, binding storage.EditorialMCPBinding) {
		t.Helper()
		ctx := t.Context()
		review, err := current.InspectEditorialMCP(ctx, binding)
		if err != nil || review.ID != issued.Grant.ID || !review.Active || review.Scope != (storage.EditorialMCPScope{ShareSEO: true}) ||
			review.ArtworkDecision != "" || review.Proposal == nil || review.Proposal.SEODescription == nil ||
			*review.Proposal.SEODescription != description || review.Proposal.ArtworkBrief != nil || review.Proposal.Paragraph != nil || review.Proposal.FeaturedImageVersionID != nil {
			t.Fatalf("upgrade changed the held proposal or its original scope: %v", err)
		}
		read, err := current.ReadEditorialMCP(ctx, binding.SiteID, issued.Token)
		if err != nil || read.Scope != review.Scope || read.Locale != "uk" || read.ID != review.ID {
			t.Fatalf("prior bearer lost access to the shared Ukrainian revision: %v", err)
		}
		if _, err := current.SubmitEditorialMCP(ctx, binding.SiteID, issued.Token, proposal); err != nil {
			t.Fatalf("retry of the prior submission failed after migration: %v", err)
		}
		art := storage.EditorialMCPProposal{ArtworkBrief: &storage.EditorialArtworkBrief{Brief: "Native oak leaf", Placement: "featured"}}
		if _, err := current.SubmitEditorialMCP(ctx, binding.SiteID, issued.Token, art); !errors.Is(err, storage.ErrEditorialMCPScope) {
			t.Fatalf("upgrade granted artwork permission to a search-only client: %v", err)
		}
		if _, err := current.ImageJob(ctx, binding.SiteID, review.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("migration created an unsolicited illustration job: %v", err)
		}
	}
}
