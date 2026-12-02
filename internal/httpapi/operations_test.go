package httpapi

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"pressprout/internal/operationcatalog"
	"pressprout/internal/remotemcp"
	"pressprout/internal/storage"
)

func TestOperationCatalogCurrentContracts(t *testing.T) {
	catalog, err := OperationCatalog()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		id           string
		credential   operationcatalog.Credential
		scope        operationcatalog.Scope
		replay       operationcatalog.Replay
		precondition operationcatalog.Precondition
	}{
		{"getOpenAPIDocument", operationcatalog.AnonymousMetadata, "none", "read_again", ""},
		{"signIn", operationcatalog.AuthenticationFlow, "self", "no_general_guarantee", "human_secret"},
		{"listArticles", operationcatalog.CookieSession, "editorial", "read_again", ""},
		{"save", operationcatalog.CookieOrPersonalKey, "article", "conditional_version", "if_match"},
		{"listRevisions", operationcatalog.CookieOrPersonalKey, "article", "read_again", ""},
		{"getRevision", operationcatalog.CookieOrPersonalKey, "article", "read_again", ""},
		{"publish", operationcatalog.CookieSession, "article", "conditional_version", "if_match"},
		{"setManagedUserGrant", operationcatalog.CookieSession, "user", "conditional_version", "if_match"},
		{"getAnalyticsSummary", operationcatalog.CookieSession, "site", "read_again", ""},
		{"setMeasurementSettings", operationcatalog.CookieSession, "site", "conditional_version", "if_match"},
		{"runModuleManagementCommand", operationcatalog.CookieSession, "module", "request_id_receipt", "body_version"},
		{"runModuleAction", operationcatalog.CookieSession, "module", "no_general_guarantee", "published_revision"},
		{"readExternalEditorialDraft", operationcatalog.EditorialBearer, "connection", "read_again", "saved_revision"},
		{"resetMailTemplate", operationcatalog.CookieSession, "site", "conditional_version", "query_version"},
		{"saveAccountNotifications", operationcatalog.CookieSession, "self", "conditional_version", "conditional_human_secret"},
		{"importSchema", operationcatalog.CookieSession, "type", "no_general_guarantee", "conditional_if_match"},
		{"changeDraftReference", operationcatalog.CookieSession, "article", "no_general_guarantee", "conditional_if_match"},
	}
	for _, test := range cases {
		t.Run(test.id, func(t *testing.T) {
			entry, ok := catalog.ByID(test.id)
			if !ok {
				t.Fatal("stable existing operation missing")
			}
			if entry.Metadata.Credential != test.credential || entry.Metadata.Scope != test.scope || entry.Metadata.Replay != test.replay {
				t.Fatalf("current semantics changed: %+v", entry.Metadata)
			}
			if test.precondition != "" && !slices.Contains(entry.Metadata.Preconditions, test.precondition) {
				t.Fatalf("missing verified precondition %s", test.precondition)
			}
		})
	}
	reviewedTools := map[string]string{"article": "get_saved_article", "save": "save_draft", "listRevisions": "list_article_revisions", "getRevision": "get_article_revision"}
	for _, entry := range catalog.Operations() {
		tool, reviewed := reviewedTools[entry.ID]
		if reviewed {
			if entry.Metadata.MachineHTTP != operationcatalog.PersonalKey || entry.Metadata.Credential != operationcatalog.CookieOrPersonalKey {
				t.Fatalf("reviewed personal key adapter missing for %s", entry.ID)
			}
		} else if entry.Metadata.MachineHTTP != operationcatalog.Unsupported {
			t.Fatalf("unreviewed machine operation %s", entry.ID)
		}
		if reviewed {
			if entry.Metadata.AdminMCP != operationcatalog.RemoteOAuth || len(entry.Metadata.EditorialMCP) != 1 || entry.Metadata.EditorialMCP[0] != (operationcatalog.MCPRelation{Transport: "remote_editorial", Tool: tool, Relation: "shared_authority"}) {
				t.Fatalf("reviewed shared authority adapter missing for %s", entry.ID)
			}
		} else if entry.Metadata.AdminMCP != operationcatalog.Unsupported {
			t.Fatalf("catalog claims admin MCP authentication for %s", entry.ID)
		}
	}
	for id, dispatch := range map[string]operationcatalog.Dispatch{"runModuleManagementCommand": "module_command", "runModuleAction": "module_action", "changeDraftReference": "reference_action", "changeImportJob": "import_job_action", "changeAegrailGate": "embedded_security", "schedule": "schedule_action", "importSchema": "schema_import", "reviewSyndication": "syndication_action", "addIPRule": "ip_rule_action"} {
		entry, _ := catalog.ByID(id)
		if entry.Metadata.Dispatch != dispatch {
			t.Fatalf("%s hides semantic subaction dispatch", id)
		}
	}
	draft, _ := catalog.ByID("readExternalEditorialDraft")
	if len(draft.Metadata.EditorialMCP) != 2 || draft.Metadata.EditorialMCP[0].Relation != "http_bridge" || draft.Metadata.EditorialMCP[1].Relation != "related_domain" {
		t.Fatal("local HTTP bridge and direct remote MCP implementation conflated")
	}
	proposal, _ := catalog.ByID("submitExternalEditorialProposal")
	if len(proposal.Metadata.EditorialMCP) != 1 || proposal.Metadata.EditorialMCP[0].Transport != "local_editorial" {
		t.Fatal("remote MCP falsely advertises proposal writes")
	}
}

