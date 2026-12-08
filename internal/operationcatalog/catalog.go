// Package operationcatalog describes the existing Pressprout admin transport
// contract. Catalog metadata never authenticates or authorizes a request.
package operationcatalog

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/machineops"
	"regexp"
	"slices"
	"sort"
	"strings"
)

const (
	Extension             = "x-pressprout-operation"
	BasePath              = "/api/v1"
	MaxSpecificationBytes = 4 << 20
	MaxOperations         = 1024
)

type Domain string
type Credential string
type Scope string
type Interaction string
type Effect string
type Precondition string
type Replay string
type Registration string
type Dispatch string
type Readiness string

const (
	CookieSession                 Credential   = "cookie_session"
	CookieOrPersonalKey           Credential   = "cookie_or_personal_key"
	AuthenticationFlow            Credential   = "authentication_flow"
	AnonymousMetadata             Credential   = "anonymous_metadata"
	EditorialBearer               Credential   = "editorial_bearer"
	BaseRegistration              Registration = "base"
	ExternalEditorialRegistration Registration = "external_editorial"
	RemoteMCPRegistration         Registration = "remote_mcp"
	SecurityAdminRegistration     Registration = "security_admin"
	Unsupported                   Readiness    = "unsupported"
	PersonalKey                   Readiness    = "personal_key"
	RemoteOAuth                   Readiness    = "remote_oauth"
)

type MCPRelation struct {
	Transport string `json:"transport"`
	Tool      string `json:"tool"`
	Relation  string `json:"relation"`
}

// Metadata describes verified current mechanisms, not requirements that a new
// adapter can satisfy by trusting this object. Existing services remain policy.
type Metadata struct {
	Version int    `json:"version"`
	Domain  Domain `json:"domain"`
	// Module is the built-in module the operation belongs to; while it is off
	// the route answers 404 module_disabled. Empty for core operations.
	Module           string         `json:"module,omitempty"`
	Credential       Credential     `json:"credential"`
	Scope            Scope          `json:"scope"`
	Interaction      Interaction    `json:"interaction"`
	Effects          []Effect       `json:"effects"`
	Preconditions    []Precondition `json:"preconditions"`
	Replay           Replay         `json:"replay"`
	Registration     Registration   `json:"registration"`
	Dispatch         Dispatch       `json:"dispatch"`
	MachineHTTP      Readiness      `json:"machine_http"`
	AdminMCP         Readiness      `json:"admin_mcp"`
	EditorialMCP     []MCPRelation  `json:"editorial_mcp,omitempty"`
	AdminMCPRelation *MCPRelation   `json:"admin_mcp_relation,omitempty"`
}

type Operation struct {
	ID       string   `json:"id"`
	Method   string   `json:"method"`
	Path     string   `json:"path"`
	Metadata Metadata `json:"metadata"`
}

func (o Operation) Pattern() string { return o.Method + " " + BasePath + o.Path }

// Catalog contains no caller identity, resource data, or permission evaluator.
// Lookups return defensive copies; there is no mutable public registration API.
type Catalog struct {
	operations []Operation
	byID       map[string]int
	byRoute    map[string]int
}

func clone(o Operation) Operation {
	o.Metadata.Effects = slices.Clone(o.Metadata.Effects)
	o.Metadata.Preconditions = slices.Clone(o.Metadata.Preconditions)
	o.Metadata.EditorialMCP = slices.Clone(o.Metadata.EditorialMCP)
	if o.Metadata.AdminMCPRelation != nil {
		r := *o.Metadata.AdminMCPRelation
		o.Metadata.AdminMCPRelation = &r
	}
	return o
}
func (c *Catalog) Operations() []Operation {
	if c == nil {
		return nil
	}
	result := make([]Operation, len(c.operations))
	for i, o := range c.operations {
		result[i] = clone(o)
	}
	return result
}
func (c *Catalog) ByID(id string) (Operation, bool) {
	if c == nil {
		return Operation{}, false
	}
	i, ok := c.byID[id]
	if !ok {
		return Operation{}, false
	}
	return clone(c.operations[i]), true
}
func (c *Catalog) ByRoute(pattern string) (Operation, bool) {
	if c == nil {
		return Operation{}, false
	}
	i, ok := c.byRoute[pattern]
	if !ok {
		return Operation{}, false
	}
	return clone(c.operations[i]), true
}
func AllOptionalRegistrars() []Registration {
	return []Registration{ExternalEditorialRegistration, RemoteMCPRegistration, SecurityAdminRegistration}
}

