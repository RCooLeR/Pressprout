package remotemcp

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

// A prompt tells the agent which tools to call. Every name it uses must be a
// tool that a fully granted connection lists, or the agent asks for a tool
// that does not exist.
func TestPromptsNameListedTools(t *testing.T) {
	srv := &Server{
		Site:   uuid.New(),
		HostID: uuid.New(),
		Themes: &themes.Repository{},
		Traces: diagnostics.NewStore(16, time.Minute),
		Logs:   diagnostics.NewLogStore(32),
		Cache:  &stubCache{},
	}
	modules := builtinmodules.Everything()
	grant := callerGrant{ActorID: uuid.New(), Account: "admin", Scopes: storage.AgentScopeNames(), Access: storage.AccessFromCapabilities("", storage.AgentScopeNames()), Direct: true}

	known := map[string]bool{}
	var ids []string
	for _, route := range machineops.PerCallRoutes() {
		ids = append(ids, route.ID)
		known[route.Tool] = true
	}
	operations, err := machineops.New(ids)
	if err != nil {
		t.Fatal(err)
	}
	tools := mcp.NewServer(&mcp.Implementation{Name: "pressprout", Version: "1"}, &mcp.ServerOptions{PageSize: 250})
	srv.registerAgentTools(tools, caller{}, operations, true, grant, modules)
	srv.registerEditorialExtraTools(tools, caller{}, grant, modules)
	srv.registerRedirectAnd404Tools(tools, caller{}, grant, modules)
	srv.registerSchemaAndDesignTools(tools, caller{}, grant, true)
	srv.registerSiteConfigTools(tools, caller{}, grant, modules)
	srv.registerOpsTools(tools, caller{}, grant, modules, true)
	for _, tool := range listRegisteredTools(t, tools) {
		known[tool.Name] = true
	}

	prompts := mcp.NewServer(&mcp.Implementation{Name: "pressprout", Version: "1"}, &mcp.ServerOptions{Capabilities: statelessCapabilities()})
	srv.registerPrompts(prompts, grant, known)
	ctx := context.Background()
	ct, st := mcp.NewInMemoryTransports()
	if _, err := prompts.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	list, err := session.ListPrompts(ctx, &mcp.ListPromptsParams{})
	if err != nil || len(list.Prompts) != 5 {
		t.Fatalf("prompts/list: %v, %d prompts", err, len(list.Prompts))
	}

	values := map[string]string{"locale": "en", "topic": "Composting", "content_id": uuid.NewString(), "target_locale": "uk"}
	// snake_case agent tools and camelCase site operations; prompt argument names are not tools.
	toolName := regexp.MustCompile(`\b[a-z]+(?:_[a-z]+)+\b|\b[a-z]+(?:[A-Z][a-z]*)+\b`)
	for _, prompt := range list.Prompts {
		arguments := map[string]string{}
		for _, argument := range prompt.Arguments {
			arguments[argument.Name] = values[argument.Name]
		}
		result, err := session.GetPrompt(ctx, &mcp.GetPromptParams{Name: prompt.Name, Arguments: arguments})
		if err != nil {
			t.Fatalf("prompts/get %s: %v", prompt.Name, err)
		}
		named := 0
		for _, message := range result.Messages {
			text, ok := message.Content.(*mcp.TextContent)
			if !ok {
				t.Fatalf("%s: unexpected content %T", prompt.Name, message.Content)
			}
			for _, name := range toolName.FindAllString(text.Text, -1) {
				if _, argument := values[name]; argument {
					continue
				}
				named++
				if !known[name] {
					t.Errorf("prompt %s names %s, which no connection lists", prompt.Name, name)
				}
			}
		}
		if named == 0 {
			t.Errorf("prompt %s names no tool", prompt.Name)
		}
	}
}
