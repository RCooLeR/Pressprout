package downloads

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/mp4"
	"github.com/RCooLeR/Pressprout/internal/mp4/mp4test"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const testSubtitles = "WEBVTT\n\n00:00.650 --> 00:05.874\nСвітло вимкнули.\n"

// videoFixture answers like the database does while allowed is set.
type videoFixture struct {
	site, host, article, video, poster, subtitles uuid.UUID
	film, captions                                storage.PrivateFileVersion
	picture                                       storage.FeaturedRendition
	allowed                                       bool
	failure                                       error
}

func (f *videoFixture) check(site, host, article, video uuid.UUID) error {
	if f.failure != nil {
		return f.failure
	}
	if !f.allowed || site != f.site || host != f.host || article != f.article || video != f.video {
		return storage.ErrNotFound
	}
	return nil
}

func (f *videoFixture) PublishedVideo(_ context.Context, site, host, article, version uuid.UUID) (storage.PrivateFileVersion, error) {
	return f.film, f.check(site, host, article, version)
}

func (f *videoFixture) PublishedVideoPoster(_ context.Context, site, host, article, video, poster uuid.UUID) (storage.FeaturedRendition, error) {
	if poster != f.poster {
		return storage.FeaturedRendition{}, storage.ErrNotFound
	}
	return f.picture, f.check(site, host, article, video)
}

func (f *videoFixture) PublishedVideoSubtitles(_ context.Context, site, host, article, video, subtitles uuid.UUID) (storage.PrivateFileVersion, error) {
	if subtitles != f.subtitles {
		return storage.PrivateFileVersion{}, storage.ErrNotFound
	}
	return f.captions, f.check(site, host, article, video)
}

