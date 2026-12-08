package mail

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// FailureAlerts delivers safe failure records to one site's fixed operator sink.
type FailureAlerts struct {
	site  uuid.UUID
	url   string
	token string
	http  *http.Client
}

type FailureAlertReceipt struct {
	EventID uuid.UUID `json:"event_id"`
	State   string    `json:"notification_state"`
}

// LoadFailureAlerts validates local settings without contacting the endpoint.
func LoadFailureAlerts(path string, site uuid.UUID) (*FailureAlerts, error) {
	raw, err := readRouteFile(path, 16<<10)
	if err != nil {
		return nil, errors.New("read mail alert configuration")
	}
	var settings struct {
		Version   int       `json:"version"`
		SiteID    uuid.UUID `json:"site_id"`
		Endpoint  string    `json:"endpoint"`
		TokenFile *string   `json:"token_file"`
	}
	if !validRouteDocument(raw) || jsonv2.Unmarshal(raw, &settings, jsonv2.RejectUnknownMembers(true)) != nil ||
		settings.Version != 1 || site == uuid.Nil || settings.SiteID != site {
		return nil, errors.New("mail alert configuration is invalid or belongs to another site")
	}
	endpoint, err := url.ParseRequestURI(settings.Endpoint)
	if err != nil || !validFailureAlertEndpoint(endpoint) {
		return nil, errors.New("mail alert endpoint must be HTTPS or a literal loopback HTTP URL")
	}
	var token string
	if settings.TokenFile != nil {
		secretFile := *settings.TokenFile
		if !filepath.IsAbs(secretFile) {
			secretFile = filepath.Join(filepath.Dir(path), secretFile)
		}
		secret, err := readRouteFile(secretFile, 4098)
		token = strings.TrimSuffix(strings.TrimSuffix(string(secret), "\n"), "\r")
		if err != nil || len(token) == 0 || len(token) > 4096 ||
			strings.ContainsFunc(token, func(r rune) bool { return r < 0x21 || r > 0x7e }) {
			return nil, errors.New("invalid mail alert token file")
		}
	}
	return &FailureAlerts{site: site, url: endpoint.String(), token: token, http: &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}, nil
}

func validFailureAlertEndpoint(u *url.URL) bool {
	if u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" ||
		u.ForceQuery || u.Fragment != "" || strings.Contains(u.Path, "#") {
		return false
	}
	ip, _ := netip.ParseAddr(u.Hostname())
	return u.Scheme == "https" || (u.Scheme == "http" && ip.IsLoopback())
}

// RunNext claims at most one due event. The sink must acknowledge only
// after recording Idempotency-Key durably and accept retries of the same key.
func (f *FailureAlerts) RunNext(ctx context.Context, store *storage.Store) (FailureAlertReceipt, error) {
	claim, err := store.ClaimMailFailureAlert(ctx, f.site)
	if err != nil {
		return FailureAlertReceipt{}, err
	}
	acknowledged := f.post(ctx, claim.Alert)
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := store.FinishMailFailureAlert(finish, claim, acknowledged); err != nil {
		return FailureAlertReceipt{}, err
	}
	state := "retry_wait"
	if acknowledged {
		state = "delivered"
	}
	return FailureAlertReceipt{EventID: claim.Alert.ID, State: state}, nil
}

func (f *FailureAlerts) post(ctx context.Context, alert storage.MailFailureAlert) bool {
	body, err := json.Marshal(struct {
		Type string `json:"type"`
		storage.MailFailureAlert
	}{Type: "mail.failure.v1", MailFailureAlert: alert})
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.url, bytes.NewReader(body))
	if err != nil {
		return false
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", alert.ID.String())
	if f.token != "" {
		req.Header.Set("Authorization", "Bearer "+f.token)
	}
	response, err := f.http.Do(req)
	if err != nil {
		return false
	}
	response.Body.Close()
	return response.StatusCode >= 200 && response.StatusCode < 300
}
