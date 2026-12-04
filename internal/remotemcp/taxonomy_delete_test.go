package remotemcp

import (
	"encoding/json"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"testing"
)

func TestTaxonomyDeletePostCommitFenceUnknown(t *testing.T) {
	result := taxonomyDeleteFenceFailure(true)
	if !result.IsError || len(result.Content) != 1 {
		t.Fatal("missing error")
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatal("missing text")
	}
	var body map[string]any
	if json.Unmarshal([]byte(text.Text), &body) != nil || body["outcome"] != "unknown" || body["retry"] != "inspect_term_and_affected_articles" || len(body) != 2 {
		t.Fatalf("unsafe outcome: %s", text.Text)
	}
}
