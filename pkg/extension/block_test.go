package extension

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/blockrender"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

const exampleBlock = "library.summary"

func TestRegistryBlockVersionsAndPackageIdentity(t *testing.T) {
	manifest := Manifest{
		ID: "library.tools", Capabilities: []string{ContentReadPublished},
		Blocks: []BlockSpec{{ID: exampleBlock, Version: 1}, {ID: exampleBlock, Version: 2, TargetType: "resource"}},
	}
	target := &BlockTarget{ID: uuid.New(), Title: "Authorized title"}
	attributes := json.RawMessage(`{"ready":true}`)
	renderer := func(_ context.Context, input BlockInput) (BlockOutput, error) {
		if input.Version == 1 && input.Target == nil && string(input.Attributes) == "{}" {
			return BlockOutput{Text: "Version one"}, nil
		}
		if input.Version != 2 || input.Target == nil || input.Target.Title != target.Title || string(input.Attributes) != string(attributes) {
			return BlockOutput{}, errors.New("incorrect dispatch")
		}
		input.Attributes[0] = 'x'
		input.Target.Title = "Changed title"
		return BlockOutput{Text: "Version two", Link: true}, nil
	}
	builder := NewBuilder()
	handlers := map[string]BlockRenderer{exampleBlock: renderer}
	if err := builder.ModuleWithHandlers(testManifest(t, manifest), Handlers{Renderers: handlers}); err != nil {
		t.Fatal(err)
	}
	delete(handlers, exampleBlock)
	registry, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	packages := registry.Packages()
	legacyCore := sha256.Sum256([]byte(`{"id":"core.content","version":"1.0.0","extension_api":"1.0.0","kind":"host"}`))
	if len(packages) != 2 || packages[0].Digest != hex.EncodeToString(legacyCore[:]) {
		t.Fatalf("legacy package digest changed: %+v", packages)
	}
	registry.Manifests()[1].Blocks[1].TargetType = "tampered"
	owner, spec, ok := registry.Block(exampleBlock, 2)
	if !ok || owner != manifest.ID || spec != manifest.Blocks[1] {
		t.Fatalf("frozen renderer declaration changed: %q %+v %t", owner, spec, ok)
	}
	block := BlockInput{ID: uuid.New(), Locale: "en", Version: 100}
	if output, err := registry.RenderBlock(t.Context(), exampleBlock, 1, block); err != nil || output.Text != "Version one" || output.Link {
		t.Fatalf("version one: %+v, %v", output, err)
	}
	block.Target, block.Attributes = target, attributes
	if output, err := registry.RenderBlock(t.Context(), exampleBlock, 2, block); err != nil || output.Text != "Version two" || !output.Link {
		t.Fatalf("version two: %+v, %v", output, err)
	}
	if target.Title != "Authorized title" || string(attributes) != `{"ready":true}` {
		t.Fatalf("renderer changed caller input: %+v %s", target, attributes)
	}
	if _, _, ok := registry.Block(exampleBlock, 3); ok {
		t.Fatal("found undeclared version")
	}
	if _, err := registry.RenderBlock(t.Context(), exampleBlock, 3, block); !errors.Is(err, ErrUnknownBlock) {
		t.Fatalf("rendered undeclared version: %v", err)
	}

	withoutBlock := NewBuilder()
	manifest.Blocks = nil
	if err := withoutBlock.Module(testManifest(t, manifest), nil); err != nil {
		t.Fatal(err)
	}
	previousPackage, err := withoutBlock.Build()
	if err != nil {
		t.Fatal(err)
	}
	if packages[1].Digest == previousPackage.Packages()[1].Digest {
		t.Fatal("block declarations missing from package digest")
	}
}

