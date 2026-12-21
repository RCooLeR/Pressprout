package storage

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/mail/templates"
)

const mailPatternsKey = "mail-patterns"

// MailPattern is a named copy of one MJML block or section, private to a
// desk account. Templates never reference a pattern at delivery time.
type MailPattern struct {
	Name   string `json:"name"`
	Source string `json:"source"`
}

func validateMailPatterns(items []MailPattern) error {
	if items == nil || len(items) > 64 {
		return ErrInvalid
	}
	seen := make(map[string]bool)
	for _, item := range items {
		name := strings.ToLower(item.Name)
		if name == "" || seen[name] || strings.TrimSpace(name) != name || !portableText(item.Name) ||
			utf8.RuneCountInString(item.Name) > 80 || strings.ContainsFunc(name, unicode.IsControl) ||
			!portableText(item.Source) || !templates.ValidPattern(item.Source) {
			return ErrInvalid
		}
		seen[name] = true
	}
	return nil
}

func decodeMailPatterns(raw []byte) ([]MailPattern, error) {
	var items []MailPattern
	if len(raw) > retainedPreferenceFactor*maxUserPreferencesBytes || json.Unmarshal(raw, &items) != nil {
		return nil, ErrInvalid
	}
	return items, validateMailPatterns(items)
}

// MailPatterns reads the operator's library for this site.
func (s *Store) MailPatterns(ctx context.Context, site, user uuid.UUID) (UserPreferencesStatus[[]MailPattern], error) {
	version, raw, err := s.userPreferences(ctx, site, user, mailPatternsKey)
	items := []MailPattern{}
	if err == nil && version != 0 {
		items, err = decodeMailPatterns(raw)
	}
	return UserPreferencesStatus[[]MailPattern]{Version: version, Preferences: items}, err
}

// SaveMailPatterns replaces a library only if the version still matches.
func (s *Store) SaveMailPatterns(ctx context.Context, site, user uuid.UUID, expected int64, items []MailPattern) (UserPreferencesStatus[[]MailPattern], error) {
	var empty UserPreferencesStatus[[]MailPattern]
	raw, err := json.Marshal(items)
	if err != nil || len(raw) > maxUserPreferencesBytes || validateMailPatterns(items) != nil {
		return empty, ErrInvalid
	}
	version, err := s.saveUserPreferences(ctx, site, user, mailPatternsKey, expected, raw, func(stored []byte) ([]byte, error) {
		current, err := decodeMailPatterns(stored)
		if err != nil {
			return nil, err
		}
		return json.Marshal(current)
	})
	if err != nil {
		return empty, err
	}
	return UserPreferencesStatus[[]MailPattern]{Version: version, Preferences: items}, nil
}
