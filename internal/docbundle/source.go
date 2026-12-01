package docbundle

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	SourceFormat          = "pressprout.documentation-source"
	FactsFormat           = "pressprout.documentation-facts"
	MaxSourceFiles        = 4096
	MaxSourceBytes        = MaxBundleBytes
	MaxSourceCatalogBytes = 4 << 20
	MaxFactsBytes         = 256 << 10
	MaxEditionBytes       = MaxBodyBytes + 16<<10
)

type sourceCatalog struct {
	Format          string        `json:"format"`
	Version         int           `json:"version"`
	SoftwareRelease string        `json:"software_release"`
	DocsRevision    int64         `json:"docs_revision"`
	RequiredLocales []string      `json:"required_locales"`
	Topics          []sourceTopic `json:"topics"`
}

type sourceTopic struct {
	ID       string          `json:"id"`
	Facts    string          `json:"facts"`
	Editions []sourceEdition `json:"editions"`
}

type sourceEdition struct {
	Locale string `json:"locale"`
	File   string `json:"file"`
}

type topicFacts struct {
	Format  string `json:"format"`
	Version int    `json:"version"`
	TopicID string `json:"topic_id"`
	Facts   []fact `json:"facts"`
}

type fact struct {
	ID        string     `json:"id"`
	Statement string     `json:"statement"`
	Evidence  []evidence `json:"evidence"`
}

type evidence struct {
	Path    string `json:"path"`
	Locator string `json:"locator"`
}

// LoadSource assembles catalog.json and its explicitly listed facts/edition files.
// sourceCommit is an exact software-source declaration supplied by the build,
// avoiding a self-referential commit in checked-in documentation. This function
// does not access Git, verify evidence declarations or approve prose quality.
//
// The source directory should be an immutable snapshot. Only bounded regular
// files beneath its rooted handle are read; symbolic links and aliased file
// references are rejected. No files are changed, and errors return no bundle.
func LoadSource(dir string, mode Mode, sourceCommit string) (Bundle, error) {
	if mode != Draft && mode != ReleaseReady {
		return Bundle{}, errors.New("unknown documentation validation mode")
	}
	if !commitPattern.MatchString(sourceCommit) {
		return Bundle{}, errors.New("source commit must be an exact lowercase 40-hex declaration")
	}
	dir = filepath.Clean(dir)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return Bundle{}, errors.New("documentation source must be a directory without a symbolic-link alias")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Bundle{}, fmt.Errorf("open documentation source: %w", err)
	}
	defer root.Close()
	opened, err := root.Stat(".")
	after, afterErr := os.Lstat(dir)
	if err != nil || afterErr != nil || after.Mode()&os.ModeSymlink != 0 || !os.SameFile(info, opened) || !os.SameFile(info, after) {
		return Bundle{}, errors.New("documentation source directory changed while opening")
	}
	loader := sourceLoader{root: root, remaining: MaxSourceBytes, references: map[string]bool{}}
	if err := loader.claim("catalog.json"); err != nil {
		return Bundle{}, err
	}
	raw, err := loader.read("catalog.json", MaxSourceCatalogBytes)
	if err != nil {
		return Bundle{}, err
	}
	var catalog sourceCatalog
	if err := strict(raw, &catalog); err != nil {
		return Bundle{}, fmt.Errorf("catalog.json: %w", err)
	}
	if catalog.Format != SourceFormat || catalog.Version != Version {
		return Bundle{}, errors.New("expected a version 1 pressprout.documentation-source catalog")
	}
	bundle := Bundle{
		Format: Format, Version: Version, SoftwareRelease: catalog.SoftwareRelease,
		DocsRevision: catalog.DocsRevision, SourceCommit: sourceCommit,
		RequiredLocales: catalog.RequiredLocales, Editions: []Edition{},
	}
	// Validate the inventory before reading topic files. Temporary digests are
	// replaced only for topics; edition facts pins are never altered.
	for _, topic := range catalog.Topics {
		bundle.Topics = append(bundle.Topics, Topic{ID: topic.ID, FactsSHA256: strings.Repeat("0", 64)})
	}
	if err := Validate(bundle, Draft); err != nil {
		return Bundle{}, err
	}
	for _, topic := range catalog.Topics {
		if err := loader.claim(topic.Facts); err != nil {
			return Bundle{}, err
		}
		if topic.Editions == nil || len(topic.Editions) > len(catalog.RequiredLocales) {
			return Bundle{}, fmt.Errorf("topic %s: editions must be an array bounded by required_locales", topic.ID)
		}
		locales := map[string]bool{}
		for _, edition := range topic.Editions {
			if !slices.Contains(catalog.RequiredLocales, edition.Locale) || locales[edition.Locale] {
				return Bundle{}, fmt.Errorf("topic %s: undeclared or repeated edition locale %q", topic.ID, edition.Locale)
			}
			locales[edition.Locale] = true
			if err := loader.claim(edition.File); err != nil {
				return Bundle{}, err
			}
		}
	}
	for index, topic := range catalog.Topics {
		raw, err := loader.read(topic.Facts, MaxFactsBytes)
		if err != nil {
			return Bundle{}, err
		}
		digest, err := FactsFingerprint(raw, topic.ID)
		if err != nil {
			return Bundle{}, fmt.Errorf("facts %s: %w", topic.Facts, err)
		}
		bundle.Topics[index].FactsSHA256 = digest
		for _, entry := range topic.Editions {
			raw, err := loader.read(entry.File, MaxEditionBytes)
			if err != nil {
				return Bundle{}, err
			}
			var edition Edition
			if err := strict(raw, &edition); err != nil {
				return Bundle{}, fmt.Errorf("edition %s: %w", entry.File, err)
			}
			if edition.TopicID != topic.ID || edition.Locale != entry.Locale {
				return Bundle{}, fmt.Errorf("edition %s: topic_id and locale must match the catalog", entry.File)
			}
			if edition.FactsSHA256 != digest {
				return Bundle{}, fmt.Errorf("edition %s: stale facts_sha256; expected %s", entry.File, digest)
			}
			bundle.Editions = append(bundle.Editions, edition)
		}
	}
	// CanonicalJSON also enforces the final encoded bundle bound. Its bytes are
	// discarded here so callers retain the familiar Bundle API and authored order.
	if _, err := CanonicalJSON(bundle, mode); err != nil {
		return Bundle{}, err
	}
	return bundle, nil
}

