// Package imagegen submits bounded private image jobs to an operator's local server.
// It does not install models, approve images, register files or publish content.
package imagegen

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// MaxImageBytes bounds a single encoded provider image before safe staging.
const MaxImageBytes = 4 << 20

// Native job state constants mirror the stable-diffusion.cpp async protocol.
const (
	StateQueued     = "queued"
	StateGenerating = "generating"
	StateCompleted  = "completed"
	StateFailed     = "failed"
	StateCancelled  = "cancelled"
)

const maxReplyBytes = 6 << 20
const maxJobReplyBytes = 16384

var (
	// ErrRejected means no new job was accepted. An explicit new attempt is safe.
	ErrRejected = errors.New("image generation submission rejected")
	// ErrAmbiguous means submission may have succeeded; never automatically resubmit.
	ErrAmbiguous = errors.New("image generation submission outcome unknown")
	// ErrPollRetry identifies a transient status lookup or cancellation failure.
	ErrPollRetry = errors.New("image generation status temporarily unavailable")
	// ErrJobMissing means the provider no longer has the job (404 or 410).
	ErrJobMissing = errors.New("image generation job missing")
	// ErrProtocol means a response cannot be safely interpreted; do not resubmit.
	ErrProtocol = errors.New("invalid image generation response")
	// ErrJobFailed identifies a terminal provider failure; private details are omitted.
	ErrJobFailed = errors.New("image generation job failed")
	// ErrJobCancelled identifies a terminal cancellation.
	ErrJobCancelled = errors.New("image generation job cancelled")
	// ErrCancelConflict means the provider rejected cancellation for this job.
	ErrCancelConflict = errors.New("image generation cancellation conflict")
)

var recipeID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
var jobID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// Local is a concurrency-safe stable-diffusion.cpp native async client.
// Its zero value is unusable. Requests never automatically retry.
type Local struct {
	origin               string
	selection            json.RawMessage
	recipe               string
	selectionFingerprint string
	client               *http.Client
}

// Result contains a native job state and, only on completion, one encoded image.
// Image is untrusted provider output; pass it through safe staging before storage.
type Result struct {
	State string
	Image []byte
}

