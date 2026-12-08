package downloads

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

const maxTermsRequestBytes = 4096

type grantCredential struct {
	digest string
	bearer bool
	exists bool
}

func (h *downloadHandler) grantCookie(id uuid.UUID) string {
	name := "pressprout-download-" + id.String()
	if h.origin.Scheme == "https" {
		name = "__Secure-" + name
	}
	return name
}

func (h *downloadHandler) secureTermsForm() bool {
	host := strings.ToLower(h.origin.Hostname())
	return h.origin.Scheme == "https" || net.ParseIP(host).IsLoopback() ||
		host == "localhost" || strings.HasSuffix(host, ".localhost")
}

func (h *downloadHandler) downloadCredential(r *http.Request, id uuid.UUID) grantCredential {
	headers := r.Header.Values("Authorization")
	name := h.grantCookie(id)
	candidates := 0
	for _, header := range r.Header.Values("Cookie") {
		for cookie := range strings.SplitSeq(header, ";") {
			key, _, _ := strings.Cut(strings.TrimSpace(cookie), "=")
			if strings.TrimSpace(key) == name {
				candidates++
			}
		}
	}
	if len(headers) != 0 {
		if candidates != 0 {
			return grantCredential{bearer: true, exists: true}
		}
		return grantCredential{digest: bearerDigest(headers), bearer: true, exists: true}
	}
	if candidates == 0 {
		return grantCredential{}
	}
	if candidates == 1 && h.secureTermsForm() {
		if cookies := r.CookiesNamed(name); len(cookies) == 1 {
			return grantCredential{digest: tokenDigest(cookies[0].Value), exists: true}
		}
	}
	return grantCredential{exists: true}
}

func termsJSONRequested(r *http.Request) bool {
	if media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); media == "application/json" {
		return true
	}
	for _, line := range r.Header.Values("Accept") {
		for value := range strings.SplitSeq(line, ",") {
			media, params, _ := mime.ParseMediaType(strings.TrimSpace(value))
			if media == "application/json" {
				quality, err := strconv.ParseFloat(params["q"], 64)
				if params["q"] == "" || err == nil && quality > 0 && quality <= 1 {
					return true
				}
			}
		}
	}
	return false
}

func (h *downloadHandler) serveTerms(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	termsHeaders(w)
	credential := h.downloadCredential(r, id)
	api := credential.bearer || termsJSONRequested(r)
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if !credential.exists && !api && h.secureTermsForm() {
			writeTermsPage(w, r, id, http.StatusOK, "token", storage.DownloadGrantTerms{})
			return
		}
		if credential.digest == "" || api && !credential.bearer {
			termsError(w, r, id, api, http.StatusNotFound)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		terms, err := h.store.DownloadGrantTermsWithPassword(ctx, h.siteID, id, credential.digest, h.downloadPasswordProof(r, id))
		if err != nil {
			if errors.Is(err, storage.ErrDownloadPasswordRequired) {
				h.passwordRequired(w, r, id, api)
				return
			}
			termsError(w, r, id, api, termsStatus(err))
			return
		}
		if api {
			writeTermsJSON(w, r, http.StatusOK, terms)
			return
		}
		writeTermsPage(w, r, id, http.StatusOK, "terms", terms)
	case http.MethodPost:
		h.postTerms(w, r, id, credential, api)
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		termsError(w, r, id, api, http.StatusMethodNotAllowed)
	}
}

