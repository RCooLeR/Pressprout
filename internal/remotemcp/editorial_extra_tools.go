package remotemcp

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/quality"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func decodeCalendarCursor(after string) (*storage.EditorialCalendarCursor, bool) {
	if after == "" {
		return nil, true
	}
	if len(after) != base64.RawURLEncoding.EncodedLen(24) {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(after)
	if err != nil || len(raw) != 24 {
		return nil, false
	}
	return &storage.EditorialCalendarCursor{
		DueAt:      time.UnixMicro(int64(binary.BigEndian.Uint64(raw[:8]))).UTC(),
		ScheduleID: uuid.UUID(raw[8:]),
	}, true
}

func encodeCalendarCursor(item storage.EditorialCalendarItem) string {
	var raw [24]byte
	binary.BigEndian.PutUint64(raw[:8], uint64(item.DueAt.UnixMicro()))
	copy(raw[8:], item.ScheduleID[:])
	return base64.RawURLEncoding.EncodeToString(raw[:])
}

// registerEditorialExtraTools exposes per-locale writing guides, content
// quality checks & policies, editorial calendar, content counts, recent edits,
// and article reference usage.
func (s *Server) registerEditorialExtraTools(server toolRegistrar, c caller, grant callerGrant, modules builtinmodules.Set) {
	readonly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	write := &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: new(false)}

	if grant.Access.Anywhere(storage.CapContent) || grant.Access.Site(storage.CapSettings) {
		server.AddTool(&mcp.Tool{
			Name:        "get_writing_guide",
			Description: "Read the site's editorial writing guide (voice, tone, terminology, formatting rules) for a BCP 47 locale. Use this before drafting or translating content.",
			InputSchema: objectSchema(map[string]any{
				"locale": map[string]any{"type": "string", "description": "BCP 47 language tag (e.g. en, uk, de)."},
			}, "locale"),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				Locale string `json:"locale"`
			}](req.Params.Arguments, 1024)
			if !ok {
				return toolFailure("Provide a BCP 47 locale."), nil
			}
			locale, err := storage.CanonicalLocale(in.Locale)
			if err != nil || locale == "und" {
				return toolFailure("Use a valid BCP 47 language tag."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || (!live.Access.Site(storage.CapSettings) && !live.Access.CoversLocale(storage.CapContent, locale)) {
				return toolFailure("Reading this writing guide requires content access for that locale or a site-wide settings grant."), nil
			}
			guide, err := s.Store.EditorialWritingGuide(ctx, s.Site, locale)
			if err != nil {
				return toolFailure("Could not read the writing guide."), nil
			}
			return jsonResult(map[string]any{
				"locale":       guide.Locale,
				"instructions": guide.Instructions,
				"version":      guide.Version,
				"etag":         strongDraftTag(guide.Version),
			})
		})
	}

	if grant.Access.Site(storage.CapSettings) && grant.CanMutatePublic() {
		server.AddTool(&mcp.Tool{
			Name:        "set_writing_guide",
			Description: "Save or update the site's editorial writing guide for a locale using its current strong ETag/version from get_writing_guide. Requires a site-wide settings OAuth grant.",
			InputSchema: objectSchema(map[string]any{
				"locale":       map[string]any{"type": "string", "description": "BCP 47 language tag."},
				"instructions": map[string]any{"type": "string", "maxLength": 4096},
				"if_match":     map[string]any{"type": "string", "description": "Current version or strong ETag from get_writing_guide (\"0\" for a new guide)."},
			}, "locale", "instructions", "if_match"),
			Annotations: write,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				Locale       string  `json:"locale"`
				Instructions *string `json:"instructions"`
				IfMatch      string  `json:"if_match"`
			}](req.Params.Arguments, 32<<10)
			if !ok || in.Instructions == nil {
				return toolFailure("Provide locale, instructions, and if_match."), nil
			}
			locale, err := storage.CanonicalLocale(in.Locale)
			if err != nil || locale == "und" {
				return toolFailure("Use a valid BCP 47 language tag."), nil
			}
			expected, ok := parseVersionTag(in.IfMatch, 0)
			if !ok {
				return toolFailure("Supply a valid nonnegative if_match version."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Site(storage.CapSettings) || !live.CanMutatePublic() {
				return toolFailure("Updating writing guides requires a site-wide settings OAuth grant."), nil
			}
			guide, err := s.Store.SetEditorialWritingGuide(ctx, s.Site, live.ActorID, locale, *in.Instructions, expected)
			switch {
			case errors.Is(err, storage.ErrConflict):
				return toolFailure("The writing guide changed. Read it again with get_writing_guide before saving."), nil
			case errors.Is(err, storage.ErrForbidden):
				return toolFailure("Updating writing guides requires a site-wide operator grant."), nil
			case errors.Is(err, storage.ErrInvalid):
				return toolFailure("The writing guide instructions are invalid or too long."), nil
			case err != nil:
				return toolFailure("Could not save the writing guide."), nil
			}
			return jsonResult(map[string]any{
				"locale":       guide.Locale,
				"instructions": guide.Instructions,
				"version":      guide.Version,
				"etag":         strongDraftTag(guide.Version),
			})
		})
	}

	if modules.On(builtinmodules.Quality) && grant.Access.Anywhere(storage.CapReadDraft) {
		server.AddTool(&mcp.Tool{
			Name:        "list_quality_queue",
			Description: "List content quality findings across readable articles (broken links, accessibility, staleness, etc.).",
			InputSchema: objectSchema(map[string]any{
				"locale":         map[string]any{"type": "string"},
				"state":          map[string]any{"type": "string", "description": "Optional state filter (e.g. open, resolved)."},
				"rule":           map[string]any{"type": "string", "description": "Optional quality rule filter."},
				"assigned_to_me": map[string]any{"type": "boolean"},
				"limit":          map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				"after":          map[string]any{"type": "string", "format": "uuid"},
			}),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeListTool[struct {
				Locale       string    `json:"locale"`
				State        string    `json:"state"`
				Rule         string    `json:"rule"`
				AssignedToMe bool      `json:"assigned_to_me"`
				Limit        int       `json:"limit"`
				After        uuid.UUID `json:"after"`
			}](req.Params.Arguments, 2048)
			if !ok {
				return toolFailure("Invalid tool arguments."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Anywhere(storage.CapReadDraft) || !s.Store.ModuleOn(ctx, builtinmodules.Quality) {
				return toolFailure("Content quality queue is unavailable."), nil
			}
			limit := in.Limit
			if limit == 0 {
				limit = 50
			}
			if limit < 1 || limit > 100 {
				return toolFailure("limit must be between 1 and 100."), nil
			}
			items, err := s.Store.ContentQualityFindings(ctx, storage.QualityQuery{
				SiteID: s.Site, ActorID: live.ActorID, After: in.After, Limit: limit + 1,
				CredentialLocale: live.Locale,
				Access:           &live.Access,
				Locale:           in.Locale, State: in.State, Rule: in.Rule, AssignedToMe: in.AssignedToMe,
			})
			if err != nil {
				return toolFailure("Could not load quality findings."), nil
			}
			var next string
			if len(items) > limit {
				items = items[:limit]
				next = items[limit-1].ID.String()
			}
			return jsonResult(map[string]any{"items": items, "next": next})
		})

		server.AddTool(&mcp.Tool{
			Name:        "list_article_quality_findings",
			Description: "List content quality findings and recheck status for a single article.",
			InputSchema: objectSchema(map[string]any{
				"content_id": map[string]any{"type": "string", "format": "uuid"},
				"state":      map[string]any{"type": "string"},
				"rule":       map[string]any{"type": "string"},
				"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				"after":      map[string]any{"type": "string", "format": "uuid"},
			}, "content_id"),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				ContentID uuid.UUID `json:"content_id"`
				State     string    `json:"state"`
				Rule      string    `json:"rule"`
				Limit     int       `json:"limit"`
				After     uuid.UUID `json:"after"`
			}](req.Params.Arguments, 2048)
			if !ok || in.ContentID == uuid.Nil {
				return toolFailure("Provide content_id."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Anywhere(storage.CapReadDraft) || !s.Store.ModuleOn(ctx, builtinmodules.Quality) {
				return toolFailure("Article quality findings are unavailable."), nil
			}
			status, err := s.Store.ContentStatus(ctx, s.Site, in.ContentID)
			if err != nil || !live.Access.Item(storage.CapReadDraft, storage.TargetOf(status)) {
				return toolFailure("Article not found or unavailable."), nil
			}
			limit := in.Limit
			if limit == 0 {
				limit = 50
			}
			if limit < 1 || limit > 100 {
				return toolFailure("limit must be between 1 and 100."), nil
			}
			items, err := s.Store.ContentQualityFindings(ctx, storage.QualityQuery{
				SiteID: s.Site, ActorID: live.ActorID, ContentID: in.ContentID, After: in.After, Limit: limit + 1,
				CredentialLocale: live.Locale,
				State:            in.State, Rule: in.Rule,
			})
			if err != nil {
				return toolFailure("Could not load quality findings."), nil
			}
			recheck, err := s.Store.ContentQualityWorkStatus(ctx, s.Site, live.ActorID, in.ContentID)
			if err != nil {
				return toolFailure("Could not load quality recheck status."), nil
			}
			var next string
			if len(items) > limit {
				items = items[:limit]
				next = items[limit-1].ID.String()
			}
			return jsonResult(map[string]any{"items": items, "next": next, "recheck": recheck})
		})

		server.AddTool(&mcp.Tool{
			Name:        "get_article_quality_policy",
			Description: "Read an article's content quality review policy (review_due_at, source translation revision, and version ETag).",
			InputSchema: objectSchema(map[string]any{
				"content_id": map[string]any{"type": "string", "format": "uuid"},
			}, "content_id"),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				ContentID uuid.UUID `json:"content_id"`
			}](req.Params.Arguments, 1024)
			if !ok || in.ContentID == uuid.Nil {
				return toolFailure("Provide content_id."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Anywhere(storage.CapReadDraft) || !s.Store.ModuleOn(ctx, builtinmodules.Quality) {
				return toolFailure("Quality policy is unavailable."), nil
			}
			status, err := s.Store.ContentStatus(ctx, s.Site, in.ContentID)
			if err != nil || !live.Access.Item(storage.CapReadDraft, status.Target()) {
				return toolFailure("Article not found or unavailable."), nil
			}
			policy, err := s.Store.ArticleQualityPolicy(ctx, s.Site, in.ContentID, live.ActorID)
			if err != nil {
				return toolFailure("Could not read quality policy."), nil
			}
			return jsonResult(map[string]any{"policy": policy, "etag": strongDraftTag(policy.Version)})
		})
	}

	if modules.On(builtinmodules.Quality) && grant.Access.Anywhere(storage.CapContent) {
		server.AddTool(&mcp.Tool{
			Name:        "check_article_quality",
			Description: "Run the content quality analyzer on an article's current draft (checks headings, links, alt text, etc.) and reconcile stored findings.",
			InputSchema: objectSchema(map[string]any{
				"content_id": map[string]any{"type": "string", "format": "uuid"},
			}, "content_id"),
			Annotations: write,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				ContentID uuid.UUID `json:"content_id"`
			}](req.Params.Arguments, 1024)
			if !ok || in.ContentID == uuid.Nil {
				return toolFailure("Provide content_id."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Anywhere(storage.CapContent) || !s.Store.ModuleOn(ctx, builtinmodules.Quality) {
				return toolFailure("Checking article quality requires the content capability."), nil
			}
			status, err := s.Store.ContentStatus(ctx, s.Site, in.ContentID)
			if err != nil || !live.Access.Item(storage.CapContent, storage.TargetOf(status)) {
				return toolFailure("Article not found or unavailable."), nil
			}
			draft, err := s.Store.QualityDraft(ctx, storage.EditorialScope{SiteID: s.Site, Reach: storage.LocaleReach(status.Locale), Locale: status.Locale}, status.ContentID, status.DraftRevision)
			if err != nil {
				return toolFailure("Could not load article draft."), nil
			}
			var publicURL = s.PublicOrigin
			if publicURL != nil {
				copied := *publicURL
				if status.Path != nil {
					if policy, pErr := s.Store.AddressPolicy(ctx, s.Site, status.GardenID); pErr == nil {
						if full, ok := policy.PublicURL(copied, *status.Path); ok {
							copied = full
						} else {
							copied.Path = *status.Path
						}
					} else {
						copied.Path = *status.Path
					}
				}
				publicURL = &copied
			}
			report, err := quality.Analyze(ctx, quality.Document(draft), publicURL, quality.HandlerChecker(s.PublicHandler, s.PublicOrigin))
			if err != nil {
				return toolFailure("Quality analysis failed."), nil
			}
			findings := make([]storage.QualityCandidate, 0, len(report.Findings))
			for _, f := range report.Findings {
				findings = append(findings, storage.QualityCandidate{Rule: f.Rule, Occurrence: f.Occurrence, Path: f.Path})
			}
			result, err := s.Store.ReconcileContentQuality(ctx, storage.QualityCheck{
				SiteID: s.Site, ActorID: live.ActorID, ContentID: status.ContentID, Revision: status.DraftRevision,
				ExpectedVersion: status.Version, CompleteRules: report.CompleteRules, Findings: findings,
				ClearedLinks: report.ClearedLinks, UncheckedOccurrences: report.UncheckedOccurrences,
			})
			if err != nil {
				return toolFailure("Could not record quality check results (the draft may have changed)."), nil
			}
			return jsonResult(map[string]any{"result": result, "unchecked_links": report.UncheckedLinks, "unchecked_sections": report.UncheckedSections})
		})

		server.AddTool(&mcp.Tool{
			Name:        "set_article_quality_policy",
			Description: "Set or update an article's review deadline (review_due_at) and optional translation source revision tracking using its current strong ETag from get_article_quality_policy.",
			InputSchema: objectSchema(map[string]any{
				"content_id":        map[string]any{"type": "string", "format": "uuid"},
				"if_match":          map[string]any{"type": "string", "description": "Current strong ETag or version from get_article_quality_policy."},
				"review_due_at":     map[string]any{"type": "string", "description": "Optional RFC 3339 review deadline; omit to clear."},
				"source_content_id": map[string]any{"type": "string", "format": "uuid"},
				"source_revision":   map[string]any{"type": "integer", "minimum": 0},
			}, "content_id", "if_match"),
			Annotations: write,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				ContentID       uuid.UUID `json:"content_id"`
				IfMatch         string    `json:"if_match"`
				ReviewDueAt     string    `json:"review_due_at"`
				SourceContentID uuid.UUID `json:"source_content_id"`
				SourceRevision  int64     `json:"source_revision"`
			}](req.Params.Arguments, 2048)
			if !ok || in.ContentID == uuid.Nil {
				return toolFailure("Provide content_id and if_match."), nil
			}
			expected, ok := parseVersionTag(in.IfMatch, 0)
			if !ok {
				return toolFailure("Supply a valid if_match version."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Anywhere(storage.CapContent) || !s.Store.ModuleOn(ctx, builtinmodules.Quality) {
				return toolFailure("Updating quality policy requires the content capability."), nil
			}
			status, err := s.Store.ContentStatus(ctx, s.Site, in.ContentID)
			if err != nil || !live.Access.Item(storage.CapContent, storage.TargetOf(status)) {
				return toolFailure("Article not found or unavailable."), nil
			}
			var due *time.Time
			if in.ReviewDueAt != "" {
				parsed, err := time.Parse(time.RFC3339, in.ReviewDueAt)
				if err != nil {
					return toolFailure("review_due_at must be a valid RFC 3339 timestamp."), nil
				}
				utc := parsed.UTC()
				due = &utc
			}
			updated, err := s.Store.SetArticleQualityPolicy(ctx, storage.QualityPolicyChange{
				SiteID: s.Site, ContentID: in.ContentID, ActorID: live.ActorID, ExpectedVersion: expected,
				ReviewDueAt: due, SourceContentID: in.SourceContentID, SourceRevision: in.SourceRevision,
			})
			switch {
			case errors.Is(err, storage.ErrQualityStale):
				return toolFailure("The quality policy changed. Reload it with get_article_quality_policy before saving."), nil
			case errors.Is(err, storage.ErrQualityForbidden):
				return toolFailure("Cannot update this quality policy or source reference."), nil
			case err != nil:
				return toolFailure("Could not save quality policy."), nil
			}
			return jsonResult(map[string]any{"policy": updated, "etag": strongDraftTag(updated.Version)})
		})
	}

	if grant.Access.Anywhere(storage.CapReadDraft) {
		server.AddTool(&mcp.Tool{
			Name:        "list_editorial_calendar",
			Description: "List scheduled publications in the editorial calendar across a date range (at most 62 days).",
			InputSchema: objectSchema(map[string]any{
				"from":     map[string]any{"type": "string", "description": "Start date YYYY-MM-DD."},
				"through":  map[string]any{"type": "string", "description": "End date YYYY-MM-DD (at most 62 days after from)."},
				"timezone": map[string]any{"type": "string", "description": "IANA timezone name (e.g. UTC, Europe/Kyiv). Defaults to UTC."},
				"state":    map[string]any{"type": "string", "enum": []string{"pending", "published", "cancelled", "failed", "all"}},
				"locale":   map[string]any{"type": "string"},
				"mine":     map[string]any{"type": "boolean"},
				"limit":    map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				"after":    map[string]any{"type": "string"},
			}, "from", "through"),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				From     string `json:"from"`
				Through  string `json:"through"`
				Timezone string `json:"timezone"`
				State    string `json:"state"`
				Locale   string `json:"locale"`
				Mine     bool   `json:"mine"`
				Limit    int    `json:"limit"`
				After    string `json:"after"`
			}](req.Params.Arguments, 2048)
			if !ok {
				return toolFailure("Invalid tool arguments."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Anywhere(storage.CapReadDraft) {
				return toolFailure("Reading the editorial calendar requires draft access."), nil
			}
			tz := in.Timezone
			if tz == "" {
				tz = "UTC"
			}
			state := in.State
			if state == "" {
				state = "pending"
			}
			limit := in.Limit
			if limit == 0 {
				limit = 30
			}
			if limit < 1 || limit > 100 {
				return toolFailure("limit must be between 1 and 100."), nil
			}
			after, valid := decodeCalendarCursor(in.After)
			if !valid {
				return toolFailure("Invalid calendar cursor."), nil
			}
			sc := live.EditorialScope(s.Site, storage.CapReadDraft)
			if in.Locale != "" {
				loc, err := storage.CanonicalLocale(in.Locale)
				if err != nil {
					return toolFailure("Invalid locale."), nil
				}
				if !live.Access.CoversLocale(storage.CapReadDraft, loc) {
					return toolFailure("This connection cannot read drafts in that locale."), nil
				}
				sc.Locale = loc
			}
			q := storage.EditorialCalendarQuery{
				Scope: sc, From: in.From, Through: in.Through, Timezone: tz,
				State: state, Limit: limit + 1, After: after,
			}
			if in.Mine {
				q.OwnerID = live.ActorID
			}
			items, err := s.Store.EditorialCalendar(ctx, q)
			if err != nil {
				return toolFailure("Could not load editorial calendar (verify YYYY-MM-DD dates within 62 days and valid IANA timezone)."), nil
			}
			var next string
			if len(items) > limit {
				items = items[:limit]
				next = encodeCalendarCursor(items[limit-1])
			}
			return jsonResult(map[string]any{"items": items, "next": next})
		})

		server.AddTool(&mcp.Tool{
			Name:        "count_articles_by_type",
			Description: "Count articles across every content type by status (drafts, published, scheduled, in review, trash) and missing translations per locale.",
			InputSchema: objectSchema(nil),
			Annotations: readonly,
		}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Anywhere(storage.CapReadDraft) {
				return toolFailure("Reading content counts requires draft access."), nil
			}
			counts, err := s.Store.ContentCounts(ctx, live.EditorialScope(s.Site, storage.CapReadDraft), live.ActorID, live.Access.Anywhere(storage.CapTrash))
			if err != nil {
				return toolFailure("Could not count articles."), nil
			}
			return jsonResult(counts)
		})

		server.AddTool(&mcp.Tool{
			Name:        "list_recent_edits",
			Description: "List the most recently saved article drafts visible to this connection.",
			InputSchema: objectSchema(map[string]any{
				"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": storage.MaxRecentEdits},
			}),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeListTool[struct {
				Limit int `json:"limit"`
			}](req.Params.Arguments, 512)
			if !ok {
				return toolFailure("Invalid list filters."), nil
			}
			if in.Limit == 0 {
				in.Limit = 10
			}
			if in.Limit < 1 || in.Limit > storage.MaxRecentEdits {
				return toolFailure("limit must be between 1 and 20."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Anywhere(storage.CapReadDraft) {
				return toolFailure("Listing recent edits requires draft access."), nil
			}
			items, err := s.Store.RecentEdits(ctx, live.EditorialScope(s.Site, storage.CapReadDraft), in.Limit)
			if err != nil {
				return toolFailure("Could not list recent edits."), nil
			}
			return jsonResult(map[string]any{"items": items})
		})

		server.AddTool(&mcp.Tool{
			Name:        "list_article_reference_usage",
			Description: "Find articles whose draft, scheduled, or published revisions link to or reference the given content_id.",
			InputSchema: objectSchema(map[string]any{
				"content_id": map[string]any{"type": "string", "format": "uuid"},
				"scope":      map[string]any{"type": "string", "enum": []string{"draft", "scheduled", "public"}},
				"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				"after":      map[string]any{"type": "string"},
			}, "content_id"),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				ContentID uuid.UUID `json:"content_id"`
				Scope     string    `json:"scope"`
				Limit     int       `json:"limit"`
				After     string    `json:"after"`
			}](req.Params.Arguments, 2048)
			if !ok || in.ContentID == uuid.Nil {
				return toolFailure("Provide content_id."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Anywhere(storage.CapReadDraft) {
				return toolFailure("Reading article reference usage requires draft access."), nil
			}
			status, err := s.Store.ContentStatus(ctx, s.Site, in.ContentID)
			if err != nil || !live.Access.Item(storage.CapReadDraft, status.Target()) {
				return toolFailure("Article not found or unavailable."), nil
			}
			stage := in.Scope
			if stage == "" {
				stage = "draft"
			}
			if stage != "draft" && stage != "scheduled" && stage != "public" {
				return toolFailure("scope must be draft, scheduled, or public."), nil
			}
			limit := in.Limit
			if limit == 0 {
				limit = 30
			}
			if limit < 1 || limit > 100 {
				return toolFailure("limit must be between 1 and 100."), nil
			}
			after, valid := decodeUsageCursor(in.After)
			if !valid {
				return toolFailure("Invalid cursor."), nil
			}
			items, err := s.Store.ReferenceUsage(ctx, storage.ReferenceUsageQuery{
				Scope: live.EditorialScope(s.Site, storage.CapReadDraft), Kind: "article", Stage: stage, TargetID: status.ContentID, After: after, Limit: limit + 1,
			})
			if err != nil {
				return toolFailure("Could not load article reference usage."), nil
			}
			var next string
			if len(items) > limit {
				items = items[:limit]
				next = encodeUsageCursor(items[limit-1])
			}
			return jsonResult(map[string]any{"items": items, "next": next})
		})
	}
}
