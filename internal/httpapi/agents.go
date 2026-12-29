package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Agent connections, their settings and the approval inbox are desk-only:
// every route needs the desk session cookie, so no agent token or personal
// key can reach them.
func (a *API) registerAgents() {
	a.mux.HandleFunc("GET /api/v1/agents/settings", a.auth(a.agentSettings))
	a.mux.HandleFunc("PUT /api/v1/agents/settings", a.auth(a.setAgentSettings))
	a.mux.HandleFunc("GET /api/v1/agents/connections", a.auth(a.agentConnections))
	a.mux.HandleFunc("POST /api/v1/agents/connections/{id}/revoke", a.auth(a.revokeAgentConnection))
	a.mux.HandleFunc("PUT /api/v1/agents/connections/{id}/direct-publication", a.auth(a.agentDirectPublication))
	a.mux.HandleFunc("GET /api/v1/agents/requests", a.auth(a.agentRequests))
	a.mux.HandleFunc("POST /api/v1/agents/requests/{id}/approve", a.auth(a.approveAgentRequest))
	a.mux.HandleFunc("POST /api/v1/agents/requests/{id}/reject", a.auth(a.rejectAgentRequest))
}

func agentFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, storage.ErrAgentsDisabled):
		problem(w, 409, "agents-disabled", "Agent connections are turned off on this site.")
	case errors.Is(err, storage.ErrAgentClient):
		problem(w, 403, "agent-client", "This agent is not on the site's list of allowed agents.")
	case errors.Is(err, storage.ErrEditorialCredentials):
		failure(w, access.ErrCredentials)
	default:
		failure(w, err)
	}
}

// agentConsent describes a pending agent request for the consent screen:
// the scopes it asks for and which of them the account can give.
func (a *API) agentConsent(w http.ResponseWriter, r *http.Request, p access.Principal, pending storage.RemoteMCPPending, client oauthserver.Client, session [32]byte) {
	grant := storage.UserGrant{UserID: p.UserID, Role: string(p.Role), Locale: p.Locale, Capabilities: p.Capabilities, Grants: p.Grants}
	settings, err := a.store.AgentSettings(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	host := ""
	if u, err := url.Parse(pending.RedirectURI); err == nil {
		host = u.Hostname()
	}
	writeJSON(w, 200, map[string]any{"kind": "agent", "account": p.Username, "review_context": remoteMCPReviewContext(session, pending.ID), "pending_id": pending.ID,
		"client_name": client.Name, "client_id": client.ID, "metadata_document": oauthserver.IsClientIDMetadataURL(client.ID), "native": client.Native,
		"redirect_uri": pending.RedirectURI, "redirect_host": host, "resource": pending.Resource, "requested_scopes": strings.Split(pending.RequestedScopes, " "),
		"eligible_scopes": storage.AgentEligibleScopes(grant), "locale": p.Locale, "can_connect": p.Access.Anywhere(access.Agents),
		"connections_enabled": a.store.ModuleOn(r.Context(), builtinmodules.Agents), "lifetime_hours": settings.ConnectionLifetimeHours, "expires_at": pending.ExpiresAt})
}

func (a *API) agentApprove(w http.ResponseWriter, r *http.Request, p access.Principal, pending storage.RemoteMCPPending, browser [32]byte) {
	var in struct {
		PendingID     uuid.UUID `json:"pending_id"`
		ReviewContext string    `json:"review_context"`
		Scopes        []string  `json:"scopes"`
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
	client, err := a.remoteMCP.LookupClient(r.Context(), pending.ClientID)
	if err != nil {
		problem(w, 404, "not-found", "The client request is unavailable.")
		return
	}
	code, digest, err := oauthserver.NewSecret(nil)
	if err != nil {
		failure(w, err)
		return
	}
	_, err = a.store.ApproveAgentConnection(r.Context(), storage.AgentApproval{SiteID: a.siteID, PendingID: pending.ID, ActorID: p.UserID, SessionDigest: session, BrowserDigest: browser,
		Configuration: a.remoteMCP.Protocol.Fingerprint(), Generation: a.remoteMCP.Generation, CodeDigest: digest, ClientName: client.Name, Scopes: in.Scopes})
	if err != nil {
		agentFailure(w, err)
		return
	}
	redirect, err := a.remoteFlowRedirect(r.Context(), pending, code, false)
	if err != nil {
		failure(w, err)
		return
	}
	a.clearRemoteFlow(w)
	writeJSON(w, 200, map[string]string{"redirect": redirect})
}

func (a *API) agentSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, 403, "forbidden", "Agent settings require the settings capability.")
		return
	}
	settings, err := a.store.AgentSettings(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"settings": settings, "remote_mcp": a.remoteMCP != nil, "scopes": storage.AgentScopeNames()})
}

