package operationcatalog_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/operationcatalog"
)

func classification(effect string) map[string]any {
	return map[string]any{"version": 1, "domain": "content", "credential": "cookie_session", "scope": "editorial", "interaction": "business",
		"effects": []string{effect}, "preconditions": []string{}, "replay": "read_again", "registration": "base", "dispatch": "direct", "machine_http": "unsupported", "admin_mcp": "unsupported"}
}
func fixture() map[string]any {
	update := classification("state_write")
	update["scope"] = "article"
	update["preconditions"] = []string{"if_match", "admin_origin"}
	update["replay"] = "conditional_version"
	shared := classification("read")
	shared["domain"] = "connections"
	shared["credential"] = "editorial_bearer"
	shared["scope"] = "connection"
	shared["interaction"] = "delegated_editorial"
	shared["registration"] = "external_editorial"
	shared["editorial_mcp"] = []any{map[string]any{"transport": "local_editorial", "tool": "read_draft", "relation": "http_bridge"}, map[string]any{"transport": "remote_editorial", "tool": "read_draft", "relation": "related_domain"}}
	return map[string]any{
		"openapi": "3.1.0", "servers": []any{map[string]any{"url": "/api/v1"}}, "security": []any{map[string]any{"session": []string{}}, map[string]any{"loopbackSession": []string{}}},
		"components": map[string]any{"securitySchemes": map[string]any{
			"session":                 map[string]any{"type": "apiKey", "in": "cookie", "name": "__Host-pressprout"},
			"loopbackSession":         map[string]any{"type": "apiKey", "in": "cookie", "name": "pressprout_dev"},
			"externalEditorialBearer": map[string]any{"type": "http", "scheme": "bearer"},
		}},
		"paths": map[string]any{
			"/items":                    map[string]any{"get": map[string]any{"operationId": "listItems", operationcatalog.Extension: classification("read")}},
			"/items/{id}":               map[string]any{"put": map[string]any{"operationId": "updateItem", operationcatalog.Extension: update}},
			"/external-editorial/draft": map[string]any{"get": map[string]any{"operationId": "readSharedDraft", "security": []any{map[string]any{"externalEditorialBearer": []string{}}}, operationcatalog.Extension: shared}},
		}}
}
func raw(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
func operation(doc map[string]any, path, method string) map[string]any {
	return doc["paths"].(map[string]any)[path].(map[string]any)[method].(map[string]any)
}
func metadata(doc map[string]any) map[string]any {
	return operation(doc, "/items", "get")[operationcatalog.Extension].(map[string]any)
}
func schemes(doc map[string]any) map[string]any {
	return doc["components"].(map[string]any)["securitySchemes"].(map[string]any)
}

func TestCatalogDefensiveCopiesAndConfiguredRegistrations(t *testing.T) {
	catalog, err := operationcatalog.Parse(raw(t, fixture()))
	if err != nil {
		t.Fatal(err)
	}
	base := []string{"GET /api/v1/items", "PUT /api/v1/items/{id}"}
	if err := catalog.ValidateRegistrations(base, nil); err != nil {
		t.Fatal(err)
	}
	all := append(append([]string{}, base...), "GET /api/v1/external-editorial/draft")
	if err := catalog.ValidateRegistrations(all, operationcatalog.AllOptionalRegistrars()); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []struct {
		routes  []string
		profile []operationcatalog.Registration
	}{
		{append(append([]string{}, base...), base[0]), nil},
		{base[:1], nil},
		{append(append([]string{}, base...), "GET /api/v1/unknown"), nil},
		{all, nil},
		{base, []operationcatalog.Registration{operationcatalog.ExternalEditorialRegistration}},
		{base, []operationcatalog.Registration{"unknown"}},
		{base, []operationcatalog.Registration{operationcatalog.RemoteMCPRegistration, operationcatalog.RemoteMCPRegistration}},
	} {
		if err := catalog.ValidateRegistrations(bad.routes, bad.profile); err == nil {
			t.Fatal("invalid registration set accepted")
		}
	}
	byID, ok := catalog.ByID("readSharedDraft")
	if !ok {
		t.Fatal("missing stable ID")
	}
	byID.Metadata.Effects[0] = "state_write"
	byID.Metadata.EditorialMCP[0].Tool = "submit_proposal"
	byRoute, ok := catalog.ByRoute("GET /api/v1/external-editorial/draft")
	if !ok || byRoute.Metadata.Effects[0] != "read" || byRoute.Metadata.EditorialMCP[0].Tool != "read_draft" {
		t.Fatal("lookup exposed mutable catalog state")
	}
	list := catalog.Operations()
	ids := []string{}
	for _, entry := range list {
		ids = append(ids, entry.ID)
	}
	if !reflect.DeepEqual(ids, []string{"listItems", "readSharedDraft", "updateItem"}) {
		t.Fatal("catalog order is unstable", ids)
	}
	list[0].Metadata.Preconditions = append(list[0].Metadata.Preconditions, "human_secret")
	next, _ := catalog.ByID("listItems")
	if len(next.Metadata.Preconditions) != 0 {
		t.Fatal("list leaked nested input")
	}
	if _, ok := catalog.ByID("missing"); ok {
		t.Fatal("unknown ID found")
	}
	var missing *operationcatalog.Catalog
	if missing.Operations() != nil {
		t.Fatal("nil catalog list")
	}
	if _, ok := missing.ByRoute("GET /api/v1/items"); ok {
		t.Fatal("nil catalog lookup")
	}
	if missing.ValidateRegistrations(nil, nil) == nil {
		t.Fatal("nil catalog validated")
	}
}

func TestCatalogRejectsAmbiguousMissingOrInventedClassification(t *testing.T) {
	cases := map[string]func(map[string]any){
		"missing ID":                  func(d map[string]any) { delete(operation(d, "/items", "get"), "operationId") },
		"duplicate ID":                func(d map[string]any) { operation(d, "/items/{id}", "put")["operationId"] = "listItems" },
		"missing metadata":            func(d map[string]any) { delete(operation(d, "/items", "get"), operationcatalog.Extension) },
		"unknown metadata":            func(d map[string]any) { metadata(d)["authorizes"] = true },
		"unknown domain":              func(d map[string]any) { metadata(d)["domain"] = "arbitrary" },
		"unknown credential":          func(d map[string]any) { metadata(d)["credential"] = "api_key" },
		"invented readiness":          func(d map[string]any) { metadata(d)["machine_http"] = "supported" },
		"missing preconditions":       func(d map[string]any) { delete(metadata(d), "preconditions") },
		"null preconditions":          func(d map[string]any) { metadata(d)["preconditions"] = nil },
		"duplicate effects":           func(d map[string]any) { metadata(d)["effects"] = []string{"read", "read"} },
		"empty effects":               func(d map[string]any) { metadata(d)["effects"] = []string{} },
		"unknown replay":              func(d map[string]any) { metadata(d)["replay"] = "automatic_safe_retry" },
		"metadata format":             func(d map[string]any) { metadata(d)["version"] = 2 },
		"cookie misclassified public": func(d map[string]any) { metadata(d)["credential"] = "anonymous_metadata" },
		"null scope alternatives":     func(d map[string]any) { d["security"] = nil },
		"null cookie scope": func(d map[string]any) {
			d["security"] = []any{map[string]any{"session": nil}, map[string]any{"loopbackSession": []string{}}}
		},
		"unknown security requirement": func(d map[string]any) { d["security"] = []any{map[string]any{"arbitrary": []string{}}} },
		"security requirement scopes": func(d map[string]any) {
			d["security"] = []any{map[string]any{"session": []string{"admin"}}, map[string]any{"loopbackSession": []string{}}}
		},
		"null bearer scope": func(d map[string]any) {
			operation(d, "/external-editorial/draft", "get")["security"] = []any{map[string]any{"externalEditorialBearer": nil}}
		},
		"new remote write tool": func(d map[string]any) {
			m := operation(d, "/external-editorial/draft", "get")[operationcatalog.Extension].(map[string]any)
			m["editorial_mcp"] = []any{map[string]any{"transport": "remote_editorial", "tool": "submit_proposal", "relation": "related_domain"}}
		},
		"unrelated MCP claim": func(d map[string]any) {
			metadata(d)["editorial_mcp"] = []any{map[string]any{"transport": "local_editorial", "tool": "read_draft", "relation": "http_bridge"}}
		},
		"server authority": func(d map[string]any) { d["servers"] = []any{map[string]any{"url": "https://other.example/api/v1"}} },
		"noncanonical path": func(d map[string]any) {
			paths := d["paths"].(map[string]any)
			paths["/items/../leak"] = paths["/items"]
			delete(paths, "/items")
		},
		"unknown method": func(d map[string]any) {
			d["paths"].(map[string]any)["/items"].(map[string]any)["run"] = operation(d, "/items", "get")
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			doc := fixture()
			mutate(doc)
			if _, err := operationcatalog.Parse(raw(t, doc)); err == nil {
				t.Fatal("invalid contract accepted")
			}
		})
	}
	for name, broken := range map[string][]byte{
		"trailing":           append(raw(t, fixture()), []byte("{}")...),
		"duplicate JSON":     bytesReplace(raw(t, fixture()), []byte(`"operationId":"listItems"`), []byte(`"operationId":"listItems","operationId":"shadow"`)),
		"duplicate metadata": bytesReplace(raw(t, fixture()), []byte(`"machine_http":"unsupported"`), []byte(`"machine_http":"unsupported","machine_http":"supported"`)),
		"oversized":          make([]byte, operationcatalog.MaxSpecificationBytes+1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := operationcatalog.Parse(broken); err == nil {
				t.Fatal("ambiguous or oversized contract accepted")
			}
		})
	}
	doc := fixture()
	paths := doc["paths"].(map[string]any)
	for i := 0; i < operationcatalog.MaxOperations; i++ {
		paths[fmt.Sprintf("/overflow%d", i)] = map[string]any{"get": map[string]any{"operationId": fmt.Sprintf("overflow%d", i), operationcatalog.Extension: classification("read")}}
	}
	if _, err := operationcatalog.Parse(raw(t, doc)); err == nil {
		t.Fatal("unbounded operation inventory")
	}
}
func bytesReplace(data, old, new []byte) []byte {
	return []byte(strings.Replace(string(data), string(old), string(new), 1))
}

func TestCatalogChecksActualSecuritySchemeDefinitions(t *testing.T) {
	for name, mutate := range map[string]func(map[string]any){
		"session kind":     func(s map[string]any) { s["session"].(map[string]any)["type"] = "http" },
		"session location": func(s map[string]any) { s["session"].(map[string]any)["in"] = "header" },
		"session cookie":   func(s map[string]any) { s["session"].(map[string]any)["name"] = "other" },
		"loopback cookie":  func(s map[string]any) { s["loopbackSession"].(map[string]any)["name"] = "other" },
		"missing loopback": func(s map[string]any) { delete(s, "loopbackSession") },
		"bearer kind":      func(s map[string]any) { s["externalEditorialBearer"].(map[string]any)["type"] = "apiKey" },
		"bearer scheme":    func(s map[string]any) { s["externalEditorialBearer"].(map[string]any)["scheme"] = "basic" },
		"null scheme":      func(s map[string]any) { s["session"] = nil },
	} {
		t.Run(name, func(t *testing.T) {
			doc := fixture()
			mutate(schemes(doc))
			if _, err := operationcatalog.Parse(raw(t, doc)); err == nil {
				t.Fatal("security scheme lied about current credential path")
			}
		})
	}
}