func (h *downloadHandler) postTerms(w http.ResponseWriter, r *http.Request, id uuid.UUID, credential grantCredential, api bool) {
	origins := r.Header.Values("Origin")
	if (!api || len(origins) > 0) && (len(origins) != 1 || origins[0] != h.origin.String()) {
		termsError(w, r, id, api, http.StatusForbidden)
		return
	}
	if (api && !credential.bearer) || (credential.exists && credential.digest == "") || (!api && !h.secureTermsForm()) {
		termsError(w, r, id, api, http.StatusNotFound)
		return
	}
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	r.Body = http.MaxBytesReader(w, r.Body, maxTermsRequestBytes)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if api {
		if media != "application/json" {
			termsError(w, r, id, true, http.StatusUnsupportedMediaType)
			return
		}
		var input struct {
			Version  int64 `json:"version"`
			Accepted bool  `json:"accepted"`
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil || jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)) != nil || !input.Accepted || input.Version <= 0 {
			termsError(w, r, id, true, http.StatusBadRequest)
			return
		}
		terms, err := h.store.AcceptDownloadTermsWithPassword(ctx, h.siteID, id, credential.digest, input.Version, h.downloadPasswordProof(r, id))
		if err != nil {
			if errors.Is(err, storage.ErrDownloadPasswordRequired) {
				h.passwordRequired(w, r, id, api)
				return
			}
			termsError(w, r, id, true, termsStatus(err))
			return
		}
		writeTermsJSON(w, r, http.StatusOK, terms)
		return
	}
	if media != "application/x-www-form-urlencoded" {
		termsError(w, r, id, false, http.StatusUnsupportedMediaType)
		return
	}
	if err := r.ParseForm(); err != nil {
		termsError(w, r, id, false, http.StatusBadRequest)
		return
	}
	path := PathPrefix + id.String()
	if !credential.exists {
		if len(r.PostForm) != 1 || len(r.PostForm["token"]) != 1 {
			termsError(w, r, id, false, http.StatusBadRequest)
			return
		}
		token := strings.TrimSpace(r.PostForm.Get("token"))
		digest := tokenDigest(token)
		if digest == "" {
			termsError(w, r, id, false, http.StatusNotFound)
			return
		}
		policy, err := h.store.DownloadGrantPassword(ctx, h.siteID, id, digest)
		if err != nil {
			termsError(w, r, id, false, termsStatus(err))
			return
		}
		http.SetCookie(w, &http.Cookie{Name: h.grantCookie(id), Value: token, Path: path,
			Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Expires: policy.ExpiresAt.UTC()})
	} else {
		version, err := strconv.ParseInt(r.PostForm.Get("version"), 10, 64)
		if len(r.PostForm) != 2 || len(r.PostForm["version"]) != 1 || len(r.PostForm["accepted"]) != 1 ||
			r.PostForm.Get("accepted") != "true" || err != nil || version <= 0 {
			termsError(w, r, id, false, http.StatusBadRequest)
			return
		}
		if _, err := h.store.AcceptDownloadTermsWithPassword(ctx, h.siteID, id, credential.digest, version, h.downloadPasswordProof(r, id)); err != nil {
			if errors.Is(err, storage.ErrDownloadPasswordRequired) {
				h.passwordRequired(w, r, id, false)
				return
			}
			termsError(w, r, id, false, termsStatus(err))
			return
		}
	}
	w.Header().Set("Location", path+"/terms")
	w.WriteHeader(http.StatusSeeOther)
}

func termsStatus(err error) int {
	switch {
	case errors.Is(err, storage.ErrNotFound), errors.Is(err, storage.ErrInvalid):
		return http.StatusNotFound
	case errors.Is(err, storage.ErrConflict):
		return http.StatusPreconditionFailed
	default:
		return http.StatusServiceUnavailable
	}
}

func (h *downloadHandler) termsRequired(w http.ResponseWriter, r *http.Request, id uuid.UUID, bearer bool) {
	termsHeaders(w)
	w.Header().Set("Link", "<"+PathPrefix+id.String()+`/terms>; rel="terms-of-service"`)
	termsError(w, r, id, bearer || termsJSONRequested(r), http.StatusPreconditionRequired)
}

func termsHeaders(w http.ResponseWriter) {
	privateHeaders(w)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow, noarchive")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
}

func writeTermsJSON(w http.ResponseWriter, r *http.Request, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_ = json.NewEncoder(w).Encode(value)
	}
}

func termsError(w http.ResponseWriter, r *http.Request, id uuid.UUID, api bool, status int) {
	if api {
		code := strings.ToLower(strings.ReplaceAll(http.StatusText(status), " ", "_"))
		writeTermsJSON(w, r, status, map[string]string{"error": code})
		return
	}
	writeTermsPage(w, r, id, status, "error", storage.DownloadGrantTerms{})
}
