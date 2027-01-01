package httpserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/docbundle"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

const ContentAPIPath = "/_pressprout/api/v1"
const maxContentAPIBytes = 16 << 20
const maxContentPathBytes = 1536

// Reserve the selector and cursor budget independently of filters. Every
// byte of a key or value can occupy three bytes after query encoding.
func maxContentQueryBytes(kind string) int {
	const selectorBytes = 4096
	switch kind {
	case "content", "search":
		return selectorBytes + 3*storage.MaxPublicFieldFilters*(maxFilterKeyBytes+storage.MaxPublicFieldFilterBytes)
	case "content/collections":
		// The source path is already URL-escaped before query encoding.
		return selectorBytes + 3*maxContentPathBytes + maxEncodedChoiceFilters
	case "content/resolve":
		return selectorBytes + 3*maxContentPathBytes
	default:
		return selectorBytes
	}
}

//go:embed content_api_openapi.json
var contentAPIOpenAPI []byte

type ContentAPIReader interface {
	ModuleOn(context.Context, string) bool
	RuntimeEpoch(context.Context) (uuid.UUID, error)
	PublicContentLocales(context.Context, uuid.UUID, uuid.UUID) (storage.LanguageLayout, error)
	ListPublicContentTypes(context.Context, storage.PublicContentQuery, uuid.UUID) ([]storage.PublicContentType, error)
	ListPublicContent(context.Context, storage.PublicContentQuery) ([]storage.PublicContentSummary, error)
	ReadPublicContent(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicRenderGate, storage.PublicPage, error)
}

// ContentAPI is an anonymous public projection. Editorial sessions and article
// unlock cookies do not grant any additional access through this handler.
type ContentAPI struct {
	site, host         uuid.UUID
	origin             url.URL
	reader             ContentAPIReader
	images             bool
	epoch              string
	allowedOrigins     map[string]struct{}
	navigationLocation func(context.Context, *storage.ThemeReference, string) (bool, string, error)
	collectionTheme    func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error)
	hybridSearch       HybridSearch
}

func NewContentAPI(site, host uuid.UUID, origin string, reader ContentAPIReader, images bool, epoch string, allowedOrigins ...string) (*ContentAPI, error) {
	parsed, err := ParseOrigin(origin)
	if err != nil || site == uuid.Nil || host == uuid.Nil || reader == nil {
		return nil, storage.ErrInvalid
	}
	allowed, err := ContentAPIOrigins(allowedOrigins)
	if err != nil {
		return nil, err
	}
	return &ContentAPI{site: site, host: host, origin: *parsed, reader: reader, images: images, epoch: epoch, allowedOrigins: allowed}, nil
}

type contentAPICursor struct {
	Version         int       `json:"v"`
	Scope           string    `json:"s"`
	ID              uuid.UUID `json:"id"`
	PublishedAt     time.Time `json:"at,omitzero"`
	SoftwareRelease string    `json:"software_release,omitempty"`
}

