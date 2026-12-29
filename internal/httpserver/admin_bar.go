package httpserver

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

//go:embed admin_bar_assets/bar.js
var adminBarJS []byte

// AdminBarAssetPath serves the Shadow DOM public Admin Bar + Debug Bar script.
const AdminBarAssetPath = "/_pressprout/admin-bar/bar.js"

// AdminBarSlotMarker lets a theme choose exact placement via {{.AdminBar}}.
// When omitted, the middleware injects the bar automatically before </body>.
const AdminBarSlotMarker = "<!-- pressprout-admin-bar -->"

type adminBarSlotKey struct{}

// AdminBarPageSlot carries matched public page identity back to the outer
// AdminBar middleware without repeating the route SQL lookup.
type AdminBarPageSlot struct {
	ContentID uuid.UUID
	TypeKey   string
	TypeLabel string
	Title     string
	Locale    string
	Revision  int64
	Path      string
	PageKind  string // "article" | "archive" | "search" | "not_found" | "discussion"
}

// NoteAdminBarPage records matched page metadata on an authenticated request.
func NoteAdminBarPage(ctx context.Context, info AdminBarPageSlot) {
	slot, _ := ctx.Value(adminBarSlotKey{}).(*AdminBarPageSlot)
	if slot != nil {
		*slot = info
	}
}

// AdminBarConfig configures the authenticated public Admin Bar and in-page Debug Bar.
type AdminBarConfig struct {
	SiteID      uuid.UUID
	HostID      uuid.UUID
	Store       *storage.Store
	Identity    *access.Service
	AdminOrigin *url.URL
	Traces      *diagnostics.Store
	Logs        *diagnostics.LogStore
	Environment string
}

type adminBarPayload struct {
	Username     string                `json:"username"`
	Role         string                `json:"role"`
	Locale       string                `json:"locale,omitempty"`
	Environment  string                `json:"environment,omitempty"`
	AdminOrigin  string                `json:"admin_origin"`
	ShowBar      bool                  `json:"show_bar"`
	Collapsed    bool                  `json:"collapsed"`
	DebugEnabled bool                  `json:"debug_enabled"`
	Page         adminBarPagePayload   `json:"page"`
	Capabilities adminBarCapsPayload   `json:"capabilities"`
	Debug        *adminBarDebugSummary `json:"debug,omitempty"`
}

type adminBarPagePayload struct {
	Path           string `json:"path"`
	Status         int    `json:"status"`
	Kind           string `json:"kind,omitempty"`
	ContentID      string `json:"content_id,omitempty"`
	TypeKey        string `json:"type_key,omitempty"`
	TypeLabel      string `json:"type_label,omitempty"`
	Title          string `json:"title,omitempty"`
	Locale         string `json:"locale,omitempty"`
	Revision       int64  `json:"revision,omitempty"`
	LatestRevision int64  `json:"latest_revision,omitempty"`
	HasNewerDraft  bool   `json:"has_newer_draft,omitempty"`
}

type adminBarTypeItem struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

type adminBarCapsPayload struct {
	EditCurrent bool               `json:"edit_current"`
	CreateTypes []adminBarTypeItem `json:"create_types,omitempty"`
	Design      bool               `json:"design"`
	Menus       bool               `json:"menus"`
	Media       bool               `json:"media"`
	Redirects   bool               `json:"redirects"`
	CachePurge  bool               `json:"cache_purge"`
	DebugBar    bool               `json:"debug_bar"`
	Users       bool               `json:"users"`
	Settings    bool               `json:"settings"`
	Analytics   bool               `json:"analytics"`
	Forms       bool               `json:"forms"`
	Downloads   bool               `json:"downloads"`
	Discussion  bool               `json:"discussion"`
	Diagnostics bool               `json:"diagnostics"`
}

type adminBarDebugSummary struct {
	TraceID       string  `json:"trace_id"`
	DurationMS    float64 `json:"duration_ms"`
	SQLCalls      int     `json:"sql_calls"`
	RepeatedSQL   int     `json:"repeated_sql"`
	Cache         string  `json:"cache"`
	Outcome       string  `json:"outcome"`
	Template      string  `json:"template,omitempty"`
	Warnings      int     `json:"warnings"`
	Errors        int     `json:"errors"`
	TotalWarnings int64   `json:"total_warnings"`
	TotalErrors   int64   `json:"total_errors"`
}

