package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/machineops"
	"pressprout/internal/storage"
)

type personalKeyListView struct {
	storage.PersonalKeyPage
	Available         bool              `json:"available"`
	UnavailableReason string            `json:"unavailable_reason,omitempty"`
	Limits            personalKeyLimits `json:"limits"`
}
type personalKeyLimits struct {
	Owner         int `json:"max_active_per_owner"`
	Site          int `json:"max_active_per_site"`
	ExpiryDays    int `json:"max_expiry_days"`
	OwnerRetained int `json:"max_retained_per_owner"`
	SiteRetained  int `json:"max_retained_per_site"`
}

func (a *API) registerPersonalKeys() {
	a.mux.HandleFunc("GET /api/v1/session/integration-keys/operations", a.auth(a.personalKeyOperations))
	a.mux.HandleFunc("GET /api/v1/session/integration-keys", a.auth(a.ownPersonalKeys))
	a.mux.HandleFunc("POST /api/v1/session/integration-keys", a.auth(a.ownPersonalKeys))
	a.mux.HandleFunc("PUT /api/v1/session/integration-keys/{key}/policy", a.auth(a.changePersonalKey))
	a.mux.HandleFunc("POST /api/v1/session/integration-keys/{key}/rotate", a.auth(a.changePersonalKey))
	a.mux.HandleFunc("DELETE /api/v1/session/integration-keys/{key}", a.auth(a.changePersonalKey))
	a.mux.HandleFunc("GET /api/v1/users/{id}/integration-keys", a.auth(a.managedPersonalKeys))
	a.mux.HandleFunc("DELETE /api/v1/users/{id}/integration-keys/{key}", a.auth(a.managedPersonalKeys))
}
func (a *API) personalKeyTransport() bool {
	if a.origin.Scheme == "https" {
		return true
	}
	if a.origin.Scheme != "http" {
		return false
	}
	host := a.origin.Hostname()
	if host == "localhost" {
		return true
	}
	address, err := netip.ParseAddr(host)
	return err == nil && address.Zone() == "" && address.IsLoopback()
}
func personalKeyFailure(w http.ResponseWriter, err error) {
	w.Header().Del("ETag")
	w.Header().Del("Content-Length")
	switch {
	case errors.Is(err, storage.ErrPersonalKeyQuota):
		problem(w, 409, "integration-key-quota", "The integration key limit has been reached. Revoke unused keys or allow retained history to expire.")
	case errors.Is(err, storage.ErrPersonalKeyExpired):
		problem(w, 409, "integration-key-inactive", "This key cannot be rotated or reduced. Revoke it and create a new key.")
	case errors.Is(err, storage.ErrConflict):
		problem(w, 412, "stale", "This key changed. Reload the key list before trying again.")
	default:
		editorialAuthorityFailure(w, err)
	}
}
func (a *API) writePersonalKeyResult(w http.ResponseWriter, r *http.Request, data any, token storage.PersonalKeyRelease, status int, version int64) {
	fail := func(err error) {
		w.Header().Set("Cache-Control", "private, no-store")
		if version > 0 {
			w.Header().Del("ETag")
			w.Header().Del("Content-Length")
			problem(w, 503, "integration-key-outcome-unknown", "The change may have committed. Reload the key list before any further change.")
			return
		}
		personalKeyFailure(w, err)
	}
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(data); err != nil {
		fail(err)
		return
	}
	if body.Len() > 100*(2*machineops.MaxOperations*(machineops.MaxIDBytes+24)+(4<<10)) {
		fail(storage.ErrInvalid)
		return
	}
	if err := a.store.FencePersonalKeyRelease(r.Context(), token); err != nil {
		fail(err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "application/json")
	if version > 0 {
		w.Header().Set("ETag", versionTag(version))
	}
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body.Bytes())
	}
}
func personalKeyID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	raw := r.PathValue("key")
	id, err := uuid.Parse(raw)
	if err != nil || id == uuid.Nil || id.String() != raw {
		failure(w, storage.ErrNotFound)
		return uuid.Nil, false
	}
	return id, true
}
func personalKeyPageQuery(w http.ResponseWriter, r *http.Request) (uuid.UUID, int, bool) {
	if len(r.URL.RawQuery) > 128 {
		problem(w, 400, "query", "Use a key cursor and a page limit.")
		return uuid.Nil, 0, false
	}
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		problem(w, 400, "query", "Use a key cursor and a page limit.")
		return uuid.Nil, 0, false
	}
	for key, v := range values {
		if (key != "after" && key != "limit") || len(v) != 1 {
			problem(w, 400, "query", "Use a key cursor and a page limit.")
			return uuid.Nil, 0, false
		}
	}
	after := uuid.Nil
	if raw := values.Get("after"); raw != "" {
		after, err = uuid.Parse(raw)
		if err != nil || after == uuid.Nil || after.String() != raw {
			failure(w, storage.ErrInvalid)
			return uuid.Nil, 0, false
		}
	}
	limit := 25
	if raw := values.Get("limit"); raw != "" {
		limit, err = strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > 100 || strconv.Itoa(limit) != raw {
			failure(w, storage.ErrInvalid)
			return uuid.Nil, 0, false
		}
	}
	return after, limit, true
}
func (a *API) personalKeyPage(page storage.PersonalKeyPage) personalKeyListView {
	available := a.personalKeyTransport()
	reason := ""
	if !available {
		reason = "https_required"
		page.CanCreateRead = false
		page.CanCreateHistory = false
		page.CanCreateSave = false
	}
	return personalKeyListView{PersonalKeyPage: page, Available: available, UnavailableReason: reason, Limits: personalKeyLimits{storage.PersonalKeyOwnerLimit, storage.PersonalKeySiteLimit, 90, storage.PersonalKeyOwnerRetainedLimit, storage.PersonalKeySiteRetainedLimit}}
}
func (a *API) ownPersonalKeys(w http.ResponseWriter, r *http.Request, p access.Principal) {
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		after, limit, ok := personalKeyPageQuery(w, r)
		if !ok {
			return
		}
		page, err := a.store.ListOwnPersonalKeys(r.Context(), authority, after, limit)
		if err != nil {
			personalKeyFailure(w, err)
			return
		}
		a.writePersonalKeyResult(w, r, a.personalKeyPage(page), page.Release, 200, 0)
		return
	}
	if !a.personalKeyTransport() {
		problem(w, 403, "integration-key-transport", "Personal integration keys require HTTPS or explicit loopback development.")
		return
	}
	var in struct {
		Name string `json:"name"`
		storage.PersonalKeyPolicy
	}
	if !decode(w, r, &in, machineops.MaxOperations*(machineops.MaxIDBytes+4)+(4<<10)) {
		return
	}
	issued, err := a.store.CreatePersonalKey(r.Context(), authority, in.Name, in.PersonalKeyPolicy)
	if err != nil {
		personalKeyFailure(w, err)
		return
	}
	a.writePersonalKeyResult(w, r, issued, issued.Release, 201, issued.Key.Version)
}
func (a *API) changePersonalKey(w http.ResponseWriter, r *http.Request, p access.Principal) {
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	id, ok := personalKeyID(w, r)
	if !ok {
		return
	}
	expected, ok := requiredVersion(w, r, 1, "integration key")
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodPost:
		if !a.personalKeyTransport() {
			problem(w, 403, "integration-key-transport", "Personal integration keys require HTTPS or explicit loopback development.")
			return
		}
		if !decode(w, r, &struct{}{}, 256) {
			return
		}
		issued, err := a.store.RotatePersonalKey(r.Context(), authority, id, expected)
		if err != nil {
			personalKeyFailure(w, err)
			return
		}
		a.writePersonalKeyResult(w, r, issued, issued.Release, 200, issued.Key.Version)
	case http.MethodPut:
		var in storage.PersonalKeyPolicy
		if !decode(w, r, &in, machineops.MaxOperations*(machineops.MaxIDBytes+4)+(4<<10)) {
			return
		}
		result, err := a.store.ReducePersonalKey(r.Context(), authority, id, expected, in)
		if err != nil {
			personalKeyFailure(w, err)
			return
		}
		a.writePersonalKeyResult(w, r, result, result.Release, 200, result.Key.Version)
	case http.MethodDelete:
		result, err := a.store.RevokePersonalKey(r.Context(), authority, id, expected)
		if err != nil {
			personalKeyFailure(w, err)
			return
		}
		a.writePersonalKeyResult(w, r, result, result.Release, 200, result.Key.Version)
	}
}
func (a *API) managedPersonalKeys(w http.ResponseWriter, r *http.Request, p access.Principal) {
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	owner, ok := pathID(w, r)
	if !ok {
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		after, limit, ok := personalKeyPageQuery(w, r)
		if !ok {
			return
		}
		page, err := a.store.InspectPersonalKeys(r.Context(), authority, owner, after, limit)
		if err != nil {
			personalKeyFailure(w, err)
			return
		}
		a.writePersonalKeyResult(w, r, a.personalKeyPage(page), page.Release, 200, 0)
		return
	}
	id, ok := personalKeyID(w, r)
	if !ok {
		return
	}
	expected, ok := requiredVersion(w, r, 1, "integration key")
	if !ok {
		return
	}
	result, err := a.store.RevokeManagedPersonalKey(r.Context(), authority, owner, id, expected)
	if err != nil {
		personalKeyFailure(w, err)
		return
	}
	a.writePersonalKeyResult(w, r, result, result.Release, 200, result.Key.Version)
}
