// Package docbundle validates portable, release-specific documentation.
// Review statuses are author declarations, not proof of language or factual quality.
package docbundle

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"pressprout/internal/apiversion"
	"pressprout/internal/i18n"
)

const (
	Format         = "pressprout.documentation"
	Version        = 1
	MaxBundleBytes = 64 << 20
	MaxBodyBytes   = 256 << 10
	MaxTopics      = 1000
)

// Mode chooses whether partial authoring or a complete declared release is required.
type Mode int

const (
	Draft Mode = iota
	ReleaseReady
)

type Status string

const (
	DraftStatus        Status = "draft"
	TechnicallyChecked Status = "technically-checked"
	LanguageReviewed   Status = "language-reviewed"
	Approved           Status = "approved"
)

// Bundle has no self-digest. Fingerprint identifies its canonical bytes externally.
// SourceCommit identifies the software source, while DocsRevision tracks corrections.
type Bundle struct {
	Format          string    `json:"format"`
	Version         int       `json:"version"`
	SoftwareRelease string    `json:"software_release"`
	DocsRevision    int64     `json:"docs_revision"`
	SourceCommit    string    `json:"source_commit"`
	RequiredLocales []string  `json:"required_locales"`
	Topics          []Topic   `json:"topics"`
	Editions        []Edition `json:"editions"`
}

// Topic pins the facts packet expected by every independently authored edition.
type Topic struct {
	ID          string `json:"id"`
	FactsSHA256 string `json:"facts_sha256"`
}

// Edition belongs to the translation group (SoftwareRelease, TopicID). Its body
// structure and authored block IDs need not match any other locale. Body IDs are
// portable document occurrences, never live site, content or media identities.
type Edition struct {
	TopicID     string          `json:"topic_id"`
	Locale      string          `json:"locale"`
	Title       string          `json:"title"`
	Body        json.RawMessage `json:"body"`
	FactsSHA256 string          `json:"facts_sha256"`
	Status      Status          `json:"status"`
}

