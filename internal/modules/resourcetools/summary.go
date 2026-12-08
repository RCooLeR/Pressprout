package resourcetools

import (
	"context"
	json "encoding/json/v2"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func renderSummary(ctx context.Context, input extension.BlockInput) (extension.BlockOutput, error) {
	if err := ctx.Err(); err != nil {
		return extension.BlockOutput{}, err
	}
	if input.Version != 1 || input.Target == nil {
		return extension.BlockOutput{}, extension.ErrInvalidBlockInput
	}
	// An omitted label follows the public title. JSON null resets it to the
	// empty string, which the renderer contract rejects along with blank text.
	attrs := struct {
		ContentID uuid.UUID `json:"content_id"`
		Label     string    `json:"label"`
	}{Label: input.Target.Title}
	if err := json.Unmarshal(input.Attributes, &attrs, json.RejectUnknownMembers(true)); err != nil ||
		attrs.ContentID == uuid.Nil || attrs.ContentID != input.Target.ID {
		return extension.BlockOutput{}, extension.ErrInvalidBlockInput
	}
	return extension.BlockOutput{Text: attrs.Label, Link: true}, nil
}
