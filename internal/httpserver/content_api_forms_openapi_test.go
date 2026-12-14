package httpserver

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPublicFormOpenAPIContract(t *testing.T) {
	var spec struct {
		Paths map[string]map[string]json.RawMessage
	}
	if err := json.Unmarshal(contentAPIOpenAPI, &spec); err != nil {
		t.Fatal(err)
	}
	read := spec.Paths["/forms"]
	if len(read) != 3 || read["get"] == nil || read["head"] == nil || read["options"] == nil {
		t.Fatal("definition route must remain read-only")
	}
	var get struct {
		Parameters []struct {
			Name, In string
			Required bool
		}
		Responses map[string]json.RawMessage
	}
	if err := json.Unmarshal(read["get"], &get); err != nil {
		t.Fatal(err)
	}
	if len(get.Parameters) != 1 || get.Parameters[0].Name != "key" || !get.Parameters[0].Required || get.Responses["304"] == nil || get.Responses["403"] == nil {
		t.Fatal("definition query/current validator/origin contract incomplete")
	}
	for _, marker := range []string{`"max_bytes"`, `"max_length"`, `"conditional"`, `"version"`, "Unicode", "server-evaluated", `"key"`, `"recaptcha"`, `"site_key"`} {
		if !strings.Contains(string(read["get"]), marker) {
			t.Fatalf("definition contract missing %s", marker)
		}
	}
	command := spec.Paths["/_pressprout/forms/{key}"]
	if len(command) != 2 || command["post"] == nil || command["options"] == nil || command["get"] != nil {
		t.Fatal("visitor command acquired reader operations")
	}
	var post struct {
		Servers     []struct{ URL string }
		Description string
		RequestBody struct{ Content map[string]json.RawMessage }
		Responses   map[string]json.RawMessage
	}
	if err := json.Unmarshal(command["post"], &post); err != nil {
		t.Fatal(err)
	}
	if len(post.Servers) != 1 || post.Servers[0].URL != "/" || len(post.RequestBody.Content) != 1 || post.RequestBody.Content["application/x-www-form-urlencoded"] == nil {
		t.Fatal("native command URL/encoding changed")
	}
	for _, marker := range []string{"public-form-origin", "Cookie", "Authorization", "timeout", "120", "current enabled/version", "g-recaptcha-response", "never stored"} {
		if !strings.Contains(post.Description, marker) {
			t.Fatalf("visitor command boundary missing %s", marker)
		}
	}
	for _, code := range []string{"200", "400", "403", "404", "409", "413", "415", "422", "429", "503"} {
		if post.Responses[code] == nil {
			t.Fatalf("visitor command missing %s", code)
		}
	}
}
