package docpackages

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/docbundle"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func fixture() Options {
	topicField := uuid.MustParse("77581858-3294-46ef-8e20-c21e6a9258d1")
	releaseField := uuid.MustParse("77581858-3294-46ef-8e20-c21e6a9258d2")
	facts := strings.Repeat("a", 64)
	body := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"00000000-0000-4000-8000-000000000001","type":"core.paragraph","version":1,"attrs":{"text":"Independent text"}}]}`)
	return Options{
		SourceID: uuid.MustParse("77581858-3294-46ef-8e20-c21e6a9258d3"), Topic: "documentation.authoring", AnchorLocale: "en", Phase: "anchor",
		Schema: storage.SchemaEnvelope{Format: "pressprout.schema", Version: 1, SourceSchemaVersion: 1, Definition: storage.TypeDefinition{SiteID: uuid.MustParse("77581858-3294-46ef-8e20-c21e6a9258d4"), TypeID: uuid.MustParse("77581858-3294-46ef-8e20-c21e6a9258d5"), Namespace: "site", Key: "documentation", Label: "Documentation", Fields: []storage.FieldDefinition{
			{ID: topicField, Key: "topic_id", Kind: "text", Required: true, TranslationPolicy: storage.TranslationShared, MaxLength: 120},
			{ID: releaseField, Key: "software_release", Kind: "text", Required: true, TranslationPolicy: storage.TranslationShared, MaxLength: 64},
			{ID: uuid.MustParse("77581858-3294-46ef-8e20-c21e6a9258d6"), Key: "summary", Kind: "text"},
		}}},
		Bundle: docbundle.Bundle{Format: docbundle.Format, Version: docbundle.Version, SoftwareRelease: "next", DocsRevision: 10, SourceCommit: strings.Repeat("b", 40), RequiredLocales: []string{"en", "uk", "fr"}, Topics: []docbundle.Topic{{ID: "documentation.authoring", FactsSHA256: facts}}, Editions: []docbundle.Edition{
			{TopicID: "documentation.authoring", Locale: "en", Title: "English", Body: body, FactsSHA256: facts, Status: docbundle.DraftStatus},
			{TopicID: "documentation.authoring", Locale: "uk", Title: "Українська", Body: body, FactsSHA256: facts, Status: docbundle.DraftStatus},
			{TopicID: "documentation.authoring", Locale: "fr", Title: "Français", Body: body, FactsSHA256: facts, Status: docbundle.DraftStatus},
		}},
	}
}

func TestAnchorAndSelectedEditionPackages(t *testing.T) {
	in := fixture()
	anchor, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(anchor.Package.Entries) != 1 || len(anchor.Targets) != 1 {
		t.Fatal("wrong anchor count")
	}
	entry := anchor.Package.Entries[0]
	if entry.ContentID != EntryID(in.SourceID, "next", in.Topic, "en") || entry.Revision != 10 || entry.Locale != "en" || entry.Document.Assignments == nil || len(entry.Document.Values) != 2 || anchor.Targets[0].TranslationSource != nil {
		t.Fatal("invalid anchor package")
	}
	if !bytes.Equal(entry.Document.Body, in.Bundle.Editions[0].Body) {
		t.Fatal("authored body changed")
	}
	schemaBytes, err := json.Marshal(in.Schema.Definition.Fields)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(schemaBytes)
	if entry.SchemaDigest != hex.EncodeToString(sum[:]) {
		t.Fatal("schema digest differs from native field encoding")
	}
	oldIDs := []uuid.UUID{entry.Document.Values[0].ID, entry.Document.Values[1].ID}
	in.Bundle.DocsRevision++
	corrected, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if corrected.Package.Entries[0].ContentID != entry.ContentID || corrected.Package.Entries[0].Revision != 11 || corrected.Package.Entries[0].Document.Values[0].ID != oldIDs[0] || corrected.Package.Entries[0].Document.Values[1].ID != oldIDs[1] {
		t.Fatal("correction changed source or value identities")
	}
	in.Phase = "editions"
	in.Locales = []string{"uk"}
	in.AnchorReceipt = &storage.ContentPromotionReceipt{Fingerprint: strings.Repeat("c", 64), Entries: []storage.ContentPromotionDraft{{SourceContentID: entry.ContentID, ContentID: uuid.MustParse("77581858-3294-46ef-8e20-c21e6a9258d7"), Revision: 2, Version: 4}}}
	translated, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(translated.Package.Entries) != 1 || translated.Package.Entries[0].Locale != "uk" || len(translated.Package.Entries[0].Document.Values) != 0 {
		t.Fatal("locale subset or translated-only payload is wrong")
	}
	target := translated.Targets[0]
	if target.TranslationSource == nil || target.TranslationSource.ContentID != in.AnchorReceipt.Entries[0].ContentID || target.TranslationSource.Revision != 2 || target.TranslationSource.Version != 4 {
		t.Fatal("target omitted anchor receipt precondition")
	}
	raw, targets, err := Encode(translated)
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(raw) || !json.Valid(targets) || bytes.Contains(raw, []byte(`"source_site_id"`)) {
		t.Fatal("invalid typed repository output")
	}
}

func TestRejectsAmbiguousOrUnsupportedInputs(t *testing.T) {
	for name, change := range map[string]func(*Options){
		"zero source":          func(in *Options) { in.SourceID = uuid.Nil },
		"missing anchor":       func(in *Options) { in.AnchorLocale = "de" },
		"unknown phase":        func(in *Options) { in.Phase = "unknown" },
		"extra required field": func(in *Options) { in.Schema.Definition.Fields[2].Required = true },
		"wrong shared policy":  func(in *Options) { in.Schema.Definition.Fields[0].TranslationPolicy = "translated" },
		"conditional metadata": func(in *Options) {
			in.Schema.Definition.Fields[0].Conditions = `[[{"field_id":"77581858-3294-46ef-8e20-c21e6a9258d2","operator":"==empty"}]]`
		},
		"draft release gate":      func(in *Options) { in.ReleaseReady = true },
		"receipt on anchor":       func(in *Options) { in.AnchorReceipt = &storage.ContentPromotionReceipt{} },
		"edition without receipt": func(in *Options) { in.Phase = "editions" },
		"unknown selected locale": func(in *Options) {
			in.Phase = "editions"
			in.Locales = []string{"uk", "de"}
			in.AnchorReceipt = &storage.ContentPromotionReceipt{Fingerprint: strings.Repeat("c", 64), Entries: []storage.ContentPromotionDraft{{SourceContentID: EntryID(in.SourceID, "next", in.Topic, "en"), ContentID: uuid.New(), Revision: 1, Version: 1}}}
		},
		"repeated selected locale": func(in *Options) {
			in.Phase = "editions"
			in.Locales = []string{"uk", "uk"}
			in.AnchorReceipt = &storage.ContentPromotionReceipt{Fingerprint: strings.Repeat("c", 64), Entries: []storage.ContentPromotionDraft{{SourceContentID: EntryID(in.SourceID, "next", in.Topic, "en"), ContentID: uuid.New(), Revision: 1, Version: 1}}}
		},
		"wrong receipt": func(in *Options) {
			in.Phase = "editions"
			in.AnchorReceipt = &storage.ContentPromotionReceipt{Fingerprint: strings.Repeat("c", 64), Entries: []storage.ContentPromotionDraft{{SourceContentID: uuid.New(), ContentID: uuid.New(), Revision: 1, Version: 1}}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			in := fixture()
			change(&in)
			if _, err := Build(in); err == nil {
				t.Fatal("unexpected acceptance")
			}
		})
	}
}

// Exercise full source-directory loading and topic packaging against a
// self-contained fixture directory without depending on a checked-in corpus.
func writeTestSourceCorpus(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, sub := range []string{"facts", filepath.Join("locales", "en")} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	factsJSON := `{"format":"pressprout.documentation-facts","version":1,"topic_id":"documentation.authoring","facts":[{"id":"save-draft","statement":"Save a draft before publication.","evidence":[{"path":"docs/publishing.md","locator":"Publishing"}]}]}`
	factsPath := filepath.Join(dir, "facts", "documentation.authoring.json")
	if err := os.WriteFile(factsPath, []byte(factsJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	pin, err := docbundle.FactsFingerprint([]byte(factsJSON), "documentation.authoring")
	if err != nil {
		t.Fatal(err)
	}
	editionJSON := `{"topic_id":"documentation.authoring","locale":"en","title":"Author documentation","facts_sha256":"` + pin + `","status":"draft","body":{"format":"pressprout.blocks","version":1,"blocks":[{"id":"019ab080-0000-7000-8000-000000000001","type":"core.paragraph","version":1,"attrs":{"text":"Save a draft before publication."}}]}}`
	if err := os.WriteFile(filepath.Join(dir, "locales", "en", "documentation.authoring.json"), []byte(editionJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	catalogJSON := `{"format":"pressprout.documentation-source","version":1,"software_release":"next","docs_revision":1,"required_locales":["en"],"topics":[{"id":"documentation.authoring","facts":"facts/documentation.authoring.json","editions":[{"locale":"en","file":"locales/en/documentation.authoring.json"}]}]}`
	if err := os.WriteFile(filepath.Join(dir, "catalog.json"), []byte(catalogJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestCheckedInCorpusCanBePackagedByTopic(t *testing.T) {
	sourceDir := writeTestSourceCorpus(t)
	bundle, err := docbundle.LoadSource(sourceDir, docbundle.Draft, strings.Repeat("b", 40))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join("..", "..", "examples", "content-types", "documentation", "schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema storage.SchemaEnvelope
	if err = json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	// A live schema export supplies a destination site ID. The source example
	// is a portable new-type artifact and deliberately does not.
	schema.Definition.SiteID = uuid.MustParse("77581858-3294-46ef-8e20-c21e6a9258d4")
	source := uuid.MustParse("77581858-3294-46ef-8e20-c21e6a9258d3")
	seen := make(map[uuid.UUID]bool)
	others := make(map[string]int)
	authored := make(map[string][]byte, len(bundle.Editions))
	for _, e := range bundle.Editions {
		authored[e.TopicID+"/"+e.Locale] = e.Body
		if e.Locale != "en" {
			others[e.TopicID]++
		}
	}
	for _, topic := range bundle.Topics {
		in := Options{SourceID: source, Schema: schema, Bundle: bundle, Topic: topic.ID, AnchorLocale: "en", Phase: "anchor"}
		anchor, err := Build(in)
		if err != nil {
			t.Fatalf("%s anchor: %v", topic.ID, err)
		}
		anchorEntry := anchor.Package.Entries[0]
		seen[anchorEntry.ContentID] = true
		if !bytes.Equal(anchorEntry.Document.Body, authored[topic.ID+"/en"]) {
			t.Fatal("anchor body changed")
		}
		if others[topic.ID] == 0 {
			continue
		}
		in.Phase = "editions"
		in.AnchorReceipt = &storage.ContentPromotionReceipt{Fingerprint: strings.Repeat("c", 64), Entries: []storage.ContentPromotionDraft{{SourceContentID: anchorEntry.ContentID, ContentID: uuid.New(), Revision: 1, Version: 1}}}
		other, err := Build(in)
		if err != nil {
			t.Fatalf("%s editions: %v", topic.ID, err)
		}
		for _, entry := range other.Package.Entries {
			if seen[entry.ContentID] || !bytes.Equal(entry.Document.Body, authored[topic.ID+"/"+entry.Locale]) {
				t.Fatal("duplicate edition identity or changed authored body")
			}
			seen[entry.ContentID] = true
		}
	}
	if len(seen) != len(bundle.Editions) {
		t.Fatalf("preserved %d of %d editions", len(seen), len(bundle.Editions))
	}
}
