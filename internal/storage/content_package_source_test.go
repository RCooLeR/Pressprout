package storage

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestRepositoryContentPackageWire(t *testing.T) {
	source := uuid.MustParse("50000000-0000-4000-8000-000000000001")
	entry := uuid.MustParse("50000000-0000-4000-8000-000000000002")
	site := uuid.MustParse("50000000-0000-4000-8000-000000000003")
	artifact := ContentPackage{Format: contentPackageFormat, Version: 1, SourceSiteID: source, Entries: []ContentPackageEntry{{ContentPackageSelection: ContentPackageSelection{ContentID: entry, Revision: 1}, Namespace: "contract", TypeKey: "article", Locale: "en", SchemaDigest: strings.Repeat("0", 64), Document: ContentPromotionDocument{Title: "Authored", Body: json.RawMessage("[]")}}}}
	for _, version := range []int{1, 2} {
		artifact.Version = version
		assignment := ""
		if version == 2 {
			artifact.Entries[0].Document.Assignments = &ContentPromotionAssignments{}
			assignment = ",\"assignments\":{}"
		}
		expected := fmt.Sprintf("{\"format\":\"pressprout.content\",\"version\":%d,\"source_site_id\":\"%s\",\"entries\":[{\"content_id\":\"%s\",\"revision\":1,\"namespace\":\"contract\",\"type_key\":\"article\",\"locale\":\"en\",\"schema_digest\":\"%s\",\"document\":{\"title\":\"Authored\",\"slug\":\"\",\"body\":[]%s}}]}", version, source, entry, strings.Repeat("0", 64), assignment)
		raw, err := json.Marshal(artifact)
		if err != nil || string(raw) != expected {
			t.Fatal("valid legacy package bytes changed", err, string(raw))
		}
		var decoded ContentPackage
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatal(err)
		}
		roundtrip, err := json.Marshal(decoded)
		if err != nil || !bytes.Equal(raw, roundtrip) {
			t.Fatal("legacy roundtrip changed bytes", err)
		}

		private := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, ed25519.SeedSize))
		identity := syndicationKey(private.Public().(ed25519.PublicKey))
		update := SyndicationUpdate{Format: syndicationUpdateFormat, Version: 1, SourceSiteID: source, SourceContentID: entry, SourceLocale: "en", Generation: 1, Kind: "update", Package: &artifact, SyndicationKey: identity}
		payload, err := syndicationSigningPayload(update)
		if err != nil {
			t.Fatal(err)
		}
		// The package member here is the literal pre-v3 wire golden above.
		oldEnvelope, _ := json.Marshal(map[string]any{"format": syndicationUpdateFormat, "version": 1, "source_site_id": source, "source_content_id": entry, "source_locale": "en", "generation": 1, "kind": "update", "package": json.RawMessage(expected), "key_id": identity.KeyID, "public_key": identity.PublicKey, "signature": ""})
		canonical := jsontext.Value(oldEnvelope)
		if err := canonical.Canonicalize(jsontext.CanonicalizeRawInts(false), jsontext.CanonicalizeRawFloats(false)); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(payload, canonical) {
			t.Fatal("legacy signed envelope payload changed")
		}
		update.Signature = hex.EncodeToString(ed25519.Sign(private, payload))
		if err := verifySyndicationUpdate(update); err != nil {
			t.Fatal("legacy signed envelope no longer verifies", err)
		}
		if artifact.destinationID(site, entry) != uuid.NewSHA1(site, []byte("content-promotion:"+source.String()+":"+entry.String())) {
			t.Fatal("legacy destination ID changed")
		}
	}
	artifact.Version = 3
	artifact.SourceSiteID = uuid.Nil
	artifact.Source = &ContentPackageSource{Kind: "repository", ID: source}
	raw, err := json.Marshal(artifact)
	if err != nil || bytes.Contains(raw, []byte("source_site_id")) || validateContentPackage(artifact) != nil {
		t.Fatal("valid repository package refused", err)
	}
	if artifact.destinationID(site, entry) == uuid.NewSHA1(site, []byte("content-promotion:"+source.String()+":"+entry.String())) {
		t.Fatal("cross-kind target collision")
	}
	var decoded ContentPackage
	if err := json.Unmarshal(raw, &decoded); err != nil || decoded.Source == nil || decoded.Source.ID != source {
		t.Fatal("repository roundtrip failed", err)
	}

	private := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, ed25519.SeedSize))
	repositoryUpdate := SyndicationUpdate{Format: syndicationUpdateFormat, Version: 1, SourceSiteID: source, SourceContentID: entry, SourceLocale: "en", Generation: 1, Kind: "update", Package: &artifact, SyndicationKey: syndicationKey(private.Public().(ed25519.PublicKey))}
	payload, err := syndicationSigningPayload(repositoryUpdate)
	if err != nil {
		t.Fatal(err)
	}
	repositoryUpdate.Signature = hex.EncodeToString(ed25519.Sign(private, payload))
	if verifySyndicationUpdate(repositoryUpdate) == nil {
		t.Fatal("repository package accepted as signed site syndication")
	}
	valid := string(raw)
	for _, invalid := range []string{
		strings.Replace(valid, "\"version\":3", "\"version\":2", 1),
		strings.Replace(valid, "\"source\":", "\"source_site_id\":null,\"source\":", 1),
		strings.Replace(valid, "\"source\":", "\"source_site_id\":\"00000000-0000-0000-0000-000000000000\",\"source\":", 1),
		strings.Replace(valid, "\"kind\":\"repository\"", "\"kind\":\"site\"", 1),
		strings.Replace(valid, "\"kind\":\"repository\"", "\"kind\":\"repository\",\"kind\":\"repository\"", 1),
		strings.Replace(valid, "\"source\":{", "\"source\":null,\"source\":{", 1),
		strings.Replace(valid, "\"kind\":\"repository\"", "\"extra\":true,\"kind\":\"repository\"", 1),
		strings.Replace(valid, source.String(), uuid.Nil.String(), 1),
		strings.Replace(valid, "\"format\":", "\"extra\":true,\"format\":", 1),
	} {
		if err := json.Unmarshal([]byte(invalid), &decoded); err == nil {
			t.Fatal("ambiguous or malformed identity decoded")
		}
	}
	artifact.Version = 2
	artifact.SourceSiteID = source
	artifact.Source = nil
	raw, _ = json.Marshal(artifact)
	invalid := strings.Replace(string(raw), "\"source_site_id\":", "\"source\":null,\"source_site_id\":", 1)
	if err := json.Unmarshal([]byte(invalid), &decoded); err == nil {
		t.Fatal("legacy explicit source:null accepted")
	}
	link := ContentPromotionLink{SourceSiteID: source, SourceContentID: entry, SourceRevision: 1, ContentID: entry, ContentVersion: 1, CanDetach: true}
	raw, _ = json.Marshal(link)
	expected := fmt.Sprintf("{\"source_site_id\":\"%s\",\"source_content_id\":\"%s\",\"source_revision\":1,\"content_id\":\"%s\",\"content_version\":1,\"detached\":false,\"can_detach\":true}", source, entry, entry)
	if string(raw) != expected {
		t.Fatal("legacy link bytes changed")
	}
	link.SourceSiteID = uuid.Nil
	link.Source = &ContentPackageSource{Kind: "repository", ID: source}
	raw, _ = json.Marshal(link)
	if bytes.Contains(raw, []byte("source_site_id")) {
		t.Fatal("repository UUID misrepresented as site")
	}
}
