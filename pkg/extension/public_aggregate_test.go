package extension

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

const publicViewBlock = "example.offer"

func publicViewRegistry(t *testing.T, run PublicAggregatePresenter) (*Registry, Manifest, Handlers) {
	t.Helper()
	_, files, handlers := managementFixture(t, nil, nil)
	var manifest Manifest
	if err := json.Unmarshal(files["module.json"].Data, &manifest); err != nil {
		t.Fatal(err)
	}
	manifest.ExtensionAPI = "^1.2.0"
	manifest.Capabilities = append(manifest.Capabilities, ModulePublicAggregate)
	manifest.Blocks = []BlockSpec{{ID: publicViewBlock, Version: 1, PublicAggregate: &PublicAggregateTarget{Aggregate: manifest.Aggregates[0].ID, Attribute: "product_id"}}}
	handlers.PublicAggregates = map[string]PublicAggregatePresenter{publicViewBlock: run}
	raw, _ := json.Marshal(manifest)
	files["module.json"].Data = raw
	builder := NewBuilder()
	if err := builder.ModuleWithHandlers(files, handlers); err != nil {
		t.Fatal(err)
	}
	registry, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	return registry, manifest, handlers
}
func publicViewFixture() PublicAggregateView {
	return PublicAggregateView{ApprovedRevision: "1", SourceAggregateVersion: "9007199254740993", Rows: []PublicAggregateRow{{ID: uuid.New(), Text: "VARIANT", Money: &PublicMoney{AmountMinor: "9007199254740993", Currency: "UAH", Exponent: 2}}}}
}
func TestPublicAggregatePresenterClosedValuesAndCopies(t *testing.T) {
	output := publicViewFixture()
	inputID := uuid.New()
	registry, manifest, handlers := publicViewRegistry(t, func(_ context.Context, input PublicAggregateInput) (PublicAggregateView, error) {
		if input.RecordID != inputID || input.Locale != "uk" || string(input.PublicData) != `{"offer":true}` {
			return PublicAggregateView{}, errors.New("wrong prepared input")
		}
		input.PublicData[1] = 'X'
		return output, nil
	})
	input := PublicAggregateInput{RecordID: inputID, Locale: "uk", PublicData: json.RawMessage(`{"offer":true}`)}
	first, err := registry.PresentPublicAggregate(t.Context(), publicViewBlock, 1, input)
	if err != nil || first.Rows[0].Money.AmountMinor != "9007199254740993" {
		t.Fatal(err)
	}
	first.Rows[0].Text = "changed"
	first.Rows[0].Money.Currency = "USD"
	if output.Rows[0].Text != "VARIANT" || output.Rows[0].Money.Currency != "UAH" || string(input.PublicData) != `{"offer":true}` {
		t.Fatal("callback/shared memory crossed the boundary")
	}
	// All manifest/spec copies preserve package immutability.
	for _, copy := range registry.Manifests() {
		if copy.ID == manifest.ID {
			copy.Blocks[0].PublicAggregate.Attribute = "evil"
		}
	}
	_, spec, _ := registry.Block(publicViewBlock, 1)
	spec.PublicAggregate.Attribute = "other"
	binding, ok := registry.PublicAggregateBlock(publicViewBlock, 1)
	if !ok || binding.Spec.PublicAggregate.Attribute != "product_id" {
		t.Fatal("caller changed frozen target")
	}
	delete(handlers.PublicAggregates, publicViewBlock)
	if _, err := registry.PresentPublicAggregate(t.Context(), publicViewBlock, 1, input); err != nil {
		t.Fatal("caller changed frozen handler map", err)
	}
}
func TestPublicAggregateViewRejectsInvalidMoneyAndBounds(t *testing.T) {
	for _, mode := range []string{"negative", "leading-zero", "overflow", "currency", "exponent", "duplicate-row", "rows", "bytes", "revision", "source", "html-is-only-text"} {
		t.Run(mode, func(t *testing.T) {
			output := publicViewFixture()
			switch mode {
			case "negative":
				output.Rows[0].Money.AmountMinor = "-1"
			case "leading-zero":
				output.Rows[0].Money.AmountMinor = "01"
			case "overflow":
				output.Rows[0].Money.AmountMinor = "9223372036854775808"
			case "currency":
				output.Rows[0].Money.Currency = "uaH"
			case "exponent":
				output.Rows[0].Money.Exponent = 5
			case "duplicate-row":
				output.Rows = append(output.Rows, output.Rows[0])
			case "rows":
				output.Rows = make([]PublicAggregateRow, 101)
			case "bytes":
				output.Rows = nil
				output.Text = strings.Repeat("x", MaxBlockTextBytes+1)
			case "revision":
				output.ApprovedRevision = "0"
			case "source":
				output.SourceAggregateVersion = "01"
			case "html-is-only-text":
				output.Rows[0].Text = "<script>text</script>"
			}
			registry, _, _ := publicViewRegistry(t, func(context.Context, PublicAggregateInput) (PublicAggregateView, error) { return output, nil })
			got, err := registry.PresentPublicAggregate(t.Context(), publicViewBlock, 1, PublicAggregateInput{RecordID: uuid.New(), Locale: "en", PublicData: json.RawMessage("{}")})
			if mode == "html-is-only-text" {
				if err != nil || got.Rows[0].Text != "<script>text</script>" {
					t.Fatal("plain text contract changed")
				}
				return
			}
			if !errors.Is(err, ErrPublicAggregateUnavailable) || len(got.Rows) != 0 {
				t.Fatalf("invalid output escaped: %v", err)
			}
		})
	}
}
func TestPublicAggregatePresenterMasksFailureAndCancellation(t *testing.T) {
	for _, run := range []PublicAggregatePresenter{
		func(context.Context, PublicAggregateInput) (PublicAggregateView, error) { panic("PRIVATE-991337") },
		func(context.Context, PublicAggregateInput) (PublicAggregateView, error) {
			return PublicAggregateView{}, errors.New("PRIVATE-991337")
		},
	} {
		registry, _, _ := publicViewRegistry(t, run)
		_, err := registry.PresentPublicAggregate(t.Context(), publicViewBlock, 1, PublicAggregateInput{RecordID: uuid.New(), Locale: "en", PublicData: json.RawMessage("{}")})
		if !errors.Is(err, ErrPublicAggregateUnavailable) || strings.Contains(err.Error(), "991337") {
			t.Fatal("callback detail escaped")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	called := false
	registry, _, _ := publicViewRegistry(t, func(context.Context, PublicAggregateInput) (PublicAggregateView, error) {
		called = true
		return publicViewFixture(), nil
	})
	_, err := registry.PresentPublicAggregate(ctx, publicViewBlock, 1, PublicAggregateInput{RecordID: uuid.New(), Locale: "en", PublicData: json.RawMessage("{}")})
	if !errors.Is(err, context.Canceled) || called {
		t.Fatal("cancelled page invoked a module")
	}
}

func TestPublicAggregateManifestOwnershipAndAPIVersion(t *testing.T) {
	_, base, handlers := publicViewRegistry(t, func(context.Context, PublicAggregateInput) (PublicAggregateView, error) {
		return publicViewFixture(), nil
	})
	for _, mode := range []string{"old-api", "foreign-aggregate", "invalid-attribute", "article-target", "missing-capability", "missing-presenter", "extra-renderer"} {
		t.Run(mode, func(t *testing.T) {
			_, files, _ := managementFixture(t, nil, nil)
			manifest := cloneManifest(base)
			bound := Handlers{Management: handlers.Management, Aggregates: handlers.Aggregates, PublicAggregates: handlers.PublicAggregates}
			switch mode {
			case "old-api":
				manifest.ExtensionAPI = "^1.1.999"
			case "foreign-aggregate":
				manifest.Blocks[0].PublicAggregate.Aggregate = "another.module.records"
			case "invalid-attribute":
				manifest.Blocks[0].PublicAggregate.Attribute = "product-id"
			case "article-target":
				manifest.Blocks[0].TargetType = "resource"
			case "missing-capability":
				manifest.Capabilities = []string{ModuleStorage, ModuleManagement}
			case "missing-presenter":
				bound.PublicAggregates = nil
			case "extra-renderer":
				bound.Renderers = map[string]BlockRenderer{publicViewBlock: func(context.Context, BlockInput) (BlockOutput, error) { return BlockOutput{Text: "extra"}, nil }}
			}
			raw, _ := json.Marshal(manifest)
			files["module.json"].Data = raw
			if err := NewBuilder().ModuleWithHandlers(files, bound); err == nil {
				t.Fatal("accepted a mismatched public aggregate declaration")
			}
		})
	}
	// Older exact pins are not silently widened; caret ranges remain compatible.
	_, files, bound := managementFixture(t, nil, nil)
	var manifest Manifest
	_ = json.Unmarshal(files["module.json"].Data, &manifest)
	manifest.ExtensionAPI = "1.1.0"
	raw, _ := json.Marshal(manifest)
	files["module.json"].Data = raw
	if err := NewBuilder().ModuleWithHandlers(files, bound); err == nil {
		t.Fatal("silently widened exact API pin")
	}
	manifest.ExtensionAPI = "^1.1.0"
	raw, _ = json.Marshal(manifest)
	files["module.json"].Data = raw
	if err := NewBuilder().ModuleWithHandlers(files, bound); err != nil {
		t.Fatal("broke older caret-compatible module", err)
	}
}
func TestPublicAggregateTextOnlyRowsAreCanonicalAndInputIsStrict(t *testing.T) {
	calls := 0
	registry, _, _ := publicViewRegistry(t, func(context.Context, PublicAggregateInput) (PublicAggregateView, error) {
		calls++
		return PublicAggregateView{ApprovedRevision: "1", SourceAggregateVersion: "1", Text: "Text"}, nil
	})
	good := PublicAggregateInput{RecordID: uuid.New(), Locale: "en", PublicData: json.RawMessage("{}")}
	output, err := registry.PresentPublicAggregate(t.Context(), publicViewBlock, 1, good)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(output)
	if !strings.Contains(string(raw), `"rows":[]`) {
		t.Fatal("text-only view emitted a null row shape")
	}
	for _, mode := range []string{"null", "duplicate", "locale", "record"} {
		input := good
		switch mode {
		case "null":
			input.PublicData = json.RawMessage("null")
		case "duplicate":
			input.PublicData = json.RawMessage(`{"key":1,"key":2}`)
		case "locale":
			input.Locale = "en_US"
		case "record":
			input.RecordID = uuid.Nil
		}
		before := calls
		if _, err := registry.PresentPublicAggregate(t.Context(), publicViewBlock, 1, input); !errors.Is(err, ErrPublicAggregateUnavailable) || calls != before {
			t.Fatal("invalid prepared input invoked a module")
		}
	}
}
