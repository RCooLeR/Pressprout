package remotemcp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func moduleJobToolName(jobID string) string {
	return "module_" + strings.NewReplacer(".", "_", "-", "_").Replace(jobID)
}

// registerModuleMCPTools bridges opted-in compiled module background jobs
// (extension.JobSpec{MCPExpose: true}) into MCP tools for site-wide settings
// operators whenever the owning compiled module is active on this site.
func (s *Server) registerModuleMCPTools(ctx context.Context, server *mcp.Server, c caller, grant callerGrant) {
	if s.Modules == nil || !grant.SiteWide("settings") || !grant.CanMutatePublic() {
		return
	}
	write := &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: new(false)}
	for _, spec := range s.Modules.Jobs() {
		if !spec.MCPExpose {
			continue
		}
		owner, ok := s.Modules.JobOwner(spec.ID)
		if !ok {
			continue
		}
		if s.Store != nil {
			enabled, err := s.Store.ModuleEnabled(ctx, owner)
			if err != nil || !enabled {
				continue
			}
		}
		jobSpec := spec
		jobOwner := owner
		desc := strings.TrimSpace(jobSpec.Description)
		if desc == "" {
			desc = "Enqueue compiled module background job " + jobSpec.ID + " (module " + jobOwner + "). Requires a site-wide settings OAuth grant."
		}
		server.AddTool(&mcp.Tool{
			Name:        moduleJobToolName(jobSpec.ID),
			Description: desc,
			InputSchema: objectSchema(map[string]any{
				"payload":    map[string]any{"type": "object", "description": "Optional JSON object payload passed to the module job handler."},
				"unique_key": map[string]any{"type": "string", "maxLength": 128, "description": "Optional deduplication key."},
			}),
			Annotations: write,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				Payload   json.RawMessage `json:"payload"`
				UniqueKey string          `json:"unique_key"`
			}](req.Params.Arguments, storage.MaxBackgroundJobPayloadBytes+512)
			if !ok {
				in = struct {
					Payload   json.RawMessage `json:"payload"`
					UniqueKey string          `json:"unique_key"`
				}{}
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.SiteWide("settings") || !live.CanMutatePublic() {
				return toolFailure("Running compiled module jobs requires a site-wide settings OAuth grant."), nil
			}
			if enabled, err := s.Store.ModuleEnabled(ctx, jobOwner); err != nil || !enabled {
				return toolFailure("The owning module is disabled on this site."), nil
			}
			queue := jobSpec.Queue
			if queue == "" {
				queue = "default"
			}
			payload := in.Payload
			if len(payload) == 0 {
				payload = json.RawMessage(`{}`)
			}
			job, created, err := s.Store.EnqueueJob(ctx, storage.BackgroundJobInput{
				SiteID:         s.Site,
				Queue:          queue,
				JobType:        jobSpec.ID,
				ModuleOwner:    jobOwner,
				UniqueKey:      in.UniqueKey,
				Payload:        payload,
				MaxAttempts:    jobSpec.MaxAttempts,
				TimeoutSeconds: jobSpec.TimeoutSeconds,
			})
			if err != nil {
				return toolFailure("Could not enqueue module job."), nil
			}
			if s.JobPool != nil {
				s.JobPool.Notify(queue)
			}
			return jsonResult(map[string]any{"created": created, "job": job})
		})
	}
}
