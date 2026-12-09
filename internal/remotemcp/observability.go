package remotemcp

import (
	"context"
	"log/slog"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

// MCPMetricsSnapshot exposes monotonic MCP invocation counters for /metrics.
type MCPMetricsSnapshot struct {
	CallsTotal  int64
	ErrorsTotal int64
}

// Metrics returns live MCP call and error totals on this serving instance.
func (s *Server) Metrics() MCPMetricsSnapshot {
	if s == nil {
		return MCPMetricsSnapshot{}
	}
	return MCPMetricsSnapshot{
		CallsTotal:  s.callsTotal.Load(),
		ErrorsTotal: s.errorsTotal.Load(),
	}
}

// attachObservability traces every MCP tool call, resource read, and prompt
// invocation in diagnostics.Store and logs failures to diagnostics.LogStore.
func (s *Server) attachObservability(server *mcp.Server, actor string) {
	if s == nil || server == nil {
		return
	}
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
			if method != "tools/call" && method != "resources/read" && method != "prompts/get" {
				return next(ctx, method, request)
			}
			s.callsTotal.Add(1)
			target := method
			switch p := request.GetParams().(type) {
			case *mcp.CallToolParamsRaw:
				if p != nil && p.Name != "" {
					target = "tool:" + p.Name
				}
			case *mcp.ReadResourceParams:
				if p != nil && p.URI != "" {
					target = "resource:" + p.URI
				}
			case *mcp.GetPromptParams:
				if p != nil && p.Name != "" {
					target = "prompt:" + p.Name
				}
			}
			callCtx := ctx
			var capture *diagnostics.Capture
			if s.Traces != nil {
				callCtx, capture = s.Traces.Begin(ctx, s.Site, "MCP", "/mcp/"+target)
				capture.SetRoutePath("mcp/" + target)
				defer s.Traces.Finish(capture)
			}
			res, err := next(callCtx, method, request)
			outcome := "ok"
			if err != nil {
				outcome = "error"
				s.errorsTotal.Add(1)
				slog.WarnContext(callCtx, "MCP call failed", "target", target, "actor", actor, "error", err)
			} else if ctr, ok := res.(*mcp.CallToolResult); ok && ctr != nil && ctr.IsError {
				outcome = "tool_error"
				s.errorsTotal.Add(1)
				slog.WarnContext(callCtx, "MCP tool returned error", "target", target, "actor", actor)
			}
			if capture != nil {
				capture.Decision(outcome, "mcp", 0, 0, 0, 0, 0)
			}
			return res, err
		}
	})
}
