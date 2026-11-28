package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/httpserver"
	"pressprout/internal/ipaccess"
	"pressprout/internal/storage"
)

// The Security section's own controls, for site-wide operators: the sign-in
// attempt policy, current lockouts, second-factor adoption and the site's IP
// allow and block lists. Aegrail Gate keeps its own endpoint
// (/api/v1/security/aegrail-gate) when the build and the server enable it.
func (a *API) registerSecurity() {
	a.mux.HandleFunc("GET /api/v1/security/sign-in-limits", a.auth(a.signInLimits))
	a.mux.HandleFunc("PUT /api/v1/security/sign-in-limits", a.auth(a.signInLimits))
	a.mux.HandleFunc("GET /api/v1/security/lockouts", a.auth(a.signInLockouts))
	a.mux.HandleFunc("DELETE /api/v1/security/lockouts/{id}", a.auth(a.clearSignInLockout))
	a.mux.HandleFunc("GET /api/v1/security/authenticators", a.auth(a.authenticatorAdoption))
	a.mux.HandleFunc("GET /api/v1/security/ip-rules", a.auth(a.ipRules))
	a.mux.HandleFunc("POST /api/v1/security/ip-rules", a.auth(a.addIPRule))
	a.mux.HandleFunc("DELETE /api/v1/security/ip-rules/{id}", a.auth(a.deleteIPRule))
}

func securityOperator(w http.ResponseWriter, p access.Principal) bool {
	if !p.Allows(access.Operate, "", uuid.Nil) {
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

type signInLimitsView struct {
	Policy   storage.SignInPolicy `json:"policy"`
	Defaults storage.SignInPolicy `json:"defaults"`
	Fixed    []fixedSignInLimit   `json:"fixed"`
}

func signInLimitsBody(policy storage.SignInPolicy) signInLimitsView {
	view := signInLimitsView{Policy: policy, Defaults: storage.DefaultSignInPolicy(), Fixed: []fixedSignInLimit{}}
	for _, limit := range storage.FixedSignInLimits() {
		view.Fixed = append(view.Fixed, fixedSignInLimit{limit.Scope, limit.Attempts, int(limit.Window / time.Minute)})
	}
	return view
}

// signInLimits reads and edits the attempt limits of password sign-in and
// account recovery. Version 0 is the built-in default before the first save.
func (a *API) signInLimits(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !securityOperator(w, p) {
		return
	}
	ctx := r.Context()
	if r.Method != http.MethodPut {
		policy, err := a.store.SignInPolicy(ctx, a.siteID)
		if err != nil {
			failure(w, err)
			return
		}
		w.Header().Set("ETag", versionTag(policy.Version))
		writeJSON(w, http.StatusOK, signInLimitsBody(policy))
		return
	}
	expected, ok := requiredVersion(w, r, 0, "sign-in limits")
	if !ok {
		return
	}
	var input struct {
		WindowMinutes        int `json:"window_minutes"`
		AccountAttempts      int `json:"account_attempts"`
		SourceAttempts       int `json:"source_attempts"`
		ResetAccountAttempts int `json:"reset_account_attempts"`
		ResetSourceAttempts  int `json:"reset_source_attempts"`
		ResetConfirmAttempts int `json:"reset_confirm_attempts"`
	}
	if !decode(w, r, &input, 1<<10) {
		return
	}
	policy := storage.SignInPolicy{WindowMinutes: input.WindowMinutes, AccountAttempts: input.AccountAttempts, SourceAttempts: input.SourceAttempts,
		ResetAccountAttempts: input.ResetAccountAttempts, ResetSourceAttempts: input.ResetSourceAttempts, ResetConfirmAttempts: input.ResetConfirmAttempts}
	if !policy.Valid() {
		problem(w, http.StatusUnprocessableEntity, "sign-in-limits", "Choose a window of 1 to 1440 minutes and limits within the documented bounds.")
		return
	}
	saved, err := a.store.SetSignInPolicy(ctx, a.siteID, p.UserID, expected, policy)
	if errors.Is(err, storage.ErrConflict) {
		if current, readErr := a.store.SignInPolicy(ctx, a.siteID); readErr == nil {
			w.Header().Set("ETag", versionTag(current.Version))
		}
		problem(w, http.StatusConflict, "stale", "Sign-in limits have changed. Reload them before saving again.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(saved.Version))
	writeJSON(w, http.StatusOK, signInLimitsBody(saved))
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

type ipRuleView struct {
	ID          uuid.UUID     `json:"id"`
	Network     string        `json:"network"`
	Action      string        `json:"action"`
	Note        string        `json:"note"`
	CreatedAt   time.Time     `json:"created_at"`
	CreatedBy   uuid.UUID     `json:"created_by,omitzero"`
	CreatorName string        `json:"created_by_name,omitempty"`
	Hits        *ipaccess.Hit `json:"hits,omitempty"`
}

func ipRuleBody(rule storage.IPRule, hits map[uuid.UUID]ipaccess.Hit) ipRuleView {
	view := ipRuleView{rule.ID, rule.Network.String(), rule.Action, rule.Note, rule.CreatedAt, rule.CreatedBy, rule.CreatorName, nil}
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
	body := map[string]any{"enforced": a.ipAccess != nil, "limit_per_list": storage.MaxIPRulesPerList,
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
	}
	if !decode(w, r, &input, 2<<10) {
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
	rule, err := a.store.AddIPRule(r.Context(), a.siteID, p.UserID, network, input.Action, input.Note)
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

