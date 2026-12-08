package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const downloadTransferPayload = "synthetic limited download\n"

func TestDownloadTransferQuotaContract(t *testing.T) {
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	dsn := os.Getenv("PRESSPROUT_TEST_DSN")
	if engine == "" || dsn == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("download transfer contract requires a disposable database")
	}
	_, database, _ := networkProvisionFixtureDSN(t, engine, dsn)
	if database != os.Getenv("PRESSPROUT_TEST_DATABASE") {
		t.Fatal("download fixture database does not match the assigned database")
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
	second, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer second.Close()
	site := uuid.MustParse("783dfdb1-58ab-4860-960b-eba7de17022e")
	const origin = "https://downloads.example"
	dir := t.TempDir()
	a, err := downloads.NewHandler(site, origin, store, dir)
	must(err)
	b, err := downloads.NewHandler(site, origin, second, dir)
	must(err)
	seed := bytes.Repeat([]byte{49}, 32)
	credentials := func(pkg uuid.UUID, key string) (string, string, string) {
		t.Helper()
		token, request, digest, err := downloads.GrantCredentials(seed, site, pkg, key)
		must(err)
		return token, request, digest
	}
	type fixture struct {
		File    storage.PrivateFileVersion
		Spent   storage.DownloadGrant
		Partial storage.DownloadGrant
	}
	var receipt fixture
	receiptPath := os.Getenv("PRESSPROUT_TEST_DOWNLOAD_RECEIPT")
	replaying := os.Getenv("PRESSPROUT_TEST_RESTORED") == "1"
	if replaying {
		if receiptPath == "" {
			t.Skip("requires the native-restore download receipt")
		}
		raw, err := os.ReadFile(receiptPath)
		must(err)
		must(json.Unmarshal(raw, &receipt))
		must(os.WriteFile(filepath.Join(dir, receipt.File.Checksum), []byte(downloadTransferPayload), 0600))
	} else {
		receipt.File, err = downloads.Import(ctx, dir, store, site, uuid.Nil, "sample.txt", "", strings.NewReader(downloadTransferPayload))
		must(err)
	}
	newRequest := func(grant storage.DownloadGrant, key, method, rangeValue, validator string) *http.Request {
		token, _, _ := credentials(grant.PackageID, key)
		r := httptest.NewRequest(method, origin+downloads.PathPrefix+grant.ID.String(), nil)
		r.Header.Set("Authorization", "Bearer "+token)
		if rangeValue != "" {
			r.Header.Set("Range", rangeValue)
		}
		if validator != "" {
			r.Header.Set("If-None-Match", validator)
		}
		return r
	}
	checkResponse := func(h http.Handler, grant storage.DownloadGrant, key, method, rangeValue, validator string, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, newRequest(grant, key, method, rangeValue, validator))
		if w.Code != want {
			t.Fatalf("%s returned HTTP %d, want %d", method, w.Code, want)
		}
		if want == http.StatusTooManyRequests && (w.Header().Get("ETag") != "" || w.Header().Get("Content-Range") != "" ||
			w.Header().Get("Content-Disposition") != "" || strings.Contains(w.Body.String(), downloadTransferPayload)) {
			t.Fatal("quota rejection exposed file metadata or bytes")
		}
		return w
	}
	issue := func(pkg uuid.UUID, key string, wantLimit int64) storage.DownloadGrant {
		t.Helper()
		_, request, digest := credentials(pkg, key)
		grant, err := store.IssueDownloadGrant(ctx, site, pkg, receipt.File.ID, request, digest, time.Hour)
		must(err)
		if grant.DownloadLimit != wantLimit {
			t.Fatalf("issued grant limit = %d, want %d", grant.DownloadLimit, wantLimit)
		}
		return grant
	}
	if replaying {
		must(store.VerifyDownloadTransferLimits(ctx))
		checkResponse(a, receipt.Spent, "spent", "GET", "bytes=0-1", "", 429)
		if again := issue(receipt.Spent.PackageID, "spent", 3); again != receipt.Spent {
			t.Fatal("restored grant receipt changed")
		}
		checkResponse(a, receipt.Partial, "partial", "GET", "", "", 200)
		checkResponse(b, receipt.Partial, "partial", "GET", "", "", 429)
		t.Log("restored limits and previously spent credits preserved")
		return
	}
	newPackage := func(label string, limit int64) uuid.UUID {
		t.Helper()
		id, err := store.CreateDownloadPackage(ctx, storage.DownloadPackageInput{
			SiteID: site, Label: label, Versions: []uuid.UUID{receipt.File.ID}, DownloadLimit: limit,
		})
		must(err)
		return id
	}
	limited := newPackage("Three credits", 3)
	receipt.Spent = issue(limited, "spent", 3)
	validator := checkResponse(a, receipt.Spent, "spent", "HEAD", "", "", 200).Header().Get("ETag")
	if validator == "" {
		t.Fatal("HEAD omitted the content validator")
	}
	checkResponse(a, receipt.Spent, "spent", "GET", "", validator, 304)
	checkResponse(b, receipt.Spent, "spent", "GET", "bytes=999-", "", 416)
	blob := filepath.Join(dir, receipt.File.Checksum)
	must(os.Rename(blob, blob+".missing"))
	checkResponse(b, receipt.Spent, "spent", "GET", "", "", 503)
	must(os.Rename(blob+".missing", blob))
	partial := checkResponse(a, receipt.Spent, "spent", "GET", "bytes=1-3", "", 206)
	if partial.Body.String() != downloadTransferPayload[1:4] {
		t.Fatal("admitted range changed response bytes")
	}
	start, results := make(chan struct{}), make(chan int, 12)
	for n := 0; n < cap(results); n++ {
		h := a
		if n%2 != 0 {
			h = b
		}
		r := newRequest(receipt.Spent, "spent", "GET", "", "")
		go func() {
			<-start
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			results <- w.Code
		}()
	}
	close(start)
	counts := make(map[int]int)
	for n := 0; n < cap(results); n++ {
		counts[<-results]++
	}
	if counts[200] != 2 || counts[429] != 10 {
		t.Fatalf("twelve concurrent GETs returned %v", counts)
	}
	checkResponse(b, receipt.Spent, "spent", "GET", "", "", 429)
	checkResponse(a, receipt.Spent, "spent", "HEAD", "", "", 200)
	checkResponse(b, receipt.Spent, "spent", "GET", "", validator, 304)
	if again := issue(limited, "spent", 3); again != receipt.Spent {
		t.Fatal("reissuing the same grant reset its identity or policy")
	}
	checkResponse(a, receipt.Spent, "spent", "GET", "", "", 429)
	receipt.Partial = issue(newPackage("Interruptible grant", 2), "partial", 2)
	broken := &interruptedDownload{ResponseRecorder: httptest.NewRecorder()}
	b.ServeHTTP(broken, newRequest(receipt.Partial, "partial", "GET", "", ""))
	if broken.Code != 200 || !broken.interrupted {
		t.Fatal("test did not reach a pre-admitted transfer with a failed write")
	}
	unlimited := issue(newPackage("Unlimited", 0), "unlimited", 0)
	for n := 0; n < 4; n++ {
		checkResponse(a, unlimited, "unlimited", "GET", "", "", 200)
	}
	packages, err := store.ListDownloadPackages(ctx, site, uuid.Nil, 10)
	must(err)
	if len(packages.Items) != 3 {
		t.Fatal("package list did not report all limited and unlimited packages")
	}
	for _, p := range packages.Items {
		if p.PackageID == limited && p.DownloadLimit != 3 {
			t.Fatal("package list lost the configured limit")
		}
	}
	must(store.VerifyDownloadTransferLimits(ctx))
	if receiptPath != "" {
		raw, err := json.Marshal(receipt)
		must(err)
		must(os.WriteFile(receiptPath, raw, 0600))
	} else {
		checkResponse(a, receipt.Partial, "partial", "GET", "", "", 200)
		checkResponse(b, receipt.Partial, "partial", "GET", "", "", 429)
	}
	t.Log("two instances enforced the cap through concurrent and ranged requests, including an interrupted body")
}

type interruptedDownload struct {
	*httptest.ResponseRecorder
	interrupted bool
}

func (w *interruptedDownload) Write([]byte) (int, error) {
	w.interrupted = true
	return 0, io.ErrClosedPipe
}