// These entries describe known branches, not guaranteed successful delivery or
// a sandbox around trusted compiled callbacks.
func TestOperationCatalogKnownEffectsAndHumanProof(t *testing.T) {
	catalog, err := OperationCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for id, effects := range map[string][]operationcatalog.Effect{
		"approveExternalEditorialArtwork": {"proposal_write", "job_control"},
		"createManagedUser":               {"state_write", "credential_write"},
		"runModuleAction":                 {"state_write", "embedded_dispatch"},
		"requestPasswordReset":            {"credential_write", "external_effect"},
		"consumePasswordReset":            {"credential_write", "external_effect"},
		"requestAccountRecoveryEmail":     {"credential_write", "external_effect"},
		"resetManagedUserAuthenticator":   {"credential_write", "external_effect"},
	} {
		operation, ok := catalog.ByID(id)
		if !ok || !slices.Equal(operation.Metadata.Effects, effects) {
			t.Fatalf("%s known effects changed: %+v", id, operation.Metadata)
		}
	}
	reset, _ := catalog.ByID("resetManagedUserAuthenticator")
	if reset.Metadata.Interaction != "human_proof" || !slices.Contains(reset.Metadata.Preconditions, "human_secret") {
		t.Fatal("operator password and fresh authenticator proof omitted")
	}
	create, _ := catalog.ByID("createManagedUser")
	if slices.Contains(create.Metadata.Preconditions, "human_secret") {
		t.Fatal("new account password mistaken for operator identity proof")
	}
}

func TestOperationCatalogConfiguredRegistrationProfiles(t *testing.T) {
	origin, _ := url.Parse("https://desk.example")
	public, _ := url.Parse("https://public.example")
	for mask := 0; mask < 8; mask++ {
		t.Run(string(rune('0'+mask)), func(t *testing.T) {
			site := uuid.New()
			store := &storage.Store{}
			config := Config{SiteID: site, HostID: uuid.New(), Store: store, AdminOrigin: origin, PublicOrigin: public}
			if mask&1 != 0 {
				config.ExternalEditorial = true
			}
			if mask&2 != 0 {
				protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Clients: []oauthserver.Client{{ID: "fixture", Name: "Fixture", RedirectURIs: []string{"https://client.example/callback"}}}, Scopes: []string{"article:seo"}})
				if err != nil {
					t.Fatal(err)
				}
				remote, err := remotemcp.New(store, site, protocol, 1, origin.String())
				if err != nil {
					t.Fatal(err)
				}
				config.RemoteMCP = remote
			}
			if mask&4 != 0 {
				config.SecurityAdmin = http.NotFoundHandler()
			}
			routes := &routeInventory{ServeMux: http.NewServeMux(), patterns: map[string]bool{}}
			api, err := newAPI(config, routes)
			if err != nil {
				t.Fatal(err)
			}
			catalog, err := OperationCatalog()
			if err != nil {
				t.Fatal(err)
			}
			patterns := make([]string, 0, len(routes.patterns))
			for pattern := range routes.patterns {
				patterns = append(patterns, pattern)
			}
			if err := catalog.ValidateRegistrations(patterns, operationRegistrars(config)); err != nil {
				t.Fatal(err)
			}
			// Theme registration does not mean that its optional repository is present.
			theme, _ := catalog.ByID("listThemeReleases")
			if config.Themes != nil || theme.Metadata.Registration != operationcatalog.BaseRegistration || !routes.patterns[theme.Pattern()] {
				t.Fatal("runtime feature availability was mistaken for registration")
			}
			if api == nil {
				t.Fatal("missing validated API")
			}
		})
	}
}