// FactsFingerprint strictly validates one portable topic facts packet and hashes
// its canonical JSON without changing raw. Evidence paths and locators are
// declarations; this does not verify the repository or the statements' truth.
func FactsFingerprint(raw []byte, topicID string) (string, error) {
	if len(raw) == 0 || len(raw) > MaxFactsBytes || len(topicID) > 96 || !topicPattern.MatchString(topicID) {
		return "", errors.New("expected bounded topic facts JSON and a stable topic ID")
	}
	var packet topicFacts
	if err := strict(raw, &packet); err != nil {
		return "", err
	}
	if packet.Format != FactsFormat || packet.Version != Version || packet.TopicID != topicID || len(packet.Facts) == 0 || len(packet.Facts) > 256 {
		return "", errors.New("expected matching version 1 topic facts with 1 through 256 statements")
	}
	seen := map[string]bool{}
	for _, item := range packet.Facts {
		if len(item.ID) > 96 || !topicPattern.MatchString(item.ID) || seen[item.ID] || !sourceText(item.Statement, 16<<10, true) || len(item.Evidence) == 0 || len(item.Evidence) > 32 {
			return "", errors.New("facts require unique stable IDs, bounded statements and evidence")
		}
		seen[item.ID] = true
		seenEvidence := map[evidence]bool{}
		for _, reference := range item.Evidence {
			if !portableSourcePath(reference.Path) || !sourceText(reference.Locator, 512, false) || seenEvidence[reference] {
				return "", errors.New("fact evidence requires unique relative repository paths and bounded locators")
			}
			seenEvidence[reference] = true
		}
	}
	canonical := jsontext.Value(bytes.Clone(raw))
	if err := canonical.Canonicalize(jsontext.CanonicalizeRawInts(false), jsontext.CanonicalizeRawFloats(false)); err != nil {
		return "", err
	}
	digest := sha256.Sum256(canonical)
	return hex.EncodeToString(digest[:]), nil
}

