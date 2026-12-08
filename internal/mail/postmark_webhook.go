package mail

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const maxPostmarkEventBody = 256 << 10

// LoadPostmarkEventKey reads the independent 32-byte recipient correlation key.
func LoadPostmarkEventKey(path string) (*storage.PostmarkEventKey, error) {
	data, err := readRouteFile(path, 66)
	if err != nil {
		return nil, errors.New("read Postmark event key file")
	}
	defer clear(data)
	value := bytes.TrimSuffix(data, []byte("\n"))
	if len(value) != len(data) {
		value = bytes.TrimSuffix(value, []byte("\r"))
	}
	var raw [32]byte
	defer clear(raw[:])
	if len(value) != 64 {
		return nil, errors.New("Postmark event key must contain 64 hexadecimal characters")
	}
	if _, err = hex.Decode(raw[:], value); err != nil {
		return nil, errors.New("Postmark event key must contain 64 hexadecimal characters")
	}
	return storage.NewPostmarkEventKey(raw), nil
}

// PostmarkAuthFingerprint validates and fingerprints a deployment-owned Basic credential.
func PostmarkAuthFingerprint(username, password string) (string, error) {
	if len(username) == 0 || len(username) > 128 || strings.ContainsAny(username, ":\r\n") || len(password) != 64 {
		return "", errors.New("invalid Postmark event credentials")
	}
	for _, c := range username {
		if c < 0x21 || c > 0x7e {
			return "", errors.New("invalid Postmark event credentials")
		}
	}
	if _, err := hex.DecodeString(password); err != nil {
		return "", errors.New("invalid Postmark event credentials")
	}
	digest := sha256.Sum256([]byte("pressprout-postmark-auth-v1\x00" + username + "\x00" + password))
	return hex.EncodeToString(digest[:]), nil
}

func readPostmarkPassword(path string) (string, error) {
	data, err := readRouteFile(path, 66)
	if err != nil {
		return "", errors.New("read Postmark event password file")
	}
	defer clear(data)
	value := bytes.TrimSuffix(data, []byte("\n"))
	if len(value) != len(data) {
		value = bytes.TrimSuffix(value, []byte("\r"))
	}
	return string(value), nil
}

type postmarkPayload struct {
	RecordType    string `json:"RecordType"`
	MessageStream string `json:"MessageStream"`
	ServerID      int64  `json:"ServerID"`
	MessageID     string `json:"MessageID"`
	Recipient     string `json:"Recipient"`
	Email         string `json:"Email"`
	DeliveredAt   string `json:"DeliveredAt"`
	BouncedAt     string `json:"BouncedAt"`
	ID            int64  `json:"ID"`
	TypeCode      int    `json:"TypeCode"`
}

// PostmarkEventHandler handles one site's optional, deployment-configured webhook.
// TLS and any network allowlist belong to the host/reverse proxy.
type PostmarkEventHandler struct {
	Store                  *storage.Store
	SiteID                 uuid.UUID
	Username, PasswordFile string
	Key                    *storage.PostmarkEventKey
}

func (h *PostmarkEventHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if h.Store == nil || h.SiteID == uuid.Nil || h.Key == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	generation, err := strconv.ParseInt(r.PathValue("generation"), 10, 64)
	if err != nil || generation <= 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	password, err := readPostmarkPassword(h.PasswordFile)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	fingerprint, err := PostmarkAuthFingerprint(h.Username, password)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	suppliedUser, suppliedPassword, ok := r.BasicAuth()
	expected := sha256.Sum256([]byte(h.Username + "\x00" + password))
	supplied := sha256.Sum256([]byte(suppliedUser + "\x00" + suppliedPassword))
	if len(r.Header.Values("Authorization")) != 1 || !ok || subtle.ConstantTimeCompare(expected[:], supplied[:]) != 1 {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Header.Get("Content-Encoding") != "" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxPostmarkEventBody+1))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if len(data) > maxPostmarkEventBody {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	var payload postmarkPayload
	if json.Unmarshal(data, &payload) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	messageID, err := uuid.Parse(payload.MessageID)
	if err != nil || messageID == uuid.Nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	event := storage.PostmarkEvent{MessageID: messageID.String(), ServerID: payload.ServerID, Stream: payload.MessageStream, BounceID: payload.ID, BounceType: payload.TypeCode}
	var when string
	switch payload.RecordType {
	case "Delivery":
		event.Kind = "delivery"
		event.Recipient = payload.Recipient
		when = payload.DeliveredAt
	case "Bounce":
		event.Kind = "bounce"
		event.Recipient = payload.Email
		when = payload.BouncedAt
	case "SpamComplaint":
		event.Kind = "complaint"
		event.Recipient = payload.Email
		when = payload.BouncedAt
	default:
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	event.OccurredAt, err = time.Parse(time.RFC3339Nano, when)
	if err != nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	traces := r.Header.Values("X-PM-Webhook-Trace-Id")
	if len(traces) > 1 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if len(traces) == 1 {
		event.TraceID = traces[0]
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	_, err = h.Store.IngestPostmarkEvent(ctx, h.SiteID, generation, fingerprint, h.Key, event)
	if err != nil {
		if errors.Is(err, storage.ErrInvalid) {
			w.WriteHeader(http.StatusUnprocessableEntity)
		} else if errors.Is(err, storage.ErrPostmarkEventConfiguration) {
			w.WriteHeader(http.StatusServiceUnavailable)
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		return
	}
	w.WriteHeader(http.StatusOK)
}

// PostmarkAuthFingerprintFromFile reads a worker-host password without exposing it to callers.
func PostmarkAuthFingerprintFromFile(username, path string) (string, error) {
	password, err := readPostmarkPassword(path)
	if err != nil {
		return "", err
	}
	return PostmarkAuthFingerprint(username, password)
}
