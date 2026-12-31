package storage

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestStorageWritesUseIssuerHelpers guards the Step 1b invariant that every
// storage write reachable from the desk API or Remote MCP runs through
// writeOnce, writeDraft, or runWriteWithoutCommitRetry so proveIssuer executes
// inside the transaction before commit.
func TestStorageWritesUseIssuerHelpers(t *testing.T) {
	// Every direct s.db.ExecContext / s.db.Exec / s.db.Begin / non-ReadOnly
	// s.db.BeginTx in internal/storage must appear here with a reason.
	type exception struct {
		reason          string
		allowFromServer bool
		lockingRead     bool
	}
	allowed := map[string]exception{
		// The three transaction helpers that call proveIssuer before commit.
		"writeOnce":                  {reason: "core write transaction helper", allowFromServer: true},
		"writeDraft":                 {reason: "draft revision transaction helper", allowFromServer: true},
		"runWriteWithoutCommitRetry": {reason: "non-retrying write transaction helper", allowFromServer: true},

		// Read-only locking snapshot (FOR SHARE cannot run in ReadOnly: true on Postgres).
		"ModuleAdminStates":          {reason: "read-only snapshot that locks module grant with FOR SHARE", allowFromServer: true},
		"ModuleAdminStatesWithGrant": {reason: "read-only snapshot that locks module grant with FOR SHARE", allowFromServer: true},

		// Public preview snapshots share the Agents module row lock.
		"PreviewPage":              {reason: "read-only preview snapshot with FOR SHARE Agents module lock", allowFromServer: true, lockingRead: true},
		"PreviewFeaturedRendition": {reason: "read-only preview image snapshot with FOR SHARE Agents module lock", allowFromServer: true, lockingRead: true},

		// Special Case C: sign-out and post-outcome bookkeeping must succeed without re-proving.
		"RevokeUserSession":    {reason: "Special Case C: sign-out deletes own session", allowFromServer: true},
		"RevokeOwnUserSession": {reason: "Special Case C: sign-out deletes own session", allowFromServer: true},
		"RecordPersonalKeyUse": {reason: "Special Case C: throttled post-use last_used_at update", allowFromServer: true},
		"FinishAgentRequest":   {reason: "Special Case C: records already-completed request outcome", allowFromServer: true},
		"noteAgentUse":         {reason: "Special Case C: throttled post-use last_used_at update", allowFromServer: true},

		// Pre-session sign-in and public download audit.
		"ConsumeFederatedAttempt": {reason: "pre-session federated sign-in nonce consumption", allowFromServer: true},
		"RecordDownloadResult":    {reason: "public download audit completion outside desk auth", allowFromServer: true},

		// CLI, restore, upgrade, and background worker writes not reachable from desk/MCP.
		"PurgeEditorialMCP":            {reason: "CLI/restore cleanup"},
		"RenewImportJob":               {reason: "background import worker lease renewal"},
		"FinishImportJob":              {reason: "background import worker completion"},
		"ObservePrivateBlobs":          {reason: "background media prune"},
		"ForgetPrivateBlobReleases":    {reason: "background media prune"},
		"RestartReferenceUsageRebuild": {reason: "CLI/worker reference usage rebuild"},
		"backfillNewsPublicationDates": {reason: "schema upgrade helper"},
		"runGuardedDDL":                {reason: "schema migration DDL runner"},
		"dropForeignKeyByReference":    {reason: "schema migration FK drop helper"},
		"RestoreIntoEmpty":             {reason: "CLI restore lifecycle"},
		"refreshStatistics":            {reason: "CLI restore lifecycle"},
		"changeRestorePhase":           {reason: "CLI restore lifecycle"},
	}

	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	foundDirect := map[string][]string{}
	execHelperFuncs := map[string]bool{}
	sDBCalls := map[string][]struct {
		callee string
		loc    string
	}{}
	helperCalls := map[string]struct {
		provePos  token.Pos
		commitPos token.Pos
	}{}

	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			fnName := fn.Name.Name
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				// Locking-read exceptions permit BeginTx and query-only work.
				if allowed[fnName].lockingRead {
					switch sel.Sel.Name {
					case "ExecContext", "Exec", "Begin":
						t.Errorf("locking read storage.%s must not execute writes at %s", fnName, fset.Position(call.Pos()))
					}
				}
				if fnName == "writeOnce" || fnName == "writeDraft" || fnName == "runWriteWithoutCommitRetry" {
					info := helperCalls[fnName]
					if sel.Sel.Name == "proveIssuer" && info.provePos == token.NoPos {
						info.provePos = call.Pos()
					}
					if sel.Sel.Name == "Commit" && info.commitPos == token.NoPos {
						info.commitPos = call.Pos()
					}
					helperCalls[fnName] = info
				}
				// Track any helper that executes writes on a passed DB/executor parameter.
				if sel.Sel.Name == "ExecContext" || sel.Sel.Name == "Exec" {
					if id, ok := sel.X.(*ast.Ident); ok && id.Name != "tx" {
						execHelperFuncs[fnName] = true
					}
				}
				// Track calls passing *.db as an argument to another function/method in storage.
				for _, arg := range call.Args {
					if argSel, ok := arg.(*ast.SelectorExpr); ok && argSel.Sel.Name == "db" {
						sDBCalls[fnName] = append(sDBCalls[fnName], struct {
							callee string
							loc    string
						}{callee: sel.Sel.Name, loc: fset.Position(call.Pos()).String()})
					}
				}
				// Check for *.db.ExecContext / Exec / Begin / BeginTx (non-ReadOnly).
				dbSel, ok := sel.X.(*ast.SelectorExpr)
				if !ok || dbSel.Sel.Name != "db" {
					return true
				}
				switch sel.Sel.Name {
				case "ExecContext", "Exec", "Begin":
					pos := fset.Position(call.Pos())
					foundDirect[fnName] = append(foundDirect[fnName], pos.String())
				case "BeginTx":
					if !txOptionsReadOnly(call) {
						pos := fset.Position(call.Pos())
						foundDirect[fnName] = append(foundDirect[fnName], pos.String())
					}
				}
				return true
			})
		}
	}

	// Catch indirect direct-DB writes where a storage method passes s.db to an executor helper.
	for fnName, calls := range sDBCalls {
		for _, c := range calls {
			if execHelperFuncs[c.callee] {
				if allowed[fnName].lockingRead {
					t.Errorf("locking read storage.%s must use query-only helpers at %s (via %s)", fnName, c.loc, c.callee)
				}
				foundDirect[fnName] = append(foundDirect[fnName], c.loc+" (via "+c.callee+")")
			}
		}
	}

	// Verify all three helpers call proveIssuer before tx.Commit().
	for _, helper := range []string{"writeOnce", "writeDraft", "runWriteWithoutCommitRetry"} {
		info := helperCalls[helper]
		if info.provePos == token.NoPos || info.commitPos == token.NoPos || info.provePos >= info.commitPos {
			t.Fatalf("helper %s must call proveIssuer before tx.Commit() (prove=%v commit=%v)", helper, info.provePos, info.commitPos)
		}
	}

	// Fail on any unexpected direct write in internal/storage.
	for fnName, locs := range foundDirect {
		if _, ok := allowed[fnName]; !ok {
			t.Errorf("unlisted direct DB write in storage.%s at %s; use runWrite/writeDraft/runWriteWithoutCommitRetry or document an exception", fnName, strings.Join(locs, ", "))
		}
	}
	// Fail on stale allowlist entries so the list stays accurate.
	for fnName := range allowed {
		if len(foundDirect[fnName]) == 0 {
			t.Errorf("stale exception %q in TestStorageWritesUseIssuerHelpers (no longer makes a direct DB write)", fnName)
		}
	}

	// Build a file-import- and arity-aware call graph starting from httpapi and remotemcp
	// across transitively imported internal/ packages, and verify no CLI/worker/restore-only
	// direct storage write is reachable from httpapi or remotemcp.
	const internalPrefix = "github.com/RCooLeR/Pressprout/internal/"
	internalDir := filepath.Clean("..")
	type nodeKey struct{ pkg, fn string }
	type callSite struct {
		name  string
		arity int
		// imports are the internal/ packages imported by the file containing this call.
		imports map[string]bool
	}
	pkgFuncs := map[string]map[string]int{} // pkg -> fnName -> param count (-1 if variadic or overloaded)
	rawCalls := map[nodeKey][]callSite{}
	roots := []nodeKey{}

	visitedPkgs := map[string]bool{}
	pkgQueue := []string{"httpapi", "remotemcp"}
	for len(pkgQueue) > 0 {
		pkg := pkgQueue[0]
		pkgQueue = pkgQueue[1:]
		if visitedPkgs[pkg] || pkg == "storage" {
			continue
		}
		visitedPkgs[pkg] = true
		pkgFuncs[pkg] = map[string]int{}
		dir := filepath.Join(internalDir, filepath.FromSlash(pkg))
		pkgEntries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read internal/%s: %v", pkg, err)
		}
		for _, entry := range pkgEntries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
			if err != nil {
				t.Fatalf("parse internal/%s/%s: %v", pkg, name, err)
			}
			fileImports := map[string]bool{}
			for _, imp := range file.Imports {
				path, err := strconv.Unquote(imp.Path.Value)
				if err != nil {
					continue
				}
				if rel, ok := strings.CutPrefix(path, internalPrefix); ok {
					fileImports[rel] = true
					if !visitedPkgs[rel] && rel != "storage" {
						pkgQueue = append(pkgQueue, rel)
					}
				}
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				arity := funcParamCount(fn.Type.Params)
				if prev, exists := pkgFuncs[pkg][fn.Name.Name]; exists && prev != arity {
					pkgFuncs[pkg][fn.Name.Name] = -1
				} else {
					pkgFuncs[pkg][fn.Name.Name] = arity
				}
				key := nodeKey{pkg: pkg, fn: fn.Name.Name}
				if pkg == "httpapi" || pkg == "remotemcp" {
					roots = append(roots, key)
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					var callee string
					switch fun := call.Fun.(type) {
					case *ast.Ident:
						callee = fun.Name
					case *ast.SelectorExpr:
						callee = fun.Sel.Name
					default:
						return true
					}
					rawCalls[key] = append(rawCalls[key], callSite{
						name:    callee,
						arity:   len(call.Args),
						imports: fileImports,
					})
					return true
				})
			}
		}
	}

	reachable := map[nodeKey]bool{}
	reachableStorage := map[string]bool{}
	queue := make([]nodeKey, 0, len(roots))
	for _, r := range roots {
		if !reachable[r] {
			reachable[r] = true
			queue = append(queue, r)
		}
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, cs := range rawCalls[cur] {
			if wantArity, ok := pkgFuncs[cur.pkg][cs.name]; ok && (wantArity < 0 || wantArity == cs.arity) {
				next := nodeKey{pkg: cur.pkg, fn: cs.name}
				if !reachable[next] {
					reachable[next] = true
					queue = append(queue, next)
				}
			}
			if !ast.IsExported(cs.name) {
				continue
			}
			for imp := range cs.imports {
				if imp == "storage" {
					reachableStorage[cs.name] = true
					continue
				}
				if wantArity, ok := pkgFuncs[imp][cs.name]; ok && (wantArity < 0 || wantArity == cs.arity) {
					next := nodeKey{pkg: imp, fn: cs.name}
					if !reachable[next] {
						reachable[next] = true
						queue = append(queue, next)
					}
				}
			}
		}
	}

	for fnName, ex := range allowed {
		if !ex.allowFromServer && reachableStorage[fnName] {
			t.Errorf("CLI/worker-only direct write storage.%s (%s) is reachable from httpapi or remotemcp", fnName, ex.reason)
		}
	}
}

func funcParamCount(fields *ast.FieldList) int {
	if fields == nil {
		return 0
	}
	count := 0
	for _, f := range fields.List {
		if _, variadic := f.Type.(*ast.Ellipsis); variadic {
			return -1
		}
		if len(f.Names) == 0 {
			count++
		} else {
			count += len(f.Names)
		}
	}
	return count
}

func txOptionsReadOnly(call *ast.CallExpr) bool {
	if len(call.Args) < 2 {
		return false
	}
	arg := call.Args[1]
	if unary, ok := arg.(*ast.UnaryExpr); ok && unary.Op == token.AND {
		arg = unary.X
	}
	lit, ok := arg.(*ast.CompositeLit)
	if !ok {
		return false
	}
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, ok := kv.Key.(*ast.Ident)
		if !ok || key.Name != "ReadOnly" {
			continue
		}
		val, ok := kv.Value.(*ast.Ident)
		if ok && val.Name == "true" {
			return true
		}
	}
	return false
}
