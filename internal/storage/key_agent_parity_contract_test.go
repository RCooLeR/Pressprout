package storage

import (
	"context"
	"database/sql"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"crypto/sha256"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/machineops"
)

// A personal key and an agent connection of the same administrator that hold the same single
// capability must have the same rights inside every operation: whatever the operation shows or
// changes follows from them. The registry supplies the operations, so a new one is covered without
// a change here. Only the operations in keyUsesOwnerAccess may differ.
func TestKeyAndAgentParityContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	admin := agentContractSession(t, s, "parity-admin", UserGrant{Role: "admin"}, true)
	for _, module := range builtinmodules.All() {
		_, err := s.SetModule(ctx, module.ID, true)
		must(err)
	}
	config, err := s.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("parity configuration")))
	must(err)
	_, err = s.SetAgentSettings(ctx, admin, 0, AgentSettings{ConnectionLifetimeHours: DefaultAgentConnectionHours})
	must(err)
	fixture := agentFixture{config: config, client: "parity-agent"}

	keyAuthority := func(policy PersonalKeyPolicy) EditorialAuthority {
		t.Helper()
		policy.ExpiresAt = s.now().Add(time.Hour)
		issued, err := s.CreatePersonalKey(ctx, admin, "Parity "+strings.Join(policy.Capabilities, " ")+policy.Locale, policy)
		must(err)
		_, digest, err := ParsePersonalKeyCredential(issued.Credential)
		must(err)
		return EditorialAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: admin.ActorID, ExpectedEpoch: admin.ExpectedEpoch,
			KeyID: issued.Key.ID, KeyVersion: issued.Key.Version, KeyDigest: digest}
	}
	// rights returns what the credential may do inside the operation, or why it may not run it.
	rights := func(authority EditorialAuthority, definition machineops.Definition) (Access, error) {
		var access Access
		err := s.runWrite(ctx, func(tx *sql.Tx) error {
			var err error
			if definition.BindingKind == "per_call" {
				access, _, _, _, err = s.lockOperationCredential(ctx, tx, OperationAuthority(authority), definition.ID)
			} else {
				access, _, _, _, err = s.lockEditorialAuthority(ctx, tx, authority)
			}
			return err
		})
		return access, err
	}

	usable := map[string]bool{}
	for _, capability := range capabilityNames(areaCapabilities) {
		key := keyAuthority(PersonalKeyPolicy{Capabilities: []string{capability}})
		pending, browser := fixture.pending(t, ctx, s, capability)
		code, err := fixture.approve(ctx, s, admin, pending, browser, capability)
		must(err)
		agent, _, err := fixture.exchange(ctx, s, pending, code)
		must(err)
		session, err := s.ReadAgentSession(ctx, agent)
		must(err)
		key.Operation = PersonalKeyArticle // the session read needs any operation
		keySession, err := s.ReadPersonalKeyMCPSession(ctx, key)
		must(err)
		if keySession.Operations != session.Operations || !keySession.Access.Equal(session.Access) {
			t.Errorf("%s over MCP: the key is offered %v, the agent %v", capability, keySession.Operations.IDs(), session.Operations.IDs())
		}
		must(s.SetAgentDirectPublication(ctx, admin, session.ConnectionID, true))
		for _, definition := range machineops.Definitions() {
			name := fmt.Sprintf("%s with %s", definition.ID, capability)
			key.Operation = definition.ID
			keyRights, keyErr := rights(key, definition)
			var agentRights Access
			authority, agentErr := agentAuthority(ctx, s, agent, definition)
			if agentErr == nil {
				agentRights, agentErr = rights(authority, definition)
			}
			if (keyErr == nil) != (agentErr == nil) {
				t.Errorf("%s: key %v, agent %v", name, keyErr, agentErr)
				continue
			}
			if keyErr != nil {
				continue
			}
			usable[definition.ID] = true
			reason := keyUsesOwnerAccess[definition.ID]
			if same := keyRights.Equal(agentRights); same != (reason == "") {
				t.Errorf("%s: the key and the agent have the same rights: %t; keyUsesOwnerAccess says %q", name, same, reason)
			}
		}
	}
	for _, definition := range machineops.Definitions() {
		if !usable[definition.ID] {
			t.Errorf("no single capability opens %s, so nothing compared it", definition.ID)
		}
	}
	for operation := range keyUsesOwnerAccess {
		if _, ok := machineops.Lookup(operation); !ok {
			t.Errorf("keyUsesOwnerAccess names %s, which is no operation", operation)
		}
	}

	// A key narrowed to one language brings that limit into every operation, too.
	for _, capability := range capabilityNames((languageCapabilities | capMedia) & areaCapabilities) {
		key := keyAuthority(PersonalKeyPolicy{Capabilities: []string{capability}, Locale: "en"})
		for _, definition := range machineops.Definitions() {
			key.Operation = definition.ID
			access, err := rights(key, definition)
			if err != nil || keyUsesOwnerAccess[definition.ID] != "" {
				continue
			}
			for _, grant := range access.Grants() {
				if grant.AllLocales || !slices.Equal(grant.Locales, []string{"en"}) {
					t.Errorf("%s with %s in one language: %+v", definition.ID, capability, grant)
				}
			}
		}
	}
}

func agentAuthority(ctx context.Context, s *Store, agent RemoteMCPAuthority, definition machineops.Definition) (EditorialAuthority, error) {
	if definition.BindingKind == "per_call" {
		authority, err := s.LookupRemoteMCPOperation(ctx, agent, definition.ID)
		return EditorialAuthority(authority), err
	}
	return s.LookupAgentEditorial(ctx, agent, definition.ID)
}

// The contract above holds for every way to use a key only while no other function turns a key into
// rights. A new one has to narrow them and to be compared as well.
func TestPersonalKeyAuthorityCallers(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var callers []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		src, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range src.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				if call, ok := node.(*ast.CallExpr); ok {
					if target, ok := call.Fun.(*ast.SelectorExpr); ok && target.Sel.Name == "lockPersonalKeyAuthority" {
						callers = append(callers, fn.Name.Name)
					}
				}
				return true
			})
		}
	}
	slices.Sort(callers)
	if want := []string{"lockEditorialAuthority", "lockOperationCredential", "lockPersonalKeyIssuer"}; !slices.Equal(callers, want) {
		t.Fatalf("lockPersonalKeyAuthority is called by %v, want %v", callers, want)
	}
}