// AdminBarMiddleware wraps public HTML serving to inject the capability-aware
// Admin Bar and per-user Debug Bar for signed-in staff while keeping anonymous
// responses untouched and fully cacheable.
func AdminBarMiddleware(cfg AdminBarConfig, next http.Handler) http.Handler {
	if cfg.Store == nil || cfg.Identity == nil || cfg.AdminOrigin == nil || next == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == AdminBarAssetPath && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			w.Header().Set("Cache-Control", "private, no-store")
			w.Header().Set("CDN-Cache-Control", "no-store")
			w.Header().Set("Pragma", "no-cache")
			w.Header().Set("Expires", "0")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			if r.Method == http.MethodGet {
				_, _ = w.Write(adminBarJS)
			}
			return
		}
		if r.Method != http.MethodGet {
			next.ServeHTTP(w, r)
			return
		}
		// Fast path: anonymous requests carry no session cookie. Zero extra work.
		token := sessionCookieToken(r)
		if token == "" {
			next.ServeHTTP(w, r)
			return
		}
		principal, err := cfg.Identity.Authenticate(r.Context(), cfg.SiteID, token)
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		canBar := principal.CanViewAdminBar()
		canDebug := principal.CanUseDebugBar()
		if !canBar && !canDebug {
			next.ServeHTTP(w, r)
			return
		}
		prefsStatus, prefErr := cfg.Store.ToolbarPreferencesOf(r.Context(), cfg.SiteID, principal.UserID)
		prefs := prefsStatus.Preferences
		if prefErr != nil {
			prefs = storage.ToolbarPreferences{}
		}
		showBar := canBar && prefs.AdminBarVisible()
		debugOn := canDebug && prefs.DebugBarEnabled
		if !showBar && !debugOn {
			next.ServeHTTP(w, r)
			return
		}

		ctx := r.Context()
		slot := &AdminBarPageSlot{}
		ctx = context.WithValue(ctx, adminBarSlotKey{}, slot)

		var capture *diagnostics.Capture
		started := time.Now()
		if debugOn && cfg.Traces != nil {
			ctx = diagnostics.Debug(ctx)
			ctx, capture = cfg.Traces.Begin(ctx, cfg.SiteID, r.Method, r.URL.EscapedPath())
			capture.SetRoutePath(r.URL.Path)
		}

		buf := &htmlCaptureWriter{
			dst:    w,
			header: make(http.Header),
		}
		next.ServeHTTP(buf, r.WithContext(ctx))

		status := buf.status
		if status == 0 {
			status = http.StatusOK
		}
		var finishedTrace diagnostics.Trace
		if capture != nil {
			capture.SetStatus(status)
			cfg.Traces.Finish(capture)
			if t, ok := cfg.Traces.Get(cfg.SiteID, capture.TraceID()); ok {
				finishedTrace = t
			}
		}

		// Non-HTML responses (binary downloads, SSE streams, JSON, assets) were
		// streamed straight to the underlying ResponseWriter without buffering.
		if buf.streamed {
			return
		}

		contentType := buf.header.Get("Content-Type")
		isHTML := strings.HasPrefix(strings.ToLower(contentType), "text/html")

		copyHeaders(w.Header(), buf.header)
		if debugOn && finishedTrace.ID != uuid.Nil {
			w.Header().Set("X-Pressprout-Trace-ID", finishedTrace.ID.String())
			totalMS := float64(finishedTrace.DurationUS) / 1000.0
			if totalMS <= 0 {
				totalMS = float64(time.Since(started).Microseconds()) / 1000.0
			}
			renderMS := float64(finishedTrace.RenderUS) / 1000.0
			w.Header().Set("Server-Timing", fmt.Sprintf("render;dur=%.2f, total;dur=%.2f", renderMS, totalMS))
		}
		// A page whose policy forbids every script (the OAuth pages) could not run the bar: it
		// would only add an empty element and its data to a page that is not the site.
		if !isHTML || !adminBarCanRun(buf.header.Get("Content-Security-Policy")) {
			w.WriteHeader(status)
			_, _ = w.Write(buf.body.Bytes())
			return
		}

		// Never allow any proxy or browser cache to retain authenticated bar HTML.
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("CDN-Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")
		w.Header().Del("Content-Length")
		w.Header().Del("ETag")

		payload := buildAdminBarPayload(r.Context(), cfg, principal, showBar, prefs.Collapsed, debugOn, slot, status, r.URL.Path, finishedTrace)
		snippet := renderAdminBarSnippet(payload)
		htmlBytes := injectAdminBarHTML(buf.body.Bytes(), snippet)

		w.WriteHeader(status)
		_, _ = w.Write(htmlBytes)
	})
}

