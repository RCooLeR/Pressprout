package content

import (
	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/pkg/extension/publicview"
)

// PublicAggregatePresentation contains only a closed approved public view.
// Every unavailable reason has this same status and no record or view data.
type PublicAggregatePresentation struct {
	BlockType string           `json:"block_type"`
	Status    string           `json:"status"`
	RecordID  *uuid.UUID       `json:"record_id,omitempty"`
	View      *publicview.View `json:"view,omitempty"`
}
