package navigationservice

import (
	"errors"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"strings"
	"testing"
)

func TestNavigationLocationsAssemblyBudget(t *testing.T) {
	service := Service{}
	initial, err := service.BuildLocationsView("en", nil, nil)
	if err != nil || initial.Theme != nil || len(initial.Locations) != 1 || initial.Locations[0].Location != PrimaryLocation || initial.Locations[0].Templates == nil {
		t.Fatal("built-in location projection changed", err)
	}
	ref := &storage.ThemeReference{ID: "fixture", Version: "1.0.0", Digest: strings.Repeat("a", 64)}
	fallback, err := service.BuildLocationsView("en", ref, nil)
	if err != nil || !fallback.ThemeUnavailable || fallback.Theme != ref {
		t.Fatal("unconfigured repository fallback changed", err)
	}
	oversized, err := service.BuildLocationsView("en", nil, []storage.NavigationLocation{{Location: "retained", MenuKey: strings.Repeat("x", OutputLimit+1)}})
	if !errors.Is(err, storage.ErrInvalid) || len(oversized.Locations) != 1 {
		t.Fatal("oversized row was appended or silently accepted", err)
	}
}