func (a *API) setAgentSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	var in struct {
		AnyClient               bool     `json:"any_client"`
		AllowLoopbackDCR        bool     `json:"allow_loopback_dcr"`
		ClientDomains           []string `json:"client_domains"`
		ConnectionLifetimeHours int      `json:"connection_lifetime_hours"`
		Version                 int64    `json:"version"`
	}
	if !decode(w, r, &in, 8192) {
		return
	}
	if in.ConnectionLifetimeHours < 1 || in.ConnectionLifetimeHours > storage.MaxAgentConnectionHours {
		problem(w, 422, "invalid", fmt.Sprintf("Choose a connection lifetime from 1 to %d hours (%d days).", storage.MaxAgentConnectionHours, storage.MaxAgentConnectionHours/24))
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	settings, err := a.store.SetAgentSettings(r.Context(), authority, in.Version, storage.AgentSettings{AnyClient: in.AnyClient, AllowLoopbackDCR: in.AllowLoopbackDCR, ClientDomains: in.ClientDomains, ConnectionLifetimeHours: in.ConnectionLifetimeHours})
	if errors.Is(err, storage.ErrInvalid) {
		problem(w, 422, "invalid", "Use lowercase host names such as claude.ai, at most 32.")
		return
	}
	if err != nil {
		agentFailure(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"settings": settings})
}

func agentPage(w http.ResponseWriter, r *http.Request, keys ...string) (uuid.UUID, int, url.Values, bool) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || r.URL.ForceQuery || len(r.URL.RawQuery) > 1024 {
		problem(w, 400, "input", "Invalid page.")
		return uuid.Nil, 0, nil, false
	}
	allowed := map[string]bool{"before": true, "limit": true}
	for _, key := range keys {
		allowed[key] = true
	}
	for key, value := range values {
		if !allowed[key] || len(value) != 1 {
			problem(w, 400, "input", "Invalid page.")
			return uuid.Nil, 0, nil, false
		}
	}
	limit := 50
	if raw := values.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 || strconv.Itoa(n) != raw {
			problem(w, 400, "input", "Invalid page.")
			return uuid.Nil, 0, nil, false
		}
		limit = n
	}
	before := uuid.Nil
	if raw := values.Get("before"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil || id == uuid.Nil || id.String() != raw {
			problem(w, 400, "input", "Invalid page.")
			return uuid.Nil, 0, nil, false
		}
		before = id
	}
	return before, limit, values, true
}

func (a *API) agentConnections(w http.ResponseWriter, r *http.Request, p access.Principal) {
	before, limit, values, ok := agentPage(w, r, "all")
	if !ok {
		return
	}
	all := values.Get("all") == "1"
	if values.Has("all") && !all {
		problem(w, 400, "input", "Invalid page.")
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	items, more, err := a.store.ListAgentConnections(r.Context(), authority, all, before, limit)
	if err != nil {
		agentFailure(w, err)
		return
	}
	out := map[string]any{"items": items}
	if more {
		out["next"] = items[len(items)-1].ID
	}
	writeJSON(w, 200, out)
}

func agentPathID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		problem(w, 400, "input", "Invalid request.")
		return uuid.Nil, false
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || id == uuid.Nil || id.String() != r.PathValue("id") {
		problem(w, 400, "input", "Invalid identifier.")
		return uuid.Nil, false
	}
	return id, true
}

