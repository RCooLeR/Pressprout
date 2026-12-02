package httpapi

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestRepositoryContentPackageOpenAPIContract(t *testing.T) {
	var spec struct {
		Components struct{ Schemas map[string]json.RawMessage }
	}
	if err := json.Unmarshal(openAPI, &spec); err != nil {
		t.Fatal(err)
	}
	var source struct {
		AdditionalProperties bool
		Required             []string
		Properties           map[string]json.RawMessage
	}
	if err := json.Unmarshal(spec.Components.Schemas["ContentPackageSource"], &source); err != nil {
		t.Fatal(err)
	}
	if source.AdditionalProperties || len(source.Required) != 2 || !slices.Contains(source.Required, "kind") || !slices.Contains(source.Required, "id") {
		t.Fatal("repository identity is not closed/complete")
	}
	var kind struct{ Const string }
	if err := json.Unmarshal(source.Properties["kind"], &kind); err != nil || kind.Const != "repository" {
		t.Fatal("repository namespace discriminator missing")
	}
	var artifact struct {
		Required   []string
		OneOf      []json.RawMessage
		Properties map[string]json.RawMessage
	}
	if err := json.Unmarshal(spec.Components.Schemas["ContentPackage"], &artifact); err != nil {
		t.Fatal(err)
	}
	var version struct{ Enum []int }
	if err := json.Unmarshal(artifact.Properties["version"], &version); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(version.Enum, []int{1, 2, 3}) || len(artifact.OneOf) != 2 || slices.Contains(artifact.Required, "source_site_id") {
		t.Fatal("site/repository package identity alternatives missing")
	}
	var syndication struct {
		Properties map[string]struct {
			AllOf []struct {
				Properties map[string]struct{ Enum []int }
			}
		}
	}
	if err := json.Unmarshal(spec.Components.Schemas["SyndicationUpdate"], &syndication); err != nil {
		t.Fatal(err)
	}
	rules := syndication.Properties["package"].AllOf
	if len(rules) != 2 || !slices.Equal(rules[1].Properties["version"].Enum, []int{1, 2}) {
		t.Fatal("signed syndication schema widened to repository packages")
	}
	var link struct {
		Required []string
		OneOf    []json.RawMessage
	}
	if err := json.Unmarshal(spec.Components.Schemas["ContentPromotionLink"], &link); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(link.Required, "source_site_id") || len(link.OneOf) != 2 {
		t.Fatal("repository link still requires a fake source site")
	}
}
