// Package publicview defines the closed value shapes of a Pressprout public
// aggregate view. It carries no registry, host services or private state.
package publicview

import "github.com/google/uuid"

type Money struct {
	AmountMinor string `json:"amount_minor"`
	Currency    string `json:"currency"`
	Exponent    int    `json:"exponent"`
}
type Row struct {
	ID    uuid.UUID `json:"id"`
	Text  string    `json:"text"`
	Money *Money    `json:"money,omitempty"`
}

// View identifies approved domain state, never a private current version.
type View struct {
	ApprovedRevision       string `json:"approved_revision"`
	SourceAggregateVersion string `json:"source_aggregate_version"`
	Text                   string `json:"text,omitempty"`
	Rows                   []Row  `json:"rows"`
}
