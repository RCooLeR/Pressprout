package remotemcp

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/backup"
	"github.com/RCooLeR/Pressprout/internal/backupjob"
)

func (s *Server) registerBackupTools(server toolRegistrar, c caller) {
	if s.BackupJobs == nil {
		return
	}
	readonly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	write := &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: new(false)}

	checkOperator := func(ctx context.Context) error {
		if c.personalKey() {
			session, err := s.readKeySession(ctx, c)
			if err != nil || session.Locale != "" || !hasName(session.Capabilities, "settings") {
				return errors.New("backups require a site-wide operator settings grant")
			}
			return nil
		}
		session, err := s.Store.ReadAgentSession(ctx, c.OAuth)
		if err != nil || session.Locale != "" || !hasName(session.Scopes, "settings") {
			return errors.New("backups require a site-wide operator settings grant")
		}
		return nil
	}

	server.AddTool(&mcp.Tool{
		Name:        "list_backups",
		Description: "List backup bundles in the server's configured --backup-dir along with preflight readiness and any active backup job.",
		InputSchema: objectSchema(map[string]any{"before": map[string]any{"type": "string", "description": "The next cursor from the preceding page."}}),
		Annotations: readonly,
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if err := checkOperator(ctx); err != nil {
			return toolFailure(err.Error()), nil
		}
		dir := s.BackupJobs.BackupDir()
		preflight := s.BackupJobs.Preflight()
		var before string
		if req != nil && req.Params != nil && len(req.Params.Arguments) > 0 {
			in, ok := decodeTool[struct {
				Before string `json:"before"`
			}](req.Params.Arguments, 2048)
			if !ok {
				return toolFailure("Invalid backup list filters."), nil
			}
			before = in.Before
		}
		page, err := backup.ListBundlePage(ctx, dir, s.Site, before, 500)
		if err != nil {
			return toolFailure("Could not read the backups directory."), nil
		}
		items := make([]map[string]any, 0, len(page.Items))
		for _, b := range page.Items {
			item := map[string]any{"name": b.Name, "modified_at": b.ModifiedAt}
			switch {
			case b.Summary != nil:
				item["state"] = "complete"
				item["created_at"] = b.Summary.CreatedAt
				item["engine"] = string(b.Summary.Engine)
				item["this_site"] = b.Summary.SiteID == s.Site
				item["modules"] = b.Summary.Modules
				item["inventory_bytes"] = b.Summary.InventoryBytes
			case b.Incomplete:
				item["state"] = "incomplete"
			default:
				item["state"] = "invalid"
			}
			items = append(items, item)
		}
		return jsonResult(map[string]any{
			"configured":         dir != "",
			"preflight_ready":    preflight.Ready,
			"preflight_error":    preflight.Detail,
			"active_job":         s.BackupJobs.Active(),
			"recent_jobs":        s.BackupJobs.Recent(),
			"truncated":          page.Next != "",
			"next":               page.Next,
			"latest_complete_at": page.Latest,
			"items":              items,
		})
	})

	server.AddTool(&mcp.Tool{
		Name:        "create_backup",
		Description: "Start an asynchronous site backup bundle in --backup-dir. Returns the job ID; poll get_backup_job until state is complete or failed.",
		InputSchema: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"label": map[string]any{
					"type":        "string",
					"description": "Optional short alphanumeric/hyphen label appended to the bundle name.",
					"maxLength":   48,
				},
			},
		},
		Annotations: write,
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if err := checkOperator(ctx); err != nil {
			return toolFailure(err.Error()), nil
		}
		var in struct {
			Label string `json:"label"`
		}
		if req != nil && req.Params != nil && len(req.Params.Arguments) > 0 {
			if err := json.Unmarshal(req.Params.Arguments, &in); err != nil {
				return toolFailure("Invalid arguments."), nil
			}
		}
		job, err := s.BackupJobs.Start(ctx, in.Label)
		switch {
		case errors.Is(err, backupjob.ErrBusy):
			return toolFailure("Another backup job is already running. Poll get_backup_job or list_backups first."), nil
		case err != nil:
			return toolFailure(err.Error()), nil
		default:
			return jsonResult(job)
		}
	})

	server.AddTool(&mcp.Tool{
		Name:        "get_backup_job",
		Description: "Read the status of an asynchronous backup job started by create_backup.",
		InputSchema: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"job_id"},
			"properties": map[string]any{
				"job_id": map[string]any{"type": "string"},
			},
		},
		Annotations: readonly,
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if err := checkOperator(ctx); err != nil {
			return toolFailure(err.Error()), nil
		}
		var in struct {
			JobID string `json:"job_id"`
		}
		if req == nil || req.Params == nil || json.Unmarshal(req.Params.Arguments, &in) != nil || in.JobID == "" {
			return toolFailure("Provide job_id."), nil
		}
		job, ok := s.BackupJobs.Get(in.JobID)
		if !ok {
			return toolFailure("Backup job not found."), nil
		}
		return jsonResult(job)
	})
}
