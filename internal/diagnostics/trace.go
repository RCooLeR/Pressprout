// Package diagnostics retains bounded, site-scoped public request traces.
package diagnostics

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"sync"
	"time"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/google/uuid"
)

const maxOperations = 16
const maxSQLGroups = 16

type Operation struct {
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	DurationUS  int64  `json:"duration_us"`
}

// RepeatedSQL sums all executions of one parameterized statement by one
// instrumented caller, including executions after the timeline fills.
type RepeatedSQL struct {
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	Calls       int    `json:"calls"`
	DurationUS  int64  `json:"duration_us"`
}

// TemplateLookup describes a render's theme selection using logical names
// from the compiled release. Cache hits retain only the original winner.
type TemplateLookup struct {
	Candidates   []string `json:"candidates"`
	Packages     []string `json:"packages,omitempty"`
	Dependencies []string `json:"dependencies,omitempty"`
	Locale       string   `json:"locale,omitempty"`
	Catalogs     []string `json:"catalogs,omitempty"`
}

func (lookup *TemplateLookup) clone() *TemplateLookup {
	if lookup == nil {
		return nil
	}
	return &TemplateLookup{
		Candidates: slices.Clone(lookup.Candidates), Packages: slices.Clone(lookup.Packages),
		Dependencies: slices.Clone(lookup.Dependencies), Locale: lookup.Locale, Catalogs: slices.Clone(lookup.Catalogs),
	}
}

type Trace struct {
	ID                         uuid.UUID          `json:"id"`
	SiteID                     uuid.UUID          `json:"site_id"`
	StartedAt                  time.Time          `json:"started_at"`
	DurationUS                 int64              `json:"duration_us"`
	Method                     string             `json:"method"`
	RouteFingerprint           string             `json:"route_fingerprint"`
	RoutePath                  string             `json:"route_path,omitempty"`
	StatusCode                 int                `json:"status_code,omitempty"`
	Outcome                    string             `json:"outcome"`
	Cache                      string             `json:"cache"`
	Warnings                   int                `json:"warnings,omitempty"`
	Errors                     int                `json:"errors,omitempty"`
	Revision                   int64              `json:"revision,omitempty"`
	PublicationGeneration      int64              `json:"publication_generation,omitempty"`
	PublicationEventID         uuid.UUID          `json:"publication_event_id,omitzero"`
	ModuleProjectionGeneration int64              `json:"module_projection_generation,omitempty"`
	AlternateGeneration        int64              `json:"alternate_generation,omitempty"`
	ThemeGeneration            int64              `json:"theme_generation,omitempty"`
	NavigationKey              string             `json:"navigation_key,omitempty"`
	NavigationGeneration       *int64             `json:"navigation_generation,omitempty"`
	Template                   string             `json:"template,omitempty"`
	TemplateSource             string             `json:"template_source,omitempty"`
	TemplateLookup             *TemplateLookup    `json:"template_lookup,omitempty"`
	RenderUS                   int64              `json:"render_us,omitempty"`
	Operations                 []Operation        `json:"operations,omitempty"`
	SQLCalls                   int                `json:"sql_calls"`
	RepeatedSQL                []RepeatedSQL      `json:"repeated_sql,omitempty"`
	UngroupedSQLCalls          int                `json:"ungrouped_sql_calls,omitempty"`
	OmittedBlocks              int                `json:"omitted_module_blocks,omitempty"`
	BlockRenderCalls           int                `json:"block_render_calls"`
	UngroupedBlockRenderCalls  int                `json:"ungrouped_block_render_calls,omitempty"`
	BlockRenders               []BlockRender      `json:"block_renders,omitempty"`
	AssistantOperation         AssistantOperation `json:"assistant_operation,omitempty"`
	OutboundHTTP               []OutboundHTTP     `json:"outbound_http,omitempty"`
	ModuleHook                 ModuleHook         `json:"module_hook,omitzero"`
}