// NewLocal accepts an HTTP loopback origin and a strict JSON native model selection.
// localhost is pinned to 127.0.0.1; proxies and redirects are disabled.
// Selection permits only recipe and models, requires explicit model weights,
// and is sent in every job. Catalog IDs are requested provenance, not verified
// weight digests; the trusted local server resolves and executes the selection.
func NewLocal(origin, model string) (*Local, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return nil, errors.New("image generation origin must be an HTTP loopback origin")
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, errors.New("image generation origin must use a loopback host")
	}
	if port := u.Port(); port != "" {
		if _, err := net.LookupPort("tcp", port); err != nil {
			return nil, errors.New("invalid image generation port")
		}
	}
	selection, err := parseSelection(model)
	if err != nil {
		return nil, err
	}
	canonical, err := json.Marshal(selection)
	if err != nil {
		return nil, errors.New("invalid image generation selection")
	}
	fingerprint := sha256.Sum256(canonical)
	if host == "localhost" {
		port := u.Port()
		if port == "" {
			port = "80"
		}
		u.Host = net.JoinHostPort("127.0.0.1", port)
	}
	u.Path = ""
	transport := &http.Transport{DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext, ResponseHeaderTimeout: 15 * time.Second, IdleConnTimeout: 30 * time.Second, MaxIdleConnsPerHost: 2}
	return &Local{origin: u.String(), selection: canonical, recipe: selection.Recipe, selectionFingerprint: hex.EncodeToString(fingerprint[:]), client: &http.Client{Transport: transport, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// Submit queues one 512x512 image and immediately returns the validated job ID.
// Prompt must be nonempty UTF-8, at most 4096 bytes, without control characters
// other than ordinary whitespace. Metadata and intermediate previews are disabled.
// ErrAmbiguous must never trigger another automatic submission.
func (l *Local) Submit(ctx context.Context, prompt string) (string, error) {
	if l == nil || l.client == nil || !validPrompt(prompt) {
		return "", ErrRejected
	}
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("%w: %w", ErrRejected, err)
	}
	body, err := json.Marshal(map[string]any{
		"prompt": prompt, "model": l.selection,
		"width": 512, "height": 512, "batch_count": 1, "output_format": "png",
		"lora": []any{}, "embed_image_metadata": false, "preview": "none", "hires": map[string]bool{"enabled": false},
	})
	if err != nil {
		return "", ErrRejected
	}
	status, data, err := l.request(ctx, http.MethodPost, "/sdcpp/v1/img_gen", body, maxJobReplyBytes)
	if err != nil {
		return "", classified(ErrAmbiguous, ctx)
	}
	if status != http.StatusAccepted {
		if status == 400 || status == 401 || status == 403 || status == 404 || status == 405 || status == 413 || status == 415 || status == 422 || status == 429 || status == 503 {
			return "", ErrRejected
		}
		return "", ErrAmbiguous
	}
	var reply job
	if jsonv2.Unmarshal(data, &reply) != nil || !jobID.MatchString(reply.ID) || reply.Kind != "img_gen" || (reply.Status != "queued" && reply.Status != "generating") {
		return "", ErrAmbiguous
	}
	return reply.ID, nil
}

// Poll performs exactly one read using a reconstructed path, never a poll_url.
// queued/generating are nonterminal; completed includes one bounded image.
// Terminal failed/cancelled states retain State and return their named sentinel.
func (l *Local) Poll(ctx context.Context, id string) (Result, error) {
	if l == nil || l.client == nil || !jobID.MatchString(id) {
		return Result{}, ErrProtocol
	}
	status, data, err := l.request(ctx, http.MethodGet, "/sdcpp/v1/jobs/"+id, nil, maxReplyBytes)
	if err != nil {
		if errors.Is(err, ErrProtocol) {
			return Result{}, ErrProtocol
		}
		return Result{}, classified(ErrPollRetry, ctx)
	}
	if err := lookupStatus(status); err != nil {
		return Result{}, err
	}
	var reply job
	if jsonv2.Unmarshal(data, &reply) != nil || reply.ID != id || reply.Kind != "img_gen" {
		return Result{}, ErrProtocol
	}
	result := Result{State: reply.Status}
	if reply.Status != StateCompleted && reply.Result != nil {
		return result, ErrProtocol
	}
	if (reply.Status == StateCompleted || reply.Status == StateQueued || reply.Status == StateGenerating) && len(reply.Error) > 0 && !bytes.Equal(bytes.TrimSpace(reply.Error), []byte("null")) {
		return result, ErrProtocol
	}
	switch reply.Status {
	case "queued", "generating":
		return result, nil
	case "failed":
		return result, ErrJobFailed
	case "cancelled":
		return result, ErrJobCancelled
	case "completed":
		if reply.Result == nil || reply.Result.OutputFormat != "png" || len(reply.Result.Images) != 1 || (reply.Result.Images[0].Index == nil || *reply.Result.Images[0].Index != 0) || reply.Result.Images[0].Base64 == "" {
			return result, ErrProtocol
		}
		encoded := reply.Result.Images[0].Base64
		if len(encoded) > base64.StdEncoding.EncodedLen(MaxImageBytes) {
			return result, ErrProtocol
		}
		image, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if err != nil || len(image) == 0 || len(image) > MaxImageBytes {
			return result, ErrProtocol
		}
		result.Image = image
		return result, nil
	default:
		return Result{}, ErrProtocol
	}
}

// Cancel asks the provider to stop an existing job, without waiting for it to stop.
// A nil error is acknowledgment only; Poll confirms terminal cancellation.
func (l *Local) Cancel(ctx context.Context, id string) error {
	if l == nil || l.client == nil || !jobID.MatchString(id) {
		return ErrProtocol
	}
	status, data, err := l.request(ctx, http.MethodPost, "/sdcpp/v1/jobs/"+id+"/cancel", []byte(`{}`), maxJobReplyBytes)
	if err != nil {
		if errors.Is(err, ErrProtocol) {
			return ErrProtocol
		}
		return classified(ErrPollRetry, ctx)
	}
	if status == http.StatusConflict {
		return ErrCancelConflict
	}
	if err := lookupStatus(status); err != nil {
		return err
	}
	var reply job
	if jsonv2.Unmarshal(data, &reply) != nil || reply.ID != id || reply.Kind != "img_gen" {
		return ErrProtocol
	}
	switch reply.Status {
	case "queued", "generating", "completed", "failed", "cancelled":
		return nil
	}
	return ErrProtocol
}

type job struct {
	ID     string          `json:"id"`
	Kind   string          `json:"kind"`
	Status string          `json:"status"`
	Error  json.RawMessage `json:"error"`
	Result *struct {
		OutputFormat string `json:"output_format"`
		Images       []struct {
			Index  *int   `json:"index"`
			Base64 string `json:"b64_json"`
		} `json:"images"`
	} `json:"result"`
}

func (l *Local) request(ctx context.Context, method, path string, body []byte, limit int64) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, l.origin+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := l.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	// Error bodies can contain prompts, filenames or backend diagnostics.
	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusAccepted {
		return response.StatusCode, nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return response.StatusCode, nil, err
	}
	if int64(len(data)) > limit {
		return response.StatusCode, nil, ErrProtocol
	}
	return response.StatusCode, data, nil
}

