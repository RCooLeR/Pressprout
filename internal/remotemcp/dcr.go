package remotemcp

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// RegistrationHandler implements opt-in, loopback-only RFC 7591 Dynamic Client
// Registration (POST /oauth/register) for native desktop and CLI MCP clients
// that do not yet support Client ID Metadata Documents.
//
// Security invariants:
//   - Disabled by default; enabled only when Settings › Agents › allow_loopback_dcr is on.
//   - Public PKCE-only clients only (token_endpoint_auth_method must be "none" or omitted).
//   - Redirect URIs must be strictly loopback http://127.0.0.1, http://[::1], or http://localhost.
//   - Bounded per site, with a short provisional lifetime until consent.
//   - Every registered client still goes through the full interactive desk consent screen.
func (s *Server) RegistrationHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.allowRequest(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		select {
		case s.slots <- struct{}{}:
			defer func() { <-s.slots }()
		default:
			writeDCRError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "The server is busy; try again shortly.")
			return
		}
		s.admissionMu.Lock()
		now := time.Now()
		allowed := !now.Before(s.nextRegistration)
		if allowed {
			s.nextRegistration = now.Add(250 * time.Millisecond)
		}
		s.admissionMu.Unlock()
		if !allowed {
			writeDCRError(w, http.StatusTooManyRequests, "slow_down", "Too many registration attempts; wait a moment and retry.")
			return
		}

		body, err := io.ReadAll(io.LimitReader(r.Body, 8193))
		if err != nil || len(body) == 0 || len(body) > 8192 {
			writeDCRError(w, http.StatusBadRequest, "invalid_client_metadata", "Send a JSON client registration object of at most 8 KiB.")
			return
		}
		var req struct {
			ClientName              string   `json:"client_name"`
			RedirectURIs            []string `json:"redirect_uris"`
			TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
			GrantTypes              []string `json:"grant_types"`
			ResponseTypes           []string `json:"response_types"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			writeDCRError(w, http.StatusBadRequest, "invalid_client_metadata", "Invalid JSON registration payload.")
			return
		}
		if req.TokenEndpointAuthMethod != "" && req.TokenEndpointAuthMethod != "none" {
			writeDCRError(w, http.StatusBadRequest, "invalid_client_metadata", "Only public PKCE clients (token_endpoint_auth_method=none) are supported.")
			return
		}
		for _, gt := range req.GrantTypes {
			if gt != "authorization_code" && gt != "refresh_token" {
				writeDCRError(w, http.StatusBadRequest, "invalid_client_metadata", "Only authorization_code and refresh_token grant types are supported.")
				return
			}
		}
		for _, rt := range req.ResponseTypes {
			if rt != "code" {
				writeDCRError(w, http.StatusBadRequest, "invalid_client_metadata", "Only response_type=code is supported.")
				return
			}
		}
		if len(req.RedirectURIs) == 0 || len(req.RedirectURIs) > storage.MaxDCRRedirectURIs {
			writeDCRError(w, http.StatusBadRequest, "invalid_redirect_uri", "Supply 1 to 8 http://127.0.0.1, http://[::1], or http://localhost redirect URIs.")
			return
		}
		for _, u := range req.RedirectURIs {
			if _, err := storage.ValidateLoopbackRedirectURI(u); err != nil || !s.AllowsCallback(u) {
				writeDCRError(w, http.StatusBadRequest, "invalid_redirect_uri", "Choose a loopback HTTP redirect URI on a host different from the publishing desk.")
				return
			}
		}

		registered, err := s.Store.RegisterAgentDCRClient(r.Context(), s.Site, req.ClientName, req.RedirectURIs)
		switch {
		case errors.Is(err, storage.ErrAgentsDisabled), errors.Is(err, storage.ErrAgentClient):
			writeDCRError(w, http.StatusForbidden, "registration_not_supported", "Dynamic local client registration is turned off on this site.")
			return
		case errors.Is(err, storage.ErrConflict):
			writeDCRError(w, http.StatusTooManyRequests, "registration_limit", "The site has reached its maximum number of active dynamically registered local clients.")
			return
		case errors.Is(err, storage.ErrInvalid):
			writeDCRError(w, http.StatusBadRequest, "invalid_client_metadata", "Invalid client registration metadata.")
			return
		case err != nil:
			writeDCRError(w, http.StatusInternalServerError, "server_error", "Client registration failed.")
			return
		}

		grantTypes := req.GrantTypes
		if len(grantTypes) == 0 {
			grantTypes = []string{"authorization_code", "refresh_token"}
		} else if !slices.Contains(grantTypes, "authorization_code") {
			grantTypes = append([]string{"authorization_code"}, grantTypes...)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"client_id":                  registered.ClientID,
			"client_name":                registered.ClientName,
			"redirect_uris":              registered.RedirectURIs,
			"token_endpoint_auth_method": "none",
			"grant_types":                grantTypes,
			"response_types":             []string{"code"},
			"client_id_issued_at":        registered.CreatedAt.Unix(),
		})
	})
}

func writeDCRError(w http.ResponseWriter, status int, code, desc string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"error":             code,
		"error_description": desc,
	})
}