func sourceText(text string, limit int, multiline bool) bool {
	return utf8.ValidString(text) && text != "" && len(text) <= limit && strings.TrimSpace(text) == text && !strings.ContainsFunc(text, func(r rune) bool {
		return unicode.IsControl(r) && !(multiline && (r == '\n' || r == '\t'))
	})
}

func portableSourcePath(name string) bool {
	if name == "" || len(name) > 512 || !fs.ValidPath(name) || strings.Contains(name, "\\") || len(strings.Split(name, "/")) > 16 {
		return false
	}
	for _, component := range strings.Split(name, "/") {
		if strings.HasSuffix(component, ".") || strings.ContainsFunc(component, func(r rune) bool {
			return r != '.' && r != '-' && r != '_' && !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9')
		}) {
			return false
		}
		base := strings.ToUpper(strings.SplitN(component, ".", 2)[0])
		if base == "CON" || base == "PRN" || base == "AUX" || base == "NUL" || len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '1' && base[3] <= '9' {
			return false
		}
	}
	return true
}

type sourceLoader struct {
	root       *os.Root
	remaining  int
	references map[string]bool
	files      []fs.FileInfo
}

func (loader *sourceLoader) claim(name string) error {
	if !portableSourcePath(name) || path.Ext(name) != ".json" {
		return fmt.Errorf("source reference %q must be a portable relative JSON path", name)
	}
	folded := strings.ToLower(name)
	if loader.references[folded] || len(loader.references) >= MaxSourceFiles {
		return errors.New("documentation source has duplicate/aliased file references or exceeds the file limit")
	}
	loader.references[folded] = true
	return nil
}

func (loader *sourceLoader) read(name string, limit int) ([]byte, error) {
	file, info, err := loader.open(name)
	if err != nil {
		return nil, fmt.Errorf("source %s: %w", name, err)
	}
	defer file.Close()
	for _, previous := range loader.files {
		if os.SameFile(previous, info) {
			return nil, fmt.Errorf("source %s aliases a previously read file", name)
		}
	}
	loader.files = append(loader.files, info)
	limit = min(limit, loader.remaining)
	if info.Size() > int64(limit) {
		return nil, fmt.Errorf("source %s exceeds its file or aggregate byte limit", name)
	}
	raw, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return nil, fmt.Errorf("read source %s: %w", name, err)
	}
	after, err := file.Stat()
	if err != nil || len(raw) > limit || int64(len(raw)) != info.Size() || after.Size() != info.Size() || after.ModTime() != info.ModTime() {
		return nil, fmt.Errorf("source %s changed while reading or exceeds its byte limit", name)
	}
	loader.remaining -= len(raw)
	return raw, nil
}

func (loader *sourceLoader) open(name string) (*os.File, fs.FileInfo, error) {
	current := loader.root
	parts := strings.Split(name, "/")
	for _, component := range parts[:len(parts)-1] {
		info, err := current.Lstat(component)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, nil, errors.New("source path components must be directories without symbolic links")
		}
		next, err := current.OpenRoot(component)
		if err != nil {
			return nil, nil, err
		}
		defer next.Close()
		opened, err := next.Stat(".")
		after, afterErr := current.Lstat(component)
		if err != nil || afterErr != nil || !os.SameFile(info, opened) || !os.SameFile(info, after) || after.Mode()&os.ModeSymlink != 0 {
			return nil, nil, errors.New("source directory component changed while opening")
		}
		current = next
	}
	leaf := parts[len(parts)-1]
	info, err := current.Lstat(leaf)
	if err != nil || !info.Mode().IsRegular() {
		return nil, nil, errors.New("source files must be regular files without symbolic links")
	}
	file, err := current.Open(leaf)
	if err != nil {
		return nil, nil, err
	}
	opened, err := file.Stat()
	after, afterErr := current.Lstat(leaf)
	if err != nil || afterErr != nil || !opened.Mode().IsRegular() || !after.Mode().IsRegular() || !os.SameFile(info, opened) || !os.SameFile(info, after) {
		file.Close()
		return nil, nil, errors.New("source file changed while opening")
	}
	return file, opened, nil
}
