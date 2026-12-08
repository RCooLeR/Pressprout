package modules

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/modules/resourcetools"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const resourceBlockOwner = "library.resource-tools"

type presenterBlock struct {
	ID      uuid.UUID      `json:"id"`
	Type    string         `json:"type"`
	Version int            `json:"version"`
	Attrs   map[string]any `json:"attrs"`
}

type blockSnapshot struct {
	calls   int
	site    uuid.UUID
	host    uuid.UUID
	locale  string
	owners  []string
	targets []uuid.UUID
	pkg     storage.ModulePackage
	public  map[uuid.UUID]storage.ModuleBlockTarget
}

func (s *blockSnapshot) PublicModuleBlocks(_ context.Context, site, host uuid.UUID, locale string, owners []string, targets []uuid.UUID) (map[string]storage.ModulePackage, map[uuid.UUID]storage.ModuleBlockTarget, error) {
	s.calls++
	s.site, s.host, s.locale = site, host, locale
	s.owners, s.targets = owners, targets
	enabled := make(map[string]storage.ModulePackage)
	if s.pkg.ID != "" {
		enabled[s.pkg.ID] = s.pkg
	}
	return enabled, s.public, nil
}

func blockDocument(t testing.TB, blocks ...presenterBlock) json.RawMessage {
	t.Helper()
	body, err := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": blocks})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// Keep the renderer, document and resolved targets identical across runs.
// The sampled variant includes creation, aggregation and retention of a trace.
func BenchmarkBlockPresenterSampling(b *testing.B) {
	registry, err := Compile()
	if err != nil {
		b.Fatal(err)
	}
	site, host, target := uuid.New(), uuid.New(), uuid.New()
	snapshot := &blockSnapshot{public: map[uuid.UUID]storage.ModuleBlockTarget{
		target: {Title: "Benchmark resource", TypeKey: "resource", Path: "/en/resource"},
	}}
	for _, pkg := range registry.Packages() {
		if pkg.ID == resourceBlockOwner {
			snapshot.pkg = pkg
		}
	}
	present := NewBlockPresenter(registry, snapshot, site, host)
	for _, count := range []int{1, 100} {
		blocks := make([]presenterBlock, count)
		for i := range blocks {
			blocks[i] = presenterBlock{uuid.New(), resourcetools.Summary, 1, map[string]any{"content_id": target}}
		}
		document := blockDocument(b, blocks...)
		for _, sampled := range []bool{false, true} {
			b.Run("blocks="+strconv.Itoa(count)+"/sampled="+strconv.FormatBool(sampled), func(b *testing.B) {
				store := diagnostics.NewStore(diagnostics.DefaultCapacity, time.Hour)
				ctx := b.Context()
				b.ReportAllocs()
				for b.Loop() {
					request := ctx
					var capture *diagnostics.Capture
					if sampled {
						request, capture = store.Begin(ctx, site, "GET", "/en/benchmark")
					}
					output, _, err := present(request, "en", document, true)
					if err != nil || len(output) != count {
						b.Fatal("benchmark renderer lost blocks", err)
					}
					if sampled {
						store.Finish(capture)
					}
				}
			})
		}
	}
}

func TestBlockPresenterBatchesOccurrences(t *testing.T) {
	registry, err := Compile()
	if err != nil {
		t.Fatal(err)
	}
	site, host, target := uuid.New(), uuid.New(), uuid.New()
	const path = "/en/caf%C3%A9"
	store := &blockSnapshot{public: map[uuid.UUID]storage.ModuleBlockTarget{
		target: {Title: "Resource", TypeKey: "resource", Path: path},
	}}
	for _, pkg := range registry.Packages() {
		if pkg.ID == resourceBlockOwner {
			store.pkg = pkg
		}
	}
	blocks := make([]presenterBlock, 1000)
	for i := range blocks {
		blocks[i] = presenterBlock{uuid.New(), resourcetools.Summary, 1, map[string]any{
			"content_id": target, "label": "Summary " + strconv.Itoa(i),
		}}
	}
	present := NewBlockPresenter(registry, store, site, host)
	body := blockDocument(t, blocks...)
	if out, dynamic, err := present(t.Context(), "en", body, false); err != nil || !dynamic || len(out) != 0 || store.calls != 0 {
		t.Fatalf("shared-cache check returned %d blocks, dynamic=%v, calls=%d, err=%v", len(out), dynamic, store.calls, err)
	}
	out, dynamic, err := present(t.Context(), "en", body, true)
	if err != nil || !dynamic || store.calls != 1 || len(out) != len(blocks) {
		t.Fatalf("render returned %d blocks, dynamic=%v, calls=%d, err=%v", len(out), dynamic, store.calls, err)
	}
	if store.site != site || store.host != host || store.locale != "en" || len(store.owners) != len(blocks) || len(store.targets) != len(blocks) {
		t.Fatalf("unexpected snapshot scope or input counts: site=%s host=%s locale=%s owners=%d targets=%d", store.site, store.host, store.locale, len(store.owners), len(store.targets))
	}
	for i, b := range out {
		if b.ID != blocks[i].ID.String() || b.Text != blocks[i].Attrs["label"] || b.URL != path ||
			store.owners[i] != resourceBlockOwner || store.targets[i] != target {
			t.Fatalf("unexpected block or snapshot input at position %d: %+v", i, b)
		}
	}
}

func TestBlockPresenterOmissions(t *testing.T) {
	registry, err := Compile()
	if err != nil {
		t.Fatal(err)
	}
	site, host := uuid.New(), uuid.New()
	visible, wrongType, hidden := uuid.New(), uuid.New(), uuid.New()
	const path = "/en/resource"
	public := map[uuid.UUID]storage.ModuleBlockTarget{
		visible:   {Title: "Resource", TypeKey: "resource", Path: path},
		wrongType: {Title: "Wrong type", TypeKey: "other", Path: "/en/other"},
	}
	var compiled storage.ModulePackage
	for _, pkg := range registry.Packages() {
		if pkg.ID == resourceBlockOwner {
			compiled = pkg
		}
	}
	wrongDigest := compiled
	wrongDigest.Digest = "different digest"
	wrongVersion := compiled
	wrongVersion.Version = "0.0.0"
	before := presenterBlock{uuid.New(), "core.paragraph", 1, map[string]any{"text": "Before"}}
	after := presenterBlock{uuid.New(), "core.paragraph", 1, map[string]any{"text": "After"}}
	unknownVersion := presenterBlock{uuid.New(), resourcetools.Summary, 2, map[string]any{"content_id": visible}}
	unknownType := presenterBlock{uuid.New(), "library.unknown-block", 1, map[string]any{"content_id": visible}}
	source := presenterBlock{uuid.New(), "wordpress.source", 1, map[string]any{"text": "Retained source"}}
	summary := func(target uuid.UUID) presenterBlock {
		return presenterBlock{uuid.New(), resourcetools.Summary, 1, map[string]any{"content_id": target}}
	}
	for _, test := range []struct {
		name       string
		pkg        storage.ModulePackage
		middle     []presenterBlock
		wantCalls  int
		wantOmit   int
		wantModule bool
		wantFailed int
	}{
		{"inert", compiled, []presenterBlock{unknownVersion, unknownType, source}, 0, 2, false, 0},
		{"disabled", storage.ModulePackage{}, []presenterBlock{summary(visible)}, 1, 1, false, 0},
		{"version mismatch", wrongVersion, []presenterBlock{summary(visible)}, 1, 1, false, 0},
		{"digest mismatch", wrongDigest, []presenterBlock{summary(visible)}, 1, 1, false, 0},
		{"target eligibility", compiled, []presenterBlock{summary(wrongType), summary(visible), summary(hidden)}, 1, 2, true, 0},
		{"renderer failure", compiled, []presenterBlock{{uuid.New(), resourcetools.Summary, 1, map[string]any{"content_id": visible, "label": " "}}}, 1, 1, false, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := &blockSnapshot{pkg: test.pkg, public: public}
			present := NewBlockPresenter(registry, store, site, host)
			body := blockDocument(t, append(append([]presenterBlock{before}, test.middle...), after)...)
			traces := diagnostics.NewStore(1, 0)
			ctx, capture := traces.Begin(t.Context(), site, "GET", "/en/source")
			out, dynamic, err := present(ctx, "en", body, true)
			traces.Finish(capture)
			if err != nil || dynamic != (test.wantCalls != 0) || store.calls != test.wantCalls {
				t.Fatalf("dynamic=%v, calls=%d, err=%v", dynamic, store.calls, err)
			}
			recorded := traces.Latest(site, 1)
			if len(recorded) != 1 || recorded[0].OmittedBlocks != test.wantOmit {
				t.Fatalf("expected %d omissions, got %+v", test.wantOmit, recorded)
			}
			wantCount := 2
			wantRenders := test.wantFailed
			if test.wantModule {
				wantCount++
				wantRenders++
			}
			trace := recorded[0]
			if trace.BlockRenderCalls != wantRenders || len(trace.BlockRenders) != wantRenders {
				t.Fatalf("expected %d renderer invocations, got %+v", wantRenders, trace)
			}
			if wantRenders != 0 {
				group := trace.BlockRenders[0]
				if group.Module != resourceBlockOwner || group.Block != resourcetools.Summary || group.Version != 1 || group.Calls != wantRenders || group.Failures != test.wantFailed {
					t.Fatalf("unexpected renderer group: %+v", group)
				}
			}
			if len(out) != wantCount || out[0].Text != "Before" || out[len(out)-1].Text != "After" {
				t.Fatalf("unexpected rendered block order or count: %+v", out)
			}
			if test.wantModule && (out[1].Text != "Resource" || out[1].URL != path) {
				t.Fatalf("unexpected summary: %+v", out[1])
			}
		})
	}
}