func sessionCookieToken(r *http.Request) string {
	for _, name := range []string{"__Host-pressprout", "pressprout_dev"} {
		if c, err := r.Cookie(name); err == nil && c.Value != "" {
			return c.Value
		}
	}
	return ""
}

func buildAdminBarPayload(ctx context.Context, cfg AdminBarConfig, p access.Principal, showBar, collapsed, debugOn bool, slot *AdminBarPageSlot, status int, reqPath string, trace diagnostics.Trace) adminBarPayload {
	mods := builtinmodules.FromContext(ctx)

	page := adminBarPagePayload{
		Path:      reqPath,
		Status:    status,
		Kind:      slot.PageKind,
		TypeKey:   slot.TypeKey,
		TypeLabel: slot.TypeLabel,
		Title:     slot.Title,
		Locale:    slot.Locale,
		Revision:  slot.Revision,
	}
	var pageStatus storage.ContentStatus
	var hasPageStatus bool
	if slot.ContentID != uuid.Nil {
		if slot.Path != "" {
			page.Path = slot.Path
		}
		page.ContentID = slot.ContentID.String()
		if st, err := cfg.Store.ContentStatus(ctx, cfg.SiteID, slot.ContentID); err == nil {
			pageStatus = st
			hasPageStatus = true
			page.LatestRevision = st.DraftRevision
			if slot.Revision > 0 && st.DraftRevision > slot.Revision {
				page.HasNewerDraft = true
			}
		}
	}
	if page.Kind == "" && status == http.StatusNotFound {
		page.Kind = "not_found"
	}

	var createTypes []adminBarTypeItem
	if p.Access.Anywhere(access.Content) {
		if types, err := cfg.Store.EditorialTypes(ctx, storage.EditorialScope{SiteID: cfg.SiteID, Reach: p.Access.Reach(access.Content)}, uuid.Nil, 50); err == nil {
			for _, ct := range types {
				label := ct.Label
				if label == "" {
					label = ct.Key
				}
				createTypes = append(createTypes, adminBarTypeItem{Key: ct.Key, Label: label})
			}
		}
	}

	var editCurrent bool
	if hasPageStatus {
		pageTarget := storage.TargetOf(pageStatus)
		editCurrent = p.Access.Item(access.Content, pageTarget) || p.Access.Item(access.SEO, pageTarget) || p.Access.Item(access.Publish, pageTarget)
	}
	caps := adminBarCapsPayload{
		EditCurrent: editCurrent,
		CreateTypes: createTypes,
		Design:      p.Access.Site(access.Themes),
		Menus:       p.Access.AnyPlace(access.Menus),
		Media:       p.Access.AnyPlace(access.Media),
		Redirects:   p.Access.Anywhere(access.SEO) || p.Access.Site(access.Settings),
		CachePurge:  p.Access.Site(access.Settings),
		DebugBar:    p.CanUseDebugBar(),
		Users:       p.Access.Site(access.Users),
		Settings:    p.Access.Site(access.Settings),
		Analytics:   mods.On(builtinmodules.Analytics) && p.Access.Place(access.Analytics, storage.WholeSite),
		Forms:       mods.On(builtinmodules.Forms) && p.Access.Anywhere(access.Forms),
		Downloads:   mods.On(builtinmodules.Downloads) && p.Access.AnyPlace(access.Downloads),
		Discussion:  mods.On(builtinmodules.Discussion) && p.Access.Anywhere(access.Discussion),
		Diagnostics: p.CanUseDebugBar(),
	}

	out := adminBarPayload{
		Username:     p.Username,
		Role:         string(p.Role),
		Locale:       p.Locale,
		Environment:  cfg.Environment,
		AdminOrigin:  strings.TrimRight(cfg.AdminOrigin.String(), "/"),
		ShowBar:      showBar,
		Collapsed:    collapsed,
		DebugEnabled: debugOn,
		Page:         page,
		Capabilities: caps,
	}
	if debugOn {
		var lc diagnostics.LogCounts
		if cfg.Logs != nil {
			lc = cfg.Logs.Counts()
		}
		out.Debug = &adminBarDebugSummary{
			TraceID:       trace.ID.String(),
			DurationMS:    float64(trace.DurationUS) / 1000.0,
			SQLCalls:      trace.SQLCalls,
			RepeatedSQL:   len(trace.RepeatedSQL),
			Cache:         trace.Cache,
			Outcome:       trace.Outcome,
			Template:      trace.Template,
			Warnings:      trace.Warnings,
			Errors:        trace.Errors,
			TotalWarnings: lc.Warnings,
			TotalErrors:   lc.Errors,
		}
	}
	return out
}

