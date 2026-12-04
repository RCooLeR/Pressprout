package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"pressprout/internal/measurementservice"
	"pressprout/internal/storage"
)

type measurementInput struct {
	measurementservice.Input
	IfMatch string `json:"if_match"`
}

func measurementInputFields(op string) (map[string]any, []string) {
	fields := map[string]any{}
	if op == "setMeasurementSettings" {
		fields["if_match"] = map[string]any{"type": "string"}
		fields["enabled"] = map[string]any{"type": "boolean"}
		fields["measurement_id"] = map[string]any{"type": "string", "maxLength": 34}
		return fields, []string{"if_match", "enabled", "measurement_id"}
	}
	return fields, nil
}
func parseMeasurementInput(op string, raw []byte) (measurementInput, error) {
	if op != "getMeasurementSettings" && op != "setMeasurementSettings" {
		return measurementInput{}, storage.ErrInvalid
	}
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	var input *measurementInput
	var supplied map[string]json.RawMessage
	if len(raw) > measurementservice.BodyLimit || jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)) != nil || input == nil || jsonv2.Unmarshal(raw, &supplied) != nil {
		return measurementInput{}, storage.ErrInvalid
	}
	fields, required := measurementInputFields(op)
	for name, value := range supplied {
		if _, ok := fields[name]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return measurementInput{}, storage.ErrInvalid
		}
	}
	for _, name := range required {
		if _, ok := supplied[name]; !ok {
			return measurementInput{}, storage.ErrInvalid
		}
	}
	if op == "setMeasurementSettings" && input.Validate() != nil {
		return measurementInput{}, storage.ErrInvalid
	}
	return *input, nil
}
func (s *Server) measurementTool(ctx context.Context, remote storage.RemoteMCPAuthority, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.Store.LookupRemoteMCPOperation(ctx, remote, op)
	if err != nil {
		return toolFailure("The measurement operation is unavailable."), nil
	}
	input, err := parseMeasurementInput(op, req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid measurement arguments."), nil
	}
	service := measurementservice.Service{Store: s.Store, CurrentTheme: s.CurrentTheme}
	var result measurementservice.Result
	if op == "getMeasurementSettings" {
		result, err = service.Read(ctx, authority)
	} else {
		if len(input.IfMatch) < 3 {
			return toolFailure("Use the current strong measurement settings ETag."), nil
		}
		expected, e := strconv.ParseInt(input.IfMatch[1:len(input.IfMatch)-1], 10, 64)
		if e != nil || expected < 0 || strongDraftTag(expected) != input.IfMatch {
			return toolFailure("Use the current strong measurement settings ETag."), nil
		}
		var conflict bool
		result, conflict, err = service.Write(ctx, authority, expected, input.Input)
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
			return measurementToolUnknown(), nil
		}
		if err == nil && conflict {
			if err = s.Store.FenceOperationRelease(ctx, result.Release); err != nil {
				return toolFailure("The measurement operation is unavailable."), nil
			}
			body, _ := json.Marshal(map[string]any{"conflict": true, "etag": strongDraftTag(result.Data.Version)})
			return toolFailure(string(body)), nil
		}
	}
	if err != nil {
		return toolFailure("The measurement operation is unavailable."), nil
	}
	body, err := measurementservice.EncodeAndFence(ctx, service, result, true)
	if err != nil {
		if result.Release.Committed() {
			return measurementToolUnknown(), nil
		}
		return toolFailure("The measurement operation is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
func measurementToolUnknown() *mcp.CallToolResult {
	return toolFailure(`{"outcome":"unknown","message":"Measurement settings may have been saved. Read them before retrying."}`)
}