// ValidateRegistrations compares an exact configured registration set. This is
// not runtime feature availability: a registered handler can still refuse use.
func (c *Catalog) ValidateRegistrations(patterns []string, optional []Registration) error {
	if c == nil {
		return errors.New("missing operation catalog")
	}
	enabled := map[Registration]bool{BaseRegistration: true}
	for _, r := range optional {
		if !oneOf(string(r), "external_editorial", "remote_mcp", "security_admin") || enabled[r] {
			return errors.New("invalid registration profile")
		}
		enabled[r] = true
	}
	seen := map[string]bool{}
	for _, pattern := range patterns {
		if seen[pattern] {
			return fmt.Errorf("duplicate registered operation %s", pattern)
		}
		seen[pattern] = true
		i, ok := c.byRoute[pattern]
		if !ok {
			return fmt.Errorf("unclassified registered operation %s", pattern)
		}
		if !enabled[c.operations[i].Metadata.Registration] {
			return fmt.Errorf("operation registered outside configured registrar: %s", pattern)
		}
	}
	for _, o := range c.operations {
		if enabled[o.Metadata.Registration] && !seen[o.Pattern()] {
			return fmt.Errorf("missing registered operation %s", o.Pattern())
		}
	}
	return nil
}

var idPattern = regexp.MustCompile("^[A-Za-z][A-Za-z0-9]{0,127}$")
var segmentPattern = regexp.MustCompile("^[A-Za-z0-9_.-]+$")
var variablePattern = regexp.MustCompile("^[A-Za-z][A-Za-z0-9_]{0,63}$")