var (
	topicPattern  = regexp.MustCompile(`^[a-z][a-z0-9]*([.-][a-z0-9]+)*$`)
	commitPattern = regexp.MustCompile(`^[a-f0-9]{40}$`)
	digestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// SupportedLocales returns the host's shipped public catalog languages. It does
// not infer that an edition exists or that its prose has been reviewed.
func SupportedLocales() []string { return i18n.Public.Locales() }

// Decode strictly reads one bounded bundle and validates it for draft authoring.
// Duplicate and unknown members, including nested native body members, fail.
func Decode(raw []byte) (Bundle, error) {
	if len(raw) == 0 || len(raw) > MaxBundleBytes {
		return Bundle{}, errors.New("documentation bundle exceeds its size bound or is empty")
	}
	var bundle Bundle
	if err := jsonv2.Unmarshal(raw, &bundle, jsonv2.RejectUnknownMembers(true)); err != nil {
		return Bundle{}, fmt.Errorf("decode documentation bundle: %w", err)
	}
	if err := Validate(bundle, Draft); err != nil {
		return Bundle{}, err
	}
	return bundle, nil
}

// ValidSoftwareRelease recognizes the existing stable release or development identity.
func ValidSoftwareRelease(value string) bool {
	return value == "next" || strings.HasPrefix(value, "v") && apiversion.Valid(strings.TrimPrefix(value, "v"))
}

// ValidTopicID recognizes a bounded portable documentation topic identity.
func ValidTopicID(value string) bool { return len(value) <= 96 && topicPattern.MatchString(value) }

// Validate checks portable data, facts pins and declared review status. ReleaseReady
// requires every topic in every currently shipped language to be declared approved.
// Neither mode independently verifies the truth of facts or the quality of prose.
func Validate(bundle Bundle, mode Mode) error {
	if mode != Draft && mode != ReleaseReady {
		return errors.New("unknown documentation validation mode")
	}
	if bundle.Format != Format || bundle.Version != Version {
		return errors.New("expected a version 1 pressprout.documentation bundle")
	}
	if !ValidSoftwareRelease(bundle.SoftwareRelease) {
		return errors.New("software_release must be next or a stable vMAJOR.MINOR.PATCH release")
	}
	if bundle.DocsRevision < 1 || !commitPattern.MatchString(bundle.SourceCommit) {
		return errors.New("expected a positive docs_revision and exact lowercase 40-hex source_commit")
	}
	supported := SupportedLocales()
	if len(bundle.RequiredLocales) == 0 || len(bundle.RequiredLocales) > len(supported) {
		return errors.New("required_locales must contain a bounded nonempty language inventory")
	}
	locales := make(map[string]bool, len(bundle.RequiredLocales))
	for _, locale := range bundle.RequiredLocales {
		tag, err := i18n.ParseLocale(locale)
		if err != nil || tag.String() != locale || !slices.Contains(supported, locale) || locales[locale] {
			return fmt.Errorf("required_locales: unsupported, noncanonical or repeated locale %q", locale)
		}
		locales[locale] = true
	}
	if mode == ReleaseReady && len(locales) != len(supported) {
		return errors.New("release-ready documentation must require every shipped host language")
	}
	if len(bundle.Topics) == 0 || len(bundle.Topics) > MaxTopics {
		return fmt.Errorf("topics must contain 1 through %d records", MaxTopics)
	}
	topics := make(map[string]string, len(bundle.Topics))
	for _, topic := range bundle.Topics {
		if !ValidTopicID(topic.ID) || !digestPattern.MatchString(topic.FactsSHA256) || topics[topic.ID] != "" {
			return fmt.Errorf("invalid or repeated documentation topic %q or facts digest", topic.ID)
		}
		topics[topic.ID] = topic.FactsSHA256
	}
	if bundle.Editions == nil || len(bundle.Editions) > len(topics)*len(locales) {
		return errors.New("editions must be an array bounded by the declared topic/language inventory")
	}
	seen := make(map[string]bool, len(bundle.Editions))
	totalBytes := 0
	for index, edition := range bundle.Editions {
		key := edition.TopicID + "/" + edition.Locale
		facts, exists := topics[edition.TopicID]
		if !exists || !locales[edition.Locale] || seen[key] {
			return fmt.Errorf("editions[%d]: undeclared or repeated topic/locale %q", index, key)
		}
		seen[key] = true
		if edition.FactsSHA256 != facts {
			return fmt.Errorf("edition %s: facts_sha256 does not match the topic facts", key)
		}
		if !utf8.ValidString(edition.Title) || len(edition.Title) == 0 || len(edition.Title) > 1024 || strings.TrimSpace(edition.Title) != edition.Title || strings.ContainsFunc(edition.Title, unicode.IsControl) {
			return fmt.Errorf("edition %s: title must be one nonempty plain-text line up to 1024 bytes", key)
		}
		switch edition.Status {
		case DraftStatus, TechnicallyChecked, LanguageReviewed, Approved:
		default:
			return fmt.Errorf("edition %s: unsupported review status", key)
		}
		if mode == ReleaseReady && edition.Status != Approved {
			return fmt.Errorf("edition %s: release-ready requires declared approved status", key)
		}
		totalBytes += len(edition.Body) + len(edition.Title)
		if totalBytes > MaxBundleBytes {
			return errors.New("documentation edition data exceeds the bundle size bound")
		}
		if err := validateBody(edition.Body); err != nil {
			return fmt.Errorf("edition %s body: %w", key, err)
		}
	}
	if mode == ReleaseReady {
		for _, topic := range bundle.Topics {
			for _, locale := range bundle.RequiredLocales {
				if !seen[topic.ID+"/"+locale] {
					return fmt.Errorf("release-ready documentation is missing %s/%s", topic.ID, locale)
				}
			}
		}
	}
	return nil
}

// CanonicalJSON sorts unordered inventories without changing the caller's data or
// authored block/list order. JSON object member order and whitespace are immaterial.
// Numeric literals retain their exact representation, avoiding floating-point loss.
func CanonicalJSON(bundle Bundle, mode Mode) ([]byte, error) {
	if err := Validate(bundle, mode); err != nil {
		return nil, err
	}
	bundle.RequiredLocales = slices.Sorted(slices.Values(bundle.RequiredLocales))
	bundle.Topics = slices.Clone(bundle.Topics)
	slices.SortFunc(bundle.Topics, func(a, b Topic) int { return cmp.Compare(a.ID, b.ID) })
	bundle.Editions = slices.Clone(bundle.Editions)
	slices.SortFunc(bundle.Editions, func(a, b Edition) int {
		if order := cmp.Compare(a.TopicID, b.TopicID); order != 0 {
			return order
		}
		return cmp.Compare(a.Locale, b.Locale)
	})
	raw, err := jsonv2.Marshal(bundle)
	if err != nil {
		return nil, err
	}
	canonical := jsontext.Value(raw)
	if err := canonical.Canonicalize(jsontext.CanonicalizeRawInts(false), jsontext.CanonicalizeRawFloats(false)); err != nil {
		return nil, err
	}
	if len(canonical) > MaxBundleBytes {
		return nil, errors.New("canonical documentation bundle exceeds its size bound")
	}
	return canonical, nil
}

// Fingerprint returns the lowercase SHA-256 of CanonicalJSON, without a newline.
func Fingerprint(bundle Bundle, mode Mode) (string, error) {
	raw, err := CanonicalJSON(bundle, mode)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]), nil
}
