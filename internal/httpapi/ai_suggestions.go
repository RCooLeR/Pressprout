package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"pressprout/internal/access"
	"pressprout/internal/content"
	"pressprout/internal/diagnostics"
	"pressprout/internal/editorialai"
	"pressprout/internal/storage"
)

const (
	assistantRoute = "POST /api/v1/content/{id}/ai-suggestions"
	// Leave time to recheck the session and revision and write the response
	// after the local model's own deadline expires.
	assistantRequestTimeout = editorialai.InferenceTimeout + 5*time.Second
)

// TextAssistant proposes replacements for selected fields of a single draft.
// The adapter has no store, session or publication authority.
type TextAssistant interface {
	Suggest(context.Context, editorialai.Input) ([]editorialai.Change, error)
}

func assistantRoleSet(provider TextAssistant, roles []string) (map[access.Role]bool, error) {
	if provider == nil && len(roles) == 0 {
		return nil, nil
	}
	if provider == nil || len(roles) == 0 {
		return nil, errors.New("the editorial assistant requires a text provider and at least one explicit role")
	}
	allowed := make(map[access.Role]bool, len(roles))
	for _, name := range roles {
		role := access.Role(name)
		switch role {
		case access.Admin, access.Editor, access.Translator, access.Publisher:
		default:
			if !storage.IsCustomRole(name) {
				return nil, errors.New("invalid editorial assistant role")
			}
		}
		if allowed[role] {
			return nil, errors.New("duplicate editorial assistant role")
		}
		allowed[role] = true
	}
	return allowed, nil
}

func (a *API) canUseAssistant(p access.Principal) bool {
	return a.assistantRoles[p.Role] && p.Allows(access.Edit, p.Locale, p.ContentID) && p.Allows(access.ReadDraft, p.Locale, p.ContentID)
}

// All editorial text tools use the same two slots. Reserve one before loading a
// draft or running inference, and release it on every early return.
func (a *API) reserveAssistant(w http.ResponseWriter) (release func()) {
	select {
	case a.assistantSlots <- struct{}{}:
	default:
		w.Header().Set("Retry-After", "5")
		problem(w, http.StatusTooManyRequests, "assistant_busy", "The editorial assistant is busy. Try again shortly.")
		return nil
	}
	release = func() { <-a.assistantSlots }
	err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(assistantRequestTimeout))
	if err != nil && !errors.Is(err, http.ErrNotSupported) {
		release()
		problem(w, http.StatusServiceUnavailable, "assistant_unavailable", "The editorial assistant is unavailable.")
		return nil
	}
	return release
}

func (a *API) beginAssistantTrace(ctx context.Context, operation diagnostics.AssistantOperation) context.Context {
	if a.traces == nil || a.traceEvery == 0 || (a.traceEvery > 1 && a.assistantRequests.Add(1)%a.traceEvery != 0) {
		return ctx
	}
	return a.traces.BeginAssistant(ctx, a.siteID, operation)
}

// Model output and errors can include private draft text. Only record fixed
// operation names, outcomes and internal identifiers supplied by the caller.
func (a *API) assistantResult(w http.ResponseWriter, r *http.Request, providerCtx context.Context, p access.Principal, operation diagnostics.AssistantOperation, err error, scope ...slog.Attr) bool {
	a.traces.FinishAssistant(providerCtx, err)
	outcome := "proposed"
	if err != nil {
		outcome = "provider_error"
	}
	attrs := []slog.Attr{slog.String("site_id", a.siteID.String()), slog.String("user_id", p.UserID.String()),
		slog.String("operation", string(operation)), slog.String("outcome", outcome)}
	slog.LogAttrs(r.Context(), slog.LevelInfo, "editorial assistant request", append(attrs, scope...)...)
	if err == nil {
		return true
	}
	if errors.Is(err, context.DeadlineExceeded) {
		problem(w, http.StatusGatewayTimeout, "assistant_timeout", "The editorial assistant timed out.")
	} else {
		problem(w, http.StatusBadGateway, "assistant_unavailable", "The editorial assistant could not produce a valid suggestion.")
	}
	return false
}

func (a *API) assistantDraft(w http.ResponseWriter, r *http.Request, p access.Principal) (storage.ContentStatus, bool) {
	if !a.canUseAssistant(p) {
		problem(w, http.StatusForbidden, "forbidden", "Editorial assistance is unavailable for this account.")
		return storage.ContentStatus{}, false
	}
	status, ok := a.target(w, r, p)
	if !ok {
		return status, false
	}
	if !p.Allows(access.Edit, status.Locale, status.ContentID) {
		problem(w, http.StatusForbidden, "forbidden", "Draft editing access is required.")
		return status, false
	}
	return status, condition(w, r, status.Version)
}

// Inference can outlive a sign-out, grant change or concurrent save. Every
// saved-draft assistant rechecks both authorization and the original If-Match.
func (a *API) recheckAssistantDraft(w http.ResponseWriter, r *http.Request) (access.Principal, bool) {
	current, err := a.requestPrincipal(r)
	if err != nil {
		failure(w, err)
		return current, false
	}
	_, ok := a.assistantDraft(w, r, current)
	return current, ok
}

func (a *API) aiSuggestions(w http.ResponseWriter, r *http.Request, p access.Principal) {
	status, ok := a.assistantDraft(w, r, p)
	if !ok {
		return
	}
	var request struct {
		writingGuideSelection
		Brief  string   `json:"brief"`
		Fields []string `json:"fields"`
	}
	if !decode(w, r, &request, 32<<10) {
		return
	}
	if len(request.Fields) == 0 || len(request.Fields) > 8 {
		failure(w, storage.ErrInvalid)
		return
	}
	release := a.reserveAssistant(w)
	if release == nil {
		return
	}
	defer release()
	needBody := len(request.Fields) != 1 || request.Fields[0] != "title"
	title, body, err := a.store.RevisionText(r.Context(), a.siteID, status.ContentID, status.DraftRevision, needBody)
	if err != nil {
		failure(w, err)
		return
	}
	fields, ok := content.SelectDraftText(title, body, request.Fields)
	input := editorialai.Input{Locale: status.Locale, Brief: request.Brief, Fields: fields}
	if !ok || editorialai.ValidateInput(input) != nil {
		problem(w, http.StatusUnprocessableEntity, "invalid_selection", "Choose supported saved text fields and a brief within the size limits.")
		return
	}
	if input.WritingGuide, ok = a.selectedWritingGuide(w, r, status.Locale, request.writingGuideSelection); !ok {
		return
	}
	providerCtx := a.beginAssistantTrace(r.Context(), diagnostics.AssistantSuggest)
	changes, err := a.textAssistant.Suggest(providerCtx, input)
	if err == nil {
		changes = editorialai.PreserveRichTextBoundaries(input, changes)
		err = editorialai.ValidateChanges(input, changes)
	}
	if !a.assistantResult(w, r, providerCtx, p, diagnostics.AssistantSuggest, err, slog.String("content_id", status.ContentID.String()), slog.Int64("revision", status.DraftRevision)) {
		return
	}
	if _, ok := a.recheckAssistantDraft(w, r); !ok {
		return
	}
	if _, ok := a.selectedWritingGuide(w, r, status.Locale, request.writingGuideSelection); !ok {
		return
	}
	if changes == nil {
		changes = []editorialai.Change{}
	}
	w.Header().Set("ETag", versionTag(status.Version))
	writeJSON(w, http.StatusOK, map[string]any{"revision": status.DraftRevision, "changes": changes})
}
