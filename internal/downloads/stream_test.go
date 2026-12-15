package downloads

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// slowServer gives a whole response less time than slowRead takes for one.
func slowServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	server := httptest.NewUnstartedServer(handler)
	server.Config.WriteTimeout = 300 * time.Millisecond
	server.Start()
	t.Cleanup(server.Close)
	return server
}

// slowTestFile is larger than the socket buffers of a loopback connection.
func slowTestFile() []byte { return bytes.Repeat([]byte("0123456789abcdef"), 2<<20) }

// slowRead takes about 800 ms for slowTestFile and never stops reading.
func slowRead(body io.Reader) (digest string, size int64, err error) {
	hash := sha256.New()
	for err == nil {
		var n int64
		n, err = io.CopyN(hash, body, 4<<20)
		size += n
		time.Sleep(100 * time.Millisecond)
	}
	if err == io.EOF {
		err = nil
	}
	return hex.EncodeToString(hash.Sum(nil)), size, err
}

// countedEntitlements admits one transfer and keeps what was recorded for it.
type countedEntitlements struct {
	*testEntitlements
	admitted int
	recorded chan [2]int64
}

func (e *countedEntitlements) AdmitDownloadTransferWithPassword(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string, int, storage.DownloadPasswordProof) error {
	e.admitted++
	return nil
}

func (e *countedEntitlements) RecordDownloadResult(_ context.Context, _, _ uuid.UUID, status int, bytes int64) error {
	e.recorded <- [2]int64{int64(status), bytes}
	return nil
}

// A protected download may take longer than the server's limit for a whole
// response. It is still admitted once and counted with the bytes it sent.
func TestProtectedDownloadOutlivesWriteTimeout(t *testing.T) {
	dir, content := t.TempDir(), slowTestFile()
	file := storeTestBlob(t, dir, "application/zip", content)
	file.Name = "archive.zip"
	site, packet, grant := uuid.New(), uuid.New(), uuid.New()
	token, _, digest, err := GrantCredentials(bytes.Repeat([]byte{1}, 32), site, packet, "one")
	if err != nil {
		t.Fatal(err)
	}
	e := &countedEntitlements{recorded: make(chan [2]int64, 1), testEntitlements: &testEntitlements{site: site, grant: grant, digest: digest,
		asset: storage.DownloadAsset{PrivateFileVersion: file, Limited: true}}}
	handler, err := newHandler(site, "https://public.example", e, dir)
	if err != nil {
		t.Fatal(err)
	}
	server := slowServer(t, handler)
	const skipped = 5
	for _, tt := range []struct {
		byteRange string
		status    int
		want      []byte
	}{{"", http.StatusOK, content}, {"bytes=" + strconv.Itoa(skipped) + "-", http.StatusPartialContent, content[skipped:]}} {
		e.admitted = 0
		request, err := http.NewRequest(http.MethodGet, server.URL+PathPrefix+grant.String(), nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Host = "public.example"
		request.Header.Set("Authorization", "Bearer "+token)
		if tt.byteRange != "" {
			request.Header.Set("Range", tt.byteRange)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		got, size, err := slowRead(response.Body)
		response.Body.Close()
		wanted := sha256.Sum256(tt.want)
		if err != nil || response.StatusCode != tt.status || size != int64(len(tt.want)) || got != hex.EncodeToString(wanted[:]) {
			t.Errorf("%q: HTTP %d, %d of %d bytes, %v", tt.byteRange, response.StatusCode, size, len(tt.want), err)
		}
		if recorded := <-e.recorded; recorded != [2]int64{int64(tt.status), int64(len(tt.want))} || e.admitted != 1 {
			t.Errorf("%q: recorded %v after %d admissions", tt.byteRange, recorded, e.admitted)
		}
	}
}

// One large write lasts as long as its reader makes progress, too.
func TestStreamWriterDividesLargeWrites(t *testing.T) {
	content := slowTestFile()
	server := slowServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if n, err := newStreamWriter(w, 300*time.Millisecond).Write(content); err != nil || n != len(content) {
			t.Errorf("wrote %d of %d bytes: %v", n, len(content), err)
		}
	}))
	response, err := http.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if _, size, err := slowRead(response.Body); err != nil || size != int64(len(content)) {
		t.Fatalf("read %d of %d bytes: %v", size, len(content), err)
	}
}

// A reader that takes nothing does not hold the connection.
func TestStreamWriterEndsForAStalledReader(t *testing.T) {
	ended := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, err := io.Copy(newStreamWriter(w, 200*time.Millisecond), bytes.NewReader(slowTestFile()))
		ended <- err
	}))
	defer server.Close()
	response, err := http.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	select {
	case err := <-ended:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("the response ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a stalled reader still holds the connection")
	}
}
