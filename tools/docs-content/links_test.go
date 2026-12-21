package main

import (
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Check the inline cross-document links used by the repository guides. Ignore
// fenced examples and match GitHub's punctuation and duplicate heading rules.
func TestGuideLinks(t *testing.T) {
	root := filepath.Join("..", "..")
	type document struct {
		anchors map[string]bool
		links   []string
	}
	docs := map[string]document{}
	heading := regexp.MustCompile(`^#{1,6}\s+(.+)$`)
	label := regexp.MustCompile(`\[([^]]+)\]\([^)]+\)`)
	punctuation := regexp.MustCompile(`[^\p{L}\p{N}\p{M} _-]`)
	explicit := regexp.MustCompile(`<a (?:name|id)="([^"]+)"`)
	link := regexp.MustCompile(`\]\(([^#)\s:]+\.md#[^)\s]+)\)`)
	read := func(path string) {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		doc := document{anchors: map[string]bool{}}
		var fence string
		for _, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSpace(line)
			if fence != "" {
				if line == fence {
					fence = ""
				}
				continue
			}
			if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
				fence = line[:3]
				continue
			}
			if m := heading.FindStringSubmatch(line); m != nil {
				text := label.ReplaceAllString(m[1], "$1")
				base := strings.ReplaceAll(punctuation.ReplaceAllString(strings.ToLower(text), ""), " ", "-")
				id := base
				for n := 1; doc.anchors[id]; n++ {
					id = base + "-" + strconv.Itoa(n)
				}
				doc.anchors[id] = true
			}
			for _, m := range explicit.FindAllStringSubmatch(line, -1) {
				doc.anchors[m[1]] = true
			}
			for _, m := range link.FindAllStringSubmatch(line, -1) {
				doc.links = append(doc.links, m[1])
			}
		}
		docs[path] = doc
	}
	read(filepath.Join(root, "README.md"))
	err := filepath.WalkDir(filepath.Join(root, "docs"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && filepath.Ext(path) == ".md" {
			read(path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for path, doc := range docs {
		for _, link := range doc.links {
			u, err := url.Parse(link)
			if err != nil || !docs[filepath.Join(filepath.Dir(path), u.Path)].anchors[u.Fragment] {
				t.Errorf("%s: unresolved link %s", path, link)
			}
		}
	}
}