func validPath(path string) bool {
	if len(path) < 2 || len(path) > 512 || !strings.HasPrefix(path, "/") || strings.HasSuffix(path, "/") {
		return false
	}
	names := map[string]bool{}
	for _, part := range strings.Split(path[1:], "/") {
		if strings.HasPrefix(part, "{") && strings.HasSuffix(part, "}") {
			name := part[1 : len(part)-1]
			if !variablePattern.MatchString(name) || names[name] {
				return false
			}
			names[name] = true
		} else if !segmentPattern.MatchString(part) || part == "." || part == ".." {
			return false
		}
	}
	return true
}
func oneOf(value string, allowed ...string) bool { return slices.Contains(allowed, value) }
func distinct[T ~string](values []T, max int, valid func(string) bool) bool {
	if values == nil || len(values) > max {
		return false
	}
	seen := map[T]bool{}
	for _, value := range values {
		if seen[value] || !valid(string(value)) {
			return false
		}
		seen[value] = true
	}
	return true
}
func validateMetadata(m Metadata) error {
	if m.Version != 1 || !oneOf(string(m.Domain), "system", "identity", "connections", "content", "seo", "ai", "forms", "users", "roles", "schemas", "settings", "navigation", "network", "themes", "modules", "comments", "quality", "reviews", "taxonomy", "media", "downloads", "mail", "analytics", "measurement", "consent", "security", "redirects", "backups", "imports", "exports", "diagnostics", "patterns", "search") {
		return errors.New("invalid operation version or domain")
	}
	if m.Module != "" && !builtinmodules.Known(m.Module) {
		return errors.New("unknown built-in module")
	}
	if !oneOf(string(m.Credential), "cookie_session", "cookie_or_personal_key", "authentication_flow", "anonymous_metadata", "editorial_bearer") ||
		!oneOf(string(m.Scope), "none", "self", "site", "editorial", "article", "user", "type", "fields", "locale", "media", "download", "taxonomy", "navigation", "network", "module", "connection", "job", "theme", "security_app", "form") ||
		!oneOf(string(m.Interaction), "business", "self_account", "human_proof", "authentication_protocol", "transfer", "embedded_application", "delegated_editorial", "discovery") ||
		!oneOf(string(m.Replay), "read_again", "conditional_version", "request_id_receipt", "domain_receipt", "one_time_protocol", "no_general_guarantee") ||
		!oneOf(string(m.Registration), "base", "external_editorial", "remote_mcp", "security_admin") ||
		!oneOf(string(m.Dispatch), "direct", "module_command", "module_action", "reference_action", "import_job_action", "embedded_security", "schedule_action", "schema_import", "syndication_action", "ip_rule_action") ||
		!oneOf(string(m.MachineHTTP), "unsupported", "personal_key") || !oneOf(string(m.AdminMCP), "unsupported", "remote_oauth") {
		return errors.New("unknown operation classification or readiness")
	}
	if (m.Credential == CookieOrPersonalKey) != (m.MachineHTTP == PersonalKey) {
		return errors.New("personal key readiness requires its explicit credential boundary")
	}
	if len(m.Effects) == 0 || !distinct(m.Effects, 4, func(s string) bool {
		return oneOf(s, "read", "state_write", "publication_write", "credential_write", "proposal_compute", "proposal_write", "external_effect", "job_control", "provider_redirect", "embedded_dispatch")
	}) ||
		!distinct(m.Preconditions, 8, func(s string) bool {
			return oneOf(s, "admin_origin", "if_match", "conditional_if_match", "body_version", "query_version", "saved_revision", "published_revision", "scoped_editorial_grant", "protocol_state", "human_secret", "conditional_human_secret", "review_context", "module_binding")
		}) {
		return errors.New("invalid effect or precondition classification")
	}
	if m.AdminMCPRelation != nil {
		r := m.AdminMCPRelation
		d, ok := machineops.Lookup(r.Tool)
		if m.AdminMCP != RemoteOAuth || m.Credential != CookieOrPersonalKey || m.Registration != BaseRegistration || string(m.Scope) != d.ScopeKind || !oneOf(string(m.Interaction), "business", "transfer") || len(m.EditorialMCP) != 0 || r.Transport != "remote_admin" || r.Relation != "shared_authority" || !ok || d.BindingKind != "per_call" || !oneOf(d.Domain, "analytics", "discussion", "settings", "media", "content", "navigation", "schemas", "modules", "seo", "reviews", "taxonomy", "forms", "roles", "redirects", "users", "diagnostics") {
			return errors.New("remote admin relation requires exact shared operation authority")
		}
		return nil
	}
	if m.AdminMCP == RemoteOAuth {
		if m.Credential != CookieOrPersonalKey || m.Registration != BaseRegistration || m.Scope != "article" || m.Interaction != "business" || len(m.EditorialMCP) != 1 || m.EditorialMCP[0].Transport != "remote_editorial" || m.EditorialMCP[0].Relation != "shared_authority" || !oneOf(m.EditorialMCP[0].Tool, "get_saved_article", "save_draft", "list_article_revisions", "get_article_revision") {
			return errors.New("remote OAuth readiness requires the reviewed shared article authority")
		}
		return nil
	}
	if len(m.EditorialMCP) > 0 && (m.Credential != EditorialBearer || m.Registration != ExternalEditorialRegistration || m.Interaction != "delegated_editorial") {
		return errors.New("editorial MCP relation requires the existing delegated editorial boundary")
	}
	if len(m.EditorialMCP) > 3 {
		return errors.New("too many editorial MCP relationships")
	}
	seen := map[string]bool{}
	for _, relation := range m.EditorialMCP {
		key := relation.Transport + "/" + relation.Tool
		if seen[key] || !oneOf(relation.Transport, "local_editorial", "remote_editorial") || !oneOf(relation.Tool, "read_draft", "list_cover_images", "submit_proposal") || !oneOf(relation.Relation, "http_bridge", "related_domain") ||
			relation.Transport == "remote_editorial" && (relation.Tool == "submit_proposal" || relation.Relation != "related_domain") ||
			relation.Transport == "local_editorial" && relation.Relation != "http_bridge" {
			return errors.New("invalid editorial MCP relationship")
		}
		seen[key] = true
	}
	return nil
}

type security []map[string][]string