func (a *API) revokeAgentConnection(w http.ResponseWriter, r *http.Request, p access.Principal) {
	id, ok := agentPathID(w, r)
	if !ok || !decode(w, r, &struct{}{}, 256) {
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	if err := a.store.RevokeAgentConnection(r.Context(), authority, id); err != nil {
		agentFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) agentDirectPublication(w http.ResponseWriter, r *http.Request, p access.Principal) {
	id, ok := agentPathID(w, r)
	if !ok {
		return
	}
	var in struct {
		Direct *bool `json:"direct"`
	}
	if !decode(w, r, &in, 256) {
		return
	}
	if in.Direct == nil {
		problem(w, 422, "invalid", "Send direct as true or false.")
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	if err := a.store.SetAgentDirectPublication(r.Context(), authority, id, *in.Direct); err != nil {
		agentFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) agentRequests(w http.ResponseWriter, r *http.Request, p access.Principal) {
	before, limit, values, ok := agentPage(w, r, "status")
	if !ok {
		return
	}
	status := values.Get("status")
	if values.Has("status") && status != "pending" {
		problem(w, 400, "input", "Invalid page.")
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	items, more, err := a.store.ListAgentRequests(r.Context(), authority, status, before, limit)
	if err != nil {
		agentFailure(w, err)
		return
	}
	out := map[string]any{"items": items}
	if more {
		out["next"] = items[len(items)-1].ID
	}
	writeJSON(w, 200, out)
}

// approveAgentRequest runs the request as the approving person: their own
// session authority, the request's exact arguments and every native rule,
// review approval and version checks included. The decision records the
// outcome either way.
func (a *API) approveAgentRequest(w http.ResponseWriter, r *http.Request, p access.Principal) {
	id, ok := agentPathID(w, r)
	if !ok || !decode(w, r, &struct{}{}, 256) {
		return
	}
	if a.remoteMCP == nil {
		problem(w, 503, "unavailable", "Remote MCP is not configured.")
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	request, err := a.store.ReadAgentRequestDecision(r.Context(), authority, id)
	if err != nil {
		agentFailure(w, err)
		return
	}
	// Claim the request before running it, so a concurrent rejection or a
	// second approval cannot interleave with the operation.
	if err := a.store.DecideAgentRequest(r.Context(), authority, id, "approved", ""); err != nil {
		agentFailure(w, err)
		return
	}
	status, outcome := a.remoteMCP.RunAgentRequest(r.Context(), storage.OperationAuthority(authority), request)
	// Leave the claim without a receipt. Polling and the inbox will show
	// the same unconfirmed outcome and a second approval cannot run it.
	if status == "unconfirmed" {
		writeJSON(w, 200, map[string]any{"status": status, "outcome": outcome})
		return
	}
	// Record the result even when the approving browser has disconnected.
	finish, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	if err := a.store.FinishAgentRequest(finish, authority, id, status == "approved", outcome); err != nil {
		agentFailure(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"status": status, "outcome": outcome})
}

func (a *API) rejectAgentRequest(w http.ResponseWriter, r *http.Request, p access.Principal) {
	id, ok := agentPathID(w, r)
	if !ok {
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if !decode(w, r, &in, 2048) {
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	if _, err := a.store.ReadAgentRequestDecision(r.Context(), authority, id); err != nil {
		agentFailure(w, err)
		return
	}
	if err := a.store.DecideAgentRequest(r.Context(), authority, id, "rejected", strings.TrimSpace(in.Reason)); err != nil {
		agentFailure(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"status": "rejected"})
}
