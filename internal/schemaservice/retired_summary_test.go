package schemaservice

import (
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestSummarizeOmitsRetiredFields(t *testing.T) {
	status := storage.TypeSchemaStatus{
		Version: 2,
		Definition: storage.TypeDefinition{
			SiteID:    uuid.New(),
			TypeID:    uuid.New(),
			Namespace: "editorial",
			Key:       "post",
			Label:     "Post",
			Fields: []storage.FieldDefinition{
				{ID: uuid.New(), Key: "active_field", Kind: "text"},
				{ID: uuid.New(), Key: "legacy_field", Kind: "text", Required: true, Retired: true},
			},
		},
	}
	out := Summarize(status)
	if len(out.Definition.Fields) != 1 || out.Definition.Fields[0].Key != "active_field" {
		t.Fatalf("expected only active_field in AI summary, got %+v", out.Definition.Fields)
	}
}
