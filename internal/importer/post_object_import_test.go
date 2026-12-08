package importer

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPostObjectDependencyOrder(t *testing.T) {
	order := []int64{1, 2, 3, 4, 5, 6}
	edges := map[int64][]int64{1: {3, 2}, 2: {4}, 3: {4, 99}, 4: {3}, 5: {5}}
	want := [][]int64{{3, 4}, {2}, {1}, {5}, {6}}
	if got := slices.Collect(postObjectGroups(order, edges)); !reflect.DeepEqual(got, want) {
		t.Fatalf("wrong dependency order: %v", got)
	}
	// WXR permits 100,000 items. A chain of that length should use the
	// explicit traversal stack and visit each item exactly once.
	chain := make([]int64, maxItems)
	links := make(map[int64][]int64, maxItems)
	for i := range chain {
		chain[i] = int64(i + 1)
		if i > 0 {
			links[chain[i-1]] = chain[i : i+1]
		}
	}
	next := int64(maxItems)
	for group := range postObjectGroups(chain, links) {
		if len(group) != 1 || group[0] != next {
			t.Fatalf("expected item %d, got %v", next, group)
		}
		next--
	}
	if next != 0 {
		t.Fatal("chain was truncated")
	}
}

type postObjectLookupFixture struct {
	fakeTarget
	site    uuid.UUID
	targets []storage.WordPressPostTarget
}

func (f *postObjectLookupFixture) VerifyWordPressPostTargets(_ context.Context, site uuid.UUID, targets []storage.WordPressPostTarget) error {
	f.site, f.targets = site, targets
	return nil
}

func TestPostObjectsKeepSourceScopeAndType(t *testing.T) {
	site, sourceType := uuid.New(), uuid.New()
	remote := PostObjectMapping{ContentID: uuid.New(), TypeID: uuid.New(), PostType: "post", PostStatus: "publish"}
	mapping := Mapping{SourceKey: "catalog", Types: map[string]TypeMapping{"post": {TypeID: sourceType, Locale: "en", Fields: map[string]FieldMapping{
		"field_local": {PostObject: true, Kind: "reference"}, "field_remote": {PostObject: true, Kind: "reference"},
	}}}, PostObjects: map[string]map[string]PostObjectMapping{"field_remote": {"3_17": remote}}}
	local := acfField{Key: "field_local", Type: "post_object", PostStatus: []byte(`["draft","publish"]`)}
	custom := acfField{Key: "field_remote", Type: "custom_selector", PostType: []byte(`{"3":"post"}`), PostStatus: []byte(`["publish"]`)}
	route := mappingRoute{kind: "post"}
	defs := map[mappingRoute]acfDefinitions{route: {"field_local": {local}, "field_remote": {custom}}}
	lookup := new(postObjectLookupFixture)
	p, err := newPostObjectImport(t.Context(), lookup, site, mapping, defs, nil)
	if err != nil || lookup.site != site || !slices.Equal(lookup.targets, []storage.WordPressPostTarget{{ContentID: remote.ContentID, TypeID: remote.TypeID}}) {
		t.Fatalf("explicit target verification: %v", err)
	}
	p.sources[17] = sourcePost{kind: "post", typeID: sourceType, status: "draft"}
	var targets []storage.WordPressPostTarget
	resolve := p.resolver(route, &targets)
	if got, err := resolve(custom, "3_17"); err != nil || got != remote.ContentID {
		t.Fatal("custom selection lost its exact scope")
	}
	if got, err := resolve(local, "17"); err != nil || got != storage.WordPressContentID(site, "catalog", 17) {
		t.Fatal("native reference did not use this WXR source")
	}
	for _, raw := range []string{"17", "4_17", " 3_17"} {
		if _, err := resolve(custom, raw); !errors.Is(err, errACFPostObjectUnmapped) {
			t.Fatal("custom reference guessed from another scope")
		}
	}
	p.sources[17] = sourcePost{kind: "post", typeID: sourceType, status: "private"}
	if _, err := resolve(local, "17"); !errors.Is(err, errACFPostObjectUnmapped) {
		t.Fatal("native source status restriction was ignored")
	}
	p.sources[17] = sourcePost{kind: "post", typeID: sourceType, status: "publish"}
	p.markFailed(17)
	if _, err := resolve(local, "17"); !errors.Is(err, errACFPostObjectUnmapped) {
		t.Fatal("dependent import accepted an unreconciled target")
	}
	remote.PostType = "page"
	mapping.PostObjects["field_remote"]["3_17"] = remote
	if _, err := newPostObjectImport(t.Context(), lookup, site, mapping, defs, nil); err == nil {
		t.Fatal("explicit mapping bypassed source type filter")
	}
}
