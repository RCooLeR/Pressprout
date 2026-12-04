package docbundle

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const sourceFactsFixture = `{"format":"pressprout.documentation-facts","version":1,"topic_id":"get-started.first-article","facts":[{"id":"save-first","statement":"Saving a draft does not publish it.","evidence":[{"path":"internal/storage/publication.go","locator":"Publish"}]}]}`

// An independently specified canonical representation makes the expected pin
// explicit; fixture generation does not call the production facts decoder.
const canonicalFactsFixture = `{"facts":[{"evidence":[{"locator":"Publish","path":"internal/storage/publication.go"}],"id":"save-first","statement":"Saving a draft does not publish it."}],"format":"pressprout.documentation-facts","topic_id":"get-started.first-article","version":1}`

func sourceFactsPin() string {
	sum := sha256.Sum256([]byte(canonicalFactsFixture))
	return hex.EncodeToString(sum[:])
}

func writeSourceFixtureFile(t *testing.T, dir, name string, raw []byte) {
	t.Helper()
	file := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func writeSourceCatalog(t *testing.T, dir string, catalog sourceCatalog) {
	t.Helper()
	raw, err := json.Marshal(catalog)
	if err != nil {
		t.Fatal(err)
	}
	writeSourceFixtureFile(t, dir, "catalog.json", raw)
}

func sourceFixture(t *testing.T, complete bool) (string, sourceCatalog) {
	t.Helper()
	dir := t.TempDir()
	locales := []string{"en", "uk"}
	if complete {
		locales = SupportedLocales()
	}
	topic := sourceTopic{ID: "get-started.first-article", Facts: "facts/first-article.json", Editions: []sourceEdition{}}
	writeSourceFixtureFile(t, dir, topic.Facts, []byte(sourceFactsFixture))
	for _, locale := range locales {
		entry := sourceEdition{Locale: locale, File: "locales/" + locale + "/first-article.json"}
		edition := draftBundle().Editions[0]
		edition.Locale, edition.FactsSHA256, edition.Status = locale, sourceFactsPin(), Approved
		if locale == "uk" {
			edition.Title, edition.Body = "Перший допис", json.RawMessage(richBody)
		}
		raw, err := json.Marshal(edition)
		if err != nil {
			t.Fatal(err)
		}
		writeSourceFixtureFile(t, dir, entry.File, raw)
		topic.Editions = append(topic.Editions, entry)
	}
	catalog := sourceCatalog{
		Format: SourceFormat, Version: Version, SoftwareRelease: "v0.1.0", DocsRevision: 1,
		RequiredLocales: locales, Topics: []sourceTopic{topic},
	}
	writeSourceCatalog(t, dir, catalog)
	return dir, catalog
}

func loadSourceFixture(t *testing.T, dir string, mode Mode) Bundle {
	t.Helper()
	bundle, err := LoadSource(dir, mode, strings.Repeat("b", 40))
	if err != nil {
		t.Fatal(err)
	}
	return bundle
}

func TestFactsFingerprintAuthoringContract(t *testing.T) {
	raw := []byte(sourceFactsFixture)
	before := bytes.Clone(raw)
	digest, err := FactsFingerprint(raw, "get-started.first-article")
	if err != nil || digest != sourceFactsPin() || !bytes.Equal(raw, before) {
		t.Fatalf("authoring facts fingerprint differs or mutated its input: %q %v", digest, err)
	}
	for name, raw := range map[string][]byte{
		"empty":              {},
		"size bound":         bytes.Repeat([]byte(" "), MaxFactsBytes+1),
		"empty facts":        []byte(`{"format":"pressprout.documentation-facts","version":1,"topic_id":"get-started.first-article","facts":[]}`),
		"duplicate fact":     []byte(strings.Replace(sourceFactsFixture, `"facts":[`, `"facts":[{"id":"save-first","statement":"Another statement.","evidence":[{"path":"README.md","locator":"Introduction"}]},`, 1)),
		"duplicate evidence": []byte(strings.Replace(sourceFactsFixture, `"evidence":[`, `"evidence":[{"path":"internal/storage/publication.go","locator":"Publish"},`, 1)),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := FactsFingerprint(raw, "get-started.first-article"); err == nil {
				t.Fatal("accepted invalid standalone authoring facts")
			}
		})
	}
	if _, err := FactsFingerprint(before, "../topic"); err == nil {
		t.Fatal("standalone facts helper accepted an invalid topic identity")
	}
}

