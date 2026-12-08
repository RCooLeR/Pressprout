package httpapi

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/editorialai"
)

const insertionsRoute = "POST /api/v1/content/{id}/ai-insertions"

type blockProposer interface {
	ProposeInsertions(context.Context, editorialai.CompositionInput) ([]editorialai.CompositionBlock, error)
}

func (a *API) aiInsertions(w http.ResponseWriter, r *http.Request, p access.Principal) {
	status, ok := a.assistantDraft(w, r, p)
	if !ok {
		return
	}
	if a.blockProposer == nil {
		problem(w, http.StatusForbidden, "forbidden", "Block suggestions are unavailable for this account.")
		return
	}
	var request struct {
		writingGuideSelection
		Brief string `json:"brief"`
	}
	if !decode(w, r, &request, 32<<10) {
		return
	}
	input := editorialai.CompositionInput{Locale: status.Locale, Brief: request.Brief}
	if editorialai.ValidateCompositionInput(input) != nil {
		problem(w, http.StatusUnprocessableEntity, "invalid_brief", "Enter a brief of up to 4096 UTF-8 bytes.")
		return
	}
	release := a.reserveAssistant(w)
	if release == nil {
		return
	}
	defer release()
	if input.WritingGuide, ok = a.selectedWritingGuide(w, r, status.Locale, request.writingGuideSelection); !ok {
		return
	}
	// The insertion boundary belongs to the editor's working copy. A model
	// supplies ordered text, without access to the draft or its block IDs.
	providerCtx := a.beginAssistantTrace(r.Context(), diagnostics.AssistantProposeBlocks)
	blocks, err := a.blockProposer.ProposeInsertions(providerCtx, input)
	if err == nil {
		err = editorialai.ValidateProposedBlocks(blocks)
	}
	if !a.assistantResult(w, r, providerCtx, p, diagnostics.AssistantProposeBlocks, err, slog.String("content_id", status.ContentID.String()), slog.Int64("revision", status.DraftRevision)) {
		return
	}
	if _, ok := a.recheckAssistantDraft(w, r); !ok {
		return
	}
	if _, ok := a.selectedWritingGuide(w, r, status.Locale, request.writingGuideSelection); !ok {
		return
	}
	w.Header().Set("ETag", versionTag(status.Version))
	writeJSON(w, http.StatusOK, map[string]any{"revision": status.DraftRevision, "blocks": blocks})
}
