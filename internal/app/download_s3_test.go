package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/backup"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestDownloadS3MirrorContract(t *testing.T) {
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	dsn := os.Getenv("PRESSPROUT_TEST_DSN")
	if engine == "" || dsn == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("requires a disposable database")
	}
	_, database, _ := networkProvisionFixtureDSN(t, engine, dsn)
	if database != os.Getenv("PRESSPROUT_TEST_DATABASE") {
		t.Fatal("database does not match the assigned disposable fixture")
	}
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	site, foreign := uuid.New(), uuid.New()
	fixture, configFile := newPrivateS3Fixture(t, site)
	dir, settings := t.TempDir(), t.TempDir()
	write := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(settings, name)
		must(os.WriteFile(path, data, 0600))
		return path
	}
	dsnFile := write("fixture.dsn", []byte(dsn))
	key := write("fixture-grant.key", bytes.Repeat([]byte{37}, 32))
	tokenFile := filepath.Join(settings, "fixture.bearer")
	const payload = "synthetic protected object"
	source := write("fixture.txt", []byte(payload))
	cli := func(site uuid.UUID, args ...string) ([]byte, error) {
		t.Helper()
		prefix := []string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile, "download", args[0], "--site-id", site.String()}
		var output bytes.Buffer
		err := Run(ctx, append(prefix, args[1:]...), &output)
		return output.Bytes(), err
	}
	run := func(site uuid.UUID, result any, args ...string) {
		t.Helper()
		output, err := cli(site, args...)
		must(err)
		must(json.Unmarshal(output, result))
	}
	assetFlags := []string{"--private-files-dir", dir, "--download-s3-config-file", configFile}
	importArgs := append([]string{"import", "--file", source}, assetFlags...)
	fixture.changeMode("redirect")
	if _, err = cli(site, importArgs...); err == nil || strings.Contains(err.Error(), "fixture-secret") || strings.Contains(err.Error(), "fixture-access") {
		t.Fatal("a redirected upload was accepted or leaked credentials")
	}
	versions, err := store.PrivateFileVerificationPage(ctx, site, uuid.Nil)
	must(err)
	if len(versions) != 0 {
		t.Fatal("failed mirror upload committed private file metadata")
	}
	fixture.changeMode("")
	var version, same storage.PrivateFileVersion
	run(site, &version, importArgs...)
	run(site, &same, importArgs...)
	if same.Checksum != version.Checksum || same.ID == version.ID {
		t.Fatal("immutable object reuse did not create a distinct file version")
	}
	var pack map[string]string
	run(site, &pack, "package", "--label", "Mirrored", "--version-id", version.ID.String(), "--download-limit", "2")
	var grant storage.DownloadGrant
	run(site, &grant, "grant", "--package-id", pack["package_id"], "--version-id", version.ID.String(),
		"--idempotency-key", "mirror-fixture", "--grant-key-file", key, "--token-file", tokenFile)
	token, err := os.ReadFile(tokenFile)
	must(err)
	const origin = "https://protected-downloads.example"
	mirror, err := downloads.LoadS3Mirror(configFile)
	must(err)
	h, err := downloads.NewHandlerWithMirror(site, origin, store, dir, mirror)
	must(err)
	serve := func(authorized bool, rangeHeader string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("GET", origin+downloads.PathPrefix+grant.ID.String(), nil)
		if authorized {
			r.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
		}
		if rangeHeader != "" {
			r.Header.Set("Range", rangeHeader)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Location") != "" {
			t.Fatalf("download returned %d, want %d, or exposed a redirect", w.Code, want)
		}
		return w
	}
	path := filepath.Join(dir, version.Checksum)
	must(os.Remove(path))
	before := fixture.requestCount()
	serve(false, "", 404)
	recoverArgs := append([]string{"recover", "--version-id", version.ID.String()}, assetFlags...)
	if _, err = cli(foreign, recoverArgs...); err == nil || fixture.requestCount() != before {
		t.Fatal("an unauthorized reader or other site reached the object store")
	}
	fixture.changeMode("corrupt")
	if got := serve(true, "bytes=0-3", 503); strings.Contains(got.Body.String(), payload) {
		t.Fatal("corrupt mirror bytes reached the reader")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("corrupt object was promoted into the local store")
	}
	fixture.changeMode("")
	partial := serve(true, "bytes=0-3", 206)
	if partial.Body.String() != payload[:4] {
		t.Fatal("verified range bytes did not reach the reader")
	}
	must(downloads.VerifyBlob(ctx, dir, version))
	must(os.Remove(path))
	var recovery map[string]string
	run(site, &recovery, recoverArgs...)
	if recovery["state"] != "available" {
		t.Fatal("operator recovery did not report local availability")
	}
	must(downloads.VerifyBlob(ctx, dir, version))
	before = fixture.requestCount()
	fixture.changeMode("redirect")
	if got := serve(true, "", 200); got.Body.String() != payload {
		t.Fatal("local copy was unavailable during a mirror outage")
	}
	serve(true, "", 429)
	if fixture.requestCount() != before {
		t.Fatal("verified local bytes depended on the mirror")
	}
	archive := filepath.Join(settings, "backup")
	must(backup.Create(ctx, archive, dir, t.TempDir(), site, engine, nil, func(w io.Writer) error {
		return backup.DumpDatabase(ctx, engine, dsn, w)
	}))
	bundle, err := backup.Open(ctx, archive)
	must(err)
	staged := filepath.Join(settings, "restore")
	databaseDump, err := bundle.Stage(ctx, staged)
	must(err)
	must(databaseDump.Close())
	must(downloads.VerifyBlob(ctx, filepath.Join(staged, backup.PrivateDirectory), version))
	if fixture.requestCount() != before {
		t.Fatal("native backup or staging consulted the object store")
	}
	t.Log("signed scoped PUT/GET, immutable deduplication, protected range, corrupt payload rejection and operator recovery passed")
	t.Log("native backup retained verified local bytes and staged with the mirror offline")
}

