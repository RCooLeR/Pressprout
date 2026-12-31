package httpapi

import (
	"errors"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/geoip"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/ipaccess"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// The Security section's own controls, for site-wide operators: the sign-in
// attempt policy, current lockouts, second-factor adoption and the site's IP
// allow and block lists. Aegrail Gate keeps its own endpoint
// (/api/v1/security/aegrail-gate) when the build and the server enable it.
func (a *API) registerSecurity() {
	a.mux.HandleFunc("GET /api/v1/security/sign-in-limits", a.auth(a.signInLimits))
	a.mux.HandleFunc("GET /api/v1/security/lockouts", a.auth(a.signInLockouts))
	a.mux.HandleFunc("DELETE /api/v1/security/lockouts/{id}", a.auth(a.clearSignInLockout))
	a.mux.HandleFunc("GET /api/v1/security/authenticators", a.auth(a.authenticatorAdoption))
	a.mux.HandleFunc("GET /api/v1/security/totp-policy", a.auth(a.readTOTPPolicy))
	a.mux.HandleFunc("PUT /api/v1/security/totp-policy", a.auth(a.saveTOTPPolicy))
	a.mux.HandleFunc("GET /api/v1/security/ip-rules", a.auth(a.ipRules))
	a.mux.HandleFunc("POST /api/v1/security/ip-rules", a.auth(a.addIPRule))
	a.mux.HandleFunc("DELETE /api/v1/security/ip-rules/{id}", a.auth(a.deleteIPRule))
	a.mux.HandleFunc("GET /api/v1/security/events", a.auth(a.listSecurityEvents))
}

func securityOperator(w http.ResponseWriter, p access.Principal) bool {
	if !p.Access.Site(access.Users) {
		problem(w, http.StatusForbidden, "forbidden", "Site security requires a site-wide operator grant.")
		return false
	}
	return true
}

type fixedSignInLimit struct {
	Scope         string `json:"scope"`
	Attempts      int    `json:"attempts"`
	WindowMinutes int    `json:"window_minutes"`
}

// signInLimits lists the attempt limits of sign-in, account recovery, linked
// sign-in and password-protected articles and downloads. They are built in.
func (a *API) signInLimits(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !securityOperator(w, p) {
		return
	}
	limits := []fixedSignInLimit{}
	for _, limit := range storage.AllSignInLimitsFor(a.store.Limits()) {
		limits = append(limits, fixedSignInLimit{limit.Scope, limit.Attempts, int(limit.Window / time.Minute)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"limits": limits})
}

type lockedAccount struct {
	UserID   uuid.UUID `json:"user_id"`
	Username string    `json:"username"`
	Scope    string    `json:"scope"`
	Attempts int       `json:"attempts"`
	Limit    int       `json:"limit"`
	Until    time.Time `json:"until"`
}

// signInLockouts reports the accounts and the counts of every kind of attempt
// bucket that currently refuse attempts. Client addresses are never stored.
func (a *API) signInLockouts(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !securityOperator(w, p) {
		return
	}
	report, err := a.store.SignInLockouts(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	accounts := make([]lockedAccount, 0, len(report.Accounts))
	for _, lock := range report.Accounts {
		accounts = append(accounts, lockedAccount{lock.UserID, lock.Username, lock.Scope, lock.Attempts, lock.Limit, lock.Until})
	}
	writeJSON(w, http.StatusOK, map[string]any{"checked_at": report.CheckedAt, "accounts": accounts, "scopes": report.Scopes, "unscoped": report.Unscoped})
}

// clearSignInLockout forgets one account's sign-in and recovery attempt counts.
func (a *API) clearSignInLockout(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !securityOperator(w, p) {
		return
	}
	userID, err := uuid.Parse(r.PathValue("id"))
	if err != nil || userID == uuid.Nil {
		problem(w, http.StatusBadRequest, "invalid", "An account UUID is required.")
		return
	}
	if _, err := a.store.ClearSignInLockout(r.Context(), a.siteID, userID); err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type roleAdoption struct {
	Role          string `json:"role"`
	Users         int    `json:"users"`
	Authenticator int    `json:"authenticator"`
	LinkedSignIn  int    `json:"linked_sign_in"`
}

type accountRef struct {
	UserID   uuid.UUID `json:"user_id"`
	Username string    `json:"username"`
}

// authenticatorAdoption counts accounts with an authenticator per role and
// names the first operators without one.
func (a *API) authenticatorAdoption(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !securityOperator(w, p) {
		return
	}
	report, err := a.store.AuthenticatorAdoption(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	_, available, err := a.identity.AuthenticatorStatus(r.Context(), p)
	if err != nil {
		failure(w, err)
		return
	}
	roles := make([]roleAdoption, 0, len(report.Roles))
	for _, role := range report.Roles {
		roles = append(roles, roleAdoption{role.Role, role.Users, role.Authenticator, role.LinkedSignIn})
	}
	operators := make([]accountRef, 0, len(report.OperatorsWithout))
	for _, account := range report.OperatorsWithout {
		operators = append(operators, accountRef{account.UserID, account.Username})
	}
	writeJSON(w, http.StatusOK, map[string]any{"enrollment_available": available, "roles": roles,
		"operators_without": operators, "operators_without_total": report.OperatorsWithoutTotal})
}

type totpPolicyResponse struct {
	RequiredRoles           []string   `json:"required_roles"`
	Version                 int64      `json:"version"`
	UpdatedAt               *time.Time `json:"updated_at,omitempty"`
	AuthenticatorConfigured bool       `json:"authenticator_configured"`
}

func (a *API) totpPolicyView(policy storage.TOTPPolicy) totpPolicyResponse {
	roles := policy.RequiredRoles
	if roles == nil {
		roles = []string{}
	}
	view := totpPolicyResponse{
		RequiredRoles:           roles,
		Version:                 policy.Version,
		AuthenticatorConfigured: a.identity != nil && a.identity.TOTPConfigured(),
	}
	if !policy.UpdatedAt.IsZero() {
		ts := policy.UpdatedAt
		view.UpdatedAt = &ts
	}
	return view
}

func (a *API) readTOTPPolicy(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Mandatory TOTP policy requires a site-wide settings grant.")
		return
	}
	policy, err := a.store.ReadTOTPPolicy(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a.totpPolicyView(policy))
}

func (a *API) saveTOTPPolicy(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Mandatory TOTP policy requires a site-wide settings grant.")
		return
	}
	var in struct {
		ExpectedVersion *int64   `json:"expected_version"`
		RequiredRoles   []string `json:"required_roles"`
	}
	if !decode(w, r, &in, 8<<10) {
		return
	}
	if in.ExpectedVersion == nil || *in.ExpectedVersion < 0 {
		problem(w, http.StatusUnprocessableEntity, "expected-version", "Provide the current TOTP policy version (0 before the first save).")
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	saved, err := a.store.SaveTOTPPolicy(r.Context(), authority, *in.ExpectedVersion, in.RequiredRoles)
	switch {
	case errors.Is(err, storage.ErrInvalid):
		problem(w, http.StatusUnprocessableEntity, "invalid-totp-policy", err.Error())
		return
	case errors.Is(err, storage.ErrConflict):
		problem(w, http.StatusConflict, "stale", "TOTP policy changed elsewhere. Reload and try again.")
		return
	case err != nil:
		editorialAuthorityFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a.totpPolicyView(saved))
}

type ipRuleView struct {
	ID          uuid.UUID     `json:"id"`
	Network     string        `json:"network"`
	Action      string        `json:"action"`
	Note        string        `json:"note"`
	CreatedAt   time.Time     `json:"created_at"`
	CreatedBy   uuid.UUID     `json:"created_by,omitzero"`
	CreatorName string        `json:"created_by_name,omitempty"`
	Hits        *ipaccess.Hit `json:"hits,omitempty"`
	ExpiresAt   *time.Time    `json:"expires_at,omitempty"`
}

func ipRuleBody(rule storage.IPRule, hits map[uuid.UUID]ipaccess.Hit) ipRuleView {
	view := ipRuleView{rule.ID, rule.Network.String(), rule.Action, rule.Note, rule.CreatedAt, rule.CreatedBy, rule.CreatorName, nil, rule.ExpiresAt}
	if hit, ok := hits[rule.ID]; ok {
		view.Hits = &hit
	}
	return view
}

// ipRules lists the site's own allow and block lists with this process's
// refusal counts, and the caller's own address as the server sees it.
func (a *API) ipRules(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !securityOperator(w, p) {
		return
	}
	rules, err := a.store.IPRules(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	var hits map[uuid.UUID]ipaccess.Hit
	body := map[string]any{"enforced": a.ipAccess != nil, "limit_per_list": a.store.Limits().MaxIPRulesPerList,
		"refresh_seconds": int(ipaccess.RefreshInterval / time.Second)}
	if a.ipAccess != nil {
		hits = a.ipAccess.Hits()
		body["counting_since"] = a.ipAccess.Started()
	}
	views := make([]ipRuleView, 0, len(rules))
	for _, rule := range rules {
		views = append(views, ipRuleBody(rule, hits))
	}
	body["rules"] = views
	if client := httpserver.ClientIP(r); client.IsValid() {
		body["client_address"] = client.String()
	}
	if peer := httpserver.TransportPeer(r); peer.IsValid() {
		body["transport_peer"] = peer.String()
	}
	if a.proxyConfig != nil {
		body["trusted_proxies_configured"] = a.proxyConfig.Configured()
		body["forwarding_headers_ignored"] = a.proxyConfig.ForwardingHeadersIgnored(r)
	} else {
		body["trusted_proxies_configured"] = len(a.trustedProxies) > 0
		body["forwarding_headers_ignored"] = a.trustedProxies.ForwardingHeadersIgnored(r)
	}
	writeJSON(w, http.StatusOK, body)
}

// Networks broader than these would cover much of the internet.
const (
	minIPv4RuleBits = 8
	minIPv6RuleBits = 16
)

// addIPRule adds a network to the allow or block list. Blocking a network that
// covers the caller's own address needs an explicit confirmation.
func (a *API) addIPRule(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !securityOperator(w, p) {
		return
	}
	var input struct {
		Network           string `json:"network"`
		Action            string `json:"action"`
		Note              string `json:"note"`
		ConfirmOwnNetwork bool   `json:"confirm_own_network"`
		// Duration makes a block temporary: "1h", "24h" or "7d"; empty is permanent.
		Duration string `json:"duration"`
	}
	if !decode(w, r, &input, 2<<10) {
		return
	}
	duration, known := storage.TemporaryBlockDurations[input.Duration]
	if input.Duration != "" && (!known || input.Action != "block") {
		problem(w, http.StatusUnprocessableEntity, "duration", "A temporary block lasts 1h, 24h or 7d; allow entries are permanent.")
		return
	}
	network, ok := storage.CanonicalIPNetwork(input.Network)
	if !ok {
		problem(w, http.StatusUnprocessableEntity, "network", "Enter an IP address or a CIDR network such as 203.0.113.0/24.")
		return
	}
	if (network.Addr().Is4() && network.Bits() < minIPv4RuleBits) || (network.Addr().Is6() && network.Bits() < minIPv6RuleBits) {
		problem(w, http.StatusUnprocessableEntity, "network-too-broad", "Use an IPv4 network of /8 or narrower, or an IPv6 network of /16 or narrower.")
		return
	}
	if input.Action != "allow" && input.Action != "block" {
		problem(w, http.StatusUnprocessableEntity, "action", "Choose the allow list or the block list.")
		return
	}
	if client := httpserver.ClientIP(r); input.Action == "block" && !input.ConfirmOwnNetwork && client.IsValid() && network.Contains(client.Unmap()) {
		problem(w, http.StatusConflict, "own-network", "This network includes your own address. Confirm to block it anyway.")
		return
	}
	rule, err := a.store.AddIPRule(r.Context(), a.siteID, p.UserID, network, input.Action, input.Note, duration)
	switch {
	case errors.Is(err, storage.ErrConflict):
		problem(w, http.StatusConflict, "duplicate-network", "This network is already in a list. Remove it there first.")
		return
	case errors.Is(err, storage.ErrIPRuleLimit):
		problem(w, http.StatusUnprocessableEntity, "list-full", "The list is full. Remove entries or use a wider network.")
		return
	case errors.Is(err, storage.ErrInvalid):
		problem(w, http.StatusUnprocessableEntity, "note", "Keep the note to 200 characters without control characters.")
		return
	case err != nil:
		failure(w, err)
		return
	}
	a.refreshIPAccess(r)
	rule.CreatorName = p.Username
	writeJSON(w, http.StatusCreated, ipRuleBody(rule, nil))
}

func (a *API) deleteIPRule(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !securityOperator(w, p) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || id == uuid.Nil {
		problem(w, http.StatusBadRequest, "invalid", "A rule UUID is required.")
		return
	}
	if err := a.store.DeleteIPRule(r.Context(), a.siteID, id); err != nil {
		failure(w, err)
		return
	}
	a.refreshIPAccess(r)
	w.WriteHeader(http.StatusNoContent)
}

// refreshIPAccess applies a saved change in this process at once. Other
// processes reload within ipaccess.RefreshInterval.
func (a *API) refreshIPAccess(r *http.Request) {
	if a.ipAccess != nil {
		_ = a.ipAccess.Refresh(r.Context())
	}
}

// SecurityEventSink records refused requests as security events. The
// ipaccess.Recorder coalesces them and writes them in batches.
type SecurityEventSink interface {
	Record(kind string, addr netip.Addr, scope string)
}

// observeSecurityEvents records the attempts sign-in and recovery limits refuse.
func (a *API) observeSecurityEvents(sink SecurityEventSink) {
	if sink == nil {
		return
	}
	a.securityEvents = sink
	a.identity.ObserveLimits(func(_ uuid.UUID, scope, address string) {
		if addr, err := netip.ParseAddr(address); err == nil {
			sink.Record(limitEventKind(scope), addr, scope)
		}
	})
}

// recordLimit records an attempt a limit outside the identity service refused.
func (a *API) recordLimit(scope string, addr netip.Addr) {
	if a.securityEvents != nil && addr.IsValid() {
		a.securityEvents.Record(limitEventKind(scope), addr, scope)
	}
}

// limitEventKind tells a per-account limit (a lockout) from a per-address one.
func limitEventKind(scope string) string {
	if strings.Contains(scope, "account") {
		return storage.SecurityEventLockedOut
	}
	return storage.SecurityEventRateLimited
}

type securityEventView struct {
	storage.SecurityEvent
	Geo *geoip.Location `json:"geo,omitempty"`
}

// listSecurityEvents lists persisted refusals (block list, rate limits, lockouts)
// with full client addresses, request samples and optional local GeoIP metadata.
func (a *API) listSecurityEvents(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !securityOperator(w, p) {
		return
	}
	query := r.URL.Query()
	limit := 50
	if raw := query.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 200 {
			problem(w, http.StatusBadRequest, "limit", "The limit is a number from 1 to 200.")
			return
		}
		limit = n
	}
	filter := storage.SecurityEventQuery{Kind: query.Get("kind"), Address: query.Get("address"), Limit: limit + 1}
	if raw := query.Get("before"); raw != "" {
		at, id, ok := strings.Cut(raw, "_")
		instant, timeErr := time.Parse(time.RFC3339Nano, at)
		eventID, idErr := uuid.Parse(id)
		if !ok || timeErr != nil || idErr != nil {
			problem(w, http.StatusBadRequest, "invalid", "The cursor is invalid.")
			return
		}
		filter.Before = &storage.SecurityEventCursor{LastAt: instant, ID: eventID}
	}
	events, err := a.store.SecurityEvents(r.Context(), a.siteID, filter)
	if errors.Is(err, storage.ErrInvalid) {
		problem(w, http.StatusUnprocessableEntity, "filter", "Filter by kind (ip_blocked, rate_limited, locked_out) or one IP address.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	body := map[string]any{
		"retention_days":   a.store.Limits().SecurityEventRetentionDays,
		"recording":        a.securityEvents != nil,
		"geoip_configured": a.geoIP.Info().Loaded,
	}
	if len(events) > limit {
		last := events[limit-1]
		body["next"] = last.LastAt.Format(time.RFC3339Nano) + "_" + last.ID.String()
		events = events[:limit]
	}
	locale := query.Get("locale")
	views := make([]securityEventView, 0, len(events))
	for _, event := range events {
		view := securityEventView{SecurityEvent: event}
		if loc := a.geoIP.LookupString(event.Address, locale); !loc.Empty() {
			view.Geo = &loc
		}
		views = append(views, view)
	}
	body["events"] = views
	if totals, err := a.store.SecurityEventTotals(r.Context(), a.siteID, time.Now().Add(-24*time.Hour)); err == nil {
		body["last_24h"] = totals
	} else {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, body)
}
