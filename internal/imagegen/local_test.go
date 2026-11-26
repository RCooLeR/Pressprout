package imagegen

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testSelection = `{"recipe":"sd-example","models":{"model":"checkpoints/example.safetensors"}}`

func TestLocalNativeJobs(t *testing.T) {
	posts, polls, cancels := 0, 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sdcpp/v1/img_gen":
			posts++
			var request struct {
				Prompt        string          `json:"prompt"`
				Model         json.RawMessage `json:"model"`
				Width, Height int
				Batch         int  `json:"batch_count"`
				Embed         bool `json:"embed_image_metadata"`
				Preview       string
				Output        string `json:"output_format"`
			}
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&request) != nil {
				t.Error("invalid native submission")
			}
			if request.Width != 512 || request.Height != 512 || request.Batch != 1 || request.Embed || request.Preview != "none" || request.Output != "png" || string(request.Model) != testSelection {
				t.Error("submission omitted bounded settings or exact model selection")
			}
			w.WriteHeader(202)
			_, _ = w.Write([]byte(`{"id":"job_01","kind":"img_gen","status":"queued","poll_url":"http://untrusted.invalid/private"}`))
		case "/sdcpp/v1/jobs/job_01":
			polls++
			if r.Method != "GET" {
				t.Error("poll must be GET")
			}
			if polls == 1 {
				_, _ = w.Write([]byte(`{"id":"job_01","kind":"img_gen","status":"generating"}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":"job_01","kind":"img_gen","status":"completed","result":{"output_format":"png","images":[{"index":0,"b64_json":"` + base64.StdEncoding.EncodeToString([]byte("untrusted encoded pixels")) + `"}]}}`))
		case "/sdcpp/v1/jobs/job_01/cancel":
			cancels++
			if r.Method != "POST" {
				t.Error("cancel must be POST")
			}
			_, _ = w.Write([]byte(`{"id":"job_01","kind":"img_gen","status":"generating","cancel_requested":true}`))
		default:
			t.Error("followed untrusted route")
		}
	}))
	defer server.Close()
	client, err := NewLocal(server.URL, testSelection)
	if err != nil {
		t.Fatal(err)
	}
	if client.Recipe() != "sd-example" {
		t.Fatal("wrong recipe identity")
	}
	hash := sha256.Sum256([]byte(testSelection))
	if client.SelectionFingerprint() != hex.EncodeToString(hash[:]) {
		t.Fatal("fingerprint differs from exact sent selection")
	}
	id, err := client.Submit(t.Context(), "A synthetic illustration")
	if err != nil || id != "job_01" {
		t.Fatalf("submission=%s %v", id, err)
	}
	result, err := client.Poll(t.Context(), id)
	if err != nil || result.State != StateGenerating || result.Image != nil {
		t.Fatal("unexpected nonterminal result")
	}
	if err := client.Cancel(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	result, err = client.Poll(t.Context(), id)
	if err != nil || result.State != StateCompleted || string(result.Image) != "untrusted encoded pixels" {
		t.Fatal("unexpected completion")
	}
	if posts != 1 || polls != 2 || cancels != 1 {
		t.Fatal("provider request retried or blocked on completion")
	}
}

func TestLocalConfiguration(t *testing.T) {
	for _, origin := range []string{"https://127.0.0.1", "http://example.com", "http://127.0.0.1/private", "http://user:secret@localhost", "http://127.0.0.1?q=private", "http://127.0.0.1:99999"} {
		if _, err := NewLocal(origin, testSelection); err == nil {
			t.Fatal("accepted unsafe origin")
		}
	}
	for _, selection := range []string{
		`sd-example`, `{"recipe":"sd-example"}`, `{"recipe":"@current","models":{"model":"checkpoints/file"}}`,
		`{"recipe":"one","recipe":"two","models":{"model":"file"}}`,
		`{"recipe":"one","models":{"model":"file","model":"other"}}`,
		`{"recipe":"one","models":{"model":"file"},"context":{"backend":"arbitrary"}}`,
		`{"recipe":"one","models":{"script":"file","model":"file"}}`,
		`{"recipe":"one","models":{"model":"../file"}}`,
		`{"recipe":"one","models":{"model":"https://host/file"}}`,
		`{"recipe":"one","models":{"model":"/absolute/file"}}`,
		`{"recipe":"one","models":{"model":"@root/../file"}}`,
	} {
		if _, err := NewLocal("http://localhost:8080", selection); err == nil {
			t.Fatal("accepted unsafe model selection")
		}
	}
	client, err := NewLocal("http://localhost:8080", `{"models":{"diffusion_model":"@root-123/diffusion_models/example.gguf","vae":"vae/decoder.safetensors"},"recipe":"example"}`)
	if err != nil || !strings.HasPrefix(client.origin, "http://127.0.0.1:") {
		t.Fatal("root-qualified selection or loopback pin failed")
	}
	transport := client.client.Transport.(*http.Transport)
	if transport.Proxy != nil || client.client.Timeout <= 0 {
		t.Fatal("unsafe transport settings")
	}
}

