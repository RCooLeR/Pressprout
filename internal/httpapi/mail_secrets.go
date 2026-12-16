package httpapi

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/mail"
)

const maxManagedSecretBytes = 1024

var managedSecretKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,47}$`)

type mailSecretMeta struct {
	BaseVersion   int64  `json:"base_version,omitempty"`
	RoutesVersion int64  `json:"routes_version,omitempty"`
	Key           string `json:"key"`
	Path          string `json:"path"`
	Exists        bool   `json:"exists"`
	UpdatedAt     string `json:"updated_at,omitempty"`
}

func validManagedSecretKey(key string) bool {
	return managedSecretKeyPattern.MatchString(key)
}

func (a *API) mailSecretsEnabled() bool {
	return a.mailSecretsDir != "" && filepath.IsAbs(a.mailSecretsDir)
}

func (a *API) openMailSecretsRoot() (*os.Root, error) {
	if !a.mailSecretsEnabled() {
		return nil, errors.New("managed mail secrets directory is not configured")
	}
	if err := os.MkdirAll(a.mailSecretsDir, 0o700); err != nil {
		return nil, err
	}
	return os.OpenRoot(a.mailSecretsDir)
}

func (a *API) mailSecretKeys() []string {
	if !a.mailSecretsEnabled() {
		return nil
	}
	entries, err := os.ReadDir(a.mailSecretsDir)
	if err != nil {
		return nil
	}
	keys := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if validManagedSecretKey(name) {
			keys = append(keys, name)
		}
	}
	sort.Strings(keys)
	return keys
}

// saveMailSecret writes a single mail credential (SMTP password or API token)
// atomically to a 0600 file inside the configured --mail-secrets-dir.
// It never echoes the secret back and never stores it in SQL.
func (a *API) saveMailSecret(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageMail(w, p) {
		return
	}
	if !a.mailSecretsEnabled() {
		problem(w, http.StatusConflict, "secrets-disabled", "Start Pressprout with --mail-secrets-dir (PRESSPROUT_MAIL_SECRETS_DIR) to save mail secrets from the desk.")
		return
	}
	key := r.PathValue("key")
	if !validManagedSecretKey(key) {
		problem(w, http.StatusUnprocessableEntity, "secret-key", "Secret key must start with a lowercase letter and use only lowercase letters, digits, hyphens, or underscores (up to 48 characters).")
		return
	}
	var in struct {
		Value string `json:"value"`
	}
	if !decode(w, r, &in, 4<<10) {
		return
	}
	value := strings.TrimRight(in.Value, "\r\n")
	if value == "" || len(value) > maxManagedSecretBytes {
		problem(w, http.StatusUnprocessableEntity, "secret-value", "Enter a non-empty secret value of at most 1024 bytes.")
		return
	}
	if strings.ContainsAny(value, "\r\n\x00") {
		problem(w, http.StatusUnprocessableEntity, "secret-value", "Mail secrets must be a single line without null or newline characters.")
		return
	}
	root, err := a.openMailSecretsRoot()
	if err != nil {
		failure(w, err)
		return
	}
	defer func() { _ = root.Close() }()

	tmpName := "." + key + ".tmp"
	f, err := root.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		failure(w, err)
		return
	}
	if _, err := f.WriteString(value + "\n"); err != nil {
		_ = f.Close()
		_ = root.Remove(tmpName)
		failure(w, err)
		return
	}
	if err := f.Close(); err != nil {
		_ = root.Remove(tmpName)
		failure(w, err)
		return
	}
	if err := root.Rename(tmpName, key); err != nil {
		_ = root.Remove(tmpName)
		failure(w, err)
		return
	}
	meta := mailSecretMeta{
		Key: key, Path: filepath.Join(a.mailSecretsDir, key), Exists: true,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	routes, err := a.store.MailRoutes(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	used, err := mail.RoutesReferenceFile(routes.Document, meta.Path)
	if err != nil {
		failure(w, err)
		return
	}
	if used {
		updated, err := a.store.ReloadMailRoutes(r.Context(), a.siteID, p.UserID, routes.Version)
		if err != nil {
			failure(w, err)
			return
		}
		meta.BaseVersion, meta.RoutesVersion = routes.Version, updated.Version
	}
	writeJSON(w, http.StatusOK, meta)
}

func (a *API) deleteMailSecret(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageMail(w, p) {
		return
	}
	if !a.mailSecretsEnabled() {
		problem(w, http.StatusConflict, "secrets-disabled", "Managed mail secrets directory is not configured.")
		return
	}
	key := r.PathValue("key")
	if !validManagedSecretKey(key) {
		problem(w, http.StatusUnprocessableEntity, "secret-key", "Invalid secret key.")
		return
	}
	root, err := a.openMailSecretsRoot()
	if err != nil {
		failure(w, err)
		return
	}
	defer func() { _ = root.Close() }()
	routes, err := a.store.MailRoutes(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	used, err := mail.RoutesReferenceFile(routes.Document, filepath.Join(a.mailSecretsDir, key))
	if err != nil {
		failure(w, err)
		return
	}
	if used {
		problem(w, http.StatusConflict, "mail-file-in-use", "Detach this file from all connections and save the routes before deleting it.")
		return
	}
	if err := root.Remove(key); err != nil && !errors.Is(err, os.ErrNotExist) {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, mailSecretMeta{
		Key:    key,
		Path:   filepath.Join(a.mailSecretsDir, key),
		Exists: false,
	})
}

func (a *API) testMailConnection(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageMail(w, p) {
		return
	}
	var req mail.ProbeRequest
	if !decode(w, r, &req, 4<<10) {
		return
	}
	result := mail.TestConnection(r.Context(), req)
	writeJSON(w, http.StatusOK, result)
}