func validSecurity(raw json.RawMessage, credential Credential) bool {
	var alternatives security
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || jsonv2.Unmarshal(raw, &alternatives) != nil {
		return false
	}
	switch credential {
	case AnonymousMetadata, AuthenticationFlow:
		return len(alternatives) == 0
	case EditorialBearer:
		return len(alternatives) == 1 && len(alternatives[0]) == 1 && alternatives[0]["externalEditorialBearer"] != nil && len(alternatives[0]["externalEditorialBearer"]) == 0
	case CookieSession, CookieOrPersonalKey:
		count := 2
		if credential == CookieOrPersonalKey {
			count = 3
		}
		if len(alternatives) != count {
			return false
		}
		seen := map[string]bool{}
		for _, alternative := range alternatives {
			if len(alternative) != 1 {
				return false
			}
			for name, scopes := range alternative {
				if !(oneOf(name, "session", "loopbackSession") || credential == CookieOrPersonalKey && name == "personalIntegrationBearer") || scopes == nil || len(scopes) != 0 || seen[name] {
					return false
				}
				seen[name] = true
			}
		}
		return len(seen) == count
	default:
		return false
	}
}

func validSecuritySchemes(raw json.RawMessage) bool {
	var schemes map[string]json.RawMessage
	if jsonv2.Unmarshal(raw, &schemes) != nil {
		return false
	}
	for _, expected := range []struct{ name, kind, location, credential, scheme string }{{"session", "apiKey", "cookie", "__Host-pressprout", ""}, {"loopbackSession", "apiKey", "cookie", "pressprout_dev", ""}, {"externalEditorialBearer", "http", "", "", "bearer"}} {
		var definition struct {
			Type   string `json:"type"`
			In     string `json:"in"`
			Name   string `json:"name"`
			Scheme string `json:"scheme"`
		}
		value, ok := schemes[expected.name]
		if !ok || jsonv2.Unmarshal(value, &definition) != nil || definition.Type != expected.kind || definition.In != expected.location || definition.Name != expected.credential || definition.Scheme != expected.scheme {
			return false
		}
	}
	return true
}

func validPersonalKeySecurityScheme(raw json.RawMessage) bool {
	var schemes map[string]json.RawMessage
	if jsonv2.Unmarshal(raw, &schemes) != nil {
		return false
	}
	var scheme struct {
		Type   string `json:"type"`
		Scheme string `json:"scheme"`
		In     string `json:"in"`
		Name   string `json:"name"`
	}
	value, ok := schemes["personalIntegrationBearer"]
	return ok && jsonv2.Unmarshal(value, &scheme) == nil && scheme.Type == "http" && scheme.Scheme == "bearer" && scheme.In == "" && scheme.Name == ""
}

