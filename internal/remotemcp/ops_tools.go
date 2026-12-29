package remotemcp

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/jobs"
	"github.com/RCooLeR/Pressprout/internal/mail/templates"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (s *Server) runPurgeCache(ctx context.Context) (*mcp.CallToolResult, error) {
	if s.Store == nil {
		return toolFailure("The site cache service is unavailable."), nil
	}
	generation, cleared, err := httpserver.PurgeSiteCache(ctx, s.Store, s.Site, s.Cache)
	if err != nil {
		return toolFailure("Could not update the site cache generation."), nil
	}
	return jsonResult(map[string]any{"purged": true, "entries_cleared": cleared, "settings_generation": generation})
}

// registerOpsTools exposes Pressprout's operational & debugging platform over
// MCP: warning/error logs, request traces, HTML cache stats & purge, audit log,
// background job queue & schedules, outbound webhooks, mail health/templates,
// and download package reporting.
func (s *Server) registerOpsTools(server toolRegistrar, c caller, grant callerGrant, modules builtinmodules.Set, direct bool) {
	readonly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	write := &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: new(false)}
	writePublic := &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: new(true)}

	if grant.Access.Site(storage.CapSettings) {
		if s.Logs != nil {
			server.AddTool(&mcp.Tool{
				Name:        "list_diagnostic_logs",
				Description: "Read recent server warnings and errors from the in-memory diagnostic log ring (supports level, search query, trace_id, and limit filters).",
				InputSchema: objectSchema(map[string]any{
					"level":    map[string]any{"type": "string", "enum": []string{"WARN", "ERROR"}},
					"query":    map[string]any{"type": "string"},
					"trace_id": map[string]any{"type": "string", "format": "uuid"},
					"limit":    map[string]any{"type": "integer", "minimum": 1, "maximum": 500},
				}),
				Annotations: readonly,
			}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				in, ok := decodeListTool[struct {
					Level   string    `json:"level"`
					Query   string    `json:"query"`
					TraceID uuid.UUID `json:"trace_id"`
					Limit   int       `json:"limit"`
				}](req.Params.Arguments, 2048)
				if !ok {
					return toolFailure("Invalid list filters."), nil
				}
				if in.Limit == 0 {
					in.Limit = 100
				}
				if in.Limit < 1 || in.Limit > 500 {
					return toolFailure("limit must be between 1 and 500."), nil
				}
				live, err := s.readCallerGrant(ctx, c)
				if err != nil || !live.Access.Site(storage.CapSettings) {
					return toolFailure("Reading diagnostic logs requires a site-wide settings grant."), nil
				}
				entries := s.Logs.List(diagnostics.LogFilter{Level: in.Level, Query: in.Query, TraceID: in.TraceID, Limit: in.Limit})
				return jsonResult(map[string]any{"counts": s.Logs.Counts(), "items": entries})
			})
		}

		if s.Traces != nil {
			server.AddTool(&mcp.Tool{
				Name:        "list_diagnostic_traces",
				Description: "List recent captured HTTP and MCP request traces (method, route, status, duration, SQL calls, warnings, errors).",
				InputSchema: objectSchema(map[string]any{
					"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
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
					in.Limit = 50
				}
				if in.Limit < 1 || in.Limit > 200 {
					return toolFailure("limit must be between 1 and 200."), nil
				}
				live, err := s.readCallerGrant(ctx, c)
				if err != nil || !live.Access.Site(storage.CapSettings) {
					return toolFailure("Reading diagnostic traces requires a site-wide settings grant."), nil
				}
				return jsonResult(map[string]any{"items": s.Traces.LatestSummaries(s.Site, in.Limit)})
			})

			server.AddTool(&mcp.Tool{
				Name:        "get_diagnostic_trace",
				Description: "Read the complete detail of one captured request trace (phases, repeated SQL summaries, warnings, errors) by trace_id.",
				InputSchema: objectSchema(map[string]any{
					"trace_id": map[string]any{"type": "string", "format": "uuid"},
				}, "trace_id"),
				Annotations: readonly,
			}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				in, ok := decodeTool[struct {
					TraceID uuid.UUID `json:"trace_id"`
				}](req.Params.Arguments, 1024)
				if !ok || in.TraceID == uuid.Nil {
					return toolFailure("Provide trace_id."), nil
				}
				live, err := s.readCallerGrant(ctx, c)
				if err != nil || !live.Access.Site(storage.CapSettings) {
					return toolFailure("Reading diagnostic traces requires a site-wide settings grant."), nil
				}
				trace, ok := s.Traces.Get(s.Site, in.TraceID)
				if !ok {
					return toolFailure("Trace not found or expired."), nil
				}
				return jsonResult(trace)
			})
		}

		if s.Cache != nil {
			server.AddTool(&mcp.Tool{
				Name:        "get_cache_stats",
				Description: "Read live public HTML response cache statistics (entries, bytes, hits, misses, hit ratio, evictions).",
				InputSchema: objectSchema(nil),
				Annotations: readonly,
			}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				live, err := s.readCallerGrant(ctx, c)
				if err != nil || !live.Access.Site(storage.CapSettings) {
					return toolFailure("Reading cache stats requires a site-wide settings grant."), nil
				}
				return jsonResult(s.Cache.CacheStats())
			})

			if grant.CanMutatePublic() {
				purgeDesc := "Purge all cached public HTML responses immediately. Requires a site-wide settings OAuth grant."
				if !direct {
					purgeDesc = "Ask to purge the site's public HTML cache: creates a pending request in the desk approval inbox for an operator to approve. Returns request_id; poll get_approval_request."
				}
				server.AddTool(&mcp.Tool{
					Name:        "purge_cache",
					Description: purgeDesc,
					InputSchema: objectSchema(nil),
					Annotations: writePublic,
				}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
					live, err := s.readCallerGrant(ctx, c)
					if err != nil || !live.Access.Site(storage.CapSettings) || !live.CanMutatePublic() {
						return toolFailure("Purging cache requires a site-wide settings OAuth grant."), nil
					}
					if !live.Direct {
						return s.requestSiteApproval(ctx, c, "purgeCache", req.Params.Arguments)
					}
					return s.runPurgeCache(ctx)
				})
			}
		}

		// Background Job Queue & Scheduled Tasks
		server.AddTool(&mcp.Tool{
			Name:        "get_queue_overview",
			Description: "Inspect background job queue health: counts by state and queue, active workers, paused queues, and scheduled recurring tasks.",
			InputSchema: objectSchema(nil),
			Annotations: readonly,
		}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Site(storage.CapSettings) {
				return toolFailure("Queue inspection requires a site-wide settings grant."), nil
			}
			overview, err := s.Store.QueueOverview(ctx, s.Site)
			if err != nil {
				return toolFailure("Could not load queue overview."), nil
			}
			return jsonResult(overview)
		})

		server.AddTool(&mcp.Tool{
			Name:        "list_queue_jobs",
			Description: "List background jobs in the durable SQL job queue, optionally filtered by queue, state (ready, leased, completed, failed, exhausted, canceled, held_restore), or job_type.",
			InputSchema: objectSchema(map[string]any{
				"before":   map[string]any{"type": "string", "description": "The next cursor from the preceding page."},
				"queue":    map[string]any{"type": "string"},
				"state":    map[string]any{"type": "string"},
				"job_type": map[string]any{"type": "string"},
				"limit":    map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
			}),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeListTool[struct {
				Before  string `json:"before"`
				Queue   string `json:"queue"`
				State   string `json:"state"`
				JobType string `json:"job_type"`
				Limit   int    `json:"limit"`
			}](req.Params.Arguments, 2048)
			if !ok {
				return toolFailure("Invalid list filters."), nil
			}
			if in.Limit == 0 {
				in.Limit = 50
			}
			if in.Limit < 1 || in.Limit > 200 {
				return toolFailure("limit must be between 1 and 200."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Site(storage.CapSettings) {
				return toolFailure("Queue inspection requires a site-wide settings grant."), nil
			}
			page, err := s.Store.BackgroundJobsPage(ctx, s.Site, storage.BackgroundJobFilter{
				Queue: in.Queue, State: in.State, JobType: in.JobType, Limit: in.Limit,
			}, in.Before)
			if err != nil {
				return toolFailure("Could not list queue jobs."), nil
			}
			return jsonResult(page)
		})

		server.AddTool(&mcp.Tool{
			Name:        "get_queue_job",
			Description: "Read one background job's full detail including payload, attempts, and error message.",
			InputSchema: objectSchema(map[string]any{
				"job_id": map[string]any{"type": "string", "format": "uuid"},
			}, "job_id"),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				JobID uuid.UUID `json:"job_id"`
			}](req.Params.Arguments, 1024)
			if !ok || in.JobID == uuid.Nil {
				return toolFailure("Provide job_id."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Site(storage.CapSettings) {
				return toolFailure("Queue inspection requires a site-wide settings grant."), nil
			}
			detail, err := s.Store.GetBackgroundJobDetail(ctx, s.Site, in.JobID)
			if err != nil {
				return toolFailure("Background job not found."), nil
			}
			return jsonResult(detail)
		})

		if grant.CanMutatePublic() {
			server.AddTool(&mcp.Tool{
				Name:        "retry_queue_job",
				Description: "Re-queue a failed or canceled background job immediately.",
				InputSchema: objectSchema(map[string]any{
					"job_id": map[string]any{"type": "string", "format": "uuid"},
				}, "job_id"),
				Annotations: write,
			}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				in, ok := decodeTool[struct {
					JobID uuid.UUID `json:"job_id"`
				}](req.Params.Arguments, 1024)
				if !ok || in.JobID == uuid.Nil {
					return toolFailure("Provide job_id."), nil
				}
				live, err := s.readCallerGrant(ctx, c)
				if err != nil || !live.Access.Site(storage.CapSettings) || !live.CanMutatePublic() {
					return toolFailure("Retrying jobs requires a site-wide settings OAuth grant."), nil
				}
				if err := s.Store.RetryBackgroundJob(ctx, s.Site, in.JobID); err != nil {
					return toolFailure("Could not retry job (ensure it exists and is failed/canceled)."), nil
				}
				if s.JobPool != nil {
					for _, q := range []string{"critical", "default", "webhooks", "bulk"} {
						s.JobPool.Notify(q)
					}
				}
				return jsonResult(map[string]any{"retried": true, "job_id": in.JobID})
			})

			server.AddTool(&mcp.Tool{
				Name:        "run_scheduled_task_now",
				Description: "Trigger a registered recurring scheduled task immediately by its task_key.",
				InputSchema: objectSchema(map[string]any{
					"task_key": map[string]any{"type": "string"},
				}, "task_key"),
				Annotations: write,
			}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				in, ok := decodeTool[struct {
					TaskKey string `json:"task_key"`
				}](req.Params.Arguments, 1024)
				if !ok || in.TaskKey == "" {
					return toolFailure("Provide task_key."), nil
				}
				live, err := s.readCallerGrant(ctx, c)
				if err != nil || !live.Access.Site(storage.CapSettings) || !live.CanMutatePublic() {
					return toolFailure("Running scheduled tasks requires a site-wide settings OAuth grant."), nil
				}
				job, err := s.Store.TriggerScheduledTaskNow(ctx, s.Site, in.TaskKey)
				if err != nil {
					return toolFailure("Could not trigger scheduled task."), nil
				}
				if s.JobPool != nil && job.JobID != uuid.Nil {
					s.JobPool.Notify(job.Queue)
				}
				return jsonResult(job)
			})
		}

		// Outbound Webhooks
		server.AddTool(&mcp.Tool{
			Name:        "list_webhooks",
			Description: "List webhook subscriptions without signing secrets. Pass next as after until next is absent.",
			InputSchema: objectSchema(map[string]any{"after": map[string]any{"type": "string"}}),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			after, ok := inventoryAfter(req.Params.Arguments)
			if !ok {
				return toolFailure("Invalid webhook page request."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Site(storage.CapSettings) {
				return toolFailure("Webhook management requires a site-wide settings grant."), nil
			}
			page, err := s.Store.ListWebhooks(ctx, s.Site, after)
			if err != nil {
				return toolFailure("Could not list webhooks."), nil
			}
			result := map[string]any{"supported_events": storage.SupportedWebhookEvents, "items": page.Items}
			if page.Next != "" {
				result["next"] = page.Next
			}
			return jsonResult(result)
		})

		server.AddTool(&mcp.Tool{
			Name:        "list_webhook_deliveries",
			Description: "List recent delivery attempts (status codes, latency, errors) for one outbound webhook.",
			InputSchema: objectSchema(map[string]any{
				"webhook_id": map[string]any{"type": "string", "format": "uuid"},
				"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
			}, "webhook_id"),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				WebhookID uuid.UUID `json:"webhook_id"`
				Limit     int       `json:"limit"`
			}](req.Params.Arguments, 1024)
			if !ok || in.WebhookID == uuid.Nil {
				return toolFailure("Provide webhook_id."), nil
			}
			if in.Limit == 0 {
				in.Limit = 50
			}
			if in.Limit < 1 || in.Limit > 100 {
				return toolFailure("limit must be between 1 and 100."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Site(storage.CapSettings) {
				return toolFailure("Webhook management requires a site-wide settings grant."), nil
			}
			items, err := s.Store.ListWebhookDeliveries(ctx, s.Site, in.WebhookID, in.Limit)
			if err != nil {
				return toolFailure("Could not list webhook deliveries."), nil
			}
			return jsonResult(map[string]any{"items": items})
		})

		if grant.CanMutatePublic() {
			server.AddTool(&mcp.Tool{
				Name:        "create_webhook",
				Description: "Create an outbound webhook subscription for supported site events (public HTTPS target URL). Requires a site-wide settings OAuth grant.",
				InputSchema: objectSchema(map[string]any{
					"name":       map[string]any{"type": "string"},
					"target_url": map[string]any{"type": "string", "format": "uri"},
					"events":     map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": storage.SupportedWebhookEvents}},
					"secret":     map[string]any{"type": "string", "description": "Optional HMAC signing secret."},
					"enabled":    map[string]any{"type": "boolean"},
				}, "name", "target_url", "events"),
				Annotations: writePublic,
			}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				in, ok := decodeTool[struct {
					Name      string   `json:"name"`
					TargetURL string   `json:"target_url"`
					Events    []string `json:"events"`
					Secret    string   `json:"secret"`
					Enabled   *bool    `json:"enabled"`
				}](req.Params.Arguments, 16<<10)
				if !ok || in.Name == "" || in.TargetURL == "" || len(in.Events) == 0 {
					return toolFailure("Provide name, target_url, and events."), nil
				}
				live, err := s.readCallerGrant(ctx, c)
				if err != nil || !live.Access.Site(storage.CapSettings) || !live.CanMutatePublic() {
					return toolFailure("Creating webhooks requires a site-wide settings OAuth grant."), nil
				}
				enabled := true
				if in.Enabled != nil {
					enabled = *in.Enabled
				}
				created, err := s.Store.CreateWebhook(ctx, s.Site, storage.OutboundWebhookInput{
					Name: in.Name, TargetURL: in.TargetURL, Events: in.Events, Secret: in.Secret, Enabled: enabled,
				})
				if err != nil {
					return toolFailure("Could not create webhook: " + err.Error()), nil
				}
				return jsonResult(created)
			})

			server.AddTool(&mcp.Tool{
				Name:        "test_webhook",
				Description: "Enqueue a synthetic test delivery ping to an outbound webhook.",
				InputSchema: objectSchema(map[string]any{
					"webhook_id": map[string]any{"type": "string", "format": "uuid"},
				}, "webhook_id"),
				Annotations: writePublic,
			}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				in, ok := decodeTool[struct {
					WebhookID uuid.UUID `json:"webhook_id"`
				}](req.Params.Arguments, 1024)
				if !ok || in.WebhookID == uuid.Nil {
					return toolFailure("Provide webhook_id."), nil
				}
				live, err := s.readCallerGrant(ctx, c)
				if err != nil || !live.Access.Site(storage.CapSettings) || !live.CanMutatePublic() {
					return toolFailure("Testing webhooks requires a site-wide settings OAuth grant."), nil
				}
				if _, _, err := s.Store.ReadWebhookWithSecret(ctx, s.Site, in.WebhookID); err != nil {
					return toolFailure("Webhook not found."), nil
				}
				job, err := jobs.EnqueueWebhookTest(ctx, s.Store, s.JobPool, s.Site, in.WebhookID)
				if err != nil {
					return toolFailure("Could not enqueue webhook test."), nil
				}
				return jsonResult(job)
			})
		}

		s.registerMailTests(server, c, grant)
		server.AddTool(&mcp.Tool{
			Name:        "get_mail_health",
			Description: "Read outbound mail queue health summary (queued, failed, retrying, recent deliveries; no credentials or message bodies).",
			InputSchema: objectSchema(nil),
			Annotations: readonly,
		}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Site(storage.CapSettings) {
				return toolFailure("Reading mail health requires a site-wide settings grant."), nil
			}
			health, err := s.Store.MailHealth(ctx, s.Site)
			if err != nil {
				return toolFailure("Could not read mail health."), nil
			}
			return jsonResult(health)
		})

		server.AddTool(&mcp.Tool{
			Name:        "list_mail_queue",
			Description: "List recent outbound mail delivery metadata (state, action, timestamps; message bodies and credentials are never included).",
			InputSchema: objectSchema(map[string]any{
				"state":  map[string]any{"type": "string", "enum": []string{"queued", "leased", "unknown", "accepted", "failed"}},
				"action": map[string]any{"type": "string", "maxLength": 64},
				"q":      map[string]any{"type": "string", "maxLength": 64, "description": "An exact mail_id or outcome_code."},
				"after":  map[string]any{"type": "string", "format": "uuid"},
				"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
			}),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeListTool[struct {
				State  string    `json:"state"`
				Action string    `json:"action"`
				Query  string    `json:"q"`
				After  uuid.UUID `json:"after"`
				Limit  int       `json:"limit"`
			}](req.Params.Arguments, 2048)
			if !ok {
				return toolFailure("Invalid list filters."), nil
			}
			if in.Limit == 0 {
				in.Limit = 50
			}
			if in.Limit < 1 || in.Limit > 100 {
				return toolFailure("limit must be between 1 and 100."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Site(storage.CapSettings) {
				return toolFailure("Reading mail queue requires a site-wide settings grant."), nil
			}
			page, err := s.Store.ListMailLog(ctx, s.Site, storage.MailLogFilter{
				State: in.State, Action: in.Action, Query: in.Query, After: in.After, Limit: in.Limit,
			})
			if err != nil {
				return toolFailure("Could not list mail queue."), nil
			}
			return jsonResult(page)
		})

		server.AddTool(&mcp.Tool{
			Name:        "list_mail_templates",
			Description: "List notification keys, variables, built-in locales and one page of saved overrides. Pass next as after to continue.",
			InputSchema: objectSchema(map[string]any{"after": map[string]any{"type": "string"}}),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			after, ok := inventoryAfter(req.Params.Arguments)
			if !ok {
				return toolFailure("Invalid mail template page request."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Site(storage.CapSettings) {
				return toolFailure("Listing mail templates requires a site-wide settings grant."), nil
			}
			page, err := s.Store.MailTemplates(ctx, s.Site, after)
			if err != nil {
				return toolFailure("Could not list mail templates."), nil
			}
			var summaries []map[string]any
			for _, n := range templates.Notifications() {
				overrides := []storage.MailTemplate{}
				for _, t := range page.Items {
					if t.Notification == n.Key {
						overrides = append(overrides, t)
					}
				}
				summaries = append(summaries, map[string]any{
					"key":              n.Key,
					"audience":         n.Audience,
					"optional":         n.Optional,
					"variables":        n.Variables,
					"built_in_locales": n.BuiltInLocales(),
					"saved":            overrides,
				})
			}
			result := map[string]any{"notifications": summaries}
			if page.Next != "" {
				result["next"] = page.Next
			}
			return jsonResult(result)
		})

		server.AddTool(&mcp.Tool{
			Name:        "get_mail_template",
			Description: "Read one notification mail template's subject, body, source (site/built-in/fallback), variables, and version for a locale.",
			InputSchema: objectSchema(map[string]any{
				"notification": map[string]any{"type": "string"},
				"locale":       map[string]any{"type": "string"},
			}, "notification", "locale"),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				Notification string `json:"notification"`
				Locale       string `json:"locale"`
			}](req.Params.Arguments, 1024)
			if !ok {
				return toolFailure("Provide notification and locale."), nil
			}
			n, found := templates.Lookup(in.Notification)
			if !found {
				return toolFailure("Unknown mail notification key."), nil
			}
			locale, err := storage.CanonicalLocale(in.Locale)
			if err != nil || locale == "und" {
				return toolFailure("Use a valid BCP 47 locale."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Site(storage.CapSettings) {
				return toolFailure("Reading mail templates requires a site-wide settings grant."), nil
			}
			candidates := templates.Candidates(locale)
			stored, err := s.Store.MailTemplatesFor(ctx, s.Site, n.Key, candidates[1:])
			if err != nil {
				return toolFailure("Could not resolve mail template fallback."), nil
			}
			fallback := n.Resolve(locale, stored)
			view := map[string]any{
				"notification":   n.Key,
				"locale":         locale,
				"variables":      n.Variables,
				"default":        fallback.Text,
				"default_locale": fallback.Locale,
			}
			saved, err := s.Store.MailTemplate(ctx, s.Site, n.Key, locale)
			switch {
			case err == nil:
				view["source"], view["subject"], view["body"], view["version"] = "site", saved.Subject, saved.Body, saved.Version
			case errors.Is(err, storage.ErrNotFound):
				source := "fallback"
				if fallback.Locale == locale {
					source = "built-in"
				}
				view["source"], view["subject"], view["body"], view["version"] = source, fallback.Text.Subject, fallback.Text.Body, int64(0)
			default:
				return toolFailure("Could not load mail template."), nil
			}
			return jsonResult(view)
		})

		if grant.CanMutatePublic() {
			server.AddTool(&mcp.Tool{
				Name:        "save_mail_template",
				Description: "Save a site override for a notification mail template's subject and body using expected_version (0 for a new override). Requires a site-wide settings OAuth grant.",
				InputSchema: objectSchema(map[string]any{
					"notification":     map[string]any{"type": "string"},
					"locale":           map[string]any{"type": "string"},
					"subject":          map[string]any{"type": "string"},
					"body":             map[string]any{"type": "string"},
					"expected_version": map[string]any{"type": "integer", "minimum": 0},
				}, "notification", "locale", "subject", "body", "expected_version"),
				Annotations: write,
			}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				in, ok := decodeTool[struct {
					Notification    string `json:"notification"`
					Locale          string `json:"locale"`
					Subject         string `json:"subject"`
					Body            string `json:"body"`
					ExpectedVersion *int64 `json:"expected_version"`
				}](req.Params.Arguments, 64<<10)
				if !ok || in.ExpectedVersion == nil || *in.ExpectedVersion < 0 {
					return toolFailure("Provide notification, locale, subject, body, and expected_version >= 0."), nil
				}
				n, found := templates.Lookup(in.Notification)
				if !found {
					return toolFailure("Unknown mail notification key."), nil
				}
				locale, err := storage.CanonicalLocale(in.Locale)
				if err != nil || locale == "und" {
					return toolFailure("Use a valid BCP 47 locale."), nil
				}
				text := templates.Text{Subject: in.Subject, Body: templates.NormalizeBody(in.Body)}
				if problems := n.Validate(text); len(problems) > 0 {
					return toolFailure("Mail template validation failed (" + problems[0].Field + ": " + problems[0].Code + ")."), nil
				}
				live, err := s.readCallerGrant(ctx, c)
				if err != nil || !live.Access.Site(storage.CapSettings) || !live.CanMutatePublic() {
					return toolFailure("Saving mail templates requires a site-wide settings OAuth grant."), nil
				}
				saved, err := s.Store.SaveMailTemplate(ctx, s.Site, live.ActorID, n.Key, locale, *in.ExpectedVersion, text)
				if err != nil {
					return toolFailure("Could not save mail template (reload get_mail_template if its version changed)."), nil
				}
				return jsonResult(saved)
			})
		}
	}

	if grant.Access.Site(storage.CapSettings) || grant.Access.Site(storage.CapUsers) {
		server.AddTool(&mcp.Tool{
			Name:        "list_audit_log",
			Description: "Read recent publication and editorial audit log entries (optional action filter and limit up to 500 per page).",
			InputSchema: objectSchema(map[string]any{
				"before": map[string]any{"type": "string", "description": "The next cursor from the preceding page."},
				"action": map[string]any{"type": "string"},
				"start":  map[string]any{"type": "string", "description": "Inclusive site date YYYY-MM-DD."},
				"end":    map[string]any{"type": "string", "description": "Exclusive site date YYYY-MM-DD."},
				"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 500},
			}),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeListTool[struct {
				Before string `json:"before"`
				Action string `json:"action"`
				Start  string `json:"start"`
				End    string `json:"end"`
				Limit  int    `json:"limit"`
			}](req.Params.Arguments, 1024)
			if !ok {
				return toolFailure("Invalid list filters."), nil
			}
			if in.Limit == 0 {
				in.Limit = 100
			}
			if in.Limit < 1 || in.Limit > 500 {
				return toolFailure("limit must be between 1 and 500."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || (!live.Access.Site(storage.CapSettings) && !live.Access.Site(storage.CapUsers)) {
				return toolFailure("Audit log access requires a site-wide settings or users grant."), nil
			}
			filter, err := s.Store.AuditPeriod(ctx, s.Site, in.Action, in.Start, in.End)
			if err != nil {
				return toolFailure("Invalid audit period."), nil
			}
			page, err := s.Store.AuditEntriesPage(ctx, s.Site, filter, in.Before, in.Limit)
			if err != nil {
				return toolFailure("Could not load audit log."), nil
			}
			return jsonResult(page)
		})
	}

	if modules.On(builtinmodules.Downloads) && grant.Access.AnyPlace(storage.CapDownloads) {
		s.registerDownloadEdits(server, c, grant)
		server.AddTool(&mcp.Tool{
			Name:        "list_download_packages",
			Description: "List configured download packages (status, quota, search, pagination; never exposes private file contents or passwords).",
			InputSchema: objectSchema(map[string]any{
				"status": map[string]any{"type": "string", "enum": []string{storage.DownloadStatusActive, storage.DownloadStatusExpired, storage.DownloadStatusRevoked}},
				"search": map[string]any{"type": "string", "maxLength": 255},
				"order":  map[string]any{"type": "string", "enum": []string{"newest", "oldest"}},
				"after":  map[string]any{"type": "string", "format": "uuid"},
				"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
			}),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeListTool[struct {
				Status string    `json:"status"`
				Search string    `json:"search"`
				Order  string    `json:"order"`
				After  uuid.UUID `json:"after"`
				Limit  int       `json:"limit"`
			}](req.Params.Arguments, 2048)
			if !ok {
				return toolFailure("Invalid list filters."), nil
			}
			if in.Limit == 0 {
				in.Limit = 50
			}
			if in.Limit < 1 || in.Limit > 100 {
				return toolFailure("limit must be between 1 and 100."), nil
			}
			if in.Status != "" && !slices.Contains([]string{storage.DownloadStatusActive, storage.DownloadStatusExpired, storage.DownloadStatusRevoked}, in.Status) {
				return toolFailure("Invalid status filter."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.AnyPlace(storage.CapDownloads) || !s.Store.ModuleOn(ctx, builtinmodules.Downloads) {
				return toolFailure("Download reports require an unrestricted downloads grant for a garden."), nil
			}
			gardens, err := s.Store.DownloadGardens(ctx, s.Site, live.Access)
			if err != nil {
				return toolFailure("Could not list download packages."), nil
			}
			page, err := s.Store.QueryDownloadPackages(ctx, s.Site, storage.DownloadPackageQuery{
				Status: in.Status, Search: in.Search, After: in.After, Limit: in.Limit, Newest: in.Order == "newest", Gardens: gardens,
			})
			if err != nil {
				return toolFailure("Could not list download packages."), nil
			}
			return jsonResult(page)
		})

		server.AddTool(&mcp.Tool{
			Name:        "get_download_package",
			Description: "Read metadata and attached file summaries for one download package.",
			InputSchema: objectSchema(map[string]any{
				"package_id": map[string]any{"type": "string", "format": "uuid"},
			}, "package_id"),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				PackageID uuid.UUID `json:"package_id"`
			}](req.Params.Arguments, 1024)
			if !ok || in.PackageID == uuid.Nil {
				return toolFailure("Provide package_id."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !s.managesDownload(ctx, live, in.PackageID) || !s.Store.ModuleOn(ctx, builtinmodules.Downloads) {
				return toolFailure(downloadsForbidden), nil
			}
			return s.downloadDetail(ctx, in.PackageID)
		})

		server.AddTool(&mcp.Tool{
			Name:        "get_download_statistics",
			Description: "Read download issuance and completion statistics for one download package. The window includes from and excludes until, spans at most 31 days, and defaults to the last seven days; give both bounds or neither.",
			InputSchema: objectSchema(map[string]any{
				"package_id": map[string]any{"type": "string", "format": "uuid"},
				"from":       map[string]any{"type": "string", "format": "date-time", "description": "Inclusive RFC 3339 start with an offset, for example 2026-03-01T00:00:00Z. Requires until."},
				"until":      map[string]any{"type": "string", "format": "date-time", "description": "Exclusive RFC 3339 end with an offset, for example 2026-03-08T00:00:00Z. Requires from."},
			}, "package_id"),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				PackageID uuid.UUID `json:"package_id"`
				From      string    `json:"from"`
				Until     string    `json:"until"`
			}](req.Params.Arguments, 1024)
			if !ok || in.PackageID == uuid.Nil {
				return toolFailure("Provide package_id."), nil
			}
			from, until, err := downloads.StatisticsWindow(in.From, in.Until, time.Now())
			if err != nil {
				return toolFailure("Invalid date window: " + err.Error()), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !s.managesDownload(ctx, live, in.PackageID) || !s.Store.ModuleOn(ctx, builtinmodules.Downloads) {
				return toolFailure(downloadsForbidden), nil
			}
			report, err := s.Store.DownloadPackageStatistics(ctx, s.Site, in.PackageID, from, until)
			if err != nil {
				return toolFailure("Could not load download statistics."), nil
			}
			return jsonResult(report)
		})
	}
}