func TestLocalErrorClassification(t *testing.T) {
	for _, tc := range []struct {
		name         string
		status       int
		body         string
		submit, poll error
	}{
		{"bad request", 400, "private prompt", ErrRejected, ErrProtocol},
		{"queue full", 429, "private prompt", ErrRejected, ErrPollRetry},
		{"not loaded", 503, "private model path", ErrRejected, ErrPollRetry},
		{"server fault", 500, "private traceback", ErrAmbiguous, ErrPollRetry},
		{"gone", 410, "private", ErrAmbiguous, ErrJobMissing},
		{"redirect", 307, "private", ErrAmbiguous, ErrProtocol},
		{"invalid JSON", 202, "{private", ErrAmbiguous, ErrProtocol},
		{"bad response shape", 200, `{"id":"job_01","kind":"vid_gen","status":"completed"}`, ErrAmbiguous, ErrProtocol},
	} {
		t.Run(tc.name, func(t *testing.T) {
			posts := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "POST" {
					posts++
				}
				w.Header().Set("Location", "http://example.com/private")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			client, _ := NewLocal(server.URL, testSelection)
			if _, err := client.Submit(t.Context(), "Synthetic"); !errors.Is(err, tc.submit) || strings.Contains(err.Error(), "private") {
				t.Fatalf("submit error=%v", err)
			}
			if posts != 1 {
				t.Fatal("submission automatically retried")
			}
			if _, err := client.Poll(t.Context(), "job_01"); !errors.Is(err, tc.poll) {
				t.Fatalf("poll error=%v", err)
			}
		})
	}
}

func TestLocalTerminalAndInvalidResults(t *testing.T) {
	for name, reply := range map[string]string{
		"wrong job":       `{"id":"other","kind":"img_gen","status":"completed"}`,
		"duplicate key":   `{"id":"job_01","id":"job_01","kind":"img_gen","status":"queued"}`,
		"unknown status":  `{"id":"job_01","kind":"img_gen","status":"unknown"}`,
		"missing index":   `{"id":"job_01","kind":"img_gen","status":"completed","result":{"output_format":"png","images":[{"b64_json":"eA=="}]}}`,
		"multiple images": `{"id":"job_01","kind":"img_gen","status":"completed","result":{"output_format":"png","images":[{"index":0,"b64_json":"eA=="},{"index":1,"b64_json":"eA=="}]}}`,
		"bad base64":      `{"id":"job_01","kind":"img_gen","status":"completed","result":{"output_format":"png","images":[{"index":0,"b64_json":"http://private/image"}]}}`,
		"failed":          `{"id":"job_01","kind":"img_gen","status":"failed","error":{"code":"generation_failed","message":"private prompt"}}`,
		"cancelled":       `{"id":"job_01","kind":"img_gen","status":"cancelled"}`,
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(reply)) }))
			defer server.Close()
			client, _ := NewLocal(server.URL, testSelection)
			result, err := client.Poll(t.Context(), "job_01")
			want := ErrProtocol
			if name == "failed" {
				want = ErrJobFailed
				if result.State != StateFailed {
					t.Fatal("lost terminal state")
				}
			}
			if name == "cancelled" {
				want = ErrJobCancelled
				if result.State != StateCancelled {
					t.Fatal("lost terminal state")
				}
			}
			if !errors.Is(err, want) || strings.Contains(err.Error(), "private") {
				t.Fatalf("terminal result error=%v", err)
			}
		})
	}
}

func TestLocalBoundsAndCancellation(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = w.Write([]byte(strings.Repeat("x", maxReplyBytes+1)))
	}))
	defer server.Close()
	client, _ := NewLocal(server.URL, testSelection)
	for _, prompt := range []string{"", "\x00", strings.Repeat("x", 4097), "bad\xff"} {
		if _, err := client.Submit(t.Context(), prompt); !errors.Is(err, ErrRejected) {
			t.Fatal("invalid prompt was not rejected")
		}
	}
	for _, id := range []string{"../job", "job?query", "http://remote", "job%2fother"} {
		if _, err := client.Poll(t.Context(), id); !errors.Is(err, ErrProtocol) {
			t.Fatal("invalid job ID accepted")
		}
	}
	if requests != 0 {
		t.Fatal("invalid request reached provider")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := client.Submit(ctx, "Synthetic"); !errors.Is(err, ErrRejected) || !errors.Is(err, context.Canceled) {
		t.Fatal("pre-dispatch cancellation is not certain rejection")
	}
	if _, err := client.Poll(t.Context(), "job_01"); !errors.Is(err, ErrProtocol) {
		t.Fatalf("oversized status error=%v", err)
	}
}

type testTransport func(*http.Request) (*http.Response, error)

func (f testTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLocalTransportFailuresAreSanitizedAndNotResubmitted(t *testing.T) {
	client, _ := NewLocal("http://127.0.0.1:8080", testSelection)
	calls := 0
	client.client.Transport = testTransport(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("private prompt and backend URL")
	})
	if _, err := client.Submit(t.Context(), "Synthetic"); !errors.Is(err, ErrAmbiguous) || strings.Contains(err.Error(), "private") {
		t.Fatalf("ambiguous error=%v", err)
	}
	if calls != 1 {
		t.Fatal("ambiguous submission retried")
	}
	if _, err := client.Poll(t.Context(), "job_01"); !errors.Is(err, ErrPollRetry) || strings.Contains(err.Error(), "private") {
		t.Fatalf("poll transport error=%v", err)
	}
	if err := client.Cancel(t.Context(), "job_01"); !errors.Is(err, ErrPollRetry) || strings.Contains(err.Error(), "private") {
		t.Fatalf("cancel transport error=%v", err)
	}
}

func TestLocalCancelOutcomes(t *testing.T) {
	for status, want := range map[int]error{404: ErrJobMissing, 410: ErrJobMissing, 429: ErrPollRetry, 503: ErrPollRetry, 409: ErrCancelConflict} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
		client, _ := NewLocal(server.URL, testSelection)
		if err := client.Cancel(t.Context(), "job_01"); !errors.Is(err, want) {
			t.Fatalf("cancel HTTP%d error=%v", status, err)
		}
		server.Close()
	}
}
