package downloads

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/HugoSmits86/nativewebp"
	"github.com/RCooLeR/kit/imagevariant"
	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func variantHTTPSource(t *testing.T) (string, storage.FeaturedRendition) {
	t.Helper()
	dir := t.TempDir()
	pixels := image.NewRGBA(image.Rect(0, 0, 800, 400))
	for y := 0; y < 400; y++ {
		for x := 0; x < 800; x++ {
			pixels.SetRGBA(x, y, color.RGBA{uint8(x), uint8(y), 90, 255})
		}
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, pixels, &jpeg.Options{Quality: 82}); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(encoded.Bytes())
	source := storage.FeaturedRendition{Checksum: hex.EncodeToString(digest[:]), Size: int64(encoded.Len()), Width: 800, Height: 400, MediaType: "image/jpeg"}
	if err := os.WriteFile(filepath.Join(dir, source.Checksum), encoded.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return dir, source
}
func variantRequest(handler http.Handler, method, target, etag, byteRange string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, nil)
	if etag != "" {
		request.Header.Set("If-None-Match", etag)
	}
	if byteRange != "" {
		request.Header.Set("Range", byteRange)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestImageVariantHTTPPlacementAndValidators(t *testing.T) {
	for _, prefix := range []string{content.FeaturedImagePrefix, content.InlineImagePrefix, content.GalleryImagePrefix, content.SiteImagePrefix} {
		t.Run(prefix, func(t *testing.T) {
			dir, source := variantHTTPSource(t)
			site, host, article, version := uuid.New(), uuid.New(), uuid.New(), uuid.New()
			cache := variantTestCache()
			original := cache.process
			var decodes, lookups atomic.Int32
			cache.process = func(ctx context.Context, dir string, source storage.FeaturedRendition, recipe imagevariant.Recipe) (imagevariant.Result, error) {
				decodes.Add(1)
				return original(ctx, dir, source, recipe)
			}
			var handler http.Handler
			target := prefix + article.String() + "/" + version.String() + "/small.jpg"
			if prefix == content.SiteImagePrefix {
				target = prefix + version.String() + "/small.jpg"
				handler = siteImageHandler(site, dir, func(_ context.Context, s, v uuid.UUID) (storage.FeaturedRendition, error) {
					if s != site || v != version {
						t.Error("wrong site placement")
					}
					lookups.Add(1)
					return source, nil
				}, cache)
			} else {
				handler = articleImageHandlerUsing(site, host, dir, prefix, func(_ context.Context, s, h, a, v uuid.UUID) (storage.FeaturedRendition, error) {
					if s != site || h != host || a != article || v != version {
						t.Error("wrong article placement")
					}
					lookups.Add(1)
					return source, nil
				}, cache)
			}
			response := variantRequest(handler, http.MethodGet, target, "", "")
			if response.Code != 200 {
				t.Fatalf("generation status %d", response.Code)
			}
			geometry, err := jpeg.DecodeConfig(bytes.NewReader(response.Body.Bytes()))
			if err != nil || geometry.Width != 320 || geometry.Height != 160 {
				t.Fatalf("not actual contained JPEG: %v %#v", err, geometry)
			}
			etag := response.Header().Get("ETag")
			if etag == "" || response.Header().Get("X-Content-Type-Options") != "nosniff" || response.Header().Get("Content-Type") != "image/jpeg" || response.Header().Get("X-Pressprout-Image-Width") != "320" {
				t.Fatal("missing validated image headers")
			}
			before := lookups.Load()
			for _, request := range []struct {
				method, etag, rangeValue string
				status                   int
			}{{"GET", etag, "", 304}, {"HEAD", "", "", 200}, {"GET", "", "bytes=0-9", 206}, {"GET", "", "bytes=0-1,4-5", 416}} {
				got := variantRequest(handler, request.method, target, request.etag, request.rangeValue)
				if got.Code != request.status {
					t.Fatalf("%+v got %d", request, got.Code)
				}
				if request.status == 304 || request.method == "HEAD" {
					if got.Body.Len() != 0 {
						t.Fatal("conditional/HEAD response contains bytes")
					}
				}
				if request.status == 206 && got.Body.Len() != 10 {
					t.Fatal("range not bounded")
				}
			}
			if decodes.Load() != 1 || lookups.Load() != before+4 {
				t.Fatal("warm requests skipped authority or decoded again")
			}
			for _, bad := range []string{target + "?width=1", target + "?", strings.Replace(target, "small.jpg", "huge.jpg", 1), strings.Replace(target, "small.jpg", "small.JPG", 1)} {
				if got := variantRequest(handler, "GET", bad, "", ""); got.Code != 404 {
					t.Fatalf("unbounded recipe accepted: %q %d", bad, got.Code)
				}
			}
			if got := variantRequest(handler, "POST", target, "", ""); got.Code != 405 {
				t.Fatal("mutation method accepted")
			}
		})
	}
}

func TestImageVariantHTTPWarmCacheCannotHideMissingChangedOrSymlinkSource(t *testing.T) {
	for _, mode := range []string{"missing", "size", "symlink"} {
		t.Run(mode, func(t *testing.T) {
			dir, source := variantHTTPSource(t)
			article, version := uuid.New(), uuid.New()
			handler := articleImageHandlerUsing(uuid.New(), uuid.New(), dir, content.FeaturedImagePrefix, func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID) (storage.FeaturedRendition, error) {
				return source, nil
			}, variantTestCache())
			target := content.FeaturedImagePrefix + article.String() + "/" + version.String() + "/small.jpg"
			first := variantRequest(handler, "GET", target, "", "")
			if first.Code != 200 {
				t.Fatal(first.Code)
			}
			blob := filepath.Join(dir, source.Checksum)
			switch mode {
			case "missing":
				if err := os.Remove(blob); err != nil {
					t.Fatal(err)
				}
			case "size":
				if err := os.WriteFile(blob, []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				data, err := os.ReadFile(blob)
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(filepath.Join(dir, "alias"), data, 0600); err != nil {
					t.Fatal(err)
				}
				if err = os.Remove(blob); err != nil {
					t.Fatal(err)
				}
				if err = os.Symlink("alias", blob); err != nil {
					t.Skip("symlink unavailable", err)
				}
			}
			got := variantRequest(handler, "GET", target, first.Header().Get("ETag"), "")
			if got.Code != 503 || got.Header().Get("ETag") != "" || !strings.Contains(got.Header().Get("Cache-Control"), "no-store") {
				t.Fatalf("cache hid source damage: %d", got.Code)
			}
		})
	}
}

func TestImageVariantHTTPRechecksLiveEligibilityAfterGeneration(t *testing.T) {
	for _, mode := range []string{"withdraw", "replace"} {
		t.Run(mode, func(t *testing.T) {
			dir, source := variantHTTPSource(t)
			article, version := uuid.New(), uuid.New()
			var mu sync.Mutex
			current := source
			withdrawn := false
			cache := variantTestCache()
			original := cache.process
			started, release := make(chan struct{}), make(chan struct{})
			cache.process = func(ctx context.Context, dir string, source storage.FeaturedRendition, recipe imagevariant.Recipe) (imagevariant.Result, error) {
				result, err := original(ctx, dir, source, recipe)
				close(started)
				select {
				case <-release:
				case <-ctx.Done():
					return imagevariant.Result{}, ctx.Err()
				}
				return result, err
			}
			handler := articleImageHandlerUsing(uuid.New(), uuid.New(), dir, content.InlineImagePrefix, func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID) (storage.FeaturedRendition, error) {
				mu.Lock()
				defer mu.Unlock()
				if withdrawn {
					return storage.FeaturedRendition{}, storage.ErrNotFound
				}
				return current, nil
			}, cache)
			target := content.InlineImagePrefix + article.String() + "/" + version.String() + "/small.jpg"
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() { done <- variantRequest(handler, "GET", target, "", "") }()
			<-started
			mu.Lock()
			if mode == "withdraw" {
				withdrawn = true
			} else {
				current.Checksum = strings.Repeat("b", 64)
			}
			mu.Unlock()
			close(release)
			got := <-done
			want := 503
			if mode == "withdraw" {
				want = 404
			}
			if got.Code != want || got.Header().Get("ETag") != "" {
				t.Fatalf("served stale generation after %s: %d", mode, got.Code)
			}
			// Warm generated bytes remain subordinate to the initial native eligibility lookup.
			again := variantRequest(handler, "GET", target, `"anything"`, "")
			if again.Code != want {
				t.Fatalf("warm cache bypassed current state: %d", again.Code)
			}
		})
	}
}

func TestImageVariantHTTPWebPAndSiteSEOConversion(t *testing.T) {
	dir := t.TempDir()
	img := image.NewNRGBA(image.Rect(0, 0, 2000, 1000))
	for y := 0; y < 1000; y++ {
		for x := 0; x < 1000; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 10, G: 180, B: 60, A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := nativewebp.Encode(&encoded, img, nil); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(encoded.Bytes())
	source := storage.FeaturedRendition{
		Checksum:  hex.EncodeToString(digest[:]),
		Size:      int64(encoded.Len()),
		Width:     2000,
		Height:    1000,
		MediaType: content.WebPRendition,
	}
	if err := os.WriteFile(filepath.Join(dir, source.Checksum), encoded.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	site, host, article, version := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	cache := variantTestCache()
	handler := articleImageHandlerUsing(site, host, dir, content.FeaturedImagePrefix, func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID) (storage.FeaturedRendition, error) {
		return source, nil
	}, cache)

	// The address in the other raster format leads to the picture as it is now.
	for from, to := range map[string]string{".jpg": ".webp", "/small.jpg": "/small.webp"} {
		address := content.FeaturedImagePrefix + article.String() + "/" + version.String()
		got := variantRequest(handler, "GET", address+from, "", "")
		if got.Code != http.StatusFound || got.Header().Get("Location") != address+to || got.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s on WebP rendition = %d to %q (%s)", from, got.Code, got.Header().Get("Location"), got.Header().Get("Cache-Control"))
		}
	}
	if got := variantRequest(handler, "GET", content.FeaturedImagePrefix+article.String()+"/"+version.String()+".svg", "", ""); got.Code != 404 {
		t.Fatalf(".svg on WebP rendition = %d, want 404", got.Code)
	}
	withdrawn := articleImageHandlerUsing(site, host, dir, content.FeaturedImagePrefix, func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID) (storage.FeaturedRendition, error) {
		return storage.FeaturedRendition{}, storage.ErrNotFound
	}, cache)
	for _, suffix := range []string{".jpg", ".webp", "/small.jpg"} {
		if got := variantRequest(withdrawn, "GET", content.FeaturedImagePrefix+article.String()+"/"+version.String()+suffix, "", ""); got.Code != 404 {
			t.Fatalf("%s of a withdrawn picture = %d, want 404", suffix, got.Code)
		}
	}

	// Approved .webp and xlarge/small .webp variants preserve format and alpha.
	approved := variantRequest(handler, "GET", content.FeaturedImagePrefix+article.String()+"/"+version.String()+".webp", "", "")
	if approved.Code != 200 || approved.Header().Get("Content-Type") != content.WebPRendition {
		t.Fatalf("approved .webp = %d %q", approved.Code, approved.Header().Get("Content-Type"))
	}
	small := variantRequest(handler, "GET", content.FeaturedImagePrefix+article.String()+"/"+version.String()+"/small.webp", "", "")
	if small.Code != 200 || small.Header().Get("Content-Type") != content.WebPRendition || small.Header().Get("X-Pressprout-Image-Width") != "320" {
		t.Fatalf("small.webp = %d %q width=%s", small.Code, small.Header().Get("Content-Type"), small.Header().Get("X-Pressprout-Image-Width"))
	}
	decoded, format, err := image.Decode(bytes.NewReader(small.Body.Bytes()))
	if err != nil || format != "webp" || decoded.Bounds().Dx() != 320 || decoded.Bounds().Dy() != 160 {
		t.Fatalf("decoded small.webp = %q %v err=%v", format, decoded.Bounds(), err)
	}
	if _, _, _, a := decoded.At(300, 80).RGBA(); a != 0 {
		t.Fatalf("small.webp lost transparency: alpha=%d", a)
	}
	xlarge := variantRequest(handler, "GET", content.FeaturedImagePrefix+article.String()+"/"+version.String()+"/xlarge.webp", "", "")
	if xlarge.Code != 200 || xlarge.Header().Get("X-Pressprout-Image-Width") != "1920" || xlarge.Header().Get("X-Pressprout-Image-Height") != "960" {
		t.Fatalf("xlarge.webp = %d %sx%s", xlarge.Code, xlarge.Header().Get("X-Pressprout-Image-Width"), xlarge.Header().Get("X-Pressprout-Image-Height"))
	}

	// Site SEO image handler converts a WebP cover/logo to valid JPEG for social crawlers.
	seoHandler := siteImageHandler(site, dir, func(context.Context, uuid.UUID, uuid.UUID) (storage.FeaturedRendition, error) {
		return source, nil
	}, cache)
	seoFull := variantRequest(seoHandler, "GET", content.SiteImagePath(version.String()), "", "")
	if seoFull.Code != 200 || seoFull.Header().Get("Content-Type") != content.JPEGRendition {
		t.Fatalf("site SEO JPEG from WebP = %d %q", seoFull.Code, seoFull.Header().Get("Content-Type"))
	}
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(seoFull.Body.Bytes())); err != nil || cfg.Width != 2000 || cfg.Height != 1000 {
		t.Fatalf("site SEO JPEG decode = %+v err=%v", cfg, err)
	}
}
