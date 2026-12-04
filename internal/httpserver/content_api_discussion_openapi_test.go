package httpserver

import (
	"encoding/json"
	"testing"
)

func TestPublicDiscussionOpenAPIContract(t *testing.T) {
	var spec struct {
		Paths map[string]map[string]json.RawMessage
	}
	if err := json.Unmarshal(contentAPIOpenAPI, &spec); err != nil {
		t.Fatal(err)
	}
	read := spec.Paths["/discussion"]
	if len(read) != 3 || read["get"] == nil || read["head"] == nil || read["options"] == nil {
		t.Fatal("discussion reader must remain GET/HEAD/OPTIONS only")
	}
	command := spec.Paths["/_pressprout/discussion/{content_id}"]
	if len(command) != 2 || command["post"] == nil || command["options"] == nil {
		t.Fatal("native visitor command must remain separate from reader routes")
	}
	type schema struct {
		Required             []string
		Properties           map[string]json.RawMessage
		AdditionalProperties bool
	}
	var post struct {
		Servers     []struct{ URL string }
		RequestBody struct{ Content map[string]json.RawMessage }
		Responses   map[string]struct {
			Content map[string]struct{ Schema schema }
		}
	}
	if json.Unmarshal(command["post"], &post) != nil || len(post.Servers) != 1 || post.Servers[0].URL != "/" || len(post.RequestBody.Content) != 1 || post.RequestBody.Content["application/x-www-form-urlencoded"] == nil {
		t.Fatal("visitor command URL/encoding changed")
	}
	accepted := post.Responses["200"].Content[discussionResultMediaType].Schema
	if len(accepted.Properties) != 2 || accepted.Properties["accepted"] == nil || accepted.Properties["request_id"] == nil || len(accepted.Required) != 2 || accepted.AdditionalProperties {
		t.Fatal("acceptance must disclose only caller identity and accepted flag")
	}
	for _, code := range []string{"404", "409", "422", "429", "503"} {
		failure := post.Responses[code].Content[discussionResultMediaType].Schema
		count := 1
		if code == "409" {
			count = 2
		}
		if len(failure.Properties) != count || len(failure.Required) != count || failure.Properties["problem"] == nil || failure.Properties["accepted"] != nil || failure.Properties["request_id"] != nil || failure.AdditionalProperties {
			t.Fatalf("error%s permits a success/private DTO", code)
		}
		if code == "409" && failure.Properties["restart"] == nil {
			t.Fatal("conflict must explicitly request restart")
		}
	}
}