func renderAdminBarSnippet(payload adminBarPayload) []byte {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil
	}
	// Escape '</' so JSON embedded in <script type="application/json"> can never close the tag.
	safe := bytes.ReplaceAll(raw, []byte("</"), []byte("<\\/"))
	var b bytes.Buffer
	b.WriteString(`<script type="application/json" id="pressprout-admin-bar-ctx">`)
	b.Write(safe)
	b.WriteString(`</script><pressprout-admin-bar></pressprout-admin-bar><script defer src="`)
	b.WriteString(AdminBarAssetPath)
	b.WriteString(`"></script>`)
	return b.Bytes()
}

func injectAdminBarHTML(doc, snippet []byte) []byte {
	if len(snippet) == 0 {
		return doc
	}
	if idx := bytes.Index(doc, []byte(AdminBarSlotMarker)); idx >= 0 {
		out := make([]byte, 0, len(doc)+len(snippet))
		out = append(out, doc[:idx]...)
		out = append(out, snippet...)
		out = append(out, doc[idx+len(AdminBarSlotMarker):]...)
		return out
	}
	lower := bytes.ToLower(doc)
	if idx := bytes.LastIndex(lower, []byte("</body>")); idx >= 0 {
		out := make([]byte, 0, len(doc)+len(snippet))
		out = append(out, doc[:idx]...)
		out = append(out, snippet...)
		out = append(out, doc[idx:]...)
		return out
	}
	out := make([]byte, 0, len(doc)+len(snippet))
	out = append(out, doc...)
	out = append(out, snippet...)
	return out
}

func copyHeaders(dst, src http.Header) {
	for k, vals := range src {
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}

type htmlCaptureWriter struct {
	dst      http.ResponseWriter
	header   http.Header
	body     bytes.Buffer
	status   int
	decided  bool
	streamed bool
}

func (w *htmlCaptureWriter) Header() http.Header {
	if w.streamed {
		return w.dst.Header()
	}
	return w.header
}

func (w *htmlCaptureWriter) decide(code int, sample []byte) {
	if w.decided {
		return
	}
	w.decided = true
	if code == 0 {
		code = http.StatusOK
	}
	w.status = code
	ct := w.header.Get("Content-Type")
	if ct == "" && len(sample) > 0 {
		ct = http.DetectContentType(sample)
	}
	isHTML := strings.HasPrefix(strings.ToLower(strings.TrimSpace(ct)), "text/html")
	if !isHTML {
		w.streamed = true
		copyHeaders(w.dst.Header(), w.header)
		w.dst.WriteHeader(code)
	}
}

func (w *htmlCaptureWriter) WriteHeader(code int) {
	if w.decided {
		return
	}
	w.decide(code, nil)
}

func (w *htmlCaptureWriter) Write(p []byte) (int, error) {
	if !w.decided {
		w.decide(http.StatusOK, p)
	}
	if w.streamed {
		return w.dst.Write(p)
	}
	return w.body.Write(p)
}

// Flush forwards streaming flushes (such as SSE dev live reload) to the
// underlying ResponseWriter without buffering non-HTML streams.
func (w *htmlCaptureWriter) Flush() {
	if !w.decided {
		w.decide(http.StatusOK, nil)
	}
	if w.streamed {
		if f, ok := w.dst.(http.Flusher); ok {
			f.Flush()
		}
	}
}

// Unwrap exposes the underlying ResponseWriter when streaming non-HTML responses.
func (w *htmlCaptureWriter) Unwrap() http.ResponseWriter {
	if w.streamed {
		return w.dst
	}
	return nil
}

// adminBarCanRun reports whether a response's Content-Security-Policy lets the bar's script
// run: a policy whose script sources (script-src, else default-src) are 'none' does not.
func adminBarCanRun(policy string) bool {
	sources := map[string]string{}
	for directive := range strings.SplitSeq(policy, ";") {
		name, value, _ := strings.Cut(strings.TrimSpace(directive), " ")
		name = strings.ToLower(name)
		if _, seen := sources[name]; name != "" && !seen {
			sources[name] = strings.TrimSpace(value)
		}
	}
	script, ok := sources["script-src"]
	if !ok {
		script, ok = sources["default-src"]
	}
	return !ok || !strings.EqualFold(script, "'none'")
}