func storeTestBlob(t *testing.T, dir, kind string, data []byte) storage.PrivateFileVersion {
	t.Helper()
	file := storage.PrivateFileVersion{ContentType: kind, Checksum: fmt.Sprintf("%x", sha256.Sum256(data)), Size: int64(len(data))}
	if err := os.WriteFile(filepath.Join(dir, file.Checksum), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

func newVideoFixture(t *testing.T, dir string, film []byte) *videoFixture {
	t.Helper()
	picture := storeTestBlob(t, dir, content.JPEGRendition, []byte("poster pixels"))
	return &videoFixture{site: uuid.New(), host: uuid.New(), article: uuid.New(), video: uuid.New(), poster: uuid.New(), subtitles: uuid.New(), allowed: true,
		film: storeTestBlob(t, dir, mp4.MediaType, film), captions: storeTestBlob(t, dir, storage.SubtitlesMediaType, []byte(testSubtitles)),
		picture: storage.FeaturedRendition{Checksum: picture.Checksum, Size: picture.Size, Width: 1280, Height: 853, MediaType: content.JPEGRendition}}
}

func TestPublicVideoDelivery(t *testing.T) {
	dir := t.TempDir()
	film := mp4test.Movie(mp4test.Options{})
	f := newVideoFixture(t, dir, film)
	h := videoHandler(f.site, f.host, dir, f, nil)
	path := content.VideoPath(f.article, f.video)
	poster := content.VideoPosterPath(f.article, f.video, f.poster, content.JPEGRendition)
	subtitles := content.VideoSubtitlesPath(f.article, f.video, f.subtitles)
	request := func(method, target string, headers http.Header, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, target, nil)
		for name, values := range headers {
			r.Header[name] = values
		}
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s %v: got %d, want %d", method, target, headers, w.Code, status)
		}
		if w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s %s: no nosniff", method, target)
		}
		if status >= 400 && w.Header().Get("Content-Type") == mp4.MediaType {
			t.Fatalf("%s %s: an error looks like a video", method, target)
		}
		return w
	}
	ranged := func(value string) http.Header { return http.Header{"Range": {value}} }
	size := len(film)

	w := request(http.MethodGet, path, nil, 200)
	etag := w.Header().Get("ETag")
	if !bytes.Equal(w.Body.Bytes(), film) || w.Header().Get("Content-Type") != mp4.MediaType || w.Header().Get("Accept-Ranges") != "bytes" ||
		w.Header().Get("Cache-Control") != "public, no-cache, must-revalidate" || etag != `"`+f.film.Checksum+`"` ||
		w.Header().Get("Content-Security-Policy") != "default-src 'none'; sandbox" {
		t.Fatal(w.Header())
	}
	if head := request(http.MethodHead, path, nil, 200); head.Body.Len() != 0 || head.Header().Get("Content-Length") != fmt.Sprint(size) {
		t.Fatal("HEAD returned video bytes or no length")
	}
	for value, want := range map[string]string{"bytes=4-7": "bytes 4-7/", "bytes=-8": fmt.Sprintf("bytes %d-%d/", size-8, size-1), "bytes=10-": fmt.Sprintf("bytes 10-%d/", size-1)} {
		got := request(http.MethodGet, path, ranged(value), 206)
		if got.Header().Get("Content-Range") != want+fmt.Sprint(size) {
			t.Fatalf("%s: %v", value, got.Header())
		}
	}
	if got := request(http.MethodGet, path, ranged(fmt.Sprintf("bytes=%d-", size)), 416); got.Header().Get("Content-Range") != fmt.Sprintf("bytes */%d", size) {
		t.Fatal(got.Header())
	}
	request(http.MethodGet, path, http.Header{"If-None-Match": {etag}}, 304)
	request(http.MethodGet, path, http.Header{"Range": {"bytes=0-1"}, "If-Range": {etag}}, 206)
	request(http.MethodGet, path, http.Header{"Range": {"bytes=0-1"}, "If-Range": {`"older"`}}, 200)

	if got := request(http.MethodGet, poster, nil, 200); got.Header().Get("Content-Type") != content.JPEGRendition || got.Body.String() != "poster pixels" {
		t.Fatal(got.Header())
	}
	posterWas := strings.TrimSuffix(poster, ".jpg") + ".webp" // its address before a rebuild
	if got := request(http.MethodGet, posterWas, nil, 302); got.Header().Get("Location") != poster {
		t.Fatal(got.Header())
	}
	if got := request(http.MethodGet, subtitles, nil, 200); got.Header().Get("Content-Type") != "text/vtt; charset=utf-8" || got.Body.String() != testSubtitles {
		t.Fatal(got.Header())
	}

	upper := content.VideoPrefix + strings.ToUpper(f.article.String()) + "/" + f.video.String() + ".mp4"
	for _, wrong := range []string{
		path + "?extra", path + "?", path + ".jpg", strings.TrimSuffix(path, ".mp4"), strings.TrimSuffix(path, ".mp4") + ".vtt", upper,
		content.VideoPath(uuid.New(), f.video), content.VideoPath(f.article, uuid.New()), content.VideoPath(f.article, uuid.Nil),
		strings.TrimSuffix(poster, ".jpg") + ".svg", strings.TrimSuffix(poster, ".jpg") + ".vtt", strings.TrimSuffix(poster, ".jpg") + ".mp4",
		strings.TrimSuffix(subtitles, ".vtt") + ".jpg", content.VideoPrefix, content.VideoPrefix + "../x.mp4", poster + "/" + f.poster.String() + ".jpg",
	} {
		request(http.MethodGet, wrong, nil, 404)
	}
	if got := request(http.MethodPut, path, nil, 405); got.Header().Get("Allow") != "GET, HEAD" {
		t.Fatal(got.Header())
	}

	const reader = "https://reader.example"
	cors := http.Header{"Origin": {reader}, "Range": {"bytes=0-"}}
	checkOrigin := func(w *httptest.ResponseRecorder, want string) {
		t.Helper()
		if w.Header().Get("Access-Control-Allow-Origin") != want || w.Header().Get("Access-Control-Allow-Credentials") != "" || want != "" && w.Header().Get("Vary") != "Origin" {
			t.Fatal(w.Header())
		}
	}
	checkOrigin(request(http.MethodGet, path, cors, 206), "")
	h = videoHandler(f.site, f.host, dir, f, map[string]struct{}{reader: {}})
	for _, url := range []string{path, subtitles} {
		checkOrigin(request(http.MethodGet, url, cors, 206), reader)
		checkOrigin(request(http.MethodHead, url, http.Header{"Origin": {reader}}, 200), reader)
		checkOrigin(request(http.MethodGet, url, http.Header{"Origin": {"https://unknown.example"}}, 200), "")
	}
	checkOrigin(request(http.MethodGet, poster, cors, 206), "")
	// A browser's copy must not outlive the permission.
	f.allowed = false
	for _, address := range []string{path, poster, posterWas, subtitles} {
		if got := request(http.MethodGet, address, http.Header{"Range": {"bytes=0-1"}, "If-None-Match": {etag}}, 404); got.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal(got.Header())
		}
		request(http.MethodHead, address, nil, 404)
		checkOrigin(request(http.MethodGet, address, cors, 404), "")
	}
	f.allowed, f.failure = true, errors.New("database is away")
	request(http.MethodGet, path, nil, 503)
	f.failure = nil
	if err := os.Remove(filepath.Join(dir, f.film.Checksum)); err != nil {
		t.Fatal(err)
	}
	if got := request(http.MethodGet, path, nil, 503); got.Header().Get("Cache-Control") != "private, no-store" || got.Header().Get("ETag") != "" {
		t.Fatal(got.Header())
	}
}