// Older revisions can contain envelope members introduced by another package
// or editor. Displaying their familiar subset would misrepresent the block.
func TestBlockPresenterKeepsOpaqueEnvelopesOutOfThemes(t *testing.T) {
	registry, err := Compile()
	if err != nil {
		t.Fatal(err)
	}
	store := new(blockSnapshot)
	present := NewBlockPresenter(registry, store, uuid.New(), uuid.New())
	member := `"id":"` + uuid.NewString() + `","type":"library.resource-summary","version":1,"attrs":{"content_id":"` + uuid.NewString() + `"}`
	native := `{"id":"` + uuid.NewString() + `","type":"core.paragraph","version":1,"attrs":{"text":"Visible sibling"}}`
	for _, extra := range []string{`"vendor":{"mode":"unknown"}`, `"children":{"invalid":"shape"}`, `"type":"library.resource-summary"`} {
		body := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[{` + member + `,` + extra + `},` + native + `]}`)
		blocks, dynamic, err := present(t.Context(), "en", body, true)
		if err != nil || dynamic || store.calls != 0 || len(blocks) != 1 || blocks[0].Text != "Visible sibling" {
			t.Fatalf("opaque envelope reached resolution or hid its sibling: %s, %+v, %v", extra, blocks, err)
		}
		if native := content.PublicBlocks(body); len(native) != 1 || native[0].Text != "Visible sibling" {
			t.Fatalf("feed and search lost a native sibling of an opaque block: %s", extra)
		}
	}
}
