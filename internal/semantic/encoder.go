package semantic

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/RCooLeR/kit/httpclient"
)

const (
	MaxPassageBatch    = 16
	maxInputBytes      = 2048
	queryPrefix        = "Instruct: Given a question, retrieve passages that answer the question.\nQuery: "
	gemmaQueryPrefix   = "task: search result | query: "
	gemmaPassagePrefix = "title: none | text: "
)

var (
	qwenModel   = regexp.MustCompile(`^qwen3-embedding:(0\.6b|4b|8b)$`)
	modelDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// Encoder uses a dedicated, digest-pinned embedding model served on loopback.
type Encoder struct {
	origin, model, digest, profile string
	queryPrefix, passagePrefix     string
	dimensions                     int
	transport                      http.RoundTripper
}

// DefaultDimensions selects the existing Qwen3 default or EmbeddingGemma's native width.
// NewEncoder still validates the selected model and any explicit dimension override.
func DefaultDimensions(model string) int {
	if model == "embeddinggemma:300m" {
		return 768
	}
	return 1024
}

func NewEncoder(origin, model, digest string, dimensions int) (*Encoder, error) {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(origin, "#") {
		return nil, errors.New("semantic encoder requires a loopback HTTP origin")
	}
	if u.Hostname() == "localhost" {
		port := u.Port()
		u.Host = "127.0.0.1"
		if port != "" {
			u.Host = net.JoinHostPort("127.0.0.1", port)
		}
	}
	if !net.ParseIP(u.Hostname()).IsLoopback() {
		return nil, errors.New("semantic encoder requires a loopback HTTP origin")
	}
	digest = strings.TrimPrefix(digest, "sha256:")
	gemma := model == "embeddinggemma:300m"
	if (!qwenModel.MatchString(model) && !gemma) || !modelDigest.MatchString(digest) || dimensions < 1 || dimensions > 4096 {
		return nil, errors.New("invalid pinned embedding model, digest, or dimensions")
	}
	if gemma && dimensions != 128 && dimensions != 256 && dimensions != 512 && dimensions != 768 {
		return nil, errors.New("EmbeddingGemma requires 128, 256, 512, or 768 dimensions")
	}
	u.Path = ""
	transport := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
		TLSHandshakeTimeout: 3 * time.Second,
		MaxIdleConnsPerHost: 2,
		IdleConnTimeout:     30 * time.Second,
	}
	query, passage := queryPrefix, ""
	if gemma {
		query, passage = gemmaQueryPrefix, gemmaPassagePrefix
	}
	// Preserve the Qwen3 profile so existing indexes remain usable. Gemma also
	// fingerprints its document instruction, which the Ollama embed API does not add.
	profile := fmt.Sprintf("%s\n%s\n%d\n%s\n%s", model, digest, dimensions, query, passageFormat)
	if gemma {
		profile += "\n" + passage
	}
	fingerprint := sha256.Sum256([]byte(profile))
	return &Encoder{origin: u.String(), model: model, digest: digest, dimensions: dimensions, profile: hex.EncodeToString(fingerprint[:]),
		queryPrefix: query, passagePrefix: passage, transport: transport}, nil
}

func (e *Encoder) Profile() string { return e.profile }

func (e *Encoder) Query(ctx context.Context, text string) ([]float32, error) {
	text = strings.TrimSpace(text)
	if !validEmbeddingInput(text) {
		return nil, errors.New("invalid semantic query text")
	}
	vectors, err := e.embed(ctx, []string{e.queryPrefix + text})
	if err != nil {
		return nil, err
	}
	return vectors[0], nil
}

func (e *Encoder) Passages(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 || len(texts) > MaxPassageBatch {
		return nil, errors.New("invalid semantic passage batch size")
	}
	for _, text := range texts {
		if !validEmbeddingInput(text) {
			return nil, errors.New("invalid semantic passage text")
		}
	}
	if e.passagePrefix != "" {
		formatted := make([]string, len(texts))
		for i, text := range texts {
			formatted[i] = e.passagePrefix + text
		}
		texts = formatted
	}
	return e.embed(ctx, texts)
}

