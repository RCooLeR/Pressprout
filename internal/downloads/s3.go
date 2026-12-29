package downloads

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

const emptyPayloadHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

var (
	s3Bucket             = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	s3Region             = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	s3Prefix             = regexp.MustCompile(`^[a-zA-Z0-9_-]+(?:/[a-zA-Z0-9_-]+)*$`)
	errMirrorUnavailable = errors.New("private S3 mirror unavailable")
)

// S3Mirror keeps an optional immutable second copy of protected file blobs.
// The local directory remains the authority for site media and backup bundles.
type S3Mirror struct {
	endpoint    *url.URL
	bucket      string
	region      string
	prefix      string
	credentials aws.Credentials
	signer      *v4.Signer
	client      *http.Client
	staging     chan struct{}
}

// LoadS3Mirror reads operator-owned settings and a separate credentials file.
// Opening the service makes no network request.
func LoadS3Mirror(path string) (*S3Mirror, error) {
	var config struct {
		Endpoint        string `json:"endpoint"`
		Bucket          string `json:"bucket"`
		Region          string `json:"region"`
		Prefix          string `json:"prefix"`
		CredentialsFile string `json:"credentials_file"`
	}
	if err := readMirrorJSON(path, &config); err != nil || config.CredentialsFile == "" {
		return nil, errors.New("invalid private S3 mirror settings")
	}
	endpoint, err := url.Parse(config.Endpoint)
	if err != nil || !validMirrorEndpoint(endpoint) || !s3Bucket.MatchString(config.Bucket) || !s3Region.MatchString(config.Region) ||
		len(config.Prefix) > 128 || (config.Prefix != "" && !s3Prefix.MatchString(config.Prefix)) {
		return nil, errors.New("invalid private S3 mirror settings")
	}
	pathToCredentials := config.CredentialsFile
	if !filepath.IsAbs(pathToCredentials) {
		pathToCredentials = filepath.Join(filepath.Dir(path), pathToCredentials)
	}
	var secret struct {
		AccessKeyID     string `json:"access_key_id"`
		SecretAccessKey string `json:"secret_access_key"`
		SessionToken    string `json:"session_token"`
	}
	if err := readMirrorJSON(pathToCredentials, &secret); err != nil ||
		!validMirrorSecret(secret.AccessKeyID) || !validMirrorSecret(secret.SecretAccessKey) ||
		(secret.SessionToken != "" && !validMirrorSecret(secret.SessionToken)) {
		return nil, errors.New("invalid private S3 mirror credentials")
	}
	client := &http.Client{
		Timeout:       2 * time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &S3Mirror{endpoint: endpoint, bucket: config.Bucket, region: config.Region, prefix: config.Prefix,
		credentials: aws.Credentials{AccessKeyID: secret.AccessKeyID, SecretAccessKey: secret.SecretAccessKey, SessionToken: secret.SessionToken},
		client:      client, signer: v4.NewSigner(), staging: make(chan struct{}, 4)}, nil
}

func validMirrorEndpoint(endpoint *url.URL) bool {
	if endpoint.Hostname() == "" || endpoint.User != nil || endpoint.Opaque != "" || endpoint.RawQuery != "" ||
		endpoint.ForceQuery || endpoint.Fragment != "" || (endpoint.EscapedPath() != "" && endpoint.EscapedPath() != "/") {
		return false
	}
	ip := net.ParseIP(endpoint.Hostname())
	return endpoint.Scheme == "https" || (endpoint.Scheme == "http" && ip != nil && ip.IsLoopback())
}

func validMirrorSecret(text string) bool {
	return text != "" && len(text) <= 4096 && strings.IndexFunc(text, func(r rune) bool { return r < 33 || r > 126 }) == -1
}

func readMirrorJSON(path string, output any) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return storage.ErrInvalid
	}
	raw, err := io.ReadAll(io.LimitReader(file, (16<<10)+1))
	if err != nil || len(raw) > 16<<10 {
		return storage.ErrInvalid
	}
	return json.Unmarshal(raw, output, json.RejectUnknownMembers(true))
}

func (m *S3Mirror) request(ctx context.Context, method string, site uuid.UUID, version storage.PrivateFileVersion, body io.Reader) (*http.Response, error) {
	raw, err := hex.DecodeString(version.Checksum)
	if err != nil || len(raw) != sha256.Size || hex.EncodeToString(raw) != version.Checksum ||
		version.Size < 1 || version.Size > MaxConfigurableFileBytes || site == uuid.Nil {
		return nil, storage.ErrInvalid
	}
	object := m.endpoint.JoinPath(m.bucket, m.prefix, site.String(), version.Checksum)
	req, err := http.NewRequestWithContext(ctx, method, object.String(), body)
	if err != nil {
		return nil, errMirrorUnavailable
	}
	payloadHash := emptyPayloadHash
	if method == http.MethodPut {
		payloadHash = version.Checksum
		req.ContentLength = version.Size
		req.GetBody = nil
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("If-None-Match", "*")
	}
	return m.send(ctx, req, payloadHash)
}

// send signs and performs one mirror request.
func (m *S3Mirror) send(ctx context.Context, req *http.Request, payloadHash string) (*http.Response, error) {
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	if err := m.signer.SignHTTP(ctx, m.credentials, req, payloadHash, "s3", m.region, time.Now()); err != nil {
		return nil, errMirrorUnavailable
	}
	response, err := m.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errMirrorUnavailable
	}
	return response, nil
}

func (m *S3Mirror) upload(ctx context.Context, root *os.Root, site uuid.UUID, version storage.PrivateFileVersion) error {
	file, err := openBlob(root, version.Checksum, version.Size)
	if err != nil {
		return err
	}
	defer file.Close()
	response, err := m.request(ctx, http.MethodPut, site, version, file)
	if err != nil {
		return err
	}
	response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusPreconditionFailed, http.StatusConflict:
		existing, err := m.get(ctx, site, version)
		if err != nil {
			return err
		}
		defer existing.Close()
		blob, err := readBlob(ctx, io.Discard, existing, version.Size)
		if err != nil || blob.Size != version.Size || blob.Checksum != version.Checksum {
			return ErrBlobCorrupt
		}
		return nil
	default:
		return errMirrorUnavailable
	}
}

func (m *S3Mirror) get(ctx context.Context, site uuid.UUID, version storage.PrivateFileVersion) (io.ReadCloser, error) {
	response, err := m.request(ctx, http.MethodGet, site, version, nil)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK || response.ContentLength != version.Size || response.Header.Get("Content-Encoding") != "" {
		response.Body.Close()
		return nil, errMirrorUnavailable
	}
	return response.Body, nil
}

func (m *S3Mirror) hydrate(ctx context.Context, root *os.Root, site uuid.UUID, version storage.PrivateFileVersion) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	select {
	case m.staging <- struct{}{}:
		defer func() { <-m.staging }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := verifyExistingBlob(ctx, root, version.Checksum, version.Size); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	remote, err := m.get(ctx, site, version)
	if err != nil {
		return err
	}
	defer remote.Close()
	blob, err := stageBlob(ctx, root, version.Checksum, io.LimitReader(remote, version.Size+1))
	if err != nil || blob.Size != version.Size {
		return ErrBlobCorrupt
	}
	return nil
}

// Recover restores a missing scoped version to the local immutable blob store.
func (m *S3Mirror) Recover(ctx context.Context, dir string, site uuid.UUID, version storage.PrivateFileVersion) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return m.hydrate(ctx, root, site, version)
}
