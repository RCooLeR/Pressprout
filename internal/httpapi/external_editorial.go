package httpapi

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/editorialmcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const (
	externalEditorialPath = "/api/v1/external-editorial"
	externalEditorialDesk = "/api/v1/content/{id}/external-editorial"
)

type externalEditorialScope struct {
	ShareText    bool `json:"share_text"`
	ShareSEO     bool `json:"share_seo"`
	ShareMedia   bool `json:"share_media"`
	ShareArtwork bool `json:"share_artwork,omitempty"`
}

func externalScopeView(scope storage.EditorialMCPScope) externalEditorialScope {
	return externalEditorialScope{ShareText: scope.ShareText, ShareSEO: scope.ShareSEO, ShareMedia: scope.ShareMedia, ShareArtwork: scope.ShareArtwork}
}
func (scope externalEditorialScope) storageScope() storage.EditorialMCPScope {
	return storage.EditorialMCPScope{ShareText: scope.ShareText, ShareSEO: scope.ShareSEO, ShareMedia: scope.ShareMedia, ShareArtwork: scope.ShareArtwork}
}

type externalEditorialIssue struct {
	externalEditorialScope
	ExpectedID      uuid.UUID `json:"expected_id"`
	DiscardProposal bool      `json:"discard_proposal"`
}

type externalEditorialGrant struct {
	ID        uuid.UUID `json:"id"`
	ContentID uuid.UUID `json:"content_id"`
	Version   int64     `json:"version"`
	Revision  int64     `json:"revision"`
	externalEditorialScope
	ExpiresAt time.Time `json:"expires_at"`
	Active    bool      `json:"active"`
}

type externalEditorialProposal struct {
	Paragraph              *string                        `json:"paragraph,omitempty"`
	SEODescription         *string                        `json:"seo_description,omitempty"`
	FeaturedImageVersionID *uuid.UUID                     `json:"featured_image_version_id,omitempty"`
	ArtworkBrief           *storage.EditorialArtworkBrief `json:"artwork_brief,omitempty"`
}

type externalEditorialDeskState struct {
	Grant            *externalEditorialGrant    `json:"grant"`
	Proposal         *externalEditorialProposal `json:"proposal"`
	Token            string                     `json:"token,omitempty"`
	CoverUnavailable bool                       `json:"cover_unavailable,omitempty"`
	ArtworkDecision  string                     `json:"artwork_decision,omitempty"`
}

func (a *API) registerExternalEditorial() {
	a.mux.HandleFunc("GET "+externalEditorialDesk, a.auth(a.externalEditorialDesk))
	a.mux.HandleFunc("POST "+externalEditorialDesk, a.auth(a.externalEditorialDesk))
	a.mux.HandleFunc("DELETE "+externalEditorialDesk, a.auth(a.externalEditorialDesk))
	a.mux.HandleFunc("GET "+externalEditorialDesk+"/{connection}/covers/{version}/preview", a.auth(a.externalEditorialCoverPreview))
	a.mux.HandleFunc("POST "+externalEditorialDesk+"/{connection}/artwork/approve", a.auth(a.approveExternalEditorialArtwork))
	a.mux.HandleFunc("POST "+externalEditorialDesk+"/{connection}/artwork/dismiss", a.auth(a.dismissExternalEditorialArtwork))
	a.mux.HandleFunc("GET "+externalEditorialPath+"/draft", a.externalEditorialDraft)
	a.mux.HandleFunc("GET "+externalEditorialPath+"/media", a.externalEditorialMedia)
	a.mux.HandleFunc("POST "+externalEditorialPath+"/proposal", a.submitExternalEditorialProposal)
}

func isExternalEditorialBearerPath(path string) bool {
	switch path {
	case externalEditorialPath + "/draft", externalEditorialPath + "/media", externalEditorialPath + "/proposal":
		return true
	default:
		return false
	}
}

func externalEditorialDeskView(c storage.EditorialMCPConnection, token string) externalEditorialDeskState {
	view := externalEditorialDeskState{
		Grant: &externalEditorialGrant{ID: c.ID, ContentID: c.ContentID, Version: c.Version, Revision: c.DraftRevision,
			externalEditorialScope: externalScopeView(c.Scope), ExpiresAt: c.ExpiresAt, Active: c.Active},
		Token:            token,
		CoverUnavailable: c.CoverUnavailable,
		ArtworkDecision:  c.ArtworkDecision,
	}
	if c.Proposal != nil {
		proposal := externalEditorialProposal(*c.Proposal)
		view.Proposal = &proposal
	}
	return view
}

