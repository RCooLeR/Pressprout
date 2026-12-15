package app

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/modules"
)

var (
	// A shell continuation joins its flags to the command; so does a line break inside inline code.
	shellContinuation = regexp.MustCompile(`\\\n[ \t]*`)
	// An invocation starts a line, inline code or a path such as ./pressprout.
	documentedCommand = regexp.MustCompile("(?m)(?:^[ \t>]*|[`( /])pressprout(?:-new|\\.exe)? ([a-z][^`\n|]*)")
	commandWord       = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	flagWord          = regexp.MustCompile(`^--([a-z][a-z0-9-]*)`)
)

// Every command and flag the documentation and the agent skills name must exist. Prose such as
// "pressprout is a CMS" is skipped: its first word is no command.
func TestDocumentedCommandsExist(t *testing.T) {
	registry, err := modules.Compile()
	if err != nil {
		t.Fatal(err)
	}
	root := rootCommand(io.Discard, registry, nil)
	var checked int
	for _, path := range documentationFiles(t) {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := shellContinuation.ReplaceAllString(strings.ReplaceAll(string(body), "\r\n", "\n"), " ")
		for _, match := range documentedCommand.FindAllStringSubmatch(text, -1) {
			words, _, _ := strings.Cut(match[1], "#")
			fields := strings.Fields(words)
			if subcommand(root, fields[0]) == nil {
				continue
			}
			checked++
			if problem := undocumented(root, fields); problem != "" {
				t.Errorf("%s: %q: %s", filepath.ToSlash(path), strings.TrimSpace(words), problem)
			}
		}
	}
	if checked < 100 {
		t.Fatalf("checked only %d commands; the pattern no longer finds them", checked)
	}
}

func undocumented(root *cli.Command, words []string) string {
	command, flags := root, flagNames(root)
	for len(words) > 0 && commandWord.MatchString(words[0]) {
		next := subcommand(command, words[0])
		if next == nil {
			if len(command.Commands) != 0 {
				return "no command " + words[0] + " under " + command.Name
			}
			break
		}
		command, words = next, words[1:]
		flags = append(flags, flagNames(next)...)
	}
	for _, word := range words {
		if flag := flagWord.FindStringSubmatch(strings.TrimLeft(word, "[(")); flag != nil && !slices.Contains(flags, flag[1]) {
			return command.Name + " has no flag --" + flag[1]
		}
	}
	return ""
}

func subcommand(command *cli.Command, name string) *cli.Command {
	for _, candidate := range command.Commands {
		if slices.Contains(candidate.Names(), name) {
			return candidate
		}
	}
	return nil
}

func flagNames(command *cli.Command) []string {
	names := []string{"help", "version"}
	for _, flag := range command.Flags {
		names = append(names, flag.Names()...)
	}
	return names
}

func documentationFiles(t *testing.T) []string {
	t.Helper()
	root := filepath.Join("..", "..")
	files := []string{filepath.Join(root, "README.md")}
	for _, directory := range []string{"docs", "skills"} {
		if err := filepath.WalkDir(filepath.Join(root, directory), func(path string, entry fs.DirEntry, err error) error {
			if err == nil && !entry.IsDir() && filepath.Ext(path) == ".md" {
				files = append(files, path)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	return files
}
