package httpapi

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// approveAgent approves an agent connection for the capability scopes the
// operations need. It turns the site switch on once, and enables direct
// publication when an operation would otherwise wait for a person's approval.
func approveAgent(ctx context.Context, s *storage.Store, authority storage.EditorialAuthority, approval storage.AgentApproval, operations []string) (uuid.UUID, error) {
	id, err := approveAgentScopes(ctx, s, authority, approval, keyCapabilities(operations))
	if err != nil {
		return uuid.Nil, err
	}
	return id, enableDirectPublication(ctx, s, authority, id, operations)
}

// approveAgentScopes approves a connection for named scopes, for users whose
// role limits what they can share. Direct publication stays off.
func approveAgentScopes(ctx context.Context, s *storage.Store, authority storage.EditorialAuthority, approval storage.AgentApproval, scopes []string) (uuid.UUID, error) {
	if err := enableAgents(ctx, s, authority); err != nil {
		return uuid.Nil, err
	}
	if approval.ClientName == "" {
		approval.ClientName = "Test client"
	}
	approval.Scopes = slices.Compact(slices.Sorted(slices.Values(scopes)))
	return s.ApproveAgentConnection(ctx, approval)
}

func enableDirectPublication(ctx context.Context, s *storage.Store, authority storage.EditorialAuthority, id uuid.UUID, operations []string) error {
	for _, operation := range operations {
		if storage.AgentNeedsApproval(operation) {
			return s.SetAgentDirectPublication(ctx, authority, id, true)
		}
	}
	return nil
}

// enableAgents turns the agents module on.
func enableAgents(ctx context.Context, s *storage.Store, _ storage.EditorialAuthority) error {
	_, err := s.SetModule(ctx, builtinmodules.Agents, true)
	return err
}

// assertAgentTools checks the tools an agent connection lists for the
// operations it was approved for. Every approved operation must be listed, no
// operation whose capability scope was not granted may be, and the agent's own
// tools may come on top.
func assertAgentTools(t *testing.T, listed, operations []string, extraScopes ...string) {
	t.Helper()
	granted := append(keyCapabilities(operations), extraScopes...)
	for _, operation := range operations {
		if !slices.Contains(listed, operation) {
			t.Fatal("approved tool missing from discovery", operation)
		}
	}
	for _, definition := range machineops.Definitions() {
		if definition.BindingKind != "per_call" || definition.Capability == "content.read_draft" || draftMediaTool[definition.ID] || !slices.Contains(listed, definition.ID) {
			continue
		}
		for _, capability := range keyCapabilities([]string{definition.ID}) {
			if !slices.Contains(granted, capability) {
				t.Fatal("tool listed without its capability scope", definition.ID)
			}
		}
	}
}

// Choosing images while writing comes with draft reading, not the media scope.
var draftMediaTool = map[string]bool{"getMediaTexts": true, "listMediaSelections": true, "mediaSelectionSummaries": true}
