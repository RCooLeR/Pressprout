package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/remotemcp"
	"pressprout/internal/storage"
)

func (a *API) registerRemoteMCP() {
	a.mux.HandleFunc("GET /api/v1/remote-mcp/pending", a.auth(a.remoteMCPPending))
	a.mux.HandleFunc("POST /api/v1/remote-mcp/pending/approve", a.auth(a.remoteMCPApprove))
	a.mux.HandleFunc("POST /api/v1/remote-mcp/pending/deny", a.auth(a.remoteMCPDeny))
	a.mux.HandleFunc("GET /api/v1/remote-mcp/connections", a.auth(a.remoteMCPConnections))
	a.mux.HandleFunc("POST /api/v1/remote-mcp/connections/{id}/revoke", a.auth(a.remoteMCPRevoke))
}
func (a *API) remoteFlow(w http.ResponseWriter, r *http.Request) (storage.RemoteMCPPending, [32]byte, bool) {
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		problem(w, 400, "input", "Invalid request.")
		return storage.RemoteMCPPending{}, [32]byte{}, false
	}
	id, browser, err := remotemcp.FlowCookie(r, a.origin.Scheme == "https")
	if err != nil {
		problem(w, 404, "not-found", "The client request is unavailable.")
		return storage.RemoteMCPPending{}, browser, false
	}
	p, err := a.store.ReadRemoteMCPPending(r.Context(), a.siteID, id, browser, a.remoteMCP.Protocol.Fingerprint(), a.remoteMCP.Generation)
	if err != nil {
		problem(w, 404, "not-found", "The client request is unavailable.")
		return storage.RemoteMCPPending{}, browser, false
	}
	return p, browser, true
}
func (a *API) remoteMCPPending(w http.ResponseWriter, r *http.Request, principal access.Principal) {
	p, _, ok := a.remoteFlow(w, r)
	if !ok {
		return
	}
	client, ok := a.remoteMCP.Protocol.Client(p.ClientID)
	if !ok {
		problem(w, 404, "not-found", "The client request is unavailable.")
		return
	}
	cookie, err := r.Cookie(a.cookie)
	if err != nil {
		failure(w, access.ErrCredentials)
		return
	}
	digest, err := sessionDigest(cookie.Value)
	if err != nil {
		failure(w, err)
		return
	}
	if p.Kind == "site_operations" {
		authority, ok := a.draftAuthority(w, r, principal)
		if !ok {
			return
		}
		permissions, err := a.store.ReadRemoteMCPSiteConsentOperations(r.Context(), authority, p)
		if err != nil {
			failure(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"kind": "site_operations", "account": principal.Username, "review_context": remoteMCPReviewContext(digest, p.ID), "pending_id": p.ID, "client_name": client.Name, "client_id": client.ID, "redirect_uri": p.RedirectURI, "resource": p.Resource, "requested_scopes": strings.Split(p.RequestedScopes, " "), "requested_operations": permissions.Requested, "eligible_operations": permissions.Eligible, "expires_at": p.ExpiresAt})
		return
	}
	permissions, err := a.store.ReadRemoteMCPConsentPermissions(r.Context(), storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: a.siteID, ActorID: principal.UserID, SessionDigest: digest}, a.remoteMCP.Protocol.Fingerprint(), a.remoteMCP.Generation)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"can_share_legacy": permissions.CanShareLegacy, "can_full_read": permissions.CanFullRead, "can_save": permissions.CanSave, "can_history": permissions.CanHistory, "account": principal.Username, "review_context": remoteMCPReviewContext(digest, p.ID), "pending_id": p.ID, "client_name": client.Name, "client_id": client.ID, "redirect_uri": p.RedirectURI, "resource": p.Resource, "requested_scopes": strings.Split(p.RequestedScopes, " "), "expires_at": p.ExpiresAt})
}
func remoteMCPReviewContext(session [32]byte, pending uuid.UUID) string {
	mac := hmac.New(sha256.New, session[:])
	mac.Write([]byte("pressprout/remote-mcp/review/v1\x00"))
	mac.Write(pending[:])
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
func (a *API) matchesRemoteReview(r *http.Request, pending uuid.UUID, provided string) ([32]byte, bool) {
	cookie, err := r.Cookie(a.cookie)
	if err != nil {
		return [32]byte{}, false
	}
	digest, err := sessionDigest(cookie.Value)
	if err != nil {
		return [32]byte{}, false
	}
	expected := remoteMCPReviewContext(digest, pending)
	return digest, hmac.Equal([]byte(expected), []byte(provided))
}
func (a *API) remoteFlowRedirect(p storage.RemoteMCPPending, code string, denied bool) (string, error) {
	request := oauthserver.AuthorizationRequest{ClientID: p.ClientID, RedirectURI: p.RedirectURI, Resource: p.Resource}
	if p.State != nil {
		request.HasState = true
		request.State = *p.State
	}
	return a.remoteMCP.Protocol.AuthorizationResponse(request, code, denied)
}
func (a *API) clearRemoteFlow(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: remotemcp.FlowCookieName(a.origin.Scheme == "https"), Path: "/", HttpOnly: true, Secure: a.origin.Scheme == "https", SameSite: http.SameSiteLaxMode, MaxAge: -1})
}
func (a *API) remoteMCPApprove(w http.ResponseWriter, r *http.Request, p access.Principal) {
	pending, browser, ok := a.remoteFlow(w, r)
	if !ok {
		return
	}
	if pending.Kind == "site_operations" {
		a.remoteMCPSiteApprove(w, r, p, pending, browser)
		return
	}
	var in struct {
		PendingID     uuid.UUID `json:"pending_id"`
		ReviewContext string    `json:"review_context"`
		ContentID     uuid.UUID `json:"content_id"`
		Version       int64     `json:"version"`
		Revision      int64     `json:"revision"`
		Text          bool      `json:"text"`
		SEO           bool      `json:"seo"`
		Media         bool      `json:"media"`
		FullRead      bool      `json:"full_read"`
		Save          bool      `json:"save"`
		History       bool      `json:"history"`
	}
	if !decode(w, r, &in, 4096) {
		return
	}
	if in.PendingID != pending.ID {
		problem(w, 409, "conflict", "The client request changed. Review it again.")
		return
	}
	session, valid := a.matchesRemoteReview(r, pending.ID, in.ReviewContext)
	if !valid {
		problem(w, 409, "conflict", "The account or client request changed. Review it again.")
		return
	}
	code, digest, err := oauthserver.NewSecret(nil)
	if err != nil {
		failure(w, err)
		return
	}
	_, err = a.store.ApproveRemoteMCP(r.Context(), storage.RemoteMCPApproval{SiteID: a.siteID, PendingID: pending.ID, ActorID: p.UserID, ContentID: in.ContentID, SessionDigest: session, BrowserDigest: browser, Configuration: a.remoteMCP.Protocol.Fingerprint(), Generation: a.remoteMCP.Generation, CodeDigest: digest, ContentVersion: in.Version, DraftRevision: in.Revision, Scope: storage.EditorialMCPScope{ShareText: in.Text, ShareSEO: in.SEO, ShareMedia: in.Media, ShareFullRead: in.FullRead, ShareSave: in.Save, ShareHistory: in.History}})
	if err != nil {
		failure(w, err)
		return
	}
	redirect, err := a.remoteFlowRedirect(pending, code, false)
	if err != nil {
		failure(w, err)
		return
	}
	a.clearRemoteFlow(w)
	writeJSON(w, 200, map[string]string{"redirect": redirect})
}
func (a *API) remoteMCPDeny(w http.ResponseWriter, r *http.Request, _ access.Principal) {
	pending, browser, ok := a.remoteFlow(w, r)
	if !ok {
		return
	}
	var in struct {
		PendingID     uuid.UUID `json:"pending_id"`
		ReviewContext string    `json:"review_context"`
	}
	if !decode(w, r, &in, 4096) {
		return
	}
	if in.PendingID != pending.ID {
		problem(w, 409, "conflict", "The client request changed. Review it again.")
		return
	}
	if _, valid := a.matchesRemoteReview(r, pending.ID, in.ReviewContext); !valid {
		problem(w, 409, "conflict", "The account or client request changed. Review it again.")
		return
	}
	if err := a.store.DenyRemoteMCPPending(r.Context(), a.siteID, pending.ID, browser, a.remoteMCP.Protocol.Fingerprint(), a.remoteMCP.Generation); err != nil {
		failure(w, err)
		return
	}
	redirect, err := a.remoteFlowRedirect(pending, "", true)
	if err != nil {
		failure(w, err)
		return
	}
	a.clearRemoteFlow(w)
	writeJSON(w, 200, map[string]string{"redirect": redirect})
}
func (a *API) remoteMCPConnections(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if r.URL.ForceQuery || len(r.URL.RawQuery) > 4096 {
		problem(w, 400, "input", "Invalid page.")
		return
	}
	values, parseErr := url.ParseQuery(r.URL.RawQuery)
	if parseErr != nil {
		problem(w, 400, "input", "Invalid page.")
		return
	}
	for k, v := range values {
		if (k != "after" && k != "limit") || len(v) != 1 || v[0] == "" {
			problem(w, 400, "input", "Invalid page.")
			return
		}
	}
	limit := 20
	if raw := values.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 50 || strconv.Itoa(n) != raw {
			problem(w, 400, "input", "Invalid page.")
			return
		}
		limit = n
	}
	after := uuid.Nil
	if raw := values.Get("after"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil || id == uuid.Nil || id.String() != raw {
			problem(w, 400, "input", "Invalid page.")
			return
		}
		after = id
	}
	cookie, err := r.Cookie(a.cookie)
	if err != nil {
		failure(w, access.ErrCredentials)
		return
	}
	session, err := sessionDigest(cookie.Value)
	if err != nil {
		failure(w, err)
		return
	}
	items, more, err := a.store.ListRemoteMCPConnections(r.Context(), a.siteID, p.UserID, session, after, limit)
	if err != nil {
		failure(w, err)
		return
	}
	out := map[string]any{"items": items}
	if more {
		out["next"] = items[len(items)-1].ID
	}
	writeJSON(w, 200, out)
}
func (a *API) remoteMCPRevoke(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		problem(w, 400, "input", "Invalid request.")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || id == uuid.Nil || id.String() != r.PathValue("id") {
		problem(w, 400, "input", "Invalid connection.")
		return
	}
	cookie, err := r.Cookie(a.cookie)
	if err != nil {
		failure(w, access.ErrCredentials)
		return
	}
	session, err := sessionDigest(cookie.Value)
	if err != nil {
		failure(w, err)
		return
	}
	if err = a.store.RevokeRemoteMCP(r.Context(), a.siteID, p.UserID, id, session); err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
