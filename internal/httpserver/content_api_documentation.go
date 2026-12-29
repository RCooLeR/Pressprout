package httpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/docbundle"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type publicDocumentationReader interface {
	ListPublicDocumentationReleases(context.Context, storage.PublicContentQuery, string) ([]storage.PublicDocumentationRelease, error)
	ResolvePublicDocumentation(context.Context, storage.PublicContentQuery) (storage.PublicRenderGate, storage.PublicPage, error)
}

type contentAPIRelease struct {
	SoftwareRelease string `json:"software_release"`
	Development     bool   `json:"development"`
}

func (a *ContentAPI) serveDocumentation(ctx context.Context, w http.ResponseWriter, r *http.Request, kind string, values url.Values, epoch uuid.UUID) {
	reader, ok := a.reader.(publicDocumentationReader)
	if !ok {
		a.problem(w, r, 404)
		return
	}
	locale := values.Get("locale")
	canonical, err := storage.CanonicalLocale(locale)
	if err != nil || locale != canonical {
		a.problem(w, r, 400)
		return
	}
	q := storage.PublicContentQuery{SiteID: a.site, HostID: a.host, Locale: locale, Limit: 1}
	if kind == "documentation/resolve" {
		q.SoftwareRelease, q.TopicID = values.Get("software_release"), values.Get("topic_id")
		if !docbundle.ValidSoftwareRelease(q.SoftwareRelease) || !docbundle.ValidTopicID(q.TopicID) {
			a.problem(w, r, 400)
			return
		}
		_, page, err := reader.ResolvePublicDocumentation(ctx, q)
		if err != nil {
			a.failure(w, r, err)
			return
		}
		a.sendPublicDetail(ctx, w, r, page, values.Get("format"), epoch)
		return
	}
	limit := 20
	if text := values.Get("limit"); text != "" {
		limit, err = strconv.Atoi(text)
		if err != nil || strconv.Itoa(limit) != text || limit < 1 || limit > a.maxPageSize() {
			a.problem(w, r, 400)
			return
		}
	}
	q.Limit = limit + 1
	after := ""
	if token := values.Get("after"); token != "" {
		cursor, err := a.readCursor(token, kind, q)
		if err != nil {
			a.problem(w, r, 400)
			return
		}
		after = cursor.SoftwareRelease
	}
	rows, err := reader.ListPublicDocumentationReleases(ctx, q, after)
	if err != nil {
		a.failure(w, r, err)
		return
	}
	result := struct {
		Items []contentAPIRelease `json:"items"`
		Next  string              `json:"next_cursor,omitempty"`
	}{Items: make([]contentAPIRelease, 0, min(limit, len(rows)))}
	if len(rows) > limit {
		rows = rows[:limit]
		raw, _ := json.Marshal(contentAPICursor{Version: 1, Scope: a.cursorScope(kind, q), SoftwareRelease: rows[len(rows)-1].SoftwareRelease})
		result.Next = base64.RawURLEncoding.EncodeToString(raw)
	}
	for _, row := range rows {
		result.Items = append(result.Items, contentAPIRelease{SoftwareRelease: row.SoftwareRelease, Development: row.SoftwareRelease == "next"})
	}
	a.send(w, r, result, locale, epoch)
}