func TestRegistryRejectsInvalidBlockDeclarations(t *testing.T) {
	renderer := func(context.Context, BlockInput) (BlockOutput, error) { return BlockOutput{Text: "Block"}, nil }
	for _, test := range []struct {
		name    string
		owner   string
		blocks  []BlockSpec
		binding string
	}{
		{"foreign namespace", "library.tools", []BlockSpec{{ID: "other.summary", Version: 1}}, "other.summary"},
		{"reserved content", "wordpress.tools", []BlockSpec{{ID: "wordpress.source", Version: 1}}, "wordpress.source"},
		{"reserved core", "core.tools", []BlockSpec{{ID: "core.summary", Version: 1}}, "core.summary"},
		{"missing binding", "library.tools", []BlockSpec{{ID: exampleBlock, Version: 1}}, ""},
		{"extra binding", "library.tools", nil, exampleBlock},
		{"duplicate version", "library.tools", []BlockSpec{{ID: exampleBlock, Version: 1}, {ID: exampleBlock, Version: 1}}, exampleBlock},
		{"zero version", "library.tools", []BlockSpec{{ID: exampleBlock}}, exampleBlock},
		{"invalid target", "library.tools", []BlockSpec{{ID: exampleBlock, Version: 1, TargetType: "bad key"}}, exampleBlock},
		{"missing capability", "library.tools", []BlockSpec{{ID: exampleBlock, Version: 1, TargetType: "resource"}}, exampleBlock},
		{"declaration cap", "library.tools", make([]BlockSpec, 33), exampleBlock},
	} {
		t.Run(test.name, func(t *testing.T) {
			handlers := Handlers{}
			if test.binding != "" {
				handlers.Renderers = map[string]BlockRenderer{test.binding: renderer}
			}
			manifest := Manifest{ID: test.owner, Blocks: test.blocks}
			if err := NewBuilder().ModuleWithHandlers(testManifest(t, manifest), handlers); err == nil {
				t.Fatal("invalid block declaration accepted")
			}
		})
	}
	builder := NewBuilder()
	for i, id := range []string{"library.first", "library.second"} {
		manifest := Manifest{ID: id, Blocks: []BlockSpec{{ID: exampleBlock, Version: i + 1}}}
		if err := builder.ModuleWithHandlers(testManifest(t, manifest), Handlers{Renderers: map[string]BlockRenderer{exampleBlock: renderer}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := builder.Build(); err == nil {
		t.Fatal("two owners were accepted for different versions of one block")
	}
}

func TestRegistryBoundsBlockRenderers(t *testing.T) {
	input := BlockInput{ID: uuid.New(), Locale: "en"}
	newRegistry := func(t *testing.T, run BlockRenderer) *Registry {
		t.Helper()
		builder := NewBuilder()
		manifest := Manifest{ID: "library.tools", Blocks: []BlockSpec{{ID: exampleBlock, Version: 1}}}
		if err := builder.ModuleWithHandlers(testManifest(t, manifest), Handlers{Renderers: map[string]BlockRenderer{exampleBlock: run}}); err != nil {
			t.Fatal(err)
		}
		registry, err := builder.Build()
		if err != nil {
			t.Fatal(err)
		}
		return registry
	}
	for _, test := range []struct {
		name   string
		output BlockOutput
		fault  bool
		panic  bool
	}{
		{name: "invalid UTF-8", output: BlockOutput{Text: "\xff"}},
		{name: "blank text", output: BlockOutput{Text: "  "}},
		{name: "control character", output: BlockOutput{Text: "two\nlines"}},
		{name: "output cap", output: BlockOutput{Text: strings.Repeat("x", MaxBlockTextBytes+1)}},
		{name: "link without target", output: BlockOutput{Text: "Block", Link: true}},
		{name: "private error", fault: true},
		{name: "panic", panic: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			registry := newRegistry(t, func(context.Context, BlockInput) (BlockOutput, error) {
				if test.panic {
					panic("private module panic")
				}
				if test.fault {
					return BlockOutput{}, errors.New("private module error")
				}
				return test.output, nil
			})
			if out, err := registry.RenderBlock(t.Context(), exampleBlock, 1, input); out != (BlockOutput{}) || !errors.Is(err, ErrBlockRenderFailed) {
				t.Fatalf("invalid renderer result escaped: %+v, %v", out, err)
			}
		})
	}
	started := make(chan struct{})
	released := make(chan struct{})
	allowReturn := make(chan struct{})
	release := sync.OnceFunc(func() { close(allowReturn) })
	t.Cleanup(release)
	registry := newRegistry(t, func(ctx context.Context, _ BlockInput) (BlockOutput, error) {
		close(started)
		<-ctx.Done()
		<-allowReturn
		close(released)
		return BlockOutput{}, ctx.Err()
	})
	site := uuid.New()
	traces := diagnostics.NewStore(1, time.Minute)
	traceCtx, capture := traces.Begin(t.Context(), site, "GET", "/")
	traceCtx = blockrender.WithTiming(traceCtx, func() blockrender.Timing { return capture.BlockRenderTiming() })
	for _, attributes := range []json.RawMessage{[]byte(`[]`), []byte(`null`), []byte(`{`), []byte(strings.Repeat(" ", MaxBlockAttributesBytes+1))} {
		invalid := input
		invalid.Attributes = attributes
		if _, err := registry.RenderBlock(traceCtx, exampleBlock, 1, invalid); !errors.Is(err, ErrInvalidBlockInput) {
			t.Fatalf("invalid attributes accepted: %v", err)
		}
	}
	beforeStart, cancelEarly := context.WithCancel(traceCtx)
	cancelEarly()
	if _, err := registry.RenderBlock(beforeStart, exampleBlock, 1, input); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation before invocation, got %v", err)
	}
	ctx, cancel := context.WithCancel(traceCtx)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := registry.RenderBlock(ctx, exampleBlock, 1, input)
		result <- err
	}()
	<-started
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation escaped: %v", err)
	}
	traces.Finish(capture)
	release()
	<-released
	trace := traces.Latest(site, 1)[0]
	if trace.BlockRenderCalls != 1 || len(trace.BlockRenders) != 1 || trace.BlockRenders[0].Failures != 1 {
		t.Fatalf("expected just the canceled invocation, got %+v", trace)
	}
}

