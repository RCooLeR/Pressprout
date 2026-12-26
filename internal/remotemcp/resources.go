package remotemcp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func inventoryAfter(raw []byte) (string, bool) {
	if len(raw) == 0 {
		return "", true
	}
	args, ok := decodeTool[struct {
		After string `json:"after"`
	}](raw, 2048)
	return args.After, ok
}

const typePagePrefix = "pressprout://types/page/"

func typeResourcePage(items []storage.TypeSummary) ([]storage.TypeSummary, string) {
	if len(items) <= storage.InventoryPageSize {
		return items, ""
	}
	page := items[:storage.InventoryPageSize]
	return page, typePagePrefix + page[len(page)-1].TypeID.String()
}

func jsonResource(uri string, payload any) (*mcp.ReadResourceResult, error) {
	body, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, err
	}
	return &mcp.ReadResourceResult{
		Contents: []*mcp.ResourceContents{{
			URI:      uri,
			MIMEType: "application/json",
			Text:     string(body),
		}},
	}, nil
}

// registerResources registers read-only, capability-fenced MCP Resources and
// Resource Templates so AI clients can attach live CMS context directly.
func (s *Server) registerResources(server *mcp.Server, c caller, grant callerGrant, modules builtinmodules.Set) {
	// 1. pressprout://site/overview — available to any authenticated MCP caller.
	server.AddResource(&mcp.Resource{
		URI:         "pressprout://site/overview",
		Name:        "Site overview",
		Description: "Site languages, active theme selection, enabled built-in modules, and content type summary.",
		MIMEType:    "application/json",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		live, err := s.readCallerGrant(ctx, c)
		if err != nil {
			return nil, mcp.ResourceNotFoundError(req.Params.URI)
		}
		overview := map[string]any{
			"site_id":         s.Site,
			"account":         live.Account,
			"locale_limit":    live.Locale,
			"enabled_modules": s.Store.Modules(ctx).IDs(),
		}
		if s.HostID != uuid.Nil {
			if layout, err := s.Store.LanguageLayout(ctx, s.Site, s.HostID); err == nil {
				overview["default_locale"] = layout.Default
				overview["locales"] = layout.Locales
			}
		}
		if theme, err := s.Store.ThemeStatus(ctx, s.Site); err == nil {
			overview["theme"] = theme
		}
		if live.Access.Anywhere(storage.CapReadDraft) || live.Access.Site(storage.CapSettings) {
			if types, err := s.Store.EditorialTypes(ctx, live.EditorialScope(s.Site, storage.CapReadDraft, storage.CapSettings), uuid.Nil, storage.InventoryPageSize+1); err == nil {
				items, next := typeResourcePage(types)
				overview["content_types"] = items
				if next != "" {
					overview["content_types_next"] = next
				}
			}
		}
		return jsonResource(req.Params.URI, overview)
	})

	if grant.Access.Anywhere(storage.CapReadDraft) || grant.Access.Site(storage.CapSettings) {
		// 2. pressprout://types — content type list.
		readTypes := func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || (!live.Access.Anywhere(storage.CapReadDraft) && !live.Access.Site(storage.CapSettings)) {
				return nil, mcp.ResourceNotFoundError(req.Params.URI)
			}
			var after uuid.UUID
			if req.Params.URI != "pressprout://types" {
				after, err = uuid.Parse(strings.TrimPrefix(req.Params.URI, typePagePrefix))
				if err != nil || after == uuid.Nil || req.Params.URI != typePagePrefix+after.String() {
					return nil, mcp.ResourceNotFoundError(req.Params.URI)
				}
			}
			types, err := s.Store.EditorialTypes(ctx, live.EditorialScope(s.Site, storage.CapReadDraft, storage.CapSettings), after, storage.InventoryPageSize+1)
			if err != nil {
				return nil, err
			}
			items, next := typeResourcePage(types)
			return jsonResource(req.Params.URI, storage.HistoryPage[storage.TypeSummary]{Items: items, Next: next})
		}
		server.AddResource(&mcp.Resource{
			URI: "pressprout://types", Name: "Content types", MIMEType: "application/json",
			Description: "Configured content types. Read the next resource URI to continue when present.",
		}, readTypes)
		server.AddResourceTemplate(&mcp.ResourceTemplate{
			URITemplate: typePagePrefix + "{after}", Name: "More content types", MIMEType: "application/json",
			Description: "The next page of configured content types.",
		}, readTypes)

		// 3. pressprout://types/{id}/schema — schema for one content type.
		server.AddResourceTemplate(&mcp.ResourceTemplate{
			URITemplate: "pressprout://types/{id}/schema",
			Name:        "Content type schema",
			Description: "Complete schema definition and field definitions for one content type UUID.",
			MIMEType:    "application/json",
		}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || (!live.Access.Anywhere(storage.CapReadDraft) && !live.Access.Site(storage.CapSettings)) {
				return nil, mcp.ResourceNotFoundError(req.Params.URI)
			}
			raw := strings.TrimPrefix(req.Params.URI, "pressprout://types/")
			raw = strings.TrimSuffix(raw, "/schema")
			typeID, err := uuid.Parse(raw)
			if err != nil || typeID == uuid.Nil {
				return nil, mcp.ResourceNotFoundError(req.Params.URI)
			}
			status, err := s.Store.TypeSchemaStatus(ctx, s.Site, typeID)
			if err != nil {
				return nil, mcp.ResourceNotFoundError(req.Params.URI)
			}
			return jsonResource(req.Params.URI, status)
		})
	}

	if grant.Access.Anywhere(storage.CapContent) || grant.Access.Site(storage.CapSettings) {
		// 4. pressprout://writing-guides/{locale}
		server.AddResourceTemplate(&mcp.ResourceTemplate{
			URITemplate: "pressprout://writing-guides/{locale}",
			Name:        "Editorial writing guide",
			Description: "Site editorial style guide (voice, tone, formatting rules) for a BCP 47 locale.",
			MIMEType:    "application/json",
		}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			rawLocale := strings.TrimPrefix(req.Params.URI, "pressprout://writing-guides/")
			locale, err := storage.CanonicalLocale(rawLocale)
			if err != nil || locale == "und" {
				return nil, mcp.ResourceNotFoundError(req.Params.URI)
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || (!live.Access.Site(storage.CapSettings) && !live.Access.CoversLocale(storage.CapContent, locale)) {
				return nil, mcp.ResourceNotFoundError(req.Params.URI)
			}
			guide, err := s.Store.EditorialWritingGuide(ctx, s.Site, locale)
			if err != nil {
				return nil, err
			}
			return jsonResource(req.Params.URI, map[string]any{
				"locale":       guide.Locale,
				"instructions": guide.Instructions,
				"version":      guide.Version,
				"etag":         strongDraftTag(guide.Version),
			})
		})
	}

	if grant.Access.Anywhere(storage.CapReadDraft) {
		// 5. pressprout://page-tree
		server.AddResource(&mcp.Resource{
			URI:         "pressprout://page-tree",
			Name:        "Page tree",
			Description: "Page tree and site sections. Pass tree.outside_next to get_page_tree as outside_after for more unplaced groups.",
			MIMEType:    "application/json",
		}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Anywhere(storage.CapReadDraft) {
				return nil, mcp.ResourceNotFoundError(req.Params.URI)
			}
			tree, err := s.Store.PageTreeForScope(ctx, live.EditorialScope(s.Site, storage.CapReadDraft), uuid.Nil, uuid.Nil)
			if err != nil {
				return nil, err
			}
			if !s.Store.SiteSectionsEnabled(ctx) {
				tree.Sections = []storage.SiteSection{}
			}
			return jsonResource(req.Params.URI, map[string]any{"tree": tree, "etag": strongDraftTag(tree.Version)})
		})

		// 6. pressprout://articles/{id}
		server.AddResourceTemplate(&mcp.ResourceTemplate{
			URITemplate: "pressprout://articles/{id}",
			Name:        "Article draft",
			Description: "Saved draft body, custom fields, and strong ETag for one article UUID.",
			MIMEType:    "application/json",
		}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			raw := strings.TrimPrefix(req.Params.URI, "pressprout://articles/")
			contentID, err := uuid.Parse(raw)
			if err != nil || contentID == uuid.Nil {
				return nil, mcp.ResourceNotFoundError(req.Params.URI)
			}
			authority, err := s.editorial(ctx, c, storage.PersonalKeyArticle)
			if err != nil {
				return nil, mcp.ResourceNotFoundError(req.Params.URI)
			}
			service := editorialservice.Service{Store: s.Store, Layouts: s.Layouts}
			current, err := service.Read(ctx, authority, contentID)
			if err != nil {
				return nil, mcp.ResourceNotFoundError(req.Params.URI)
			}
			body, err := service.EncodeAndFence(ctx, current)
			if err != nil {
				return nil, mcp.ResourceNotFoundError(req.Params.URI)
			}
			return &mcp.ReadResourceResult{
				Contents: []*mcp.ResourceContents{{
					URI:      req.Params.URI,
					MIMEType: "application/json",
					Text:     `{"etag":` + `"` + strings.ReplaceAll(strongDraftTag(current.Status.Version), `"`, `\"`) + `","article":` + string(body) + `}`,
				}},
			}, nil
		})
	}

	if grant.Access.Site(storage.CapSettings) {
		if s.Logs != nil {
			// 7. pressprout://diagnostics/logs
			server.AddResource(&mcp.Resource{
				URI:         "pressprout://diagnostics/logs",
				Name:        "Diagnostic warning & error log",
				Description: "Recent server warnings and errors captured in the diagnostic ring buffer.",
				MIMEType:    "application/json",
			}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
				live, err := s.readCallerGrant(ctx, c)
				if err != nil || !live.Access.Site(storage.CapSettings) {
					return nil, mcp.ResourceNotFoundError(req.Params.URI)
				}
				return jsonResource(req.Params.URI, map[string]any{
					"counts": s.Logs.Counts(),
					"items":  s.Logs.List(diagnostics.LogFilter{Limit: 100}),
				})
			})
		}

		// 8. pressprout://queue/overview
		server.AddResource(&mcp.Resource{
			URI:         "pressprout://queue/overview",
			Name:        "Background job queue overview",
			Description: "Durable job queue counts, active workers, paused queues, and scheduled tasks.",
			MIMEType:    "application/json",
		}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Site(storage.CapSettings) {
				return nil, mcp.ResourceNotFoundError(req.Params.URI)
			}
			overview, err := s.Store.QueueOverview(ctx, s.Site)
			if err != nil {
				return nil, err
			}
			return jsonResource(req.Params.URI, overview)
		})
	}
	_ = modules
}
