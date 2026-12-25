package rendering

import (
	"fmt"
	"html/template"
	"maps"
	"regexp"
	"slices"
	"strings"
	"text/template/parse"
)

const (
	partPrefix              = "partials/"
	maxThemePartials        = 64
	maxThemePartialBytes    = 64 << 10
	maxComposedPartialBytes = 16 << 20
)

var partialNamePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}\.html$`)
var flexiblePartialKey = regexp.MustCompile(`^[a-z0-9_][a-z0-9_-]{0,63}$`)

// IsPartialName reports whether a filename is a supported shared partial.
func IsPartialName(name string) bool {
	return partialNamePattern.MatchString(name) || flexiblePartialLayout(name) != ""
}

func flexiblePartialLayout(name string) string {
	key, prefixed := strings.CutPrefix(name, "layout-")
	key, suffixed := strings.CutSuffix(key, ".html")
	if prefixed && suffixed && flexiblePartialKey.MatchString(key) {
		return key
	}
	return ""
}

type sharedPartial struct {
	tree       *parse.Tree
	references []string
	size       int
}

type sharedPartials map[string]sharedPartial

func parsePartials(sources map[string]string, funcs template.FuncMap) (sharedPartials, error) {
	if len(sources) > maxThemePartials {
		return nil, fmt.Errorf("theme exceeds %d shared partials", maxThemePartials)
	}
	partials := make(sharedPartials, len(sources))
	for _, base := range slices.Sorted(maps.Keys(sources)) {
		source := sources[base]
		if !IsPartialName(base) || len(source) > maxThemePartialBytes {
			return nil, fmt.Errorf("invalid shared partial %q", base)
		}
		name := partPrefix + base
		t, err := template.New(name).Funcs(funcs).Parse(source)
		if err != nil {
			return nil, err
		}
		// Each file owns one logical name. Overrides replace a whole file
		// during inheritance, so parse order cannot change ownership.
		if len(t.Templates()) != 1 || t.Tree == nil {
			return nil, fmt.Errorf("shared partial %q must define only its own template", name)
		}
		partials[name] = sharedPartial{tree: t.Tree, references: inspectTemplate(t.Tree.Root).calls, size: len(source)}
	}
	checked := make(sharedPartials, len(partials))
	visiting := make(map[string]bool)
	for _, name := range slices.Sorted(maps.Keys(partials)) {
		if err := partials.collect(name, checked, visiting); err != nil {
			return nil, err
		}
	}
	return partials, nil
}

func (p sharedPartials) collect(name string, selected sharedPartials, visiting map[string]bool) error {
	if _, ok := selected[name]; ok {
		return nil
	}
	if visiting[name] {
		return fmt.Errorf("shared partial recursion at %q", name)
	}
	part, ok := p[name]
	if !ok {
		return fmt.Errorf("missing shared partial %q", name)
	}
	visiting[name] = true
	for _, ref := range part.references {
		if err := p.collect(ref, selected, visiting); err != nil {
			return fmt.Errorf("shared partial %q: %w", name, err)
		}
	}
	delete(visiting, name)
	selected[name] = part
	return nil
}

func (p sharedPartials) compose(t *template.Template, remaining *int) error {
	selected := make(sharedPartials)
	visiting := make(map[string]bool)
	for _, entry := range t.Templates() {
		if _, exists := p[entry.Name()]; exists {
			return fmt.Errorf("entry %q cannot replace shared partial %q", t.Name(), entry.Name())
		}
		for _, ref := range inspectTemplate(entry.Tree.Root).calls {
			if strings.HasPrefix(ref, partPrefix) && t.Lookup(ref) == nil {
				if err := p.collect(ref, selected, visiting); err != nil {
					return fmt.Errorf("entry %q: %w", t.Name(), err)
				}
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(selected)) {
		part := selected[name]
		*remaining -= part.size
		if *remaining < 0 {
			return fmt.Errorf("composed shared partials exceed %d bytes", maxComposedPartialBytes)
		}
		// Contextual URL and HTML escaping rewrites parse trees. Each entry
		// needs a copy because the same partial can appear in different contexts.
		if _, err := t.AddParseTree(name, part.tree.Copy()); err != nil {
			return err
		}
	}
	return nil
}

// reachable follows template calls from the executed root, including calls
// through definitions in the entry file. Composing an entry also validates
// its unused definitions, which do not contribute to its dependencies.
func (p sharedPartials) reachable(t *template.Template) templateUsage {
	var usage templateUsage
	visited := make(map[string]bool)
	var walk func(string)
	walk = func(name string) {
		if visited[name] {
			return
		}
		visited[name] = true
		if _, shared := p[name]; shared {
			usage.dependencies = append(usage.dependencies, name)
		}
		if candidate := t.Lookup(name); candidate != nil && candidate.Tree != nil {
			syntax := inspectTemplate(candidate.Tree.Root)
			usage.breadcrumbs = usage.breadcrumbs || syntax.breadcrumbs
			usage.queries = usage.queries || syntax.queries
			for _, call := range syntax.calls {
				walk(call)
			}
		}
	}
	walk(t.Name())
	return usage
}

type templateUsage struct {
	dependencies []string
	breadcrumbs  bool
	queries      bool
}

type templateSyntax struct {
	calls       []string
	breadcrumbs bool
	queries     bool
}

func inspectTemplate(root parse.Node) templateSyntax {
	var syntax templateSyntax
	var visit func(parse.Node)
	branch := func(node parse.BranchNode) {
		visit(node.Pipe)
		visit(node.List)
		visit(node.ElseList)
	}
	visit = func(node parse.Node) {
		switch node := node.(type) {
		case *parse.TemplateNode:
			syntax.calls = append(syntax.calls, node.Name)
			visit(node.Pipe)
		case *parse.ListNode:
			if node != nil {
				for _, child := range node.Nodes {
					visit(child)
				}
			}
		case *parse.IfNode:
			branch(node.BranchNode)
		case *parse.RangeNode:
			branch(node.BranchNode)
		case *parse.WithNode:
			branch(node.BranchNode)
		case *parse.ActionNode:
			visit(node.Pipe)
		case *parse.PipeNode:
			if node != nil {
				for _, command := range node.Cmds {
					visit(command)
				}
			}
		case *parse.CommandNode:
			for _, arg := range node.Args {
				visit(arg)
			}
		case *parse.IdentifierNode:
			syntax.breadcrumbs = syntax.breadcrumbs || node.Ident == breadcrumbHelper
		case *parse.FieldNode:
			if len(node.Ident) > 0 && node.Ident[0] == "Query" {
				syntax.queries = true
			}
		case *parse.VariableNode:
			if len(node.Ident) > 1 && node.Ident[1] == "Query" {
				syntax.queries = true
			}
		case *parse.ChainNode:
			if len(node.Field) > 0 && node.Field[0] == "Query" {
				syntax.queries = true
			}
			visit(node.Node)
		}
	}
	visit(root)
	return syntax
}