type privateS3Fixture struct {
	mu       sync.Mutex
	site     uuid.UUID
	mode     string
	requests int
	payloads map[string][]byte
}

// newPrivateS3Fixture serves an empty private bucket on loopback and returns
// it with the mirror configuration file that names it.
func newPrivateS3Fixture(t *testing.T, site uuid.UUID) (*privateS3Fixture, string) {
	t.Helper()
	fixture := &privateS3Fixture{site: site, payloads: make(map[string][]byte)}
	server := httptest.NewServer(fixture)
	t.Cleanup(server.Close)
	config, err := json.Marshal(map[string]string{"endpoint": server.URL, "bucket": "private-fixture", "region": "local-1", "prefix": "mirror/downloads", "credentials_file": "mirror-credentials.json"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, data := range map[string][]byte{"mirror.json": config, "mirror-credentials.json": []byte(`{"access_key_id":"fixture-access","secret_access_key":"fixture-secret"}`)} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return fixture, filepath.Join(dir, "mirror.json")
}

func (f *privateS3Fixture) object(checksum string) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.payloads[checksum]
}

func (f *privateS3Fixture) putObject(checksum string, content []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.payloads[checksum] = content
}

func (f *privateS3Fixture) requestCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests
}

func (f *privateS3Fixture) changeMode(mode string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mode = mode
}

func (f *privateS3Fixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests++
	path := "/private-fixture/mirror/downloads/" + f.site.String() + "/"
	hash, found := strings.CutPrefix(r.URL.Path, path)
	decoded, err := hex.DecodeString(hash)
	if !found || err != nil || len(decoded) != sha256.Size || r.URL.RawQuery != "" || !validFixtureS3Signature(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if f.mode == "redirect" {
		http.Redirect(w, r, r.URL.Path+"/redirect", http.StatusTemporaryRedirect)
		return
	}
	switch r.Method {
	case http.MethodPut:
		if r.Header.Get("If-None-Match") != "*" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if _, exists := f.payloads[hash]; exists {
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		content, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		sum := sha256.Sum256(content)
		if err != nil || hex.EncodeToString(sum[:]) != hash || r.Header.Get("X-Amz-Content-Sha256") != hash {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.payloads[hash] = content
		w.WriteHeader(http.StatusOK)
	case http.MethodGet:
		content, exists := f.payloads[hash]
		if !exists {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if f.mode == "corrupt" {
			content = bytes.Repeat([]byte{'x'}, len(content))
		}
		_, _ = w.Write(content)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func validFixtureS3Signature(r *http.Request) bool {
	authorization := r.Header.Get("Authorization")
	when, err := time.Parse("20060102T150405Z", r.Header.Get("X-Amz-Date"))
	_, tail, found := strings.Cut(authorization, "SignedHeaders=")
	signed, _, complete := strings.Cut(tail, ",")
	if err != nil || !found || !complete || strings.Contains(authorization, "Bearer") {
		return false
	}
	verify := r.Clone(r.Context())
	verify.Header = make(http.Header)
	for _, name := range strings.Split(signed, ";") {
		if name != "host" && name != "content-length" {
			verify.Header[http.CanonicalHeaderKey(name)] = r.Header.Values(name)
		}
	}
	err = v4.NewSigner().SignHTTP(r.Context(), aws.Credentials{AccessKeyID: "fixture-access", SecretAccessKey: "fixture-secret"},
		verify, r.Header.Get("X-Amz-Content-Sha256"), "s3", "local-1", when)
	return err == nil && verify.Header.Get("Authorization") == authorization
}