func TestRegistrySharesHookSlotsUntilBlockRendererReturns(t *testing.T) {
	const actionID = "library.tools.run"
	builder := NewBuilder()
	manifest := Manifest{
		ID: "library.tools", Capabilities: []string{AuditRecord, ContentReadPublished},
		Actions: []ActionSpec{{ID: actionID, Permission: Operate}},
		Blocks:  []BlockSpec{{ID: exampleBlock, Version: 1}},
	}
	started := make(chan struct{}, 8)
	released := make(chan struct{})
	defer close(released)
	handlers := Handlers{
		Actions: map[string]Action{actionID: func(context.Context, Article) (json.RawMessage, error) {
			return json.RawMessage(`{}`), nil
		}},
		Renderers: map[string]BlockRenderer{exampleBlock: func(context.Context, BlockInput) (BlockOutput, error) {
			started <- struct{}{}
			<-released
			return BlockOutput{Text: "Block"}, nil
		}},
	}
	if err := builder.ModuleWithHandlers(testManifest(t, manifest), handlers); err != nil {
		t.Fatal(err)
	}
	registry, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	blockResults := make(chan error, cap(started))
	for range cap(started) {
		go func() {
			_, err := registry.RenderBlock(ctx, exampleBlock, 1, BlockInput{ID: uuid.New()})
			blockResults <- err
		}()
	}
	for range cap(started) {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("renderer did not acquire a slot")
		}
	}
	cancel()
	for range cap(started) {
		if err := <-blockResults; !errors.Is(err, context.Canceled) {
			t.Fatalf("renderer caller returned %v", err)
		}
	}
	actionContext, cancelAction := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancelAction()
	article := Article{SiteID: uuid.New(), ActorID: uuid.New(), ContentID: uuid.New(), Revision: 1, Generation: 1}
	if _, err := registry.Run(actionContext, actionID, article); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("abandoned renderer released a shared slot: %v", err)
	}
}