func TestLoadSourceCanonicalFactsAndIndependentEditions(t *testing.T) {
	dir, catalog := sourceFixture(t, false)
	bundle := loadSourceFixture(t, dir, Draft)
	if bundle.Topics[0].FactsSHA256 != sourceFactsPin() || len(bundle.Editions) != 2 || bytes.Equal(bundle.Editions[0].Body, bundle.Editions[1].Body) {
		t.Fatalf("assembled facts or independently authored editions differ: %+v", bundle.Topics)
	}
	first, err := CanonicalJSON(bundle, Draft)
	if err != nil {
		t.Fatal(err)
	}
	writeSourceFixtureFile(t, dir, catalog.Topics[0].Facts, []byte("\n"+canonicalFactsFixture+"\n"))
	// JSON member order/whitespace in facts is not an editorial change.
	other, err := CanonicalJSON(loadSourceFixture(t, dir, Draft), Draft)
	if err != nil || !bytes.Equal(first, other) {
		t.Fatalf("equivalent facts changed the assembled bundle: %v", err)
	}
	// A new software snapshot changes bundle provenance, not the topic facts pin.
	newCommit, err := LoadSource(dir, Draft, strings.Repeat("c", 40))
	if err != nil || newCommit.SourceCommit == bundle.SourceCommit || newCommit.Topics[0] != bundle.Topics[0] {
		t.Fatalf("source commit incorrectly invalidated fact ownership: %v", err)
	}
}

func TestLoadSourceReleaseMatrixAndDraftInventory(t *testing.T) {
	dir, _ := sourceFixture(t, true)
	bundle := loadSourceFixture(t, dir, ReleaseReady)
	if len(bundle.Editions) != len(SupportedLocales()) {
		t.Fatal("release did not contain every shipped language")
	}
	dir, catalog := sourceFixture(t, false)
	// An unlisted draft can have stale facts without entering the release.
	writeSourceFixtureFile(t, dir, "locales/uk/first-article.json", []byte(`{"facts_sha256":"obsolete"}`))
	catalog.RequiredLocales = []string{"en"}
	catalog.Topics[0].Editions = catalog.Topics[0].Editions[:1]
	writeSourceCatalog(t, dir, catalog)
	if bundle := loadSourceFixture(t, dir, ReleaseReady); len(bundle.Editions) != 1 || bundle.Editions[0].Locale != "en" {
		t.Fatal("expected only the declared English edition")
	}
	catalog.SoftwareRelease = "next"
	catalog.Topics[0].Editions = []sourceEdition{}
	writeSourceCatalog(t, dir, catalog)
	if bundle := loadSourceFixture(t, dir, Draft); len(bundle.Editions) != 0 || bundle.Topics[0].FactsSHA256 != sourceFactsPin() {
		t.Fatal("a facts-only draft inventory was not preserved")
	}
	dir, catalog = sourceFixture(t, true)
	catalog.Topics[0].Editions = catalog.Topics[0].Editions[1:]
	writeSourceCatalog(t, dir, catalog)
	if _, err := LoadSource(dir, ReleaseReady, strings.Repeat("b", 40)); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("missing release edition was accepted: %v", err)
	}
}

func TestLoadSourceNeverRepinsStaleEditions(t *testing.T) {
	dir, catalog := sourceFixture(t, false)
	file := catalog.Topics[0].Editions[0].File
	before, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(file)))
	if err != nil {
		t.Fatal(err)
	}
	writeSourceFixtureFile(t, dir, catalog.Topics[0].Facts, []byte(strings.Replace(sourceFactsFixture, "Saving a draft", "Saving an article draft", 1)))
	bundle, err := LoadSource(dir, Draft, strings.Repeat("b", 40))
	if err == nil || !strings.Contains(err.Error(), "stale facts_sha256") || !reflect.DeepEqual(bundle, Bundle{}) {
		t.Fatalf("stale prose was accepted or a partial bundle escaped: %v", err)
	}
	after, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(file)))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("assembler changed the authored edition's facts pin")
	}
}