func TestPrivateVideoPreview(t *testing.T) {
	dir := t.TempDir()
	film := storeTestBlob(t, dir, mp4.MediaType, mp4test.Movie(mp4test.Options{}))
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Range", "bytes=4-7")
	w := httptest.NewRecorder()
	ServePrivateVideo(w, r, dir, film)
	if w.Code != 206 || w.Body.String() != "ftyp" || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal(w.Code, w.Header())
	}
	vtt := storeTestBlob(t, dir, storage.SubtitlesMediaType, []byte(testSubtitles))
	w = httptest.NewRecorder()
	ServePrivateVideo(w, httptest.NewRequest(http.MethodGet, "/", nil), dir, vtt)
	if w.Code != 200 || w.Body.String() != testSubtitles || w.Header().Get("Content-Type") != "text/vtt; charset=utf-8" || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal(w.Code, w.Header())
	}
	film.ContentType = "text/plain"
	w = httptest.NewRecorder()
	if ServePrivateVideo(w, r, dir, film); w.Code != 404 {
		t.Fatal(w.Code)
	}
}

// A reader slower than the server's limit for a whole response still receives
// the complete film, as long as it keeps reading.
func TestVideoOutlivesWriteTimeout(t *testing.T) {
	dir := t.TempDir()
	f := newVideoFixture(t, dir, mp4test.Movie(mp4test.Options{Media: slowTestFile()}))
	server := slowServer(t, videoHandler(f.site, f.host, dir, f, nil))
	response, err := http.Get(server.URL + content.VideoPath(f.article, f.video))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if got, size, err := slowRead(response.Body); err != nil || got != f.film.Checksum {
		t.Fatalf("the film was cut short after %d of %d bytes: %v", size, f.film.Size, err)
	}
}

func TestSubtitleDetection(t *testing.T) {
	for raw, want := range map[string]string{
		testSubtitles:                        storage.SubtitlesMediaType,
		"\xef\xbb\xbf" + testSubtitles:       storage.SubtitlesMediaType,
		"WEBVTT":                             storage.SubtitlesMediaType,
		"WEBVTT - Назва\n":                   storage.SubtitlesMediaType,
		"WEBVTTX\n":                          "text/plain; charset=utf-8",
		"1\n00:00:00,650 --> 00:00:05,874\n": "text/plain; charset=utf-8",
	} {
		if got := detectContentType([]byte(raw)); got != want {
			t.Errorf("%q detected as %s, want %s", raw, got, want)
		}
	}
	for raw, want := range map[string]bool{
		testSubtitles: true,
		"WEBVTT\n\n00:10.000 --> 00:05.000\nBackwards":                                        false,
		"WEBVTT\n\n00:05.000 --> 00:00:05.000\nEmpty":                                         false,
		"WEBVTT\n\n00:59.999 --> 01:00.000\nForward":                                          true,
		"WEBVTT\n\nNOTE example\n00:00.000 --> 00:01.000\nHidden":                             false,
		"WEBVTT\n\nNOTE\n00:00.000 --> 00:01.000\nHidden\n\n00:02.000 --> 00:03.000\nVisible": true,
		"WEBVTT\n\n00:00.000 --> 00:01.000\n  \n":                                             false,
		strings.ReplaceAll("\xef\xbb\xbf"+testSubtitles, "\n", "\r\n"):                        true,
		"WEBVTT\n\nintro\n01:00:00.000 --> 101:00:05.000 align:start\nText":                   true,
		"WEBVTT\n":                                false,
		"WEBVTT\n\n00:00:00,650 --> 00:05,874\n":  false,
		"WEBVTT\n\n00:00.650 --> 00:05.874\n\xff": false,
		"WEBVTT\n\n00:00.650 --> 00:05.874\n\x00": false,
		"1\n00:00.650 --> 00:05.874\nText":        false,
	} {
		if got := validSubtitles([]byte(raw)); got != want {
			t.Errorf("%q valid: %v, want %v", raw, got, want)
		}
	}
}