// Parse reads only this CMS's bounded admin OpenAPI projection. It rejects
// ambiguous JSON and closed metadata unknowns without validating or rewriting
// unrelated OpenAPI schemas. Operation identifiers and routes remain exact.
func Parse(raw []byte) (*Catalog, error) {
	if len(raw) == 0 || len(raw) > MaxSpecificationBytes {
		return nil, errors.New("operation specification exceeds bounds")
	}
	var doc struct {
		OpenAPI string `json:"openapi"`
		Servers []struct {
			URL string `json:"url"`
		} `json:"servers"`
		Security   json.RawMessage `json:"security"`
		Components struct {
			SecuritySchemes json.RawMessage `json:"securitySchemes"`
		} `json:"components"`
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if jsonv2.Unmarshal(raw, &doc) != nil || !strings.HasPrefix(doc.OpenAPI, "3.") || len(doc.Servers) != 1 || doc.Servers[0].URL != BasePath || len(doc.Paths) == 0 || len(doc.Paths) > MaxOperations || !validSecuritySchemes(doc.Components.SecuritySchemes) {
		return nil, errors.New("invalid admin operation specification")
	}
	catalog := &Catalog{byID: map[string]int{}, byRoute: map[string]int{}}
	for path, item := range doc.Paths {
		if !validPath(path) {
			return nil, fmt.Errorf("invalid operation path %s", path)
		}
		for method, body := range item {
			if oneOf(method, "parameters", "summary", "description", "servers") || strings.HasPrefix(method, "x-") {
				continue
			}
			if !oneOf(method, "get", "head", "post", "put", "patch", "delete", "options") {
				return nil, fmt.Errorf("unknown operation method %s", method)
			}
			var entry struct {
				ID       string          `json:"operationId"`
				Metadata json.RawMessage `json:"x-pressprout-operation"`
				Security json.RawMessage `json:"security"`
			}
			if jsonv2.Unmarshal(body, &entry) != nil || !idPattern.MatchString(entry.ID) {
				return nil, errors.New("missing or invalid stable operation ID")
			}
			var metadata Metadata
			if len(entry.Metadata) == 0 || jsonv2.Unmarshal(entry.Metadata, &metadata, jsonv2.RejectUnknownMembers(true)) != nil {
				return nil, fmt.Errorf("missing or ambiguous classification for %s", entry.ID)
			}
			if err := validateMetadata(metadata); err != nil {
				return nil, fmt.Errorf("%s: %w", entry.ID, err)
			}
			effective := entry.Security
			if len(effective) == 0 {
				effective = doc.Security
			}
			if !validSecurity(effective, metadata.Credential) {
				return nil, fmt.Errorf("credential classification disagrees with OpenAPI for %s", entry.ID)
			}
			if metadata.Credential == CookieOrPersonalKey {
				if reviewedSharedTool(entry.ID, method, path) == "" && reviewedAdminTool(entry.ID, method, path) == "" || !validPersonalKeySecurityScheme(doc.Components.SecuritySchemes) {
					return nil, errors.New("personal key adapter is not an explicitly reviewed operation")
				}
			}
			if metadata.AdminMCP == RemoteOAuth {
				tool := reviewedSharedTool(entry.ID, method, path)
				if metadata.AdminMCPRelation != nil {
					tool = reviewedAdminTool(entry.ID, method, path)
					if tool == "" || metadata.AdminMCPRelation.Tool != tool {
						return nil, errors.New("remote admin adapter is not an exact reviewed operation")
					}
				} else if tool == "" || metadata.EditorialMCP[0].Tool != tool {
					return nil, errors.New("remote OAuth adapter is not an explicitly reviewed shared operation")
				}
			}
			operation := Operation{ID: entry.ID, Method: strings.ToUpper(method), Path: path, Metadata: metadata}
			if _, found := catalog.byID[entry.ID]; found {
				return nil, fmt.Errorf("duplicate operation ID %s", entry.ID)
			}
			if len(catalog.operations) >= MaxOperations {
				return nil, errors.New("too many operations")
			}
			catalog.byID[entry.ID] = len(catalog.operations)
			catalog.operations = append(catalog.operations, operation)
		}
	}
	if len(catalog.operations) == 0 {
		return nil, errors.New("empty operation catalog")
	}
	sort.Slice(catalog.operations, func(i, j int) bool { return catalog.operations[i].ID < catalog.operations[j].ID })
	for i, o := range catalog.operations {
		catalog.byID[o.ID] = i
		catalog.byRoute[o.Pattern()] = i
	}
	return catalog, nil
}

func reviewedSharedTool(id, method, path string) string {
	switch {
	case id == "article" && method == "get" && path == "/content/{id}":
		return "get_saved_article"
	case id == "save" && method == "put" && path == "/content/{id}":
		return "save_draft"
	case id == "listRevisions" && method == "get" && path == "/content/{id}/revisions":
		return "list_article_revisions"
	case id == "getRevision" && method == "get" && path == "/content/{id}/revisions/{revision}":
		return "get_article_revision"
	default:
		return ""
	}
}

func reviewedAdminTool(id, method, path string) string {
	// Preserve the published native upsert name; delegated POST permits creation only.
	if id == "deleteTaxonomyTermLocalization" && strings.ToUpper(method) == "DELETE" && path == "/taxonomy/terms/{id}" {
		return "deleteTaxonomyTerm"
	}
	if id == "saveTaxonomyTerm" && strings.ToUpper(method) == "POST" && path == "/taxonomy/terms" {
		return "createTaxonomyTerm"
	}
	for _, route := range machineops.PerCallRoutes() {
		if id == route.ID && strings.ToUpper(method) == route.Method && route.Pattern == route.Method+" "+BasePath+path {
			return route.Tool
		}
	}
	return ""
}
