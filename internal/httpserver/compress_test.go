package httpserver

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestCompressMiddleware(t *testing.T) {
	largeHTML := "<!doctype html><html><body>" + strings.Repeat("<p>Pressprout public page content.</p>", 80) + "</body></html>"
	largeCSS := strings.Repeat(".ps-card { display: grid; gap: 1rem; }\n", 80)
	largeJSON := `{"items":[` + strings.Repeat(`{"title":"Article","slug":"article"},`, 80) + `{"title":"Last","slug":"last"}]}`
	largeSVG := `<svg xmlns="http://www.w3.org/2000/svg">` + strings.Repeat(`<rect width="10" height="10"/>`, 80) + `</svg>`
	largeBinary := strings.Repeat("\xff\xd8\xff\xe0", 512)

	t.Run("compresses large compressible responses and weakens strong ETag", func(t *testing.T) {
		for _, tc := range []struct {
			name, ct, body string
		}{
			{"html", "text/html; charset=utf-8", largeHTML},
			{"css", "text/css; charset=utf-8", largeCSS},
			{"json", "application/json", largeJSON},
			{"rss", "application/rss+xml; charset=utf-8", "<rss>" + largeHTML + "</rss>"},
			{"svg", "image/svg+xml", largeSVG},
		} {
			t.Run(tc.name, func(t *testing.T) {
				h := CompressMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", tc.ct)
					w.Header().Set("ETag", `"strong123"`)
					w.Header().Set("Content-Length", strconv.Itoa(len(tc.body)))
					w.Header().Set("Vary", "Origin")
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(tc.body))
				}))
				req := httptest.NewRequest(http.MethodGet, "https://public.example/page", nil)
				req.Header.Set("Accept-Encoding", "br, gzip, deflate")
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)

				if rec.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200", rec.Code)
				}
				if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
					t.Fatalf("Content-Encoding = %q, want gzip", got)
				}
				if got := rec.Header().Get("ETag"); got != `W/"strong123"` {
					t.Fatalf("ETag = %q, want weak ETag", got)
				}
				if got := rec.Header().Get("Content-Length"); got != "" {
					t.Fatalf("Content-Length = %q, want removed", got)
				}
				vary := strings.Join(rec.Header().Values("Vary"), ", ")
				if !strings.Contains(vary, "Origin") || !strings.Contains(vary, "Accept-Encoding") {
					t.Fatalf("Vary = %q, want Origin and Accept-Encoding", vary)
				}
				if rec.Body.Len() >= len(tc.body) {
					t.Fatalf("compressed size %d >= raw size %d", rec.Body.Len(), len(tc.body))
				}
				gr, err := gzip.NewReader(rec.Body)
				if err != nil {
					t.Fatalf("gzip.NewReader: %v", err)
				}
				defer gr.Close()
				raw, err := io.ReadAll(gr)
				if err != nil {
					t.Fatalf("gunzip: %v", err)
				}
				if string(raw) != tc.body {
					t.Fatalf("gunzipped body mismatch")
				}
			})
		}
	})

	t.Run("respects Accept-Encoding negotiation and q=0", func(t *testing.T) {
		h := CompressMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(largeHTML))
		}))
		for _, enc := range []string{"", "identity", "gzip;q=0", "*, gzip;q=0", "*;q=0"} {
			req := httptest.NewRequest(http.MethodGet, "https://public.example/", nil)
			if enc != "" {
				req.Header.Set("Accept-Encoding", enc)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Header().Get("Content-Encoding") != "" {
				t.Fatalf("Accept-Encoding=%q compressed unexpectedly", enc)
			}
			if rec.Body.String() != largeHTML {
				t.Fatalf("Accept-Encoding=%q altered body", enc)
			}
			if !strings.Contains(strings.Join(rec.Header().Values("Vary"), ","), "Accept-Encoding") {
				t.Fatalf("Accept-Encoding=%q missing Vary: Accept-Encoding", enc)
			}
		}
	})

	t.Run("skips small payloads, binary media, SSE, Range, HEAD, and redirects", func(t *testing.T) {
		// Small HTML payload stays uncompressed with original Content-Length and strong ETag.
		small := CompressMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("ETag", `"small1"`)
			w.Header().Set("Content-Length", "11")
			_, _ = w.Write([]byte("<p>tiny</p>"))
		}))
		req := httptest.NewRequest(http.MethodGet, "https://public.example/", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		small.ServeHTTP(rec, req)
		if rec.Header().Get("Content-Encoding") != "" || rec.Header().Get("ETag") != `"small1"` || rec.Body.String() != "<p>tiny</p>" {
			t.Fatalf("small payload altered: ce=%q etag=%q body=%q", rec.Header().Get("Content-Encoding"), rec.Header().Get("ETag"), rec.Body.String())
		}

		// Already-compressed binary media.
		binary := CompressMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte(largeBinary))
		}))
		rec = httptest.NewRecorder()
		binary.ServeHTTP(rec, req)
		if rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != largeBinary {
			t.Fatalf("binary media was compressed")
		}

		// SSE stream is never buffered or compressed and preserves Flush().
		flushed := false
		sse := CompressMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: " + strings.Repeat("x", 2048) + "\n\n"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
				flushed = true
			}
		}))
		rec = httptest.NewRecorder()
		sse.ServeHTTP(rec, req)
		if !flushed || rec.Header().Get("Content-Encoding") != "" {
			t.Fatalf("SSE stream mishandled: flushed=%t ce=%q", flushed, rec.Header().Get("Content-Encoding"))
		}

		// Range request bypasses compression.
		rangeReq := httptest.NewRequest(http.MethodGet, "https://public.example/file", nil)
		rangeReq.Header.Set("Accept-Encoding", "gzip")
		rangeReq.Header.Set("Range", "bytes=0-100")
		rec = httptest.NewRecorder()
		CompressMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte(largeHTML))
		})).ServeHTTP(rec, rangeReq)
		if rec.Header().Get("Content-Encoding") != "" {
			t.Fatalf("Range request was compressed")
		}

		// Redirect with no body leaves Vary untouched.
		rec = httptest.NewRecorder()
		CompressMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", "https://public.example/next")
			w.WriteHeader(http.StatusPermanentRedirect)
		})).ServeHTTP(rec, req)
		if rec.Code != http.StatusPermanentRedirect || rec.Header().Get("Content-Encoding") != "" || rec.Header().Get("Vary") != "" {
			t.Fatalf("redirect altered: code=%d headers=%v", rec.Code, rec.Header())
		}
	})

	t.Run("preserves Vary on HEAD and matches weak ETag on gzip 304", func(t *testing.T) {
		h := CompressMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("ETag", `"strong123"`)
			if matchesETag(r.Header.Values("If-None-Match"), `"strong123"`) {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(largeJSON)))
			w.WriteHeader(http.StatusOK)
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(largeJSON))
			}
		}))

		// HEAD adds Vary: Accept-Encoding without compressing or weakening the identity ETag.
		headReq := httptest.NewRequest(http.MethodHead, "https://public.example/api", nil)
		headRec := httptest.NewRecorder()
		h.ServeHTTP(headRec, headReq)
		if headRec.Code != http.StatusOK || headRec.Body.Len() != 0 || headRec.Header().Get("Content-Encoding") != "" || headRec.Header().Get("ETag") != `"strong123"` {
			t.Fatalf("HEAD altered: code=%d body=%d ce=%q etag=%q", headRec.Code, headRec.Body.Len(), headRec.Header().Get("Content-Encoding"), headRec.Header().Get("ETag"))
		}
		if !strings.Contains(strings.Join(headRec.Header().Values("Vary"), ","), "Accept-Encoding") {
			t.Fatalf("HEAD missing Vary: Accept-Encoding")
		}

		// Gzip conditional 304 returns matching weak ETag and Vary: Accept-Encoding.
		condGzip := httptest.NewRequest(http.MethodGet, "https://public.example/api", nil)
		condGzip.Header.Set("Accept-Encoding", "gzip")
		condGzip.Header.Set("If-None-Match", `W/"strong123"`)
		condGzipRec := httptest.NewRecorder()
		h.ServeHTTP(condGzipRec, condGzip)
		if condGzipRec.Code != http.StatusNotModified || condGzipRec.Header().Get("ETag") != `W/"strong123"` {
			t.Fatalf("gzip 304 = %d etag=%q, want 304 W/\"strong123\"", condGzipRec.Code, condGzipRec.Header().Get("ETag"))
		}
		if !strings.Contains(strings.Join(condGzipRec.Header().Values("Vary"), ","), "Accept-Encoding") {
			t.Fatalf("gzip 304 missing Vary: Accept-Encoding")
		}

		// Identity conditional 304 keeps strong ETag and still sends Vary: Accept-Encoding.
		condIdentity := httptest.NewRequest(http.MethodGet, "https://public.example/api", nil)
		condIdentity.Header.Set("Accept-Encoding", "identity")
		condIdentity.Header.Set("If-None-Match", `"strong123"`)
		condIdentityRec := httptest.NewRecorder()
		h.ServeHTTP(condIdentityRec, condIdentity)
		if condIdentityRec.Code != http.StatusNotModified || condIdentityRec.Header().Get("ETag") != `"strong123"` {
			t.Fatalf("identity 304 = %d etag=%q, want 304 \"strong123\"", condIdentityRec.Code, condIdentityRec.Header().Get("ETag"))
		}
		if !strings.Contains(strings.Join(condIdentityRec.Header().Values("Vary"), ","), "Accept-Encoding") {
			t.Fatalf("identity 304 missing Vary: Accept-Encoding")
		}
	})

	t.Run("strips Accept-Ranges when compressing and forwards 1xx headers", func(t *testing.T) {
		rec := httptest.NewRecorder()
		var hints []int
		h := CompressMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Add("Link", "</app.css>; rel=preload; as=style")
			w.WriteHeader(http.StatusEarlyHints)
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Content-Length", strconv.Itoa(len(largeJSON)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(largeJSON))
		}))
		req := httptest.NewRequest(http.MethodGet, "https://public.example/api", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		h.ServeHTTP(&earlyHintsWriter{ResponseRecorder: rec, hints: &hints}, req)
		if len(hints) != 1 || hints[0] != http.StatusEarlyHints {
			t.Fatalf("expected 103 Early Hints forwarded, got %v", hints)
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("expected final status 200 after 103, got %d", rec.Code)
		}
		if rec.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("expected gzip after 103 Early Hints, got ce=%q", rec.Header().Get("Content-Encoding"))
		}
		if rec.Header().Get("Accept-Ranges") != "" {
			t.Fatalf("Accept-Ranges leaked on gzip response: %q", rec.Header().Get("Accept-Ranges"))
		}
		gr, err := gzip.NewReader(rec.Body)
		if err != nil {
			t.Fatalf("gzip.NewReader: %v", err)
		}
		raw, err := io.ReadAll(gr)
		_ = gr.Close()
		if err != nil || string(raw) != largeJSON {
			t.Fatalf("decompressed body mismatch: err=%v len=%d want=%d", err, len(raw), len(largeJSON))
		}
	})
}

type earlyHintsWriter struct {
	*httptest.ResponseRecorder
	hints *[]int
}

func (w *earlyHintsWriter) WriteHeader(code int) {
	if code >= 100 && code <= 199 && code != http.StatusSwitchingProtocols {
		*w.hints = append(*w.hints, code)
		return
	}
	w.ResponseRecorder.WriteHeader(code)
}
