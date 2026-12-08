package remotemcp

import (
	"context"
	"errors"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/RCooLeR/Pressprout/internal/navigationservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (s *Server) navigationLocationsTool(ctx context.Context, a storage.OperationAuthority, op string, input navigationInput) (*mcp.CallToolResult, error) {
	service := navigationservice.Service{Store: s.Store, Themes: s.Themes}
	var result navigationservice.LocationsResult
	var err error
	if op == "assignNavigationLocations" {
		result, err = service.AssignLocations(ctx, a, input.Locale, navigationservice.LocationsInput{Assignments: input.Assignments})
	} else {
		result, err = service.ReadLocations(ctx, a, input.Locale)
	}
	if err != nil {
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) || result.Release.Committed() {
			return toolFailure(`{"outcome":"unknown","message":"Navigation assignments may have been saved. Read them before retrying."}`), nil
		}
		return toolFailure("The navigation locations are unavailable or invalid."), nil
	}
	body, err := service.EncodeLocationsAndFence(ctx, result)
	if err != nil {
		if result.Release.Committed() {
			return toolFailure(`{"outcome":"unknown","message":"Navigation assignments may have been saved. Read them before retrying."}`), nil
		}
		return toolFailure("The navigation locations are unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
func (s *Server) deleteNavigationTool(ctx context.Context, a storage.OperationAuthority, input navigationInput) (*mcp.CallToolResult, error) {
	if len(input.IfMatch) < 3 {
		return toolFailure("Use the current strong menu ETag."), nil
	}
	expected, err := strconv.ParseInt(input.IfMatch[1:len(input.IfMatch)-1], 10, 64)
	if err != nil || expected < 0 || strongDraftTag(expected) != input.IfMatch {
		return toolFailure("Use the current strong menu ETag."), nil
	}
	current, err := navigationservice.Read(ctx, s.Store, a, input.Locale, input.Key, "deleteNavigationMenu")
	if err != nil {
		return toolFailure("The menu is unavailable."), nil
	}
	if err = s.Store.FenceOperationRelease(ctx, current.Release); err != nil {
		return toolFailure("The menu is unavailable."), nil
	}
	if current.Data.Version == 0 {
		return toolFailure("This menu is not saved in this language."), nil
	}
	conflict := func(version int64, release storage.OperationRelease) (*mcp.CallToolResult, error) {
		body, err := navigationservice.EncodeAndFence(ctx, s.Store, navigationservice.Result[any]{Data: map[string]any{"conflict": true, "etag": strongDraftTag(version)}, Release: release})
		if err != nil {
			return toolFailure("The menu is unavailable."), nil
		}
		return toolFailure(string(body)), nil
	}
	if current.Data.Version != expected {
		return conflict(current.Data.Version, current.Release)
	}
	result, err := s.Store.DeleteOperationNavigationMenu(ctx, a, input.Locale, input.Key, expected)
	if err != nil {
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
			return toolFailure(`{"outcome":"unknown","message":"The menu may have been deleted. Read it before retrying."}`), nil
		}
		return toolFailure("The menu could not be deleted."), nil
	}
	if err = s.Store.FenceOperationRelease(ctx, result.Release); err != nil {
		if result.Release.Committed() {
			return toolFailure(`{"outcome":"unknown","message":"The menu may have been deleted. Read it before retrying."}`), nil
		}
		return toolFailure("The menu is unavailable."), nil
	}
	if result.Missing {
		return toolFailure("This menu is not saved in this language."), nil
	}
	if result.Conflict {
		return conflict(result.Version, result.Release)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: `{"deleted":true}`}}}, nil
}