func TestOperationCatalogPreconditionDeclarations(t *testing.T) {
	var spec struct {
		Paths      map[string]map[string]json.RawMessage `json:"paths"`
		Components struct {
			Parameters map[string]json.RawMessage `json:"parameters"`
		} `json:"components"`
	}
	if err := json.Unmarshal(openAPI, &spec); err != nil {
		t.Fatal(err)
	}
	catalog, err := OperationCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		id       string
		required bool
	}{{"save", true}, {"setMeasurementSettings", true}, {"importSchema", false}, {"changeDraftReference", false}} {
		operation, _ := catalog.ByID(test.id)
		var body struct {
			Parameters []json.RawMessage `json:"parameters"`
		}
		if err := json.Unmarshal(spec.Paths[operation.Path][strings.ToLower(operation.Method)], &body); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, raw := range body.Parameters {
			var param struct {
				Ref      string `json:"$ref"`
				Name     string `json:"name"`
				In       string `json:"in"`
				Required bool   `json:"required"`
			}
			if err := json.Unmarshal(raw, &param); err != nil {
				t.Fatal(err)
			}
			if param.Ref != "" {
				if err := json.Unmarshal(spec.Components.Parameters[strings.TrimPrefix(param.Ref, "#/components/parameters/")], &param); err != nil {
					t.Fatal(err)
				}
			}
			if param.In == "header" && param.Name == "If-Match" {
				found = true
				if param.Required != test.required {
					t.Fatalf("%s precondition requirement changed", test.id)
				}
			}
		}
		if !found {
			t.Fatalf("%s missing precise If-Match declaration", test.id)
		}
	}
	for _, id := range []string{"saveMailSettings", "saveAccountNotifications", "runModuleManagementCommand"} {
		operation, _ := catalog.ByID(id)
		var body struct {
			RequestBody struct {
				Content map[string]struct {
					Schema struct {
						Required   []string                   `json:"required"`
						Properties map[string]json.RawMessage `json:"properties"`
					} `json:"schema"`
				} `json:"content"`
			} `json:"requestBody"`
		}
		if err := json.Unmarshal(spec.Paths[operation.Path][strings.ToLower(operation.Method)], &body); err != nil {
			t.Fatal(err)
		}
		schema := body.RequestBody.Content["application/json"].Schema
		if !slices.Contains(schema.Required, "expected_version") || len(schema.Properties["expected_version"]) == 0 {
			t.Fatalf("%s body CAS declaration changed", id)
		}
	}
}

// Optional native approval choices cannot silently change a legacy request.
func TestRemoteMCPConsentOpenAPIContract(t *testing.T) {
	var spec struct {
		Paths      map[string]map[string]json.RawMessage
		Components struct{ Schemas map[string]json.RawMessage }
	}
	if err := json.Unmarshal(openAPI, &spec); err != nil {
		t.Fatal(err)
	}
	var approval struct {
		RequestBody struct {
			Content map[string]struct {
				Schema struct {
					Required   []string
					Properties map[string]struct {
						Type    string
						Default bool
					}
				}
			}
		}
	}
	if err := json.Unmarshal(spec.Paths["/remote-mcp/pending/approve"]["post"], &approval); err != nil {
		t.Fatal(err)
	}
	schema := approval.RequestBody.Content["application/json"].Schema
	for _, name := range []string{"full_read", "save"} {
		prop, ok := schema.Properties[name]
		if !ok || prop.Type != "boolean" || prop.Default || slices.Contains(schema.Required, name) {
			t.Fatal("native consent no longer explicit optional false", name)
		}
	}
	var pending struct {
		Required   []string
		Properties map[string]json.RawMessage
	}
	if err := json.Unmarshal(spec.Components.Schemas["RemoteMCPPending"], &pending); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"can_share_legacy", "can_full_read", "can_save"} {
		if !slices.Contains(pending.Required, name) || len(pending.Properties[name]) == 0 {
			t.Fatal("missing live eligibility contract", name)
		}
	}
	var legacy struct{ Properties map[string]json.RawMessage }
	if err := json.Unmarshal(spec.Components.Schemas["ExternalEditorialScope"], &legacy); err != nil {
		t.Fatal(err)
	}
	if len(legacy.Properties["share_full_read"]) != 0 || len(legacy.Properties["share_save"]) != 0 {
		t.Fatal("legacy external bearer schema gained native grants")
	}
}