func (a *ContentAPI) cursorScope(kind string, q storage.PublicContentQuery) string {
	parts := []string{a.site.String(), a.host.String(), kind, q.Locale, q.Namespace, q.TypeKey}
	// Preserve cursor scopes issued before documentation selectors existed.
	if q.SoftwareRelease != "" || q.TopicID != "" {
		parts = append(parts, q.SoftwareRelease, q.TopicID)
	}
	if q.TermID != uuid.Nil {
		parts = append(parts, q.TermID.String())
	}
	if !q.UpdatedSince.IsZero() {
		parts = append(parts, "updated_since="+q.UpdatedSince.UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano))
	}
	identity, _ := json.Marshal(parts)
	return fmt.Sprintf("%x", sha256.Sum256(identity))
}
func (a *ContentAPI) cursor(kind string, q storage.PublicContentQuery, id uuid.UUID, at time.Time) string {
	raw, _ := json.Marshal(contentAPICursor{Version: 1, Scope: a.cursorScope(kind, q), ID: id, PublishedAt: at.UTC()})
	return base64.RawURLEncoding.EncodeToString(raw)
}
func (a *ContentAPI) readCursor(token, kind string, q storage.PublicContentQuery) (contentAPICursor, error) {
	var cursor contentAPICursor
	if len(token) > 512 {
		return cursor, storage.ErrInvalid
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || jsonv2.Unmarshal(raw, &cursor, jsonv2.RejectUnknownMembers(true)) != nil || cursor.Version != 1 || cursor.Scope != a.cursorScope(kind, q) {
		return cursor, storage.ErrInvalid
	}
	if kind == "documentation/releases" {
		if cursor.ID != uuid.Nil || !cursor.PublishedAt.IsZero() || !docbundle.ValidSoftwareRelease(cursor.SoftwareRelease) {
			return cursor, storage.ErrInvalid
		}
		return cursor, nil
	}
	if cursor.ID == uuid.Nil || cursor.SoftwareRelease != "" {
		return cursor, storage.ErrInvalid
	}
	if kind == "types" && !cursor.PublishedAt.IsZero() {
		return cursor, storage.ErrInvalid
	}
	if (kind == "content" || strings.HasPrefix(kind, "term-content/")) && !(storage.ArchiveCursor{PublishedAt: cursor.PublishedAt, ContentID: cursor.ID}).Valid() {
		return cursor, storage.ErrInvalid
	}
	return cursor, nil
}

func (a *ContentAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Robots-Tag", "noindex")
	if !matchesAuthority(r.Host, a.origin.Host) || (r.URL.Host != "" && !matchesAuthority(r.URL.Host, a.origin.Host)) {
		a.problem(w, r, 404)
		return
	}
	path := r.URL.EscapedPath()
	if r.URL.RawPath != "" && r.URL.RawPath != path {
		a.problem(w, r, 400)
		return
	}
	if !strings.HasPrefix(path, ContentAPIPath+"/") {
		a.problem(w, r, 404)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !(r.Method == http.MethodOptions && len(a.allowedOrigins) != 0) {
		allow := "GET, HEAD"
		if len(a.allowedOrigins) != 0 {
			allow += ", OPTIONS"
		}
		w.Header().Set("Allow", allow)
		a.problem(w, r, 405)
		return
	}
	kind := strings.TrimPrefix(path, ContentAPIPath+"/")
	if kind != "discussion" && kind != "forms" && kind != "terms" && kind != "site" && kind != "search" && kind != "navigation" && kind != "locales" && kind != "types" && kind != "content" && kind != "content/resolve" && kind != "content/collections" && kind != "openapi.json" && kind != "documentation/releases" && kind != "documentation/resolve" {
		a.problem(w, r, 404)
		return
	}
	if !a.applyCORS(w, r) {
		return
	}
	if r.URL.ForceQuery || len(r.URL.RawQuery) > maxContentQueryBytes(kind) {
		a.problem(w, r, 400)
		return
	}
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		a.problem(w, r, 400)
		return
	}
	for key, v := range values {
		allowed := kind == "discussion" && (key == "content_id" || key == "limit" || key == "after") || kind == "forms" && key == "key" || kind == "terms" && (key == "locale" || key == "kind" || key == "limit" || key == "after") || (kind == "site" || kind == "navigation") && key == "locale" || kind == "navigation" && (key == "location" || key == "menu") || kind == "content/resolve" && key == "path" || (kind == "types" || kind == "content" || kind == "documentation/releases") && (key == "locale" || key == "limit" || key == "after" || kind == "content" && (key == "type" || key == "software_release" || key == "topic_id" || key == "term_id" || key == "updated_since")) || kind == "documentation/resolve" && (key == "locale" || key == "software_release" || key == "topic_id")
		allowed = allowed || (kind == "content/resolve" || kind == "documentation/resolve") && key == "format"
		allowed = allowed || kind == "search" && (key == "locale" || key == "q" || key == "type" || key == "limit" || key == "after" || key == "mode")
		allowed = allowed || kind == "content" && key == "sort" || (kind == "content" || kind == "search") && strings.HasPrefix(key, "filter.")
		allowed = allowed || kind == "content/collections" && (key == "path" || key == "name" || key == "after" || strings.HasPrefix(key, "filter."))
		if !allowed || len(v) != 1 || v[0] == "" {
			a.problem(w, r, 400)
			return
		}
	}
	if format := values.Get("format"); format != "" && format != "json" && format != "markdown" {
		a.problem(w, r, 400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
	defer cancel()
	epoch, err := a.reader.RuntimeEpoch(ctx)
	if err != nil {
		a.failure(w, r, err)
		return
	}
	if r.Method == http.MethodOptions {
		w.Header().Del("Content-Type")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if kind == "openapi.json" {
		a.write(w, r, contentAPIOpenAPI, "", epoch)
		return
	}
	if module := contentAPIModules[kind]; module != "" && !a.requireModule(ctx, w, r, module) {
		return
	}
	if kind == "discussion" {
		a.servePublicDiscussion(ctx, w, r, values, epoch)
		return
	}
	if kind == "forms" {
		a.serveFormDefinition(ctx, w, r, values, epoch)
		return
	}
	if kind == "content/collections" {
		a.serveCollections(ctx, w, r, values, epoch)
		return
	}
	if kind == "terms" {
		a.servePublicTerms(ctx, w, r, values, epoch)
		return
	}
	if kind == "search" {
		a.servePublicSearch(ctx, w, r, values, epoch)
		return
	}
	if kind == "navigation" {
		a.serveNavigation(ctx, w, r, values)
		return
	}
	if kind == "site" {
		a.serveSite(ctx, w, r, values, epoch)
		return
	}
	if kind == "locales" {
		layout, err := a.reader.PublicContentLocales(ctx, a.site, a.host)
		if err != nil {
			a.failure(w, r, err)
			return
		}
		a.send(w, r, struct {
			Default string   `json:"default_locale"`
			Locales []string `json:"locales"`
		}{layout.Default, layout.Locales}, "", epoch)
		return
	}
	if kind == "documentation/releases" || kind == "documentation/resolve" {
		a.serveDocumentation(ctx, w, r, kind, values, epoch)
		return
	}
	if kind == "content/resolve" {
		target := values.Get("path")
		if !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") || len(target) > maxContentPathBytes || strings.ContainsAny(target, "?#\\") {
			a.problem(w, r, 400)
			return
		}
		policy, _ := a.addressPolicy(ctx)
		lookupTarget := a.resolveRequestTarget(policy, target)
		gate, page, err := a.reader.ReadPublicContent(ctx, a.site, a.host, lookupTarget)
		if err != nil {
			a.failure(w, r, err)
			return
		}
		canonical := a.publicEscapedPath(policy, page.Path)
		if gate.Redirect || canonical != target {
			status := gate.RedirectStatus
			if !storage.ValidArticleRedirectStatus(status) {
				status = http.StatusPermanentRedirect
			}
			w.Header().Set("Location", a.representationURLWithPolicy(policy, page.Path, values.Get("format")))
			w.WriteHeader(status)
			return
		}
		a.sendPublicDetail(ctx, w, r, page, values.Get("format"), epoch)
		return
	}
	limit := 20
	if value := values.Get("limit"); value != "" {
		limit, err = strconv.Atoi(value)
		if err != nil || strconv.Itoa(limit) != value || limit < 1 || limit > a.maxPageSize() {
			a.problem(w, r, 400)
			return
		}
	}
	locale := values.Get("locale")
	canonical, err := storage.CanonicalLocale(locale)
	if err != nil || canonical != locale {
		a.problem(w, r, 400)
		return
	}
	q := storage.PublicContentQuery{SiteID: a.site, HostID: a.host, Locale: locale, Limit: limit + 1}
	q.SoftwareRelease, q.TopicID = values.Get("software_release"), values.Get("topic_id")
	if raw := values.Get("term_id"); raw != "" {
		q.TermID, err = uuid.Parse(raw)
		if err != nil || q.TermID == uuid.Nil || q.TermID.String() != raw {
			a.problem(w, r, http.StatusBadRequest)
			return
		}
	}
	if raw := values.Get("updated_since"); raw != "" {
		if hasPublicFieldQuery(values) {
			a.problem(w, r, 400)
			return
		}
		parsed, pErr := time.Parse(time.RFC3339Nano, raw)
		if pErr != nil || parsed.UTC().Year() < 1000 || parsed.UTC().Year() > 9999 {
			a.problem(w, r, 400)
			return
		}
		q.UpdatedSince = parsed.UTC().Truncate(time.Microsecond)
	}
	if q.SoftwareRelease != "" || q.TopicID != "" {
		if hasPublicFieldQuery(values) {
			a.problem(w, r, 400)
			return
		}
		if !docbundle.ValidSoftwareRelease(q.SoftwareRelease) || q.TopicID != "" && !docbundle.ValidTopicID(q.TopicID) {
			a.problem(w, r, 400)
			return
		}
		if _, ok := a.reader.(publicDocumentationReader); !ok {
			a.problem(w, r, 404)
			return
		}
	}
	if selector := values.Get("type"); selector != "" {
		var ok bool
		q.Namespace, q.TypeKey, ok = strings.Cut(selector, "/")
		if !ok || strings.Contains(q.TypeKey, "/") {
			a.problem(w, r, 400)
			return
		}
		q.Namespace, err = url.PathUnescape(q.Namespace)
		if err != nil {
			a.problem(w, r, 400)
			return
		}
		q.TypeKey, err = url.PathUnescape(q.TypeKey)
		if err != nil {
			a.problem(w, r, 400)
			return
		}
	}
	if kind == "content" && hasPublicFieldQuery(values) {
		a.servePublicFieldContent(ctx, w, r, values, q, limit, epoch)
		return
	}
	cursorKind := kind
	if q.TermID != uuid.Nil {
		cursorKind = "term-content/" + epoch.String()
	}
	var cursor contentAPICursor
	if after := values.Get("after"); after != "" {
		cursor, err = a.readCursor(after, cursorKind, q)
		if err != nil {
			a.problem(w, r, 400)
			return
		}
	}
	if kind == "types" {
		rows, err := a.reader.ListPublicContentTypes(ctx, q, cursor.ID)
		if err != nil {
			a.failure(w, r, err)
			return
		}
		result := struct {
			Items []contentAPIType `json:"items"`
			Next  string           `json:"next_cursor,omitempty"`
		}{Items: make([]contentAPIType, 0, min(limit, len(rows)))}
		if len(rows) > limit {
			rows = rows[:limit]
			result.Next = a.cursor(kind, q, rows[len(rows)-1].ID, time.Time{})
		}
		for _, row := range rows {
			result.Items = append(result.Items, apiType(row.Namespace, row.Key, row.Label))
		}
		a.send(w, r, result, locale, epoch)
		return
	}
	if cursor.ID != uuid.Nil {
		q.After = &storage.ArchiveCursor{ContentID: cursor.ID, PublishedAt: cursor.PublishedAt}
	}
	rows, err := a.reader.ListPublicContent(ctx, q)
	if err != nil {
		if q.TermID != uuid.Nil {
			a.fenceTermContentError(ctx, w, r, epoch, err, func() error { _, e := a.reader.ListPublicContent(ctx, q); return e })
			return
		}
		a.failure(w, r, err)
		return
	}
	originalRows := rows
	result := struct {
		Items []contentAPIItem `json:"items"`
		Next  string           `json:"next_cursor,omitempty"`
	}{Items: make([]contentAPIItem, 0, min(limit, len(rows)))}
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[len(rows)-1]
		result.Next = a.cursor(cursorKind, q, last.ContentID, last.PublishedAt)
	}
	policy, _ := a.addressPolicy(ctx)
	for _, row := range rows {
		item := a.summary(policy, row.PublishedItem, apiType(row.Type.Namespace, row.Type.Key, row.Type.Label))
		item.Documentation = apiDocumentation(row.Documentation)
		result.Items = append(result.Items, item)
	}
	if q.TermID != uuid.Nil {
		a.sendTermContent(ctx, w, r, result, locale, epoch, func() (bool, error) {
			latest, e := a.reader.ListPublicContent(ctx, q)
			return reflect.DeepEqual(originalRows, latest), e
		})
		return
	}
	a.send(w, r, result, locale, epoch)
}

func (a *ContentAPI) maxPageSize() int {
	if lr, ok := a.reader.(interface{ Limits() storage.LimitsSettings }); ok {
		if n := lr.Limits().MaxPublicAPIPageSize; n > 0 {
			return n
		}
	}
	return 50
}

type contentAPIBuffer struct{ buffer bytes.Buffer }

func (b *contentAPIBuffer) Len() int      { return b.buffer.Len() }
func (b *contentAPIBuffer) Bytes() []byte { return b.buffer.Bytes() }

func (b *contentAPIBuffer) Write(p []byte) (int, error) {
	if len(p) > maxContentAPIBytes-b.Len() {
		return 0, errors.New("public content response exceeds byte limit")
	}
	return b.buffer.Write(p)
}
func (a *ContentAPI) send(w http.ResponseWriter, r *http.Request, data any, locale string, epoch uuid.UUID) {
	var out contentAPIBuffer
	if err := jsonv2.MarshalWrite(&out, data, jsonv2.Deterministic(true)); err != nil {
		a.problem(w, r, 503)
		return
	}
	a.write(w, r, out.Bytes(), locale, epoch)
}

// contentAPIModules names the resources that belong to another built-in module
// besides headless-api.
var contentAPIModules = map[string]string{
	"discussion": builtinmodules.Discussion,
	"forms":      builtinmodules.Forms,
}

// requireModule answers 404 module_disabled while the resource's module is off.
// Handlers ask again before they release bytes or a validator.
func (a *ContentAPI) requireModule(ctx context.Context, w http.ResponseWriter, r *http.Request, id string) bool {
	if a.reader.ModuleOn(ctx, id) {
		return true
	}
	module, _ := builtinmodules.Lookup(id)
	a.writeProblem(w, r, contentAPIProblem{Type: "urn:pressprout:problem:module_disabled", Status: http.StatusNotFound,
		Title: "The " + module.Title + " module is off on this site."})
	return false
}

func (a *ContentAPI) write(w http.ResponseWriter, r *http.Request, body []byte, locale string, epoch uuid.UUID) {
	a.writeScoped(w, r, body, locale, epoch, "")
}
func (a *ContentAPI) writeScoped(w http.ResponseWriter, r *http.Request, body []byte, locale string, epoch uuid.UUID, scope string) {
	digest := sha256.New()
	if scope != "" {
		fmt.Fprintln(digest, scope)
	}
	fmt.Fprintf(digest, "public-content-v1/%s/%s/%s/%s\n", a.origin.String(), a.epoch, epoch, locale)
	digest.Write(body)
	tag := fmt.Sprintf(`"%x"`, digest.Sum(nil))
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", tag)
	if locale != "" {
		w.Header().Set("Content-Language", locale)
	}
	if matchesETag(r.Header.Values("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(200)
	if r.Method == http.MethodGet {
		_, _ = w.Write(body)
	}
}
func (a *ContentAPI) failure(w http.ResponseWriter, r *http.Request, err error) {
	code := 503
	if errors.Is(err, storage.ErrInvalid) {
		code = 400
	} else if errors.Is(err, storage.ErrNotFound) {
		code = 404
	}
	a.problem(w, r, code)
}

type contentAPIProblem struct {
	Type   string `json:"type,omitempty"`
	Status int    `json:"status"`
	Title  string `json:"title"`
}

func (a *ContentAPI) problem(w http.ResponseWriter, r *http.Request, code int) {
	a.writeProblem(w, r, contentAPIProblem{Status: code, Title: http.StatusText(code)})
}

func (a *ContentAPI) writeProblem(w http.ResponseWriter, r *http.Request, problem contentAPIProblem) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/problem+json; charset=utf-8")
	w.Header().Del("ETag")
	w.WriteHeader(problem.Status)
	if r.Method == http.MethodGet {
		_ = json.NewEncoder(w).Encode(problem)
	}
}