func TestLoadSourceStrictCatalogAndFacts(t *testing.T) {
	for name, mutate := range map[string]func(string) string{
		"duplicate member": func(s string) string { return strings.Replace(s, `"version":1`, `"version":1,"version":1`, 1) },
		"unknown member":   func(s string) string { return strings.Replace(s, `"version":1`, `"version":1,"extra":true`, 1) },
		"self commit": func(s string) string {
			return strings.Replace(s, `"version":1`, `"version":1,"source_commit":"`+strings.Repeat("b", 40)+`"`, 1)
		},
		"trailing object": func(s string) string { return s + " {}" },
		"case alias":      func(s string) string { return strings.Replace(s, `"version":1`, `"Version":1`, 1) },
	} {
		for _, target := range []string{"catalog.json", "facts/first-article.json"} {
			t.Run(name+"/"+target, func(t *testing.T) {
				dir, _ := sourceFixture(t, false)
				raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(target)))
				if err != nil {
					t.Fatal(err)
				}
				writeSourceFixtureFile(t, dir, target, []byte(mutate(string(raw))))
				if _, err := LoadSource(dir, Draft, strings.Repeat("b", 40)); err == nil {
					t.Fatal("accepted ambiguous or unsupported source JSON")
				}
			})
		}
	}
	for name, raw := range map[string]string{
		"topic mismatch":    strings.Replace(sourceFactsFixture, "get-started.first-article", "different.topic", 1),
		"no facts":          `{"format":"pressprout.documentation-facts","version":1,"topic_id":"get-started.first-article","facts":[]}`,
		"empty statement":   strings.Replace(sourceFactsFixture, "Saving a draft does not publish it.", "", 1),
		"empty locator":     strings.Replace(sourceFactsFixture, `"locator":"Publish"`, `"locator":""`, 1),
		"escaping evidence": strings.Replace(sourceFactsFixture, "internal/storage/publication.go", "../publication.go", 1),
		"unknown evidence":  strings.Replace(sourceFactsFixture, `"locator":"Publish"`, `"locator":"Publish","execute":true`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			dir, _ := sourceFixture(t, false)
			writeSourceFixtureFile(t, dir, "facts/first-article.json", []byte(raw))
			if _, err := LoadSource(dir, Draft, strings.Repeat("b", 40)); err == nil {
				t.Fatal("accepted invalid topic facts")
			}
		})
	}
}

func TestLoadSourceCatalogReferences(t *testing.T) {
	tests := map[string]func(*sourceCatalog){
		"duplicate topic":  func(c *sourceCatalog) { c.Topics = append(c.Topics, c.Topics[0]) },
		"duplicate locale": func(c *sourceCatalog) { c.Topics[0].Editions[1].Locale = "en" },
		"unknown locale":   func(c *sourceCatalog) { c.Topics[0].Editions[1].Locale = "fr" },
		"null editions":    func(c *sourceCatalog) { c.Topics[0].Editions = nil },
		"duplicate file":   func(c *sourceCatalog) { c.Topics[0].Editions[0].File = c.Topics[0].Facts },
		"case alias":       func(c *sourceCatalog) { c.Topics[0].Editions[0].File = "FACTS/first-article.json" },
		"missing file":     func(c *sourceCatalog) { c.Topics[0].Editions[0].File = "locales/en/missing.json" },
		"catalog reuse":    func(c *sourceCatalog) { c.Topics[0].Facts = "catalog.json" },
	}
	for _, invalid := range []string{"../outside.json", "/outside.json", "C:/outside.json", `facts\first-article.json`, "facts//first-article.json", "facts/./first-article.json", "facts/a/../first-article.json", "facts/NUL.json", "facts/COM1.json", "facts./first-article.json", "facts/a.json:stream", "facts/a.JSON"} {
		tests[invalid] = func(c *sourceCatalog) { c.Topics[0].Facts = invalid }
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			dir, catalog := sourceFixture(t, false)
			mutate(&catalog)
			writeSourceCatalog(t, dir, catalog)
			if _, err := LoadSource(dir, Draft, strings.Repeat("b", 40)); err == nil {
				t.Fatal("accepted invalid source reference")
			}
		})
	}
}

func TestLoadSourceEditionIdentityAndStrictBody(t *testing.T) {
	for name, mutate := range map[string]func(string) string{
		"locale mismatch": func(s string) string { return strings.Replace(s, `"locale":"en"`, `"locale":"uk"`, 1) },
		"topic mismatch":  func(s string) string { return strings.Replace(s, "get-started.first-article", "other.topic", 1) },
		"unknown field": func(s string) string {
			return strings.Replace(s, `"locale":"en"`, `"locale":"en","path":"/injected"`, 1)
		},
		"opaque block":    func(s string) string { return strings.Replace(s, "core.paragraph", "example.unknown", 1) },
		"duplicate attrs": func(s string) string { return strings.Replace(s, `"text":`, `"text":"ambiguous","text":`, 1) },
	} {
		t.Run(name, func(t *testing.T) {
			dir, catalog := sourceFixture(t, false)
			file := catalog.Topics[0].Editions[0].File
			raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(file)))
			if err != nil {
				t.Fatal(err)
			}
			writeSourceFixtureFile(t, dir, file, []byte(mutate(string(raw))))
			if _, err := LoadSource(dir, Draft, strings.Repeat("b", 40)); err == nil {
				t.Fatal("accepted conflicting edition identity or unsupported native content")
			}
		})
	}
}

