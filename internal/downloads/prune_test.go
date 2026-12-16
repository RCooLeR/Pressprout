package downloads

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// fakeS3 is a path-style bucket with ListObjectsV2 paging, conditional PUT,
// GET and DELETE. It only checks that requests are signed.
type fakeS3 struct {
	mu           sync.Mutex
	bucket       string
	pageSize     int
	objects      map[string]fakeObject
	deletes      []string
	failNextPage bool
	noncurrent   map[string]fakeObject
}

type fakeObject struct {
	data     []byte
	modified time.Time
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") || r.Header.Get("X-Amz-Content-Sha256") == "" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if r.URL.Path == "/"+f.bucket && r.Method == http.MethodGet {
		query := r.URL.Query()
		if query.Get("list-type") != "2" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		keys := make([]string, 0, len(f.objects))
		for key := range f.objects {
			if strings.HasPrefix(key, query.Get("prefix")) {
				keys = append(keys, key)
			}
		}
		slices.Sort(keys)
		// Like S3, a continuation token resumes after a key, so deleting
		// listed objects between pages skips nothing.
		start := 0
		if token := query.Get("continuation-token"); token != "" {
			if f.failNextPage {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			start, _ = slices.BinarySearch(keys, token)
			if start < len(keys) && keys[start] == token {
				start++
			}
		}
		end := min(start+f.pageSize, len(keys))
		type content struct {
			Key          string
			Size         int
			LastModified string
		}
		page := struct {
			XMLName               xml.Name `xml:"ListBucketResult"`
			IsTruncated           bool
			NextContinuationToken string `xml:",omitempty"`
			Contents              []content
		}{IsTruncated: end < len(keys)}
		if page.IsTruncated {
			page.NextContinuationToken = keys[end-1]
		}
		for _, key := range keys[start:end] {
			page.Contents = append(page.Contents, content{Key: key, Size: len(f.objects[key].data),
				LastModified: f.objects[key].modified.UTC().Format("2006-01-02T15:04:05.000Z")})
		}
		w.Header().Set("Content-Type", "application/xml")
		xml.NewEncoder(w).Encode(page)
		return
	}
	key, found := strings.CutPrefix(r.URL.Path, "/"+f.bucket+"/")
	if !found || r.URL.RawQuery != "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	switch r.Method {
	case http.MethodPut:
		if _, exists := f.objects[key]; exists {
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		data, _ := io.ReadAll(r.Body)
		f.objects[key] = fakeObject{data: data, modified: time.Now()}
	case http.MethodGet:
		object, exists := f.objects[key]
		if !exists {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(object.data)))
		w.Write(object.data)
	case http.MethodDelete:
		f.deletes = append(f.deletes, key)
		if f.noncurrent != nil {
			f.noncurrent[key] = f.objects[key]
			w.Header().Set("X-Amz-Delete-Marker", "true")
		}
		delete(f.objects, key)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func digest(data string) string {
	sum := sha256.Sum256([]byte(data))
	return hex.EncodeToString(sum[:])
}

func TestMediaPruneContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if engine == "" || dsn == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("set PRESSPROUT_TEST_ENGINE, PRESSPROUT_TEST_DSN and PRESSPROUT_TEST_DISPOSABLE for the media prune contract")
	}
	ctx := t.Context()
	if err := storage.Migrate(ctx, engine, dsn); err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Truncate(time.Second)
	clock := start
	store, err := storage.Open(ctx, engine, dsn, storage.WithClock(func() time.Time { return clock }))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	site, otherSite := uuid.New(), uuid.New()
	dir := t.TempDir()
	day := 24 * time.Hour
	put := func(data string, age time.Duration) string {
		t.Helper()
		checksum := digest(data)
		path := filepath.Join(dir, checksum)
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		when := start.Add(-age)
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
		return checksum
	}
	register := func(site uuid.UUID, data string) storage.PrivateFileVersion {
		t.Helper()
		version, err := store.RegisterPrivateFileVersion(ctx, site, storage.PrivateFileVersion{Checksum: digest(data), Size: int64(len(data)),
			ContentType: "text/plain", Name: "fixture.txt"})
		if err != nil {
			t.Fatal(err)
		}
		return version
	}
	exists := func(checksum string) bool {
		_, err := os.Lstat(filepath.Join(dir, checksum))
		return err == nil
	}
	// live: a current file version names it.
	live := put("live bytes", 90*day)
	register(site, "live bytes")
	// released: deleted from the library at the start, file written long ago.
	released := put("released bytes", 90*day)
	deleted := register(site, "released bytes")
	if err := store.DeleteMediaFile(ctx, site, deleted.FileID); err != nil {
		t.Fatal(err)
	}
	// recent: released 25 days after the start.
	recent := put("recent bytes", 90*day)
	recentVersion := register(site, "recent bytes")
	clock = start.Add(25 * day)
	if err := store.DeleteMediaFile(ctx, site, recentVersion.FileID); err != nil {
		t.Fatal(err)
	}
	// reused: released at the start, but an import reused its file a day
	// before the prune runs.
	reused := put("reused bytes", -30*day)
	reusedVersion := register(site, "reused bytes")
	clock = start
	if err := store.DeleteMediaFile(ctx, site, reusedVersion.FileID); err != nil {
		t.Fatal(err)
	}
	// orphan: no record ever named it.
	orphan := put("orphan bytes", 90*day)
	// Backups and other files are never candidates, even when digest-named.
	if err := os.MkdirAll(filepath.Join(dir, "bundles"), 0o700); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(dir, "bundles", digest("bundle"))
	for _, path := range []string{nested, filepath.Join(dir, "backup-2026-11-28.tar"), filepath.Join(dir, strings.ToUpper(digest("upper")))} {
		if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// An interrupted run left two blobs set aside.
	asideLive, asideLost := filepath.Join(dir, quarantinePrefix+uuid.NewString()), filepath.Join(dir, quarantinePrefix+uuid.NewString())
	if err := os.WriteFile(asideLive, []byte("live bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(asideLost, []byte("lost bytes"), 0o600); err != nil {
		t.Fatal(err)
	}

	fake := &fakeS3{bucket: "mirror-bucket", pageSize: 2, objects: map[string]fakeObject{}}
	server := httptest.NewServer(fake)
	defer server.Close()
	old := start.Add(-90 * day)
	for key, data := range map[string]string{
		"pp/" + site.String() + "/" + live:          "live bytes",
		"pp/" + site.String() + "/" + released:      "released bytes",
		"pp/" + otherSite.String() + "/" + live:     "live bytes",
		"pp/" + site.String() + "/" + recent:        "recent bytes",
		"pp/not-a-site/" + released:                 "released bytes",
		"elsewhere/" + site.String() + "/" + orphan: "orphan bytes",
	} {
		fake.objects[key] = fakeObject{data: []byte(data), modified: old}
	}
	settings := t.TempDir()
	config, _ := json.Marshal(map[string]string{"endpoint": server.URL, "bucket": "mirror-bucket", "region": "local-1", "prefix": "pp",
		"credentials_file": "credentials.json"})
	if err := os.WriteFile(filepath.Join(settings, "mirror.json"), config, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(settings, "credentials.json"), []byte(`{"access_key_id":"fixture","secret_access_key":"fixture-secret"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	mirror, err := LoadS3Mirror(filepath.Join(settings, "mirror.json"))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := Prune(ctx, dir, store, PruneOptions{Grace: time.Hour}); !errors.Is(err, storage.ErrInvalid) {
		t.Fatalf("a grace period under a day returned %v", err)
	}
	now := func() time.Time { return start.Add(31 * day) }
	size := func(data string) int64 { return int64(len(data)) }
	dry, err := Prune(ctx, dir, store, PruneOptions{Grace: DefaultPruneGrace, Mirror: mirror, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if dry.Applied || dry.Recovered != 2 || dry.Local.Deleted != (PruneCount{1, size("released bytes")}) ||
		dry.Local.Referenced != (PruneCount{1, size("live bytes")}) ||
		dry.Local.Waiting != (PruneCount{2, size("recent bytes") + size("reused bytes")}) ||
		dry.Local.Unclocked != (PruneCount{2, size("orphan bytes") + size("lost bytes")}) {
		t.Fatalf("dry run local report %+v", dry)
	}
	if dry.Mirror == nil || dry.Mirror.Deleted != (PruneCount{1, size("released bytes")}) || dry.Mirror.Referenced.Files != 1 ||
		dry.Mirror.Waiting.Files != 1 || dry.Mirror.Unclocked.Files != 1 {
		t.Fatalf("dry run mirror report %+v", dry.Mirror)
	}
	if !exists(released) || len(fake.deletes) != 0 || !exists(digest("lost bytes")) {
		t.Fatal("a dry run deleted something or did not recover a set-aside blob")
	}
	if states, _ := store.PrivateBlobStates(ctx, []string{orphan}); states[orphan].ReleasedAt != nil {
		t.Fatal("a dry run started a grace period")
	}

	preview, err := Prune(ctx, dir, store, PruneOptions{Grace: DefaultPruneGrace, Mirror: mirror, Now: now})
	if err != nil || preview.Recovered != 0 || preview.Local != dry.Local || len(fake.deletes) != 0 {
		t.Fatalf("ordinary preview %+v, %v", preview, err)
	}
	for _, checksum := range []string{live, released, recent, reused, orphan, digest("lost bytes")} {
		data, err := os.ReadFile(filepath.Join(dir, checksum))
		if err != nil || digest(string(data)) != checksum {
			t.Fatalf("preview changed %s: %v", checksum, err)
		}
	}
	only, shared := digest("only"), digest("shared")
	key := func(id uuid.UUID, checksum string) string { return "pp/" + id.String() + "/" + checksum }
	fake.objects[key(site, only)] = fakeObject{data: []byte("only"), modified: old}
	fake.objects[key(site, shared)] = fakeObject{data: []byte("shared"), modified: old}
	fake.objects[key(otherSite, shared)] = fakeObject{data: []byte("shared"), modified: start.Add(60 * day)}

	applied, err := Prune(ctx, dir, store, PruneOptions{Grace: DefaultPruneGrace, Mirror: mirror, Apply: true, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if !applied.Applied || applied.Local.Deleted != dry.Local.Deleted || applied.Mirror.Deleted != dry.Mirror.Deleted {
		t.Fatalf("applied report %+v %+v", applied, applied.Mirror)
	}
	if exists(released) || !exists(live) || !exists(recent) || !exists(reused) || !exists(orphan) {
		t.Fatal("the applied run deleted the wrong local files")
	}
	for _, path := range []string{nested, filepath.Join(dir, "backup-2026-11-28.tar"), filepath.Join(dir, strings.ToUpper(digest("upper")))} {
		if _, err := os.Lstat(path); err != nil {
			t.Fatalf("a non-candidate file was touched: %s", path)
		}
	}
	if !slices.Equal(fake.deletes, []string{"pp/" + site.String() + "/" + released}) {
		t.Fatalf("mirror deletes %v", fake.deletes)
	}
	states, err := store.PrivateBlobStates(ctx, []string{orphan, released, live})
	if err != nil || states[orphan].ReleasedAt == nil || !states[orphan].ReleasedAt.Equal(now()) || states[released].ReleasedAt != nil {
		t.Fatalf("release times after the applied run %+v, %v", states, err)
	}
	// Retiring an obsolete version whose bytes another version still uses
	// must not make those bytes eligible for the local prune.
	sharedLocal := put("two versions", 90*day)
	first := register(site, "two versions")
	clock = start.Add(day)
	replacement, err := store.RegisterPrivateFileVersion(ctx, site, storage.PrivateFileVersion{FileID: first.FileID,
		Checksum: sharedLocal, Size: size("two versions"), Name: "replacement.txt", ContentType: "text/plain"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RetireMediaVersion(ctx, site, first.FileID, replacement.ID, true); !errors.Is(err, storage.ErrMediaInUse) {
		t.Fatalf("retire newest unattached version: %v", err)
	}
	if err := store.RetireMediaVersion(ctx, site, first.FileID, first.ID, true); err != nil {
		t.Fatal(err)
	}

	// A month later the orphan's grace period has passed too. The other
	// site's mirror copy of a live blob started its clock in the first run.
	later := func() time.Time { return start.Add(62 * day) }
	again, err := Prune(ctx, dir, store, PruneOptions{Grace: DefaultPruneGrace, Mirror: mirror, Apply: true, Now: later})
	if err != nil {
		t.Fatal(err)
	}
	if !exists(sharedLocal) || exists(orphan) || !exists(live) || again.Local.Deleted.Files != 4 {
		t.Fatalf("second applied run %+v", again.Local)
	}
	states, err = store.PrivateBlobStates(ctx, []string{only, shared})
	if err != nil || states[only].ReleasedAt != nil || states[shared].ReleasedAt == nil || !states[shared].ReleasedAt.Equal(now()) {
		t.Fatalf("mirror release times %+v, %v", states, err)
	}
	if fake.objects[key(site, only)].data != nil || fake.objects[key(site, shared)].data != nil || fake.objects[key(otherSite, shared)].data == nil {
		t.Fatal("wrong mirror-only copies retained")
	}
	if _, kept := fake.objects["pp/"+site.String()+"/"+live]; !kept {
		t.Fatal("the mirror copy of a live blob was deleted")
	}
	if _, kept := fake.objects["pp/"+otherSite.String()+"/"+live]; kept {
		t.Fatalf("another site's unreferenced mirror copy stayed after its grace period: %+v %+v", again.Mirror, applied.Mirror)
	}
	if _, kept := fake.objects["elsewhere/"+site.String()+"/"+orphan]; !kept {
		t.Fatal("an object outside the mirror prefix was deleted")
	}

	fake.objects = map[string]fakeObject{}
	fake.pageSize, fake.failNextPage, fake.noncurrent = 1, true, map[string]fakeObject{}
	for _, text := range []string{"first page", "other page"} {
		fake.objects[key(site, digest(text))] = fakeObject{data: []byte(text), modified: old}
		if err := store.ObservePrivateBlobs(ctx, []string{digest(text)}, old); err != nil {
			t.Fatal(err)
		}
	}
	partial, err := Prune(ctx, dir, store, PruneOptions{Grace: DefaultPruneGrace, Mirror: mirror, Apply: true, Now: later})
	if err == nil || partial.Mirror == nil || partial.Mirror.Deleted != (PruneCount{1, 10}) || len(fake.noncurrent) != 1 {
		t.Fatalf("partial versioned prune %+v, %v", partial.Mirror, err)
	}
	for _, previous := range fake.noncurrent {
		if len(previous.data) != 10 {
			t.Fatal("delete marker removed a previous payload")
		}
	}

	// Pause registration after verification while a second transaction
	// tries to remove the same eligible object.
	const text = "concurrent import"
	checksum := digest(text)
	fake.objects[key(site, checksum)] = fakeObject{data: []byte(text), modified: old}
	if err := store.ObservePrivateBlobs(ctx, []string{checksum}, old); err != nil {
		t.Fatal(err)
	}
	file := storage.PrivateFileVersion{Checksum: checksum, Name: "import.txt", ContentType: "text/plain", Size: size(text)}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	put(text, 0)
	verified, resume, imported := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		_, err := store.RegisterMirroredFileVersion(ctx, site, file, func() error {
			if err := mirror.upload(ctx, root, site, file); err != nil {
				return err
			}
			close(verified)
			<-resume
			return nil
		})
		imported <- err
	}()
	select {
	case <-verified:
	case err := <-imported:
		t.Fatalf("verification failed: %v", err)
	}
	pruned := make(chan error, 1)
	go func() {
		_, err := store.PruneMirrorCopy(ctx, site, checksum, old, func() error {
			return mirror.deleteObject(ctx, site, checksum)
		})
		pruned <- err
	}()
	select {
	case err := <-pruned:
		close(resume)
		<-imported
		t.Fatalf("prune passed suspended verification: %v", err)
	case <-time.After(100 * time.Millisecond):
		close(resume)
	}
	if err := errors.Join(<-imported, <-pruned); err != nil {
		t.Fatal(err)
	}
	if err := mirror.Recover(ctx, t.TempDir(), site, file); err != nil {
		t.Fatal(err)
	}
}

func TestPruneReleasesKeepOtherCopies(t *testing.T) {
	at := time.Now().UTC()
	releases := pruneReleases{"retained-first": {}}
	releases.deleted("retained-first", at)
	releases.deleted("retained-last", at)
	releases["retained-last"] = time.Time{}
	releases.deleted("changed", at)
	releases.deleted("changed", at.Add(time.Second))
	releases.deleted("gone", at)
	releases.deleted("gone", at)
	if !releases["gone"].Equal(at) || !releases["changed"].IsZero() || !releases["retained-first"].IsZero() || !releases["retained-last"].IsZero() {
		t.Fatalf("unexpected release candidates: %v", releases)
	}
}
