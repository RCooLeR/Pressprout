package navigationservice

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

const PrimaryLocation = "primary"
const LocationsInputLimit = 32 << 10

type LocationView struct {
	Location              string    `json:"location"`
	Label                 string    `json:"label,omitempty"`
	MenuKey               string    `json:"menu_key"`
	Templates             []string  `json:"templates"`
	Declared              bool      `json:"declared"`
	Inherited             bool      `json:"inherited,omitempty"`
	InheritedFromGardenID uuid.UUID `json:"inherited_from_garden_id,omitzero"`
}
type LocationsView struct {
	Locale           string            `json:"locale"`
	Theme            *themes.Reference `json:"theme"`
	ThemeUnavailable bool              `json:"theme_unavailable,omitempty"`
	Locations        []LocationView    `json:"locations"`
}
type LocationsInput struct {
	Assignments []storage.NavigationLocation `json:"assignments"`
}
type LocationsResult struct {
	Data        LocationsView
	Release     storage.NavigationLocationsRelease
	theme       *themes.Reference
	unavailable bool
}
type Service struct {
	Store  *storage.Store
	Themes *themes.Repository
}

func LocationRank(location LocationView) int {
	if location.Location == PrimaryLocation {
		return 0
	}
	if location.Declared {
		return 1
	}
	return 2
}

// ResolveThemeLocations uses only the pinned immutable release reference. The
// repository is configured by the same Desk instance, never selected by a caller.
func (s Service) ResolveThemeLocations(ref *themes.Reference) (map[string][]string, map[string]string, bool, error) {
	locations := map[string][]string{PrimaryLocation: {}}
	if ref == nil {
		return locations, nil, false, nil
	}
	if s.Themes == nil {
		return locations, nil, true, nil
	}
	release, err := s.Themes.Validate(*ref)
	if err != nil {
		return locations, nil, true, nil
	}
	budget := 0
	for _, entry := range slices.Sorted(maps.Keys(release.Navigation)) {
		if key := release.Navigation[entry]; key != "" {
			size := len(entry) + len(key) + len(release.NavigationLocations[key]) + 16
			if size > OutputLimit-budget {
				return nil, nil, false, storage.ErrInvalid
			}
			budget += size
			locations[key] = append(locations[key], entry)
		}
	}
	return locations, release.NavigationLocations, false, nil
}

// BuildLocationsView retains native primary/declared/retained-assignment order.
// It refuses the whole response before appending an oversized metadata row.
func (s Service) BuildLocationsView(locale string, ref *themes.Reference, assignments []storage.NavigationLocation) (LocationsView, error) {
	view := LocationsView{Locale: locale, Theme: ref}
	declared, labels, unavailable, err := s.ResolveThemeLocations(ref)
	if err != nil {
		return view, err
	}
	view.ThemeUnavailable = unavailable
	assigned := make(map[string]storage.NavigationLocation, len(assignments))
	for _, assignment := range assignments {
		assigned[assignment.Location] = assignment
	}
	budget := 512
	appendRow := func(row LocationView) error {
		raw, err := json.Marshal(row)
		if err != nil {
			return err
		}
		if len(raw) > OutputLimit-budget {
			return storage.ErrInvalid
		}
		budget += len(raw) + 1
		view.Locations = append(view.Locations, row)
		return nil
	}
	for _, location := range slices.Sorted(maps.Keys(declared)) {
		a := assigned[location]
		if err = appendRow(LocationView{Location: location, Label: labels[location], MenuKey: a.MenuKey, Templates: declared[location], Declared: true, Inherited: a.Inherited, InheritedFromGardenID: a.InheritedFromGardenID}); err != nil {
			return view, err
		}
	}
	for _, assignment := range assignments {
		if _, ok := declared[assignment.Location]; !ok {
			if err = appendRow(LocationView{Location: assignment.Location, Label: labels[assignment.Location], MenuKey: assignment.MenuKey, Templates: []string{}, Inherited: assignment.Inherited, InheritedFromGardenID: assignment.InheritedFromGardenID}); err != nil {
				return view, err
			}
		}
	}
	slices.SortStableFunc(view.Locations, func(x, y LocationView) int { return cmp.Compare(LocationRank(x), LocationRank(y)) })
	return view, nil
}
func (s Service) locationResult(ctx context.Context, result storage.OperationNavigationLocationsResult) (LocationsResult, error) {
	view, err := s.BuildLocationsView(result.Locale, result.Theme, result.Assignments)
	output := LocationsResult{Data: view, Release: result.Release, theme: result.Theme, unavailable: view.ThemeUnavailable}
	if err != nil {
		if fence := s.Store.FenceNavigationLocationsRelease(ctx, result.Release); fence != nil {
			return output, fence
		}
	}
	return output, err
}
func (s Service) ReadLocations(ctx context.Context, a storage.OperationAuthority, locale string) (LocationsResult, error) {
	result, err := s.Store.ReadOperationNavigationLocations(ctx, a, locale)
	if err != nil {
		return LocationsResult{}, err
	}
	return s.locationResult(ctx, result)
}
func (s Service) AssignLocations(ctx context.Context, a storage.OperationAuthority, locale string, input LocationsInput) (LocationsResult, error) {
	prepared, err := s.Store.PrepareSiteOperation(ctx, a, "assignNavigationLocations")
	if err != nil {
		return LocationsResult{}, err
	}
	result, err := s.Store.WriteOperationNavigationLocations(ctx, a, locale, input.Assignments)
	if err != nil {
		if !errors.Is(err, storage.ErrWriteOutcomeUnknown) && errors.Is(err, storage.ErrInvalid) {
			if fence := s.Store.FenceOperationRelease(ctx, prepared); fence != nil {
				return LocationsResult{}, fence
			}
		}
		return LocationsResult{}, err
	}
	return s.locationResult(ctx, result)
}
func (s Service) EncodeLocationsAndFence(ctx context.Context, result LocationsResult) ([]byte, error) {
	body, encodeErr := json.Marshal(result.Data)
	_, _, unavailable, resolveErr := s.ResolveThemeLocations(result.theme)
	if err := s.Store.FenceNavigationLocationsRelease(ctx, result.Release); err != nil {
		return nil, err
	}
	if resolveErr != nil {
		return nil, resolveErr
	}
	if unavailable != result.unavailable {
		return nil, storage.ErrConflict
	}
	if encodeErr != nil {
		return nil, encodeErr
	}
	if len(body) > OutputLimit {
		return nil, storage.ErrInvalid
	}
	return body, nil
}
