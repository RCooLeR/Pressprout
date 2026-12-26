package remotemcp

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func redirectPathAllowedForLocale(layout storage.LanguageLayout, path, locale string, hostRoot bool) bool {
	if locale == "" {
		return true
	}
	_, err := storage.NormalizeWordPressRouteForHost(layout, locale, path, hostRoot)
	return err == nil
}

// registerRedirectAnd404Tools exposes the 404 monitor report and full
// exact-article + wildcard-prefix redirect management.
func (s *Server) registerRedirectAnd404Tools(server toolRegistrar, c caller, grant callerGrant, modules builtinmodules.Set) {
	if s.HostID == uuid.Nil {
		return
	}
	readonly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	writePublic := &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: new(true)}

	s.registerNotFoundReport(server, c, grant, modules)
	s.registerRedirectTools(server, c, grant, readonly, writePublic)
}

func (s *Server) registerNotFoundReport(server toolRegistrar, c caller, grant callerGrant, modules builtinmodules.Set) {
	if s.HostID == uuid.Nil {
		return
	}
	readonly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	if grant.Access.AnyPlace(storage.CapSEO) && modules.On(builtinmodules.Analytics) {
		server.AddTool(&mcp.Tool{
			Name:        "list_not_found_report",
			Description: "Read a garden's top 404 Not Found hits along with whether the 404 monitor is enabled. Use this to triage broken links and create redirects.",
			InputSchema: objectSchema(map[string]any{
				"garden": map[string]any{"type": "string", "description": "Optional garden key or UUID (defaults to the main garden)."},
				"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
			}),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeListTool[struct {
				Garden string `json:"garden"`
				Limit  int    `json:"limit"`
			}](req.Params.Arguments, 512)
			if !ok {
				return toolFailure("Invalid list filters."), nil
			}
			if in.Limit == 0 {
				in.Limit = 100
			}
			if in.Limit < 1 || in.Limit > 200 {
				return toolFailure("limit must be between 1 and 200."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !s.Store.ModuleOn(ctx, builtinmodules.Analytics) {
				return toolFailure("The 404 report requires an SEO grant covering this garden and the analytics module."), nil
			}
			hostID, msg := s.resolvePlaceGarden(ctx, live.Access, storage.CapSEO, uuid.Nil, in.Garden, "The 404 report requires an SEO grant covering this garden and the analytics module.")
			if msg != "" {
				return toolFailure(msg), nil
			}
			setting, err := s.Store.GetAnalyticsSetting(ctx, s.Site)
			if err != nil {
				return toolFailure("Could not load analytics settings."), nil
			}
			items, err := s.Store.NotFoundReport(ctx, s.Site, hostID, in.Limit)
			if err != nil {
				return toolFailure("Could not load 404 report."), nil
			}
			if items == nil {
				items = []storage.NotFoundHit{}
			}
			return jsonResult(map[string]any{"enabled": setting.NotFoundMonitor, "items": items})
		})
	}
}

func (s *Server) registerRedirectTools(server toolRegistrar, c caller, grant callerGrant, readonly, writePublic *mcp.ToolAnnotations) {
	if grant.Access.Anywhere(storage.CapSEO) {
		server.AddTool(&mcp.Tool{
			Name:        "list_article_redirects",
			Description: "List exact redirect paths pointing to a specific article, along with its version for optimistic updates.",
			InputSchema: objectSchema(map[string]any{
				"content_id": map[string]any{"type": "string", "format": "uuid"},
				"after":      map[string]any{"type": "string"},
				"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
			}, "content_id"),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				ContentID uuid.UUID `json:"content_id"`
				After     string    `json:"after"`
				Limit     int       `json:"limit"`
			}](req.Params.Arguments, 2048)
			if !ok || in.ContentID == uuid.Nil {
				return toolFailure("Provide content_id."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Anywhere(storage.CapSEO) {
				return toolFailure("Listing article redirects requires the SEO capability."), nil
			}
			status, err := s.Store.ContentStatus(ctx, s.Site, in.ContentID)
			if err != nil || !live.Access.Item(storage.CapSEO, storage.TargetOf(status)) {
				return toolFailure("Article not found or unavailable."), nil
			}
			limit := in.Limit
			if limit == 0 {
				limit = 50
			}
			if limit < 1 || limit > 100 {
				return toolFailure("limit must be between 1 and 100."), nil
			}
			hostID := status.GardenID
			if hostID == uuid.Nil {
				hostID = s.HostID
			}
			hostRoot, err := s.Store.HostIsRoot(ctx, s.Site, hostID)
			if err != nil {
				return toolFailure("Could not load article redirects."), nil
			}
			locale := ""
			if !live.Access.Place(storage.CapSEO, s.gardenPlace(status.GardenID)) {
				locale = status.Locale
			}
			after := ""
			if in.After != "" {
				after, err = storage.NormalizeArticleRedirectPathForHost(in.After, hostRoot)
				if err != nil {
					return toolFailure("Invalid redirect cursor."), nil
				}
				if locale != "" {
					layout, err := s.Store.LanguageLayout(ctx, s.Site, hostID)
					if err != nil || !redirectPathAllowedForLocale(layout, after, locale, hostRoot) {
						return toolFailure("This connection can manage redirects in the article's locale only."), nil
					}
				}
			}
			page, err := s.Store.ArticleRedirects(ctx, s.Site, hostID, status.ContentID, locale, after, limit)
			if err != nil {
				return toolFailure("Could not load article redirects."), nil
			}
			return jsonResult(map[string]any{"page": page, "etag": strongDraftTag(page.Version)})
		})

		if grant.CanMutatePublic() {
			server.AddTool(&mcp.Tool{
				Name:        "set_article_redirect",
				Description: "Create or update an exact HTTP redirect (301, 302, 307, or 308) from a local path to a published article. Requires SEO OAuth grant and the article's current expected_version.",
				InputSchema: objectSchema(map[string]any{
					"content_id":       map[string]any{"type": "string", "format": "uuid"},
					"path":             map[string]any{"type": "string", "description": "Local source path starting with /."},
					"status":           map[string]any{"type": "integer", "enum": []int{301, 302, 307, 308}},
					"expected_version": map[string]any{"type": "integer", "minimum": 1},
				}, "content_id", "path", "status", "expected_version"),
				Annotations: writePublic,
			}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				in, ok := decodeTool[struct {
					ContentID       uuid.UUID `json:"content_id"`
					Path            string    `json:"path"`
					Status          int       `json:"status"`
					ExpectedVersion int64     `json:"expected_version"`
				}](req.Params.Arguments, 2048)
				if !ok || in.ContentID == uuid.Nil || in.ExpectedVersion < 1 {
					return toolFailure("Provide content_id, path, status (301/302/307/308), and expected_version >= 1."), nil
				}
				if !storage.ValidArticleRedirectStatus(in.Status) {
					return toolFailure("Choose status 301, 302, 307, or 308."), nil
				}
				live, err := s.readCallerGrant(ctx, c)
				if err != nil || !live.Access.Anywhere(storage.CapSEO) || !live.CanMutatePublic() {
					return toolFailure("Managing redirects requires an SEO OAuth grant."), nil
				}
				status, err := s.Store.ContentStatus(ctx, s.Site, in.ContentID)
				if err != nil || !live.Access.Item(storage.CapSEO, storage.TargetOf(status)) {
					return toolFailure("Article not found or unavailable."), nil
				}
				hostID := status.GardenID
				if hostID == uuid.Nil {
					hostID = s.HostID
				}
				hostRoot, err := s.Store.HostIsRoot(ctx, s.Site, hostID)
				if err != nil {
					return toolFailure("Could not save redirect."), nil
				}
				normPath, err := storage.NormalizeArticleRedirectPathForHost(in.Path, hostRoot)
				if err != nil {
					if errors.Is(err, storage.ErrReservedPath) {
						return toolFailure(storage.ReservedPathMessage), nil
					}
					return toolFailure("Enter a usable local route path."), nil
				}
				if !live.Access.Place(storage.CapSEO, s.gardenPlace(status.GardenID)) {
					layout, err := s.Store.LanguageLayout(ctx, s.Site, hostID)
					if err != nil || !redirectPathAllowedForLocale(layout, normPath, status.Locale, hostRoot) {
						return toolFailure("This connection can manage redirect paths in the article's locale only."), nil
					}
				}
				version, err := s.Store.SetArticleRedirect(ctx, storage.PublicationChange{
					SiteID: s.Site, ContentID: status.ContentID, ActorID: live.ActorID, ExpectedVersion: in.ExpectedVersion,
				}, hostID, normPath, in.Status)
				switch {
				case errors.Is(err, storage.ErrConflict):
					return toolFailure("The article version or redirect conflicted. Reload list_article_redirects before retrying."), nil
				case err != nil:
					return toolFailure("Could not save redirect (the article must be published and the path must not conflict)."), nil
				}
				return jsonResult(map[string]any{"content_id": status.ContentID, "path": normPath, "status": in.Status, "version": version, "etag": strongDraftTag(version)})
			})

			server.AddTool(&mcp.Tool{
				Name:        "delete_article_redirect",
				Description: "Delete an exact redirect path from an article. Requires SEO OAuth grant and the article's current expected_version.",
				InputSchema: objectSchema(map[string]any{
					"content_id":       map[string]any{"type": "string", "format": "uuid"},
					"path":             map[string]any{"type": "string"},
					"expected_version": map[string]any{"type": "integer", "minimum": 1},
				}, "content_id", "path", "expected_version"),
				Annotations: writePublic,
			}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				in, ok := decodeTool[struct {
					ContentID       uuid.UUID `json:"content_id"`
					Path            string    `json:"path"`
					ExpectedVersion int64     `json:"expected_version"`
				}](req.Params.Arguments, 2048)
				if !ok || in.ContentID == uuid.Nil || in.ExpectedVersion < 1 {
					return toolFailure("Provide content_id, path, and expected_version >= 1."), nil
				}
				normPath, err := storage.NormalizeWordPressRedirectTarget(in.Path)
				if err != nil {
					return toolFailure("Enter a usable local route path."), nil
				}
				live, err := s.readCallerGrant(ctx, c)
				if err != nil || !live.Access.Anywhere(storage.CapSEO) || !live.CanMutatePublic() {
					return toolFailure("Managing redirects requires an SEO OAuth grant."), nil
				}
				status, err := s.Store.ContentStatus(ctx, s.Site, in.ContentID)
				if err != nil || !live.Access.Item(storage.CapSEO, storage.TargetOf(status)) {
					return toolFailure("Article not found or unavailable."), nil
				}
				hostID := status.GardenID
				if hostID == uuid.Nil {
					hostID = s.HostID
				}
				if !live.Access.Place(storage.CapSEO, s.gardenPlace(status.GardenID)) {
					hostRoot, err := s.Store.HostIsRoot(ctx, s.Site, hostID)
					if err != nil {
						return toolFailure("Could not delete redirect."), nil
					}
					layout, err := s.Store.LanguageLayout(ctx, s.Site, hostID)
					if err != nil || !redirectPathAllowedForLocale(layout, normPath, status.Locale, hostRoot) {
						return toolFailure("This connection can manage redirect paths in the article's locale only."), nil
					}
				}
				version, err := s.Store.SetArticleRedirect(ctx, storage.PublicationChange{
					SiteID: s.Site, ContentID: status.ContentID, ActorID: live.ActorID, ExpectedVersion: in.ExpectedVersion,
				}, hostID, normPath, 0)
				if err != nil {
					return toolFailure("Could not delete redirect (reload list_article_redirects if its version changed)."), nil
				}
				return jsonResult(map[string]any{"content_id": status.ContentID, "deleted_path": normPath, "version": version, "etag": strongDraftTag(version)})
			})
		}
	}

	if grant.Access.AnyPlace(storage.CapSEO) && grant.CanMutatePublic() {
		server.AddTool(&mcp.Tool{
			Name:        "set_prefix_redirect",
			Description: "Create (expected_version=0) or update a wildcard prefix redirect rule (e.g. /en/old/* -> /en/new/*) on a garden. Requires an SEO OAuth grant covering that garden.",
			InputSchema: objectSchema(map[string]any{
				"garden":           map[string]any{"type": "string", "description": "Optional garden key or UUID (defaults to the main garden)."},
				"source":           map[string]any{"type": "string", "description": "Source prefix ending in /*."},
				"target":           map[string]any{"type": "string", "description": "Target prefix ending in /* in the same locale."},
				"status":           map[string]any{"type": "integer", "enum": []int{301, 302, 307, 308}},
				"expected_version": map[string]any{"type": "integer", "minimum": 0, "description": "0 for a new rule, or the rule's current version."},
			}, "source", "target", "status", "expected_version"),
			Annotations: writePublic,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				Garden          string `json:"garden"`
				Source          string `json:"source"`
				Target          string `json:"target"`
				Status          int    `json:"status"`
				ExpectedVersion int64  `json:"expected_version"`
			}](req.Params.Arguments, 2048)
			if !ok || in.ExpectedVersion < 0 {
				return toolFailure("Provide source, target, status, and nonnegative expected_version."), nil
			}
			if !storage.ValidArticleRedirectStatus(in.Status) {
				return toolFailure("Choose status 301, 302, 307, or 308."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.CanMutatePublic() {
				return toolFailure("Prefix redirects require an SEO OAuth grant covering this garden."), nil
			}
			hostID, msg := s.resolvePlaceGarden(ctx, live.Access, storage.CapSEO, uuid.Nil, in.Garden, "Prefix redirects require an SEO OAuth grant covering this garden.")
			if msg != "" {
				return toolFailure(msg), nil
			}
			rule, err := s.Store.SetPatternRedirect(ctx, s.Site, hostID, in.ExpectedVersion, storage.PatternRedirect{
				Source: in.Source, Target: in.Target, Status: in.Status,
			})
			switch {
			case errors.Is(err, storage.ErrConflict):
				return toolFailure("This prefix redirect changed or already exists. Reload listPrefixRedirects first."), nil
			case errors.Is(err, storage.ErrInvalid):
				return toolFailure("Use two different prefixes in the same language, each ending in /*, such as /en/old/* and /en/new/*."), nil
			case err != nil:
				return toolFailure("Could not save prefix redirect."), nil
			}
			return jsonResult(rule)
		})

		server.AddTool(&mcp.Tool{
			Name:        "remove_prefix_redirect",
			Description: "Delete a wildcard prefix redirect rule by source prefix and current expected_version. Requires an SEO OAuth grant covering that garden.",
			InputSchema: objectSchema(map[string]any{
				"garden":           map[string]any{"type": "string", "description": "Optional garden key or UUID (defaults to the main garden)."},
				"source":           map[string]any{"type": "string"},
				"expected_version": map[string]any{"type": "integer", "minimum": 1},
			}, "source", "expected_version"),
			Annotations: writePublic,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				Garden          string `json:"garden"`
				Source          string `json:"source"`
				ExpectedVersion int64  `json:"expected_version"`
			}](req.Params.Arguments, 1024)
			if !ok || in.Source == "" || in.ExpectedVersion < 1 {
				return toolFailure("Provide source and expected_version >= 1."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.CanMutatePublic() {
				return toolFailure("Prefix redirects require an SEO OAuth grant covering this garden."), nil
			}
			hostID, msg := s.resolvePlaceGarden(ctx, live.Access, storage.CapSEO, uuid.Nil, in.Garden, "Prefix redirects require an SEO OAuth grant covering this garden.")
			if msg != "" {
				return toolFailure(msg), nil
			}
			if err := s.Store.RemovePatternRedirect(ctx, s.Site, hostID, in.Source, in.ExpectedVersion); err != nil {
				return toolFailure("Could not remove prefix redirect (verify source and expected_version)."), nil
			}
			return jsonResult(map[string]any{"deleted": true, "source": in.Source})
		})
	}
}