func validEmbeddingInput(text string) bool {
	return len(text) <= maxInputBytes && utf8.ValidString(text) && strings.TrimSpace(text) != "" && !strings.ContainsRune(text, 0)
}

func (e *Encoder) embed(ctx context.Context, texts []string) ([][]float32, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if err := e.checkDigest(ctx); err != nil {
		return nil, err
	}
	request := struct {
		Model      string   `json:"model"`
		Input      []string `json:"input"`
		Truncate   bool     `json:"truncate"`
		Dimensions int      `json:"dimensions"`
	}{Model: e.model, Input: texts, Dimensions: e.dimensions}
	payload, err := json.Marshal(request)
	if err != nil {
		return nil, errors.New("could not encode semantic request")
	}
	var result struct {
		Model      string      `json:"model"`
		Embeddings [][]float32 `json:"embeddings"`
	}
	if err := e.read(ctx, http.MethodPost, "/api/embed", payload, 2<<20, &result); err != nil {
		return nil, err
	}
	if result.Model != e.model || len(result.Embeddings) != len(texts) {
		return nil, errors.New("invalid semantic encoder response")
	}
	for _, vector := range result.Embeddings {
		if len(vector) != e.dimensions {
			return nil, errors.New("invalid semantic vector dimensions")
		}
		var norm float64
		for _, value := range vector {
			norm += float64(value) * float64(value)
		}
		if norm == 0 || math.IsNaN(norm) || math.IsInf(norm, 0) {
			return nil, errors.New("invalid semantic vector")
		}
	}
	// Check both sides of inference so a tag replaced during the request cannot
	// normally mix vectors from different releases under the same profile.
	if err := e.checkDigest(ctx); err != nil {
		return nil, err
	}
	return result.Embeddings, nil
}

func (e *Encoder) checkDigest(ctx context.Context) error {
	var tags struct {
		Models []struct{ Name, Digest string } `json:"models"`
	}
	if err := e.read(ctx, http.MethodGet, "/api/tags", nil, 512<<10, &tags); err != nil {
		return err
	}
	matches := 0
	for _, tagged := range tags.Models {
		if tagged.Name == e.model {
			if strings.TrimPrefix(tagged.Digest, "sha256:") != e.digest {
				return errors.New("semantic encoder model digest changed")
			}
			matches++
		}
	}
	if matches != 1 {
		return errors.New("pinned semantic encoder model is unavailable")
	}
	return nil
}

func (e *Encoder) read(ctx context.Context, method, path string, payload []byte, limit int64, out any) error {
	origin, err := url.Parse(e.origin)
	if err != nil {
		return errors.New("could not prepare semantic encoder request")
	}
	client, err := httpclient.New(httpclient.Options{
		Transport: e.transport, Timeout: 30 * time.Second, MaxRequestBytes: 512 << 10, MaxResponseBytes: limit,
		Destination: func(target *url.URL) bool { return target.Scheme == origin.Scheme && target.Host == origin.Host },
	})
	if err != nil {
		return errors.New("could not prepare semantic encoder request")
	}
	header := make(http.Header)
	if payload != nil {
		header.Set("Content-Type", "application/json")
	}
	response, err := client.Do(ctx, httpclient.Request{Method: method, URL: e.origin + path, Header: header, Body: payload})
	if response.StatusCode != 0 && response.StatusCode != http.StatusOK {
		return errors.New("semantic encoder rejected request")
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if response.StatusCode != 0 {
			return errors.New("invalid semantic encoder response")
		}
		return errors.New("semantic encoder request failed")
	}
	if json.Unmarshal(response.Body, out) != nil {
		return errors.New("invalid semantic encoder response")
	}
	return nil
}