// NoteLog records a warning or error emitted during this request and returns
// the trace ID so the log store can link back to this trace.
func (c *Capture) NoteLog(level string) uuid.UUID {
	if c == nil {
		return uuid.Nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	id := c.trace.ID
	if !c.finished {
		if level == "error" {
			c.trace.Errors++
		} else {
			c.trace.Warnings++
		}
	}
	return id
}

// SetRoutePath stores the human-readable route path for operator-authorized
// debug traces (never populated for anonymous sampled traffic). Bearer path
// segments (such as preview links) are redacted before storing.
func (c *Capture) SetRoutePath(path string) {
	if c == nil || path == "" {
		return
	}
	path = SanitizeRoutePath(path)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.finished {
		if len(path) > 512 {
			path = path[:512]
		}
		c.trace.RoutePath = path
	}
}

// SetStatus records the final HTTP status code for the traced request.
func (c *Capture) SetStatus(code int) {
	if c == nil || code <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.finished {
		c.trace.StatusCode = code
	}
}

// TraceID returns the trace's identifier if active.
func (c *Capture) TraceID() uuid.UUID {
	if c == nil {
		return uuid.Nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.trace.ID
}

// Publication connects this HTTP sample to an immutable, committed outbox
// event. Only the transition's identifiers are retained by the sampler.
func (c *Capture) Publication(eventID uuid.UUID, outcome string, revision, generation int64) uuid.UUID {
	if c == nil || eventID == uuid.Nil {
		return uuid.Nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.finished {
		return uuid.Nil
	}
	c.trace.PublicationEventID, c.trace.Outcome = eventID, outcome
	c.trace.Revision, c.trace.PublicationGeneration = revision, generation
	return c.trace.ID
}

// OmittedModuleBlocks records a count without retaining block payloads,
// unpublished target IDs, source markup or module error strings.
func (c *Capture) OmittedModuleBlocks(count int) {
	if c == nil || count == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.finished {
		c.trace.OmittedBlocks = count
	}
}

type traceKey struct{}
type debugKey struct{}

// Debug marks an authorized internal diagnostic request as cache-ineligible.
func Debug(ctx context.Context) context.Context {
	return context.WithValue(ctx, debugKey{}, true)
}

func IsDebug(ctx context.Context) bool { return ctx.Value(debugKey{}) == true }

type articleProbeKey struct{}

// ArticleProbe receives the result of one synchronous internal public request.
type ArticleProbe struct {
	ContentID uuid.UUID
	Trace     Trace
}

func ProbeArticle(ctx context.Context, id uuid.UUID) (context.Context, *ArticleProbe) {
	probe := &ArticleProbe{ContentID: id}
	return context.WithValue(Debug(ctx), articleProbeKey{}, probe), probe
}

func ArticleProbeFrom(ctx context.Context) *ArticleProbe {
	probe, _ := ctx.Value(articleProbeKey{}).(*ArticleProbe)
	return probe
}

// Capture belongs to one request. A coalesced render may finish after its
// initiating request disconnects, so the finished trace is immutable.
type Capture struct {
	mu          sync.Mutex
	trace       Trace
	started     time.Time
	finished    bool
	sqlGroups   []sqlGroup
	blockGroups []blockRenderGroup
}

type sqlGroup struct {
	name     string
	hash     [12]byte
	calls    int
	duration time.Duration
}

// Begin creates a private trace for the request. The path is retained only as
// a fingerprint. Request headers, query strings and argument values stay out.
func (s *Store) Begin(ctx context.Context, siteID uuid.UUID, method, path string) (context.Context, *Capture) {
	if s == nil || siteID == uuid.Nil {
		return ctx, nil
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return ctx, nil
	}
	started := time.Now()
	c := &Capture{started: started, trace: Trace{
		ID: id, SiteID: siteID, StartedAt: started.UTC(), Method: method, RouteFingerprint: fingerprint(path),
	}}
	return context.WithValue(ctx, traceKey{}, c), c
}

func fingerprint(stable string) string {
	hash := fingerprintHash(stable)
	return hex.EncodeToString(hash[:])
}

func fingerprintHash(stable string) [12]byte {
	sum := sha256.Sum256([]byte(stable))
	return [12]byte(sum[:12])
}

// FromContext returns the private capture for a sampled request.
func FromContext(ctx context.Context) *Capture {
	c, _ := ctx.Value(traceKey{}).(*Capture)
	return c
}

// SQL records a fixed operation name identifying the caller and fingerprints
// the parameterized statement. Names must be application-defined constants.
// Pass SQL with placeholders, with all argument values supplied to the driver.
func SQL(ctx context.Context, name, staticSQL string, started time.Time) {
	c := FromContext(ctx)
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.finished {
		return
	}
	duration := time.Since(started)
	hash := fingerprintHash(staticSQL)
	c.trace.SQLCalls++
	if len(c.trace.Operations) < maxOperations {
		c.trace.Operations = append(c.trace.Operations, Operation{name, hex.EncodeToString(hash[:]), duration.Microseconds()})
	}

	for i := range c.sqlGroups {
		group := &c.sqlGroups[i]
		if group.name == name && group.hash == hash {
			group.calls++
			group.duration += duration
			return
		}
	}
	if len(c.sqlGroups) == maxSQLGroups {
		c.trace.UngroupedSQLCalls++
		return
	}
	c.sqlGroups = append(c.sqlGroups, sqlGroup{name: name, hash: hash, calls: 1, duration: duration})
}

func (c *Capture) Decision(outcome, cache string, revision, publication, alternates, theme, moduleProjection int64) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.finished {
		c.trace.Outcome, c.trace.Cache = outcome, cache
		c.trace.Revision, c.trace.PublicationGeneration = revision, publication
		c.trace.AlternateGeneration, c.trace.ThemeGeneration = alternates, theme
		c.trace.ModuleProjectionGeneration = moduleProjection
	}
}

// Navigation records the template's declaration and the render snapshot's
// generation. Zero represents a declared menu without a saved version.
func (c *Capture) Navigation(key string, generation int64) {
	if c == nil || !content.ValidNavigationKey(key) || generation < 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.finished {
		c.trace.NavigationKey, c.trace.NavigationGeneration = key, &generation
	}
}

func (c *Capture) Render(template, source string, elapsed time.Duration, lookup *TemplateLookup) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.finished {
		c.trace.Template, c.trace.TemplateSource = template, source
		c.trace.TemplateLookup = lookup.clone()
		c.trace.RenderUS = elapsed.Microseconds()
	}
}

func (s *Store) Finish(c *Capture) {
	s.finish(c)
}

// FinishArticle retains the trace and delivers an independent copy directly to
// the caller, even if another request immediately displaces it from the ring.
func (s *Store) FinishArticle(c *Capture, probe *ArticleProbe) {
	probe.Trace = clone(s.finish(c))
}

func (s *Store) finish(c *Capture) Trace {
	if s == nil || c == nil {
		return Trace{}
	}
	c.mu.Lock()
	if c.finished {
		c.mu.Unlock()
		return Trace{}
	}
	c.finished = true
	c.trace.DurationUS = time.Since(c.started).Microseconds()
	for _, group := range c.sqlGroups {
		if group.calls >= 2 {
			c.trace.RepeatedSQL = append(c.trace.RepeatedSQL, RepeatedSQL{
				Name: group.name, Fingerprint: hex.EncodeToString(group.hash[:]),
				Calls: group.calls, DurationUS: group.duration.Microseconds(),
			})
		}
	}
	c.sqlGroups = nil
	for _, group := range c.blockGroups {
		record := group.BlockRender
		record.DurationUS = group.duration.Microseconds()
		record.MaxDurationUS = group.maxDuration.Microseconds()
		c.trace.BlockRenders = append(c.trace.BlockRenders, record)
	}
	c.blockGroups = nil
	trace := c.trace
	c.mu.Unlock()
	s.add(trace)
	return trace
}
