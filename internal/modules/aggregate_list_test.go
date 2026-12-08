package modules

import (
	"errors"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func TestAggregateCursorScopeAndIntegrity(t *testing.T) {
	session := [32]byte{1}
	other := [32]byte{2}
	c := aggregateCursor{Version: 1, Site: uuid.New(), Actor: uuid.New(), Owner: "commerce.catalog", Package: extension.ModulePackage{ID: "commerce.catalog", Version: "0.1.0", Digest: strings.Repeat("a", 64)}, Aggregate: "commerce.catalog.products", SpecVersion: 1, Generation: 3, After: uuid.New()}
	token, err := encodeAggregateCursor(c, &session)
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeAggregateCursor(token, &session)
	if err != nil || got != c {
		t.Fatalf("cursor round trip: %+v %v", got, err)
	}
	for _, input := range []string{token + "=", token[:len(token)-1] + "!", strings.Repeat("a", 1025)} {
		if _, err := decodeAggregateCursor(input, &session); err == nil {
			t.Fatal("accepted invalid cursor")
		}
	}
	if _, err := decodeAggregateCursor(token, &other); err == nil {
		t.Fatal("accepted cursor from another session")
	}
	if _, err := decodeAggregateCursor(token, nil); err == nil {
		t.Fatal("accepted missing session")
	}
}

func TestAggregateListRejectsPartialPreconditions(t *testing.T) {
	session := [32]byte{1}
	site, actor := uuid.New(), uuid.New()
	service := &Service{}
	cases := []storage.ModuleManagementAuthority{
		{SiteID: site, ActorID: actor, SessionDigest: &session, ExpectedGeneration: 1},
		{SiteID: site, ActorID: actor, SessionDigest: &session, ExpectedSiteID: uuid.New(), ExpectedActorID: actor, ExpectedGeneration: 1},
		{SiteID: site, ActorID: actor, SessionDigest: &session, ExpectedSiteID: site, ExpectedActorID: actor},
	}
	for _, authority := range cases {
		if _, err := service.ListAggregates(t.Context(), authority, "commerce.catalog.products", "opaque", 1); !errors.Is(err, storage.ErrConflict) {
			t.Fatalf("invalid precondition: %v", err)
		}
	}
}
