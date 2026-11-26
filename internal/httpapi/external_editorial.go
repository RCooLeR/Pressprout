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
	"unicode/utf8"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/content"
	"pressprout/internal/downloads"
	"pressprout/internal/storage"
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
			externalEditorialScope: externalEditorialScope(c.Scope), ExpiresAt: c.ExpiresAt, Active: c.Active},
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
	if !p.Allows(access.Edit, status.Locale, status.ContentID) {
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
		var scope externalEditorialScope
		if !decode(w, r, &scope, 1024) {
			return
		}
		if scope.ShareArtwork {
			if !p.Allows(access.Operate, "", uuid.Nil) {
				imageJobFailure(w, storage.ErrImageJobForbidden)
				return
			}
			if a.imageGeneration == nil {
				imageGenerationDisabled(w)
				return
			}
		}
		connection, token, err := a.store.IssueEditorialMCP(r.Context(), binding, storage.EditorialMCPScope(scope))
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
		externalEditorialScope: externalEditorialScope(draft.Scope),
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
	if len(value) <= maxBytes {
		return value
	}
	for maxBytes > 0 && !utf8.RuneStart(value[maxBytes]) {
		maxBytes--
	}
	return value[:maxBytes]
}

func externalEditorialParagraphs(body json.RawMessage) ([]string, bool) {
	paragraphs := []string{}
	// Project validated native text. Raw import data and block metadata stay
	// inside the saved revision, even when the editor shares text.
	blocks, _, err := content.ParseBlocksRetainingOpaqueImages(body, func(uuid.UUID, json.RawMessage) bool { return true })
	if err != nil {
		return paragraphs, false
	}
	truncated := false
	add := func(value string) bool {
		if strings.TrimSpace(value) == "" {
			return true
		}
		if len(paragraphs) == 16 {
			return false
		}
		excerpt := externalEditorialTextLimit(value, 1024)
		truncated = truncated || len(excerpt) < len(value)
		paragraphs = append(paragraphs, excerpt)
		return true
	}
	for _, block := range blocks {
		switch block.Type {
		case "paragraph":
			if !add(block.Text) {
				return paragraphs, true
			}
		case "rich-text":
			for _, paragraph := range block.Paragraphs {
				var text strings.Builder
				for _, run := range paragraph.Runs {
					if run.Break {
						text.WriteByte('\n')
					} else {
						text.WriteString(run.Text)
					}
				}
				if !add(text.String()) {
					return paragraphs, true
				}
			}
		}
	}
	return paragraphs, truncated
}

func (a *API) externalEditorialMedia(w http.ResponseWriter, r *http.Request) {
	token, ok := externalEditorialBearer(w, r)
	if !ok {
		return
	}
	items, err := a.store.ListEditorialMCPImages(r.Context(), a.siteID, token, r.URL.Query().Get("prefix"), 12)
	if err != nil {
		externalEditorialFailure(w, err)
		return
	}
	if items == nil {
		items = []storage.AssistantImage{}
	}
	writeJSON(w, 200, struct {
		Items []storage.AssistantImage `json:"items"`
	}{Items: items})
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
