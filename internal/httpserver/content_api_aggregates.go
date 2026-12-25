package httpserver

import (
	"context"
	jsonv2 "encoding/json/v2"
	"net/http"
	"strconv"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Encode the complete representation before the final authority check.
// Markdown retains its existing omission contract and never invokes modules.
func (a *ContentAPI) sendPublicDetail(ctx context.Context, w http.ResponseWriter, r *http.Request, page storage.PublicPage, format string, epoch uuid.UUID) {
	policy, _ := a.addressPolicy(ctx)
	if page.PublicAggregates == nil {
		a.sendDetail(w, r, a.detailWithPolicy(policy, page), format, epoch)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Del("ETag")
	w.Header().Del("Last-Modified")
	var body []byte
	incomplete := false
	if format == "markdown" {
		var err error
		body, incomplete, err = publicMarkdown(a.detailWithPolicy(policy, page))
		if err != nil {
			a.problem(w, r, 503)
			return
		}
	} else {
		blocks, err := presentPublicAggregates(ctx, page, nil)
		if err != nil {
			a.problem(w, r, 503)
			return
		}
		var encoded contentAPIBuffer
		if err := jsonv2.MarshalWrite(&encoded, a.detailBlocks(policy, page, blocks), jsonv2.Deterministic(true)); err != nil {
			a.problem(w, r, 503)
			return
		}
		body = encoded.Bytes()
	}
	if err := recheckPublicAggregateResponse(ctx, a.reader, page.PublicAggregates); err != nil {
		a.problem(w, r, 503)
		return
	}
	if format == "markdown" {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Link", "<"+a.publicURL(policy, page.Path)+">; rel=\"canonical\"")
		w.Header().Set("X-Pressprout-Markdown-Version", "1")
		w.Header().Set("X-Pressprout-Markdown-Incomplete", strconv.FormatBool(incomplete))
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Del("ETag")
	w.Header().Set("Content-Language", page.Locale)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(body)
	}
}
