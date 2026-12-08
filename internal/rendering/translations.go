package rendering

import (
	"embed"
	"fmt"
	"io/fs"
	"text/template/parse"

	"github.com/RCooLeR/Pressprout/internal/i18n"
)

// The built-in pages' catalogs, one per BCP 47 tag; adding a language means adding its file.
//
//go:embed locales/*.json
var builtinCatalogs embed.FS

// Built-in pages share this bundle. Installed themes resolve their messages
// from their own versioned catalogs and declared parent chain.
func builtinThemeBundle() (*i18n.Bundle, error) {
	catalogs := make(i18n.Catalogs)
	entries, err := fs.ReadDir(builtinCatalogs, "locales")
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		raw, err := builtinCatalogs.ReadFile("locales/" + entry.Name())
		if err != nil {
			return nil, err
		}
		if err := catalogs.Overlay(entry.Name(), raw); err != nil {
			return nil, err
		}
	}
	return i18n.NewBundle("en", catalogs)
}

// Validate calls even in branches unreachable by the representative fixture.
func checkTranslationCalls(node parse.Node, bundle *i18n.Bundle) error {
	switch node := node.(type) {
	case *parse.ListNode:
		if node != nil {
			for _, child := range node.Nodes {
				if err := checkTranslationCalls(child, bundle); err != nil {
					return err
				}
			}
		}
	case *parse.ActionNode:
		return checkTranslationCalls(node.Pipe, bundle)
	case *parse.TemplateNode:
		return checkTranslationCalls(node.Pipe, bundle)
	case *parse.IfNode:
		return checkTranslationBranch(node.BranchNode, bundle)
	case *parse.RangeNode:
		return checkTranslationBranch(node.BranchNode, bundle)
	case *parse.WithNode:
		return checkTranslationBranch(node.BranchNode, bundle)
	case *parse.PipeNode:
		if node == nil {
			return nil
		}
		for index, command := range node.Cmds {
			if name, ok := command.Args[0].(*parse.IdentifierNode); ok && name.Ident == "t" {
				if len(command.Args) < 3 {
					return fmt.Errorf("t requires a locale and a literal namespaced key")
				}
				key, ok := command.Args[2].(*parse.StringNode)
				if !ok {
					return fmt.Errorf("t requires a literal namespaced key")
				}
				count := len(command.Args) - 3
				if index > 0 {
					count++ // The pipeline value is appended to the explicit arguments.
				}
				if err := bundle.CheckCall(key.Text, count); err != nil {
					return err
				}
			}
			for _, arg := range command.Args {
				if err := checkTranslationCalls(arg, bundle); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func checkTranslationBranch(branch parse.BranchNode, bundle *i18n.Bundle) error {
	for _, node := range []parse.Node{branch.Pipe, branch.List, branch.ElseList} {
		if err := checkTranslationCalls(node, bundle); err != nil {
			return err
		}
	}
	return nil
}
