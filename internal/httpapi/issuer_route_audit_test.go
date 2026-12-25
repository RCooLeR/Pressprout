package httpapi

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestMutatingHTTPRoutesUseAuth verifies via AST inspection that every
// POST, PUT, PATCH, DELETE (or methodless) route registered in internal/httpapi
// goes through API.auth (or formReview, which delegates to API.auth), except
// documented pre-session and bearer-token endpoints.
func TestMutatingHTTPRoutesUseAuth(t *testing.T) {
	allowed := map[string]string{
		"POST /api/v1/session":                        "sign-in runs before a session exists",
		"POST /api/v1/federation/start":               "federated sign-in initiation runs before a session exists",
		"POST /api/v1/account-recovery/request":       "password reset request runs before sign-in",
		"POST /api/v1/account-recovery/reset":         "password reset completion runs before sign-in",
		"POST /api/v1/account-recovery/email/confirm": "recovery email confirmation token runs without desk session",
		"POST /api/v1/external-editorial/proposal":    "external editorial bearer token authenticated endpoint",
	}

	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]*ast.File{}
	consts := map[string]string{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		files[name] = file
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, ident := range vs.Names {
					if i >= len(vs.Values) {
						continue
					}
					if val, ok := evalStringExpr(vs.Values[i], consts); ok {
						consts[ident.Name] = val
					}
				}
			}
		}
	}

	// Confirm formReview delegates to auth so allowing formReview is sound.
	formReviewUsesAuth := false
	seenAllowed := map[string]bool{}
	mutatingCount := 0

	for name, file := range files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			if fn.Name.Name == "formReview" {
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok && isAuthWrapperCall(call, "auth") {
						formReviewUsesAuth = true
					}
					return true
				})
			}
			// Skip the operationMux forwarding helper itself.
			if name == "operations.go" && fn.Name.Name == "HandleFunc" {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "HandleFunc" || len(call.Args) != 2 {
					return true
				}
				pattern, ok := evalStringExpr(call.Args[0], consts)
				if !ok {
					t.Errorf("%s: HandleFunc pattern is not a static string expression", fset.Position(call.Pos()))
					return true
				}
				if strings.HasPrefix(pattern, "GET ") || strings.HasPrefix(pattern, "HEAD ") {
					return true
				}
				mutatingCount++
				if isAuthWrapperCall(call.Args[1], "auth") || isAuthWrapperCall(call.Args[1], "formReview") {
					return true
				}
				if _, ok := allowed[pattern]; ok {
					seenAllowed[pattern] = true
					return true
				}
				t.Errorf("%s: mutating route %q is not registered through auth() or allowlisted", fset.Position(call.Pos()), pattern)
				return true
			})
		}
	}

	if !formReviewUsesAuth {
		t.Fatal("formReview does not wrap auth(); audit assumption broken")
	}
	if mutatingCount < 50 {
		t.Fatalf("expected many mutating routes in internal/httpapi, saw only %d", mutatingCount)
	}
	for pattern := range allowed {
		if !seenAllowed[pattern] {
			t.Errorf("stale allowlisted route %q was not seen in internal/httpapi", pattern)
		}
	}
}

func isAuthWrapperCall(expr ast.Expr, method string) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == method
}

func evalStringExpr(expr ast.Expr, consts map[string]string) (string, bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		v, err := strconv.Unquote(e.Value)
		if err != nil {
			return "", false
		}
		return v, true
	case *ast.Ident:
		v, ok := consts[e.Name]
		return v, ok
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		left, okL := evalStringExpr(e.X, consts)
		right, okR := evalStringExpr(e.Y, consts)
		if !okL || !okR {
			return "", false
		}
		return left + right, true
	default:
		return "", false
	}
}