func lookupStatus(status int) error {
	if status == 404 || status == 410 {
		return ErrJobMissing
	}
	if status == 408 || status == 429 || status >= 500 {
		return ErrPollRetry
	}
	if status != http.StatusOK {
		return ErrProtocol
	}
	return nil
}

func classified(category error, ctx context.Context) error {
	if ctx.Err() != nil {
		return fmt.Errorf("%w: %w", category, ctx.Err())
	}
	return category
}

func validPrompt(prompt string) bool {
	return strings.TrimSpace(prompt) != "" && len(prompt) <= 4096 && utf8.ValidString(prompt) && strings.IndexFunc(prompt, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' }) == -1
}

// Recipe returns the configured native catalog recipe ID, not a weight identity.
func (l *Local) Recipe() string { return l.recipe }

// SelectionFingerprint is SHA256 hex of the canonical native selection sent.
// It does not attest to the contents of files resolved by the trusted server.
func (l *Local) SelectionFingerprint() string { return l.selectionFingerprint }

type modelSelection struct {
	Recipe string            `json:"recipe"`
	Models map[string]string `json:"models"`
}

func parseSelection(raw string) (modelSelection, error) {
	var selection modelSelection
	if len(raw) > 16384 || jsonv2.Unmarshal([]byte(raw), &selection, jsonv2.RejectUnknownMembers(true)) != nil || !recipeID.MatchString(selection.Recipe) || selection.Recipe == "." || selection.Recipe == ".." || len(selection.Models) == 0 || len(selection.Models) > 32 || (selection.Models["tae"] != "" && selection.Models["taesd"] != "") || (selection.Models["model"] == "" && selection.Models["diffusion_model"] == "") {
		return selection, errors.New("invalid image generation model selection")
	}
	for slot, id := range selection.Models {
		if !allowedModelSlot(slot) || !catalogID(id) {
			return selection, errors.New("invalid image generation model component")
		}
	}
	return selection, nil
}

func allowedModelSlot(slot string) bool {
	switch slot {
	case "model", "diffusion_model", "high_noise_diffusion_model", "uncond_diffusion_model", "clip_l", "clip_g", "t5xxl", "llm", "audio_encoder", "embeddings_connectors", "clip_vision", "llm_vision", "vae", "audio_vae", "tae", "taesd", "tokenizer", "control_net", "ip_adapter", "motion_module", "photo_maker", "pulid_weights":
		return true
	}
	return false
}

func catalogID(id string) bool {
	if id == "" || len(id) > 1024 || !utf8.ValidString(id) || strings.ContainsAny(id, `\:?#%<>`) || strings.IndexFunc(id, unicode.IsControl) != -1 {
		return false
	}
	parts := strings.Split(id, "/")
	if strings.HasPrefix(parts[0], "@") {
		if len(parts) < 2 || !jobID.MatchString(strings.TrimPrefix(parts[0], "@")) {
			return false
		}
		parts = parts[1:]
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}
