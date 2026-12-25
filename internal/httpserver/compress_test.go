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
}
