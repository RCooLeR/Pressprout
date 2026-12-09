package storage

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
)

const ToolbarPreferencesKey = "toolbar"

// ToolbarPreferences are one user's public frontend admin bar and debug bar settings.
// Stored per site/user in site_user_preferences under preference_key = "toolbar".
type ToolbarPreferences struct {
	ShowAdminBar    *bool `json:"show_admin_bar,omitempty"`
	Collapsed       bool  `json:"collapsed,omitempty"`
	DebugBarEnabled bool  `json:"debug_bar_enabled,omitempty"`
}

// AdminBarVisible reports whether the user wants the public admin bar shown (defaults to true).
func (p ToolbarPreferences) AdminBarVisible() bool {
	if p.ShowAdminBar == nil {
		return true
	}
	return *p.ShowAdminBar
}

func decodeToolbarPreferences(raw []byte) (ToolbarPreferences, error) {
	var p ToolbarPreferences
	if len(raw) > retainedPreferenceFactor*maxUserPreferencesBytes || json.Unmarshal(raw, &p) != nil {
		return ToolbarPreferences{}, fmt.Errorf("%w: malformed toolbar preferences", ErrInvalid)
	}
	return p, nil
}

// ToolbarPreferencesOf reads one user's public admin bar and debug bar preferences.
func (s *Store) ToolbarPreferencesOf(ctx context.Context, site, user uuid.UUID) (UserPreferencesStatus[ToolbarPreferences], error) {
	version, raw, err := s.userPreferences(ctx, site, user, ToolbarPreferencesKey)
	if err != nil || version == 0 {
		return UserPreferencesStatus[ToolbarPreferences]{}, err
	}
	p, err := decodeToolbarPreferences(raw)
	return UserPreferencesStatus[ToolbarPreferences]{Version: version, Preferences: p}, err
}

// SaveToolbarPreferences replaces one user's toolbar preferences when expected matches
// the stored version (zero before the first save).
func (s *Store) SaveToolbarPreferences(ctx context.Context, site, user uuid.UUID, expected int64, p ToolbarPreferences) (UserPreferencesStatus[ToolbarPreferences], error) {
	raw, err := json.Marshal(p)
	if err != nil || len(raw) > maxUserPreferencesBytes {
		return UserPreferencesStatus[ToolbarPreferences]{}, fmt.Errorf("%w: toolbar preferences exceed their size limit", ErrInvalid)
	}
	version, err := s.saveUserPreferences(ctx, site, user, ToolbarPreferencesKey, expected, raw, func(stored []byte) ([]byte, error) {
		current, err := decodeToolbarPreferences(stored)
		if err != nil {
			return nil, err
		}
		return json.Marshal(current)
	})
	if err != nil {
		return UserPreferencesStatus[ToolbarPreferences]{}, err
	}
	return UserPreferencesStatus[ToolbarPreferences]{Version: version, Preferences: p}, nil
}
