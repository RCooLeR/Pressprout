package main

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func TestRegisteredCallout(t *testing.T) {
	builder := extension.NewBuilder()
	if err := register(builder); err != nil {
		t.Fatal(err)
	}
	registry, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	input := extension.BlockInput{ID: uuid.New(), Locale: "en", Attributes: json.RawMessage(`{"text":"  Read this  "}`)}
	got, err := registry.RenderBlock(context.Background(), "example.callout", 1, input)
	if err != nil || got.Text != "Read this" || got.Link {
		t.Fatalf("render: %#v, %v", got, err)
	}
	input.Attributes = json.RawMessage(`{"text":" "}`)
	if _, err := registry.RenderBlock(context.Background(), "example.callout", 1, input); err == nil {
		t.Fatal("empty callout was accepted")
	}
}