func TestLoadSourceBounds(t *testing.T) {
	for name, size := range map[string]int{"catalog.json": MaxSourceCatalogBytes + 1, "facts/first-article.json": MaxFactsBytes + 1, "locales/en/first-article.json": MaxEditionBytes + 1} {
		t.Run(name, func(t *testing.T) {
			dir, _ := sourceFixture(t, false)
			writeSourceFixtureFile(t, dir, name, bytes.Repeat([]byte(" "), size))
			if _, err := LoadSource(dir, Draft, strings.Repeat("b", 40)); err == nil {
				t.Fatal("accepted an oversized source file")
			}
		})
	}
	t.Run("aggregate", func(t *testing.T) {
		dir := t.TempDir()
		writeSourceFixtureFile(t, dir, "first.json", []byte("{}"))
		writeSourceFixtureFile(t, dir, "second.json", []byte("{}"))
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		loader := sourceLoader{root: root, remaining: 3}
		if _, err := loader.read("first.json", 100); err != nil {
			t.Fatal(err)
		}
		if _, err := loader.read("second.json", 100); err == nil {
			t.Fatal("individual limits bypassed the shared source budget")
		}
	})
	t.Run("file inventory", func(t *testing.T) {
		dir, catalog := sourceFixture(t, true)
		catalog.Topics = nil
		for index := 0; index < 150; index++ {
			topic := sourceTopic{ID: fmt.Sprintf("topic-%d", index), Facts: fmt.Sprintf("facts/%d.json", index), Editions: []sourceEdition{}}
			for _, locale := range catalog.RequiredLocales {
				topic.Editions = append(topic.Editions, sourceEdition{Locale: locale, File: fmt.Sprintf("locales/%s/%d.json", locale, index)})
			}
			catalog.Topics = append(catalog.Topics, topic)
		}
		writeSourceCatalog(t, dir, catalog)
		if _, err := LoadSource(dir, Draft, strings.Repeat("b", 40)); err == nil || !strings.Contains(err.Error(), "file limit") {
			t.Fatalf("unbounded source inventory or file access before inventory preflight: %v", err)
		}
	})
}

func TestLoadSourceRejectsFileAliases(t *testing.T) {
	for _, kind := range []string{"catalog symlink", "facts symlink", "directory symlink", "escaping directory", "root symlink", "hard link", "directory file"} {
		t.Run(kind, func(t *testing.T) {
			dir, catalog := sourceFixture(t, false)
			link := func(target, name string) {
				t.Helper()
				if err := os.Symlink(target, name); err != nil {
					t.Skipf("symbolic links unavailable on this host: %v", err)
				}
			}
			switch kind {
			case "catalog symlink":
				if err := os.Rename(filepath.Join(dir, "catalog.json"), filepath.Join(dir, "actual.json")); err != nil {
					t.Fatal(err)
				}
				link("actual.json", filepath.Join(dir, "catalog.json"))
			case "facts symlink":
				name := filepath.Join(dir, "facts", "first-article.json")
				if err := os.Rename(name, filepath.Join(dir, "facts", "actual.json")); err != nil {
					t.Fatal(err)
				}
				link("actual.json", name)
			case "directory symlink", "escaping directory":
				if err := os.Rename(filepath.Join(dir, "facts"), filepath.Join(dir, "actual-facts")); err != nil {
					t.Fatal(err)
				}
				target := "actual-facts"
				if kind == "escaping directory" {
					target = t.TempDir()
				}
				link(target, filepath.Join(dir, "facts"))
			case "root symlink":
				alias := filepath.Join(t.TempDir(), "alias")
				link(dir, alias)
				dir = alias + string(filepath.Separator)
			case "hard link":
				alias := filepath.Join(dir, "facts", "alias.json")
				if err := os.Link(filepath.Join(dir, "facts", "first-article.json"), alias); err != nil {
					t.Skipf("hard links unavailable on this host: %v", err)
				}
				catalog.Topics[0].Editions[0].File = "facts/alias.json"
				writeSourceCatalog(t, dir, catalog)
			case "directory file":
				if err := os.Mkdir(filepath.Join(dir, "facts", "directory.json"), 0700); err != nil {
					t.Fatal(err)
				}
				catalog.Topics[0].Facts = "facts/directory.json"
				writeSourceCatalog(t, dir, catalog)
			}
			_, err := LoadSource(dir, Draft, strings.Repeat("b", 40))
			if err == nil {
				t.Fatal("accepted a file/directory alias or nonregular source")
			}
			if kind == "hard link" && !strings.Contains(err.Error(), "aliases") {
				t.Fatalf("hardlink identity was not rejected before decoding: %v", err)
			}
		})
	}
}

func TestLoadSourceRejectsInvalidBuildInputs(t *testing.T) {
	for _, commit := range []string{"", "abcdef1", strings.Repeat("A", 40)} {
		if _, err := LoadSource("does-not-exist", Draft, commit); err == nil || !strings.Contains(err.Error(), "source commit") {
			t.Fatalf("invalid commit reached filesystem access: %v", err)
		}
	}
	if _, err := LoadSource("does-not-exist", Mode(99), strings.Repeat("b", 40)); err == nil || !strings.Contains(err.Error(), "mode") {
		t.Fatalf("unknown validation mode reached filesystem access: %v", err)
	}
}