func (a *API) externalEditorialBinding(w http.ResponseWriter, r *http.Request, p access.Principal) (storage.EditorialMCPBinding, bool) {
	status, ok := a.target(w, r, p)
	if !ok {
		return storage.EditorialMCPBinding{}, false
	}
	if !p.Access.Item(access.Content, storage.Target{Locale: status.Locale}) {
		problem(w, 403, "forbidden", "Draft editing access is required.")
		return storage.EditorialMCPBinding{}, false
	}
	cookie, err := r.Cookie(a.cookie)
	if err != nil {
		failure(w, access.ErrCredentials)
		return storage.EditorialMCPBinding{}, false
	}
	// The cookie was authenticated by auth. Bind to the same immutable
	// session digest that the identity service uses for revocation.
	session, err := base64.RawURLEncoding.Strict().DecodeString(cookie.Value)
	if err != nil || len(session) != sha256.Size {
		failure(w, access.ErrCredentials)
		return storage.EditorialMCPBinding{}, false
	}
	return storage.EditorialMCPBinding{
		SiteID: a.siteID, ActorID: p.UserID, ContentID: status.ContentID,
		SessionDigest: sha256.Sum256(session), Version: status.Version, DraftRevision: status.DraftRevision,
	}, true
}

func (a *API) externalEditorialDesk(w http.ResponseWriter, r *http.Request, p access.Principal) {
	binding, ok := a.externalEditorialBinding(w, r, p)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		connection, err := a.store.InspectEditorialMCP(r.Context(), binding)
		if errors.Is(err, storage.ErrNotFound) {
			writeJSON(w, 200, externalEditorialDeskState{})
			return
		}
		if err != nil {
			failure(w, err)
			return
		}
		writeJSON(w, 200, externalEditorialDeskView(connection, ""))
	case http.MethodPost:
		if !condition(w, r, binding.Version) {
			return
		}
		var scope externalEditorialIssue
		if !decode(w, r, &scope, 1024) {
			return
		}
		if scope.ShareArtwork {
			if !p.Access.Place(access.Media, storage.Place{}) {
				imageJobFailure(w, storage.ErrImageJobForbidden)
				return
			}
			if a.imageGeneration == nil {
				imageGenerationDisabled(w)
				return
			}
		}
		connection, token, err := a.store.ReplaceEditorialMCP(r.Context(), binding, scope.storageScope(), scope.ExpectedID, scope.DiscardProposal)
		if err != nil {
			failure(w, err)
			return
		}
		writeJSON(w, 201, externalEditorialDeskView(connection, token))
	case http.MethodDelete:
		ids := r.URL.Query()["id"]
		if len(ids) != 1 {
			failure(w, storage.ErrInvalid)
			return
		}
		id, err := uuid.Parse(ids[0])
		if err != nil || id == uuid.Nil || id.String() != ids[0] {
			failure(w, storage.ErrInvalid)
			return
		}
		if err := a.store.RevokeEditorialMCP(r.Context(), binding, id); err != nil {
			failure(w, err)
			return
		}
		w.WriteHeader(204)
	}
}

func (a *API) externalEditorialCoverPreview(w http.ResponseWriter, r *http.Request, p access.Principal) {
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	binding, ok := a.externalEditorialBinding(w, r, p)
	if !ok {
		return
	}
	connection, connectionErr := uuid.Parse(r.PathValue("connection"))
	version, versionErr := uuid.Parse(r.PathValue("version"))
	if connectionErr != nil || versionErr != nil || connection == uuid.Nil || version == uuid.Nil ||
		connection.String() != r.PathValue("connection") || version.String() != r.PathValue("version") {
		failure(w, storage.ErrNotFound)
		return
	}
	rendition, err := a.store.EditorialMCPProposedCover(r.Context(), binding, connection, version)
	if err != nil {
		failure(w, err)
		return
	}
	if a.privateFilesDir == "" {
		problem(w, http.StatusServiceUnavailable, "media-store", "Private file storage is not configured.")
		return
	}
	downloads.ServePrivateFeaturedRendition(w, r, a.privateFilesDir, rendition)
}

func externalEditorialUnauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	problem(w, 401, "external-editorial-credentials", "Supply an active external editorial bearer token.")
}

func externalEditorialBearer(w http.ResponseWriter, r *http.Request) (string, bool) {
	headers := r.Header.Values("Authorization")
	if len(headers) == 1 {
		scheme, token, _ := strings.Cut(headers[0], " ")
		if strings.EqualFold(scheme, "Bearer") && len(token) == base64.RawURLEncoding.EncodedLen(sha256.Size) {
			if raw, err := base64.RawURLEncoding.Strict().DecodeString(token); err == nil && len(raw) == sha256.Size {
				return token, true
			}
		}
	}
	externalEditorialUnauthorized(w)
	return "", false
}

func externalEditorialFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, storage.ErrNotFound):
		externalEditorialUnauthorized(w)
	case errors.Is(err, storage.ErrEditorialMCPScope):
		problem(w, 403, "external-editorial-scope", "The editor did not share this field.")
	default:
		failure(w, err)
	}
}

func (a *API) externalEditorialDraft(w http.ResponseWriter, r *http.Request) {
	token, ok := externalEditorialBearer(w, r)
	if !ok {
		return
	}
	if views, present := r.URL.Query()["view"]; present {
		if len(views) != 1 || views[0] != "permissions" {
			problem(w, http.StatusBadRequest, "external-editorial-view", "Omit view to read the draft or select permissions.")
			return
		}
		scope, err := a.store.EditorialMCPPermissions(r.Context(), a.siteID, token)
		if err != nil {
			externalEditorialFailure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, scope)
		return
	}
	draft, err := a.store.ReadEditorialMCP(r.Context(), a.siteID, token)
	if err != nil {
		externalEditorialFailure(w, err)
		return
	}
	response := struct {
		ContentID uuid.UUID `json:"content_id"`
		Locale    string    `json:"locale"`
		Version   int64     `json:"version"`
		Revision  int64     `json:"revision"`
		externalEditorialScope
		Title          *string   `json:"title,omitempty"`
		Paragraphs     *[]string `json:"paragraphs,omitempty"`
		SEODescription *string   `json:"seo_description,omitempty"`
		TextTruncated  bool      `json:"text_truncated"`
	}{
		ContentID: draft.ContentID, Locale: draft.Locale, Version: draft.Version, Revision: draft.DraftRevision,
		externalEditorialScope: externalScopeView(draft.Scope),
	}
	if draft.Scope.ShareText {
		title := externalEditorialTextLimit(draft.Title, 1024)
		paragraphs, truncated := externalEditorialParagraphs(draft.Body)
		response.Title = &title
		response.Paragraphs = &paragraphs
		response.TextTruncated = truncated || len(title) < len(draft.Title)
	}
	if draft.Scope.ShareSEO {
		response.SEODescription = &draft.SEODescription
	}
	writeJSON(w, 200, response)
}

func externalEditorialTextLimit(value string, maxBytes int) string {
	return editorialmcp.TextLimit(value, maxBytes)
}
func externalEditorialParagraphs(body json.RawMessage) ([]string, bool) {
	return editorialmcp.Paragraphs(body)
}

func (a *API) externalEditorialMedia(w http.ResponseWriter, r *http.Request) {
	token, ok := externalEditorialBearer(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	page, err := a.store.EditorialMCPImagePage(r.Context(), a.siteID, token, query.Get("prefix"), query.Get("cursor"), 12)
	if err != nil {
		externalEditorialFailure(w, err)
		return
	}
	writeJSON(w, 200, page)
}

func (a *API) submitExternalEditorialProposal(w http.ResponseWriter, r *http.Request) {
	token, ok := externalEditorialBearer(w, r)
	if !ok {
		return
	}
	var in struct {
		Paragraph              *string         `json:"paragraph"`
		SEODescription         *string         `json:"seo_description"`
		FeaturedImageVersionID *uuid.UUID      `json:"featured_image_version_id"`
		ArtworkBrief           json.RawMessage `json:"artwork_brief"`
	}
	if !decode(w, r, &in, 32<<10) {
		return
	}
	proposed := storage.EditorialMCPProposal{
		Paragraph: in.Paragraph, SEODescription: in.SEODescription, FeaturedImageVersionID: in.FeaturedImageVersionID,
	}
	if len(in.ArtworkBrief) != 0 {
		err := jsonv2.Unmarshal(in.ArtworkBrief, &proposed.ArtworkBrief, jsonv2.RejectUnknownMembers(true))
		if err != nil || proposed.ArtworkBrief == nil {
			problem(w, http.StatusBadRequest, "json", "Send an artwork brief object with known fields.")
			return
		}
	}
	connection, err := a.store.SubmitEditorialMCP(r.Context(), a.siteID, token, proposed)
	if err != nil {
		externalEditorialFailure(w, err)
		return
	}
	writeJSON(w, 202, struct {
		ID     uuid.UUID `json:"id"`
		Status string    `json:"status"`
	}{ID: connection.ID, Status: "held_for_desk"})
}
